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

// A mount can map every new file to a different uid.
func checkOwner(dir string, info fs.FileInfo) error {
	probe, err := os.CreateTemp(dir, ".owner-*")
	if err != nil {
		return err
	}
	defer os.Remove(probe.Name())
	defer probe.Close()
	sample, err := probe.Stat()
	if err != nil {
		return err
	}
	if info.Sys().(*syscall.Stat_t).Uid != sample.Sys().(*syscall.Stat_t).Uid {
		return unix.EPERM
	}
	return nil
}

func checkPart(tmp string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return unix.EINVAL
	}
	return checkOwner(filepath.Dir(tmp), info)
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
	if err := checkPart(p, i); err != nil {
		return 0, files.Wrap(path, err)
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
	if !i.Mode().IsRegular() {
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

func writeFile(ctx context.Context, path string, options files.PutOptions, durable bool,
	write func(*os.File) error) error {
	if options.Offset < 0 || (options.Size >= 0 && options.Offset > options.Size) ||
		(options.Part == "" && options.Offset != 0) || (options.Mode != nil && *options.Mode > 0777) {
		return files.Wrap(path, unix.EINVAL)
	}
	part := options.Part
	if part == "" {
		part = rand.Text()
	}
	tmp, err := partName(path, part)
	if err != nil {
		return err
	}
	out, created, err := openPart(tmp, options)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer out.Close()
	published := false
	defer func() {
		if !published && created {
			if options.Part == "" {
				os.Remove(tmp)
			} else if info, err := out.Stat(); err == nil && info.Size() == 0 {
				os.Remove(tmp)
			}
		}
	}()
	if options.Part != "" {
		if err := lockPart(out); err != nil {
			return files.Wrap(path, err)
		}
		if !created {
			info, err := out.Stat()
			if err != nil {
				return files.Wrap(path, err)
			}
			if err := checkPart(tmp, info); err != nil {
				return files.Wrap(path, err)
			}
			if info.Size() != options.Offset {
				return files.Wrap(path, unix.EINVAL)
			}
			if _, err := out.Seek(options.Offset, io.SeekStart); err != nil {
				return files.Wrap(path, err)
			}
		}
	}
	if err := write(out); err != nil {
		return files.Wrap(path, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if options.Mode != nil {
		if err := MetadataError(out.Chmod(fs.FileMode(*options.Mode))); err != nil {
			return files.Wrap(path, err)
		}
	}
	if options.Modified != nil {
		if err := MetadataError(setTime(tmp, *options.Modified)); err != nil {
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
	if err := rename(tmp, p, options.Replace); err != nil {
		return files.Wrap(path, err)
	}
	published = true
	if durable {
		return files.Wrap(path, syncDir(p))
	}
	return nil
}

var buffers = sync.Pool{New: func() any { return new([1 << 20]byte) }}

func (f *FS) Put(ctx context.Context, path string, r io.Reader, options files.PutOptions) error {
	return writeFile(ctx, path, options, !options.Copy || options.Replace, func(out *os.File) error {
		buf := buffers.Get().(*[1 << 20]byte)
		defer buffers.Put(buf)
		var written = options.Offset
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			b := buf[:]
			if options.Size >= 0 && options.Size-written < int64(len(b)) {
				b = b[:options.Size-written+1]
			}
			var n int
			var err error
			for n < len(b) && err == nil {
				var read int
				read, err = r.Read(b[n:])
				n += read
			}
			written += int64(n)
			if options.Size >= 0 && written > options.Size {
				return unix.EINVAL
			}
			if n > 0 {
				if _, e := out.Write(b[:n]); e != nil {
					return e
				}
			}
			if err == io.EOF {
				if options.Size >= 0 && written != options.Size {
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

func openPart(tmp string, options files.PutOptions) (*os.File, bool, error) {
	flags := os.O_WRONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if options.Offset == 0 {
		mode := fs.FileMode(0666)
		if options.Mode != nil || options.Part != "" {
			mode = 0600
		}
		out, err := os.OpenFile(tmp, flags|os.O_CREATE|os.O_EXCL, mode)
		if options.Part == "" || !errors.Is(err, os.ErrExist) {
			return out, true, err
		}
	}
	out, err := os.OpenFile(tmp, flags, 0)
	return out, false, err
}

func lockPart(out *os.File) error {
	err := unix.Flock(int(out.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	return err
}
