package local

import (
	"fmt"
	"os"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

func stableInodes(magic uint32) bool {
	switch magic {
	case unix.MSDOS_SUPER_MAGIC, unix.EXFAT_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC:
		return false
	}
	return true
}

func stable(root *os.Root, name string) bool {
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
	return stableInodes(uint32(fs.Type))
}

func Identify(d *files.Details, info os.FileInfo, root *os.Root, name string) {
	st := info.Sys().(*syscall.Stat_t)
	d.Device = uint64(st.Dev)
	d.Inode = 0
	if stable(root, name) {
		d.Inode = st.Ino
	}
	if info.IsDir() {
		d.ETag = fmt.Sprintf("dir-%x-%x", d.Device, d.Inode)
	} else if st.Nlink > 1 || d.Inode == 0 {
		// Losing a link or evicting an exFAT inode can change ctime.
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
