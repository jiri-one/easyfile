package jobs

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/operations"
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

func TestRestartMidDirectory(t *testing.T) {
	for _, kind := range []api.JobKind{api.Move, api.Copy} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			src, dst := dir+"/tree", dir+"/out"
			check(t, os.Mkdir(src, 0700))
			check(t, os.MkdirAll(dst+"/tree", 0700))
			for _, name := range []string{"first", "last"} {
				check(t, os.WriteFile(src+"/"+name, []byte(name), 0600))
			}
			check(t, os.WriteFile(dst+"/tree/first", []byte("first"), 0600))
			rec := record{
				Job: api.Job{ID: "interrupted", Kind: kind, State: api.Running},
				Spec: api.JobSpec{
					Kind: kind, Sources: []api.Location{{Path: src}}, Dest: &api.Location{Path: dst},
				},
			}
			check(t, config.Save(filepath.Join(dir, "jobs", "interrupted.json"), rec))
			m := manager(t, dir)
			m.Restart()
			done := wait(t, m, "interrupted", api.Done)
			if done.ErrorCount != 0 || done.Files != (api.Progress{Total: 3, Done: 3}) ||
				done.Bytes != (api.Progress{Total: 9, Done: 9}) {
				t.Fatal(done)
			}
			for _, name := range []string{"first", "last"} {
				body, err := os.ReadFile(dst + "/tree/" + name)
				check(t, err)
				if string(body) != name {
					t.Fatal(name, string(body))
				}
			}
			_, err := os.Stat(src)
			if kind == api.Move && !os.IsNotExist(err) || kind == api.Copy && err != nil {
				t.Fatalf("source after %s: %v", kind, err)
			}
			undo, err := m.Undo()
			check(t, err)
			reversed := wait(t, m, undo.ID, api.Done)
			if reversed.ErrorCount != 0 {
				t.Fatal(reversed)
			}
			info, err := os.Stat(src)
			check(t, err)
			if info.Mode().Perm() != 0700 {
				t.Fatal(info.Mode())
			}
			for _, name := range []string{"first", "last"} {
				body, err := os.ReadFile(src + "/" + name)
				check(t, err)
				if string(body) != name {
					t.Fatal(name, string(body))
				}
			}
		})
	}
}

func TestRestartKeepsSkippedSource(t *testing.T) {
	dir := t.TempDir()
	check(t, os.Mkdir(dir+"/out", 0700))
	for _, name := range []string{"/file", "/out/file"} {
		check(t, os.WriteFile(dir+name, []byte("same"), 0600))
	}
	m := manager(t, dir)
	rec := record{
		Job: api.Job{ID: "skipped", Kind: api.Move, State: api.Scanning},
		Spec: api.JobSpec{
			Kind: api.Move, Sources: []api.Location{{Path: dir + "/file"}},
			Dest: &api.Location{Path: dir + "/out"}, Conflicts: api.Skip,
		},
	}
	interrupted := &task{manager: m, ctx: m.ctx, record: rec}
	conflicts := operations.Conflicts{Targets: map[string]operations.Approval{"file": {}}}
	_, err := interrupted.Plan(1, 4, conflicts)
	check(t, err)
	m.Close()
	m = manager(t, dir)
	m.Restart()
	done := wait(t, m, "skipped", api.Done)
	if done.ErrorCount != 0 || done.Files.Done != 1 || m.Undoable() != nil {
		t.Fatal(done)
	}
	for _, name := range []string{"/file", "/out/file"} {
		body, err := os.ReadFile(dir + name)
		check(t, err)
		if string(body) != "same" {
			t.Fatal(string(body))
		}
	}
}

func TestRemovalProgress(t *testing.T) {
	dir := t.TempDir()
	m := manager(t, dir)
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		check(t, os.WriteFile(dir+"/gone", []byte("data"), 0600))
		job, err := m.Start("", api.JobSpec{Kind: kind, Sources: []api.Location{{Path: dir + "/gone"}}})
		check(t, err)
		finished := wait(t, m, job.ID, api.Done)
		if finished.ErrorCount != 0 || finished.Bytes != (api.Progress{Done: 4, Total: 4}) {
			t.Fatal(finished)
		}
	}
}

func TestRestartLeavesBrokenRecordsAlone(t *testing.T) {
	dir := t.TempDir()
	check(t, os.Mkdir(dir+"/jobs", 0700))
	for _, name := range []string{"undo.json", "jobs/broken.json", "jobs/mismatch.json"} {
		body := "{"
		if name == "jobs/mismatch.json" {
			body = `{"Job":{"id":"different"}}`
		}
		check(t, os.WriteFile(dir+"/"+name, []byte(body), 0600))
	}
	rec := record{
		Job: api.Job{ID: "intact", Kind: api.Copy, State: api.Done, Finished: time.Now().UnixNano()},
		Spec: api.JobSpec{
			Kind: api.Copy, Sources: []api.Location{{Path: dir + "/file"}},
			Dest: &api.Location{Path: dir + "/out"},
		},
	}
	check(t, config.Save(dir+"/jobs/intact.json", rec))
	m := manager(t, dir)
	m.Restart()
	if got := m.List(""); len(got) != 1 || got[0].ID != "intact" || m.Undoable() != nil {
		t.Fatal(got)
	}
	for _, name := range []string{"undo.json", "jobs/broken.json"} {
		data, err := os.ReadFile(dir + "/" + name)
		check(t, err)
		if string(data) != "{" {
			t.Fatal("rewrote a broken record")
		}
	}
}

func TestUndoPreservesReplacedOutput(t *testing.T) {
	for _, kind := range []api.JobKind{api.Move, api.Copy} {
		dir, out := t.TempDir(), t.TempDir()
		m := manager(t, dir)
		check(t, os.WriteFile(dir+"/in", []byte("one"), 0600))
		job, err := m.Start("", api.JobSpec{
			Kind: kind, Sources: []api.Location{{Path: dir + "/in"}}, Dest: &api.Location{Path: out},
		})
		check(t, err)
		wait(t, m, job.ID, api.Done)
		check(t, os.Rename(out+"/in", out+"/previous"))
		check(t, os.WriteFile(out+"/in", []byte("two"), 0600))
		reverse, err := m.Undo()
		check(t, err)
		done := wait(t, m, reverse.ID, api.Done)
		data, err := os.ReadFile(out + "/in")
		check(t, err)
		if done.ErrorCount != 1 || string(data) != "two" {
			t.Fatal(done)
		}
	}
}

func TestRestartWaitsForResume(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	check(t, os.WriteFile(dir+"/in", nil, 0600))
	rec := record{
		Job: api.Job{ID: "paused", Kind: api.Copy, State: api.Paused},
		Spec: api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: dir + "/in"}},
			Dest: &api.Location{Path: out}},
	}
	check(t, config.Save(filepath.Join(dir, "jobs", "paused.json"), rec))
	m := manager(t, dir)
	m.Restart()
	got, err := m.Get("", "paused")
	check(t, err)
	if got.State != api.Paused {
		t.Fatal(got.State)
	}
	check(t, m.Action("", "paused", "resume", api.Answer{}))
	wait(t, m, "paused", api.Done)
	_, err = os.Stat(out + "/in")
	check(t, err)
}

func TestRetryAfterStateDirectoryRecovers(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	m := manager(t, dir)
	job, err := m.Start("", api.JobSpec{
		Kind: api.Copy, Sources: []api.Location{{Path: dir + "/in"}}, Dest: &api.Location{Path: out},
	})
	check(t, err)
	wait(t, m, job.ID, api.Done)
	check(t, os.WriteFile(dir+"/in", nil, 0600))
	check(t, os.Rename(m.dir, m.dir+".saved"))
	check(t, os.WriteFile(m.dir, nil, 0600))
	if m.Action("", job.ID, "retry", api.Answer{}) == nil {
		t.Fatal("state was not saved")
	}
	check(t, os.Remove(m.dir))
	check(t, os.Rename(m.dir+".saved", m.dir))
	check(t, m.Action("", job.ID, "retry", api.Answer{}))
	wait(t, m, job.ID, api.Done)
	_, err = os.Stat(out + "/in")
	check(t, err)
}

func TestRetryOnlyFailedMember(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	f, err := os.Create(root + "/docs.zip")
	check(t, err)
	z := zip.NewWriter(f)
	for _, name := range []string{"good", "blocked"} {
		member, err := z.Create(name)
		check(t, err)
		_, err = member.Write([]byte("archived"))
		check(t, err)
	}
	check(t, z.Close())
	check(t, f.Close())
	check(t, os.Mkdir(out+"/blocked", 0700))
	m := manager(t, root)
	job, err := m.Start("", api.JobSpec{
		Kind: api.Unpack, Sources: []api.Location{{Path: f.Name()}},
		Dest: &api.Location{Path: out}, Conflicts: api.Overwrite,
	})
	check(t, err)
	if first := wait(t, m, job.ID, api.Done); first.ErrorCount != 1 {
		t.Fatal(first)
	}
	check(t, os.Remove(out+"/blocked"))
	check(t, os.WriteFile(out+"/good", []byte("edited"), 0600))
	check(t, m.Action("", job.ID, "retry", api.Answer{}))
	if second := wait(t, m, job.ID, api.Done); second.ErrorCount != 0 {
		t.Fatal(second)
	}
	for name, want := range map[string]string{"blocked": "archived", "good": "edited"} {
		got, err := os.ReadFile(out + "/" + name)
		check(t, err)
		if string(got) != want {
			t.Fatal(name, string(got))
		}
	}
}

func TestConflictLimitAndSkippedRemainder(t *testing.T) {
	root := t.TempDir()
	src, dst := root+"/tree", root+"/out/tree"
	check(t, os.MkdirAll(src, 0700))
	check(t, os.MkdirAll(dst, 0700))
	for i := range 1003 {
		name := fmt.Sprintf("/page-%d", i)
		check(t, os.WriteFile(src+name, nil, 0600))
		check(t, os.WriteFile(dst+name, nil, 0600))
	}
	m := manager(t, root)
	job, err := m.Start("", api.JobSpec{
		Kind: api.Move, Sources: []api.Location{{Path: src}}, Dest: &api.Location{Path: root + "/out"},
	})
	check(t, err)
	asking := wait(t, m, job.ID, api.Asking)
	if asking.ConflictCount != 1003 || len(asking.Conflicts) != 1000 {
		t.Fatal(asking.ConflictCount, len(asking.Conflicts))
	}
	check(t, m.Action("", job.ID, "answer", api.Answer{Conflicts: api.Skip}))
	done := wait(t, m, job.ID, api.Done)
	if done.ErrorCount != 0 || done.ConflictCount != 0 || done.Files.Done != 1004 {
		t.Fatal(done)
	}
	all, err := os.ReadDir(src)
	check(t, err)
	if len(all) != 1003 {
		t.Fatal(len(all))
	}
}

func TestRestartDoesNotExtendOverwriteAnswer(t *testing.T) {
	for _, policy := range []api.Resolution{api.Ask, api.Overwrite} {
		dir, out := t.TempDir(), t.TempDir()
		check(t, os.WriteFile(dir+"/draft", []byte("original"), 0600))
		check(t, os.WriteFile(out+"/draft", []byte("late"), 0600))
		rec := record{
			Job: api.Job{ID: "recovered", Kind: api.Move, State: api.Running},
			Spec: api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: dir + "/draft"}},
				Dest: &api.Location{Path: out}, Conflicts: policy},
			Answer: api.Answer{Conflicts: api.Overwrite},
		}
		check(t, config.Save(filepath.Join(dir, "jobs", "recovered.json"), rec))
		m := manager(t, dir)
		m.Restart()
		done := wait(t, m, "recovered", api.Done)
		got, err := os.ReadFile(out + "/draft")
		check(t, err)
		if policy == api.Ask {
			if string(got) != "late" || done.ErrorCount != 1 || done.Errors[0].Code != files.Exists {
				t.Fatal(done)
			}
			_, err = os.Stat(dir + "/draft")
			check(t, err)
		} else if string(got) != "original" || done.ErrorCount != 0 {
			t.Fatal(done)
		}
	}
}

func TestLargeRetryAfterRestart(t *testing.T) {
	dir := t.TempDir()
	m := manager(t, dir)
	rec := record{
		Job:  api.Job{ID: "many", Kind: api.Delete, State: api.Done, Started: 1, Finished: time.Now().UnixNano()},
		Spec: api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: dir + "/folder"}}},
	}
	task := &task{record: rec, manager: m}
	for i := range 100000 {
		loc := api.Location{Path: fmt.Sprintf("%s/folder/%d", dir, i)}
		task.Problem(operations.Failure{Location: loc}, os.ErrPermission)
	}
	if len(task.Failed) > pageSize {
		t.Fatal(len(task.Failed))
	}
	check(t, task.save())
	m.Close()
	m = manager(t, dir)
	loaded := m.jobs["many"].record
	loaded.Retry, loaded.RetryLog = loaded.Failed, loaded.Overflow
	selection, err := m.retrySet(loaded)
	check(t, err)
	if len(selection) < 100000 {
		t.Fatal(len(selection))
	}
	check(t, m.Action("", "many", "forget", api.Answer{}))
	found, err := os.ReadDir(m.dir)
	check(t, err)
	if len(found) != 0 {
		t.Fatal(found)
	}
}

func TestRemovedDeviceLosesJobsBeforeAndAfterRestart(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for _, folder := range []string{dir, out} {
		check(t, os.WriteFile(folder+"/file", nil, 0600))
	}
	m := manager(t, dir)
	spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: dir + "/file"}},
		Dest: &api.Location{Path: out}}
	for _, owner := range []string{"removed", "stale", ""} {
		job, err := m.Start(owner, spec)
		check(t, err)
		wait(t, m, job.ID, api.Asking)
	}
	m.End("removed")
	if len(m.List("removed")) != 0 || len(m.List("")) != 2 {
		t.Fatal(m.List(""))
	}
	m.Close()
	m = manager(t, dir)
	m.SetDevices(func() []api.Device { return nil })
	m.Restart()
	if all := m.List(""); len(all) != 1 || len(m.List("stale")) != 0 {
		t.Fatal(all)
	}
	if _, err := m.Start("stale", spec); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
}

func TestConsecutiveInterruptedRestarts(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	check(t, os.WriteFile(dir+"/in", nil, 0600))
	rec := record{
		Job: api.Job{ID: "paused", Kind: api.Copy, State: api.Paused},
		Spec: api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: dir + "/in"}},
			Dest: &api.Location{Path: out}},
	}
	check(t, config.Save(filepath.Join(dir, "jobs", "paused.json"), rec))
	for i := range 6 {
		m, err := New(dir, resolver{&local.FS{Home: dir}}, nil)
		check(t, err)
		t.Cleanup(m.cancel)
		m.Restart()
		got, err := m.Get("", "paused")
		check(t, err)
		if i == 5 {
			if got.State != api.Failed || len(got.Errors) != 1 || !strings.Contains(got.Errors[0].Message, "three interruptions") {
				t.Fatal(got)
			}
			check(t, m.Action("", "paused", "retry", api.Answer{}))
			wait(t, m, "paused", api.Done)
			break
		}
		if got.State != api.Paused {
			t.Fatal(got.State)
		}
		if i < 3 {
			m.Close()
		} else {
			m.cancel()
		}
	}
	_, err := os.Stat(out + "/in")
	check(t, err)
}

func TestAnswerAfterStateDirectoryRecovers(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	m := manager(t, dir)
	for _, folder := range []string{dir, out} {
		check(t, os.WriteFile(folder+"/in", nil, 0600))
	}
	job, err := m.Start("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: dir + "/in"}}, Dest: &api.Location{Path: out}})
	check(t, err)
	wait(t, m, job.ID, api.Asking)
	check(t, os.Rename(m.dir, m.dir+".saved"))
	check(t, os.WriteFile(m.dir, nil, 0600))
	answer := api.Answer{Conflicts: api.Skip}
	if m.Action("", job.ID, "answer", answer) == nil {
		t.Fatal("state was not saved")
	}
	current, err := m.Get("", job.ID)
	check(t, err)
	if current.State != api.Asking || current.ConflictCount != 1 || len(current.Conflicts) != 1 {
		t.Fatal(current)
	}
	check(t, os.Remove(m.dir))
	check(t, os.Rename(m.dir+".saved", m.dir))
	check(t, m.Action("", job.ID, "answer", answer))
	wait(t, m, job.ID, api.Done)
}

func TestRemovalIsTheLastJobEvent(t *testing.T) {
	var last api.Event
	m, err := New(t.TempDir(), nil, func(_ string, e api.Event) { last = e })
	check(t, err)
	defer m.Close()
	ctx, cancel := context.WithCancel(m.ctx)
	task := &task{manager: m, ctx: ctx, cancel: cancel, record: record{Owner: "device", Job: api.Job{ID: "sleeping"}}}
	m.jobs[task.Job.ID] = task
	result := make(chan error, 1)
	go func() { result <- task.Wait(&files.Error{Code: files.Offline}, time.Minute) }()
	wait(t, m, task.Job.ID, api.Waiting)
	m.End("device")
	if <-result != context.Canceled || last.Type != api.JobRemoved {
		t.Fatal(last)
	}
}
