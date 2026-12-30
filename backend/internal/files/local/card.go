package local

import (
	"os"
	"syscall"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

// Android shows the exact time that was set for a file until it has to ask the card, which keeps less.
func (f *FS) OnCard(path string) bool {
	var fs unix.Statfs_t
	return f.Storage != nil && unix.Statfs(path, &fs) == nil &&
		uint32(fs.Type) == unix.FUSE_SUPER_MAGIC && fs.Files == 0
}

// FAT keeps every other second and begins in 1980, in local time.
func cardTime(exact time.Time) time.Time {
	first := time.Date(1980, 1, 1, 14, 0, 0, 0, time.UTC)
	if exact.Before(first) {
		return first
	}
	return exact.Truncate(2 * time.Second)
}

func setCardTime(out *os.File) error {
	info, err := out.Stat()
	if err != nil {
		return err
	}
	kept := cardTime(info.ModTime()).UnixNano()
	return setAttributes(out, files.Attributes{Modified: &kept})
}

// Other programs set exact times too. Since version 12 a read makes Android ask the card.
func Kept(info os.FileInfo, root *os.Root, name string) os.FileInfo {
	kept := info.ModTime().Equal(cardTime(info.ModTime())) ||
		info.Sys().(*syscall.Stat_t).Ctim.Nsec%1e7 == 0
	if kept || !info.Mode().IsRegular() {
		return info
	}
	file, err := opener(root)(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return info
	}
	defer file.Close()
	file.Read(make([]byte, 1))
	if now, err := file.Stat(); err == nil {
		return now
	}
	return info
}
