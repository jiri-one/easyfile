package sftp

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	sftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type FS struct {
	client *sftp.Client
	ssh    *ssh.Client
	home   string
}

var _ files.FS = (*FS)(nil)

func (f *FS) Close() error { return f.ssh.Close() }
func (f *FS) Places(context.Context) ([]api.Place, error) {
	return []api.Place{{Path: f.home, Kind: api.Home}, {Path: "/", Kind: api.Root}}, nil
}

func wrap(p string, err error) error {
	if err == nil {
		return nil
	}
	if e, ok := errors.AsType[*sftp.StatusError](err); ok {
		switch e.FxCode() {
		case sftp.ErrSSHFxNoConnection, sftp.ErrSSHFxConnectionLost:
			return &files.Error{Code: files.Offline, Path: p, Err: err}
		case sftp.ErrSSHFxOpUnsupported:
			return files.Wrap(p, errors.ErrUnsupported)
		}
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, sftp.ErrSSHFxConnectionLost) {
		return &files.Error{Code: files.Offline, Path: p, Err: err}
	}
	return files.Wrap(p, err)
}

func kind(m os.FileMode) files.Kind {
	switch {
	case m.IsDir():
		return files.Dir
	case m.IsRegular():
		return files.File
	case m&os.ModeSymlink != 0:
		return files.Link
	default:
		return files.Other
	}
}

func (f *FS) entry(p string, i os.FileInfo) files.Entry {
	e := files.Entry{Name: local.Encode(i.Name()), Kind: kind(i.Mode()), Mode: uint32(i.Mode().Perm()), Size: i.Size(), Modified: i.ModTime().UnixNano()}
	if e.Kind == files.Link {
		link, _ := f.client.ReadLink(p)
		e.Target = local.Encode(link)
		if to, err := f.client.Stat(p); err == nil {
			e.TargetKind = kind(to.Mode())
		}
	}
	return e
}

func (f *FS) List(ctx context.Context, p string) ([]files.Entry, error) {
	dir := local.Decode(p)
	names, err := f.client.ReadDirContext(ctx, dir)
	if err != nil {
		return nil, wrap(p, err)
	}
	out := make([]files.Entry, 0, len(names))
	for _, i := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if path.Base(i.Name()) != i.Name() || i.Name() == "." || i.Name() == ".." {
			return nil, &files.Error{Code: files.Invalid}
		}
		out = append(out, f.entry(path.Join(dir, i.Name()), i))
	}
	return out, nil
}

func (f *FS) Stat(ctx context.Context, p string) (files.Details, error) {
	i, err := f.client.Lstat(local.Decode(p))
	if err != nil {
		return files.Details{}, wrap(p, err)
	}
	s := i.Sys().(*sftp.FileStat)
	return files.Details{Entry: f.entry(local.Decode(p), i), Owner: strconv.FormatUint(uint64(s.UID), 10), Group: strconv.FormatUint(uint64(s.GID), 10)}, nil
}

type reader struct {
	*sftp.File
	ctx  context.Context
	path string
}

func (r *reader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.File.Read(buf)
	if err != io.EOF {
		err = wrap(r.path, err)
	}
	return n, err
}

func (f *FS) Open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	r, err := f.client.Open(local.Decode(p))
	if err != nil {
		return nil, wrap(p, err)
	}
	if _, err := r.Seek(offset, io.SeekStart); err != nil {
		r.Close()
		return nil, wrap(p, err)
	}
	return &reader{r, ctx, p}, nil
}

func (f *FS) Partial(ctx context.Context, p, part string) (int64, error) {
	tmp, err := remote.PartialName(local.Decode(p), part)
	if err != nil {
		return 0, err
	}
	i, err := f.client.Lstat(tmp)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, wrap(p, err)
	}
	if !i.Mode().IsRegular() {
		return 0, &files.Error{Code: files.Invalid, Path: p}
	}
	return i.Size(), nil
}
func (f *FS) DropPartial(ctx context.Context, p, part string) error {
	tmp, err := remote.PartialName(local.Decode(p), part)
	if err != nil {
		return err
	}
	err = f.client.Remove(tmp)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return wrap(p, err)
}

func (f *FS) Put(ctx context.Context, p string, r io.Reader, o files.PutOptions) error {
	tmp, err := remote.UploadName(local.Decode(p), o)
	if err != nil {
		return err
	}
	flags := os.O_WRONLY
	if o.Offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	} else {
		n, err := f.Partial(ctx, p, o.Part)
		if err != nil {
			return err
		}
		if n != o.Offset {
			return &files.Error{Code: files.Invalid, Path: p}
		}
	}
	out, err := f.client.OpenFile(tmp, flags)
	if err != nil {
		return wrap(p, err)
	}
	if o.Part == "" {
		defer f.client.Remove(tmp)
	}
	if o.Offset > 0 {
		_, err = out.Seek(o.Offset, io.SeekStart)
	}
	var n int64
	if err == nil {
		if o.Part == "" {
			n, err = out.ReadFromWithConcurrency(r, 16)
		} else {
			// A resumable prefix must not contain holes from out-of-order writes.
			n, err = out.ReadFrom(r)
		}
	}
	if err == nil && o.Size >= 0 && n+o.Offset != o.Size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = ctx.Err()
	}
	if _, ok := f.client.HasExtension("fsync@openssh.com"); err == nil && ok {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if o.Offset == 0 && n == 0 {
			f.client.Remove(tmp)
		}
		return wrap(p, err)
	}
	if err = f.SetAttributes(ctx, local.Encode(tmp), o.Attributes); err != nil {
		return err
	}
	return f.Rename(ctx, local.Encode(tmp), p, o.Replace)
}

func (f *FS) Mkdir(ctx context.Context, p string) error {
	return wrap(p, f.client.Mkdir(local.Decode(p)))
}
func (f *FS) Symlink(ctx context.Context, target, p string) error {
	return wrap(p, f.client.Symlink(local.Decode(target), local.Decode(p)))
}
func (f *FS) Remove(ctx context.Context, p string) error {
	return wrap(p, f.client.Remove(local.Decode(p)))
}
func (f *FS) Rename(ctx context.Context, from, to string, replace bool) error {
	src, dst := local.Decode(from), local.Decode(to)
	if replace {
		if _, ok := f.client.HasExtension("posix-rename@openssh.com"); ok {
			return wrap(to, f.client.PosixRename(src, dst))
		}
	}
	if _, err := f.client.Lstat(dst); err == nil {
		if replace {
			return files.Wrap(to, errors.ErrUnsupported)
		}
		return files.Wrap(to, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return wrap(to, err)
	}
	return wrap(to, f.client.Rename(src, dst))
}
func (f *FS) SetAttributes(ctx context.Context, p string, a files.Attributes) error {
	if a.Mode == nil && a.Modified == nil {
		return nil
	}
	name := local.Decode(p)
	i, err := f.client.Lstat(name)
	if err != nil {
		return wrap(p, err)
	}
	if i.Mode()&os.ModeSymlink != 0 {
		return files.Wrap(p, errors.ErrUnsupported)
	}
	if a.Mode != nil {
		if *a.Mode > 0777 {
			return &files.Error{Code: files.Invalid, Path: p}
		}
		if err := f.client.Chmod(name, os.FileMode(*a.Mode)); err != nil {
			return wrap(p, err)
		}
	}
	if a.Modified != nil {
		atime := time.Unix(int64(i.Sys().(*sftp.FileStat).Atime), 0)
		return wrap(p, f.client.Chtimes(name, atime, time.Unix(0, *a.Modified)))
	}
	return nil
}
func (f *FS) Space(ctx context.Context, p string) (files.Space, error) {
	if _, ok := f.client.HasExtension("statvfs@openssh.com"); !ok {
		return files.Space{}, files.Wrap(p, errors.ErrUnsupported)
	}
	s, err := f.client.StatVFS(local.Decode(p))
	if err != nil {
		return files.Space{}, wrap(p, err)
	}
	return files.Space{Mount: "/", Type: "sftp", Free: int64(s.Bavail * s.Frsize), Total: int64(s.TotalSpace())}, nil
}

func (f *FS) Wait() { f.ssh.Wait() }
