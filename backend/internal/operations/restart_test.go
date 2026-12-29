package operations

import (
	"context"
	"os"
	"path"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type countedLookups struct {
	*local.FS
	singles, batches, probes, partials atomic.Int32
}

func (d *countedLookups) Stat(ctx context.Context, name string) (files.Details, error) {
	d.singles.Add(1)
	return d.FS.Stat(ctx, name)
}

func (d *countedLookups) Stats(ctx context.Context, paths []string) ([]files.StatResult, error) {
	d.batches.Add(1)
	return files.Stats(d.WithMountTable(ctx), d.FS, paths)
}

func (d *countedLookups) Mkdir(ctx context.Context, name string, mode uint32) error {
	if strings.HasPrefix(path.Base(name), "easyfile-probe-") {
		d.probes.Add(1)
	}
	return d.FS.Mkdir(ctx, name, mode)
}

func (d *countedLookups) Partial(ctx context.Context, name, part string) (int64, error) {
	d.partials.Add(1)
	return d.FS.Partial(ctx, name, part)
}

func TestRestartBatchesMoveChecks(t *testing.T) {
	from, to := t.TempDir()+"/tree", t.TempDir()
	const folders = 80
	stamp := time.Unix(1, 1234)
	for _, root := range []string{from, to + "/tree"} {
		for i := range folders {
			dir := root + "/" + strconv.Itoa(i)
			must(t, os.MkdirAll(dir, 0700))
			for j := range 5 {
				name := dir + "/" + strconv.Itoa(j)
				must(t, os.WriteFile(name, []byte("file"), 0600))
				must(t, os.Chtimes(name, stamp, stamp))
			}
		}
	}
	for i := range 40 {
		name := from + "/z" + strconv.Itoa(i)
		must(t, os.WriteFile(name, nil, 0600))
		must(t, os.Truncate(name, 1<<20))
	}
	table := t.TempDir() + "/mountinfo"
	// A bind mount can have the same device as its parent.
	must(t, os.WriteFile(table, []byte("1 0 0:7 / / rw - ext4 root rw\n2 1 0:7 /other "+to+"/tree/3 rw - ext4 root rw\n"), 0600))
	for _, pull := range []bool{false, true} {
		peer := &countedLookups{FS: &local.FS{MountInfo: table}}
		r := &testRun{disk: &local.FS{MountInfo: table}, other: peer}
		spec := job(api.Move, to, from)
		if pull {
			spec.Sources[0].FS = "other"
		} else {
			spec.Dest.FS = "other"
		}
		p, err := scan(t.Context(), r, spec, r, Options{Resume: true, Confirmed: Checkpoint{Next: "tree/z0"}})
		must(t, err)
		must(t, p.restoreCheckpoint())
		must(t, p.decide(api.Answer{}))
		var done int
		for _, item := range p.items {
			if item.resumed {
				done++
			}
		}
		if len(r.errors) > 0 || done != 5*folders {
			t.Fatal(done, r.errors)
		}
		if peer.singles.Load() > 5 || peer.batches.Load() > 6 || peer.batches.Load() == 0 || peer.partials.Load() != 0 || !pull && peer.probes.Load() != 2 {
			t.Errorf("pull %v: %d individual, %d batch, %d probes, %d partials", pull, peer.singles.Load(), peer.batches.Load(), peer.probes.Load(), peer.partials.Load())
		}
	}
}

func TestPauseConfirmsProgressBeforeNextTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		paused := make(chan struct{}, 1)
		d := &flushDisk{flush: func() error { return nil }}
		var saved Checkpoint
		p := &plan{ctx: ctx, opened: []files.Disk{d}, items: []*item{
			{written: true}, {paths: &paths{relative: "next"}},
		}, options: Options{Paused: paused, Save: func(c Checkpoint) error { saved = c; return nil }}}
		defer p.watch(cancel)()
		paused <- struct{}{}
		synctest.Wait()
		if d.calls != 1 || saved.Next != "next" || saved.Count != 1 {
			t.Fatal(d.calls, saved)
		}
	})
}

func TestServerUploadsShareOneTimedRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		var saved []Checkpoint
		p := &plan{ctx: ctx, dest: struct{ files.FS }{&local.FS{}}, items: []*item{
			{written: true}, {paths: &paths{relative: "next"}},
		}, options: Options{Save: func(c Checkpoint) error { saved = append(saved, c); return nil }}}
		defer p.watch(cancel)()
		for i := range 100 {
			_, err := p.track(p.items[1], strconv.Itoa(i), 0)
			must(t, err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(saved) != 1 || saved[0].Count != 1 || len(saved[0].Parts) != 100 {
			t.Fatal(saved)
		}
	})
}
