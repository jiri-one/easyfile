package local

import (
	"context"
	"os"
	"sync"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

type disk struct {
	mu      sync.Mutex
	dir     *os.File
	name    string
	open    func(string) (*os.File, error)
	failure error
}

// FUSE and eCryptfs hide errors of the disk below them from syncfs. While such a disk is open,
// writeFile asks for them file by file.
var stackedDisks sync.Map

func onStackedDisk(out *os.File) (found bool) {
	stackedDisks.Range(func(_, device any) bool {
		dev, err := deviceOf(out)
		found = err == nil && dev == device
		return !found
	})
	return found
}

func stacked(magic uint32) bool {
	return magic == unix.FUSE_SUPER_MAGIC || magic == unix.ECRYPTFS_SUPER_MAGIC
}

// The kernel knows the disk below only when it is mounted as a block device.
func hidesDisk(device uint64, magic uint32) bool {
	return stacked(magic) && unix.Major(device) == 0
}

func (f *FS) OpenDisk(ctx context.Context, name string) (files.Disk, error) {
	if err := check(name); err != nil {
		return nil, err
	}
	return PinDisk(name, func(p string) (*os.File, error) {
		dir, err := os.OpenFile(Decode(p), unix.O_DIRECTORY|unix.O_RDONLY, 0)
		return dir, files.Wrap(p, err)
	})
}

// A fresh descriptor could miss an earlier writeback error.
func PinDisk(name string, open func(string) (*os.File, error)) (files.Disk, error) {
	dir, err := open(name)
	if err != nil {
		return nil, err
	}
	d := &disk{name: name, dir: dir, open: open}
	var fs unix.Statfs_t
	device, err := deviceOf(dir)
	if err == nil {
		err = unix.Fstatfs(int(dir.Fd()), &fs)
	}
	if err != nil {
		dir.Close()
		return nil, files.Wrap(name, err)
	}
	if hidesDisk(device, uint32(fs.Type)) {
		stackedDisks.Store(d, device)
	}
	return d, nil
}

func (d *disk) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	stackedDisks.Delete(d)
	return d.dir.Close()
}

func (d *disk) Flush(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return d.failure
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A lost reply must not turn a write error into success on retry.
	d.failure = d.flush()
	return d.failure
}

func (d *disk) flush() error {
	fd := int(d.dir.Fd())
	var before, after unix.Stat_t
	if err := unix.Fstat(fd, &before); err != nil {
		return files.Wrap(d.name, err)
	}
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return files.Wrap(d.name, err)
	}
	err := unix.Syncfs(fd)
	// FUSE and NFS report these for a file that was deleted before its last change reached the disk.
	deleted := err == unix.ENOENT || err == unix.ESTALE
	if deleted {
		err = nil
	}
	if stacked(uint32(fs.Type)) {
		// Writes can wait in the cache of the disk below, as in the shared storage of Android.
		unix.Sync()
	}
	if _, hidden := stackedDisks.Load(d); err == nil && (hidden || deleted) {
		err = syncParts(before.Dev)
	}
	dir, openErr := d.open(d.name)
	if openErr != nil {
		return files.ErrDiskChanged
	}
	defer dir.Close()
	numbered := stableInodes(uint32(fs.Type))
	if e := unix.Fstat(int(dir.Fd()), &after); e != nil || before.Dev != after.Dev || numbered && before.Ino != after.Ino {
		return files.ErrDiskChanged
	}
	return files.Wrap(d.name, err)
}
