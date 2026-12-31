//go:build linux && !android && (amd64 || arm64)

package mount

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
)

type mountedDisk struct {
	files.FS
	dir  string
	away atomic.Bool
}

func (d *mountedDisk) Stat(ctx context.Context, p string) (files.Details, error) {
	if d.away.Load() {
		return files.Details{}, &files.Error{Code: files.Offline}
	}
	return d.FS.Stat(ctx, d.dir+p)
}

func (d *mountedDisk) Open(ctx context.Context, p string, off int64) (io.ReadCloser, error) {
	return d.FS.Open(ctx, d.dir+p, off)
}

func (d *mountedDisk) Put(ctx context.Context, p string, r io.Reader, o files.PutOptions) error {
	if d.away.Load() {
		return &files.Error{Code: files.Offline}
	}
	return d.FS.Put(ctx, d.dir+p, r, o)
}

func mounted(t *testing.T) (*mountedDisk, *Mount, string) {
	t.Helper()
	d := &mountedDisk{FS: &local.FS{}, dir: t.TempDir()}
	m, name := mountPlace(t, d)
	return d, m, name
}

func mountPlace(t *testing.T, place files.FS) (*Mount, string) {
	t.Helper()
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip(err)
	}
	m := New(t.TempDir(), t.TempDir(), folders{remote: place}, func() []api.Connection {
		return []api.Connection{{ID: "nas"}}
	})
	t.Cleanup(m.Close)
	name, err := m.LocalPath(t.Context(), api.Location{FS: "nas", Path: "/test"})
	if err != nil {
		t.Fatal(err)
	}
	return m, name
}

// A preemption signal of the Go runtime would interrupt a close that saves the file.
// Starting a program, also for mounting, ends the hold.
func holdSignals(t *testing.T) {
	t.Helper()
	runtime.LockOSThread()
	mask := unix.Sigset_t{Val: [16]uint64{1 << (unix.SIGURG - 1)}}
	if err := unix.PthreadSigmask(unix.SIG_BLOCK, &mask, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWatchTellsThatDiskWentAway(t *testing.T) {
	_, m, name := mounted(t)
	changed := make(chan struct{}, 10)
	go (&local.FS{}).Watch(t.Context(), filepath.Dir(name), func() { changed <- struct{}{} })
	time.Sleep(50 * time.Millisecond)
	select {
	case <-changed:
		t.Fatal("nothing has happened yet")
	default:
	}
	m.Close()
	select {
	case <-changed:
	case <-time.After(3 * time.Second):
		t.Fatal("unmounting was not noticed")
	}
}

func TestMountedLinkStaysInsideConnection(t *testing.T) {
	f := remoteFolder{stat: func(context.Context, string) (files.Details, error) {
		entry := files.Entry{Kind: files.Link, Target: "\U0010ff00../other", Mode: 0777}
		return files.Details{Entry: entry}, nil
	}}
	_, name := mountPlace(t, f)
	link, err := os.Readlink(name)
	if err != nil || link != filepath.Join(filepath.Dir(name), "other") {
		t.Fatal(link, err)
	}
}

type growingFile struct {
	files.FS
	data *bytes.Reader
}

func (f growingFile) Open(context.Context, string, int64) (io.ReadCloser, error) {
	return io.NopCloser(f.data), nil
}

func TestMountedEditStopsAtAdvertisedSize(t *testing.T) {
	f := growingFile{data: bytes.NewReader(make([]byte, 4096))}
	m := &Mount{edits: t.TempDir()}
	h := handle{node: &node{mount: m}, place: f, entry: files.Entry{Size: 10}}
	if err := h.edit(t.Context(), false); err == nil || f.data.Len() != 4096-11 {
		t.Fatal("read beyond the first extra byte", f.data.Len(), err)
	}
	if left, err := os.ReadDir(m.edits); err != nil || len(left) != 0 || h.node.writer != nil {
		t.Fatal("unfinished edit remained", err)
	}
}

func TestMountedReadAndEdit(t *testing.T) {
	data := bytes.Repeat([]byte("abcd567"), 300000)
	if name := os.Getenv("EASYFILE_TEST_MMAP"); name != "" {
		r, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		mapped, err := unix.Mmap(int(r.Fd()), 0, len(data), unix.PROT_READ, unix.MAP_PRIVATE)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Munmap(mapped)
		if !bytes.Equal(mapped, data) {
			t.Error("mapped data does not match")
		}
		return
	}
	d, m, name := mounted(t)
	if err := os.WriteFile(d.dir+"/test", data, 0600); err != nil {
		t.Fatal(err)
	}
	// The process serving FUSE cannot fault on its own pages during a GC pause.
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMountedReadAndEdit$")
	child.Env = append(os.Environ(), "EASYFILE_TEST_MMAP="+name)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Busy() {
		t.Error("open edit did not hold mount")
	}
	if _, err = f.WriteAt([]byte("new"), 105); err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(2048); err != nil {
		t.Fatal(err)
	}
	if err = f.Sync(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	copy(data[105:], "new")
	got, err := os.ReadFile(d.dir + "/test")
	if err != nil || !bytes.Equal(got, data[:2048]) {
		t.Fatal("remote edit", len(got), err)
	}
	holdSignals(t)
	if err = os.WriteFile(filepath.Dir(name)+"/new", []byte("created"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(d.dir + "/new")
	if string(got) != "created" || err != nil {
		t.Fatal(err)
	}
}

func TestMountedFailedCloseKeepsEdit(t *testing.T) {
	for _, away := range []bool{false, true} {
		d, m, name := mounted(t)
		if err := os.WriteFile(d.dir+"/test", []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString("edited"); err != nil {
			t.Fatal(err)
		}
		want, code := "old", syscall.EHOSTUNREACH
		if away {
			d.away.Store(true)
		} else {
			want, code = "other program", syscall.ESTALE
			if err = os.WriteFile(d.dir+"/test", []byte(want), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err = f.Close(); !errors.Is(err, code) {
			t.Fatalf("close: %v, want %v", err, code)
		}
		for end := time.Now().Add(time.Second); m.Busy() && time.Now().Before(end); {
			time.Sleep(time.Millisecond)
		}
		edits, err := os.ReadDir(m.edits)
		if m.Busy() || err != nil || len(edits) != 1 {
			t.Fatal("missing temporary file", err)
		}
		b, err := os.ReadFile(filepath.Join(m.edits, edits[0].Name()))
		if err != nil || string(b) != "edited" {
			t.Fatal("wrong recovery data", err)
		}
		b, err = os.ReadFile(d.dir + "/test")
		if err != nil || string(b) != want {
			t.Fatal("overwrote existing file", err)
		}
	}
}

type blockedOpen struct {
	files.FS
	entered chan struct{}
}

func (f blockedOpen) Open(ctx context.Context, _ string, _ int64) (io.ReadCloser, error) {
	close(f.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestCancelMountedOpen(t *testing.T) {
	mountCtx, stop := context.WithCancel(t.Context())
	defer stop()
	request, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := blockedOpen{entered: make(chan struct{})}
	h := handle{node: &node{mount: &Mount{ctx: mountCtx}}, place: f, entry: files.Entry{Size: 1}}
	result := make(chan syscall.Errno, 1)
	go func() {
		_, code := h.Read(request, make([]byte, 1), 0)
		result <- code
	}()
	<-f.entered
	cancel()
	select {
	case code := <-result:
		if code != syscall.EINTR {
			t.Fatal(code)
		}
	case <-time.After(time.Second):
		t.Fatal("read still blocked after cancellation")
	}
}

type mountedRanges struct {
	files.FS
	data []byte
}

func (f mountedRanges) Open(context.Context, string, int64) (io.ReadCloser, error) {
	return nil, errors.New("retained a download slot")
}

func (f mountedRanges) ReadRange(ctx context.Context, name string, b []byte, off, size int64) error {
	if size != int64(len(f.data)) || len(b) > 512<<10 {
		return errors.New("unbounded read")
	}
	copy(b, f.data[off:])
	return nil
}

func TestMountedReadRanges(t *testing.T) {
	f := mountedRanges{data: bytes.Repeat([]byte("abcd567"), 200000)}
	h := handle{node: &node{mount: &Mount{ctx: t.Context()}}, place: f, name: "/file",
		entry: files.Entry{Size: int64(len(f.data))}}
	defer h.stop()
	for _, off := range []int64{0, 512<<10 - 100, 1 << 20, 42} {
		got := make([]byte, 4096)
		_, code := h.Read(t.Context(), got, off)
		if code != 0 || !bytes.Equal(got, f.data[off:off+int64(len(got))]) {
			t.Fatal("wrong read", off, code)
		}
	}
}

type changedOnSave struct{ *mountedDisk }

func (d changedOnSave) Put(ctx context.Context, p string, r io.Reader, o files.PutOptions) error {
	if err := os.WriteFile(d.dir+p, []byte("another edit"), 0600); err != nil {
		return err
	}
	return d.mountedDisk.Put(ctx, p, r, o)
}

func TestMountedSaveChecksVersionAtCommit(t *testing.T) {
	disk := changedOnSave{&mountedDisk{FS: &local.FS{}, dir: t.TempDir()}}
	_, name := mountPlace(t, disk)
	file := disk.dir + "/test"
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	holdSignals(t)
	if err := os.WriteFile(name, []byte("my edit"), 0600); !errors.Is(err, syscall.ESTALE) {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "another edit" {
		t.Fatal(string(b), err)
	}
}
