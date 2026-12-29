// SPDX-License-Identifier: GPL-3.0-or-later
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
)

var (
	owner   = flag.Bool("foreign", false, "show all files as owned by another user")
	pause   = flag.Int64("pause", 0, "pause after this many bytes, then read the next interval from stdin")
	writing sync.Mutex
	paused  chan struct{}
	hold    = flag.Bool("hold", false, "leave writes unanswered during a pause, an SFTP server would not repeat them")
	refuse  = flag.Bool("refuse", false, "refuse modes, times, attributes, links and rename flags")
	round   = flag.Duration("round", 0, "round times down, FAT keeps 2s")
	instant = flag.Bool("sync", false, "mount with the option sync")
	fold    = flag.Bool("fold", false, "find names in any case, as shared storage on Android does")
	cached  = flag.Bool("cache", false, "keep writes in the kernel until a flush, as shared storage on Android does")
	damaged = flag.Duration("damaged", 0, "fail reads of a file named damaged after this time, from 1 MiB on")
	lost    = flag.Bool("lost", false, "lose a file named lost and report it to fsync alone, as a disk below FUSE does")
)

var foreign = fuse.Owner{Uid: 4242, Gid: 4242}

type node struct{ fs.LoopbackNode }

func (n *node) mask(a *fuse.Attr) {
	if *owner {
		a.Owner = foreign
	}
	if *round > 0 {
		t := time.Unix(int64(a.Mtime), int64(a.Mtimensec)).Truncate(*round)
		a.Mtime, a.Mtimensec = uint64(t.Unix()), uint32(t.Nanosecond())
	}
}

func (n *node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if *fold {
		entries, err := os.ReadDir(filepath.Join(n.RootData.Path, n.Path(n.Root())))
		if err != nil {
			return nil, fs.ToErrno(err)
		}
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), name) {
				name = entry.Name()
			}
		}
	}
	inode, errno := n.LoopbackNode.Lookup(ctx, name, out)
	n.mask(&out.Attr)
	return inode, errno
}

func (n *node) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	inode, errno := n.LoopbackNode.Mkdir(ctx, name, mode, out)
	if errno == 0 {
		log.Printf("directory mode %o", out.Mode&0777)
	}
	n.mask(&out.Attr)
	return inode, errno
}

func (n *node) Create(ctx context.Context, name string, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	inode, file, more, errno := n.LoopbackNode.Create(ctx, name, flags, mode, out)
	n.mask(&out.Attr)
	return inode, file, more, errno
}

func (n *node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	file, mode, errno := n.LoopbackNode.Open(ctx, flags)
	if *damaged > 0 {
		// Reading ahead would repeat every failure.
		mode |= fuse.FOPEN_DIRECT_IO
	}
	return file, mode, errno
}

func (n *node) Read(ctx context.Context, file fs.FileHandle, data []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	if *damaged > 0 && off >= 1<<20 && filepath.Base(n.Path(n.Root())) == "damaged" {
		time.Sleep(*damaged)
		return nil, syscall.EIO
	}
	return file.(fs.FileReader).Read(ctx, data, off)
}

// A pause keeps the copy in flight even on a very fast disk.
func (n *node) Write(ctx context.Context, file fs.FileHandle, data []byte, off int64) (uint32, syscall.Errno) {
	writing.Lock()
	for paused != nil {
		wait := paused
		writing.Unlock()
		if !*cached && !*hold {
			// An unanswered write would hold up fsync of the same file. A living program repeats
			// this one, and one that was killed loses it as in a power cut.
			time.Sleep(10 * time.Millisecond)
			return 0, syscall.EINTR
		}
		<-wait
		writing.Lock()
	}
	defer writing.Unlock()
	count, err := file.(fs.FileWriter).Write(ctx, data, off)
	if *pause > 0 {
		*pause -= int64(count)
		if *pause <= 0 {
			paused = make(chan struct{})
			fmt.Println("paused")
			go resume()
		}
	}
	return count, err
}

func resume() {
	var next int64
	if _, err := fmt.Scan(&next); err != nil {
		log.Fatal(err)
	}
	writing.Lock()
	defer writing.Unlock()
	*pause = next
	close(paused)
	paused = nil
}

func (n *node) Fsync(ctx context.Context, file fs.FileHandle, flags uint32) syscall.Errno {
	if *lost && strings.HasPrefix(filepath.Base(n.Path(n.Root())), ".lost.") {
		return syscall.EIO
	}
	if saved, ok := file.(fs.FileFsyncer); ok {
		return saved.Fsync(ctx, flags)
	}
	return 0
}

func (n *node) Symlink(ctx context.Context, target, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if *refuse {
		return nil, syscall.EPERM
	}
	inode, errno := n.LoopbackNode.Symlink(ctx, target, name, out)
	n.mask(&out.Attr)
	return inode, errno
}

func (n *node) Link(ctx context.Context, target fs.InodeEmbedder, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	return nil, syscall.EPERM
}

func (n *node) Tmpfile(ctx context.Context, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	return nil, nil, 0, syscall.EOPNOTSUPP
}

func (n *node) Statx(ctx context.Context, f fs.FileHandle, flags, mask uint32, out *fuse.StatxOut) syscall.Errno {
	return syscall.ENOSYS
}

func (n *node) Access(ctx context.Context, mask uint32) syscall.Errno { return 0 }

func (n *node) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	errno := n.LoopbackNode.Getattr(ctx, f, out)
	n.mask(&out.Attr)
	return errno
}

func (n *node) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if *refuse && in.Valid&(fuse.FATTR_MODE|fuse.FATTR_ATIME|fuse.FATTR_MTIME|fuse.FATTR_UID|fuse.FATTR_GID) != 0 {
		return syscall.EPERM
	}
	errno := n.LoopbackNode.Setattr(ctx, f, in, out)
	if errno == 0 && out.Mode&syscall.S_IFMT == syscall.S_IFDIR && in.Valid&fuse.FATTR_MODE != 0 {
		log.Printf("directory mode %o", out.Mode&0777)
	}
	n.mask(&out.Attr)
	return errno
}

func (n *node) Setxattr(ctx context.Context, name string, data []byte, flags uint32) syscall.Errno {
	if *refuse {
		return syscall.EOPNOTSUPP
	}
	return n.LoopbackNode.Setxattr(ctx, name, data, flags)
}

func (n *node) Rename(ctx context.Context, name string, parent fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	if *refuse && flags != 0 {
		return syscall.EINVAL
	}
	return n.LoopbackNode.Rename(ctx, name, parent, newName, flags)
}

func main() {
	flag.Parse()
	var st syscall.Stat_t
	if err := syscall.Stat(flag.Arg(0), &st); err != nil {
		log.Fatal(err)
	}
	root := &fs.LoopbackRoot{Path: flag.Arg(0), Dev: uint64(st.Dev)}
	root.NewNode = func(root *fs.LoopbackRoot, _ *fs.Inode, _ string, _ *syscall.Stat_t) fs.InodeEmbedder {
		return &node{fs.LoopbackNode{RootData: root}}
	}
	root.RootNode = root.NewNode(root, nil, "", nil)
	short := 50 * time.Millisecond
	options := fuse.MountOptions{FsName: "foreign", Name: "foreign"}
	if *instant {
		options.Options = []string{"sync"}
	}
	if *cached {
		options.ExtraCapabilities = fuse.CAP_WRITEBACK_CACHE
	}
	server, err := fs.Mount(flag.Arg(1), root.RootNode, &fs.Options{
		AttrTimeout: &short, EntryTimeout: &short, MountOptions: options,
	})
	if err != nil {
		log.Fatal(err)
	}
	server.Wait()
}
