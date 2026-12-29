package operations

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type testRun struct {
	disk    *local.FS
	other   files.FS
	answer  api.Answer
	archive string
	moved   atomic.Int64
	errors  []error
}

func (r *testRun) Resolve(ctx context.Context, l api.Location) (files.FS, error) {
	if l.FS == "other" {
		return r.other, nil
	}
	return r.disk, nil
}
func (r *testRun) Plan(int64, int64, Conflicts) (api.Answer, error) { return r.answer, nil }
func (r *testRun) RememberNames(map[string]string) error            { return nil }
func (r *testRun) RememberArchive(tag string) error                 { r.archive = tag; return nil }
func (r *testRun) Grow(int64, int64)                                {}
func (r *testRun) Check() error                                     { return nil }
func (r *testRun) Advance(_ string, n int64)                        { r.moved.Add(n) }
func (r *testRun) Count(string, int64, int64)                       {}
func (r *testRun) Problem(_ Failure, err error)                     { r.errors = append(r.errors, err) }
func (r *testRun) Wait(err error, d time.Duration) error            { return err }

func job(kind api.JobKind, dest string, sources ...string) api.JobSpec {
	spec := api.JobSpec{Kind: kind}
	if dest != "" {
		spec.Dest = &api.Location{Path: dest}
	}
	for _, src := range sources {
		spec.Sources = append(spec.Sources, api.Location{Path: src})
	}
	return spec
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func TestCopyOneListAndNestedFolders(t *testing.T) {
	src := t.TempDir()
	must(t, os.MkdirAll(src+"/folder/nested/deep", 0755))
	for _, name := range []string{"a", "b", "folder/nested/deep/file"} {
		must(t, os.WriteFile(src+"/"+name, []byte(name), 0640))
	}
	for _, names := range [][]string{{"a"}, {"a", "b", "folder"}} {
		dest := t.TempDir()
		spec := job(api.Copy, dest)
		for _, name := range names {
			spec.Sources = append(spec.Sources, api.Location{Path: src + "/" + name})
		}
		run := &testRun{disk: &local.FS{}}
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		if len(run.errors) > 0 {
			t.Fatal(run.errors)
		}
		for _, name := range names {
			if name == "folder" {
				name += "/nested/deep/file"
			}
			data, err := os.ReadFile(path.Join(dest, name))
			must(t, err)
			if string(data) != name {
				t.Fatal(name, string(data))
			}
		}
	}
}

type watchedRun struct {
	*testRun
	advance func()
}

func (r watchedRun) Advance(string, int64) { r.advance() }

func TestPrivateFolderStaysPrivateDuringCopy(t *testing.T) {
	src, dest := t.TempDir()+"/private", t.TempDir()
	must(t, os.Mkdir(src, 0700))
	must(t, os.WriteFile(src+"/file", []byte("x"), 0644))
	run := watchedRun{&testRun{disk: &local.FS{}}, func() {
		if info, err := os.Stat(dest + "/private"); err != nil || info.Mode().Perm() != 0700 {
			t.Error(info.Mode(), err)
		}
	}}
	_, err := Run(t.Context(), run, job(api.Copy, dest, src), run, Options{})
	must(t, err)
}

func TestCopyWrongArgumentsAndCollisions(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(src+"/file", []byte("new"), 0640))
	must(t, os.WriteFile(dst+"/file", []byte("old"), 0640))
	must(t, os.Mkdir(src+"/folder", 0755))
	must(t, os.WriteFile(dst+"/folder", nil, 0600))
	for _, spec := range []api.JobSpec{
		job(api.Copy, dst), job(api.Copy, dst, "relative"), job(api.Copy, dst, src+"/../x"),
		job(api.Copy, dst, src+"/missing"), job(api.Copy, dst+"/missing", src+"/file"),
		job(api.Copy, dst, src+"/folder"), job(api.Copy, src, src+"/file"), job(api.Copy, src+"/folder", src),
	} {
		run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
		if _, err := Run(t.Context(), run, spec, run, Options{}); err == nil && len(run.errors) == 0 {
			t.Fatal(spec)
		}
	}
	run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Skip}}
	_, err := Run(t.Context(), run, job(api.Copy, dst, src+"/file"), run, Options{})
	must(t, err)
	if data, _ := os.ReadFile(dst + "/file"); string(data) != "old" {
		t.Fatal(data)
	}
}

func TestMountedTreeStopsOnlyItsSource(t *testing.T) {
	for _, kind := range []api.JobKind{api.Delete, api.Trash, api.Move} {
		t.Run(string(kind), func(t *testing.T) {
			dir := t.TempDir()
			disk := &local.FS{Home: dir, DataDir: dir + "/data", MountInfo: dir + "/mounts"}
			must(t, os.MkdirAll(dir+"/protected/sub", 0700))
			must(t, os.Symlink(dir, dir+"/alias"))
			must(t, os.WriteFile(dir+"/protected/keep", nil, 0600))
			must(t, os.WriteFile(dir+"/other", nil, 0600))
			line := "4 3 1:1 / " + dir + "/protected/sub rw - autofs systemd rw\n"
			must(t, os.WriteFile(disk.MountInfo, []byte(line), 0600))
			dest := ""
			if kind == api.Move {
				dest = dir + "/out"
				must(t, os.Mkdir(dest, 0700))
			}
			run := &testRun{disk: disk}
			spec := job(kind, dest, dir+"/alias/protected", dir+"/other")
			_, err := Run(t.Context(), run, spec, run, Options{})
			must(t, err)
			if len(run.errors) != 1 {
				t.Fatal(run.errors)
			}
			problem, ok := run.errors[0].(*files.Error)
			if !ok || problem.Code != "mounted" || problem.Path != dir+"/protected/sub" {
				t.Fatal(problem)
			}
			_, err = os.Stat(dir + "/protected/keep")
			must(t, err)
			if _, err := os.Stat(dir + "/other"); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}

type moveDisk struct {
	files.FS
	listed, renamed bool
	fallback        error
}

func (d *moveDisk) List(ctx context.Context, dir string) ([]files.Entry, error) {
	d.listed = true
	if !d.renamed {
		return nil, os.ErrPermission
	}
	return d.FS.List(ctx, dir)
}

func (d *moveDisk) Rename(ctx context.Context, from, to string, replace bool) error {
	d.renamed = true
	if d.fallback != nil {
		return d.fallback
	}
	return d.FS.Rename(ctx, from, to, replace)
}

func TestWholeDirectoryMoveAndFallback(t *testing.T) {
	for _, fallback := range []error{nil, syscall.EXDEV, errors.ErrUnsupported} {
		src, dst := t.TempDir()+"/tree", t.TempDir()
		must(t, os.MkdirAll(src+"/child", 0700))
		must(t, os.WriteFile(src+"/child/file", []byte("body"), 0600))
		disk := &moveDisk{FS: &local.FS{}, fallback: fallback}
		run := &testRun{other: disk}
		spec := job(api.Move, dst, src)
		spec.Sources[0].FS, spec.Dest.FS = "other", "other"
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		if len(run.errors) != 0 || disk.listed != (fallback != nil) {
			t.Fatal(fallback, run.errors, disk.listed)
		}
		data, err := os.ReadFile(dst + "/tree/child/file")
		must(t, err)
		if string(data) != "body" {
			t.Fatal(string(data))
		}
		if _, err := os.Stat(src); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestNumberingUsesOriginalOrder(t *testing.T) {
	for _, kind := range []api.JobKind{api.Copy, api.Move, api.Pack} {
		root, out := t.TempDir(), t.TempDir()
		a, b := root+"/a/cover.jpg", root+"/b/cover.jpg"
		must(t, os.Mkdir(root+"/a", 0700))
		must(t, os.Mkdir(root+"/b", 0700))
		must(t, os.WriteFile(b, []byte("second"), 0600))
		if kind != api.Move {
			must(t, os.WriteFile(a, []byte("first"), 0600))
		} else {
			must(t, os.WriteFile(out+"/cover.jpg", []byte("first"), 0600))
		}
		run := &testRun{disk: &local.FS{}}
		spec := job(kind, out, a, b)
		if kind == api.Pack {
			spec.Dest.Path = root + "/covers.zip"
		}
		_, err := Run(t.Context(), run, spec, run, Options{Resume: kind == api.Move})
		must(t, err)
		if kind == api.Pack {
			_, err = Run(t.Context(), run, job(api.Unpack, out, spec.Dest.Path), run, Options{})
			must(t, err)
		}
		if len(run.errors) > 0 {
			t.Fatal(run.errors)
		}
		data, err := os.ReadFile(out + "/cover (2).jpg")
		must(t, err)
		if string(data) != "second" {
			t.Fatal(string(data))
		}
	}
}

func TestRetryDirectoryRemovalAndFailedListing(t *testing.T) {
	for _, kind := range []api.JobKind{api.Delete, api.Move} {
		dir, out := t.TempDir()+"/tree", ""
		must(t, os.Mkdir(dir, 0700))
		must(t, os.WriteFile(dir+"/later", nil, 0600))
		if kind == api.Move {
			out = t.TempDir()
			must(t, os.Mkdir(out+"/tree", 0700))
		}
		spec := job(kind, out, dir)
		for _, read := range []bool{false, true} {
			control := &testRun{disk: &local.FS{}}
			opts := Options{Retry: make(RetrySet)}
			opts.Retry.Add(Failure{Location: spec.Sources[0], Tree: read})
			_, err := Run(t.Context(), control, spec, control, opts)
			must(t, err)
			_, err = os.Stat(dir + "/later")
			if os.IsNotExist(err) != read || (len(control.errors) > 0) == read {
				t.Fatal(kind, read, err, control.errors)
			}
		}
	}
}

type batchDisk struct {
	files.FS
	sizes []int
}

func (d *batchDisk) Stats(ctx context.Context, paths []string) ([]files.StatResult, error) {
	d.sizes = append(d.sizes, len(paths))
	return files.Stats(ctx, d.FS, paths)
}

func TestSelectionBatchesRootsTargetsAndUndo(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	disk := &batchDisk{FS: &local.FS{}}
	run := &testRun{other: disk}
	spec := job(api.Copy, to, from+"/a", from+"/missing", from+"/b", from+"/c")
	spec.Dest.FS = "other"
	for i, src := range spec.Sources {
		spec.Sources[i].FS = "other"
		if i != 1 {
			must(t, os.WriteFile(src.Path, []byte(src.Path), 0600))
		}
	}
	undo, err := Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.NotFound {
		t.Fatal(run.errors)
	}
	if !slices.Equal(disk.sizes, []int{4, 3, 3}) {
		t.Fatal(disk.sizes)
	}
	if len(undo.Steps) != 3 {
		t.Fatal(undo.Steps)
	}
	for _, step := range undo.Steps {
		got, err := os.ReadFile(step.Location.Path)
		must(t, err)
		if string(got) != step.Original.Path || step.Identity == "" {
			t.Fatal(step)
		}
	}
}

type failedDirectory struct {
	files.FS
	dir string
}

func (d failedDirectory) List(ctx context.Context, p string) ([]files.Entry, error) {
	if p != d.dir {
		return nil, os.ErrPermission
	}
	entries := make([]files.Entry, 100001)
	for i := range entries {
		entries[i] = files.Entry{Name: strconv.Itoa(i), Kind: files.File}
	}
	return entries, nil
}

func TestLargeRetrySelection(t *testing.T) {
	dir := t.TempDir()
	run := &testRun{other: failedDirectory{&local.FS{}, dir}}
	spec := job(api.Delete, "", dir)
	spec.Sources[0].FS = "other"
	opts := Options{Retry: make(RetrySet)}
	for i := range 100000 {
		name := strconv.Itoa(i)
		src := api.Location{FS: "other", Path: dir + "/" + name}
		opts.Retry.Add(Failure{Location: src, Identity: name})
	}
	p, err := scan(t.Context(), run, spec, run, opts)
	must(t, err)
	if len(p.items) != 100001 {
		t.Fatal(len(p.items))
	}
	for _, task := range p.items[1:] {
		if task.versions == nil || task.versions.source != task.entry.Name {
			t.Fatal(task.entry.Name)
		}
	}
}

func TestNumbered(t *testing.T) {
	for _, name := range []string{"x.tar.gz", ".env", "x (2)", strings.Repeat("ý", 125) + ".txt", "x." + strings.Repeat("y", 101)} {
		for _, n := range []int{2, 35, 101} {
			if !Numbered(name, numbered(name, n)) {
				t.Errorf("missing variant of %q for %d", name, n)
			}
		}
	}
	for _, candidate := range []string{"x.txt", "x (01).txt", "x (1).txt", "x (02).txt", "x (-2).txt",
		"x (+2).txt", "z (2).txt", "x (2)", "x.txt (2)", "x (2).txt/a", "x (2).txt.bak"} {
		if Numbered("x.txt", candidate) {
			t.Errorf("unexpected variant %q", candidate)
		}
	}
}

func TestWriteTicket(t *testing.T) {
	spec := api.JobSpec{Kind: api.Move, Dest: &api.Location{Path: "/dest"},
		Sources: []api.Location{{Path: "/a/f.txt"}, {Path: "/b/f.txt"}, {Path: "/a/sub/"}}}
	check := func(folder string, names ...string) {
		t.Helper()
		req := WriteTicket(spec)
		if req.Rights != api.Write || !slices.Equal(req.Paths, []string{folder}) || !slices.Equal(req.Names, names) {
			t.Fatal(req)
		}
	}
	check("/dest", "f.txt", "f (2).txt", "sub")
	spec.Sources, spec.Name = spec.Sources[:1], "new.txt"
	check("/dest", "new.txt")
	spec.Kind, spec.Name, spec.Dest.Path = api.Pack, "", "/dest/output.zip"
	check("/dest", "output.zip")
}

type deepTree struct{ files.FS }

func (deepTree) Stat(context.Context, string) (files.Details, error) {
	return files.Details{Entry: files.Entry{Name: "root", Kind: files.Dir}}, nil
}

func (deepTree) List(_ context.Context, dir string) ([]files.Entry, error) {
	if len(dir) > 4096 {
		return nil, errors.New("tree walked beyond the path limit")
	}
	return []files.Entry{{Name: strings.Repeat("x", 255), Kind: files.Dir}}, nil
}

func TestRemoteTreePathLimit(t *testing.T) {
	out := t.TempDir()
	run := &testRun{disk: &local.FS{}, other: deepTree{}}
	spec := job(api.Copy, out, "/root")
	spec.Sources[0].FS = "other"
	_, err := Run(t.Context(), run, spec, run, Options{})
	if files.CodeOf(err) != files.Invalid || !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Fatal(err)
	}
	if _, err := os.Stat(out + "/root"); !os.IsNotExist(err) {
		t.Fatal("started copying an unscannable tree")
	}
}

type sharedView struct {
	files.FS
	probes int
	fail   bool
}

func (v *sharedView) Stat(ctx context.Context, name string) (files.Details, error) {
	if strings.Contains(path.Base(name), "easyfile-probe-") {
		v.probes++
		if v.fail {
			return files.Details{}, os.ErrPermission
		}
	}
	d, err := v.FS.Stat(ctx, name)
	d.ETag, d.Inode = "", 0
	return d, err
}

func TestMoveChecksSharedFolderOnce(t *testing.T) {
	for _, fail := range []bool{false, true} {
		dir := t.TempDir()
		must(t, os.Mkdir(dir+"/storage", 0700))
		must(t, os.Symlink("storage", dir+"/alias"))
		disk := &local.FS{}
		view := &sharedView{FS: disk, fail: fail}
		run := &testRun{disk: disk, other: view, answer: api.Answer{Conflicts: api.Overwrite}}
		spec := job(api.Move, dir+"/alias")
		for _, name := range []string{"a", "b"} {
			src := dir + "/storage/" + name
			must(t, os.WriteFile(src, []byte("only copy"), 0600))
			spec.Sources = append(spec.Sources, api.Location{FS: "other", Path: src})
		}
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		entries, err := os.ReadDir(dir + "/storage")
		must(t, err)
		if len(entries) != 2 || len(run.errors) != 2 || view.probes != 1 {
			t.Fatal(entries, run.errors, view.probes)
		}
		for _, name := range []string{"a", "b"} {
			b, err := os.ReadFile(dir + "/storage/" + name)
			must(t, err)
			if string(b) != "only copy" {
				t.Fatal(name)
			}
		}
	}
}
