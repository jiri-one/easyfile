package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/peer"
	"golang.org/x/sys/unix"
)

var unauthorized = &files.Error{Code: files.Unauthorized}

func (s *Server) tickets(w http.ResponseWriter, r *http.Request) {
	owner := Machine(r.Context())
	if r.Method == "DELETE" {
		if err := s.Identity.Revoke(owner, r.PathValue("id")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var req api.TicketRequest
	if !decode(w, r, &req) {
		return
	}
	for i, p := range req.Paths {
		if !local.ValidPath(p) {
			writeError(w, invalid)
			return
		}
		req.Paths[i] = local.Decode(path.Clean(p))
	}
	t, err := s.Identity.Issue(owner, req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, t)
}

func permits(a *peer.Access, r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/stat", "GET /v1/list":
		return true
	case "GET /v1/content":
		return a.Rights == api.Read || a.Rights == api.ReadMove
	case "DELETE /v1/entry":
		return a.Rights == api.ReadMove
	case "GET /v1/partial", "DELETE /v1/partial", "PUT /v1/content", "POST /v1/create",
		"POST /v1/mkdir", "POST /v1/symlink", "POST /v1/attributes":
		return a.Rights == api.Write
	default:
		return false
	}
}

type ticketFS struct {
	access *peer.Access
	disk   *local.FS
}

func detail(dir *os.Root, rel, name string) (files.Details, error) {
	info, err := dir.Lstat(rel)
	if err != nil {
		return files.Details{}, files.Wrap(name, err)
	}
	st := info.Sys().(*syscall.Stat_t)
	e := files.Entry{Name: name, Mode: uint32(info.Mode().Perm()), Size: info.Size(), Modified: info.ModTime().UnixNano()}
	switch {
	case info.IsDir():
		e.Kind = files.Dir
	case info.Mode().IsRegular():
		e.Kind = files.File
	case info.Mode()&os.ModeSymlink != 0:
		target, err := dir.Readlink(rel)
		if err != nil {
			return files.Details{}, files.Wrap(name, err)
		}
		e.Kind, e.Target = files.Link, local.Encode(target)
	default:
		e.Kind = files.Other
	}
	return files.Details{Entry: e, Inode: st.Ino,
		Owner: strconv.FormatUint(uint64(st.Uid), 10), Group: strconv.FormatUint(uint64(st.Gid), 10)}, nil
}

func (f *ticketFS) Stat(ctx context.Context, p string) (files.Details, error) {
	root, rel, err := f.access.Root(local.Decode(p))
	if err != nil {
		return files.Details{}, err
	}
	defer root.Close()
	return detail(root, rel, path.Base(p))
}

func (f *ticketFS) List(ctx context.Context, p string) ([]files.Entry, error) {
	raw := local.Decode(p)
	root, rel, err := f.access.Root(raw)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if !f.access.Tree(raw) {
		return nil, unauthorized
	}
	dir, err := root.OpenRoot(rel)
	if err != nil {
		return nil, files.Wrap(p, err)
	}
	defer dir.Close()
	file, err := dir.Open(".")
	if err != nil {
		return nil, files.Wrap(p, err)
	}
	defer file.Close()
	names, err := file.Readdirnames(-1)
	if err != nil {
		return nil, files.Wrap(p, err)
	}
	out := make([]files.Entry, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d, err := detail(dir, name, local.Encode(name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, d.Entry)
	}
	return out, nil
}

// Pin the parent through the atomic rename, even when another process swaps a link.
func (f *ticketFS) parent(p string) (*os.File, string, error) {
	raw := local.Decode(p)
	root, rel, err := f.access.Root(raw)
	if err != nil {
		return nil, "", err
	}
	defer root.Close()
	dir, err := root.OpenFile(path.Dir(rel), unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, "", files.Wrap(p, err)
	}
	return dir, path.Base(rel), nil
}

func (f *ticketFS) Open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	dir, name, err := f.parent(p)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	flags := unix.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Openat(int(dir.Fd()), name, flags, 0)
	if err != nil {
		return nil, files.Wrap(p, err)
	}
	file := os.NewFile(uintptr(fd), name)
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.ErrUnsupported
	}
	if err == nil && offset != 0 {
		_, err = file.Seek(offset, io.SeekStart)
	}
	if err != nil {
		file.Close()
		return nil, files.Wrap(p, err)
	}
	return file, nil
}

func (f *ticketFS) Remove(ctx context.Context, p string) error {
	raw := local.Decode(p)
	root, rel, err := f.access.Root(raw)
	if err != nil {
		return err
	}
	defer root.Close()
	if rel != "." {
		return files.Wrap(p, root.Remove(rel))
	}
	if raw == "/" {
		return unauthorized
	}
	parent, err := os.OpenRoot(path.Dir(raw))
	if err != nil {
		return files.Wrap(p, err)
	}
	defer parent.Close()
	want, err := root.Stat(".")
	if err != nil {
		return files.Wrap(p, err)
	}
	got, err := parent.Lstat(path.Base(raw))
	if err != nil || !os.SameFile(want, got) {
		return unauthorized
	}
	return files.Wrap(p, parent.Remove(path.Base(raw)))
}

func (f *ticketFS) write(p string, fn func(string) error) error {
	dir, name, err := f.parent(p)
	if err != nil {
		return err
	}
	defer dir.Close()
	return fn("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())) + "/" + local.Encode(name))
}

func (f *ticketFS) Put(ctx context.Context, p string, r io.Reader, o files.PutOptions) error {
	if o.Part != "" && !f.access.Tree(local.Decode(p)) {
		return unauthorized
	}
	return f.write(p, func(at string) error { return f.disk.Put(ctx, at, r, o) })
}
func (f *ticketFS) Partial(ctx context.Context, p, part string) (n int64, err error) {
	if !f.access.Tree(local.Decode(p)) {
		return 0, unauthorized
	}
	err = f.write(p, func(at string) error {
		var e error
		n, e = f.disk.Partial(ctx, at, part)
		return e
	})
	return
}
func (f *ticketFS) DropPartial(ctx context.Context, p, part string) error {
	if !f.access.Tree(local.Decode(p)) {
		return unauthorized
	}
	return f.write(p, func(at string) error { return f.disk.DropPartial(ctx, at, part) })
}
func (f *ticketFS) Mkdir(ctx context.Context, p string) error {
	return f.write(p, func(at string) error { return f.disk.Mkdir(ctx, at) })
}
func (f *ticketFS) Symlink(ctx context.Context, target, p string) error {
	return f.write(p, func(at string) error { return f.disk.Symlink(ctx, target, at) })
}
func (f *ticketFS) SetAttributes(ctx context.Context, p string, a files.Attributes) error {
	return f.write(p, func(at string) error { return f.disk.SetAttributes(ctx, at, a) })
}
func (f *ticketFS) Rename(context.Context, string, string, bool) error { return unauthorized }
func (f *ticketFS) Space(ctx context.Context, p string) (files.Space, error) {
	root, rel, err := f.access.Root(local.Decode(p))
	if err != nil {
		return files.Space{}, err
	}
	defer root.Close()
	dir, err := root.OpenFile(rel, unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		return files.Space{}, err
	}
	defer dir.Close()
	var s unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &s); err != nil {
		return files.Space{}, err
	}
	return files.Space{Mount: p, Free: int64(s.Bavail) * int64(s.Bsize), Total: int64(s.Blocks) * int64(s.Bsize)}, nil
}
