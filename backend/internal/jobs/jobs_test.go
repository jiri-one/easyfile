package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type resolver struct{ disk *local.FS }

func (r resolver) Resolve(context.Context, api.Location) (files.FS, error) { return r.disk, nil }

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func manager(t *testing.T, dir string) *Manager {
	t.Helper()
	disk := &local.FS{Home: dir, DataDir: dir + "/data"}
	m, err := New(dir, resolver{disk}, nil)
	check(t, err)
	t.Cleanup(m.Close)
	return m
}

func wait(t *testing.T, m *Manager, id string, state api.JobState) api.Job {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for {
		job, err := m.Get("", id)
		check(t, err)
		if job.State == state {
			return job
		}
		if time.Now().After(until) || job.Finished != 0 {
			t.Fatalf("expected %s, got %+v", state, job)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestConflictBeforeFirstWriteAndRestart(t *testing.T) {
	dir := t.TempDir()
	dest := dir + "/out"
	check(t, os.Mkdir(dest, 0700))
	for _, name := range []string{"a", "b"} {
		check(t, os.WriteFile(dir+"/"+name, []byte("new"), 0600))
	}
	check(t, os.WriteFile(dest+"/b", []byte("old"), 0600))
	m := manager(t, dir)
	job, err := m.Start("", api.JobSpec{
		Kind: api.Copy, Sources: []api.Location{{Path: dir + "/a"}, {Path: dir + "/b"}},
		Dest: &api.Location{Path: dest},
	})
	check(t, err)
	asking := wait(t, m, job.ID, api.Asking)
	if len(asking.Conflicts) != 1 || asking.Conflicts[0].Path != "b" {
		t.Fatal(asking)
	}
	if _, err := os.Stat(dest + "/a"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	m.Close()
	m = manager(t, dir)
	m.Restart()
	wait(t, m, job.ID, api.Asking)
	check(t, os.WriteFile(dest+"/a", []byte("late"), 0600))
	answer := api.Answer{Conflicts: api.Skip, Files: map[string]api.Resolution{"b": api.Overwrite}}
	check(t, m.Action("", job.ID, "answer", answer))
	done := wait(t, m, job.ID, api.Done)
	if done.ErrorCount != 1 || done.Errors[0].Code != files.Exists {
		t.Fatal(done)
	}
	for name, want := range map[string]string{"a": "late", "b": "new"} {
		data, err := os.ReadFile(dest + "/" + name)
		check(t, err)
		if string(data) != want {
			t.Fatal(name, string(data))
		}
	}
	if m.Undoable() != nil {
		t.Fatal("overwriting copy became undoable")
	}
}

func TestInterruptedDeleteNeverReplays(t *testing.T) {
	dir := t.TempDir()
	source := dir + "/keep"
	check(t, os.WriteFile(source, nil, 0600))
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		rec := record{
			Job:  api.Job{ID: string(kind), Kind: kind, State: api.Running},
			Spec: api.JobSpec{Kind: kind, Sources: []api.Location{{Path: source}}},
		}
		check(t, config.Save(filepath.Join(dir, "jobs", string(kind)+".json"), rec))
	}
	m := manager(t, dir)
	m.Restart()
	for _, job := range m.List("") {
		if job.State != api.Failed {
			t.Fatal(job)
		}
	}
	_, err := os.Stat(source)
	check(t, err)
}

func TestJobOwnershipAndCancel(t *testing.T) {
	dir := t.TempDir()
	m := manager(t, dir)
	check(t, os.Mkdir(dir+"/dest", 0700))
	check(t, os.WriteFile(dir+"/a", nil, 0600))
	check(t, os.WriteFile(dir+"/dest/a", nil, 0600))
	job, err := m.Start("one", api.JobSpec{
		Kind: api.Move, Sources: []api.Location{{Path: dir + "/a"}}, Dest: &api.Location{Path: dir + "/dest"},
	})
	check(t, err)
	wait(t, m, job.ID, api.Asking)
	if len(m.List("two")) != 0 {
		t.Fatal("another device can see this job")
	}
	if err := m.Action("two", job.ID, "cancel", api.Answer{}); files.CodeOf(err) != files.NotFound {
		t.Fatal(err)
	}
	check(t, m.Action("one", job.ID, "cancel", api.Answer{}))
	wait(t, m, job.ID, api.Cancelled)
	check(t, m.Action("one", job.ID, "forget", api.Answer{}))
	if len(m.List("")) != 0 {
		t.Fatal(m.List(""))
	}
}
