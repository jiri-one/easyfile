package local

import (
	"bytes"
	"context"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/unix"
)

type writeAt func([]byte, int64) (int, error)

func (w writeAt) WriteAt(b []byte, offset int64) (int, error) {
	return w(b, offset)
}

func TestSmallSynchronousWrite(t *testing.T) {
	for _, size := range []int64{7, 64 << 10, 1 << 20} {
		writes := 0
		out := writeAt(func(b []byte, at int64) (int, error) {
			writes++
			if int64(len(b)) != size || at != 0 {
				t.Error(size, len(b), at)
			}
			return len(b), nil
		})
		must(t, copySynchronous(t.Context(), bytes.NewReader(make([]byte, size)), out, 0, 0, size, func(int64) error { return nil }))
		if writes != 1 {
			t.Error(size, writes)
		}
	}
}

func TestSynchronousWriteWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const size = 17<<20 + 53
		first := make(chan struct{})
		written := make(chan int64, 18)
		out := writeAt(func(b []byte, offset int64) (int, error) {
			if offset == 0 {
				<-first
			}
			written <- offset
			return len(b), nil
		})
		var progress int64
		done := make(chan error, 1)
		go func() {
			done <- copySynchronous(t.Context(), bytes.NewReader(make([]byte, size)), out, 0, 0, size, func(n int64) error {
				progress += n
				return nil
			})
		}()
		synctest.Wait()
		if len(written) != 7 {
			t.Error(len(written))
		}
		for len(written) > 0 {
			if offset := <-written; offset >= 8<<20 {
				t.Error("write past the window", offset)
			}
		}
		close(first)
		if err := <-done; err != nil || progress != size {
			t.Fatal(progress, err)
		}
	})
}

func TestStoppingWaitsForOutstandingWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		out := writeAt(func(b []byte, offset int64) (int, error) {
			if offset == 0 {
				<-started
			} else {
				close(started)
				<-release
			}
			return len(b), nil
		})
		stopped, done := make(chan struct{}), make(chan error, 1)
		go func() {
			done <- copySynchronous(t.Context(), bytes.NewReader(make([]byte, 2<<20)), out, 0, 0, 2<<20, func(int64) error {
				close(stopped)
				return context.Canceled
			})
		}()
		<-stopped
		synctest.Wait()
		if len(done) != 0 {
			t.Error("returned while a writer was active")
		}
		close(release)
		if err := <-done; err != context.Canceled {
			t.Fatal(err)
		}
	})
}

func TestSynchronousFileSystems(t *testing.T) {
	for _, tt := range []struct {
		magic           uint32
		parallel, clone bool
	}{
		{unix.EXT4_SUPER_MAGIC, true, false},
		{unix.FUSE_SUPER_MAGIC, true, false},
		{unix.BTRFS_SUPER_MAGIC, true, true},
		{unix.XFS_SUPER_MAGIC, true, true},
		{unix.NFS_SUPER_MAGIC, false, false},
		{unix.SMB_SUPER_MAGIC, false, false},
		{unix.SMB2_SUPER_MAGIC, false, false},
		{unix.CIFS_SUPER_MAGIC, false, false},
	} {
		if parallel, clone := synchronous(tt.magic); parallel != tt.parallel || clone != tt.clone {
			t.Errorf("%x: parallel %t, clone %t", tt.magic, parallel, clone)
		}
	}
}

func TestWholeFileClone(t *testing.T) {
	dir := t.TempDir()
	in, err := os.Create(dir + "/source")
	must(t, err)
	defer in.Close()
	_, err = in.WriteString("contents")
	must(t, err)
	out, err := os.Create(dir + "/copy")
	must(t, err)
	defer out.Close()
	cloned, err := tryClone(in, out)
	must(t, err)
	if !cloned {
		if err := unix.IoctlFileClone(int(out.Fd()), int(in.Fd())); err == nil {
			t.Fatal("missed a supported clone")
		}
		t.Log("file system refused cloning")
		return
	}
	got, err := os.ReadFile(out.Name())
	must(t, err)
	if string(got) != "contents" {
		t.Fatal(string(got))
	}
}

func TestHungDiskLeavesBlocksForOtherCopies(t *testing.T) {
	in := bytes.NewReader(make([]byte, writeWindow))
	started, release := make(chan struct{}, 2*writers), make(chan struct{})
	hung := writeAt(func(b []byte, offset int64) (int, error) {
		started <- struct{}{}
		<-release
		return len(b), nil
	})
	advance := func(int64) error { return nil }
	stuck, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 2)
	for range 2 {
		go func() {
			done <- copySynchronous(stuck, in, hung, 1, 0, writeWindow, advance)
		}()
	}
	for range 2 * writers {
		<-started
	}
	cancel()
	defer func() {
		close(release)
		<-done
		<-done
	}()
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	out, err := os.CreateTemp(t.TempDir(), "copy")
	must(t, err)
	defer out.Close()
	must(t, copySynchronous(ctx, in, out, 2, 0, 1, advance))
	must(t, compareContents(ctx, out, out, 1))
}
