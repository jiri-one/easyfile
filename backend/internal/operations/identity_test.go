package operations

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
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

type refusedRename struct {
	files.FS
	code files.Code
}

func (d refusedRename) Rename(context.Context, string, string, bool) error {
	return &files.Error{Code: d.code}
}

func TestMoveBetweenServerDisks(t *testing.T) {
	for _, code := range []files.Code{files.NotFound, files.Internal} {
		from, to := t.TempDir()+"/dir", t.TempDir()
		must(t, os.Mkdir(from, 0700))
		must(t, os.WriteFile(from+"/file", []byte("data"), 0600))
		run := &testRun{other: refusedRename{&local.FS{}, code}}
		spec := job(api.Move, to, from)
		spec.Sources[0].FS = "other"
		spec.Dest.FS = "other"
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		b, err := os.ReadFile(to + "/dir/file")
		if err != nil || string(b) != "data" {
			t.Fatal(err, run.errors)
		}
		if _, err := os.Stat(from); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestCopyMountWithNoModeInListing(t *testing.T) {
	src := t.TempDir()
	must(t, os.Mkdir(src+"/mount", 0700))
	must(t, os.Chmod(src+"/mount", 0750))
	table := t.TempDir() + "/mountinfo"
	must(t, os.WriteFile(table, []byte("9 1 0:7 / "+src+"/mount rw - nfs nas:/data rw\n"), 0600))
	disk := &local.FS{MountInfo: table}
	run := &testRun{disk: disk, other: &local.FS{}}
	spec := job(api.Copy, t.TempDir(), src)
	spec.Dest.FS = "other"
	spec.Name = "copy"
	_, err := Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	info, err := os.Stat(spec.Dest.Path + "/copy/mount")
	must(t, err)
	if info.Mode().Perm() != 0750 || info.ModTime().UnixNano() == 0 {
		t.Fatal(info)
	}
}

func TestLocalMoveWithUnstableFileNumbersChecksTheFolder(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Mkdir(dir+"/source", 0700))
	must(t, os.Symlink("source", dir+"/alias"))
	disk := &local.FS{}
	spec := job(api.Move, dir+"/alias", dir+"/source/a")
	p := &plan{ctx: t.Context(), spec: spec, dest: disk}
	task := &item{entry: files.Entry{Kind: files.File}, paths: &paths{place: disk, source: spec.Sources[0], target: dir + "/alias/a"}, existing: &files.Details{}}
	if err := p.distinct(task); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir + "/source")
	must(t, err)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}

type lostProbe struct{ files.FS }

func (d lostProbe) Mkdir(ctx context.Context, p string, mode uint32) error {
	if err := d.FS.Mkdir(ctx, p, mode); err != nil {
		return err
	}
	return &files.Error{Code: files.Offline}
}

func TestLostMarkerReplyStillCleansUp(t *testing.T) {
	dir := t.TempDir()
	spec := job(api.Move, dir, dir)
	spec.Dest.FS = "other"
	p := &plan{ctx: t.Context(), spec: spec, dest: lostProbe{&local.FS{}}}
	err := p.distinct(&item{entry: files.Entry{Kind: files.Dir}, paths: &paths{place: &local.FS{}, source: spec.Sources[0], target: dir}})
	if files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
	list, err := os.ReadDir(dir)
	must(t, err)
	if len(list) != 0 {
		t.Fatal(list)
	}
}

func TestOverwriteLinkedTargets(t *testing.T) {
	for _, kind := range []api.JobKind{api.Copy, api.Move} {
		from, to := t.TempDir(), t.TempDir()
		for _, name := range []string{"/a", "/b"} {
			must(t, os.WriteFile(from+name, []byte(name), 0600))
		}
		must(t, os.WriteFile(to+"/a", []byte("old"), 0600))
		must(t, os.Link(to+"/a", to+"/b"))
		spec := job(kind, to, from+"/a", from+"/b")
		spec.Conflicts = api.Overwrite
		run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		for _, name := range []string{"/a", "/b"} {
			got, err := os.ReadFile(to + name)
			must(t, err)
			if string(got) != name || len(run.errors) != 0 {
				t.Errorf("%s to %s left %q, errors %v", kind, name, got, run.errors)
			}
		}
	}
}

func TestMoveChecksOnlyWriteToTarget(t *testing.T) {
	source, to := t.TempDir()+"/work", t.TempDir()
	must(t, os.Mkdir(source, 0700))
	must(t, os.WriteFile(source+"/draft", []byte("file"), 0600))
	must(t, os.Mkdir(to+"/work", 0700))
	old := time.Unix(100000, 0)
	must(t, os.Chtimes(source, old, old))
	must(t, os.Chmod(source, 0555))
	defer os.Chmod(source, 0700)
	spec := job(api.Move, to, source)
	spec.Dest.FS = "other"
	run := &testRun{disk: &local.FS{}, other: &local.FS{}}
	_, err := scan(t.Context(), run, spec, run, Options{JobID: "move"})
	must(t, err)
	after, err := os.Stat(source)
	must(t, err)
	if !old.Equal(after.ModTime()) || len(run.errors) != 0 {
		t.Errorf("source changed during scan: %v, %v, %v", old, after.ModTime(), run.errors)
	}
}

type keepMarker struct{ files.FS }

func (keepMarker) Remove(context.Context, string) error { return os.ErrPermission }

func TestMoveReclaimsOwnMarker(t *testing.T) {
	source, to := t.TempDir()+"/folder", t.TempDir()
	must(t, os.Mkdir(source, 0700))
	must(t, os.Mkdir(to+"/folder", 0700))
	spec := job(api.Move, to, source)
	spec.Dest.FS = "other"
	opts := Options{JobID: "move"}
	run := &testRun{disk: &local.FS{}, other: keepMarker{&local.FS{}}}
	_, err := scan(t.Context(), run, spec, run, opts)
	must(t, err)
	entries, err := os.ReadDir(to + "/folder")
	must(t, err)
	if len(entries) != 1 || len(run.errors) != 1 {
		t.Fatal(entries, run.errors)
	}
	run.other = &local.FS{}
	run.errors = nil
	opts.Resume = true
	_, err = scan(t.Context(), run, spec, run, opts)
	must(t, err)
	entries, err = os.ReadDir(to + "/folder")
	must(t, err)
	if len(entries) != 0 || len(run.errors) != 0 {
		t.Fatal(entries, run.errors)
	}
}
