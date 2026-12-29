package operations

import (
	"context"
	"errors"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

type Checkpoint struct {
	Next     string           `json:",omitempty"`
	Count    int              `json:",omitempty"`
	Complete bool             `json:",omitempty"`
	Parts    map[string]int64 `json:",omitempty"`
}

type transfer struct {
	path    string
	written atomic.Int64
}

type progress struct {
	first   *item
	started chan struct{}
	mu      sync.Mutex
	active  map[string]*transfer
}

func (p *plan) restoreCheckpoint() error {
	if !p.options.Resume {
		return nil
	}
	if _, ok := p.dest.(files.Syncer); !ok {
		return nil
	}
	point := p.options.Confirmed
	end := 0
	if point.Complete {
		// Originals can disappear in any order after the last flush.
		end = len(p.items)
	} else if point.Next != "" {
		for i, t := range p.items {
			if t.relative() == point.Next {
				end = i
				break
			}
		}
	}
	for i, t := range p.items {
		if t.damaged && i < end {
			p.problem(t, &files.Error{Code: files.Exists, Path: t.target()}, false)
			t.resumed, t.skip = false, true
		} else if t.resumed && i >= end {
			t.repair = !t.replace
			t.resumed, t.skip, t.replace = false, false, true
		}
	}
	if len(point.Parts) > 0 {
		// A new part at the same name must not inherit the previous file's offset.
		valid := make(map[string]int64)
		for _, t := range p.items {
			if t.skip || t.resumed || t.size() < 1<<20 {
				continue
			}
			part := p.partID(t)
			n := point.Parts[part]
			if n <= 0 || n > t.size() {
				continue
			}
			var size int64
			err := retry(p.control, func() error { var err error; size, err = p.partial(t, part); return err })
			if err != nil {
				return err
			}
			if size >= n {
				valid[part] = n
			}
		}
		point.Parts = valid
	}
	// A new item before the marker can only match by both size and timestamp.
	for i, t := range p.items[:end] {
		if t.entry.Kind != files.Dir && !t.skip && !t.resumed {
			point.Next, point.Complete, point.Count = t.relative(), false, i
			break
		}
	}
	if point.Next != "" && end == 0 && (len(p.items) == 0 || p.items[0].relative() != point.Next) {
		point = Checkpoint{}
	}
	p.options.Confirmed = point
	p.conflicts.Confirmed = &point
	return nil
}

func (p *plan) startPart(t *item, part string) (int64, error) {
	size, err := p.partial(t, part)
	if err != nil {
		return 0, err
	}
	if _, durable := p.dest.(files.Syncer); !durable {
		if size > 0 && p.options.Save != nil {
			err = p.options.Save(Checkpoint{Parts: map[string]int64{part: size}})
		}
		return size, err
	}
	if t.attempted {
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

func (p *plan) track(t *item, part string, offset int64) *transfer {
	if p.progress == nil {
		return nil
	}
	f := &transfer{path: t.target()}
	f.written.Store(offset)
	p.progress.mu.Lock()
	p.progress.active[part] = f
	p.progress.mu.Unlock()
	return f
}

func (p *plan) untrack(part string) {
	p.progress.mu.Lock()
	delete(p.progress.active, part)
	p.progress.mu.Unlock()
}

func (p *plan) ready(t *item) {
	if p.progress != nil {
		p.progress.mu.Lock()
		if t == p.progress.first && !t.written {
			close(p.progress.started)
		}
		t.written = true
		p.progress.mu.Unlock()
	}
}

func (p *plan) snapshot(ctx context.Context) (Checkpoint, error) {
	g := p.progress
	g.mu.Lock()
	point := Checkpoint{Count: len(p.items), Complete: true}
	for i, t := range p.items {
		if t.entry.Kind != files.Dir && !t.written {
			point.Count, point.Next, point.Complete = i, t.relative(), false
			break
		}
	}
	pending := maps.Clone(g.active)
	g.mu.Unlock()
	if len(pending) > 0 {
		point.Parts = make(map[string]int64)
		for part, f := range pending {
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
	}
	return point, nil
}

func (p *plan) watch(cancel context.CancelCauseFunc) func() {
	if len(p.opened) == 0 || p.options.Save == nil {
		return func() {}
	}
	p.progress = &progress{active: make(map[string]*transfer)}
	// A resumed job can be interrupted again before the first timer fires.
	if p.options.Resume && len(p.items) > 1 {
		for _, t := range p.items {
			if !t.skip && !t.resumed && t.entry.Kind != files.Dir {
				p.progress.first, p.progress.started = t, make(chan struct{})
				break
			}
		}
	}
	ctx, stop := context.WithCancel(p.ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		delay := time.Second
		started := p.progress.started
		for {
			select {
			case <-ctx.Done():
				return
			case <-started:
			case <-p.options.Paused:
			case <-time.After(delay):
				delay = min(delay*2, 16*time.Second)
			}
			started = nil
			point, err := p.snapshot(ctx)
			if err == nil {
				for _, disk := range p.opened {
					if err = disk.Flush(ctx); err != nil {
						break
					}
				}
			}
			if err == nil {
				err = p.options.Save(point)
			}
			if err != nil && !errors.Is(err, context.Canceled) && files.CodeOf(err) != files.Offline {
				cancel(err)
				return
			}
		}
	}()
	return sync.OnceFunc(func() { stop(); <-done })
}

func (p *plan) finishWrites() error {
	if err := context.Cause(p.ctx); err != nil {
		return err
	}
	if len(p.opened) == 0 {
		return nil
	}
	if p.options.Flushing != nil {
		p.options.Flushing(true)
		defer p.options.Flushing(false)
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
