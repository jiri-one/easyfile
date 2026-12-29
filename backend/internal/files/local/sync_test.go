package local

import (
	"errors"
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

func TestFlushRejectsReplacedFolder(t *testing.T) {
	dir := t.TempDir() + "/destination"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	handle, err := new(FS).OpenDisk(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := handle.Flush(t.Context()); !errors.Is(err, files.ErrDiskChanged) {
		t.Fatal(err)
	}
}

func TestFlushKnowsWhichDisksAreHidden(t *testing.T) {
	plain, block := unix.Mkdev(0, 42), unix.Mkdev(8, 1)
	for _, c := range []struct {
		device uint64
		magic  uint32
		hidden bool
	}{
		{plain, unix.FUSE_SUPER_MAGIC, true},
		{plain, unix.ECRYPTFS_SUPER_MAGIC, true},
		{block, unix.FUSE_SUPER_MAGIC, false},
		{block, unix.EXT4_SUPER_MAGIC, false},
		{plain, unix.BTRFS_SUPER_MAGIC, false},
	} {
		if hidesDisk(c.device, c.magic) != c.hidden {
			t.Error(c)
		}
	}
}
