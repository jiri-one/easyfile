package local

import (
	"golang.org/x/sys/unix"
	"testing"
)

func TestVolatileFileNumbers(t *testing.T) {
	for _, magic := range []uint32{unix.EXFAT_SUPER_MAGIC, unix.MSDOS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC} {
		if stableInodes(magic) {
			t.Errorf("trusted inode on %x", magic)
		}
	}
	if !stableInodes(unix.EXT4_SUPER_MAGIC) {
		t.Fatal("ignored stable inode")
	}
}
