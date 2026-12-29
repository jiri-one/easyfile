package jobs

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type blockedDisk struct {
	files.FS
	first            atomic.Bool
	started, release chan struct{}
	done             chan struct{}
}

func (d *blockedDisk) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d *blockedDisk) Put(ctx context.Context, path string, r io.Reader, opts files.PutOptions) error {
	if d.first.CompareAndSwap(false, true) {
		if d.done != nil {
			defer close(d.done)
		}
		r = &slowReader{Reader: r, disk: d}
	}
	return d.FS.Put(ctx, path, r, opts)
}

type slowReader struct {
	io.Reader
	disk *blockedDisk
	once sync.Once
}

func (s *slowReader) Read(b []byte) (int, error) {
	s.once.Do(func() {
		close(s.disk.started)
		<-s.disk.release
	})
	return s.Reader.Read(b)
}

func TestConcurrentJobsKeepSeparatePartialFiles(t *testing.T) {
	dir := t.TempDir()
	check(t, os.Mkdir(dir+"/out", 0700))
	check(t, os.WriteFile(dir+"/data", []byte("complete"), 0600))
	disk := &blockedDisk{FS: &local.FS{}, started: make(chan struct{}), release: make(chan struct{})}
	m, err := New(dir, disk, nil)
	check(t, err)
	defer m.Close()
	release := sync.OnceFunc(func() { close(disk.release) })
	defer release()
	spec := api.JobSpec{
		Kind: api.Copy, Sources: []api.Location{{Path: dir + "/data"}}, Dest: &api.Location{Path: dir + "/out"},
	}
	first, err := m.Start("", spec)
	check(t, err)
	select {
	case <-disk.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first copy stalled")
	}
	second, err := m.Start("", spec)
	check(t, err)
	second = wait(t, m, second.ID, api.Done)
	release()
	first = wait(t, m, first.ID, api.Done)
	if first.ErrorCount+second.ErrorCount != 1 {
		t.Fatal(first, second)
	}
	names, err := os.ReadDir(dir + "/out")
	check(t, err)
	if len(names) != 1 || names[0].Name() != "data" {
		t.Fatal(names)
	}
	body, err := os.ReadFile(dir + "/out/data")
	check(t, err)
	if string(body) != "complete" {
		t.Fatal(string(body))
	}
}

func TestCancelStuckWorkerAndForget(t *testing.T) {
	dir := t.TempDir()
	check(t, os.WriteFile(dir+"/data", []byte("file"), 0600))
	d := &blockedDisk{FS: &local.FS{}, done: make(chan struct{}), started: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(d.release) })
	defer release()
	state := t.TempDir()
	m, err := New(state, d, nil)
	check(t, err)
	defer m.Close()
	j, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: dir + "/data"}}, Dest: &api.Location{Path: t.TempDir()}})
	check(t, err)
	select {
	case <-d.started:
	case <-time.After(5 * time.Second):
		t.Fatal("did not start")
	}
	check(t, m.Action("", j.ID, "cancel", api.Answer{}))
	wait(t, m, j.ID, api.Cancelled)
	check(t, m.Action("", j.ID, "forget", api.Answer{}))
	release()
	<-d.done
	if _, err := m.Get("", j.ID); files.CodeOf(err) != files.NotFound {
		t.Fatal(err)
	}
}

type awaySource struct {
	files.FS
	source string
	away   atomic.Bool
}

func (d *awaySource) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d *awaySource) Stat(ctx context.Context, p string) (files.Details, error) {
	if d.away.Load() && p == d.source {
		return files.Details{}, &files.Error{Code: files.Offline}
	}
	return d.FS.Stat(ctx, p)
}

func (d *awaySource) Open(context.Context, string, int64) (io.ReadCloser, error) {
	return io.NopCloser(io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(&files.Error{Code: files.Offline}))), nil
}

func TestCancelAfterRestartWithSourceOffline(t *testing.T) {
	state, to := t.TempDir(), t.TempDir()
	d := &awaySource{FS: &local.FS{}, source: t.TempDir() + "/large"}
	check(t, os.WriteFile(d.source, make([]byte, 1<<20), 0600))
	m, err := New(state, d, nil)
	check(t, err)
	j, err := m.Start("", api.JobSpec{Kind: api.Copy, Dest: &api.Location{Path: to}, Sources: []api.Location{{FS: "nas", Path: d.source}}})
	check(t, err)
	wait(t, m, j.ID, api.Waiting)
	m.Close()
	list, err := os.ReadDir(to)
	if err != nil || len(list) != 1 || !strings.HasSuffix(list[0].Name(), ".part") {
		t.Fatal(list, err)
	}
	d.away.Store(true)
	m, err = New(state, d, nil)
	check(t, err)
	defer m.Close()
	m.Restart()
	wait(t, m, j.ID, api.Waiting)
	check(t, m.Action("", j.ID, "cancel", api.Answer{}))
	wait(t, m, j.ID, api.Cancelled)
	if list, err := os.ReadDir(to); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}

func TestCloseImmediatelyAfterCancel(t *testing.T) {
	state, to := t.TempDir(), t.TempDir()
	d := &awaySource{FS: &local.FS{}, source: t.TempDir() + "/missing"}
	d.away.Store(true)
	m, err := New(state, d, nil)
	check(t, err)
	j, err := m.Start("", api.JobSpec{Kind: api.Copy, Dest: &api.Location{Path: to}, Sources: []api.Location{{FS: "nas", Path: d.source}}})
	check(t, err)
	wait(t, m, j.ID, api.Waiting)
	check(t, m.Action("", j.ID, "cancel", api.Answer{}))
	m.Close()
	m = manager(t, state)
	m.Restart()
	wait(t, m, j.ID, api.Cancelled)
}
