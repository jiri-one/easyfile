package operations

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type interrupted struct {
	files.FS
	offsets []int64
}

func (f *interrupted) Open(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	f.offsets = append(f.offsets, offset)
	in, err := f.FS.Open(ctx, name, offset)
	if err == nil && len(f.offsets) == 1 {
		return &cut{ReadCloser: in}, nil
	}
	return in, err
}

type cut struct {
	io.ReadCloser
	read bool
}

func (c *cut) Read(buf []byte) (int, error) {
	if c.read {
		return 0, &files.Error{Code: files.Offline}
	}
	c.read = true
	return c.ReadCloser.Read(buf[:min(len(buf), 1234)])
}

type reconnect struct{ *testRun }

func (r reconnect) Wait(err error, d time.Duration) error { return nil }

func TestResumeAfterConnectionBreaks(t *testing.T) {
	src, dst := t.TempDir()+"/data", t.TempDir()
	body := bytes.Repeat([]byte("abcd"), 1<<18)
	must(t, os.WriteFile(src, body, 0600))
	remote := &interrupted{FS: &local.FS{}}
	control := reconnect{&testRun{disk: &local.FS{}, other: remote}}
	spec := job(api.Copy, dst, src)
	spec.Sources[0].FS = "other"
	_, err := Run(t.Context(), control, spec, control, Options{})
	must(t, err)
	if len(control.errors) > 0 {
		t.Fatal(control.errors)
	}
	if len(remote.offsets) != 2 || remote.offsets[1] != 1234 {
		t.Fatal(remote.offsets)
	}
	data, err := os.ReadFile(dst + "/data")
	must(t, err)
	if !bytes.Equal(data, body) {
		t.Fatal("resumed data differs")
	}
}

type fullDisk struct{ files.FS }

func (f fullDisk) Space(context.Context, string) (files.Space, error) {
	return files.Space{Free: 1, Total: 1024}, nil
}
func TestSpaceBeforeFirstWrite(t *testing.T) {
	src, dst := t.TempDir()+"/file", t.TempDir()
	must(t, os.WriteFile(src, []byte("big"), 0600))
	run := &testRun{disk: &local.FS{}, other: fullDisk{&local.FS{}}}
	spec := job(api.Move, dst, src)
	spec.Dest.FS = "other"
	if _, err := Run(t.Context(), run, spec, run, Options{}); files.CodeOf(err) != files.NoSpace {
		t.Fatal(err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestRestartWhenDestinationCannotSetTime(t *testing.T) {
	src, dst := t.TempDir()+"/file", t.TempDir()
	must(t, os.WriteFile(src, []byte("same"), 0600))
	must(t, os.WriteFile(dst+"/file", []byte("same"), 0600))
	disk := &local.FS{}
	stamp := int64(123)
	must(t, disk.SetAttributes(t.Context(), src, files.Attributes{Modified: &stamp}))
	run := &testRun{disk: disk}
	spec := job(api.Copy, dst, src)
	_, err := Run(t.Context(), run, spec, run, Options{Resume: true})
	must(t, err)
	must(t, os.WriteFile(dst+"/file", []byte("else"), 0600))
	_, err = Run(t.Context(), run, spec, run, Options{Resume: true})
	must(t, err)
	if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Exists {
		t.Fatal(run.errors)
	}
}

func TestResumeMoveWithPendingOverwriteAndSameTime(t *testing.T) {
	src, dst := t.TempDir()+"/a", t.TempDir()
	for file, body := range map[string]string{src: "new", dst + "/a": "old"} {
		must(t, os.WriteFile(file, []byte(body), 0600))
		must(t, os.Chtimes(file, time.Unix(1, 0), time.Unix(1, 0)))
	}
	run := &testRun{disk: &local.FS{}}
	d, err := run.disk.Stat(t.Context(), dst+"/a")
	must(t, err)
	run.answer = api.Answer{Conflicts: api.Overwrite}
	opts := Options{Resume: true, Approved: map[string]Approval{"a": {Identity: d.Identity()}}, Answer: run.answer}
	_, err = Run(t.Context(), run, job(api.Move, dst, src), run, opts)
	must(t, err)
	if len(run.errors) > 0 {
		t.Fatal(run.errors)
	}
	data, err := os.ReadFile(dst + "/a")
	must(t, err)
	if string(data) != "new" {
		t.Fatal(string(data))
	}
}

type nearlyFull struct{ files.FS }

func (d nearlyFull) Space(context.Context, string) (files.Space, error) {
	return files.Space{Free: (1 << 20) - 1234, Total: 1 << 20}, nil
}

func TestResumeCountsOnlyRemainingSpace(t *testing.T) {
	src, dst := t.TempDir()+"/data", t.TempDir()
	body := bytes.Repeat([]byte("abcd"), 1<<18)
	must(t, os.WriteFile(src, body, 0600))
	run := &testRun{disk: &local.FS{}, other: nearlyFull{&local.FS{}}}
	spec := job(api.Copy, dst, src)
	spec.Dest.FS = "other"
	opts := Options{JobID: "partial", Resume: true}
	p, err := scan(t.Context(), run, spec, run, opts)
	must(t, err)
	put := files.PutOptions{Size: 1 << 20, Part: p.partID(p.items[0])}
	err = run.other.Put(t.Context(), dst+"/data", bytes.NewReader(body[:1234]), put)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	_, err = Run(t.Context(), run, spec, run, opts)
	must(t, err)
	got, err := os.ReadFile(dst + "/data")
	must(t, err)
	if !bytes.Equal(got, body) || run.moved.Load() != 1<<20-1234 {
		t.Fatal("resumed contents differ", run.moved.Load())
	}
}

func TestResumeDropsOlderPartBeforeCheckingSpace(t *testing.T) {
	src, dst := t.TempDir()+"/data", t.TempDir()
	body := bytes.Repeat([]byte("abcd"), 1<<18)
	must(t, os.WriteFile(src, body, 0600))
	run := &testRun{disk: &local.FS{}}
	spec := job(api.Copy, dst, src)
	opts := Options{JobID: "older-part", Resume: true}
	p, err := scan(t.Context(), run, spec, run, opts)
	must(t, err)
	part := p.partID(p.items[0])
	put := files.PutOptions{Size: int64(len(body)), Part: part}
	err = run.disk.Put(t.Context(), dst+"/data", bytes.NewReader(body[:1234]), put)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	stamp := time.Unix(0, p.items[0].entry.Modified)
	must(t, os.Rename(src, src+".old"))
	body[0] = 'z'
	must(t, os.WriteFile(src, body, 0600))
	must(t, os.Chtimes(src, stamp, stamp))
	opts.Confirmed = Checkpoint{Next: "data", Parts: map[string]int64{part: 1234}}
	p, err = scan(t.Context(), run, spec, run, opts)
	must(t, err)
	must(t, p.restoreCheckpoint())
	n, err := run.disk.Partial(t.Context(), dst+"/data", part)
	must(t, err)
	if n != 0 || len(p.options.Confirmed.Parts) != 0 {
		t.Fatal(n, p.options.Confirmed.Parts)
	}
}

type lostReply struct{ files.FS }

func (d lostReply) Put(ctx context.Context, name string, r io.Reader, opts files.PutOptions) error {
	if err := d.FS.Put(ctx, name, r, opts); err != nil {
		return err
	}
	return &files.Error{Code: files.Offline}
}
func (d lostReply) Mkdir(ctx context.Context, name string, mode uint32) error {
	if err := d.FS.Mkdir(ctx, name, mode); err != nil {
		return err
	}
	return &files.Error{Code: files.Offline}
}

func (lostReply) Open(context.Context, string, int64) (io.ReadCloser, error) {
	return nil, &files.Error{Code: files.Denied}
}

type roundingDisk struct {
	*local.FS
	unit          time.Duration
	reads, writes int
	lost          bool
}

func (d *roundingDisk) Open(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	d.reads++
	return d.FS.Open(ctx, name, offset)
}

func (d *roundingDisk) Put(ctx context.Context, name string, r io.Reader, opts files.PutOptions) error {
	d.writes++
	stamp := time.Unix(0, *opts.Modified).Truncate(d.unit).UnixNano()
	opts.Modified = &stamp
	if err := d.FS.Put(ctx, name, r, opts); err != nil || !d.lost {
		return err
	}
	return &files.Error{Code: files.Offline}
}

func TestRecogniseCopiesOnDisksThatRoundTimes(t *testing.T) {
	for _, unit := range []time.Duration{100, time.Microsecond, 10 * time.Millisecond, time.Second, 2 * time.Second} {
		src, dst := t.TempDir()+"/file", t.TempDir()
		must(t, os.WriteFile(src, []byte("file"), 0600))
		stamp := time.Unix(1_700_000_001, 123_456_789)
		must(t, os.Chtimes(src, stamp, stamp))
		disk := &roundingDisk{FS: &local.FS{}, unit: unit, lost: true}
		run := reconnect{&testRun{disk: &local.FS{}, other: disk, answer: api.Answer{Conflicts: api.Newer}}}
		spec := job(api.Copy, dst, src)
		spec.Dest.FS = "other"
		for _, opts := range []Options{{}, {Resume: true, Confirmed: Checkpoint{Complete: true, Count: 1}}, {}} {
			_, err := Run(t.Context(), run, spec, run, opts)
			if err != nil || len(run.errors) > 0 || disk.reads != 0 || disk.writes != 1 {
				t.Fatal(unit, opts.Resume, err, run.errors, disk.reads, disk.writes)
			}
		}
		must(t, os.WriteFile(src, []byte("longer"), 0600))
		must(t, os.Chtimes(src, stamp, stamp))
		_, err := Run(t.Context(), run, spec, run, Options{})
		must(t, err)
		if got, err := os.ReadFile(dst + "/file"); err != nil || string(got) != "longer" {
			t.Fatal(unit, string(got), err)
		}
	}
}

func TestMoveDoesNotTrustRoundedTime(t *testing.T) {
	for i, rule := range []api.Resolution{api.Ask, api.Skip, api.Rename, api.Newer, api.Rename, api.Newer} {
		src, dst := t.TempDir()+"/file", t.TempDir()
		must(t, os.WriteFile(src, []byte("new"), 0600))
		must(t, os.WriteFile(dst+"/file", []byte("old")[i/4:], 0600))
		must(t, os.Chtimes(src, time.Unix(3, 0), time.Unix(3, 0)))
		must(t, os.Chtimes(dst+"/file", time.Unix(2, 0), time.Unix(2, 0)))
		run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: rule}}
		spec := job(api.Move, dst, src)
		spec.Conflicts = rule
		opts := Options{Resume: true, Answer: run.answer, Confirmed: Checkpoint{Complete: true}}
		if rule == api.Newer {
			opts.Approved = map[string]Approval{"file": {Identity: "replaced by this job", Newer: true}}
		}
		_, err := Run(t.Context(), run, spec, run, opts)
		must(t, err)
		got, err := os.ReadFile(src)
		left, _ := os.ReadDir(dst)
		if string(got) != "new" || len(left) != 1 || len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Exists {
			t.Error(rule, string(got), err, left, run.errors)
		}
	}
}

func TestResumeWithoutReadingTheDestination(t *testing.T) {
	for _, restart := range []bool{false, true} {
		src, dst := t.TempDir()+"/dir", t.TempDir()
		must(t, os.Mkdir(src, 0700))
		must(t, os.WriteFile(src+"/file", []byte("file"), 0600))
		if restart {
			must(t, os.Mkdir(dst+"/dir", 0700))
			must(t, os.WriteFile(dst+"/dir/file", []byte("file"), 0600))
			stamp := time.Unix(1, 0)
			for _, file := range []string{src + "/file", dst + "/dir/file"} {
				must(t, os.Chtimes(file, stamp, stamp))
			}
		}
		run := reconnect{&testRun{disk: &local.FS{}, other: lostReply{&local.FS{}}}}
		spec := job(api.Move, dst, src)
		spec.Dest.FS = "other"
		_, err := Run(t.Context(), run, spec, run, Options{Resume: restart})
		must(t, err)
		b, err := os.ReadFile(dst + "/dir/file")
		if err != nil || string(b) != "file" || len(run.errors) != 0 {
			t.Fatal(err, run.errors)
		}
		if _, err := os.Stat(src); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestSourceReadErrorHasAFileCode(t *testing.T) {
	r := checkedReader{name: "source", source: iotest.ErrReader(syscall.EIO), remaining: 1, advance: func(int64) error { return nil }}
	_, err := r.Read(make([]byte, 1))
	if e, ok := errors.AsType[*files.Error](err); !ok || e.Path != "source" || e.Code != files.Internal {
		t.Fatal(err)
	}
}

type missingReply struct {
	files.FS
	missed bool
}

func (d *missingReply) Stat(ctx context.Context, name string) (files.Details, error) {
	if !d.missed && path.Base(name) == "a (2)" {
		d.missed = true
		return files.Details{}, &files.Error{Code: files.Offline}
	}
	return d.FS.Stat(ctx, name)
}

func TestKeepBothAfterReconnect(t *testing.T) {
	src, dst := t.TempDir()+"/a", t.TempDir()
	must(t, os.WriteFile(src, []byte("new"), 0600))
	must(t, os.WriteFile(dst+"/a", nil, 0600))
	d := &missingReply{FS: &local.FS{}}
	run := reconnect{&testRun{disk: &local.FS{}, other: d, answer: api.Answer{Conflicts: api.Rename}}}
	spec := job(api.Copy, dst, src)
	spec.Dest.FS = "other"
	_, err := Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	b, err := os.ReadFile(dst + "/a (2)")
	if err != nil || !d.missed || string(b) != "new" {
		t.Fatal(err, run.errors)
	}
}

type stopAtWait struct {
	*testRun
	cancel context.CancelCauseFunc
	reason error
}

func (r stopAtWait) Wait(error, time.Duration) error {
	r.cancel(r.reason)
	return context.Canceled
}

func TestCancelDropsPartButStopKeepsIt(t *testing.T) {
	for _, reason := range []error{context.Canceled, ErrStopping} {
		src, dst := t.TempDir()+"/data", t.TempDir()
		must(t, os.WriteFile(src, make([]byte, 1<<20), 0600))
		ctx, cancel := context.WithCancelCause(t.Context())
		run := stopAtWait{&testRun{disk: &local.FS{}, other: &interrupted{FS: &local.FS{}}}, cancel, reason}
		spec := job(api.Copy, dst, src)
		spec.Sources[0].FS = "other"
		_, err := Run(ctx, run, spec, run, Options{})
		if !errors.Is(err, reason) {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(dst)
		must(t, err)
		if (len(entries) == 1) != (reason == ErrStopping) {
			t.Fatal(reason, entries)
		}
	}
}

func TestStopSeenBeforeItsContextKeepsPart(t *testing.T) {
	src, dst := t.TempDir()+"/data", t.TempDir()
	must(t, os.WriteFile(src, make([]byte, 1<<20), 0600))
	run := stopAtWait{&testRun{disk: &local.FS{}, other: &interrupted{FS: &local.FS{}}}, func(error) {}, nil}
	spec := job(api.Copy, dst, src)
	spec.Sources[0].FS = "other"
	Run(t.Context(), run, spec, run, Options{})
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestRestartReclaimsOnlyItsOwnSmallReplacement(t *testing.T) {
	src, dst := t.TempDir()+"/data", t.TempDir()
	must(t, os.WriteFile(src, []byte("new"), 0600))
	must(t, os.WriteFile(dst+"/data", []byte("old"), 0600))
	run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
	spec := job(api.Copy, dst, src)
	spec.Conflicts = api.Overwrite
	opts := Options{JobID: "one"}
	p, err := scan(t.Context(), run, spec, run, opts)
	must(t, err)
	for _, part := range []string{p.stage(p.items[0].target()), "another"} {
		err := run.disk.Put(t.Context(), dst+"/data", bytes.NewBufferString("n"), files.PutOptions{Part: part, Size: 3, Replace: true})
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatal(err)
		}
	}
	opts.Resume, opts.Approved, opts.Answer = true, p.conflicts.Targets, run.answer
	_, err = Run(t.Context(), run, spec, run, opts)
	must(t, err)
	b, err := os.ReadFile(dst + "/data")
	must(t, err)
	entries, err := os.ReadDir(dst)
	must(t, err)
	if string(b) != "new" || len(entries) != 2 || entries[0].Name() != ".data.another.part" {
		t.Fatal(string(b), entries, run.errors)
	}
}

func TestRestartReclaimsOnlyItsOwnLink(t *testing.T) {
	from, to := t.TempDir()+"/link", t.TempDir()
	must(t, os.Symlink("new", from))
	target := to + "/link"
	must(t, os.Symlink("old", target))
	run := &testRun{disk: &local.FS{}, answer: api.Answer{Conflicts: api.Overwrite}}
	spec := job(api.Copy, to, from)
	opts := Options{JobID: "one"}
	p, err := scan(t.Context(), run, spec, run, opts)
	must(t, err)
	tmp := to + "/.link." + p.stage(target) + ".part"
	must(t, os.Symlink("new", tmp))
	opts.Resume, opts.Approved, opts.Answer = true, p.conflicts.Targets, run.answer
	_, err = Run(t.Context(), run, spec, run, opts)
	must(t, err)
	if got, err := os.Readlink(target); err != nil || got != "new" || len(run.errors) != 0 {
		t.Fatal(got, err, run.errors)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatal("stale link after restart", err)
	}
	must(t, os.Symlink("new", tmp))
	CleanParts(t.Context(), run.disk, spec, "another", nil)
	if _, err := os.Lstat(tmp); err != nil {
		t.Fatal(err)
	}
	CleanParts(t.Context(), run.disk, spec, opts.JobID, nil)
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatal("stale link after cleanup", err)
	}
}
