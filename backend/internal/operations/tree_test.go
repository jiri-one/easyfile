package operations

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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

type treeDisk struct {
	*local.FS
	listed chan struct{}
}

func (d *treeDisk) List(ctx context.Context, dir string) ([]files.Entry, error) {
	switch path.Base(dir) {
	case "a":
		select {
		case <-d.listed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	case "b":
		close(d.listed)
	}
	entries, err := d.FS.List(ctx, dir)
	slices.SortFunc(entries, func(a, b files.Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries, err
}

func (d *treeDisk) Stats(ctx context.Context, names []string) ([]files.StatResult, error) {
	return files.Stats(ctx, d.FS, names)
}

func (d *treeDisk) Stat(ctx context.Context, name string) (files.Details, error) {
	if path.Base(name) == "conflict" {
		return files.Details{}, errors.New("unbatched target check")
	}
	return d.FS.Stat(ctx, name)
}

func TestScanOrdersItemsAndConflictsDespiteLateListing(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, root := range []string{src, dst} {
		for _, name := range []string{"tree/a", "tree/b", "tree"} {
			must(t, os.MkdirAll(root+"/"+name, 0700))
			must(t, os.WriteFile(root+"/"+name+"/conflict", nil, 0600))
		}
	}
	disk := &treeDisk{FS: &local.FS{}, listed: make(chan struct{})}
	run := &testRun{other: disk}
	spec := job(api.Copy, dst, src+"/tree")
	spec.Dest.FS, spec.Sources[0].FS = "other", "other"
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, err := scan(ctx, run, spec, run, Options{})
	must(t, err)
	var names, conflicts []string
	for _, task := range p.items {
		names = append(names, task.relative())
	}
	for _, c := range p.conflicts.Sample {
		conflicts = append(conflicts, c.Path)
	}
	want := []string{"tree", "tree/a", "tree/a/conflict", "tree/b", "tree/b/conflict", "tree/conflict"}
	if !slices.Equal(names, want) || !slices.Equal(conflicts, []string{want[2], want[4], want[5]}) || len(run.errors) != 0 {
		t.Fatal(names, conflicts, run.errors)
	}
}

type folderRun struct {
	*testRun
	planned func(Conflicts)
}

func (r folderRun) Plan(_, _ int64, c Conflicts) (api.Answer, error) {
	if r.planned != nil {
		r.planned(c)
	}
	return r.answer, nil
}

type folderDisk struct {
	*treeDisk
	start func(string) error
	made  func()
}

func (d *folderDisk) Mkdir(ctx context.Context, name string, mode uint32) error {
	if d.start != nil {
		if err := d.start(name); err != nil {
			return err
		}
	}
	err := d.FS.Mkdir(ctx, name, mode)
	if err == nil && d.made != nil {
		d.made()
	}
	return err
}

func folderJob(root string) (folderRun, *folderDisk, api.JobSpec) {
	disk := &local.FS{}
	target := &folderDisk{treeDisk: &treeDisk{FS: disk}}
	r := folderRun{testRun: &testRun{disk: disk, other: target}}
	spec := job(api.Copy, root+"/out", root+"/tree")
	spec.Dest.FS = "other"
	return r, target, spec
}

func makeTree(t *testing.T, root string, n int) {
	t.Helper()
	must(t, os.Mkdir(root+"/out", 0700))
	for i := range n {
		dir := root + "/tree/" + strconv.Itoa(i) + "/child"
		must(t, os.MkdirAll(dir, 0700))
		must(t, os.WriteFile(dir+"/data", []byte(strconv.Itoa(i)), 0600))
	}
}

func TestDirectoryFailureIsConfinedToItsSubtree(t *testing.T) {
	for _, name := range []string{"mkdir fails", "merged folder disappears"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			makeTree(t, root, 3)
			run, disk, spec := folderJob(root)
			absent := root + "/out/tree/1"
			if name == "mkdir fails" {
				spec.Kind = api.Move
				disk.start = func(dir string) error {
					if dir == absent {
						return files.Wrap(dir, os.ErrPermission)
					}
					return nil
				}
			} else {
				must(t, os.MkdirAll(absent, 0700))
				must(t, os.Mkdir(root+"/out/tree/2", 0700))
				run.planned = func(Conflicts) { must(t, os.Remove(absent)) }
			}
			_, err := Run(t.Context(), run, spec, run, Options{})
			must(t, err)
			if len(run.errors) != 1 {
				t.Fatal(run.errors)
			}
			if _, err := os.Stat(absent); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			for _, i := range []string{"0", "1", "2"} {
				rel := "/tree/" + i + "/child/data"
				file := root + "/out" + rel
				if i == "1" {
					file = root + rel
				} else if spec.Kind == api.Move {
					if _, err := os.Stat(root + rel); !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
				data, err := os.ReadFile(file)
				must(t, err)
				if string(data) != i {
					t.Fatal(string(data))
				}
			}
		})
	}
}

func TestCancelWhileCreatingFolders(t *testing.T) {
	root := t.TempDir()
	makeTree(t, root, 80)
	run, disk, spec := folderJob(root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var count atomic.Int32
	disk.made = func() {
		if count.Add(1) == 4 {
			cancel()
		}
	}
	_, err := Run(ctx, run, spec, run, Options{})
	if !errors.Is(err, context.Canceled) || count.Load() < 4 || count.Load() > 35 {
		t.Fatal(err, count.Load())
	}
	entries, err := os.ReadDir(root + "/out/tree")
	must(t, err)
	for _, e := range entries {
		children, err := os.ReadDir(root + "/out/tree/" + e.Name())
		must(t, err)
		if len(children) != 0 {
			t.Fatal(children)
		}
	}
}

func TestRestartDuringFolderCreation(t *testing.T) {
	const env = "EASYFILE_FOLDER_INTERRUPTION"
	if root := os.Getenv(env); root != "" {
		run, disk, spec := folderJob(root)
		run.planned = func(c Conflicts) {
			data, err := json.Marshal(c.Folders)
			must(t, err)
			must(t, os.WriteFile(root+"/plan", data, 0600))
		}
		var count atomic.Int32
		disk.made = func() {
			if count.Add(1) == 4 {
				syscall.Kill(os.Getpid(), syscall.SIGKILL)
			}
		}
		_, err := Run(t.Context(), run, spec, run, Options{})
		t.Fatal(err, run.errors)
	}
	root := t.TempDir()
	makeTree(t, root, 80)
	must(t, os.MkdirAll(root+"/out/tree/0", 0711))
	must(t, os.Chmod(root+"/out/tree/0", 0711))
	cmd := exec.Command(os.Args[0], "-test.run=^TestRestartDuringFolderCreation$")
	cmd.Env = append(os.Environ(), env+"="+root)
	log, err := cmd.CombinedOutput()
	if err == nil || cmd.ProcessState == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatal(err, string(log))
	}
	data, err := os.ReadFile(root + "/plan")
	must(t, err)
	opts := Options{Resume: true}
	must(t, json.Unmarshal(data, &opts.Folders))
	run, _, spec := folderJob(root)
	_, err = Run(t.Context(), run, spec, run, opts)
	must(t, err)
	if len(run.errors) != 0 {
		t.Fatal(run.errors)
	}
	for i := range 80 {
		name := "/tree/" + strconv.Itoa(i)
		data, err := os.ReadFile(root + "/out" + name + "/child/data")
		must(t, err)
		if string(data) != strconv.Itoa(i) {
			t.Fatal(i)
		}
		info, err := os.Stat(root + "/out" + name)
		must(t, err)
		if i == 0 {
			if info.Mode().Perm() != 0711 {
				t.Fatal(info.Mode())
			}
		} else {
			src, err := os.Stat(root + name)
			must(t, err)
			if !info.ModTime().Equal(src.ModTime()) || info.Mode() != src.Mode() {
				t.Fatal(info, src)
			}
		}
	}
}
