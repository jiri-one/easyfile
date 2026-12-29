package operations

import (
	"os"
	"syscall"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func TestMoveLinkedFilesAfterPermissionRepair(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	run := &testRun{disk: &local.FS{}, other: &local.FS{}}
	must(t, os.WriteFile(from+"/a", []byte("file"), 0600))
	must(t, os.Link(from+"/a", from+"/b"))
	must(t, os.WriteFile(from+"/c", nil, 0000))
	old, err := run.disk.Stat(t.Context(), from+"/c")
	must(t, err)
	must(t, os.Chmod(from+"/c", 0600))
	spec := job(api.Move, to, from+"/a", from+"/b", from+"/c")
	spec.Dest.FS = "other"
	failed := RetrySet{}
	for i, src := range spec.Sources {
		f := Failure{Location: src}
		if i == 2 {
			f.Identity = old.Identity()
		}
		failed.Add(f)
	}
	_, err = Run(t.Context(), run, spec, run, Options{Retry: failed})
	must(t, err)
	list, err := os.ReadDir(from)
	must(t, err)
	if len(list) != 0 || len(run.errors) > 0 {
		t.Fatal(list, run.errors)
	}
}

func TestUndoEmptyFolderAfterUsingIt(t *testing.T) {
	dir := t.TempDir() + "/folder"
	run := &testRun{disk: &local.FS{}}
	must(t, os.Mkdir(dir, 0700))
	d, err := run.disk.Stat(t.Context(), dir)
	must(t, err)
	must(t, os.WriteFile(dir+"/item", nil, 0600))
	must(t, os.Remove(dir+"/item"))
	step := Step{Location: api.Location{Path: dir}, Identity: d.Identity()}
	must(t, Reverse(t.Context(), run, Undo{Kind: "mkdir", Steps: []Step{step}}, run))
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal(err, run.errors)
	}
}

func TestRemovePipeWithoutOpeningIt(t *testing.T) {
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		home := t.TempDir()
		run := &testRun{disk: &local.FS{Home: home, DataDir: home}}
		src := home + "/pipe"
		must(t, syscall.Mkfifo(src, 0600))
		_, err := Run(t.Context(), run, job(kind, "", src), run, Options{})
		must(t, err)
		if _, err := os.Lstat(src); !os.IsNotExist(err) {
			t.Fatal(err, run.errors)
		}
	}
}
