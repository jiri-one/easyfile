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
	return &disk{name: name, dir: dir, open: open}, nil
}

func (d *disk) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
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
	if err == unix.ENOENT || err == unix.ESTALE {
		// FUSE and NFS report this for a file that was deleted before its last change reached the disk.
		err = nil
	}
	if uint32(fs.Type) == unix.FUSE_SUPER_MAGIC {
		// Android shared storage can buffer writes on a separate backing disk.
		unix.Sync()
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
