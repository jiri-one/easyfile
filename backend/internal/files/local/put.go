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
	"runtime"
	"strconv"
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

func removeOwnerProbe(name string, uid uint32, created fs.FileInfo) error {
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Size() != 0 || st.Nlink != 1 || st.Uid != uid ||
		created != nil && !os.SameFile(info, created) {
		return unix.EPERM
	}
	return unix.Unlink(name)
}

// A mount can map every new file to a different uid.
func checkOwner(dir string, info fs.FileInfo) error {
	uid := info.Sys().(*syscall.Stat_t).Uid
	if uid == uint32(os.Geteuid()) {
		return nil
	}
	var name string
	probe, err := os.OpenFile(dir, unix.O_TMPFILE|os.O_WRONLY, 0600)
	if err != nil {
		// The next check can reclaim an empty probe left by a crash, but not the one still in use.
		name = filepath.Join(dir, fmt.Sprintf(".owner-%x", sha256.Sum256([]byte(info.Name()))))
		defer lockName(name)()
		if err := removeOwnerProbe(name, uid, nil); err != nil {
			return err
		}
		probe, err = os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
	}
	defer probe.Close()
	sample, err := probe.Stat()
	if err != nil {
		return err
	}
	owner := sample.Sys().(*syscall.Stat_t).Uid
	if name != "" {
		if err := removeOwnerProbe(name, owner, sample); err != nil {
			return err
		}
	}
	if uid != owner {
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

func (f *FS) TrimPartial(ctx context.Context, path, part string, keep int64) error {
	if keep <= 0 {
		return files.Wrap(path, unix.EINVAL)
	}
	name, err := partName(path, part)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(name, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer out.Close()
	active, err := lockPart(out)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer active.unlock()
	if err := sameOutput(out, name); err != nil {
		return files.Wrap(path, err)
	}
	info, err := out.Stat()
	if err != nil {
		return files.Wrap(path, err)
	}
	if err := checkPart(name, info); err != nil {
		return files.Wrap(path, err)
	}
	if info.Size() < keep {
		return files.Wrap(path, unix.EINVAL)
	}
	return files.Wrap(path, out.Truncate(keep))
}

func (f *FS) DropPartial(ctx context.Context, path, part string) error {
	return dropPartial(path, part)
}

func DropMarked(ctx context.Context, path, mark string) error {
	name, err := partName(path, mark+"0000000000000000")
	if err != nil {
		return err
	}
	dir, base := filepath.Split(name)
	prefix := strings.TrimSuffix(base, "0000000000000000.part")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return files.Wrap(path, err)
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".part") {
			part := mark + strings.TrimSuffix(e.Name()[len(prefix):], ".part")
			if (files.PutOptions{Stage: part}).ValidStage() {
				if err := dropPartial(path, part); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func dropPartial(path, part string) error {
	p, err := partName(path, part)
	if err != nil {
		return err
	}
	partFile, err := os.OpenFile(p, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return files.Wrap(path, err)
	}
	defer partFile.Close()
	active, err := lockPart(partFile)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer active.unlock()
	if err := sameOutput(partFile, p); err != nil {
		return files.Wrap(path, err)
	}
	// Behind FUSE a flush would fail on the deleted file.
	active.forget()
	return files.Wrap(path, unix.Unlink(p))
}

func sameOutput(out *os.File, name string) error {
	opened, err := out.Stat()
	if err != nil {
		return err
	}
	now, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !now.Mode().IsRegular() || !os.SameFile(opened, now) {
		return unix.EINVAL
	}
	return nil
}

func syncDir(p string) error {
	d, err := os.Open(filepath.Dir(p))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func publish(out *os.File, target string) error {
	err := unix.Linkat(int(out.Fd()), "", unix.AT_FDCWD, target, unix.AT_EMPTY_PATH)
	if err == unix.ENOENT || err == unix.EPERM {
		src := "/proc/self/fd/" + strconv.Itoa(int(out.Fd()))
		return unix.Linkat(unix.AT_FDCWD, src, unix.AT_FDCWD, target, unix.AT_SYMLINK_FOLLOW)
	}
	return err
}

func (f *FS) writeFile(ctx context.Context, path string, options files.PutOptions, write func(*os.File) error) error {
	if err := check(path); err != nil {
		return err
	}
	if options.Offset < 0 || (options.Size >= 0 && options.Offset > options.Size) ||
		(options.Part == "" && options.Offset != 0) || (options.Mode != nil && *options.Mode > 0777) {
		return files.Wrap(path, unix.EINVAL)
	}
	if !options.ValidStage() {
		return files.Wrap(path, unix.EINVAL)
	}
	if options.Replace && options.Stage != "" {
		if err := dropPartial(path, options.Stage); err != nil {
			return err
		}
	}
	out, tmp, created, err := openOutput(path, options)
	if err != nil {
		return files.Wrap(path, err)
	}
	defer out.Close()
	active := &activePart{file: out}
	if options.Part != "" || options.Stage != "" && (options.Replace || tmp != "") {
		if active, err = lockPart(out); err != nil {
			return files.Wrap(path, err)
		}
	}
	defer active.unlock()
	defer func() {
		if tmp == "" || sameOutput(out, tmp) != nil {
			return
		}
		info, err := out.Stat()
		empty := err == nil && info.Size() == 0
		// The next flush no longer sees this file, so it could not report a write lost below.
		lost := options.Part != "" && onStackedDisk(out) && active.sync(true) != nil
		if lost || created && (empty || options.Part == "") {
			os.Remove(tmp)
		}
	}()
	if options.Part != "" {
		if err := resumePart(out, created, options.Offset); err != nil {
			return files.Wrap(path, err)
		}
	}
	if err := write(out); err != nil {
		return files.Wrap(path, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := setAttributes(out, options.Attributes); err != nil {
		return files.Wrap(path, err)
	}
	target := Decode(path)
	if f.OnCard(filepath.Dir(target)) {
		if err := setCardTime(out); err != nil {
			return files.Wrap(path, err)
		}
	}
	if err := active.sync(options.Sync || onStackedDisk(out)); err != nil {
		return files.Wrap(path, err)
	}
	if tmp == "" {
		name := target
		if options.Replace && options.Stage != "" {
			name, err = partName(path, options.Stage)
			if err != nil {
				return err
			}
		} else if options.Replace {
			name = filepath.Join(filepath.Dir(target), "."+rand.Text()+".part")
		}
		if err := publish(out, name); err != nil {
			return files.Wrap(path, err)
		}
		if options.Replace {
			tmp = name
		}
	}
	if tmp != "" {
		if err := sameOutput(out, tmp); err != nil {
			return files.Wrap(path, err)
		}
		if err := rename(ctx, tmp, target, files.Replacement(ctx, options.Replace)); err != nil {
			return files.Wrap(path, err)
		}
		tmp = ""
	}
	f.Announce(nil, target)
	if options.StoredETag != nil {
		info, err := out.Stat()
		if err != nil {
			return files.Wrap(path, err)
		}
		*options.StoredETag = tag(info, target)
	}
	// A flush still holding the file would swallow the error of its last writes.
	active.unlock()
	if err := out.Close(); err != nil {
		return files.Wrap(path, err)
	}
	if options.Sync {
		return files.Wrap(path, syncDir(target))
	}
	return nil
}

func resumePart(out *os.File, created bool, offset int64) error {
	if created {
		return nil
	}
	info, err := out.Stat()
	if err != nil {
		return err
	}
	if err := checkPart(out.Name(), info); err != nil {
		return err
	}
	if info.Size() != offset {
		return unix.EINVAL
	}
	_, err = out.Seek(offset, io.SeekStart)
	return err
}

func setAttributes(out *os.File, a files.Attributes) error {
	if a.Mode != nil {
		if err := MetadataError(out.Chmod(fs.FileMode(*a.Mode))); err != nil {
			return err
		}
	}
	if a.Modified != nil {
		return setTimes(out, unix.Timespec{Nsec: unix.UTIME_OMIT}, unix.NsecToTimespec(*a.Modified))
	}
	return nil
}

func setTimes(out *os.File, read, modified unix.Timespec) error {
	times := []unix.Timespec{read, modified}
	err := unix.UtimesNanoAt(int(out.Fd()), "", times, unix.AT_EMPTY_PATH)
	if err == unix.EINVAL || err == unix.ENOSYS {
		// Kernels before 5.8 need a path; futimes would round the time and make the copy look newer.
		name := "/proc/self/fd/" + strconv.Itoa(int(out.Fd()))
		err = unix.UtimesNanoAt(unix.AT_FDCWD, name, times, 0)
	}
	return MetadataError(err)
}

var smallBuffers = sync.Pool{New: func() any { return new([64 << 10]byte) }}
var buffers = sync.Pool{New: func() any { return new([1 << 20]byte) }}

func (f *FS) Put(ctx context.Context, path string, r io.Reader, options files.PutOptions) error {
	return f.writeFile(ctx, path, options, func(out *os.File) error {
		var buf []byte
		if options.Size >= 0 && options.Size-options.Offset < 64<<10 {
			b := smallBuffers.Get().(*[64 << 10]byte)
			defer smallBuffers.Put(b)
			buf = b[:]
		} else {
			b := buffers.Get().(*[1 << 20]byte)
			defer buffers.Put(b)
			buf = b[:]
		}
		written := options.Offset
		w := writeback{sent: written, waited: written}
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
				if err := w.advance(out, written); err != nil {
					return err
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

func openOutput(path string, options files.PutOptions) (*os.File, string, bool, error) {
	mode := fs.FileMode(0666)
	if options.Mode != nil || options.Part != "" {
		mode = 0600
	}
	part := options.Part
	if part == "" {
		// Android forbids apps to link files, so one without a name could never get it.
		if runtime.GOOS != "android" {
			dir := filepath.Dir(Decode(path))
			if out, err := os.OpenFile(dir, unix.O_TMPFILE|os.O_RDWR, mode); err == nil {
				return out, "", true, nil
			}
		}
		part = options.Stage
		if part == "" {
			part = rand.Text()
		}
	}
	tmp, err := partName(path, part)
	if err != nil {
		return nil, "", false, err
	}
	flags := os.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if options.Offset == 0 {
		out, err := os.OpenFile(tmp, flags|os.O_CREATE|os.O_EXCL, mode)
		if options.Stage != "" && !options.Replace && errors.Is(err, os.ErrExist) {
			if err := dropPartial(path, options.Stage); err != nil {
				return nil, "", false, err
			}
			out, err = os.OpenFile(tmp, flags|os.O_CREATE|os.O_EXCL, mode)
		}
		if options.Part == "" || !errors.Is(err, os.ErrExist) {
			return out, tmp, true, err
		}
	}
	out, err := os.OpenFile(tmp, flags, 0)
	return out, tmp, false, err
}
