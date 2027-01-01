package local

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

type FS struct {
	Home        string
	DataDir     string
	MountInfo   string
	Storage     func() []string
	Changed     func(string)
	trashProbes sync.Map
}

var _ files.FS = (*FS)(nil)

func kind(mode fs.FileMode) files.Kind {
	switch {
	case mode.IsRegular():
		return files.File
	case mode.IsDir():
		return files.Dir
	case mode&fs.ModeSymlink != 0:
		return files.Link
	default:
		return files.Other
	}
}

func (f *FS) Entry(info fs.FileInfo) files.Entry {
	e := files.Entry{
		Kind: kind(info.Mode()), Size: info.Size(),
		Modified: info.ModTime().UnixNano(), Mode: uint32(info.Mode().Perm()),
	}
	if f.Storage != nil {
		// Android makes up private modes, which would follow the files to other machines.
		e.Mode = 0644
		if e.Kind == files.Dir {
			e.Mode = 0755
		}
	}
	return e
}

func (f *FS) entry(name string, info fs.FileInfo, dir string, follow bool) (files.Entry, error) {
	e := f.Entry(info)
	e.Name = Encode(name)
	if e.Kind == files.Link {
		p := filepath.Join(dir, name)
		target, err := os.Readlink(p)
		if err != nil {
			return e, err
		}
		e.Target = Encode(target)
		if follow {
			if dst, err := os.Stat(p); err == nil {
				e.TargetKind = kind(dst.Mode())
			}
		}
	}
	return e, nil
}

func (f *FS) List(ctx context.Context, dir string) ([]files.Entry, error) {
	return f.list(ctx, dir, 0, nil)
}

func ListTree(ctx context.Context, place files.FS, dir string) ([]files.Entry, error) {
	if disk, ok := place.(*FS); ok {
		return disk.list(ctx, dir, unix.O_NOFOLLOW, nil)
	}
	entries, err := place.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	return entries, CheckTree(dir, entries)
}

func CheckTree(dir string, entries []files.Entry) error {
	prefix := len(Decode(dir))
	if dir != "/" {
		prefix++
	}
	for _, entry := range entries {
		if prefix+len(Decode(entry.Name)) > 4096 {
			return &files.Error{Code: files.Invalid, Path: dir, Err: syscall.ENAMETOOLONG}
		}
	}
	return nil
}

func (f *FS) NetworkMounts(ctx context.Context, folder string) map[string]bool {
	network := map[string]bool{}
	mounts, _ := f.table(ctx)
	for _, mount := range mounts {
		if mount.Kind == api.Network && filepath.Dir(mount.Path) == folder {
			network[filepath.Base(mount.Path)] = true
		}
	}
	return network
}

func (f *FS) list(ctx context.Context, dir string, flags int, skip map[string]bool) ([]files.Entry, error) {
	if err := check(dir); err != nil {
		return nil, err
	}
	folder := Decode(dir)
	handle, err := os.OpenFile(folder, os.O_RDONLY|unix.O_DIRECTORY|flags, 0)
	if err != nil {
		return nil, files.Wrap(dir, err)
	}
	defer handle.Close()
	network := f.NetworkMounts(ctx, folder)
	card := f.OnCard(folder)
	var names []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block, err := handle.Readdirnames(256)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, files.Wrap(dir, err)
		}
		names = append(names, block...)
	}
	out := make([]files.Entry, 0, len(names))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if skip[name] {
			out = append(out, files.Entry{Name: Encode(name), Kind: files.Other})
			continue
		}
		if network[name] {
			out = append(out, files.Entry{Name: Encode(name), Kind: files.Dir})
			continue
		}
		p := folder + "/" + name
		info, err := os.Lstat(p)
		var e files.Entry
		if err == nil {
			if card {
				info = Kept(info, nil, p)
			}
			e, err = f.entry(name, info, folder, skip == nil)
		}
		if err != nil && skip != nil {
			return nil, files.Wrap(Encode(p), err)
		}
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			e = files.Entry{Name: Encode(name), Kind: files.Other}
		}
		out = append(out, e)
	}
	return out, nil
}

func (f *FS) Stat(ctx context.Context, path string) (files.Details, error) {
	var d files.Details
	if err := check(path); err != nil {
		return d, err
	}
	p := Decode(path)
	i, err := os.Lstat(p)
	if err != nil {
		return d, files.Wrap(path, err)
	}
	if !i.IsDir() && f.OnCard(p) {
		i = Kept(i, nil, p)
	}
	d.Entry, err = f.entry(i.Name(), i, filepath.Dir(p), true)
	if d.Entry.Kind == files.Dir || d.Entry.TargetKind == files.Dir {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			if i.IsDir() {
				return d, files.Wrap(path, err)
			}
			// The folder has just disappeared, the link stays.
			d.Entry.TargetKind = ""
		}
		d.Real = Encode(real)
		if i.IsDir() {
			if err := f.FolderMount(ctx, path, &d); err != nil {
				return d, err
			}
		}
	}
	stat := i.Sys().(*syscall.Stat_t)
	Identify(&d, i, nil, p)
	d.Owner = accountName(account{id: stat.Uid})
	d.Group = accountName(account{id: stat.Gid, group: true})
	return d, files.Wrap(path, err)
}

type account struct {
	id    uint32
	group bool
}

var accounts sync.Map

func accountName(key account) string {
	if name, ok := accounts.Load(key); ok {
		return name.(string)
	}
	name := strconv.FormatUint(uint64(key.id), 10)
	if key.group {
		if g, err := user.LookupGroupId(name); err == nil && g.Name != "" {
			name = g.Name
		}
	} else if u, err := user.LookupId(name); err == nil && u.Username != "" {
		name = u.Username
	}
	accounts.Store(key, name)
	return name
}

func (f *FS) Open(ctx context.Context, path string, offset int64) (io.ReadCloser, error) {
	return openFile(path, offset, 0)
}

func OpenRegular(path string) (io.ReadCloser, error) {
	return openFile(path, 0, unix.O_NOFOLLOW)
}

func openFile(path string, offset int64, flags int) (io.ReadCloser, error) {
	if err := check(path); err != nil {
		return nil, err
	}
	in, err := os.OpenFile(Decode(path), os.O_RDONLY|unix.O_NONBLOCK|flags, 0)
	if err != nil {
		return nil, files.Wrap(path, err)
	}
	i, err := in.Stat()
	if err == nil && !i.Mode().IsRegular() {
		err = errors.ErrUnsupported
	}
	if err == nil && offset != 0 {
		_, err = in.Seek(offset, io.SeekStart)
	}
	if err != nil {
		in.Close()
		return nil, files.Wrap(path, err)
	}
	return in, nil
}

func (f *FS) Mkdir(ctx context.Context, path string, mode uint32) error {
	if err := check(path); err != nil {
		return err
	}
	name := Decode(path)
	return files.Wrap(path, f.Announce(os.Mkdir(name, os.FileMode(mode).Perm()), name))
}

// Announce passes on the paths of a change that succeeded.
func (f *FS) Announce(err error, names ...string) error {
	if err != nil || f.Changed == nil {
		return err
	}
	for _, name := range names {
		dir, base := filepath.Dir(name), filepath.Base(name)
		// Tickets and archives reach their folders through descriptors.
		if target, err := os.Readlink(dir); err == nil {
			dir = target
		}
		f.Changed(filepath.Join(dir, base))
	}
	return nil
}

func (f *FS) Symlink(ctx context.Context, target, path string) error {
	if err := check(path); err != nil {
		return err
	}
	return files.Wrap(path, os.Symlink(Decode(target), Decode(path)))
}

var nameLocks [256]sync.Mutex
var nameSeed = maphash.MakeSeed()

// A ticket and a local job can reach the same file through different directory descriptors.
func lockName(path string) (unlock func()) {
	lock := &nameLocks[byte(maphash.String(nameSeed, filepath.Base(path)))]
	lock.Lock()
	return lock.Unlock
}

func rename(ctx context.Context, from, to, replace string) error {
	source, target := expect(from, files.Identity(ctx)), expect(to, replace)
	if replace != "" {
		defer lockName(to)()
	} else {
		if err := cmp.Or(source.check(ctx), ctx.Err()); err != nil {
			return err
		}
		err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
		if err != unix.EINVAL && err != unix.ENOSYS && err != unix.ENOTSUP {
			return err
		}
	}
	if err := source.check(ctx); err != nil {
		return err
	}
	if replace != "*" {
		// The target comes last, because its content is lost for good.
		info, err := os.Lstat(to)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && !target.matches(info) || err != nil && replace != "" {
			return unix.EEXIST
		}
	}
	// A cancelled job can wake up here after a later one has used these names.
	if err := ctx.Err(); err != nil {
		return err
	}
	return unix.Rename(from, to)
}

func (f *FS) Rename(ctx context.Context, from, to string, replace bool) error {
	if err := check(from); err != nil {
		return err
	}
	if err := check(to); err != nil {
		return err
	}
	if info, err := os.Lstat(Decode(from)); err == nil && info.IsDir() {
		if err := f.checkMounts(from); err != nil {
			return err
		}
	}
	src, dst := Decode(from), Decode(to)
	err := rename(ctx, src, dst, files.Replacement(ctx, replace))
	if (err == nil || err == unix.EEXIST && !replace) && caseChange(src, dst) {
		err = renameCase(ctx, src, dst)
	}
	return files.Wrap(to, f.Announce(err, src, dst))
}

func renameCase(ctx context.Context, src, dst string) error {
	// A case-insensitive disk can report success and keep the original spelling.
	between := filepath.Join(filepath.Dir(src), ".easyfile-"+rand.Text())
	if err := rename(ctx, src, between, ""); err != nil {
		return err
	}
	// The file must not stay under the name in between, and the first step can have changed its tag.
	ctx = files.WithIdentity(context.WithoutCancel(ctx), "")
	err := rename(ctx, between, dst, "")
	if err != nil {
		rename(ctx, between, src, "")
	}
	return err
}

func caseChange(src, dst string) bool {
	dir, name := filepath.Split(src)
	parent, target := filepath.Split(dst)
	// Asking for the target itself can make Android's storage show it even after the file moves away.
	return dir == parent && name != target && strings.EqualFold(name, target) && singleName(dir, name, target)
}

func singleName(dir, name, target string) bool {
	// Two hard links can differ only in case.
	d, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer d.Close()
	found := false
	for {
		names, err := d.Readdirnames(128)
		for _, n := range names {
			if n == target {
				return false
			}
			if n == name {
				found = true
			}
		}
		if err != nil {
			return err == io.EOF && found
		}
	}
}

// expected is the version that a request means.
type expected struct {
	name, tag string
	stable    bool
}

// A disk can take long to say what it is, so this comes before the last look at a file.
func expect(name, tag string) expected {
	exact := tag != "" && tag != "*" && tag != files.AnyDir
	return expected{name, tag, exact && stable(nil, name)}
}

func (e expected) matches(info os.FileInfo) bool {
	var now files.Details
	identify(&now, info, e.stable)
	return now.MatchesIdentity(e.tag)
}

func (e expected) check(ctx context.Context) error {
	if e.tag == "" || e.tag == "*" {
		return nil
	}
	info, err := os.Lstat(e.name)
	if err != nil {
		return files.Wrap(Encode(e.name), err)
	}
	if e.tag == files.AnyDir && info.IsDir() || e.matches(info) {
		return ctx.Err()
	}
	return &files.Error{Code: files.Changed, Path: Encode(e.name)}
}

func (f *FS) Remove(ctx context.Context, path string) error {
	if err := check(path); err != nil {
		return err
	}
	name, tag, remove := Decode(path), files.Identity(ctx), os.Remove
	if tag == files.AnyDir {
		// Refuses a file that takes the name at the last moment.
		remove = unix.Rmdir
	}
	if err := cmp.Or(expect(name, tag).check(ctx), ctx.Err()); err != nil {
		return err
	}
	return files.Wrap(path, f.Announce(remove(name), name))
}

func setTime(path string, modified int64) error {
	times := []unix.Timespec{{Nsec: unix.UTIME_OMIT}, unix.NsecToTimespec(modified)}
	return unix.UtimesNanoAt(unix.AT_FDCWD, path, times, unix.AT_SYMLINK_NOFOLLOW)
}

// Android ends an app that calls fchmodat2, which unix.Fchmodat needs to leave links alone.
func chmod(path string, mode uint32) error {
	file, err := os.OpenFile(path, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return unix.ENOTSUP
	}
	return os.Chmod("/proc/self/fd/"+strconv.Itoa(int(file.Fd())), os.FileMode(mode))
}

func (f *FS) SetAttributes(ctx context.Context, path string, a files.Attributes) error {
	if err := check(path); err != nil {
		return err
	}
	p := Decode(path)
	if err := expect(p, files.Identity(ctx)).check(ctx); err != nil {
		return err
	}
	if a.Mode != nil {
		if *a.Mode > 0777 {
			return files.Wrap(path, unix.EINVAL)
		}
		if err := chmod(p, *a.Mode); err != nil {
			return files.Wrap(path, err)
		}
	}
	if a.Modified != nil {
		return files.Wrap(path, setTime(p, *a.Modified))
	}
	return nil
}
