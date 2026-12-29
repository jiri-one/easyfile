package operations

import (
	"context"
	"os"
	"path"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type testRun struct {
	disk   *local.FS
	other  files.FS
	answer api.Answer
	errors []error
}

func (r *testRun) Resolve(ctx context.Context, l api.Location) (files.FS, error) {
	if l.FS == "other" {
		return r.other, nil
	}
	return r.disk, nil
}
func (r *testRun) Plan(int64, int64, []api.Conflict) (api.Answer, error) { return r.answer, nil }
func (r *testRun) Check() error                                          { return nil }
func (r *testRun) Advance(string, int64, int64)                          {}
func (r *testRun) Problem(_ api.Location, err error)                     { r.errors = append(r.errors, err) }
func (r *testRun) Wait(err error, d time.Duration) error                 { return err }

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
