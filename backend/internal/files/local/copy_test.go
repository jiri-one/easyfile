package local

import (
	"bytes"
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

func TestCopyDuringMetadataChange(t *testing.T) {
	dir := t.TempDir()
	src, dst := dir+"/source", dir+"/copy"
	must(t, os.WriteFile(src, []byte("data"), 0600))
	disk := &FS{}
	info, err := disk.Stat(t.Context(), src)
	must(t, err)
	err = disk.Copy(t.Context(), src, dst, info.Entry, files.PutOptions{Size: 4}, func(n int64) error {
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
		err = disk.Copy(t.Context(), src, dst, info.Entry, opts, func(int64) error { return context.Canceled })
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

func TestCopyRejectsRewriteWithSameTimestamp(t *testing.T) {
	dir := t.TempDir()
	src, dst := dir+"/in", dir+"/out"
	disk := &FS{}
	const size = 2 << 20
	stamp := time.Unix(1000, 0)
	must(t, os.WriteFile(src, bytes.Repeat([]byte("a"), size), 0600))
	must(t, os.Chtimes(src, stamp, stamp))
	info, err := disk.Stat(t.Context(), src)
	must(t, err)
	opts := files.PutOptions{Size: size, Part: "copy"}
	var edited bool
	err = disk.Copy(t.Context(), src, dst, info.Entry, opts, func(n int64) error {
		if n > 0 && !edited {
			edited = true
			must(t, os.WriteFile(src, bytes.Repeat([]byte("b"), size), 0600))
			return os.Chtimes(src, stamp, stamp)
		}
		return nil
	})
	if err == nil {
		t.Fatal("published mixed contents")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestActivePartCannotBeDroppedOrSwapped(t *testing.T) {
	root := t.TempDir()
	src, dst := root+"/in", root+"/out"
	disk := &FS{}
	must(t, os.WriteFile(src, []byte("first"), 0600))
	info, err := disk.Stat(t.Context(), src)
	must(t, err)
	opts := files.PutOptions{Size: 5, Part: "session"}
	err = disk.Copy(t.Context(), src, dst, info.Entry, opts, func(n int64) error {
		if n > 0 {
			if disk.DropPartial(t.Context(), dst, opts.Part) == nil {
				t.Error("dropped active part")
			}
			part, err := partName(dst, opts.Part)
			must(t, err)
			must(t, os.Rename(part, part+".old"))
			must(t, os.WriteFile(part, []byte("other"), 0600))
		}
		return nil
	})
	if err == nil {
		t.Fatal("published a different part")
	}
}

func TestCopyModeRespectsOwner(t *testing.T) {
	uid := uint32(os.Geteuid())
	const mode = 0750 | os.ModeSetuid | os.ModeSetgid
	if copyMode(mode, uid) != mode || copyMode(mode, uid+1) != 0750 {
		t.Fatal("wrong special bits")
	}
}

func TestOwnerCheckDoesNotCreateDirectoryEntries(t *testing.T) {
	dir := t.TempDir()
	info, err := os.Stat(dir)
	must(t, err)
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	must(t, err)
	defer unix.Close(fd)
	_, err = unix.InotifyAddWatch(fd, dir, unix.IN_CREATE|unix.IN_OPEN)
	must(t, err)
	must(t, checkOwner(dir, info))
	var events [512]byte
	if n, err := unix.Read(fd, events[:]); err != unix.EAGAIN {
		t.Fatalf("probe for own file: %d bytes, %v", n, err)
	}

	_, err = unix.InotifyAddWatch(fd, dir, unix.IN_CREATE)
	must(t, err)
	file, err := os.OpenFile(dir, unix.O_TMPFILE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	must(t, file.Close())
	info.Sys().(*syscall.Stat_t).Uid++
	if err := checkOwner(dir, info); !errors.Is(err, unix.EPERM) {
		t.Fatal(err)
	}
	if n, err := unix.Read(fd, events[:]); err != unix.EAGAIN {
		t.Fatalf("named probe for another owner: %d bytes, %v", n, err)
	}
}
