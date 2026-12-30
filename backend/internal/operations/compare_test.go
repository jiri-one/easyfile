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
		"nested":              func(q *api.JobSpec) { q.Dest.Path = "/from/there" },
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
