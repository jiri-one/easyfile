package jobs

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type packDisk struct {
	files.FS
	broken    atomic.Bool
	reconnect atomic.Bool
	opened    atomic.Int32
}

func (d *packDisk) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d *packDisk) Open(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	if strings.HasSuffix(name, "/start") {
		d.opened.Add(1)
	}
	if strings.HasSuffix(name, "/first") && d.reconnect.Swap(false) {
		return nil, &files.Error{Code: files.Offline}
	}
	if strings.HasSuffix(name, "/first") && d.broken.Load() {
		return nil, &files.Error{Code: files.Denied, Path: name}
	}
	if strings.HasSuffix(name, "/middle") && d.broken.Load() {
		return io.NopCloser(iotest.ErrReader(syscall.EIO)), nil
	}
	if strings.Contains(name, "/bad-") {
		return io.NopCloser(io.MultiReader(strings.NewReader(strings.Repeat("x", 128<<10)), iotest.ErrReader(syscall.EIO))), nil
	}
	return d.FS.Open(ctx, name, offset)
}

func TestRetryPackAfterReadError(t *testing.T) {
	for _, changed := range []bool{false, true} {
		dir, state := t.TempDir(), t.TempDir()
		dest := dir + "/backup.zip"
		spec := api.JobSpec{Kind: api.Pack, Dest: &api.Location{Path: dest}, Conflicts: api.Overwrite}
		for _, name := range []string{"first", "middle", "last"} {
			check(t, os.WriteFile(dir+"/"+name, []byte(name), 0600))
			spec.Sources = append(spec.Sources, api.Location{Path: dir + "/" + name})
		}
		disk := &packDisk{FS: &local.FS{}}
		disk.broken.Store(true)
		disk.reconnect.Store(!changed)
		m, err := New(state, disk, nil)
		check(t, err)
		j, err := m.Start("", spec)
		check(t, err)
		done := wait(t, m, j.ID, api.Done)
		if done.ErrorCount != 2 || done.Errors[1].Path != dir+"/middle" {
			t.Fatal(done)
		}
		z, err := zip.OpenReader(dest)
		check(t, err)
		if len(z.File) != 1 || z.File[0].Name != "last" {
			t.Fatal(z.File)
		}
		check(t, z.Close())
		m.Close()
		m = manager(t, state)
		if changed {
			check(t, os.WriteFile(dest, []byte("edited"), 0600))
		}
		check(t, m.Action("", j.ID, "retry", api.Answer{}))
		if changed {
			wait(t, m, j.ID, api.Asking)
			b, err := os.ReadFile(dest)
			if err != nil || string(b) != "edited" {
				t.Fatal(string(b), err)
			}
			check(t, m.Action("", j.ID, "answer", api.Answer{Conflicts: api.Overwrite}))
		}
		done = wait(t, m, j.ID, api.Done)
		z, err = zip.OpenReader(dest)
		check(t, err)
		if done.ErrorCount != 0 || len(z.File) != 3 || z.File[1].Name != "middle" {
			t.Fatal(done, z.File)
		}
		check(t, z.Close())
	}
}

func TestPackReadsGoodFilesAtMostTwice(t *testing.T) {
	dir := t.TempDir()
	spec := api.JobSpec{Kind: api.Pack, Dest: &api.Location{Path: dir + "/archive.zip"}}
	for _, name := range []string{"start", "bad-1", "bad-2", "bad-3", "end"} {
		check(t, os.WriteFile(dir+"/"+name, make([]byte, 192<<10), 0600))
		spec.Sources = append(spec.Sources, api.Location{Path: dir + "/" + name})
	}
	disk := &packDisk{FS: &local.FS{}}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	j, err := m.Start("", spec)
	check(t, err)
	done := wait(t, m, j.ID, api.Done)
	if done.ErrorCount != 3 || done.Bytes.Done != done.Bytes.Total || done.Files.Done != done.Files.Total {
		t.Fatal(done)
	}
	z, err := zip.OpenReader(spec.Dest.Path)
	check(t, err)
	defer z.Close()
	if len(z.File) != 2 || z.File[0].Name != "start" || z.File[1].Name != "end" {
		t.Fatal(z.File)
	}
	if disk.opened.Load() != 2 {
		t.Fatalf("first file opened %d times", disk.opened.Load())
	}
}

type slowSync struct {
	*testDisk
	release chan struct{}
}

func (d slowSync) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }
func (d slowSync) Put(ctx context.Context, name string, r io.Reader, opts files.PutOptions) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	<-d.release
	return d.FS.Put(ctx, name, bytes.NewReader(data), opts)
}

func TestArchiveShowsThatItsDiskStillWrites(t *testing.T) {
	dir := t.TempDir()
	check(t, os.WriteFile(dir+"/letter", []byte("letter"), 0600))
	disk := slowSync{&testDisk{FS: &local.FS{}, flush: func() error { return nil }}, make(chan struct{})}
	m, err := New(t.TempDir(), disk, nil)
	check(t, err)
	defer m.Close()
	j, err := m.Start("", api.JobSpec{Kind: api.Pack, Sources: []api.Location{{Path: dir + "/letter"}}, Dest: &api.Location{Path: dir + "/letter.zip"}})
	check(t, err)
	for until := time.Now().Add(5 * time.Second); !j.Flushing; j, err = m.Get("", j.ID) {
		if err != nil || time.Now().After(until) {
			t.Fatal(j, err)
		}
	}
	close(disk.release)
	if done := wait(t, m, j.ID, api.Done); done.Flushing || done.ErrorCount != 0 {
		t.Fatal(done)
	}
}

func TestRestartDuringLastFlushOfAnArchive(t *testing.T) {
	dir, state := t.TempDir(), t.TempDir()
	check(t, os.WriteFile(dir+"/letter", []byte("letter"), 0600))
	entered, release := make(chan struct{}), make(chan struct{})
	enter := sync.OnceFunc(func() { close(entered) })
	disk := &testDisk{FS: &local.FS{}, flush: func() error { enter(); <-release; return nil }}
	m, err := New(state, disk, nil)
	check(t, err)
	j, err := m.Start("", api.JobSpec{Kind: api.Pack, Sources: []api.Location{{Path: dir + "/letter"}}, Dest: &api.Location{FS: "usb", Path: dir + "/letter.zip"}})
	check(t, err)
	<-entered
	m.Close()
	close(release)

	m = manager(t, state)
	m.Restart()
	if done := wait(t, m, j.ID, api.Done); done.ErrorCount != 0 {
		t.Fatal(done)
	}
	z, err := zip.OpenReader(dir + "/letter.zip")
	check(t, err)
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != "letter" {
		t.Fatal(z.File)
	}
}

func TestSkippedArchive(t *testing.T) {
	dir := t.TempDir()
	m := manager(t, t.TempDir())
	check(t, os.WriteFile(dir+"/data", []byte("new"), 0600))
	check(t, os.WriteFile(dir+"/out.zip", []byte("old"), 0600))
	job, err := m.Start("", api.JobSpec{Kind: api.Pack, Sources: []api.Location{{Path: dir + "/data"}},
		Dest: &api.Location{Path: dir + "/out.zip"}, Conflicts: api.Skip})
	check(t, err)
	if done := wait(t, m, job.ID, api.Done); !done.Skipped || done.ErrorCount != 0 || read(dir+"/out.zip") != "old" {
		t.Fatal(done)
	}
	job, err = m.Start("", api.JobSpec{Kind: api.Pack, Sources: []api.Location{{Path: dir + "/data"}, {Path: dir + "/late"}},
		Dest: &api.Location{Path: dir + "/out.zip"}})
	check(t, err)
	for _, choice := range []api.Resolution{api.Skip, api.Overwrite} {
		wait(t, m, job.ID, api.Asking)
		check(t, m.Action("", job.ID, "answer", api.Answer{Conflicts: choice}))
		if done := wait(t, m, job.ID, api.Done); done.Skipped != (choice == api.Skip) {
			t.Fatal(done)
		}
		if choice == api.Skip {
			check(t, os.WriteFile(dir+"/late", nil, 0600))
			check(t, m.Action("", job.ID, "retry", api.Answer{}))
		}
	}
}
