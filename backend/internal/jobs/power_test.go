package jobs

import (
	"archive/zip"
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
	"strconv"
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
	coarse bool // FAT keeps even seconds.
	writes int
	fresh  map[string]int
	parts  map[string]int64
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

func erase(name string, from int64) {
	info, err := os.Stat(name)
	if err != nil {
		return
	}
	if f, err := os.OpenFile(name, os.O_WRONLY, 0); err == nil {
		f.WriteAt(make([]byte, info.Size()-from), from)
		f.Close()
	}
	os.Chtimes(name, info.ModTime(), info.ModTime())
}

func (w *fragile) cutPower(replaced map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(w.fresh)) {
		info, err := os.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		switch _, old := replaced[name]; w.rng.IntN(6) {
		case 0, 1:
			erase(name, 0)
		case 2:
			os.Truncate(name, w.rng.Int64N(info.Size()+1))
			os.Chtimes(name, info.ModTime(), info.ModTime())
		case 3:
			if !old {
				os.Remove(name)
			}
		}
	}
	for name, size := range w.unfinished() {
		if saved := min(w.parts[name], size); w.rng.IntN(2) == 0 {
			os.Truncate(name, saved)
		} else {
			erase(name, saved)
		}
	}
	clear(w.fresh)
}

// life is the disk as one run of the backend sees it.
type life struct {
	*local.FS
	*fragile
	left      atomic.Int64
	faults    int // in a thousand operations
	active    sync.RWMutex
	cut, over chan struct{}
}

func (d *life) Resolve(context.Context, api.Location) (files.FS, error) { return d, nil }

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
	d.active.RLock()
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
	return d.do(ctx, func() error {
		if opts.Part != "" {
			part := fmt.Sprintf("%s/.%s.%s.part", path.Dir(name), path.Base(name), opts.Part)
			d.mu.Lock()
			d.parts[part] = min(d.parts[part], opts.Offset)
			d.mu.Unlock()
		}
		if d.coarse && opts.Modified != nil {
			even := time.Unix(0, *opts.Modified).Truncate(2 * time.Second).UnixNano()
			opts.Modified = &even
		}
		if err := d.FS.Put(ctx, name, in, opts); err != nil {
			return err
		}
		d.mu.Lock()
		d.writes++
		d.fresh[name] = d.writes
		d.mu.Unlock()
		if d.broken() {
			erase(name, 0)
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
				erase(name, 0)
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

// TestPowerCuts runs one random job through several power cuts and disk errors for each seed.
// EASYFILE_SEEDS=1000-9000 tries others.
func TestPowerCuts(t *testing.T) {
	first, last := 1, 150
	if text := os.Getenv("EASYFILE_SEEDS"); text != "" {
		if _, err := fmt.Sscanf(text, "%d-%d", &first, &last); err != nil {
			t.Fatal(err)
		}
	}
	for seed := first; seed <= last; seed++ {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			t.Parallel()
			surviveCuts(t, uint64(seed))
		})
	}
}

func surviveCuts(t *testing.T, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 0))
	dir := t.TempDir()
	from, to := dir+"/from", dir+"/to"
	write := func(name, data string, second int64) {
		check(t, os.MkdirAll(path.Dir(name), 0700))
		check(t, os.WriteFile(name, []byte(data), 0600))
		check(t, os.Chtimes(name, time.Unix(second, 0), time.Unix(second, 0)))
	}
	check(t, os.MkdirAll(from+"/tree", 0700))
	check(t, os.MkdirAll(to, 0700))
	wanted, theirs, whole := make(map[string]string), make(map[string]string), make(map[string]bool)
	for i := range 3 + rng.IntN(25) {
		size := 10 + rng.IntN(3000)
		if rng.IntN(8) == 0 {
			size += []int{64 << 10, 1 << 20}[rng.IntN(2)]
		}
		name := []string{"/tree/", "/tree/a/", "/tree/a/b/", "/tree/c/"}[rng.IntN(4)] + strconv.Itoa(i)
		wanted[name] = strings.Repeat(fmt.Sprint(i, ";"), size)[:size]
		whole[wanted[name]] = true
		write(from+name, wanted[name], 1_700_000_000+int64(i))
		if rng.IntN(6) == 0 {
			theirs[to+name] = "a file of the user " + name
			write(to+name, theirs[to+name], 1_600_000_000+rng.Int64N(2)*150_000_000)
		}
	}
	rules := []api.Resolution{api.Ask, api.Overwrite, api.Skip, api.Rename, api.Newer}
	spec := api.JobSpec{
		Kind: []api.JobKind{api.Copy, api.Move, api.Unpack}[rng.IntN(3)], Conflicts: rules[rng.IntN(len(rules))],
		Sources: []api.Location{{Path: from + "/tree"}}, Dest: &api.Location{Path: to, FS: []string{"", "other"}[rng.IntN(2)]},
	}
	if spec.Kind == api.Unpack {
		spec.Sources[0].Path = from + "/tree.zip"
		packTree(t, spec.Sources[0].Path, from, wanted)
	}
	answer := api.Answer{Conflicts: rules[1+rng.IntN(len(rules)-1)]}
	disk := &fragile{rng: rng, target: to, coarse: rng.IntN(3) == 0, fresh: make(map[string]int), parts: make(map[string]int64)}
	rule := spec.Conflicts
	if rule == api.Ask {
		rule = answer.Conflicts
	}
	t.Logf("%s, %s, %d files, %d of the user, FAT %v", spec.Kind, rule, len(wanted), len(theirs), disk.coarse)

	var job api.Job
	state := dir + "/state"
	for cuts := 1 + rng.IntN(4); job.Finished == 0; cuts-- {
		d := &life{FS: &local.FS{}, fragile: disk, cut: make(chan struct{}), over: make(chan struct{})}
		if cuts > 0 {
			d.left.Store(int64(1 + rng.IntN(len(wanted)*[]int{4, 10, 25}[rng.IntN(3)])))
			d.faults = []int{0, 20, 100}[rng.IntN(3)]
		}
		m, err := New(state, d, nil)
		check(t, err)
		if job.ID == "" {
			job, err = m.Start("", spec)
			check(t, err)
		} else {
			m.Restart()
		}
		job = d.watch(t, m, job.ID, answer)
		if job.Finished == 0 {
			before := state
			state += "+"
			for os.CopyFS(state, os.DirFS(before)) != nil {
				check(t, os.RemoveAll(state))
			}
		}
		close(d.over)
		m.Close()
		d.active.Lock()
		if job.Finished == 0 {
			disk.cutPower(theirs)
		}
		d.active.Unlock()
	}
	t.Logf("%s with %d errors %v", job.State, job.ErrorCount, job.Errors)

	arrived := make(map[string]bool)
	filepath.WalkDir(to, func(name string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && !strings.HasSuffix(name, ".part") {
			data, _ := os.ReadFile(name)
			arrived[string(data)] = true
			if job.ErrorCount == 0 && !whole[string(data)] && theirs[name] != string(data) {
				t.Error("damaged without an error:", name)
			}
		}
		return nil
	})
	for name, data := range wanted {
		if original, _ := os.ReadFile(from + name); string(original) != data && !arrived[data] {
			t.Error("lost:", name)
		}
		if job.ErrorCount == 0 && !arrived[data] && theirs[to+name] == "" {
			t.Error("missing without an error:", name)
		}
	}
	for name, data := range theirs {
		if now, _ := os.ReadFile(name); string(now) != data && (rule == api.Skip || rule == api.Rename) {
			t.Error("changed a file of the user:", name)
		}
	}
}

// watch plays the user until the job ends or the power goes. A pause saves the position at once.
func (d *life) watch(t *testing.T, m *Manager, id string, answer api.Answer) api.Job {
	for until := time.Now().Add(time.Minute); time.Now().Before(until); time.Sleep(time.Duration(d.pick(1500)) * time.Microsecond) {
		job, err := m.Get("", id)
		check(t, err)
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

func packTree(t *testing.T, archive, from string, contents map[string]string) {
	out, err := os.Create(archive)
	check(t, err)
	defer out.Close()
	z := zip.NewWriter(out)
	for _, name := range slices.Sorted(maps.Keys(contents)) {
		info, err := os.Stat(from + name)
		check(t, err)
		w, err := z.CreateHeader(&zip.FileHeader{Name: name[1:], Method: zip.Deflate, Modified: info.ModTime()})
		check(t, err)
		_, err = io.WriteString(w, contents[name])
		check(t, err)
	}
	check(t, z.Close())
}
