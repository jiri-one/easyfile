package operations

import (
	"context"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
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
