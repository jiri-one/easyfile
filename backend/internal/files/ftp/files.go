package ftp

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	ftp "github.com/jlaffaye/ftp"
)

var _ files.FS = (*FS)(nil)

func (f *FS) Places(context.Context) ([]api.Place, error) {
	return []api.Place{{Path: f.home, Kind: api.Home}, {Path: "/", Kind: api.Root}}, nil
}

func entry(i *ftp.Entry) files.Entry {
	e := files.Entry{Name: local.Encode(i.Name), Size: int64(i.Size), Kind: files.File, Mode: 0644}
	if !i.Time.IsZero() {
		e.Modified = i.Time.UnixNano()
	}
	switch i.Type {
	case ftp.EntryTypeLink:
		e.Kind = files.Link
		e.Target = local.Encode(i.Target)
	case ftp.EntryTypeFolder:
		e.Kind = files.Dir
		e.Mode = 0755
	}
	return e
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\r\n\x00")
}

func rawList(c *session, dir string) ([]*ftp.Entry, error) {
	limit := &listingConn{}
	c.listing = limit
	entries, err := c.List(dir)
	c.listing = nil
	if limit.exceeded {
		return nil, &files.Error{Code: files.Invalid, Path: dir, Err: errors.New("FTP listing too large")}
	}
	return entries, err
}

func hasDot(entries []*ftp.Entry) bool {
	return slices.ContainsFunc(entries, func(e *ftp.Entry) bool { return e.Name == "." })
}

func list(c *session, dir string) ([]*ftp.Entry, error) {
	if c.IsTimePreciseInList() {
		return rawList(c, dir)
	}
	if !c.probed {
		// An unreadable folder can look empty, so probe the login folder.
		entries, err := rawList(c, "-a")
		if err != nil {
			switch files.CodeOf(wrap(dir, err)) {
			case files.Unsupported, files.NotFound, files.Denied:
			default:
				return nil, err
			}
		}
		c.probed, c.listAll = true, err == nil && hasDot(entries)
	}
	arg := dir
	if c.listAll {
		arg = "-a " + dir
	}
	entries, err := rawList(c, arg)
	if c.listAll && err == nil && !hasDot(entries) {
		return nil, &files.Error{Code: files.Denied, Path: dir}
	}
	if err != nil || !c.IsGetTimeSupported() {
		return entries, err
	}
	// LIST sometimes uses local time, but MDTM always uses UTC.
	for _, e := range entries {
		if e.Type != ftp.EntryTypeFile || e.Time.Hour() == 0 && e.Time.Minute() == 0 || !validName(e.Name) {
			continue
		}
		utc, err := c.GetTime(path.Join(dir, e.Name))
		if err != nil {
			break
		}
		delta := utc.Sub(e.Time).Round(15 * time.Minute)
		if delta != 0 && delta.Abs() <= 14*time.Hour {
			for _, i := range entries {
				i.Time = i.Time.Add(delta)
			}
		}
		break
	}
	return entries, nil
}

func (f *FS) HasMLSD() bool { return f.mlsd }

func (f *FS) List(ctx context.Context, p string) ([]files.Entry, error) {
	out := []files.Entry{}
	err := f.do(ctx, p, func(c *session) error {
		l, err := list(c, local.Decode(p))
		if err != nil {
			return err
		}
		for _, i := range l {
			if i.Name == "." || i.Name == ".." {
				continue
			}
			if !validName(i.Name) {
				return &files.Error{Code: files.Invalid}
			}
			out = append(out, entry(i))
		}
		return nil
	})
	return out, err
}

func stat(c *session, p string) (files.Entry, error) {
	if p == "/" {
		return files.Entry{Kind: files.Dir, Name: "/", Mode: 0755}, nil
	}
	if i, err := c.GetEntry(p); err == nil {
		i.Name = path.Base(p)
		return entry(i), nil
	}
	list, err := list(c, path.Dir(p))
	if err != nil {
		return files.Entry{}, err
	}
	for _, i := range list {
		if i.Name == path.Base(p) {
			return entry(i), nil
		}
	}
	return files.Entry{}, os.ErrNotExist
}

func (f *FS) Stat(ctx context.Context, p string) (d files.Details, err error) {
	err = f.do(ctx, p, func(c *session) error {
		var e error
		d.Entry, e = stat(c, local.Decode(p))
		return e
	})
	return
}

type reader struct {
	*ftp.Response
	remaining int64
	once      sync.Once
	finish    func(error)
	path      string
	err       error
	stop      func() bool
}

func (r *reader) Close() error {
	r.once.Do(func() {
		r.stop()
		err := r.Response.Close()
		r.finish(err)
		r.err = wrap(r.path, err)
	})
	return r.err
}

func (r *reader) Read(b []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n, err := r.Response.Read(b)
	r.remaining -= int64(n)
	if err == io.EOF || r.remaining == 0 {
		if e := r.Close(); e != nil {
			return n, e
		}
	} else if err != nil {
		return n, wrap(r.path, err)
	}
	return n, err
}

func (f *FS) beginDownload(ctx context.Context) error {
	select {
	case f.download <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *FS) Open(ctx context.Context, p string, offset int64) (io.ReadCloser, error) {
	if offset < 0 {
		return nil, &files.Error{Code: files.Invalid}
	}
	if err := f.beginDownload(ctx); err != nil {
		return nil, err
	}
	f.discardIdle()
	c, err := f.acquire(ctx)
	if err != nil {
		<-f.download
		return nil, err
	}
	finish := func(err error) { f.release(c, err); <-f.download }
	size, err := c.FileSize(local.Decode(p))
	if err != nil {
		e, err := stat(c, local.Decode(p))
		if err != nil {
			finish(err)
			return nil, wrap(p, err)
		}
		size = e.Size
	}
	if offset >= size {
		finish(nil)
		return io.NopCloser(strings.NewReader("")), nil
	}
	res, err := c.RetrFrom(local.Decode(p), uint64(offset))
	if err != nil {
		finish(err)
		return nil, wrap(p, err)
	}
	return &reader{
		Response: res, finish: finish, path: p, remaining: size - offset,
		stop: context.AfterFunc(ctx, func() { res.SetDeadline(time.Now()) }),
	}, nil
}

type download struct {
	*ftp.Response
	conn   *session
	path   string
	next   int64
	expire *time.Timer
}

func (f *FS) discard(d *download) {
	d.expire.Stop()
	f.release(d.conn, d.Close())
}

func (f *FS) discardIdle() {
	select {
	case d := <-f.idle:
		f.discard(d)
	default:
	}
}

func (f *FS) resume(ctx context.Context, p string, off int64) (*download, error) {
	select {
	case d := <-f.idle:
		if d.path == p && d.next == off {
			d.expire.Stop()
			return d, nil
		}
		f.discard(d)
	default:
	}
	c, err := f.acquire(ctx)
	if err != nil {
		return nil, err
	}
	resp, err := c.RetrFrom(local.Decode(p), uint64(off))
	if err != nil {
		f.release(c, err)
		return nil, wrap(p, err)
	}
	return &download{Response: resp, conn: c, path: p}, nil
}

// The next sequential read can reuse RETR until another request needs the connection.
func (f *FS) park(d *download) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return false
	}
	d.expire = time.AfterFunc(25*time.Millisecond, f.discardIdle)
	f.idle <- d
	return true
}

func (f *FS) ReadRange(ctx context.Context, p string, b []byte, off, size int64) error {
	if off < 0 || off > size || int64(len(b)) > size-off {
		return &files.Error{Code: files.Invalid}
	}
	if err := f.beginDownload(ctx); err != nil {
		return err
	}
	defer func() { <-f.download }()
	d, err := f.resume(ctx, p, off)
	if err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { d.SetDeadline(time.Now()) })
	_, err = io.ReadFull(d, b)
	stop()
	if ctx.Err() != nil {
		d.conn.Quit()
		d.Close()
		f.release(nil, nil)
		return ctx.Err()
	}
	d.next = off + int64(len(b))
	if err == nil && d.next < size && f.park(d) {
		return nil
	}
	end := d.Close()
	f.release(d.conn, end)
	if err != nil {
		return wrap(p, err)
	}
	return wrap(p, end)
}

func partial(c *session, tmp string) (int64, error) {
	n, err := c.FileSize(tmp)
	if err == nil {
		return n, nil
	}
	e, err := stat(c, tmp)
	if files.CodeOf(wrap(tmp, err)) == files.NotFound {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if e.Kind != files.File {
		return 0, &files.Error{Code: files.Invalid}
	}
	return e.Size, nil
}

func (f *FS) Partial(ctx context.Context, p, part string) (n int64, err error) {
	tmp, err := remote.PartialName(local.Decode(p), part)
	if err != nil {
		return 0, err
	}
	err = f.do(ctx, p, func(c *session) error {
		var e error
		n, e = partial(c, tmp)
		return e
	})
	return
}

func (f *FS) DropPartial(ctx context.Context, p, part string) error {
	tmp, err := remote.PartialName(local.Decode(p), part)
	if err != nil {
		return err
	}
	err = f.do(ctx, p, func(c *session) error { return c.Delete(tmp) })
	if files.CodeOf(err) == files.NotFound {
		return nil
	}
	return err
}

func rename(c *session, src, dst string, replace string) error {
	if replace == "" {
		_, err := stat(c, dst)
		if err == nil {
			return os.ErrExist
		}
		if files.CodeOf(wrap(dst, err)) != files.NotFound {
			return err
		}
		if !c.IsTimePreciseInList() {
			_, err := c.FileSize(dst)
			if err == nil {
				return os.ErrExist
			}
			if code := files.CodeOf(wrap(dst, err)); code != files.NotFound && code != files.Unsupported {
				return err
			}
		}
	} else if replace != "*" {
		e, err := stat(c, dst)
		if err != nil && files.CodeOf(wrap(dst, err)) != files.NotFound {
			return err
		}
		if err != nil || !(files.Details{Entry: e}).MatchesIdentity(replace) {
			return os.ErrExist
		}
	}
	return c.Rename(src, dst)
}

func (f *FS) Put(ctx context.Context, p string, r io.Reader, o files.PutOptions) error {
	tmp, err := remote.UploadName(local.Decode(p), o)
	if err != nil {
		return err
	}
	// A same-server copy must finish RETR before it can borrow the only connection for STOR.
	if len(f.download) != 0 {
		if f.StateDir != "" {
			if err := os.MkdirAll(f.StateDir, 0700); err != nil {
				return files.Wrap(p, err)
			}
		}
		spool, err := os.CreateTemp(f.StateDir, "easyfile-ftp-*")
		if err != nil {
			return files.Wrap(p, err)
		}
		defer spool.Close()
		if err := os.Remove(spool.Name()); err != nil {
			return files.Wrap(p, err)
		}
		n, err := io.Copy(spool, r)
		if err != nil {
			return files.Wrap(p, err)
		}
		r = io.NewSectionReader(spool, 0, n)
	}
	return f.do(ctx, p, func(c *session) error {
		if o.Part != "" {
			n, err := partial(c, tmp)
			if err != nil {
				return err
			}
			if n != o.Offset {
				return &files.Error{Code: files.Invalid}
			}
		} else {
			if o.Stage != "" {
				// Some servers leave the tail of a longer upload after STOR.
				if err := c.Delete(tmp); err != nil && files.CodeOf(wrap(tmp, err)) != files.NotFound {
					return err
				}
			}
			defer c.Delete(tmp)
		}
		if err := c.StorFrom(tmp, remote.UploadReader{Reader: r}, uint64(o.Offset)); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if o.Size >= 0 {
			n, err := partial(c, tmp)
			if err != nil {
				return err
			}
			if n != o.Size {
				return io.ErrUnexpectedEOF
			}
		}
		if o.Modified != nil && c.IsSetTimeSupported() {
			err := c.SetTime(tmp, time.Unix(0, *o.Modified))
			if err != nil && files.CodeOf(wrap(p, err)) != files.Unsupported {
				return err
			}
		}
		return rename(c, tmp, local.Decode(p), files.Replacement(ctx, o.Replace))
	})
}

func (f *FS) Mkdir(ctx context.Context, p string, _ uint32) error {
	return f.do(ctx, p, func(c *session) error { return c.MakeDir(local.Decode(p)) })
}

func (f *FS) Rename(ctx context.Context, from, to string, replace bool) error {
	return f.do(ctx, to, func(c *session) error {
		return rename(c, local.Decode(from), local.Decode(to), files.Replacement(ctx, replace))
	})
}

func (f *FS) Remove(ctx context.Context, p string) error {
	return f.do(ctx, p, func(c *session) error {
		name := local.Decode(p)
		e, err := stat(c, name)
		if err != nil {
			return err
		}
		if e.Kind == files.Dir {
			return c.RemoveDir(name)
		}
		return c.Delete(name)
	})
}

func (f *FS) SetAttributes(ctx context.Context, p string, a files.Attributes) error {
	if a.Modified == nil {
		return files.Wrap(p, errors.ErrUnsupported)
	}
	return f.do(ctx, p, func(c *session) error {
		if !c.IsSetTimeSupported() {
			if a.Mode != nil {
				return nil
			}
			return errors.ErrUnsupported
		}
		err := c.SetTime(local.Decode(p), time.Unix(0, *a.Modified))
		if err != nil && a.Mode != nil && files.CodeOf(wrap(p, err)) != files.Offline {
			// MFMT can be limited to regular files.
			if e, statErr := stat(c, local.Decode(p)); statErr == nil && e.Kind == files.Dir {
				return nil
			}
		}
		return err
	})
}

func (f *FS) Space(ctx context.Context, p string) (files.Space, error) {
	return files.Space{}, files.Wrap(p, errors.ErrUnsupported)
}

func (f *FS) Symlink(ctx context.Context, target, p string) error {
	return files.Wrap(p, errors.ErrUnsupported)
}
