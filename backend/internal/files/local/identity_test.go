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

func TestAttributeSpaceIsOptional(t *testing.T) {
	for _, err := range []error{unix.E2BIG, unix.ENOSPC, unix.ERANGE} {
		if attributeError(err) != nil {
			t.Fatal(err)
		}
	}
	if attributeError(unix.EIO) == nil {
		t.Fatal("ignored I/O error")
	}
}
