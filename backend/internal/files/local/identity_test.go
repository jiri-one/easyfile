package local

import (
	"errors"
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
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

func TestRenameCasePreservesTwoNames(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(dir+"/draft", nil, 0600))
	if !singleName(dir, "draft", "Draft") {
		t.Fatal("missed original")
	}
	if _, err := os.Stat(dir + "/Draft"); err == nil {
		must(t, (&FS{}).Rename(t.Context(), dir+"/draft", dir+"/Draft", false))
		if !singleName(dir, "Draft", "draft") {
			t.Fatal("case unchanged")
		}
		return
	}
	must(t, os.Link(dir+"/draft", dir+"/Draft"))
	if singleName(dir, "draft", "Draft") {
		t.Fatal("missed second link")
	}
	if err := (&FS{}).Rename(t.Context(), dir+"/draft", dir+"/Draft", false); !errors.Is(err, unix.EEXIST) {
		t.Fatal(err)
	}
}

func TestBusyPartWaits(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "part")
	must(t, err)
	defer f.Close()
	unlock, err := lockPart(f)
	must(t, err)
	defer unlock()
	if _, err := lockPart(f); files.CodeOf(err) != files.Offline || !errors.Is(err, unix.EBUSY) {
		t.Fatal(err)
	}
}
