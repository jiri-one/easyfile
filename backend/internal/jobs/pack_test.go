package jobs

import (
	"archive/zip"
	"context"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type packDisk struct {
	files.FS
	broken    atomic.Bool
	reconnect atomic.Bool
}

func (d *packDisk) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

func (d *packDisk) Open(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	if strings.HasSuffix(name, "/first") && d.reconnect.Swap(false) {
		return nil, &files.Error{Code: files.Offline}
	}
	if strings.HasSuffix(name, "/first") && d.broken.Load() {
		return nil, &files.Error{Code: files.Denied, Path: name}
	}
	if strings.HasSuffix(name, "/middle") && d.broken.Load() {
		return io.NopCloser(iotest.ErrReader(syscall.EIO)), nil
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
