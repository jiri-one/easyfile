package jobs

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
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

func undoable(t *testing.T, m *Manager) string {
	t.Helper()
	last, err := m.Undoable()
	check(t, err)
	if last == nil {
		return ""
	}
	return last.Kind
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
	if done.Skipped || done.ErrorCount != 1 || done.Errors[0].Code != files.Exists {
		t.Fatal(done)
	}
	for name, want := range map[string]string{"a": "late", "b": "new"} {
		data, err := os.ReadFile(dest + "/" + name)
		check(t, err)
		if string(data) != want {
			t.Fatal(name, string(data))
		}
	}
	if undoable(t, m) != "" {
		t.Fatal("overwriting copy became undoable")
	}
}

func TestInterruptedDeleteNeverReplays(t *testing.T) {
	dir := t.TempDir()
	source := dir + "/keep"
	check(t, os.WriteFile(source, nil, 0600))
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		rec := record{
			Job: api.Job{ID: string(kind), Kind: kind, State: api.Running}, Planned: true,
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
		if job.Kind == api.Delete && files.CodeOf(m.Action("", job.ID, "retry", api.Answer{})) != files.Invalid {
			t.Fatal("retried interrupted delete")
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

func TestForgottenOrderEndsTheEpoch(t *testing.T) {
	forget := func(t *testing.T, m *Manager, id string) { check(t, m.Action("device", id, "forget", api.Answer{})) }
	for name, leave := range map[string]func(*testing.T, *Manager, *task){
		"dismissed": func(t *testing.T, m *Manager, job *task) { forget(t, m, job.Job.ID) },
		"old": func(_ *testing.T, m *Manager, job *task) {
			m.mu.Lock()
			defer m.mu.Unlock()
			job.Job.Finished = 1
			m.prune()
		},
		"removed device": func(_ *testing.T, m *Manager, _ *task) { m.End("device") },
		"removed device and a broken disk": func(t *testing.T, m *Manager, job *task) {
			check(t, os.Remove(m.path(job.Job.ID)))
			check(t, os.MkdirAll(m.path(job.Job.ID)+"/full", 0700))
			m.End("device")
		},
		"stuck": func(t *testing.T, m *Manager, job *task) {
			m.mu.Lock()
			job.Job.Finished = 0
			ctx := job.ctx
			m.mu.Unlock()
			m.detach(job, ctx)
			forget(t, m, job.Job.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			m := manager(t, dir)
			order := func(m *Manager, request, epoch string) (api.Job, error) {
				return m.Submit("device", api.JobSpec{Kind: api.Delete, Epoch: epoch, Sources: []api.Location{{Path: dir + "/" + request}}}, request, nil, Aliases{})
			}
			epoch := m.Epoch("device")
			first, err := order(m, "first", epoch)
			check(t, err)
			wait(t, m, first.ID, api.Done)
			if again, err := order(m, "first", "earlier"); err != nil || again.ID != first.ID || m.Epoch("device") != epoch {
				t.Fatal(again, err)
			}
			leave(t, m, m.jobs[first.ID])
			if _, err := order(m, "first", epoch); files.CodeOf(err) != files.Uncertain || len(m.List("")) != 0 {
				t.Fatal(err, m.List(""))
			}
			epoch = m.Epoch("device")
			second, err := order(m, "second", epoch)
			check(t, err)
			wait(t, m, second.ID, api.Done)
			restarted := manager(t, dir)
			if known, err := order(restarted, "second", epoch); err != nil || known.ID != second.ID {
				t.Fatal(known, err)
			}
			if _, err := order(restarted, "third", epoch); files.CodeOf(err) != files.Uncertain {
				t.Fatal(err)
			}
			started := restarted.Epoch("device")
			forget(t, restarted, second.ID)
			if restarted.Epoch("device") != started {
				t.Fatal("an order of an earlier epoch ended this one")
			}
		})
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
				Job: api.Job{ID: "interrupted", Kind: kind, State: api.Running}, Planned: true,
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
			undo, err := m.Undo(false, 0, nil)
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
	if !done.Skipped || done.ErrorCount != 0 || done.Files.Done != 1 || undoable(t, m) != "" {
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
	if got := m.List(""); len(got) != 1 || got[0].ID != "intact" || undoable(t, m) != "" {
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
		reverse, err := m.Undo(false, 0, nil)
		check(t, err)
		done := wait(t, m, reverse.ID, api.Done)
		data, err := os.ReadFile(out + "/in")
		check(t, err)
		if done.ErrorCount != 1 || string(data) != "two" {
			t.Fatal(done)
		}
	}
}

func TestOneUndoAtATime(t *testing.T) {
	dir := t.TempDir()
	disk := holdMoveDirectory{&local.FS{}, dir, make(chan struct{})}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	info, err := disk.Stat(t.Context(), dir)
	check(t, err)
	undo := operations.Undo{Kind: "mkdir", Steps: []operations.Step{{Location: api.Location{Path: dir}, Identity: info.Identity()}}}
	none, _ := m.UndoPlaces()
	m.Remember(undo)
	last, _ := m.UndoPlaces()
	m.Remember(undo)
	for _, seen := range []int64{none, last} {
		if _, err := m.Undo(false, seen, nil); files.CodeOf(err) != files.Busy {
			t.Fatal(err)
		}
	}
	_, err = m.Undo(false, 0, nil)
	check(t, err)
	<-disk.ready
	if _, err := m.Undo(false, 0, nil); files.CodeOf(err) != files.Busy {
		t.Fatal(err)
	}
}

func TestUndoPlaces(t *testing.T) {
	m := manager(t, t.TempDir())
	step := operations.Step{Location: api.Location{Path: "/new"}, Original: api.Location{Path: "/original"}}
	for kind, want := range map[string]int{"copy": 1, "move": 2} {
		m.Remember(operations.Undo{Kind: kind, Steps: []operations.Step{step}})
		if _, places := m.UndoPlaces(); len(places) != want {
			t.Error(kind, places)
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
	if !done.Skipped || done.ErrorCount != 0 || done.ConflictCount != 0 || done.Files.Done != 1004 {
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
			Job: api.Job{ID: "recovered", Kind: api.Move, State: api.Running}, Planned: true,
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
	check(t, m.Action("", "many", "retry", api.Answer{}))
	wait(t, m, "many", api.Done)
	m.mu.Lock()
	selection, err := m.retrySet(m.jobs["many"].record)
	m.mu.Unlock()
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
	var jobs []api.Job
	for _, owner := range []string{"removed", "stale", ""} {
		job, err := m.Start(owner, spec)
		check(t, err)
		jobs = append(jobs, job)
	}
	wait(t, m, jobs[0].ID, api.Asking)
	wait(t, m, jobs[1].ID, api.Waiting)
	wait(t, m, jobs[2].ID, api.Waiting)
	m.End("removed")
	wait(t, m, jobs[1].ID, api.Asking)
	if len(m.List("removed")) != 0 || len(m.List("")) != 2 {
		t.Fatal(m.List(""))
	}
	m.Close()
	m = manager(t, dir)
	m.SetDevices(func() []api.Device { return nil })
	m.Restart()
	wait(t, m, jobs[2].ID, api.Asking)
	if all := m.List(""); len(all) != 1 || len(m.List("stale")) != 0 {
		t.Fatal(all)
	}
	if _, err := m.Start("stale", spec); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
}

// hanging never finishes writing or removing b.
type hanging struct {
	*local.FS
	reached chan struct{}
}

func (h hanging) Resolve(context.Context, api.Location) (files.FS, error) { return h, nil }

func (h hanging) Put(ctx context.Context, name string, in io.Reader, o files.PutOptions) error {
	if filepath.Base(name) != "b" {
		return h.FS.Put(ctx, name, in, o)
	}
	return h.hang(ctx)
}

func (h hanging) Remove(ctx context.Context, name string) error {
	if filepath.Base(name) != "b" {
		return h.FS.Remove(ctx, name)
	}
	return h.hang(ctx)
}

func (h hanging) hang(ctx context.Context) error {
	h.reached <- struct{}{}
	<-ctx.Done()
	return ctx.Err()
}

func TestInterruptionsWithoutProgress(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	disk := hanging{&local.FS{Home: dir}, make(chan struct{})}
	spec := api.JobSpec{Kind: api.Copy, Dest: &api.Location{Path: out}}
	for _, name := range []string{"/a", "/b"} {
		check(t, os.WriteFile(dir+name, []byte(name), 0600))
		spec.Sources = append(spec.Sources, api.Location{Path: dir + name})
	}
	var id string
	for _, life := range []string{"first", "orderly end", "crash", "progress", "crash", "crash", "failed"} {
		if life == "progress" {
			check(t, os.Remove(out+"/a"))
		}
		m, err := New(dir, disk, nil)
		check(t, err)
		t.Cleanup(m.cancel)
		if life == "first" {
			job, err := m.Start("", spec)
			check(t, err)
			id = job.ID
		}
		m.Restart()
		if life == "failed" {
			job, err := m.Get("", id)
			check(t, err)
			if job.State != api.Failed || len(job.Errors) != 1 || !strings.Contains(job.Errors[0].Message, "three interruptions") {
				t.Fatal(job)
			}
			m.resolver = resolver{disk.FS}
			check(t, m.Action("", id, "retry", api.Answer{}))
			wait(t, m, id, api.Done)
			break
		}
		select {
		case <-disk.reached:
		case <-time.After(5 * time.Second):
			t.Fatal(life, m.List(""))
		}
		for until := time.Now().Add(5 * time.Second); life == "first" || life == "progress"; time.Sleep(time.Millisecond) {
			m.mu.Lock()
			restarts := m.jobs[id].Restarts
			m.mu.Unlock()
			if _, err := os.Stat(out + "/a"); err == nil && restarts == 0 {
				break
			} else if time.Now().After(until) {
				t.Fatal(life, restarts, err)
			}
		}
		if life == "orderly end" {
			m.Close()
		} else {
			m.cancel()
		}
	}
}

// crowded has no room for c.
type crowded struct{ *local.FS }

func (d crowded) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d crowded) Put(ctx context.Context, name string, in io.Reader, o files.PutOptions) error {
	switch filepath.Base(name) {
	case "a":
		return &files.Error{Code: files.Denied, Path: name}
	case "c":
		return &files.Error{Code: files.NoSpace, Path: name}
	}
	return d.FS.Put(ctx, name, in, o)
}

func TestStoppedCopyGoesOnAsAWhole(t *testing.T) {
	for _, end := range []api.JobState{api.Failed, api.Cancelled} {
		dir := t.TempDir()
		check(t, os.Mkdir(dir+"/out", 0700))
		disk := &local.FS{Home: dir}
		stuck := hanging{disk, make(chan struct{})}
		m := manager(t, dir)
		m.resolver = crowded{disk}
		if end == api.Cancelled {
			m.resolver = stuck
		}
		spec := api.JobSpec{Kind: api.Copy, Dest: &api.Location{Path: dir + "/out"}}
		for i := range 20 {
			name := dir + "/" + string(rune('a'+i))
			check(t, os.WriteFile(name, []byte(name), 0600))
			spec.Sources = append(spec.Sources, api.Location{Path: name})
		}
		job, err := m.Start("", spec)
		check(t, err)
		if end == api.Cancelled {
			<-stuck.reached
			check(t, m.Action("", job.ID, "cancel", api.Answer{}))
		}
		wait(t, m, job.ID, end)
		m.mu.Lock()
		m.resolver = resolver{disk}
		m.mu.Unlock()
		check(t, m.Action("", job.ID, "retry", api.Answer{}))
		if job = wait(t, m, job.ID, api.Done); job.ErrorCount != 0 {
			t.Error(end, job.Errors)
		}
		if found, err := os.ReadDir(dir + "/out"); err != nil || len(found) != len(spec.Sources) {
			t.Error(end, len(found), err)
		}
	}
}

func TestCancelledDeleteKeepsNewFiles(t *testing.T) {
	dir := t.TempDir()
	check(t, os.WriteFile(dir+"/b", nil, 0600))
	disk := hanging{&local.FS{}, make(chan struct{})}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	job, err := m.Start("", api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: dir}}})
	check(t, err)
	<-disk.reached
	check(t, m.Action("", job.ID, "cancel", api.Answer{}))
	wait(t, m, job.ID, api.Cancelled)
	check(t, os.WriteFile(dir+"/new", nil, 0600))
	m.resolver = resolver{disk.FS}
	if err := m.Action("", job.ID, "retry", api.Answer{}); files.CodeOf(err) != files.Invalid {
		if err == nil {
			wait(t, m, job.ID, api.Done)
		}
		t.Error("retried cancelled delete", err)
	}
	_, err = os.Stat(dir + "/new")
	check(t, err)
}

func TestFinishedDeleteRetriesOnlyFailedNames(t *testing.T) {
	dir := t.TempDir()
	check(t, os.WriteFile(dir+"/a", nil, 0600))
	m := manager(t, t.TempDir())
	job, err := m.Start("", api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: dir + "/a"}, {Path: dir + "/b"}}})
	check(t, err)
	if got := wait(t, m, job.ID, api.Done); got.ErrorCount != 1 {
		t.Fatal(got)
	}
	check(t, os.WriteFile(dir+"/a", nil, 0600))
	check(t, os.WriteFile(dir+"/b", nil, 0600))
	check(t, m.Action("", job.ID, "retry", api.Answer{}))
	if got := wait(t, m, job.ID, api.Done); got.ErrorCount != 0 {
		t.Fatal(got)
	}
	if names, err := os.ReadDir(dir); err != nil || len(names) != 1 || names[0].Name() != "a" {
		t.Fatal(names, err)
	}
}

func TestPauseBeforeTheQuestion(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	for _, folder := range []string{dir, out} {
		check(t, os.WriteFile(folder+"/a", []byte(folder), 0600))
	}
	rec := record{Job: api.Job{ID: "job", State: api.Paused}, Spec: api.JobSpec{
		Kind: api.Copy, Sources: []api.Location{{Path: dir + "/a"}}, Dest: &api.Location{Path: out}}}
	check(t, config.Save(dir+"/jobs/job.json", rec))
	m := manager(t, dir)
	m.Restart()
	check(t, m.Action("", "job", "resume", api.Answer{}))
	wait(t, m, "job", api.Asking)
}

func TestPausedJobIsNotToBlame(t *testing.T) {
	dir := t.TempDir()
	rec := record{Restarts: 2, Job: api.Job{ID: "job", State: api.Paused}, Spec: api.JobSpec{
		Kind: api.Copy, Sources: []api.Location{{Path: dir + "/a"}}, Dest: &api.Location{Path: dir}}}
	check(t, config.Save(dir+"/jobs/job.json", rec))
	m := manager(t, dir)
	m.Restart()
	if job, err := m.Get("", "job"); err != nil || job.State != api.Paused {
		t.Fatal(job, err)
	}
}

func TestOnlyWaitingIsStoredAsWaiting(t *testing.T) {
	m := manager(t, t.TempDir())
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	job := &task{manager: m, ctx: ctx, record: record{Job: api.Job{ID: "job", State: api.Running}, Spec: api.JobSpec{Kind: api.Copy}}}
	stored := func(want api.JobState) {
		t.Helper()
		var rec record
		data, err := os.ReadFile(m.path("job"))
		if err == nil {
			check(t, json.Unmarshal(data, &rec))
			check(t, os.Remove(m.path("job")))
		}
		if rec.Job.State != want {
			t.Fatalf("stored %q, want %q", rec.Job.State, want)
		}
	}
	pause := func() { check(t, job.Wait(&files.Error{Code: files.Offline}, 0)) }
	pause()
	stored(api.Waiting)
	pause()
	stored("")
	job.Advance("a", 1)
	stored(api.Running)
	job.Advance("a", 1)
	stored("")
	pause()
	stored(api.Waiting)
	job.Job.State = api.Waiting
	check(t, job.restart())
	stored(api.Scanning)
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

type holdMoveDirectory struct {
	*local.FS
	dir   string
	ready chan struct{}
}

func (d holdMoveDirectory) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d holdMoveDirectory) Remove(ctx context.Context, name string) error {
	if name == d.dir {
		close(d.ready)
		<-ctx.Done()
		return ctx.Err()
	}
	return d.FS.Remove(ctx, name)
}

func TestRemovalResetsInterruptionsBeforeMoveFinishes(t *testing.T) {
	state, src, dst := t.TempDir(), t.TempDir()+"/in", t.TempDir()
	for _, dir := range []string{src, dst + "/in"} {
		check(t, os.Mkdir(dir, 0700))
		check(t, os.WriteFile(dir+"/a", nil, 0600))
	}
	rec := record{Planned: true, Restarts: 1, Job: api.Job{ID: "job", State: api.Running},
		Spec:      api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: src}}, Dest: &api.Location{FS: "usb", Path: dst}},
		Confirmed: operations.Checkpoint{Complete: true, Count: 2}}
	check(t, config.Save(state+"/jobs/job.json", rec))
	disk := holdMoveDirectory{&local.FS{}, src, make(chan struct{})}
	m, err := New(state, disk, nil)
	check(t, err)
	defer m.cancel()
	m.Restart()
	select {
	case <-disk.ready:
	case <-time.After(5 * time.Second):
		t.Fatal(m.List(""))
	}
	saved, err := New(state, disk, nil)
	check(t, err)
	defer saved.cancel()
	if n := saved.jobs["job"].Restarts; n != 0 {
		t.Fatal(n)
	}
}
