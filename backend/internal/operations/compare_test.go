package operations

import (
	"os"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func TestSyncArguments(t *testing.T) {
	for name, change := range map[string]func(*api.JobSpec){
		"no base":             func(q *api.JobSpec) { q.Base = nil },
		"no target":           func(q *api.JobSpec) { q.Dest = nil },
		"other machine":       func(q *api.JobSpec) { q.Base.FS = "other" },
		"equal":               func(q *api.JobSpec) { q.Sources[0].Path = "/from" },
		"outside":             func(q *api.JobSpec) { q.Sources[0].Path = "/from2/a" },
		"traversal":           func(q *api.JobSpec) { q.Sources[0].Path = "/from/x/../y" },
		"duplicate":           func(q *api.JobSpec) { q.Sources = append(q.Sources, q.Sources[0]) },
		"overlap":             func(q *api.JobSpec) { q.Sources = append(q.Sources, api.Location{Path: "/from/a/x"}) },
		"replacement":         func(q *api.JobSpec) { q.Seen = map[string]api.Seen{"b": {Source: api.FileVersion{Kind: files.File}}} },
		"directory":           func(q *api.JobSpec) { q.Seen = map[string]api.Seen{"a": {Source: api.FileVersion{Kind: files.Dir}}} },
		"missing link target": func(q *api.JobSpec) { q.Seen = map[string]api.Seen{"a": {Source: api.FileVersion{Kind: files.Link}}} },
		"name":                func(q *api.JobSpec) { q.Name = "b" },
		"conflicts":           func(q *api.JobSpec) { q.Conflicts = api.Ask },
		"pattern":             func(q *api.JobSpec) { q.LeaveOut = `"unclosed` },
		"not sync":            func(q *api.JobSpec) { q.Kind = api.Copy },
	} {
		t.Run(name, func(t *testing.T) {
			q := job(api.Sync, "/to", "/from/a")
			q.Base = &api.Location{Path: "/from"}
			change(&q)
			if err := Validate(q); files.CodeOf(err) != files.Invalid {
				t.Fatal(q, err)
			}
		})
	}
}

func TestSyncRoundsAndRechecksConsent(t *testing.T) {
	stamp := time.Unix(1735459201, 123456789)
	round := stamp.Truncate(time.Second)
	for _, changed := range []bool{false, true} {
		for range 2 {
			a, b := t.TempDir(), t.TempDir()
			must(t, os.WriteFile(a+"/item", []byte("new"), 0600))
			must(t, os.WriteFile(b+"/item", []byte("old"), 0600))
			must(t, os.Chtimes(b+"/item", stamp, stamp))
			q := job(api.Sync, b, a+"/item")
			q.Base = &api.Location{Path: a}
			d, err := (&local.FS{}).Stat(t.Context(), a+"/item")
			must(t, err)
			destTime := round.UnixNano()
			q.Seen = map[string]api.Seen{"item": {
				Source: api.FileVersion{Kind: files.File, Size: &d.Entry.Size, Modified: &d.Entry.Modified},
				Dest:   &api.FileVersion{Kind: files.File, Size: &d.Entry.Size, Modified: &destTime},
			}}
			run := &testRun{disk: &local.FS{}}
			control := watchedRun{run, func() {
				if changed {
					must(t, os.WriteFile(b+"/item", []byte("changed during transfer"), 0600))
				}
			}}
			_, err = Run(t.Context(), run, q, control, Options{JobID: "job"})
			must(t, err)
			got, err := os.ReadFile(b + "/item")
			must(t, err)
			if changed && (string(got) != "changed during transfer" || len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Changed) || !changed && string(got) != "new" {
				t.Fatal(string(got), run.errors)
			}
			stamp, round = round, stamp
		}
	}
}

func TestSyncRestartsLikeCopy(t *testing.T) {
	for _, target := range []string{api.Local, api.PeerFS} {
		t.Run(target, func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			spec := job(api.Sync, to, from+"/conflict", from+"/done", from+"/gone", from+"/pending")
			spec.Base = &api.Location{Path: from, FS: "other"}
			spec.Dest.FS = target
			if target == api.PeerFS {
				spec.Peer = &api.Peer{Key: "nas"}
			}
			stamp, size := time.Unix(1735459201, 0), int64(4)
			modified := stamp.UnixNano()
			seen := api.FileVersion{Kind: files.File, Size: &size, Modified: &modified}
			spec.Seen = map[string]api.Seen{"gone": {Source: seen, Dest: &seen}}
			put := func(p, body string) {
				must(t, os.WriteFile(p, []byte(body), 0600))
				must(t, os.Chtimes(p, stamp, stamp))
			}
			for i := range spec.Sources {
				spec.Sources[i].FS = "other"
				put(spec.Sources[i].Path, "data")
			}
			put(to+"/conflict", "keep")
			disk := &local.FS{}
			input := &interrupted{FS: disk}
			run := &testRun{disk: disk, other: input}
			p, err := scan(t.Context(), run, spec, run, Options{})
			must(t, err)
			put(to+"/done", "data")
			put(to+"/pending", "xxxx")
			run.errors = nil
			opts := Options{Resume: true, Approved: p.conflicts.Targets, Confirmed: Checkpoint{Next: "pending", Count: 1}}
			p, err = scan(t.Context(), run, spec, run, opts)
			must(t, err)
			must(t, p.restoreCheckpoint())
			if len(input.offsets) != 0 || len(run.errors) != 2 || files.CodeOf(run.errors[0]) != files.Exists || files.CodeOf(run.errors[1]) != files.Changed {
				t.Fatal(input.offsets, run.errors)
			}
			run.other = disk
			run.errors = nil
			_, err = Run(t.Context(), run, spec, run, opts)
			must(t, err)
			kept, err := os.ReadFile(to + "/conflict")
			must(t, err)
			written, err := os.ReadFile(to + "/pending")
			must(t, err)
			if string(kept) != "keep" || string(written) != "data" || len(run.errors) != 2 || run.moved.Load() != 4 {
				t.Fatal(string(kept), string(written), run.errors, run.moved.Load())
			}
		})
	}
}

func TestComparedRemovalAfterPlan(t *testing.T) {
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		t.Run(string(kind), func(t *testing.T) {
			root := t.TempDir()
			tree := root + "/tree"
			must(t, os.MkdirAll(tree+"/sub", 0700))
			must(t, os.WriteFile(tree+"/sub/seen", []byte("seen"), 0600))
			info, err := os.Stat(tree + "/sub/seen")
			must(t, err)
			spec := job(kind, "", tree)
			spec.Base = &api.Location{Path: root}
			spec.Seen = map[string]api.Seen{"tree": {Source: api.FileVersion{Kind: files.Dir}, Tree: &api.TreeSize{Files: 1, Dirs: 1, Bytes: 4, Modified: info.ModTime().UnixNano()}}}
			run := folderRun{testRun: &testRun{disk: &local.FS{Home: root, DataDir: root + "/data"}}}
			run.planned = func(Conflicts) {
				must(t, os.WriteFile(tree+"/sub/new", []byte("new"), 0600))
			}
			_, err = Run(t.Context(), run, spec, run, Options{})
			must(t, err)
			if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Changed {
				t.Fatal(run.errors)
			}
			for _, name := range []string{"seen", "new"} {
				got, err := os.ReadFile(tree + "/sub/" + name)
				if err != nil || string(got) != name {
					t.Fatal(name, string(got), err)
				}
			}
		})
	}
}

func TestComparedFileGoneAfterPlan(t *testing.T) {
	root := t.TempDir()
	name := root + "/file"
	must(t, os.WriteFile(name, []byte("seen"), 0600))
	run := folderRun{testRun: &testRun{disk: &local.FS{}}}
	d, err := run.disk.Stat(t.Context(), name)
	must(t, err)
	spec := job(api.Delete, "", name)
	spec.Base = &api.Location{Path: root}
	spec.Seen = map[string]api.Seen{"file": {Source: api.FileVersion{Kind: files.File, Size: &d.Entry.Size, Modified: &d.Entry.Modified}}}
	run.planned = func(Conflicts) { must(t, os.Remove(name)) }
	_, err = Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Changed {
		t.Fatal(run.errors)
	}
}
