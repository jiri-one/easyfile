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
	for _, how := range []string{"stop", "crash"} {
		t.Run(how, func(t *testing.T) { cancelWithSourceOffline(t, how == "crash") })
	}
}

func cancelWithSourceOffline(t *testing.T, crash bool) {
	state, to := t.TempDir(), t.TempDir()
	d := &awaySource{FS: &local.FS{}, source: t.TempDir() + "/large"}
	check(t, os.WriteFile(d.source, make([]byte, 1<<20), 0600))
	m, err := New(state, d, nil)
	check(t, err)
	j, err := m.Start("", api.JobSpec{Kind: api.Copy, Dest: &api.Location{Path: to}, Sources: []api.Location{{FS: "nas", Path: d.source}}})
	check(t, err)
	wait(t, m, j.ID, api.Waiting)
	if crash {
		m.cancel()
	} else {
		m.Close()
	}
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

type interruptedTarget struct {
	files.FS
	offset  int64
	reading chan struct{}
}

func (d interruptedTarget) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d interruptedTarget) Partial(context.Context, string, string) (int64, error) {
	return d.offset, nil
}

func (d interruptedTarget) Put(ctx context.Context, path string, r io.Reader, opts files.PutOptions) error {
	if _, err := io.CopyN(io.Discard, r, 4096); err != nil {
		return err
	}
	close(d.reading)
	<-ctx.Done()
	return ctx.Err()
}

func TestRestartsOnlyCountConfirmedBytes(t *testing.T) {
	state, from, to := t.TempDir(), t.TempDir()+"/large", t.TempDir()
	check(t, os.WriteFile(from, make([]byte, 2<<20), 0600))
	const step = 4096
	var id string
	for restart := range 10 {
		d := interruptedTarget{FS: &local.FS{}, offset: int64(min(restart, 6) * step), reading: make(chan struct{})}
		m, err := New(state, d, nil)
		check(t, err)
		t.Cleanup(m.cancel)
		if restart == 0 {
			job, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: from}}, Dest: &api.Location{FS: "nas", Path: to}})
			check(t, err)
			id = job.ID
		} else {
			m.Restart()
		}
		if restart == 9 {
			job, err := m.Get("", id)
			check(t, err)
			if job.State != api.Failed || len(job.Errors) != 1 || !strings.Contains(job.Errors[0].Message, "three interruptions") {
				t.Fatal("sent bytes counted as stored", job)
			}
			return
		}
		select {
		case <-d.reading:
		case <-time.After(time.Second):
			t.Fatal("stopped despite confirmed progress", restart, m.List(""))
		}
		m.cancel()
	}
}

func TestResumedCopyReportsWhatLeftItsSource(t *testing.T) {
	for _, skipped := range []bool{false, true} {
		state, from, to := t.TempDir(), t.TempDir()+"/tree", t.TempDir()
		check(t, os.MkdirAll(from+"/usb/photos", 0700))
		check(t, os.WriteFile(from+"/file", make([]byte, 4096), 0600))
		if skipped {
			check(t, os.Mkdir(to+"/tree", 0700))
			check(t, os.WriteFile(to+"/tree/usb", nil, 0600))
		}
		var id string
		for range 3 {
			d := interruptedTarget{FS: &local.FS{}, reading: make(chan struct{})}
			m, err := New(state, d, nil)
			check(t, err)
			if id == "" {
				job, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: from}}, Dest: &api.Location{Path: to}, Conflicts: api.Skip})
				check(t, err)
				id = job.ID
			} else {
				m.Restart()
			}
			<-d.reading
			m.Close()
			if !skipped {
				check(t, os.RemoveAll(from+"/usb"))
			}
		}
		m := manager(t, state)
		m.Restart()
		done := wait(t, m, id, api.Done)
		if skipped && done.ErrorCount != 0 || !skipped && (done.ErrorCount != 1 || done.Errors[0].Code != files.NotFound || done.Errors[0].Path != to) {
			t.Fatal(skipped, done)
		}
	}
}
