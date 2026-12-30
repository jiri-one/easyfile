package local

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

func SameDevice(a, b string) bool {
	var src, dst unix.Stat_t
	return unix.Lstat(Decode(a), &src) == nil && unix.Stat(Decode(b), &dst) == nil && src.Dev == dst.Dev
}

func (f *FS) Copy(ctx context.Context, src, dst string, e files.Entry, options files.PutOptions,
	advance func(int64) error) error {
	in, err := os.OpenFile(Decode(src), os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return files.Wrap(src, err)
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return files.Wrap(src, err)
	}
	if !info.Mode().IsRegular() || info.Size() != e.Size || info.ModTime().UnixNano() != e.Modified {
		return changed(src)
	}
	st := info.Sys().(*syscall.Stat_t)
	options.Mode = nil
	options.Modified = nil
	write := func(out *os.File) error {
		if err := copyData(ctx, in, out, options.Offset, e.Size, st.Blocks*512 < e.Size, advance); err != nil {
			return err
		}
		now, err := os.Lstat(Decode(src))
		if err != nil {
			return files.Wrap(src, err)
		}
		if !os.SameFile(info, now) || now.Size() != e.Size || now.ModTime().UnixNano() != e.Modified {
			return changed(src)
		}
		if st.Ctim != now.Sys().(*syscall.Stat_t).Ctim {
			if err := compareContents(ctx, in, out, e.Size); err != nil {
				return err
			}
		}
		return metadata(in, out, info)
	}
	return f.writeFile(ctx, dst, options, write)
}

func compareContents(ctx context.Context, in, out *os.File, size int64) error {
	dev, err := deviceOf(out)
	if err != nil {
		return err
	}
	buf := takeBlock(ctx, dev)
	if buf == nil {
		return ctx.Err()
	}
	defer releaseBlock(dev, buf)
	for pos := int64(0); pos < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(size-pos, int64(len(buf)/2))
		if _, err := in.ReadAt(buf[:n], pos); err != nil {
			return err
		}
		if _, err := out.ReadAt(buf[n:2*n], pos); err != nil {
			return err
		}
		if !bytes.Equal(buf[:n], buf[n:2*n]) {
			return changed(Encode(in.Name()))
		}
		pos += n
	}
	return nil
}

func changed(p string) error {
	return &files.Error{Code: files.Invalid, Path: p, Err: errors.New("source changed during copy")}
}

func copyData(ctx context.Context, in, out *os.File, pos, size int64, sparse bool, advance func(int64) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var fs unix.Statfs_t
	var parallel, clone bool
	if unix.Fstatfs(int(out.Fd()), &fs) == nil && fs.Flags&unix.ST_SYNCHRONOUS != 0 {
		parallel, clone = synchronous(uint32(fs.Type))
	}
	if clone && pos == 0 && size > 0 {
		ok, err := tryClone(in, out)
		if err != nil {
			return err
		}
		if ok {
			return advance(size)
		}
	}
	var dev uint64
	if parallel {
		var err error
		dev, err = deviceOf(out)
		if err != nil {
			return err
		}
	}
	if parallel && pos > 0 {
		// A later write may have extended the part past an unfinished block.
		repeat := min(pos, writeWindow)
		pos -= repeat
		if sparse {
			if err := out.Truncate(pos); err != nil {
				return err
			}
		}
		report := advance
		advance = func(n int64) error {
			skip := min(n, repeat)
			repeat -= skip
			return report(n - skip)
		}
	}
	if !parallel && pos != 0 {
		if _, err := in.Seek(pos, io.SeekStart); err != nil {
			return err
		}
	}
	if !parallel && !sparse && size-pos >= writeStep {
		sent, report := pos, advance
		w := writeback{sent: pos, waited: pos}
		advance = func(n int64) error {
			sent += n
			if err := w.advance(out, sent); err != nil {
				return err
			}
			return report(n)
		}
	}
	for pos < size {
		end := size
		if sparse {
			data, err := in.Seek(pos, unix.SEEK_DATA)
			if errors.Is(err, unix.ENXIO) || err == nil && data >= size {
				if err := out.Truncate(size); err != nil {
					return err
				}
				return advance(size - pos)
			}
			if err == nil {
				hole, err := in.Seek(data, unix.SEEK_HOLE)
				if err == nil && hole > data {
					if _, err = out.Seek(data, io.SeekStart); err != nil {
						return err
					}
					if err = advance(data - pos); err != nil {
						return err
					}
					pos = data
					end = min(size, hole)
				} else {
					sparse = false
				}
			} else {
				sparse = false
			}
			if _, err := in.Seek(pos, io.SeekStart); err != nil {
				return err
			}
		}
		var err error
		if parallel {
			err = copySynchronous(ctx, in, out, dev, pos, end-pos, advance)
		} else {
			err = copyExtent(in, out, end-pos, advance)
		}
		if err != nil {
			return err
		}
		pos = end
	}
	return advance(0)
}

func copyExtent(in, out *os.File, size int64, advance func(int64) error) error {
	// ReadFrom would fall back to 32 KiB writes across disks.
	if size > 32<<10 {
		n, err := unix.CopyFileRange(int(in.Fd()), nil, int(out.Fd()), nil, int(min(size, 1<<20)), 0)
		switch err {
		case nil:
			if n == 0 {
				return bufferedCopy(in, out, size, advance)
			}
			if err := advance(int64(n)); err != nil {
				return err
			}
			size -= int64(n)
		case unix.EXDEV, unix.EINVAL, unix.ENOSYS, unix.ENOTSUP, unix.EPERM, unix.EINTR:
			return bufferedCopy(in, out, size, advance)
		default:
			return err
		}
	}
	for size > 0 {
		n := min(size, 16<<20)
		done, err := out.ReadFrom(io.LimitReader(in, n))
		if err != nil {
			return err
		}
		if done != n {
			return io.ErrUnexpectedEOF
		}
		if err := advance(n); err != nil {
			return err
		}
		size -= n
	}
	return nil
}

func bufferedCopy(in, out *os.File, size int64, advance func(int64) error) error {
	buf := buffers.Get().(*[1 << 20]byte)
	defer buffers.Put(buf)
	for size > 0 {
		n := min(size, int64(len(buf)))
		if _, err := io.ReadFull(in, buf[:n]); err != nil {
			return err
		}
		if _, err := out.Write(buf[:n]); err != nil {
			return err
		}
		if err := advance(n); err != nil {
			return err
		}
		size -= n
	}
	return nil
}

func copyMode(mode os.FileMode, owner uint32) os.FileMode {
	if owner != uint32(os.Geteuid()) {
		mode &^= os.ModeSetuid | os.ModeSetgid
	}
	return mode
}

func metadata(in, out *os.File, info os.FileInfo) error {
	st := info.Sys().(*syscall.Stat_t)
	if os.Geteuid() == 0 {
		if err := MetadataError(out.Chown(int(st.Uid), int(st.Gid))); err != nil {
			return err
		}
	}
	if err := MetadataError(copyXattrs(int(in.Fd()), int(out.Fd()))); err != nil {
		return err
	}
	if err := MetadataError(out.Chmod(copyMode(info.Mode(), st.Uid))); err != nil {
		return err
	}
	err := unix.UtimesNanoAt(int(out.Fd()), "", []unix.Timespec{
		unix.NsecToTimespec(st.Atim.Nano()), unix.NsecToTimespec(info.ModTime().UnixNano()),
	}, unix.AT_EMPTY_PATH)
	if err == unix.EINVAL || err == unix.ENOSYS {
		err = unix.Futimes(int(out.Fd()), []unix.Timeval{
			unix.NsecToTimeval(st.Atim.Nano()), unix.NsecToTimeval(info.ModTime().UnixNano()),
		})
	}
	return MetadataError(err)
}

func copyXattrs(src, dst int) error {
	n, err := unix.Flistxattr(src, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil || n == 0 {
		return err
	}
	keys := make([]byte, n)
	n, err = unix.Flistxattr(src, keys)
	if err != nil {
		return err
	}
	for key := range strings.SplitSeq(string(keys[:n]), "\x00") {
		if !strings.HasPrefix(key, "user.") {
			continue
		}
		size, err := unix.Fgetxattr(src, key, nil)
		if err != nil {
			return err
		}
		value := make([]byte, size)
		n, err := unix.Fgetxattr(src, key, value)
		if err != nil {
			return err
		}
		if err := attributeError(unix.Fsetxattr(dst, key, value[:n], 0)); err != nil {
			return err
		}
	}
	return nil
}

func attributeError(err error) error {
	// A single attribute can exceed the destination's per-file allowance.
	switch err {
	case unix.ENOTSUP, unix.E2BIG, unix.ENOSPC, unix.ERANGE:
		return nil
	}
	return err
}

func CopyDirMetadata(src, dst string, e files.Entry) error {
	in, err := os.OpenFile(Decode(src), unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return files.Wrap(src, err)
	}
	defer in.Close()
	out, err := os.OpenFile(Decode(dst), unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return files.Wrap(dst, err)
	}
	defer out.Close()
	info, err := in.Stat()
	if err != nil {
		return files.Wrap(src, err)
	}
	if err := metadata(in, out, info); err != nil {
		return files.Wrap(dst, err)
	}
	if err := MetadataError(setTime(out.Name(), e.Modified)); err != nil {
		return files.Wrap(dst, err)
	}
	return nil
}

// FAT, CIFS and some FUSE mounts cannot represent all Unix metadata.
func MetadataError(err error) error {
	if err == nil || errors.Is(err, unix.EPERM) || errors.Is(err, unix.ENOTSUP) ||
		errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
		return nil
	}
	return err
}
