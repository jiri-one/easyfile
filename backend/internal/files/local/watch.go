package local

import (
	"context"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// Watch calls changed until ctx ends when something happens in the folder. It reads
// inotify itself because fsnotify keeps quiet when the disk of the folder is unmounted.
func (f *FS) Watch(ctx context.Context, dir string, changed func()) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return err
	}
	events := os.NewFile(uintptr(fd), "inotify")
	defer events.Close()
	const mask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVE | unix.IN_MODIFY | unix.IN_ATTRIB |
		unix.IN_DELETE_SELF | unix.IN_MOVE_SELF
	if _, err := unix.InotifyAddWatch(fd, Decode(dir), mask); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { events.Close() })
	defer stop()
	buf := make([]byte, 256<<10)
	for {
		if _, err := events.Read(buf); err != nil {
			return err
		}
		time.Sleep(75 * time.Millisecond)
		changed()
	}
}
