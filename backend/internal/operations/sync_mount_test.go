package operations

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
)

type diskProgress struct {
	*testRun
	bytes int64
	step  func(int64)
}

func (r *diskProgress) Advance(_ string, _, n int64) {
	r.bytes += n
	if r.step != nil && n > 0 {
		r.step(r.bytes)
	}
}

func TestCopyOnSynchronousMount(t *testing.T) {
	const env = "EASYFILE_SYNC_COPY"
	switch os.Getenv(env) {
	case "":
		cmd := exec.Command(os.Args[0], "-test.run=^TestCopyOnSynchronousMount$", "-test.v")
		cmd.Env = append(os.Environ(), env+"=mount")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:  unix.CLONE_NEWUSER | unix.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{HostID: os.Geteuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{HostID: os.Getegid(), Size: 1}},
		}
		log, err := cmd.CombinedOutput()
		if errors.Is(err, os.ErrPermission) || errors.Is(err, unix.EINVAL) || err == nil && bytes.Contains(log, []byte("--- SKIP: TestCopyOnSynchronousMount ")) {
			t.Skip(err, string(log))
		}
		if err != nil {
			t.Fatal(err, string(log))
		}
		t.Log(string(log))
		return
	case "crash":
		dir, err := os.Getwd()
		must(t, err)
		r := &diskProgress{testRun: &testRun{disk: &local.FS{}}, step: func(n int64) {
			if n >= 9<<20 {
				unix.Kill(os.Getpid(), unix.SIGKILL)
			}
		}}
		_, err = Run(t.Context(), r, job(api.Copy, dir+"/out", dir+"/data"), r, Options{})
		t.Fatal("copy did not stop", err, r.errors)
	}

	dir := t.TempDir()
	dst, src := dir+"/out", dir+"/data"
	must(t, os.Mkdir(dst, 0700))
	if err := unix.Mount("test", dst, "tmpfs", unix.MS_SYNCHRONOUS, "size=32m"); errors.Is(err, os.ErrPermission) {
		t.Skip(err)
	} else {
		must(t, err)
	}
	defer unix.Unmount(dst, 0)
	var st unix.Statfs_t
	must(t, unix.Statfs(dst, &st))
	if st.Flags&unix.ST_SYNCHRONOUS == 0 {
		t.Skip("tmpfs does not report sync")
	}
	body := make([]byte, 20<<20+53)
	for i := range body {
		body[i] = byte(i%251 + 1)
	}
	must(t, os.WriteFile(src, body, 0600))
	spec := job(api.Copy, dst, src)
	disk := &local.FS{}

	t.Run("restart", func(t *testing.T) {
		child := exec.Command(os.Args[0], "-test.run=^TestCopyOnSynchronousMount$")
		child.Dir, child.Env = dir, append(os.Environ(), env+"=crash")
		log, err := child.CombinedOutput()
		if err == nil || child.ProcessState == nil || child.ProcessState.Sys().(syscall.WaitStatus).Signal() != unix.SIGKILL {
			t.Fatal(err, string(log))
		}
		entries, err := os.ReadDir(dst)
		must(t, err)
		if len(entries) != 1 || entries[0].Name() == "data" {
			t.Fatal(entries)
		}
		f, err := os.OpenFile(dst+"/"+entries[0].Name(), os.O_RDWR, 0)
		must(t, err)
		info, err := f.Stat()
		must(t, err)
		if info.Size() < 9<<20 || info.Size() > 17<<20 {
			t.Fatal(info.Size())
		}
		// Make the earliest possible unfinished write deterministic.
		must(t, unix.Fallocate(int(f.Fd()), unix.FALLOC_FL_PUNCH_HOLE|unix.FALLOC_FL_KEEP_SIZE, info.Size()-(8<<20), 1<<20))
		must(t, f.Close())
		r := &diskProgress{testRun: &testRun{disk: disk}}
		_, err = Run(t.Context(), r, spec, r, Options{Resume: true})
		must(t, err)
		if len(r.errors) != 0 || r.bytes != int64(len(body)) {
			t.Fatal(r.bytes, r.errors)
		}
		got, err := os.ReadFile(dst + "/data")
		must(t, err)
		if !bytes.Equal(got, body) {
			t.Fatal("changed on restart")
		}
		must(t, os.Remove(dst+"/data"))
	})

	for _, cause := range []error{context.Canceled, ErrStopping} {
		t.Run(cause.Error(), func(t *testing.T) {
			ctx, stop := context.WithCancelCause(t.Context())
			defer stop(nil)
			r := &diskProgress{testRun: &testRun{disk: disk}, step: func(int64) { stop(cause) }}
			_, err := Run(ctx, r, spec, r, Options{})
			if !errors.Is(err, cause) {
				t.Fatal(err, r.errors)
			}
			entries, err := os.ReadDir(dst)
			must(t, err)
			if cause == ErrStopping {
				if len(entries) != 1 || entries[0].Name() == "data" {
					t.Fatal(entries)
				}
				must(t, os.Remove(dst+"/"+entries[0].Name()))
			} else if len(entries) != 0 {
				t.Fatal(entries)
			}
		})
	}

	t.Run("source changed", func(t *testing.T) {
		f, err := os.OpenFile(src, os.O_WRONLY, 0)
		must(t, err)
		defer f.Close()
		info, err := f.Stat()
		must(t, err)
		r := &diskProgress{testRun: &testRun{disk: disk}}
		r.step = func(int64) {
			r.step = nil
			if _, err := f.WriteAt([]byte{0}, 0); err != nil {
				t.Error(err)
			}
			if err := os.Chtimes(src, info.ModTime(), info.ModTime()); err != nil {
				t.Error(err)
			}
		}
		_, err = Run(t.Context(), r, spec, r, Options{})
		must(t, err)
		if len(r.errors) != 1 || files.CodeOf(r.errors[0]) != files.Invalid {
			t.Fatal(r.errors)
		}
		if _, err := os.Stat(dst + "/data"); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})

	t.Run("full", func(t *testing.T) {
		must(t, os.WriteFile(dst+"/fill", body[:18<<20], 0600))
		defer os.Remove(dst + "/fill")
		detail, err := disk.Stat(t.Context(), src)
		must(t, err)
		before := runtime.NumGoroutine()
		for range 3 {
			err := disk.Copy(t.Context(), src, dst+"/data", detail.Entry, files.PutOptions{Size: detail.Entry.Size}, func(int64) error { return nil })
			if files.CodeOf(err) != files.NoSpace {
				t.Fatal(err)
			}
		}
		if n := runtime.NumGoroutine(); n > before {
			t.Fatalf("%d workers left", n-before)
		}
	})

	t.Run("holes", func(t *testing.T) {
		in, err := os.Create(dst + "/sparse")
		must(t, err)
		_, err = in.WriteAt(body[:10<<20], 2<<20)
		must(t, err)
		_, err = in.WriteAt(body[:4096], 17<<20)
		must(t, err)
		must(t, in.Truncate(19<<20))
		must(t, in.Close())
		r := &diskProgress{testRun: &testRun{disk: disk}}
		spec := job(api.Copy, dst, dst+"/sparse")
		spec.Name = "clone"
		_, err = Run(t.Context(), r, spec, r, Options{})
		must(t, err)
		if len(r.errors) != 0 || r.bytes != 19<<20 {
			t.Fatal(r.bytes, r.errors)
		}
		info, err := os.Stat(dst + "/clone")
		must(t, err)
		if info.Sys().(*syscall.Stat_t).Blocks*512 > 11<<20 {
			t.Fatal("allocated holes")
		}
		want, err := os.ReadFile(dst + "/sparse")
		must(t, err)
		got, err := os.ReadFile(dst + "/clone")
		must(t, err)
		if !bytes.Equal(got, want) {
			t.Fatal("changed sparse data")
		}
	})
}
