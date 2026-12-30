package operations

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type plan struct {
	progress  *progress
	ctx       context.Context
	control   Control
	spec      api.JobSpec
	options   Options
	dest      files.FS
	items     []*item
	bytes     int64
	conflicts Conflicts
	workers   int
	limited   bool
	reserved  map[string]bool
	checked   map[folderPair]error
	disks     map[uint64]string
	opened    []files.Disk
	syncEach  bool
	lowSpace  bool
	compare   []byte
	lost      map[string]bool
	filter    compare.Filter
}

func scan(ctx context.Context, resolver Resolver, spec api.JobSpec,
	control Control, options Options) (*plan, error) {
	p := &plan{ctx: ctx, control: control, spec: spec, options: options, workers: 6}
	if spec.Kind == api.Sync {
		p.filter, _ = compare.Parse(spec.LeaveOut)
	}
	if spec.Dest != nil {
		dest, err := p.resolve(resolver, *spec.Dest)
		if err != nil {
			return nil, err
		}
		p.dest = dest
		info, err := dest.Stat(ctx, spec.Dest.Path)
		if err := p.destination(spec.Dest.Path, info, err); err != nil {
			return nil, err
		}
		if info.Entry.Kind != files.Dir && info.Entry.TargetKind != files.Dir {
			return nil, invalid(spec.Dest.Path)
		}
		if _, ok := dest.(*local.FS); ok && local.Synchronous(spec.Dest.Path) {
			p.workers = 32
		}
	}
	if err := p.roots(resolver); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *plan) resolve(resolver Resolver, loc api.Location) (files.FS, error) {
	place, err := resolver.Resolve(p.ctx, loc)
	if err == nil && p.spec.Kind == api.Sync && !compare.Supported(place) {
		return nil, unsupported(loc.Path)
	}
	if err != nil || p.limited {
		return place, err
	}
	switch place.(type) {
	case *local.FS:
	case files.BatchStatter:
		p.workers = 32
	default:
		// FTP servers often limit the number of open connections.
		p.limited, p.workers = true, 8
	}
	return place, nil
}

func safeDestination(place files.FS, src, dst string, kind files.Kind) error {
	if _, ok := place.(*local.FS); ok {
		realSrc, err := filepath.EvalSymlinks(local.Decode(path.Dir(src)))
		if err != nil {
			return files.Wrap(src, err)
		}
		realDst, err := filepath.EvalSymlinks(local.Decode(path.Dir(dst)))
		if err != nil {
			return files.Wrap(dst, err)
		}
		src = path.Join(local.Encode(realSrc), path.Base(src))
		dst = path.Join(local.Encode(realDst), path.Base(dst))
		if a, err := os.Lstat(local.Decode(src)); err == nil {
			if b, err := os.Lstat(local.Decode(dst)); err == nil && os.SameFile(a, b) {
				return invalid(dst)
			}
		}
	}
	if src == dst || kind == files.Dir && strings.HasPrefix(dst, src+"/") {
		return invalid(dst)
	}
	return nil
}

type folderScan struct {
	parent  *item
	tree    bool
	entries []files.Entry
	err     error
}

type walk struct {
	*plan
	pending  []folderScan
	children map[*item][]item
	count    int
}

func (p *walk) add(next *item, cached *files.StatResult, tree bool) error {
	if err := p.control.Check(); err != nil {
		return err
	}
	read := tree
	if !tree {
		scope, wanted := p.options.Retry[retryKey(next.source())]
		if !wanted {
			next.entry.Kind = ""
			return nil
		}
		tree, read = scope.tree, scope.tree || scope.below
		if scope.identity != "" && p.spec.Kind == api.Delete {
			next.stamps().source = scope.identity
		}
	}
	if next.entry.Kind == files.Other && p.spec.Kind != api.Delete && p.spec.Kind != api.Trash {
		next.incomplete = true
		p.problem(next, unsupported(next.source().Path), false)
		next.entry.Kind = ""
		return nil
	}
	if next.entry.Kind == files.Dir && next.parent != nil {
		next.setTarget(next.target())
	}
	if p.dest != nil {
		if err := p.inspectTarget(next, cached); err != nil {
			if files.CodeOf(err) == files.Offline {
				return err
			}
			p.lose(next)
			p.problem(next, err, next.entry.Kind == files.Dir)
			next.incomplete, next.entry.Kind = true, ""
			return nil
		}
	}
	p.count++
	next.whole = next.entry.Kind == files.Dir && next.location().direct &&
		next.existing == nil && len(p.options.Retry) == 0
	if read && !next.skip && next.entry.Kind == files.Dir && !p.wholeRemoval() && !next.whole {
		p.pending = append(p.pending, folderScan{parent: next, tree: tree})
	}
	return nil
}

func (p *plan) parallel(n int, do func(int)) {
	if n == 1 {
		do(0)
		return
	}
	var next atomic.Int64
	var workers sync.WaitGroup
	for range min(n, p.workers) {
		workers.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				do(i)
			}
		})
	}
	workers.Wait()
}

func (p *plan) stats(place files.FS, paths []string) ([]files.StatResult, error) {
	if disk, ok := place.(*local.FS); ok {
		return files.Stats(disk.WithMountTable(p.ctx), place, paths)
	}
	const size = 128
	if _, peer := place.(*remote.Client); !peer || len(paths) <= size {
		return files.Stats(p.ctx, place, paths)
	}
	found := make([]files.StatResult, len(paths))
	errors := make([]error, (len(paths)+size-1)/size)
	p.parallel(len(errors), func(i int) {
		start := i * size
		results, err := files.Stats(p.ctx, place, paths[start:min(len(paths), start+size)])
		errors[i] = err
		copy(found[start:], results)
	})
	for _, err := range errors {
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func (p *walk) scanFolders() error {
	if len(p.pending) == 0 {
		return nil
	}
	p.children = make(map[*item][]item)
	width := p.workers * 2
	if _, batch := p.dest.(files.BatchStatter); batch || remote.BatchPeer(p.pending[0].parent.place()) != nil {
		width = 256
	}
	for len(p.pending) > 0 {
		group := p.pending[:min(width, len(p.pending))]
		p.pending = p.pending[len(group):]
		ctx := p.ctx
		if disk, ok := group[0].parent.place().(*local.FS); ok {
			ctx = disk.WithMountTable(ctx)
		}
		p.readFolders(ctx, group)
		if err := p.control.Check(); err != nil {
			return err
		}
		if err := p.inspectChildren(group); err != nil {
			return err
		}
		clear(group)
	}
	return nil
}

func (p *walk) inspectChildren(group []folderScan) error {
	_, batch := p.dest.(files.BatchStatter)
	_, disk := p.dest.(*local.FS)
	var targets []string
	var tasks []*item
	flush := func() error {
		if len(tasks) == 0 {
			return nil
		}
		found, err := p.stats(p.dest, targets)
		if err != nil {
			return err
		}
		if p.options.Resume {
			if err := p.resumeSources(tasks, found); err != nil {
				return err
			}
		}
		for i, t := range tasks {
			if t.skip {
				p.lose(t)
				t.incomplete, t.entry.Kind = true, ""
				continue
			}
			if err := p.add(t, &found[i], true); err != nil {
				return err
			}
		}
		targets, tasks = targets[:0], tasks[:0]
		return nil
	}
	for _, f := range group {
		parent := f.parent
		if err := f.err; err != nil {
			if parent.whole || files.CodeOf(err) == files.Offline || errors.Is(err, syscall.ENAMETOOLONG) || p.ctx.Err() != nil {
				return err
			}
			// Earlier runs could not open a closed folder without a copy either, so it explains no missing items.
			if parent.existing != nil || files.CodeOf(err) != files.Denied {
				p.lose(parent)
			}
			p.problem(parent, err, true)
			parent.incomplete, parent.entry.Kind = true, ""
			continue
		}
		nodes := make([]item, len(f.entries))
		p.children[parent] = nodes
		for i, entry := range f.entries {
			if p.spec.Kind == api.Sync && p.filter.Skip(&entry) {
				continue
			}
			if !validName(entry.Name) {
				parent.incomplete = true
				p.problem(parent, invalid(entry.Name), false)
				continue
			}
			child := &nodes[i]
			child.parent, child.entry = parent, entry
			if (batch || disk) && f.tree && child.mayExist() {
				if err := p.restoreName(child); err != nil {
					return err
				}
				if p.options.Resume && len(tasks) > 0 && tasks[0].location().source.FS != child.location().source.FS {
					if err := flush(); err != nil {
						return err
					}
				}
				targets = append(targets, child.target())
				tasks = append(tasks, child)
				if len(tasks) == files.MaxStats {
					if err := flush(); err != nil {
						return err
					}
				}
			} else if err := p.add(child, nil, f.tree); err != nil {
				return err
			}
		}
	}
	return flush()
}

// Jobs, conflict prompts and archive members share the original depth-first order.
func (p *walk) collect(t *item) {
	if t.entry.Kind == "" {
		return
	}
	p.items = append(p.items, t)
	p.bytes += t.size()
	if p.spec.Kind != api.Sync && t.existing != nil && len(p.conflicts.Sample) < 1000 && len(p.conflicts.Targets) > 0 {
		if _, ok := p.conflicts.Targets[t.relative()]; ok {
			p.sample(t)
		}
	}
	if t.entry.Kind == files.Dir {
		p.collectChildren(t)
	}
}

func (p *walk) collectChildren(parent *item) {
	children := p.children[parent]
	for i := range children {
		child := &children[i]
		p.collect(child)
		if child.incomplete {
			parent.incomplete = true
		}
	}
}

func (p *plan) expand(task *item) error {
	count, size := len(p.items), p.bytes
	task.paths.direct = false
	w := walk{plan: p, pending: []folderScan{{parent: task, tree: true}}}
	if err := w.scanFolders(); err != nil {
		return err
	}
	w.collectChildren(task)
	task.whole = false
	p.control.Grow(int64(len(p.items)-count), p.bytes-size)
	return p.space(p.bytes - size)
}

func sameEntry(a, b files.Entry) bool {
	return a.Kind == b.Kind && a.Size == b.Size && a.Modified == b.Modified && a.Target == b.Target
}

func (p *plan) decide(answer api.Answer) error {
	var chosen map[string]string
	for _, item := range p.items {
		if item.parent != nil {
			if item.paths != nil {
				item.setTarget(join(item.parent.target(), path.Base(item.target())))
			}
			if item.parent.skip {
				item.skip = true
			}
		}
		if item.resumed {
			continue
		}
		if item.existing != nil && !item.skip && !item.replace {
			old := item.existing.Entry
			rel := item.relative()
			choice := p.conflicts.Targets[rel].choice(answer, rel)
			switch {
			case item.entry.Kind == files.Dir && old.Kind == files.Dir:
			case choice == api.Skip:
				item.skip = true
			case choice == api.Rename:
				target, err := p.freeName(item.target())
				if err != nil {
					return err
				}
				item.setTarget(target)
				item.existing = nil
				if chosen == nil {
					chosen = make(map[string]string)
				}
				chosen[rel] = path.Base(target)
			case item.entry.Kind == files.Dir || old.Kind == files.Dir || old.Kind == files.Other:
				p.problem(item, invalid(item.target()), item.entry.Kind == files.Dir)
				item.skip = true
			case choice == api.Overwrite:
				item.replace = true
			default:
				return &files.Error{Code: files.Exists, Path: item.target()}
			}
		}
	}
	if len(chosen) > 0 {
		if err := p.control.RememberNames(chosen); err != nil {
			return err
		}
	}
	return p.checkSpace(nil)
}

func (p *plan) checkSpace(parts []int64) error {
	if p.dest == nil {
		return nil
	}
	var needed int64
	var staged []int64
	for i, item := range p.items {
		if item.skip || item.resumed || item.location().direct {
			continue
		}
		n := item.size()
		if parts != nil {
			n -= parts[i]
		}
		if item.repair && item.existing.Entry.Size > 0 {
			reclaim := min(n, item.existing.Entry.Size)
			n -= reclaim
			staged = append(staged, reclaim)
		}
		if n > 0 && needed > int64(^uint64(0)>>1)-n {
			return invalid(item.source().Path)
		}
		needed += n
	}
	// A replacement occupies space beside its old version until the rename.
	base := needed
	slices.Sort(staged)
	for _, n := range staged[max(0, len(staged)-max(1, p.workers)):] {
		if n > int64(^uint64(0)>>1)-needed {
			return invalid(p.spec.Dest.Path)
		}
		needed += n
	}
	err := p.space(needed)
	if parts == nil && files.CodeOf(err) == files.NoSpace && (p.options.Resume || len(p.options.Retry) > 0) &&
		(p.spec.Kind.IsCopy() || p.spec.Kind == api.Move) {
		// Only a tight disk needs to count the space occupied by unfinished files.
		parts = make([]int64, len(p.items))
		var once sync.Once
		var failure error
		p.parallel(len(p.items), func(i int) {
			t := p.items[i]
			if t.skip || t.resumed || t.location().direct || t.size() < 1<<20 {
				return
			}
			err := retry(p.control, func() error {
				if err := p.unchanged(t); err != nil {
					return err
				}
				var err error
				parts[i], err = p.partial(t, p.partID(t))
				return err
			})
			if err != nil {
				if p.interruptsResume(err) {
					once.Do(func() { failure = err })
				} else {
					// The copy will report this file's error. It must not block other files.
					parts[i] = t.size()
				}
			}
		})
		if failure != nil {
			return failure
		}
		return p.checkSpace(parts)
	}
	if files.CodeOf(err) == files.NoSpace && base < needed && (p.spec.Kind.IsCopy() || p.spec.Kind == api.Move) && p.spec.Dest.FS != api.PeerFS {
		p.lowSpace = true
		return p.space(base)
	}
	return err
}

func (p *plan) space(needed int64) error {
	if needed == 0 {
		return nil
	}
	return retry(p.control, func() error {
		space, err := p.dest.Space(p.ctx, p.spec.Dest.Path)
		if err != nil && !errors.Is(err, errors.ErrUnsupported) && files.CodeOf(err) != files.Unsupported {
			return err
		}
		if err == nil && space.Total > 0 && needed > space.Free {
			return files.Wrap(space.Mount, syscall.ENOSPC)
		}
		return nil
	})
}
