//go:build linux && !android && (amd64 || arm64)

package mount

import (
	"context"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
)

type node struct {
	fs.Inode
	mount  *Mount
	mu     sync.Mutex
	writer *handle
}

func (n *node) location() api.Location {
	id, p, _ := strings.Cut(n.Path(nil), "/")
	return api.Location{FS: id, Path: "/" + local.Encode(p)}
}

func (n *node) target(ctx context.Context) (files.FS, api.Location, syscall.Errno) {
	loc := n.location()
	if loc.FS == "" {
		return nil, loc, syscall.EACCES
	}
	f, err := n.mount.resolver.Resolve(ctx, loc)
	return f, loc, errno(err)
}

func mode(e files.Entry) uint32 {
	switch e.Kind {
	case files.Dir:
		return syscall.S_IFDIR | e.Mode
	case files.Link:
		return syscall.S_IFLNK | 0777
	default:
		return syscall.S_IFREG | e.Mode
	}
}

func attr(out *fuse.Attr, e files.Entry) {
	out.Mode = mode(e)
	out.Size = uint64(max(0, e.Size))
	out.Blocks = (out.Size + 511) / 512
	out.Blksize = 4096
	t := time.Unix(0, e.Modified)
	out.SetTimes(&t, &t, &t)
}

var folder = files.Entry{Kind: files.Dir, Mode: 0755}

func (n *node) entry(ctx context.Context, name string) (files.Entry, syscall.Errno) {
	l := n.location()
	if l.FS == "" {
		if name == "" {
			return folder, 0
		}
		for _, c := range n.mount.connections() {
			if c.ID == name {
				return folder, 0
			}
		}
		return files.Entry{}, syscall.ENOENT
	}
	if name == "" && l.Path == "/" {
		return folder, 0
	}
	l.Path = path.Join(l.Path, local.Encode(name))
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	place, err := n.mount.resolver.Resolve(ctx, l)
	if err != nil {
		return files.Entry{}, errno(err)
	}
	d, err := place.Stat(ctx, l.Path)
	if err != nil {
		return files.Entry{}, errno(err)
	}
	if d.Entry.Kind == files.Other {
		return files.Entry{}, syscall.ENOTSUP
	}
	return d.Entry, 0
}

func (n *node) Getattr(ctx context.Context, h fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	n.mu.Lock()
	writer := n.writer
	n.mu.Unlock()
	if writer != nil {
		return writer.Getattr(ctx, out)
	}
	e, code := n.entry(ctx, "")
	if code == 0 {
		attr(&out.Attr, e)
	}
	return code
}

func (n *node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if child := n.GetChild(name); child != nil {
		old := child.Operations().(*node)
		old.mu.Lock()
		writer := old.writer
		old.mu.Unlock()
		if writer != nil {
			var a fuse.AttrOut
			code := writer.Getattr(ctx, &a)
			out.Attr = a.Attr
			return child, code
		}
	}
	e, code := n.entry(ctx, name)
	if code != 0 {
		return nil, code
	}
	attr(&out.Attr, e)
	existing := n.GetChild(name)
	if existing != nil && existing.Mode()&syscall.S_IFMT == out.Mode&syscall.S_IFMT {
		return existing, 0
	}
	return n.NewInode(ctx, &node{mount: n.mount}, fs.StableAttr{Mode: out.Mode}), 0
}

func (n *node) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var entries []fuse.DirEntry
	if n.location().FS == "" {
		for _, c := range n.mount.connections() {
			entries = append(entries, fuse.DirEntry{Name: c.ID, Mode: mode(folder)})
		}
	} else {
		f, l, code := n.target(ctx)
		if code != 0 {
			return nil, code
		}
		list, err := f.List(ctx, l.Path)
		if err != nil {
			return nil, errno(err)
		}
		for _, e := range list {
			name := local.Decode(e.Name)
			if e.Kind == files.Other || name == "" || name == "." ||
				name == ".." || strings.ContainsAny(name, "/\x00") {
				continue
			}
			entries = append(entries, fuse.DirEntry{Name: name, Mode: mode(e)})
		}
	}
	return fs.NewListDirStream(entries), 0
}

func (n *node) Readlink(ctx context.Context) ([]byte, syscall.Errno) {
	e, code := n.entry(ctx, "")
	if code != 0 {
		return nil, code
	}
	l := n.location()
	target := local.Decode(e.Target)
	if !path.IsAbs(target) {
		target = path.Join(path.Dir(local.Decode(l.Path)), target)
	}
	return []byte(path.Join(n.mount.dir, l.FS, path.Clean(target))), 0
}

func (n *node) Mkdir(ctx context.Context, name string, perm uint32,
	out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	f, l, code := n.target(ctx)
	if code != 0 {
		return nil, code
	}
	p := path.Join(l.Path, local.Encode(name))
	perm &= 0777
	if err := f.Mkdir(ctx, p, perm); err != nil {
		return nil, errno(err)
	}
	err := f.SetAttributes(ctx, p, files.Attributes{Mode: &perm})
	if err != nil && files.CodeOf(err) != files.Unsupported {
		return nil, errno(err)
	}
	return n.Lookup(ctx, name, out)
}

func (n *node) Rename(ctx context.Context, name string, parent fs.InodeEmbedder,
	to string, flags uint32) syscall.Errno {
	f, l, code := n.target(ctx)
	if code != 0 {
		return code
	}
	dest := parent.(*node).location()
	if l.FS != dest.FS {
		return syscall.EXDEV
	}
	if flags & ^uint32(unix.RENAME_NOREPLACE) != 0 {
		return syscall.ENOTSUP
	}
	if child := n.GetChild(name); child != nil {
		node := child.Operations().(*node)
		node.mu.Lock()
		writer := node.writer
		node.mu.Unlock()
		if writer != nil {
			if code := writer.Flush(ctx); code != 0 {
				return code
			}
		}
	}
	from := path.Join(l.Path, local.Encode(name))
	return errno(f.Rename(ctx, from, path.Join(dest.Path, local.Encode(to)), flags == 0))
}

func (n *node) Unlink(ctx context.Context, name string) syscall.Errno {
	f, l, code := n.target(ctx)
	if code != 0 {
		return code
	}
	return errno(f.Remove(ctx, path.Join(l.Path, local.Encode(name))))
}

func (n *node) Rmdir(ctx context.Context, name string) syscall.Errno { return n.Unlink(ctx, name) }

func (n *node) Statfs(ctx context.Context, out *fuse.StatfsOut) syscall.Errno {
	f, l, code := n.target(ctx)
	if code != 0 {
		return code
	}
	s, err := f.Space(ctx, l.Path)
	if err != nil {
		return errno(err)
	}
	out.Bsize, out.Frsize, out.NameLen = 4096, 4096, 255
	out.Blocks = uint64(s.Total / 4096)
	out.Bavail = uint64(s.Free / 4096)
	out.Bfree = out.Bavail
	return 0
}
