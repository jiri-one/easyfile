package operations

import (
	"context"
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

func (d *flushDisk) Sync(context.Context, string) error {
	d.calls++
	return d.flush()
}

func (d *flushDisk) Partial(context.Context, string, string) (int64, error) {
	return 0, os.ErrInvalid
}

func (d *flushDisk) Put(ctx context.Context, p string, r io.Reader, opts files.PutOptions) error {
	if opts.Part != "" || opts.Sync {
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
