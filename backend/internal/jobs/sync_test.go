package jobs

import (
	"os"
	"path"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func syncSpec(a, b string, names ...string) api.JobSpec {
	spec := api.JobSpec{Kind: api.Sync, Base: &api.Location{Path: a}, Dest: &api.Location{Path: b}}
	for _, name := range names {
		spec.Sources = append(spec.Sources, api.Location{Path: a + "/" + name})
	}
	return spec
}

func TestSyncSelection(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	m := manager(t, t.TempDir())
	for _, name := range []string{"a/note", "b/note", "b/link", "b/changing", "b/gone/note", "sub/folder/a", "sub/.git/c", "sub/a.TMP", "sub/.Trash-1/n", "sub/.x.123.part", "sub/there"} {
		check(t, os.MkdirAll(path.Dir(a+"/"+name), 0700))
		if name == "b/link" {
			check(t, os.Symlink("../other", a+"/"+name))
		} else {
			check(t, os.WriteFile(a+"/"+name, []byte(name), 0600))
		}
	}
	for _, name := range []string{"a/note", "b/changing", "sub/there"} {
		check(t, os.MkdirAll(path.Dir(b+"/"+name), 0700))
		check(t, os.WriteFile(b+"/"+name, []byte("old"), 0600))
	}
	check(t, os.Symlink("../old", b+"/b/link"))
	spec := syncSpec(a, b, "a/note", "b/note", "b/link", "b/changing", "b/gone/note", "sub")
	spec.LeaveOut = ".git *.tmp"
	spec.Replace = map[string]files.Entry{}
	for _, name := range []string{"a/note", "b/changing", "b/link"} {
		info, err := (&local.FS{}).Stat(t.Context(), b+"/"+name)
		check(t, err)
		spec.Replace[name] = info.Entry
	}
	check(t, os.WriteFile(b+"/b/changing", []byte("changed"), 0600))
	job, err := m.Start("", spec)
	check(t, err)
	done := wait(t, m, job.ID, api.Done)
	if done.Base == nil || done.Base.Path != a || done.Base.FS != api.Local || done.ErrorCount != 3 || undoable(t, m) != "" {
		t.Fatal(done)
	}
	codes := map[string]files.Code{}
	for _, e := range done.Errors {
		codes[e.Path] = e.Code
	}
	if codes[b+"/b/changing"] != files.Exists || codes[b+"/sub/there"] != files.Exists || codes[b+"/b/gone"] != files.NotFound {
		t.Fatal(done.Errors)
	}
	for name, want := range map[string]string{"a/note": "a/note", "b/note": "b/note", "b/changing": "changed", "b/gone/note": none, "sub/there": "old", "sub/folder/a": "sub/folder/a", "sub/.git/c": none, "sub/a.TMP": none, "sub/.Trash-1/n": none, "sub/.x.123.part": none} {
		if got := read(b + "/" + name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	target, err := os.Readlink(b + "/b/link")
	check(t, err)
	if target != "../other" {
		t.Fatal(target)
	}
	check(t, os.Mkdir(b+"/b/gone", 0700))
	check(t, m.Action("", job.ID, "retry", api.Answer{}))
	done = wait(t, m, job.ID, api.Done)
	if done.ErrorCount != 2 || read(b+"/b/gone/note") != "b/gone/note" || read(b+"/b/changing") != "changed" {
		t.Fatal(done)
	}
}

func TestSyncUndo(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	m := manager(t, t.TempDir())
	for _, p := range []string{a, b} {
		check(t, os.Mkdir(p+"/sub", 0700))
	}
	check(t, os.WriteFile(a+"/sub/name", []byte("new"), 0600))
	job, err := m.Start("", syncSpec(a, b, "sub/name"))
	check(t, err)
	if done := wait(t, m, job.ID, api.Done); done.ErrorCount != 0 || undoable(t, m) != "copy" || read(b+"/sub/name") != "new" {
		t.Fatal(done)
	}
	undo, err := m.Undo()
	check(t, err)
	if done := wait(t, m, undo.ID, api.Done); done.ErrorCount != 0 || read(b+"/sub/name") != none || read(a+"/sub/name") != "new" {
		t.Fatal(done)
	}
}

func TestSyncUnconfirmedBeforeMarker(t *testing.T) {
	a, b, state := t.TempDir(), t.TempDir(), t.TempDir()
	spec := syncSpec(a, b, "back", "next")
	stamp := time.Unix(1735459201, 0)
	for file, body := range map[string]string{a + "/back": "good", b + "/back": "\x00\x00\x00\x00", a + "/next": "next"} {
		check(t, os.WriteFile(file, []byte(body), 0600))
		check(t, os.Chtimes(file, stamp, stamp))
	}
	rec := record{Job: api.Job{ID: "sync", Kind: api.Sync, State: api.Running}, Spec: spec, Planned: true,
		Confirmed: operations.Checkpoint{Next: "next", Count: 0}}
	check(t, config.Save(state+"/jobs/sync.json", rec))
	m := manager(t, state)
	m.Restart()
	done := wait(t, m, "sync", api.Done)
	if done.ErrorCount != 0 || read(b+"/back") != "good" || read(b+"/next") != "next" {
		t.Fatal(done)
	}
}

func TestSyncCheckpointPastConflict(t *testing.T) {
	a, b, state := t.TempDir(), t.TempDir(), t.TempDir()
	spec := syncSpec(a, b, "conflict", "done")
	stamp := time.Unix(1735459201, 0)
	for file, body := range map[string]string{a + "/conflict": "original", b + "/conflict": "stranger", a + "/done": "good", b + "/done": "good"} {
		check(t, os.WriteFile(file, []byte(body), 0600))
		check(t, os.Chtimes(file, stamp, stamp))
	}
	rec := record{Job: api.Job{ID: "sync", Kind: api.Sync, State: api.Running}, Spec: spec, Planned: true,
		Confirmed: operations.Checkpoint{Complete: true, Count: 1}}
	check(t, config.Save(state+"/jobs/sync.json", rec))
	m := manager(t, state)
	m.Restart()
	done := wait(t, m, "sync", api.Done)
	if done.ErrorCount != 1 || done.Errors[0].Code != files.Exists || read(b+"/conflict") != "stranger" {
		t.Fatal(done)
	}
}

func TestSyncRestart(t *testing.T) {
	a, b, state := t.TempDir(), t.TempDir(), t.TempDir()
	spec := syncSpec(a, b, "old", "approved", "damaged", "refused", "late", "coincidence", "finished")
	seen := map[string]operations.Approval{"refused": {}}
	date := time.Unix(1735459201, 123456789)
	rounded := date.Truncate(2 * time.Second)
	for _, src := range spec.Sources {
		check(t, os.WriteFile(src.Path, []byte("complete"), 0600))
		check(t, os.Chtimes(src.Path, date, date))
	}
	for _, src := range spec.Sources {
		name := path.Base(src.Path)
		p := b + "/" + name
		check(t, os.WriteFile(p, []byte("old"), 0600))
		d, err := (&local.FS{}).Stat(t.Context(), p)
		check(t, err)
		switch name {
		case "approved", "old":
			seen[name] = operations.Approval{Identity: d.Identity()}
			if name == "approved" {
				check(t, os.WriteFile(p, []byte("a later version"), 0600))
			}
		case "late":
			check(t, os.Truncate(p, 0))
		default:
			body := map[string]string{"refused": "stranger", "coincidence": "new data", "damaged": "com", "finished": "complete"}[name]
			check(t, os.WriteFile(p, []byte(body), 0600))
			check(t, os.Chtimes(p, rounded, rounded))
		}
	}
	rec := record{Job: api.Job{ID: "sync", Kind: api.Sync, State: api.Running}, Spec: spec, Planned: true, Approved: seen}
	check(t, config.Save(state+"/jobs/sync.json", rec))
	m := manager(t, state)
	m.Restart()
	done := wait(t, m, "sync", api.Done)
	if done.ErrorCount != 4 || read(b+"/refused") != "stranger" || read(b+"/approved") != "a later version" || read(b+"/late") != "" || read(b+"/coincidence") != "new data" || read(b+"/damaged") != "complete" || read(b+"/old") != "complete" || read(b+"/finished") != "complete" {
		t.Fatal(done)
	}
}
