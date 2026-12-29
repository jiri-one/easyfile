package operations

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type flushDisk struct {
	files.FS
	calls int
	flush func() error
}

func (d *flushDisk) OpenDisk(context.Context, string) (files.Disk, error) { return d, nil }
func (d *flushDisk) Close() error                                         { return nil }
func (d *flushDisk) Flush(context.Context) error {
	d.calls++
	return d.flush()
}

func (d *flushDisk) Partial(context.Context, string, string) (int64, error) {
	return 0, os.ErrInvalid
}

func (d *flushDisk) Put(ctx context.Context, p string, r io.Reader, opts files.PutOptions) error {
	if packed := opts.Size < 0; opts.Part != "" || opts.Sync != packed {
		return os.ErrInvalid
	}
	return d.FS.Put(ctx, p, r, opts)
}

func TestFlushOnceBeforeRemovingOriginals(t *testing.T) {
	for _, kind := range []api.JobKind{api.Move, api.Copy} {
		for _, failed := range []bool{false, true} {
			from, to := t.TempDir(), t.TempDir()
			disk := &flushDisk{FS: &local.FS{}}
			control := &testRun{disk: &local.FS{}, other: disk, answer: api.Answer{Conflicts: api.Overwrite}}
			spec := job(kind, to, from+"/a", from+"/b")
			spec.Dest.FS = "other"
			for _, name := range []string{"a", "b"} {
				must(t, os.WriteFile(from+"/"+name, []byte(name), 0600))
				if kind == api.Copy {
					must(t, os.WriteFile(to+"/"+name, nil, 0600))
				}
			}
			disk.flush = func() error {
				for _, name := range []string{"a", "b"} {
					for _, dir := range []string{from, to} {
						data, err := os.ReadFile(dir + "/" + name)
						must(t, err)
						if string(data) != name {
							t.Fatal("flushed before writing all files")
						}
					}
				}
				if failed {
					return syscall.EIO
				}
				return nil
			}
			_, err := Run(t.Context(), control, spec, control, Options{})
			if (err != nil) != failed || disk.calls != 1 || len(control.errors) > 0 {
				t.Fatal(kind, err, disk.calls, control.errors)
			}
			for _, name := range []string{"a", "b"} {
				_, err := os.Stat(from + "/" + name)
				if os.IsNotExist(err) != (kind == api.Move && !failed) {
					t.Fatal(kind, failed, err)
				}
			}
		}
	}
}

func TestDisappearingCopyKeepsOriginal(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	for _, name := range []string{"a", "b"} {
		must(t, os.WriteFile(from+"/"+name, []byte(name), 0600))
	}
	disk := &flushDisk{FS: &local.FS{}, flush: func() error { return os.Remove(to + "/a") }}
	run := &testRun{disk: &local.FS{}, other: disk}
	spec := job(api.Move, to, from+"/a", from+"/b")
	spec.Dest.FS = "other"
	_, err := Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	if len(run.errors) != 1 {
		t.Fatal(run.errors)
	}
	for _, file := range []string{from + "/a", to + "/b"} {
		_, err = os.Stat(file)
		must(t, err)
	}
	if _, err := os.Stat(from + "/b"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestMoveKeepsSourceWhenDestinationIsReplacedBeforeFlush(t *testing.T) {
	from, to := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(from+"/a", []byte("original"), 0600))
	disk := &flushDisk{FS: &local.FS{}, flush: func() error {
		return os.WriteFile(to+"/a", []byte("new data"), 0600)
	}}
	run := &testRun{disk: &local.FS{}, other: disk}
	spec := job(api.Move, to, from+"/a")
	spec.Dest.FS = "other"
	_, err := Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	body, err := os.ReadFile(from + "/a")
	must(t, err)
	if len(run.errors) != 1 || string(body) != "original" {
		t.Fatal(run.errors)
	}
}

func TestArchivesWaitForFlush(t *testing.T) {
	src, archive, to := t.TempDir()+"/item", t.TempDir()+"/bundle.zip", t.TempDir()
	must(t, os.WriteFile(src, []byte("data"), 0600))
	d := &flushDisk{FS: &local.FS{}, flush: func() error { return syscall.EIO }}
	run := &testRun{disk: &local.FS{}, other: d}
	for _, spec := range []api.JobSpec{job(api.Pack, archive, src), job(api.Unpack, to, archive)} {
		spec.Dest.FS = "other"
		_, err := Run(t.Context(), run, spec, run, Options{})
		if !errors.Is(err, syscall.EIO) {
			t.Fatal(spec.Kind, err)
		}
	}
	if d.calls != 2 {
		t.Fatal(d.calls)
	}
}

func TestMoveAcceptsDelayedRemovalOnlyAfterCheckingTheCopy(t *testing.T) {
	for _, loseTarget := range []bool{false, true} {
		from, to := t.TempDir()+"/sample", t.TempDir()
		must(t, os.WriteFile(from, []byte("data"), 0600))
		disk := &flushDisk{FS: &local.FS{}, flush: func() error {
			if err := os.Remove(from); err != nil {
				return err
			}
			if loseTarget {
				return os.Remove(to + "/sample")
			}
			return nil
		}}
		run := &testRun{disk: &local.FS{}, other: disk}
		spec := job(api.Move, to, from)
		spec.Dest.FS = "other"
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		if loseTarget {
			if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.NotFound {
				t.Fatal(run.errors)
			}
		} else if len(run.errors) != 0 {
			t.Fatal(run.errors)
		}
	}
}

type pendingFlush struct {
	*local.FS
	started          chan struct{}
	active, observed bool
}

func (d *pendingFlush) OpenDisk(context.Context, string) (files.Disk, error) { return d, nil }
func (d *pendingFlush) Close() error                                         { return nil }

func (d *pendingFlush) Flush(ctx context.Context) error {
	select {
	case <-d.started:
		return nil
	default:
		close(d.started)
		<-ctx.Done()
		d.observed = d.active
		return ctx.Err()
	}
}

func TestFlushingWhileWaitingForCheckpoint(t *testing.T) {
	from := t.TempDir() + "/data"
	must(t, os.WriteFile(from, []byte("data"), 0600))
	disk := &pendingFlush{FS: &local.FS{}, started: make(chan struct{})}
	run := watchedRun{&testRun{disk: disk.FS, other: disk}, func() { <-disk.started }}
	spec := job(api.Copy, t.TempDir(), from)
	spec.Dest.FS = "other"
	paused := make(chan struct{}, 1)
	paused <- struct{}{}
	_, err := Run(t.Context(), run, spec, run, Options{Paused: paused, Save: func(Checkpoint) error { return nil },
		Flushing: func(active bool) { disk.active = active }})
	must(t, err)
	if !disk.observed || disk.active {
		t.Fatal(disk.observed, disk.active)
	}
}
