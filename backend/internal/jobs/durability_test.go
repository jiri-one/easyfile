package jobs

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type testDisk struct {
	*local.FS
	flush func() error
	deny  atomic.Bool
}

func (d *testDisk) Resolve(_ context.Context, loc api.Location) (files.FS, error) {
	if loc.FS == "usb" {
		return d, nil
	}
	return d.FS, nil
}
func (d *testDisk) OpenDisk(context.Context, string) (files.Disk, error) { return d, nil }
func (d *testDisk) Flush(context.Context) error                          { return d.flush() }
func (d *testDisk) Close() error                                         { return nil }
func (d *testDisk) Put(ctx context.Context, name string, r io.Reader, options files.PutOptions) error {
	if d.deny.Load() && filepath.Base(name) == "b" {
		return &files.Error{Code: files.Denied}
	}
	return d.FS.Put(ctx, name, r, options)
}

func TestRecoverAfterFlushFailure(t *testing.T) {
	for _, failure := range []error{syscall.EIO, files.ErrDiskChanged} {
		t.Run(failure.Error(), func(t *testing.T) {
			from, to := t.TempDir()+"/sample", t.TempDir()
			const data = "original data"
			check(t, os.WriteFile(from, []byte(data), 0600))
			name := to + "/sample"
			entered, release := make(chan struct{}), make(chan struct{})
			var once atomic.Bool
			disk := &testDisk{FS: &local.FS{}, flush: func() error {
				if once.Swap(true) {
					return nil
				}
				close(entered)
				<-release
				return failure
			}}
			m, err := New(t.TempDir(), disk, nil)
			check(t, err)
			defer m.Close()
			job, err := m.Start("", api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: from}}, Dest: &api.Location{FS: "usb", Path: to}})
			check(t, err)
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("flush never started")
			}
			now, err := m.Get("", job.ID)
			check(t, err)
			if !now.Flushing || now.Files.Done != now.Files.Total {
				t.Error(now)
			}
			info, err := os.Stat(name)
			check(t, err)
			check(t, os.WriteFile(name, make([]byte, len(data)), 0600))
			check(t, os.Chtimes(name, info.ModTime(), info.ModTime()))
			close(release)
			if failure != files.ErrDiskChanged {
				first := wait(t, m, job.ID, api.Failed)
				if first.Flushing {
					t.Fatal(first)
				}
				_, err = os.Stat(from)
				check(t, err)
				check(t, m.Action("", job.ID, "retry", api.Answer{}))
			}
			done := wait(t, m, job.ID, api.Done)
			got, err := os.ReadFile(name)
			if err != nil || string(got) != data || done.ErrorCount != 0 || done.Flushing {
				t.Fatal(done, string(got), err)
			}
			if _, err := os.Stat(from); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}

func TestUndoTakesTheLastCommand(t *testing.T) {
	dir, usb := t.TempDir(), t.TempDir()
	for _, name := range []string{"/moved", "/trashed"} {
		check(t, os.WriteFile(dir+name, nil, 0600))
	}
	entered, release := make(chan struct{}), make(chan struct{})
	enter := sync.OnceFunc(func() { close(entered) })
	disk := &testDisk{FS: &local.FS{Home: dir, DataDir: dir + "/data"}, flush: func() error {
		enter()
		<-release
		return nil
	}}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	move, err := m.Start("", api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: dir + "/moved"}}, Dest: &api.Location{FS: "usb", Path: usb}})
	check(t, err)
	<-entered
	if _, err := m.Undoable(); files.CodeOf(err) != files.Busy {
		t.Fatal(err)
	}
	if _, err := m.Undo(false, 0, nil); files.CodeOf(err) != files.Busy {
		t.Fatal(err)
	}
	trash, err := m.Start("", api.JobSpec{Kind: api.Trash, Sources: []api.Location{{Path: dir + "/trashed"}}})
	check(t, err)
	wait(t, m, trash.ID, api.Done)
	if kind := undoable(t, m); kind != "trash" {
		t.Fatal(kind)
	}
	close(release)
	wait(t, m, move.ID, api.Done)
	for _, name := range []string{"/trashed", "/moved"} {
		job, err := m.Undo(false, 0, nil)
		check(t, err)
		if done := wait(t, m, job.ID, api.Done); done.ErrorCount != 0 {
			t.Fatal(done)
		}
		_, err = os.Stat(dir + name)
		check(t, err)
	}
}

func TestRetryAfterRecreatingDestination(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()+"/out"
	check(t, os.Mkdir(dst, 0700))
	spec := api.JobSpec{Kind: api.Copy, Dest: &api.Location{FS: "usb", Path: dst}}
	for _, name := range []string{"a", "b"} {
		check(t, os.WriteFile(src+"/"+name, []byte(name), 0600))
		spec.Sources = append(spec.Sources, api.Location{Path: src + "/" + name})
	}
	disk := &testDisk{FS: &local.FS{}, flush: func() error { return nil }}
	disk.deny.Store(true)
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	j, err := m.Start("", spec)
	check(t, err)
	if done := wait(t, m, j.ID, api.Done); done.ErrorCount != 1 {
		t.Fatal(done)
	}
	check(t, os.Rename(dst, dst+".old"))
	check(t, os.Mkdir(dst, 0700))
	disk.deny.Store(false)
	check(t, m.Action("", j.ID, "retry", api.Answer{}))
	if done := wait(t, m, j.ID, api.Done); done.ErrorCount != 0 {
		t.Fatal(done)
	}
	got, err := os.ReadFile(dst + "/b")
	if err != nil || string(got) != "b" {
		t.Fatal(string(got), err)
	}
}

type failingClose struct {
	*local.FS
	broken atomic.Bool
}

func (d *failingClose) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }
func (d *failingClose) Put(ctx context.Context, name string, r io.Reader, opts files.PutOptions) error {
	if err := d.FS.Put(ctx, name, r, opts); err != nil || !d.broken.Load() {
		return err
	}
	return syscall.EIO
}

func TestRetryDoesNotTakeItsLeftoversForTheUsersFiles(t *testing.T) {
	for _, rule := range []api.Resolution{api.Skip, api.Newer, api.Rename, api.Overwrite} {
		t.Run(string(rule), func(t *testing.T) {
			from, to := t.TempDir()+"/a", t.TempDir()
			check(t, os.WriteFile(from, []byte("whole"), 0600))
			disk := &failingClose{FS: &local.FS{}}
			disk.broken.Store(true)
			m, err := New(t.TempDir(), disk, nil)
			check(t, err)
			defer m.Close()
			j, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: from}}, Dest: &api.Location{Path: to}, Conflicts: rule})
			check(t, err)
			if done := wait(t, m, j.ID, api.Done); done.ErrorCount != 1 {
				t.Fatal(done)
			}
			check(t, os.WriteFile(to+"/a", make([]byte, 5), 0600))
			disk.broken.Store(false)
			check(t, m.Action("", j.ID, "retry", api.Answer{}))
			if rule != api.Overwrite {
				asking := wait(t, m, j.ID, api.Asking)
				if len(asking.Conflicts) != 1 {
					t.Fatal(asking)
				}
				check(t, m.Action("", j.ID, "answer", api.Answer{Conflicts: api.Overwrite}))
			}
			done := wait(t, m, j.ID, api.Done)
			if got, err := os.ReadFile(to + "/a"); err != nil || string(got) != "whole" || done.ErrorCount != 0 {
				t.Fatal(string(got), err, done)
			}
		})
	}
}

func TestForgetAfterFullDisk(t *testing.T) {
	to, from := t.TempDir(), t.TempDir()+"/large"
	check(t, os.WriteFile(from, make([]byte, 1<<20), 0600))
	disk := &fullTarget{FS: &local.FS{}}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	j, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: from}}, Dest: &api.Location{FS: "usb", Path: to}})
	check(t, err)
	wait(t, m, j.ID, api.Failed)
	other := ".large." + strings.Repeat("a", 32) + ".part"
	check(t, os.WriteFile(to+"/"+other, nil, 0600))
	check(t, m.Action("", j.ID, "forget", api.Answer{}))
	entries, err := os.ReadDir(to)
	if err != nil || len(entries) != 1 || entries[0].Name() != other {
		t.Fatal(entries, err)
	}
}

type fullTarget struct{ files.FS }

func (d *fullTarget) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }
func (d *fullTarget) Put(_ context.Context, name string, r io.Reader, opts files.PutOptions) error {
	// A concurrent writer stopped by ENOSPC has to leave its part for Retry.
	if err := os.WriteFile(filepath.Dir(name)+"/.left."+opts.Part+".part", []byte("partial"), 0600); err != nil {
		return err
	}
	return &files.Error{Code: files.NoSpace, Path: name}
}

func TestCancelAfterLastFile(t *testing.T) {
	m := manager(t, t.TempDir())
	source := t.TempDir() + "/data"
	check(t, os.WriteFile(source, []byte("file"), 0600))
	j, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: source}}, Dest: &api.Location{Path: t.TempDir()}})
	check(t, err)
	wait(t, m, j.ID, api.Done)
	check(t, m.Action("", j.ID, "cancel", api.Answer{}))
	wait(t, m, j.ID, api.Done)
}

func TestStopAfterRepeatedDiskChanges(t *testing.T) {
	from := t.TempDir() + "/sample"
	check(t, os.WriteFile(from, []byte("original"), 0600))
	var calls atomic.Int32
	disk := &testDisk{FS: &local.FS{}, flush: func() error {
		calls.Add(1)
		return files.ErrDiskChanged
	}}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	job, err := m.Start("", api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: from}}, Dest: &api.Location{FS: "usb", Path: t.TempDir()}})
	check(t, err)
	j := wait(t, m, job.ID, api.Failed)
	if calls.Load() != 3 || len(j.Errors) != 1 || !strings.Contains(j.Errors[0].Message, "destination disk changed") {
		t.Fatal(calls.Load(), j)
	}
	_, err = os.Stat(from)
	check(t, err)
}
