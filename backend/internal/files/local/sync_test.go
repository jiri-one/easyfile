package local

import (
	"errors"
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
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
