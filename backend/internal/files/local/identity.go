package local

import (
	"fmt"
	"os"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

var devices sync.Map

func stableInodes(magic uint32) bool {
	switch magic {
	case unix.MSDOS_SUPER_MAGIC, unix.EXFAT_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC:
		return false
	}
	return true
}

func stable(dev uint64, root *os.Root, name string) bool {
	if cached, ok := devices.Load(dev); ok {
		return cached.(bool)
	}
	open := os.OpenFile
	if root != nil {
		open = root.OpenFile
	}
	file, err := open(name, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer file.Close()
	var fs unix.Statfs_t
	if unix.Fstatfs(int(file.Fd()), &fs) != nil {
		return false
	}
	result := stableInodes(uint32(fs.Type))
	devices.Store(dev, result)
	return result
}

func Identify(d *files.Details, info os.FileInfo, root *os.Root, name string) {
	st := info.Sys().(*syscall.Stat_t)
	d.Device = uint64(st.Dev)
	if stable(d.Device, root, name) {
		d.Inode = st.Ino
	}
	if info.IsDir() {
		d.ETag = fmt.Sprintf("dir-%x-%x", d.Device, d.Inode)
	} else if st.Nlink > 1 {
		// Removing another name of this file changes ctime.
		d.ETag = fmt.Sprintf("%x-%x-%x-%x-", d.Device, d.Inode, info.Size(), info.ModTime().UnixNano())
	} else {
		d.ETag = fmt.Sprintf("%x-%x-%x-%x-%x", d.Device, d.Inode, info.Size(), info.ModTime().UnixNano(), st.Ctim.Nano())
	}
}

func tag(info os.FileInfo, name string) string {
	var d files.Details
	Identify(&d, info, nil, name)
	return d.ETag
}
