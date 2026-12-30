package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/operations"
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
		req.Paths[i] = path.Clean(p)
	}
	for _, name := range req.Names {
		if req.Rights != api.Write || name == "" || name == "." || path.IsAbs(name) || name != path.Clean(name) ||
			!local.ValidPath("/"+name) {
			writeError(w, invalid)
			return
		}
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
	case "GET /v1/stat", "POST /v1/stats", "GET /v1/list", "GET /v1/space", "POST /v1/batch/list":
		return true
	case "GET /v1/content", "POST /v1/batch/get":
		return a.Rights == api.Read || a.Rights == api.ReadMove
	case "DELETE /v1/entry":
		return a.Rights == api.ReadMove
	case "POST /v1/sync", "GET /v1/partial", "PUT /v1/partial", "DELETE /v1/partial", "PUT /v1/content", "POST /v1/create",
		"POST /v1/mkdir", "POST /v1/symlink", "POST /v1/attributes",
		"POST /v1/batch/mkdir", "POST /v1/batch/attributes", "POST /v1/batch/put":
		return a.Rights == api.Write
	default:
		return false
	}
}

type ticketFS struct {
	access *peer.Access
	disk   *local.FS
}

func (f *ticketFS) allowed(name string) bool {
	if f.access.Names[name] {
		return true
	}
	if strings.Contains(name, " (") {
		for original := range f.access.Names {
			if operations.Numbered(original, name) {
				return true
			}
		}
	}
	return false
}

func (f *ticketFS) root(p string, tree bool) (*os.Root, string, error) {
	return f.resolve(p, tree, false)
}

func (f *ticketFS) resolve(p string, tree, metadata bool) (*os.Root, string, error) {
	base := p
	for !f.access.Paths[base] {
		if base == "/" || base == "." {
			return nil, "", unauthorized
		}
		base = path.Dir(base)
	}
	if len(f.access.Names) > 0 && p != base {
		rel := strings.TrimPrefix(p, strings.TrimSuffix(base, "/")+"/")
		name, _, _ := strings.Cut(rel, "/")
		if !f.allowed(name) {
			return f.nested(base, rel, tree, metadata)
		}
		// Links in a selected folder must stay inside that folder.
		base = path.Join(base, name)
	}
	raw := local.Decode(base)
	info, err := os.Lstat(raw)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", files.Wrap(p, err)
	}
	if info == nil || !info.IsDir() {
		if tree || p != base {
			return nil, "", unauthorized
		}
		root, err := os.OpenRoot(path.Dir(raw))
		return root, path.Base(raw), files.Wrap(p, err)
	}
	root, err := os.OpenRoot(raw)
	if err != nil {
		return nil, "", files.Wrap(p, err)
	}
	current, err := root.Stat(".")
	if err != nil || !os.SameFile(info, current) {
		root.Close()
		return nil, "", unauthorized
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(local.Decode(p), raw), "/")
	if rel == "" {
		rel = "."
	}
	return root, rel, nil
}

func (f *ticketFS) detail(dir *os.Root, rel, name string, card bool) (files.Details, error) {
	info, err := dir.Lstat(rel)
	if err != nil {
		return files.Details{}, files.Wrap(name, err)
	}
	if card {
		info = local.Kept(info, dir, rel)
	}
	e := f.disk.Entry(info)
	e.Name = name
	if e.Kind == files.Link {
		target, err := dir.Readlink(rel)
		if err != nil {
			return files.Details{}, files.Wrap(name, err)
		}
		e.Target = local.Encode(target)
	}
	st := info.Sys().(*syscall.Stat_t)
	d := files.Details{Entry: e,
		Owner: strconv.FormatUint(uint64(st.Uid), 10), Group: strconv.FormatUint(uint64(st.Gid), 10)}
	local.Identify(&d, info, dir, rel)
	return d, nil
}

func (f *ticketFS) Stat(ctx context.Context, p string) (files.Details, error) {
	root, rel, err := f.resolve(p, false, true)
	if err != nil {
		return files.Details{}, err
	}
	defer root.Close()
	info, err := f.detail(root, rel, path.Base(p), f.disk.OnCard(local.Decode(p)))
	if err == nil && info.Entry.Kind == files.Dir {
		err = f.disk.FolderMount(ctx, p, &info)
	}
	return info, err
}

func (f *ticketFS) List(ctx context.Context, p string) ([]files.Entry, error) {
	return f.list(ctx, p, false)
}

func (f *ticketFS) ListCompare(ctx context.Context, p string) ([]files.Entry, error) {
	return f.list(ctx, p, true)
}

func (f *ticketFS) list(ctx context.Context, p string, compare bool) ([]files.Entry, error) {
	if len(f.access.Names) > 0 && f.access.Paths[p] {
		return nil, unauthorized
	}
	root, rel, err := f.root(p, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var skip map[string]bool
	if compare {
		skip, err = f.disk.ComparisonSkips(ctx, p)
		if err != nil {
			return nil, err
		}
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
	folder := local.Decode(p)
	network, card := f.disk.NetworkMounts(ctx, folder), f.disk.OnCard(folder)
	out := make([]files.Entry, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if skip[name] {
			out = append(out, files.Entry{Name: local.Encode(name), Kind: files.Other})
			continue
		}
		if network[name] {
			out = append(out, files.Entry{Name: local.Encode(name), Kind: files.Dir})
			continue
		}
		d, err := f.detail(dir, name, local.Encode(name), card)
		if !compare && errors.Is(err, os.ErrNotExist) {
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
func (f *ticketFS) parent(p string, tree bool) (*os.File, string, error) {
	root, rel, err := f.root(p, tree)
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
	dir, name, err := f.parent(p, false)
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
	root, rel, err := f.root(p, false)
	if err != nil {
		return err
	}
	defer root.Close()
	if rel != "." {
		return files.Wrap(p, f.disk.Announce(root.Remove(rel), local.Decode(p)))
	}
	raw := local.Decode(p)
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
	return files.Wrap(p, f.disk.Announce(parent.Remove(path.Base(raw)), raw))
}

func (f *ticketFS) write(p string, tree bool, fn func(string) error) error {
	if len(f.access.Names) > 0 {
		if f.access.Paths[p] {
			return unauthorized
		}
		// A named file can have its own resumable part beside it.
		tree = false
	}
	dir, name, err := f.parent(p, tree)
	if err != nil {
		return err
	}
	defer dir.Close()
	err = fn("/proc/self/fd/" + strconv.Itoa(int(dir.Fd())) + "/" + local.Encode(name))
	if e, ok := errors.AsType[*files.Error](err); ok {
		return &files.Error{Code: e.Code, Path: p, Err: e.Err}
	}
	return err
}

func (f *ticketFS) Put(ctx context.Context, p string, r io.Reader, o files.PutOptions) error {
	// A ticket for a single path gives no right to remove a named sibling.
	if !o.Replace && f.access.Paths[p] && o.ValidStage() {
		o.Stage = ""
	}
	return f.write(p, o.Part != "" || o.Stage != "", func(at string) error { return f.disk.Put(ctx, at, r, o) })
}

func (f *ticketFS) Partial(ctx context.Context, p, part string) (n int64, err error) {
	err = f.write(p, true, func(at string) error {
		var e error
		n, e = f.disk.Partial(ctx, at, part)
		return e
	})
	return
}

func (f *ticketFS) TrimPartial(ctx context.Context, p, part string, keep int64) error {
	return f.write(p, true, func(at string) error { return f.disk.TrimPartial(ctx, at, part, keep) })
}

func (f *ticketFS) DropPartial(ctx context.Context, p, part string) error {
	return f.write(p, true, func(at string) error { return f.disk.DropPartial(ctx, at, part) })
}

func (f *ticketFS) Mkdir(ctx context.Context, p string, mode uint32) error {
	return f.write(p, false, func(at string) error { return f.disk.Mkdir(ctx, at, mode) })
}

func (f *ticketFS) Symlink(ctx context.Context, target, p string) error {
	return f.write(p, false, func(at string) error { return f.disk.Symlink(ctx, target, at) })
}

func (f *ticketFS) SetAttributes(ctx context.Context, p string, a files.Attributes) error {
	return f.write(p, false, func(at string) error { return f.disk.SetAttributes(ctx, at, a) })
}

func (f *ticketFS) Rename(context.Context, string, string, bool) error { return unauthorized }
func (f *ticketFS) folder(p string) (*os.File, error) {
	root, rel, err := f.resolve(p, true, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.OpenFile(rel, unix.O_DIRECTORY|unix.O_RDONLY, 0)
	return dir, files.Wrap(p, err)
}

func (f *ticketFS) OpenDisk(ctx context.Context, p string) (files.Disk, error) {
	return local.PinDisk(p, f.folder)
}

func (f *ticketFS) Space(ctx context.Context, p string) (files.Space, error) {
	dir, err := f.folder(p)
	if err != nil {
		return files.Space{}, err
	}
	defer dir.Close()
	var s unix.Statfs_t
	if err := unix.Fstatfs(int(dir.Fd()), &s); err != nil {
		return files.Space{}, err
	}
	return files.Space{
		Mount: p, Free: int64(s.Bavail) * int64(s.Bsize), Total: int64(s.Blocks) * int64(s.Bsize),
	}, nil
}
