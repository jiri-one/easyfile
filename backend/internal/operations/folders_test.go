package operations

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func TestMissingSourceAndCopyOnRestart(t *testing.T) {
	run := &testRun{disk: &local.FS{}}
	_, err := Run(t.Context(), run, job(api.Move, t.TempDir(), t.TempDir()+"/missing"), run, Options{Resume: true})
	must(t, err)
	if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.NotFound {
		t.Fatal(run.errors)
	}
}

type mergedDisk struct {
	*local.FS
	synced []string
	root   string
}

func (d *mergedDisk) Stat(ctx context.Context, name string) (files.Details, error) {
	info, err := d.FS.Stat(ctx, name)
	if name == d.root {
		info.Device++
	}
	return info, err
}

func (d *mergedDisk) OpenDisk(ctx context.Context, name string) (files.Disk, error) {
	return &flushDisk{flush: func() error { d.synced = append(d.synced, name); return nil }}, nil
}

func TestMergedFolderKeepsModeAndFlushesItsDisk(t *testing.T) {
	src, dst := t.TempDir()+"/tree", t.TempDir()
	must(t, os.Mkdir(src, 0700))
	must(t, os.WriteFile(src+"/item", nil, 0600))
	must(t, os.Mkdir(dst+"/tree", 0700))
	must(t, os.Chmod(dst+"/tree", 0750))
	d := &mergedDisk{FS: &local.FS{}, root: dst + "/tree"}
	run := &testRun{disk: &local.FS{}, other: d}
	spec := job(api.Move, dst, src)
	spec.Dest.FS = "other"
	first, err := scan(t.Context(), run, spec, run, Options{})
	must(t, err)
	_, err = Run(t.Context(), run, spec, run, Options{Resume: true, Folders: first.conflicts.Folders})
	must(t, err)
	info, err := os.Stat(d.root)
	must(t, err)
	if info.Mode().Perm() != 0750 || !slices.Contains(d.synced, d.root) || len(run.errors) != 0 {
		t.Fatal(info, d.synced, run.errors)
	}
}

func TestResumedFolderFlushesItsDiskAndKeepsTheOlderDate(t *testing.T) {
	src, dst := t.TempDir()+"/tree", t.TempDir()
	must(t, os.Mkdir(src, 0700))
	must(t, os.WriteFile(src+"/item", []byte("data"), 0600))
	d := &mergedDisk{FS: &local.FS{}, root: dst + "/tree"}
	run := &testRun{disk: &local.FS{}, other: d}
	spec := job(api.Copy, dst, src)
	spec.Dest.FS = "other"
	first, err := scan(t.Context(), run, spec, run, Options{})
	must(t, err)
	must(t, os.Mkdir(d.root, 0700))
	stamp := time.Unix(1, 0)
	must(t, os.Chtimes(d.root, stamp, stamp))
	_, err = Run(t.Context(), run, spec, run, Options{Resume: true, Folders: first.conflicts.Folders})
	must(t, err)
	info, err := os.Stat(d.root)
	must(t, err)
	if !info.ModTime().Equal(stamp) || !slices.Contains(d.synced, d.root) || len(run.errors) > 0 {
		t.Fatal(info.ModTime(), d.synced, run.errors)
	}
}
