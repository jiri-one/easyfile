package local

import (
	"fmt"
	"os"
	"strconv"
	"strings"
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

func opener(root *os.Root) func(string, int, os.FileMode) (*os.File, error) {
	if root != nil {
		return root.OpenFile
	}
	return os.OpenFile
}

func stable(root *os.Root, name string) bool {
	file, err := opener(root)(name, unix.O_PATH|unix.O_NOFOLLOW, 0)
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
	identify(d, info, stable(root, name))
}

func identify(d *files.Details, info os.FileInfo, stable bool) {
	st := info.Sys().(*syscall.Stat_t)
	d.Device = uint64(st.Dev)
	d.Inode = 0
	if stable {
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

func ChangeTime(tag string) int64 {
	i := strings.LastIndexByte(tag, '-')
	if i < 0 || strings.Count(tag[:i], "-") < 3 {
		return 0
	}
	n, err := strconv.ParseInt(tag[i+1:], 16, 64)
	if err != nil {
		return 0
	}
	return n
}

func tag(info os.FileInfo, name string) string {
	var d files.Details
	Identify(&d, info, nil, name)
	return d.ETag
}
