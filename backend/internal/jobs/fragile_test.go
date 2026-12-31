package jobs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

// fragile is a target disk that keeps only what a flush has confirmed.
type fragile struct {
	mu     sync.Mutex
	rng    *rand.Rand
	target string
	unit   time.Duration // It rounds times down.
	used   bool          // Its free blocks hold old data.
	server bool          // It cannot flush, but nothing cuts its power.
	writes int
	fresh  map[string]int
	parts  map[string]int64
	spoil  sync.Mutex // Two failures at once must not mix up the date of a file.
}

func (w *fragile) pick(n int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rng.IntN(n)
}

func (w *fragile) unfinished() map[string]int64 {
	found := make(map[string]int64)
	filepath.WalkDir(w.target, func(name string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(name, ".part") {
			if info, err := d.Info(); err == nil && d.Type().IsRegular() {
				found[name] = info.Size()
			}
		}
		return nil
	})
	return found
}

func (w *fragile) erase(name string, from int64) {
	w.spoil.Lock()
	defer w.spoil.Unlock()
	info, err := os.Stat(name)
	if err != nil {
		return
	}
	block := []byte{0}
	if w.used && w.pick(2) == 0 {
		block = []byte{'x'}
	}
	if f, err := os.OpenFile(name, os.O_WRONLY, 0); err == nil {
		f.WriteAt(bytes.Repeat(block, int(info.Size()-from)), from)
		f.Close()
	}
	os.Chtimes(name, info.ModTime(), info.ModTime())
}

func (w *fragile) cutPower(replaced func(string) bool) {
	for _, name := range slices.Sorted(maps.Keys(w.fresh)) {
		info, err := os.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		switch w.pick(6) {
		case 0, 1:
			w.erase(name, 0)
		case 2:
			os.Truncate(name, int64(w.pick(int(info.Size())+1)))
			os.Chtimes(name, info.ModTime(), info.ModTime())
		case 3:
			if !replaced(name) {
				os.Remove(name)
			}
		}
	}
	for name, size := range w.unfinished() {
		if saved := min(w.parts[name], size); w.pick(2) == 0 {
			os.Truncate(name, saved)
		} else {
			w.erase(name, saved)
		}
	}
	clear(w.fresh)
}

// life is the disk as one run of the backend sees it.
type life struct {
	*local.FS
	*fragile
	remove    string
	ordered   chan struct{}
	left      atomic.Int64
	faults    int // in a thousand operations
	active    sync.RWMutex
	cut, over chan struct{}
}

func (d *life) Resolve(_ context.Context, loc api.Location) (files.FS, error) {
	if d.ordered != nil {
		<-d.ordered
	}
	if loc.Path == d.remove {
		return d.FS, nil
	}
	if d.server {
		return struct{ files.FS }{d}, nil
	}
	return d, nil
}

func (d *life) tick(ctx context.Context) error {
	if d.left.Add(-1) == 0 {
		close(d.cut)
	}
	select {
	case <-d.cut:
		select {
		case <-d.over:
		case <-ctx.Done():
		}
		return context.Canceled
	default:
		return nil
	}
}

func (d *life) broken() bool { return d.pick(1000) < d.faults }

func (d *life) do(ctx context.Context, action func() error) error {
	if err := d.tick(ctx); err != nil {
		return err
	}
	// Put may call Stat while the power cut waits for Put to return.
	if !d.active.TryRLock() {
		return context.Canceled
	}
	defer d.active.RUnlock()
	if d.broken() {
		return syscall.EIO
	}
	return action()
}

func (d *life) Stat(ctx context.Context, name string) (info files.Details, err error) {
	err = d.do(ctx, func() error { info, err = d.FS.Stat(ctx, name); return err })
	return info, err
}

func (d *life) List(ctx context.Context, name string) (found []files.Entry, err error) {
	err = d.do(ctx, func() error { found, err = d.FS.List(ctx, name); return err })
	return found, err
}

func (d *life) Mkdir(ctx context.Context, name string, mode uint32) error {
	return d.do(ctx, func() error { return d.FS.Mkdir(ctx, name, mode) })
}

func (d *life) Symlink(ctx context.Context, target, name string) error {
	return d.do(ctx, func() error { return d.FS.Symlink(ctx, target, name) })
}

func (d *life) Remove(ctx context.Context, name string) error {
	return d.do(ctx, func() error { return d.FS.Remove(ctx, name) })
}

func (d *life) Rename(ctx context.Context, from, to string, replace bool) error {
	return d.do(ctx, func() error {
		if path.Dir(from) != path.Dir(to) {
			return syscall.EXDEV
		}
		return d.FS.Rename(ctx, from, to, replace)
	})
}

type source struct {
	io.ReadCloser
	ctx  context.Context
	disk *life
}

func (s source) Read(p []byte) (int, error) {
	if err := s.disk.tick(s.ctx); err != nil {
		return 0, err
	}
	return s.ReadCloser.Read(p[:min(len(p), 32<<10)])
}

func (d *life) Open(ctx context.Context, name string, offset int64) (in io.ReadCloser, err error) {
	err = d.do(ctx, func() error { in, err = d.FS.Open(ctx, name, offset); return err })
	return source{in, ctx, d}, err
}

func (d *life) Put(ctx context.Context, name string, in io.Reader, opts files.PutOptions) error {
	if opts.Size >= 64<<10 {
		// Small files can overtake it.
		time.Sleep(time.Duration(d.pick(4000)) * time.Microsecond)
	}
	return d.do(ctx, func() error {
		if opts.Part != "" {
			part := fmt.Sprintf("%s/.%s.%s.part", path.Dir(name), path.Base(name), opts.Part)
			d.mu.Lock()
			d.parts[part] = min(d.parts[part], opts.Offset)
			d.mu.Unlock()
		}
		if opts.Modified != nil {
			rounded := time.Unix(0, *opts.Modified).Truncate(d.unit).UnixNano()
			opts.Modified = &rounded
		}
		if err := d.FS.Put(ctx, name, in, opts); err != nil || opts.Sync || d.server {
			return err
		}
		d.mu.Lock()
		d.writes++
		d.fresh[name] = d.writes
		d.mu.Unlock()
		if d.broken() {
			d.erase(name, 0)
			return syscall.EIO
		}
		return nil
	})
}

func (d *life) OpenDisk(context.Context, string) (files.Disk, error) { return flush{d}, nil }

type flush struct{ *life }

func (d flush) Close() error { return nil }
func (d flush) Flush(ctx context.Context) error {
	return d.do(ctx, func() error {
		d.mu.Lock()
		written, parts := maps.Clone(d.fresh), d.unfinished()
		d.mu.Unlock()
		failed := d.broken()
		for name, n := range written {
			d.mu.Lock()
			if d.fresh[name] == n && !failed {
				delete(d.fresh, name)
			}
			d.mu.Unlock()
			if failed {
				d.erase(name, 0)
			}
		}
		if failed {
			return syscall.EIO
		}
		d.mu.Lock()
		maps.Copy(d.parts, parts)
		d.mu.Unlock()
		return nil
	})
}

// watch plays the user until the job ends or the power goes. A pause saves the position at once.
func (d *life) watch(t *testing.T, m *Manager, id string, answer api.Answer) api.Job {
	for until := time.Now().Add(time.Minute); time.Now().Before(until); time.Sleep(time.Duration(d.pick(1500)) * time.Microsecond) {
		job, err := m.Get("", id)
		check(t, err)
		for _, p := range []api.Progress{job.Files, job.Bytes} {
			if p.Done < 0 || p.Done > p.Total {
				t.Error("impossible progress:", job.State, job.Files, job.Bytes)
			}
		}
		select {
		case <-d.cut:
			job.Finished = 0
			return job
		default:
		}
		switch {
		case job.State == api.Asking:
			m.Action("", id, "answer", answer)
		case job.State == api.Failed:
			m.Action("", id, "retry", api.Answer{})
		case job.Finished != 0:
			return job
		case d.pick(3) == 0 && m.Action("", id, "pause", api.Answer{}) == nil:
			time.Sleep(time.Duration(d.pick(3000)) * time.Microsecond)
			m.Action("", id, "resume", api.Answer{})
		}
	}
	t.Fatal("the job hangs")
	return api.Job{}
}
