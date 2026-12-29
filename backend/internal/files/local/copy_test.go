package local

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func TestCopyDuringMetadataChange(t *testing.T) {
	dir := t.TempDir()
	src, dst := dir+"/source", dir+"/copy"
	must(t, os.WriteFile(src, []byte("data"), 0600))
	disk := &FS{}
	info, err := disk.Stat(t.Context(), src)
	must(t, err)
	err = disk.Copy(t.Context(), src, dst, info.Entry, files.PutOptions{Size: 4}, false, func(n int64) error {
		return os.Chmod(src, 0644)
	})
	must(t, err)
	data, err := os.ReadFile(dst)
	must(t, err)
	if string(data) != "data" {
		t.Fatal(data)
	}
}

func TestInterruptedCopyNeverPublishes(t *testing.T) {
	for _, replace := range []bool{false, true} {
		dir := t.TempDir()
		src, dst := dir+"/source", dir+"/dest"
		must(t, os.WriteFile(src, []byte("data"), 0600))
		if replace {
			must(t, os.WriteFile(dst, []byte("old"), 0600))
		}
		disk := &FS{}
		info, err := disk.Stat(t.Context(), src)
		must(t, err)
		opts := files.PutOptions{Size: 4, Replace: replace}
		err = disk.Copy(t.Context(), src, dst, info.Entry, opts, false, func(int64) error { return context.Canceled })
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		data, err := os.ReadFile(dst)
		if replace && string(data) != "old" || !replace && !os.IsNotExist(err) {
			t.Fatal(data, err)
		}
		entries, err := os.ReadDir(dir)
		must(t, err)
		for _, e := range entries {
			if e.Name() != "source" && e.Name() != "dest" {
				t.Fatal("leftover", e.Name())
			}
		}
	}
}
