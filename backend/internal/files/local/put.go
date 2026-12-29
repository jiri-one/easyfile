package local

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

func partName(path, part string) (string, error) {
	if err := check(path); err != nil {
		return "", err
	}
	if part == "" || strings.ContainsAny(part, "/\x00") || len(part) > 128 || part == ".." || part == "." {
		return "", files.Wrap(path, unix.EINVAL)
	}
	dir, base := filepath.Split(Decode(path))
	name := "." + base + "." + part + ".part"
	if len(name) > 255 {
		sum := sha256.Sum256([]byte(base))
		name = fmt.Sprintf(".%s.%x.%s.part", base[:min(len(base), 80)], sum[:16], part)
	}
	return dir + name, nil
}

func partInfo(i fs.FileInfo) bool {
	st := i.Sys().(*syscall.Stat_t)
	return i.Mode().IsRegular() && st.Nlink == 1 && int(st.Uid) == os.Geteuid()
}

func (f *FS) Partial(ctx context.Context, path, part string) (int64, error) {
	p, err := partName(path, part)
	if err != nil {
		return 0, err
	}
	i, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, files.Wrap(path, err)
	}
	if !partInfo(i) {
		return 0, files.Wrap(path, unix.EINVAL)
	}
	return i.Size(), nil
}

func (f *FS) DropPartial(ctx context.Context, path, part string) error {
	p, err := partName(path, part)
	if err != nil {
		return err
	}
	i, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return files.Wrap(path, err)
	}
	if !partInfo(i) {
		return files.Wrap(path, unix.EINVAL)
	}
	return files.Wrap(path, unix.Unlink(p))
}

func syncDir(p string) error {
	d, err := os.Open(filepath.Dir(p))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func writeFile(ctx context.Context, path string, o files.PutOptions, durable bool, write func(*os.File) error) error {
	if o.Offset < 0 || (o.Size >= 0 && o.Offset > o.Size) || (o.Part == "" && o.Offset != 0) || (o.Mode != nil && *o.Mode > 0777) {
		return files.Wrap(path, unix.EINVAL)
	}
	part := o.Part
	if part == "" {
		part = rand.Text()
	}
	tmp, err := partName(path, part)
	if err != nil {
		return err
	}
	flags := os.O_WRONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if o.Offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	}
	mode := fs.FileMode(0666)
	if o.Mode != nil {
		mode = 0600
	}
	out, err := os.OpenFile(tmp, flags, mode)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer out.Close()
	if o.Part == "" {
		defer os.Remove(tmp)
	}
	if o.Part != "" {
		if err := unix.Flock(int(out.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			return files.Wrap(path, err)
		}
		info, err := out.Stat()
		if err != nil {
			return files.Wrap(path, err)
		}
		if !partInfo(info) || info.Size() != o.Offset {
			return files.Wrap(path, unix.EINVAL)
		}
		if _, err := out.Seek(o.Offset, io.SeekStart); err != nil {
			return files.Wrap(path, err)
		}
	}
	if err := write(out); err != nil {
		if o.Part != "" && o.Offset == 0 {
			if i, e := out.Stat(); e == nil && i.Size() == 0 {
				os.Remove(tmp)
			}
		}
		return files.Wrap(path, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.Mode != nil {
		if err := out.Chmod(fs.FileMode(*o.Mode)); err != nil {
			return files.Wrap(path, err)
		}
	}
	if o.Modified != nil {
		if err := setTime(tmp, *o.Modified); err != nil {
			return files.Wrap(path, err)
		}
	}
	if durable {
		if err := out.Sync(); err != nil {
			return files.Wrap(path, err)
		}
	}
	if err := out.Close(); err != nil {
		return files.Wrap(path, err)
	}
	p := Decode(path)
	if err := rename(tmp, p, o.Replace); err != nil {
		return files.Wrap(path, err)
	}
	if durable {
		return files.Wrap(path, syncDir(p))
	}
	return nil
}

var buffers = sync.Pool{New: func() any { return new([1 << 20]byte) }}

func (f *FS) Put(ctx context.Context, path string, r io.Reader, o files.PutOptions) error {
	return writeFile(ctx, path, o, true, func(out *os.File) error {
		buf := buffers.Get().(*[1 << 20]byte)
		defer buffers.Put(buf)
		var written = o.Offset
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			b := buf[:]
			if o.Size >= 0 && o.Size-written < int64(len(b)) {
				b = b[:o.Size-written+1]
			}
			n, err := io.ReadFull(r, b)
			written += int64(n)
			if o.Size >= 0 && written > o.Size {
				return unix.EINVAL
			}
			if n > 0 {
				if _, e := out.Write(b[:n]); e != nil {
					return e
				}
			}
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				if o.Size >= 0 && written != o.Size {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
			if err != nil {
				return err
			}
		}
	})
}
