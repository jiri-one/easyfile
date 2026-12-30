package operations

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

const maxExceptions = 1000

// Checkpoint says that every item before Next is whole on the disk, except the listed ones. Count is the number of files with data among them.
type Checkpoint struct {
	Next     string           `json:",omitempty"`
	Count    int              `json:",omitempty"`
	Complete bool             `json:",omitempty"`
	Except   map[string]bool  `json:",omitempty"`
	Parts    map[string]int64 `json:",omitempty"`
}

type transfer struct {
	path      string
	offset    int64
	written   atomic.Int64
	confirmed int64
	open      bool
}

type progress struct {
	first *item
	soon  chan struct{}
	mu    sync.Mutex
	parts map[string]*transfer
}

// An empty file, a link or a folder needs no promise that its data are on the disk.
func (t *item) hasData() bool { return t.size() > 0 }

func (t *item) rewrite() {
	t.repair, t.unproven = !t.replace, true
	t.resumed, t.skip, t.replace = false, false, true
}

// lose remembers what this run leaves out. The next one must not trust what an earlier run wrote there.
func (p *plan) lose(t *item) {
	if !p.options.Resume && !p.options.RetryFolders {
		return
	}
	if p.lost == nil {
		p.lost = make(map[string]bool)
	}
	p.lost[t.relative()] = true
}

func (p *plan) restoreCheckpoint() error {
	if !p.options.Resume {
		return nil
	}
	point := p.options.Confirmed
	if len(point.Parts) > 0 {
		parts, err := p.restoreParts(point.Parts)
		if err != nil {
			return err
		}
		point.Parts = parts
	}
	if _, ok := p.dest.(files.Syncer); !ok {
		for _, t := range p.items {
			if t.damaged {
				t.rewrite()
			}
		}
		p.options.Confirmed = point
		p.conflicts.Confirmed = &point
		return nil
	}
	end, found := p.position(point), 0
	for _, t := range p.items[:end] {
		if t.resumed && !t.failed && (!t.damaged || p.spec.Kind == api.Sync) && t.hasData() {
			found++
		}
	}
	if found > point.Count {
		// A file has come back that the last run did not see. The position has passed it, and its copy can still be damaged.
		point, end = Checkpoint{Parts: point.Parts}, 0
	}
	for i, t := range p.items {
		if t.damaged && !t.failed && i < end {
			p.problem(t, &files.Error{Code: files.Exists, Path: t.target()}, false)
			t.resumed, t.skip = false, true
		} else if t.resumed && i >= end {
			t.rewrite()
		}
		t.written = t.resumed
	}
	// A new item before the marker can only match by both size and timestamp.
	point.Count = 0
	for _, t := range p.items[:end] {
		if t.failed {
			continue
		}
		if (t.entry.Kind != files.Dir || t.whole) && !t.skip && !t.resumed {
			point.Next, point.Complete = t.relative(), false
			break
		}
		if t.resumed && t.hasData() {
			point.Count++
		}
	}
	p.options.Confirmed = point
	p.conflicts.Confirmed = &point
	return nil
}

func (p *plan) position(point Checkpoint) int {
	if point.Complete {
		// Originals can disappear in any order after the last flush.
		return len(p.items)
	}
	if p.spec.Kind == api.Unpack || p.spec.Kind == api.Sync {
		return max(0, slices.IndexFunc(p.items, func(t *item) bool { return t.relative() == point.Next }))
	}
	// A temporary file can be gone, but its place in a sorted scan stays.
	root, _, _ := strings.Cut(point.Next, "/")
	end := 0
	for i, t := range p.items {
		name := t.relative()
		if !strings.HasPrefix(name+"/", root+"/") {
			continue
		}
		if !scannedBefore(name, point.Next) {
			return i
		}
		end = i + 1
	}
	return end
}

// scannedBefore compares two paths below one source. A folder stands before its contents, and these before its next sibling.
func scannedBefore(a, b string) bool {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return a[i] == '/' || b[i] != '/' && a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func (p *plan) interruptsResume(err error) bool {
	return p.ctx.Err() != nil || files.CodeOf(err) == files.Offline ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (p *plan) restoreParts(saved map[string]int64) (map[string]int64, error) {
	byPath := make(map[string]string)
	for part := range saved {
		if len(part) == 32 && (files.PutOptions{Stage: part}).ValidStage() {
			byPath[part[:24]] = part
		}
	}
	type candidate struct {
		t    *item
		part string
		keep bool
		err  error
	}
	var pending []candidate
	for _, t := range p.items {
		if !t.skip && !t.resumed && t.entry.Kind == files.File {
			if part := byPath[p.partPrefix(t)]; part != "" {
				pending = append(pending, candidate{t: t, part: part})
			}
		}
	}
	_, durable := p.dest.(files.Syncer)
	p.parallel(len(pending), func(i int) {
		c := &pending[i]
		c.err = retry(p.control, func() error {
			if err := p.unchanged(c.t); err != nil {
				return err
			}
			if c.part != p.partID(c.t) {
				return p.dest.DropPartial(p.ctx, c.t.target(), c.part)
			}
			if !durable {
				c.keep = true
				return nil
			}
			size, err := p.partial(c.t, c.part)
			c.keep = saved[c.part] > 0 && saved[c.part] <= size
			return err
		})
	})
	valid := make(map[string]int64)
	for _, c := range pending {
		if c.err != nil {
			if p.interruptsResume(c.err) {
				return nil, c.err
			}
			continue
		}
		if c.keep {
			valid[c.part] = saved[c.part]
		}
	}
	return valid, nil
}

func (p *plan) startPart(t *item, part string) (int64, error) {
	size, err := p.partial(t, part)
	if err != nil {
		return 0, err
	}
	if _, durable := p.dest.(files.Syncer); !durable || t.attempted {
		return size, nil
	}
	keep := p.options.Confirmed.Parts[part]
	if size < keep {
		return 0, files.ErrDiskChanged
	}
	if size > keep {
		if trim, ok := p.dest.(files.PartialTrimmer); keep != 0 && ok {
			err = trim.TrimPartial(p.ctx, t.target(), part, keep)
		} else {
			err = p.dest.DropPartial(p.ctx, t.target(), part)
			keep = 0
		}
		if err != nil {
			return 0, err
		}
	}
	t.attempted = true
	return keep, nil
}

func (p *plan) track(t *item, part string, offset int64) (*transfer, error) {
	if p.progress == nil {
		return nil, nil
	}
	f := &transfer{path: t.target(), offset: offset, open: true}
	f.written.Store(offset)
	p.progress.mu.Lock()
	if last := p.progress.parts[part]; last != nil {
		f.confirmed = min(last.confirmed, offset)
	}
	p.progress.parts[part] = f
	p.progress.mu.Unlock()
	if len(p.opened) == 0 && offset > p.options.Confirmed.Parts[part] {
		// Another interruption can come before the first timer fires.
		return f, p.checkpoint(p.ctx)
	}
	return f, nil
}

func (p *plan) untrack(part string, done bool) {
	p.progress.mu.Lock()
	defer p.progress.mu.Unlock()
	if done {
		delete(p.progress.parts, part)
	} else {
		p.progress.parts[part].open = false
	}
}

func (p *plan) recordWrite(t *item, err error) {
	if p.progress == nil {
		return
	}
	p.progress.mu.Lock()
	t.written = true
	t.failed = err != nil || t.skip && (t.failed || t.unproven)
	p.progress.mu.Unlock()
	if t == p.progress.first || t.size() >= 256<<20 {
		// After an interruption before the next timer, a huge file would be written again.
		select {
		case p.progress.soon <- struct{}{}:
		default:
		}
	}
}

func (p *plan) snapshot(ctx context.Context) (Checkpoint, error) {
	if len(p.lost) > maxExceptions {
		return p.options.Confirmed, nil
	}
	g := p.progress
	g.mu.Lock()
	point := Checkpoint{Complete: true, Parts: make(map[string]int64), Except: maps.Clone(p.lost)}
	last := 0
	if len(p.opened) > 0 {
		for i, t := range p.items {
			if t.written {
				last = i
			}
		}
	}
	for i, t := range p.items {
		if t.entry.Kind == files.Dir || t.written && !t.failed {
			if t.hasData() && (t.resumed || !t.skip) {
				point.Count++
			}
			continue
		}
		// The files that overtake a large one must not be written again because of it.
		if (t.failed || t.large() && i < last) && len(point.Except) < maxExceptions {
			if point.Except == nil {
				point.Except = make(map[string]bool)
			}
			point.Except[t.relative()] = true
			continue
		}
		point.Next, point.Complete = t.relative(), false
		break
	}
	open := make(map[string]*transfer)
	for part, f := range g.parts {
		if f.open {
			open[part] = f
		} else if f.confirmed > 0 {
			// A file that still waits for its turn or a connection keeps its place.
			point.Parts[part] = f.confirmed
		}
	}
	g.mu.Unlock()
	for part, f := range open {
		if len(p.opened) == 0 {
			// FTP and SFTP confirm only the length found at the start of an upload.
			point.Parts[part] = f.offset
			continue
		}
		n := f.written.Load()
		size, err := p.dest.Partial(ctx, f.path, part)
		if err != nil {
			if files.CodeOf(err) == files.NotFound {
				continue
			}
			return Checkpoint{}, err
		}
		if n = min(n, size); n > 0 {
			point.Parts[part] = n
		}
	}
	return point, nil
}

func (p *plan) checkpoint(ctx context.Context) error {
	point, err := p.snapshot(ctx)
	if err != nil {
		return err
	}
	for _, disk := range p.opened {
		if err := disk.Flush(ctx); err != nil {
			return err
		}
	}
	if err := p.options.Save(point); err != nil {
		return err
	}
	p.progress.mu.Lock()
	defer p.progress.mu.Unlock()
	for part, n := range point.Parts {
		if f := p.progress.parts[part]; f != nil {
			f.confirmed = n
		}
	}
	return nil
}

func (p *plan) watch(cancel context.CancelCauseFunc) func() {
	_, durable := p.dest.(files.Syncer)
	if p.options.Save == nil || len(p.opened) == 0 && (durable || p.dest == nil) {
		return func() {}
	}
	p.progress = &progress{soon: make(chan struct{}, 1), parts: make(map[string]*transfer)}
	for part, n := range p.options.Confirmed.Parts {
		p.progress.parts[part] = &transfer{confirmed: n}
	}
	// A resumed job can be interrupted again before the first timer fires.
	if p.options.Resume && len(p.items) > 1 {
		for _, t := range p.items {
			if !t.skip && !t.resumed && t.entry.Kind != files.Dir {
				p.progress.first = t
				break
			}
		}
	}
	ctx, stop := context.WithCancel(p.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// An upload that its target still holds from the last run starts again after a second.
		delay := 1500 * time.Millisecond
		for {
			select {
			case <-ctx.Done():
				return
			case <-p.progress.soon:
			case <-p.options.Paused:
			case <-time.After(delay):
				delay = min(delay*2, 16*time.Second)
			}
			err := p.checkpoint(ctx)
			if err != nil && !errors.Is(err, context.Canceled) && files.CodeOf(err) != files.Offline {
				cancel(err)
				return
			}
		}
	}()
	return sync.OnceFunc(func() { stop(); <-done })
}

func (p *plan) flushing(active bool) {
	if p.options.Flushing != nil {
		p.options.Flushing(active)
	}
}

func (p *plan) finishWrites(stop func()) error {
	if len(p.opened) > 0 {
		p.flushing(true)
		defer p.flushing(false)
	}
	stop()
	if err := context.Cause(p.ctx); err != nil {
		return err
	}
	if len(p.opened) == 0 {
		return nil
	}
	if err := p.flush(); err != nil {
		return err
	}
	if p.options.Save != nil {
		point, err := p.snapshot(p.ctx)
		if err != nil {
			return err
		}
		return p.options.Save(point)
	}
	return nil
}
