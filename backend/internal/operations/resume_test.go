package operations

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"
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

func TestResumeMoveWithDifferentContentsAndSameTime(t *testing.T) {
	src, dst := t.TempDir()+"/a", t.TempDir()
	for file, body := range map[string]string{src: "new", dst + "/a": "old"} {
		must(t, os.WriteFile(file, []byte(body), 0600))
		must(t, os.Chtimes(file, time.Unix(1, 0), time.Unix(1, 0)))
	}
	run := &testRun{disk: &local.FS{}}
	_, err := Run(t.Context(), run, job(api.Move, dst, src), run, Options{Resume: true})
	must(t, err)
	if len(run.errors) != 1 || files.CodeOf(run.errors[0]) != files.Exists {
		t.Fatal(run.errors)
	}
	data, err := os.ReadFile(src)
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
	if !bytes.Equal(got, body) {
		t.Fatal("resumed contents differ")
	}
}
