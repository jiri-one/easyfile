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
		p, err := scan(t.Context(), r, spec, r, Options{Resume: true, Confirmed: Checkpoint{Next: "tree/z0", Count: 5 * folders}})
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
			{written: true, entry: files.Entry{Kind: files.File, Size: 1}}, {paths: &paths{relative: "next"}},
		}, options: Options{Paused: paused, Save: func(c Checkpoint) error { saved = c; return nil }}}
		defer p.watch(cancel)()
		paused <- struct{}{}
		synctest.Wait()
		if d.calls != 1 || saved.Next != "next" || saved.Count != 1 {
			t.Fatal(d.calls, saved)
		}
	})
}

func TestHugeFileIsConfirmedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		d := &flushDisk{flush: func() error { return nil }}
		film := &item{entry: files.Entry{Kind: files.File, Size: 256 << 20}, paths: &paths{relative: "film"}}
		var saved Checkpoint
		p := &plan{ctx: ctx, opened: []files.Disk{d}, items: []*item{film, {paths: &paths{relative: "next"}}},
			options: Options{Save: func(c Checkpoint) error { saved = c; return nil }}}
		defer p.watch(cancel)()
		p.recordWrite(film, nil)
		synctest.Wait()
		if d.calls != 1 || saved.Next != "next" {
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
			{written: true, entry: files.Entry{Kind: files.File, Size: 1}}, {paths: &paths{relative: "next"}},
		}, options: Options{Save: func(c Checkpoint) error { saved = append(saved, c); return nil }}}
		defer p.watch(cancel)()
		for i := range 100 {
			_, err := p.track(p.items[1], strconv.Itoa(i), 0)
			must(t, err)
		}
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		if len(saved) != 1 || saved[0].Count != 1 || len(saved[0].Parts) != 100 {
			t.Fatal(saved)
		}
	})
}

type partDisk struct{ flushDisk }

func (*partDisk) Partial(context.Context, string, string) (int64, error) { return 90, nil }

func TestClosedPartKeepsItsPlace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		defer cancel(nil)
		paused := make(chan struct{}, 1)
		d := &partDisk{flushDisk{flush: func() error { return nil }}}
		film := &item{paths: &paths{relative: "film"}}
		var saved Checkpoint
		p := &plan{ctx: ctx, dest: d, opened: []files.Disk{d}, items: []*item{film}, options: Options{
			Resume: true, Confirmed: Checkpoint{Next: "film", Parts: map[string]int64{"part": 50}},
			Paused: paused, Save: func(c Checkpoint) error { saved = c; return nil },
		}}
		defer p.watch(cancel)()
		confirmed := func(want int64) {
			t.Helper()
			paused <- struct{}{}
			synctest.Wait()
			if got := saved.Parts["part"]; got != want {
				t.Fatal(got, want)
			}
		}
		confirmed(50)
		f, err := p.track(film, "part", 50)
		must(t, err)
		f.written.Store(80)
		confirmed(80)
		f.written.Store(85)
		p.untrack("part", false)
		confirmed(80)
		_, err = p.track(film, "part", 85)
		must(t, err)
		p.untrack("part", true)
		confirmed(0)
	})
}

func TestPositionPassesOvertakenLargeFiles(t *testing.T) {
	large := files.Entry{Kind: files.File, Size: 64 << 10}
	p := &plan{progress: &progress{}, items: []*item{
		{entry: large, paths: &paths{relative: "film"}}, {written: true, entry: files.Entry{Kind: files.File, Size: 1}}, {entry: large, paths: &paths{relative: "waiting"}},
	}}
	// A server cannot confirm its files, so the position is of no use there.
	point, err := p.snapshot(t.Context())
	must(t, err)
	if point.Next != "film" || point.Count != 0 || len(point.Except) != 0 {
		t.Fatal(point)
	}
	p.opened = []files.Disk{&flushDisk{}}
	point, err = p.snapshot(t.Context())
	must(t, err)
	if point.Next != "waiting" || point.Count != 1 || len(point.Except) != 1 || !point.Except["film"] {
		t.Fatal(point)
	}
}

func TestCheckpointCountsWhatARestartCanRecognise(t *testing.T) {
	file := files.Entry{Kind: files.File, Size: 1}
	p := &plan{progress: &progress{}, items: []*item{
		{entry: file, written: true}, {entry: file, written: true, skip: true, resumed: true},
		{entry: file, written: true, skip: true}, {written: true}, {entry: files.Entry{Kind: files.Dir}},
	}}
	point, err := p.snapshot(t.Context())
	must(t, err)
	if !point.Complete || point.Count != 2 {
		t.Fatal(point)
	}
}

func TestCheckpointBoundsFailedPaths(t *testing.T) {
	p := &plan{progress: &progress{}}
	for i := range maxExceptions + 1 {
		p.items = append(p.items, &item{paths: &paths{relative: strconv.Itoa(i)}, failed: true})
	}
	point, err := p.snapshot(t.Context())
	must(t, err)
	if len(point.Except) != maxExceptions || point.Next != strconv.Itoa(maxExceptions) || point.Complete {
		t.Fatal(len(point.Except), point.Next, point.Complete)
	}

	p = &plan{progress: &progress{}, options: Options{Resume: true, Confirmed: Checkpoint{Next: "here"}}}
	for i := range maxExceptions + 1 {
		p.lose(&item{paths: &paths{relative: strconv.Itoa(i)}})
	}
	point, err = p.snapshot(t.Context())
	must(t, err)
	if point.Next != "here" || point.Complete {
		t.Fatal("the position passed files that it could not list", point.Next, point.Complete)
	}
}

func TestNewerRuleLooksAgainAtAKnownFile(t *testing.T) {
	src, dst := t.TempDir()+"/a", t.TempDir()
	must(t, os.WriteFile(src, []byte("source"), 0600))
	must(t, os.Chtimes(src, time.Unix(100, 0), time.Unix(100, 0)))
	for date, want := range map[int64]string{50: "source", 150: "edited meanwhile"} {
		must(t, os.WriteFile(dst+"/a", []byte("edited meanwhile"), 0600))
		must(t, os.Chtimes(dst+"/a", time.Unix(date, 0), time.Unix(date, 0)))
		run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Newer}}
		spec := job(api.Copy, dst, src)
		spec.Conflicts = api.Newer
		opts := Options{Resume: true, Answer: run.answer, Approved: map[string]Approval{"a": {Identity: "before", Newer: true}}}
		_, err := Run(t.Context(), run, spec, run, opts)
		must(t, err)
		if got, err := os.ReadFile(dst + "/a"); err != nil || string(got) != want || len(run.errors) > 0 {
			t.Fatal(date, string(got), err, run.errors)
		}
	}
}

func TestPendingRetryKeepsLaterConfirmations(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	run := &testRun{disk: &local.FS{}}
	retry := RetrySet{}
	for _, name := range []string{"a", "b"} {
		must(t, os.WriteFile(from+"/"+name, []byte(name), 0600))
		retry.Add(Failure{Location: api.Location{Path: from + "/" + name}})
	}
	must(t, os.WriteFile(to+"/b", []byte("b"), 0600))
	stamp := time.Unix(1, 2)
	for _, name := range []string{from + "/b", to + "/b"} {
		must(t, os.Chtimes(name, stamp, stamp))
	}
	opts := Options{Retry: retry, Resume: true, Confirmed: Checkpoint{Count: 2, Complete: true, Except: map[string]bool{"a": true}}}
	p, err := scan(t.Context(), run, job(api.Copy, to, from+"/a", from+"/b"), run, opts)
	must(t, err)
	must(t, p.restoreCheckpoint())
	p.progress = &progress{}
	point, err := p.snapshot(t.Context())
	must(t, err)
	if !p.options.Confirmed.Complete || !point.Complete || !point.Except["a"] {
		t.Fatal(p.options.Confirmed, point)
	}
}

func TestResumeApprovalAfterDeviceRenumbering(t *testing.T) {
	src, dst := t.TempDir()+"/a", t.TempDir()
	must(t, os.WriteFile(src, []byte("new"), 0600))
	must(t, os.WriteFile(dst+"/a", []byte("previous"), 0600))
	run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
	old, err := run.disk.Stat(t.Context(), dst+"/a")
	must(t, err)
	_, rest, _ := strings.Cut(old.Identity(), "-")
	id := strconv.FormatUint(old.Device+1, 16) + "-" + rest
	opts := Options{Resume: true, Answer: run.answer, Approved: map[string]Approval{"a": {Identity: id}}}
	_, err = Run(t.Context(), run, job(api.Copy, dst, src), run, opts)
	must(t, err)
	body, err := os.ReadFile(dst + "/a")
	must(t, err)
	if len(run.errors) != 0 || string(body) != "new" {
		t.Fatal(run.errors, string(body))
	}
}

type changingFile struct {
	*local.FS
	name string
}

func (d changingFile) Stat(ctx context.Context, name string) (files.Details, error) {
	info, err := d.FS.Stat(ctx, name)
	if name == d.name {
		info.Entry.Size++
	}
	return info, err
}

func (d changingFile) Space(context.Context, string) (files.Space, error) {
	return files.Space{Free: 1 << 20, Total: 2 << 20}, nil
}

func TestResumeContinuesPastChangingOriginal(t *testing.T) {
	src := t.TempDir() + "/in"
	must(t, os.Mkdir(src, 0700))
	for _, name := range []string{src + "/a", src + "/b"} {
		must(t, os.WriteFile(name, nil, 0600))
		must(t, os.Truncate(name, 1<<20))
	}
	for _, mode := range []string{"saved part", "tight disk"} {
		t.Run(mode, func(t *testing.T) {
			dst := t.TempDir()
			disk := &local.FS{}
			run := &testRun{disk: disk, other: changingFile{disk, src + "/b"}}
			spec := job(api.Copy, dst, src)
			spec.Sources[0].FS = "other"
			opts := Options{JobID: "one", Resume: true}
			if mode == "saved part" {
				b := &item{paths: &paths{source: api.Location{FS: "other", Path: src + "/b"}, relative: "in/b"}}
				p := plan{options: opts}
				opts.Confirmed.Parts = map[string]int64{p.partPrefix(b) + "00000000": 4096}
			} else {
				spec.Dest.FS = "other"
			}
			_, err := Run(t.Context(), run, spec, run, opts)
			must(t, err)
			info, err := os.Stat(dst + "/in/a")
			must(t, err)
			if info.Size() != 1<<20 || len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Changed {
				t.Fatal(info.Size(), run.errors)
			}
		})
	}
}
