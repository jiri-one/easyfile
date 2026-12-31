package jobs

import (
	"os"
	"path"
	"reflect"
	"strconv"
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

func version(t *testing.T, name string) *api.FileVersion {
	t.Helper()
	d, err := (&local.FS{}).Stat(t.Context(), name)
	check(t, err)
	e := d.Entry
	return &api.FileVersion{Kind: e.Kind, Size: &e.Size, Modified: &e.Modified, Target: e.Target}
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
	spec.Seen = map[string]api.Seen{}
	for _, name := range []string{"a/note", "b/changing", "b/link"} {
		spec.Seen[name] = api.Seen{Source: *version(t, a+"/"+name), Dest: version(t, b+"/"+name)}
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
	if codes[b+"/b/changing"] != files.Changed || codes[b+"/sub/there"] != files.Exists || codes[b+"/b/gone"] != files.NotFound {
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
	undo, err := m.Undo(false, 0, nil)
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
		Approved: map[string]operations.Approval{"conflict": {Refused: true}}, Confirmed: operations.Checkpoint{Complete: true, Count: 1}}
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
	spec.Seen = map[string]api.Seen{}
	approved := map[string]operations.Approval{"refused": {Refused: true}, "late": {Refused: true}, "coincidence": {Refused: true}}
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
			spec.Seen[name] = api.Seen{Source: *version(t, src.Path), Dest: version(t, p)}
			approved[name] = operations.Approval{Identity: d.Identity()}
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
	rec := record{Job: api.Job{ID: "sync", Kind: api.Sync, State: api.Running}, Spec: spec, Planned: true, Approved: approved}
	check(t, config.Save(state+"/jobs/sync.json", rec))
	m := manager(t, state)
	m.Restart()
	done := wait(t, m, "sync", api.Done)
	if done.ErrorCount != 4 || read(b+"/refused") != "stranger" || read(b+"/approved") != "a later version" || read(b+"/late") != "" || read(b+"/coincidence") != "new data" || read(b+"/damaged") != "complete" || read(b+"/old") != "complete" || read(b+"/finished") != "complete" {
		t.Fatal(done)
	}
}

func TestSyncChangedSource(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	m := manager(t, t.TempDir())
	check(t, os.WriteFile(a+"/note", []byte("new"), 0600))
	check(t, os.WriteFile(b+"/note", []byte("old"), 0600))
	spec := syncSpec(a, b, "note")
	spec.Seen = map[string]api.Seen{"note": {Source: *version(t, a+"/note"), Dest: version(t, b+"/note")}}
	check(t, os.WriteFile(a+"/note", []byte("another version"), 0600))
	job, err := m.Start("", spec)
	check(t, err)
	done := wait(t, m, job.ID, api.Done)
	if done.ErrorCount != 1 || done.Errors[0].Code != files.Changed || done.Errors[0].Path != a+"/note" || read(b+"/note") != "old" {
		t.Fatal(done)
	}
}

func TestComparedRemoval(t *testing.T) {
	old := time.Unix(1735459200, 0)
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		t.Run(string(kind), func(t *testing.T) {
			base := t.TempDir()
			m := manager(t, t.TempDir())
			spec := api.JobSpec{Kind: kind, Base: &api.Location{Path: base}, Seen: map[string]api.Seen{}}
			for _, name := range []string{"gone", "edited", "link", "tree", "extra", "part", "trash", "bytes", "dirs", "rewritten", "renamed"} {
				p := base + "/" + name
				spec.Sources = append(spec.Sources, api.Location{Path: p})
				switch name {
				case "gone", "edited":
					check(t, os.WriteFile(p, []byte("seen"), 0600))
					spec.Seen[name] = api.Seen{Source: *version(t, p)}
				case "link":
					check(t, os.Symlink("edited", p))
					spec.Seen[name] = api.Seen{Source: *version(t, p)}
				default:
					check(t, os.MkdirAll(p+"/sub", 0700))
					check(t, os.WriteFile(p+"/sub/note", []byte("abc"), 0600))
					for _, part := range []string{"/sub/note", "/sub", ""} {
						check(t, os.Chtimes(p+part, old, old))
					}
					spec.Seen[name] = api.Seen{Source: api.FileVersion{Kind: files.Dir}, Tree: &api.TreeSize{Dirs: 1, Files: 1, Bytes: 3, Modified: old.UnixNano()}}
				}
			}
			check(t, os.WriteFile(base+"/edited", []byte("later"), 0600))
			check(t, os.Remove(base+"/link"))
			check(t, os.Symlink("gone", base+"/link"))
			check(t, os.WriteFile(base+"/extra/sub/keep.tmp", nil, 0600))
			check(t, os.WriteFile(base+"/part/sub/.note.x.part", nil, 0600))
			check(t, os.Mkdir(base+"/trash/sub/.Trash-1", 0700))
			check(t, os.Mkdir(base+"/dirs/sub/more", 0700))
			check(t, os.WriteFile(base+"/bytes/sub/note", []byte("later"), 0600))
			check(t, os.WriteFile(base+"/rewritten/sub/note", []byte("new"), 0600))
			check(t, os.Rename(base+"/renamed/sub/note", base+"/renamed/sub/note.tmp"))
			job, err := m.Start("", spec)
			check(t, err)
			done := wait(t, m, job.ID, api.Done)
			if done.ErrorCount != 9 || read(base+"/gone") != none || read(base+"/tree/sub/note") != none || read(base+"/edited") != "later" {
				t.Fatal(done)
			}
			for _, e := range done.Errors {
				if e.Code != files.Changed {
					t.Fatal(e)
				}
			}
			for _, name := range []string{"link", "extra/sub/keep.tmp", "part/sub/.note.x.part", "trash/sub/.Trash-1", "dirs/sub/more", "bytes/sub/note", "rewritten/sub/note", "renamed/sub/note.tmp"} {
				_, err := os.Lstat(base + "/" + name)
				check(t, err)
			}
			check(t, os.WriteFile(base+"/edited", []byte("seen"), 0600))
			check(t, os.Chtimes(base+"/edited", time.Time{}, time.Unix(0, *spec.Seen["edited"].Source.Modified)))
			check(t, m.Action("", job.ID, "retry", api.Answer{}))
			if done = wait(t, m, job.ID, api.Done); done.ErrorCount != 8 || read(base+"/edited") != none {
				t.Fatal(done)
			}
		})
	}
}

func TestRemovalWaitsForCopies(t *testing.T) {
	for _, c := range []struct {
		name          string
		copied, after api.JobState
	}{
		{"copied", api.Done, api.Done},
		{"with an error", api.Done, api.Failed},
		{"copy cancelled", api.Cancelled, api.Failed},
		{"removal cancelled", api.Done, api.Cancelled},
		{"restarted", api.Done, api.Done},
	} {
		t.Run(c.name, func(t *testing.T) {
			state, from, to := t.TempDir(), t.TempDir(), t.TempDir()
			for _, name := range []string{from + "/new", from + "/taken", to + "/extra"} {
				check(t, os.WriteFile(name, []byte("data"), 0600))
			}
			disk := &blockedDisk{FS: &local.FS{}, started: make(chan struct{}), release: make(chan struct{})}
			m, err := New(state, disk, nil)
			check(t, err)
			defer func() { m.Close() }()
			if c.name == "with an error" {
				check(t, os.WriteFile(to+"/taken", []byte("other"), 0600))
			}
			copies, err := m.Start("", syncSpec(from, to, "new", "taken"))
			check(t, err)
			<-disk.started
			removal, err := m.Start("", api.JobSpec{
				Kind: api.Delete, After: []string{copies.ID}, Base: &api.Location{Path: to}, Sources: []api.Location{{Path: to + "/extra"}},
				Seen: map[string]api.Seen{"extra": {Source: *version(t, to+"/extra")}},
			})
			check(t, err)
			wait(t, m, removal.ID, api.Waiting)
			switch c.name {
			case "copy cancelled":
				check(t, m.Action("", copies.ID, "cancel", api.Answer{}))
			case "removal cancelled":
				check(t, m.Action("", removal.ID, "cancel", api.Answer{}))
			case "restarted":
				m.Close()
				m = manager(t, state)
				m.Restart()
				if m.jobs[removal.ID].Restarts != 0 {
					t.Error("waiting counts as an interruption")
				}
			}
			close(disk.release)
			wait(t, m, copies.ID, c.copied)
			wait(t, m, removal.ID, c.after)
			if removed := read(to+"/extra") == none; removed != (c.after == api.Done) {
				t.Fatal(removed)
			}
		})
	}
}

func TestLargeSelectionSurvivesCheckpoint(t *testing.T) {
	state, from, to := t.TempDir(), t.TempDir(), t.TempDir()
	m := manager(t, state)
	spec := syncSpec(from, to)
	for i := range pageSize {
		spec.Sources = append(spec.Sources, api.Location{Path: from + "/" + strconv.Itoa(i)})
	}
	check(t, os.WriteFile(from+"/0", []byte("new"), 0600))
	check(t, os.WriteFile(to+"/0", []byte("old"), 0600))
	spec.Seen = map[string]api.Seen{"0": {Source: *version(t, from+"/0"), Dest: version(t, to+"/0")}}
	job := api.Job{ID: "large", Kind: api.Sync, State: api.Running, Sources: publicSources(spec.Sources)}
	r := &task{manager: m, record: record{Spec: spec, Job: job}}
	check(t, r.create())
	r.Confirmed = operations.Checkpoint{Next: "3", Count: 2}
	check(t, r.save())
	info, err := os.Stat(m.path(job.ID))
	check(t, err)
	if info.Size() > 4096 {
		t.Fatal("checkpoint rewrote the selection", info.Size())
	}
	restored := manager(t, state)
	got := restored.jobs[job.ID]
	if got == nil || got.Confirmed.Next != "3" || len(got.Job.Sources) != pageSize || got.Job.Sources[0].FS != api.Local ||
		!reflect.DeepEqual(got.Spec, spec) {
		t.Fatal("incomplete job after restart")
	}
	check(t, restored.forget(got))
	names, err := os.ReadDir(restored.dir)
	check(t, err)
	if len(names) != 0 {
		t.Fatal(names)
	}
}
