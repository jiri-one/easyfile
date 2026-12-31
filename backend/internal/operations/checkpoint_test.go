package operations

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type observedWrites struct {
	*local.FS
	mu    sync.Mutex
	names []string
}

func (d *observedWrites) Put(ctx context.Context, name string, in io.Reader, opts files.PutOptions) error {
	d.mu.Lock()
	d.names = append(d.names, path.Base(name))
	d.mu.Unlock()
	return d.FS.Put(ctx, name, in, opts)
}

func TestOnlyTrustTheConfirmedPrefix(t *testing.T) {
	for _, c := range []struct {
		point     Checkpoint
		want, cut string
	}{
		{Checkpoint{Next: "tree/c", Count: 1}, "bce", ""},
		{Checkpoint{Next: "tree/d", Count: 2}, "be", ""}, // "d" has left the source.
		{Checkpoint{Next: "tree/f", Count: 3}, "b", ""},
		{Checkpoint{Next: "gone/d", Count: 2}, "0abce", ""},
		{Checkpoint{Complete: true, Count: 3}, "b", ""},
		{Checkpoint{Next: "tree/f", Count: 2}, "b", "c"}, // Every run reports the file that someone has cut short.
		// A file has come back.
		{Checkpoint{Next: "tree/d", Count: 1}, "0abce", ""},
		{Checkpoint{Complete: true, Count: 2}, "0abce", ""},
	} {
		t.Run(fmt.Sprint(c.point), func(t *testing.T) {
			from, to := t.TempDir()+"/tree", t.TempDir()
			must(t, os.Mkdir(from, 0700))
			must(t, os.Mkdir(to+"/tree", 0700))
			stamp := time.Unix(1, 2)
			for name, data := range map[string]string{"0": "", "a": "a", "c": "c", "e": "e"} {
				must(t, os.WriteFile(from+"/"+name, []byte(data), 0600))
				if strings.Contains(c.want, name) {
					data = strings.Repeat("\x00", len(data))
				} else if name == c.cut {
					data = ""
				}
				must(t, os.WriteFile(to+"/tree/"+name, []byte(data), 0600))
				must(t, os.Chtimes(from+"/"+name, stamp, stamp))
				must(t, os.Chtimes(to+"/tree/"+name, stamp, stamp))
			}
			must(t, os.WriteFile(from+"/b", []byte("b"), 0600))
			disk := &observedWrites{FS: &local.FS{}}
			control := &testRun{disk: &local.FS{}, other: disk}
			spec := job(api.Copy, to, from)
			spec.Dest.FS = "other"
			_, err := Run(t.Context(), control, spec, control, Options{Resume: true, Confirmed: c.point})
			must(t, err)
			slices.Sort(disk.names)
			if got := strings.Join(disk.names, ""); len(control.errors) != len(c.cut) || got != c.want {
				t.Fatal(got, control.errors)
			}
			for _, name := range []string{"a", "b", "c", "e"} {
				got, err := os.ReadFile(to + "/tree/" + name)
				if err != nil || string(got) != name && name != c.cut {
					t.Fatal(name, got, err)
				}
			}
		})
	}
}

func TestPositionOutlivesItsItem(t *testing.T) {
	dir := t.TempDir()
	var sources []string
	for _, source := range []string{"b", "ab", "a", "aa"} {
		sources = append(sources, dir+"/"+source)
		for _, name := range []string{"a", "a b", "a-b", "a.b", "a0", "aa", "é"} {
			folder := dir + "/" + source + "/" + name
			must(t, os.MkdirAll(folder+"/"+name, 0700))
			must(t, os.WriteFile(folder+"/file", nil, 0600))
			must(t, os.WriteFile(folder+"!", nil, 0600))
		}
	}
	run := &testRun{disk: &local.FS{}}
	p, err := scan(t.Context(), run, job(api.Copy, t.TempDir(), sources...), run, Options{})
	must(t, err)
	items := p.items
	for i, left := range items {
		point := Checkpoint{Next: left.relative()}
		p.items = items
		before := p.position(point)
		p.items = slices.Delete(slices.Clone(items), i, i+1)
		if after := p.position(point); before != i || after != i {
			t.Fatal(point.Next, before, after, i)
		}
	}
	// An archive keeps its own order.
	p.spec.Kind, p.items = api.Unpack, items
	slices.Reverse(items)
	for i, member := range items {
		if got := p.position(Checkpoint{Next: member.relative()}); got != i {
			t.Fatal(member.relative(), got, i)
		}
	}
}

type separateMounts struct{ *local.FS }

func (separateMounts) Rename(context.Context, string, string, bool) error { return syscall.EXDEV }

func TestRestartAfterDirectoryRenameCrossesMounts(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	must(t, os.MkdirAll(from+"/tree/nested", 0700))
	src, dst := from+"/tree/nested/a", to+"/tree/nested/a"
	must(t, os.WriteFile(src, []byte("a"), 0600))
	must(t, os.WriteFile(from+"/next", []byte("b"), 0600))
	run := &testRun{other: separateMounts{&local.FS{}}}
	spec := job(api.Move, to, from+"/tree", from+"/next")
	spec.Dest.FS, spec.Sources[0].FS, spec.Sources[1].FS = "other", "other", "other"
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	p, err := scan(ctx, run, spec, run, Options{})
	must(t, err)
	_, err = p.prepareDirectories(cancel)
	must(t, err)
	p.progress = &progress{}
	point, err := p.snapshot(ctx)
	must(t, err)

	// A power cut can leave the right metadata with none of the data.
	info, err := os.Stat(src)
	must(t, err)
	must(t, os.WriteFile(dst, []byte{0}, 0600))
	must(t, os.Chtimes(dst, info.ModTime(), info.ModTime()))
	_, err = Run(t.Context(), run, spec, run, Options{Resume: true, Confirmed: point})
	must(t, err)
	got, err := os.ReadFile(dst)
	must(t, err)
	if string(got) != "a" || len(run.errors) != 0 {
		t.Fatal(point, got, run.errors)
	}
}

type noSpareSpace struct{ *observedWrites }

func (d noSpareSpace) Space(context.Context, string) (files.Space, error) {
	return files.Space{Total: 4, Free: 0}, nil
}

func TestRepairAtCapacityOnlyReclaimsRecoverableData(t *testing.T) {
	for _, data := range []string{"a\x00c\x00", "abcd", "mine"} {
		from, to := t.TempDir()+"/x", t.TempDir()
		must(t, os.WriteFile(from, []byte("abcd"), 0600))
		must(t, os.WriteFile(to+"/x", []byte(data), 0600))
		stamp := time.Unix(1, 123)
		for _, name := range []string{from, to + "/x"} {
			must(t, os.Chtimes(name, stamp, stamp))
		}
		disk := noSpareSpace{&observedWrites{FS: &local.FS{}}}
		control := &testRun{disk: &local.FS{}, other: disk}
		spec := job(api.Move, to, from)
		spec.Dest.FS = "other"
		_, err := Run(t.Context(), control, spec, control, Options{Resume: true})
		must(t, err)
		got, err := os.ReadFile(to + "/x")
		must(t, err)
		_, err = os.Stat(from)
		if data == "mine" {
			if err != nil || len(control.errors) != 1 || string(got) != data {
				t.Fatal(err, control.errors, got)
			}
		} else if !os.IsNotExist(err) || string(got) != "abcd" || len(control.errors) != 0 || len(disk.names) != 2 {
			t.Fatal(data, err, control.errors, got, disk.names)
		}
	}
}

type lostRemoval struct{ files.FS }

func (d lostRemoval) Remove(ctx context.Context, name string) error {
	if err := d.FS.Remove(ctx, name); err != nil {
		return err
	}
	return &files.Error{Code: files.Offline}
}

func TestLostReplyAfterRemovingOriginal(t *testing.T) {
	from, to := t.TempDir()+"/tree", t.TempDir()
	must(t, os.Mkdir(from, 0700))
	must(t, os.WriteFile(from+"/data", []byte("data"), 0600))
	control := reconnect{&testRun{disk: &local.FS{}, other: lostRemoval{&local.FS{}}}}
	spec := job(api.Move, to, from)
	spec.Sources[0].FS = "other"
	_, err := Run(t.Context(), control, spec, control, Options{})
	must(t, err)
	if _, err := os.Stat(from); !os.IsNotExist(err) || len(control.errors) != 0 {
		t.Fatal(err, control.errors)
	}
}

type sharedFailure struct {
	*local.FS
	generation int
}
type savedGeneration struct {
	disk   *sharedFailure
	opened int
}

func (d *sharedFailure) OpenDisk(context.Context, string) (files.Disk, error) {
	return savedGeneration{d, d.generation}, nil
}
func (h savedGeneration) Close() error { return nil }
func (h savedGeneration) Flush(context.Context) error {
	if h.opened < h.disk.generation {
		return syscall.EIO
	}
	return nil
}
func (d *sharedFailure) Put(ctx context.Context, name string, r io.Reader, opts files.PutOptions) error {
	other, _ := d.OpenDisk(ctx, path.Dir(name))
	defer other.Close()
	if err := d.FS.Put(ctx, name, r, opts); err != nil {
		return err
	}
	d.generation++
	if !errors.Is(other.Flush(ctx), syscall.EIO) {
		return os.ErrInvalid
	}
	return nil
}

func TestFlushSeesFailureAlreadyReportedToAnotherWriter(t *testing.T) {
	from, to := t.TempDir()+"/file", t.TempDir()
	must(t, os.WriteFile(from, []byte("data"), 0600))
	control := &testRun{disk: &local.FS{}, other: &sharedFailure{FS: &local.FS{}}}
	spec := job(api.Move, to, from)
	spec.Dest.FS = "other"
	_, err := Run(t.Context(), control, spec, control, Options{})
	if !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
	_, err = os.Stat(from)
	must(t, err)
}

type failedWrite struct {
	*observedWrites
	fail bool
}

func (d *failedWrite) Put(ctx context.Context, name string, in io.Reader, opts files.PutOptions) error {
	if err := d.observedWrites.Put(ctx, name, in, opts); err != nil {
		return err
	}
	if d.fail && path.Base(name) == "a" {
		return syscall.EIO
	}
	return nil
}

func TestCheckpointPassesFailedWriteAndRetriesIt(t *testing.T) {
	for _, kind := range []api.JobKind{api.Copy, api.Move, api.Unpack} {
		t.Run(string(kind), func(t *testing.T) {
			from, to := t.TempDir(), t.TempDir()
			for _, name := range []string{"a", "b"} {
				must(t, os.WriteFile(from+"/"+name, []byte(name), 0600))
			}
			disk := &failedWrite{observedWrites: &observedWrites{FS: &local.FS{}}, fail: true}
			run := &testRun{disk: &local.FS{}, other: disk}
			spec := job(kind, to, from+"/a", from+"/b")
			if kind == api.Unpack {
				archive := from + "/both.zip"
				_, err := Run(t.Context(), run, job(api.Pack, archive, from+"/a", from+"/b"), run, Options{})
				must(t, err)
				spec = job(kind, to, archive)
			}
			spec.Dest.FS = "other"
			var saved Checkpoint
			opts := Options{Save: func(c Checkpoint) error { saved = c; return nil }}
			_, err := Run(t.Context(), run, spec, run, opts)
			must(t, err)
			if !saved.Complete || !saved.Except["a"] || len(run.errors) != 1 {
				t.Fatal(saved, run.errors)
			}
			_, err = os.Stat(from + "/a")
			must(t, err)
			info, err := os.Stat(to + "/a")
			must(t, err)
			must(t, os.WriteFile(to+"/a", []byte{0}, 0600))
			must(t, os.Chtimes(to+"/a", info.ModTime(), info.ModTime()))

			run.errors, disk.names, disk.fail = nil, nil, false
			opts.Resume, opts.Confirmed = true, saved
			_, err = Run(t.Context(), run, spec, run, opts)
			must(t, err)
			got, err := os.ReadFile(to + "/a")
			must(t, err)
			if string(got) != "a" || !slices.Equal(disk.names, []string{"a"}) || len(run.errors) != 0 || len(saved.Except) != 0 {
				t.Fatal(got, disk.names, run.errors)
			}
		})
	}
}

type heldWrite struct{ *observedWrites }

func (d heldWrite) Put(ctx context.Context, name string, in io.Reader, opts files.PutOptions) error {
	if path.Base(name) == "a" {
		<-ctx.Done()
		return ctx.Err()
	}
	return d.observedWrites.Put(ctx, name, in, opts)
}

func TestRestartKeepsFilesThatOvertookALargeOne(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	stamp := time.Unix(1, 0)
	large := bytes.Repeat([]byte("a"), 64<<10)
	for name, data := range map[string][]byte{from + "/a": large, from + "/b": []byte("b"), from + "/c": []byte("c"), to + "/a": make([]byte, len(large))} {
		must(t, os.WriteFile(name, data, 0600))
		must(t, os.Chtimes(name, stamp, stamp))
	}
	disk := &observedWrites{FS: &local.FS{}}
	run := &testRun{disk: &local.FS{}, other: heldWrite{disk}, answer: api.Answer{Conflicts: api.Overwrite}}
	spec := job(api.Copy, to, from+"/a", from+"/b", from+"/c")
	spec.Dest.FS = "other"
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	var saved Checkpoint
	paused := make(chan struct{}, 1)
	paused <- struct{}{}
	_, err := Run(ctx, run, spec, run, Options{Paused: paused, Save: func(c Checkpoint) error {
		if saved = c; c.Count == 2 {
			stop()
		} else {
			paused <- struct{}{}
		}
		return nil
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}

	run.other, disk.names = disk, nil
	_, err = Run(t.Context(), run, spec, run, Options{Resume: true, Confirmed: saved})
	must(t, err)
	got, err := os.ReadFile(to + "/a")
	must(t, err)
	if !bytes.Equal(got, large) || !slices.Equal(disk.names, []string{"a"}) || len(run.errors) > 0 {
		t.Fatal(saved, disk.names, run.errors)
	}
}

type brokenPlace struct {
	*local.FS
	name string
	err  error
}

func (d *brokenPlace) Stat(ctx context.Context, name string) (files.Details, error) {
	if name == d.name {
		return files.Details{}, d.err
	}
	return d.FS.Stat(ctx, name)
}

func (d *brokenPlace) List(ctx context.Context, name string) ([]files.Entry, error) {
	if name == d.name {
		return nil, d.err
	}
	return d.FS.List(ctx, name)
}

type batchedPlace struct{ *brokenPlace }

func (d batchedPlace) Stats(ctx context.Context, names []string) ([]files.StatResult, error) {
	found := make([]files.StatResult, len(names))
	for i, name := range names {
		found[i].Details, found[i].Err = d.Stat(ctx, name)
	}
	return found, nil
}

type breakAfterPlan struct {
	*testRun
	disk *brokenPlace
	name string
}

func (r breakAfterPlan) Plan(files, bytes int64, c Conflicts) (api.Answer, error) {
	r.disk.name = r.name
	return r.testRun.Plan(files, bytes, c)
}

func TestPositionRemembersWhatOneRunCouldNotCheck(t *testing.T) {
	for _, c := range []struct {
		broken                           string
		batched, later, repeated, absent bool
		err                              error
	}{
		{broken: "/to/tree/album/a"},
		{broken: "/to/tree/album"},
		{broken: "/to/tree/album", later: true},
		{broken: "/from/tree/album/a", batched: true},
		{broken: "/from/tree/album"},
		{broken: "/from/tree/album", repeated: true},
		{broken: "/from/tree/album", absent: true},
		{broken: "/from/tree/album", err: syscall.EACCES},
		{broken: "/from/tree"},
	} {
		for _, kind := range []api.JobKind{api.Copy, api.Move} {
			if c.absent && kind == api.Move {
				continue // It renames the folder without opening it.
			}
			t.Run(fmt.Sprintf("%s %+v", kind, c), func(t *testing.T) {
				dir := t.TempDir()
				from, to := dir+"/from", dir+"/to"
				for name, data := range map[string]string{
					from + "/tree/album/a": "a", to + "/tree/album/a": "\x00", from + "/z": "z", to + "/z": "z",
				} {
					must(t, os.MkdirAll(path.Dir(name), 0700))
					must(t, os.WriteFile(name, []byte(data), 0600))
					must(t, os.Chtimes(name, time.Unix(1, 0), time.Unix(1, 0)))
				}
				if c.absent {
					must(t, os.RemoveAll(to+"/tree"))
				}
				disk := &brokenPlace{FS: &local.FS{}, err: cmp.Or(c.err, error(syscall.EIO))}
				run := &testRun{disk: &local.FS{}, other: disk}
				if c.batched {
					run.other = batchedPlace{disk}
				}
				var control Control = run
				if c.later {
					control = breakAfterPlan{run, disk, dir + c.broken}
				} else {
					disk.name = dir + c.broken
				}
				spec := job(kind, to, from+"/tree", from+"/z")
				spec.Sources[0].FS, spec.Sources[1].FS, spec.Dest.FS = "other", "other", "other"
				opts := Options{Resume: true, Confirmed: Checkpoint{Next: "tree/album/a", Count: 2}, Items: 4}
				if c.repeated {
					run.answer.Conflicts, opts = api.Overwrite, Options{RetryFolders: true}
				}
				var saved Checkpoint
				opts.Save = func(c Checkpoint) error { saved = c; return nil }
				_, err := Run(t.Context(), run, spec, control, opts)
				must(t, err)
				if len(run.errors) != 1 || !errors.Is(run.errors[0], disk.err) || !saved.Complete {
					t.Fatal(run.errors, saved)
				}

				run.errors, disk.name = nil, ""
				_, err = Run(t.Context(), run, spec, run, Options{Resume: true, Confirmed: saved, Save: opts.Save})
				must(t, err)
				got, err := os.ReadFile(to + "/tree/album/a")
				if err != nil || string(got) != "a" || len(run.errors) > 0 {
					t.Fatal(string(got), err, run.errors)
				}
			})
		}
	}
}

func TestNewFolderMovesPositionBack(t *testing.T) {
	from, to := t.TempDir()+"/tree", t.TempDir()
	for _, name := range []string{from + "/a", from + "/new", from + "/old", to + "/tree/a", to + "/tree/old"} {
		must(t, os.MkdirAll(name, 0700))
		must(t, os.WriteFile(name+"/file", []byte("file"), 0600))
		must(t, os.Chtimes(name+"/file", time.Unix(1, 0), time.Unix(1, 0)))
	}
	run := &testRun{disk: &local.FS{}}
	p, err := scan(t.Context(), run, job(api.Move, to, from), run, Options{Resume: true, Confirmed: Checkpoint{Complete: true, Count: 2}})
	must(t, err)
	must(t, p.restoreCheckpoint())
	if got := p.options.Confirmed; got.Next != "tree/new" || got.Count != 1 || got.Complete {
		t.Fatal(got)
	}
}

func TestSyncDropsAPositionWithoutItsItem(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	for _, name := range []string{from + "/a", from + "/b", to + "/a"} {
		must(t, os.WriteFile(name, []byte("data"), 0600))
		must(t, os.Chtimes(name, time.Unix(1, 0), time.Unix(1, 0)))
	}
	disk := &brokenPlace{FS: &local.FS{}, name: to + "/b", err: syscall.EIO}
	run := &testRun{disk: disk.FS, other: disk}
	spec := job(api.Sync, to, from+"/a", from+"/b")
	spec.Base, spec.Dest.FS = &api.Location{Path: from}, "other"
	p, err := scan(t.Context(), run, spec, run, Options{Resume: true, Confirmed: Checkpoint{Next: "b", Count: 1}})
	must(t, err)
	must(t, p.restoreCheckpoint())

	// This run writes everything again, and another power cut can come before its first checkpoint.
	must(t, os.Truncate(to+"/a", 2))
	run.errors, disk.name = nil, ""
	_, err = Run(t.Context(), run, spec, run, Options{Resume: true, Confirmed: p.options.Confirmed})
	must(t, err)
	got, err := os.ReadFile(to + "/a")
	if err != nil || string(got) != "data" || len(run.errors) > 0 {
		t.Fatal(string(got), err, run.errors)
	}
}
