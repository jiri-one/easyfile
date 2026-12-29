package operations

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type plan struct {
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
	compare   []byte
}

func scan(ctx context.Context, resolver Resolver, spec api.JobSpec,
	control Control, options Options) (*plan, error) {
	p := &plan{ctx: ctx, control: control, spec: spec, options: options, workers: 6}
	if spec.Dest != nil {
		dest, err := resolver.Resolve(ctx, *spec.Dest)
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
		p.use(dest)
		if _, ok := dest.(*local.FS); ok && local.Synchronous(spec.Dest.Path) {
			p.workers = 32
		}
	}
	if err := p.roots(resolver); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *plan) use(place files.FS) {
	if p.limited {
		return
	}
	switch place.(type) {
	case *local.FS:
	case files.BatchStatter:
		p.workers = 32
	default:
		// FTP servers often limit the number of open connections.
		p.limited, p.workers = true, 8
	}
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

func (p *plan) add(next *item, cached *files.StatResult, tree bool) error {
	if err := p.control.Check(); err != nil {
		return err
	}
	read := tree
	if !tree {
		scope, wanted := p.options.Retry[retryKey(next.source())]
		if !wanted {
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
			next.incomplete = true
			p.problem(next, err, next.entry.Kind == files.Dir)
			return nil
		}
	}
	var children []files.Entry
	next.whole = next.entry.Kind == files.Dir && next.location().direct &&
		next.existing == nil && len(p.options.Retry) == 0
	if read && !next.skip && next.entry.Kind == files.Dir && p.spec.Kind != api.Trash && !next.whole {
		entries, err := local.ListTree(p.ctx, next.place(), next.source().Path)
		if err != nil {
			if files.CodeOf(err) == files.Offline || errors.Is(err, syscall.ENAMETOOLONG) {
				return err
			}
			next.incomplete = true
			p.problem(next, err, next.entry.Kind == files.Dir)
			return nil
		}
		if next.entry.Mode == 0 && next.entry.Modified == 0 {
			if d, err := next.place().Stat(p.ctx, next.source().Path); err == nil && d.Entry.Kind == files.Dir {
				next.entry.Mode, next.entry.Modified = d.Entry.Mode, d.Entry.Modified
			}
		}
		children = entries
	}
	p.items = append(p.items, next)
	p.bytes += next.size()
	return p.children(next, children, tree)
}

func (p *plan) expand(task *item) error {
	entries, err := local.ListTree(p.ctx, task.place(), task.source().Path)
	if err != nil {
		return err
	}
	count, size := len(p.items), p.bytes
	task.paths.direct = false
	if err := p.children(task, entries, true); err != nil {
		p.items, p.bytes = p.items[:count], size
		return err
	}
	task.whole = false
	p.control.Grow(int64(len(p.items)-count), p.bytes-size)
	return p.space(p.bytes - size)
}

func (p *plan) children(parent *item, entries []files.Entry, tree bool) error {
	nodes := make([]item, len(entries))
	for i, entry := range entries {
		if !validName(entry.Name) {
			parent.incomplete = true
			p.problem(parent, invalid(entry.Name), false)
			continue
		}
		child := &nodes[i]
		child.parent, child.entry = parent, entry
		if err := p.add(child, nil, tree); err != nil {
			return err
		}
		if child.incomplete {
			parent.incomplete = true
		}
	}
	return nil
}

func sameEntry(a, b files.Entry) bool {
	return a.Kind == b.Kind && a.Size == b.Size && a.Modified == b.Modified && a.Target == b.Target
}

func (p *plan) decide(answer api.Answer) error {
	var needed int64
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
		if item.existing != nil && !item.skip {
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

		if item.skip || p.dest == nil {
			continue
		}
		if item.location().direct {
			continue
		}
		n := item.size()
		if n >= 1<<20 && (p.options.Resume || len(p.options.Retry) > 0) && p.spec.Kind != api.Unpack {
			var offset int64
			err := retry(p.control, func() error { var err error; offset, err = p.partial(item, p.partID(item)); return err })
			if err != nil {
				return err
			}
			n -= offset
		}
		if n > 0 && needed > int64(^uint64(0)>>1)-n {
			return invalid(item.source().Path)
		}
		needed += n
	}
	if len(chosen) > 0 {
		if err := p.control.RememberNames(chosen); err != nil {
			return err
		}
	}
	return p.space(needed)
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
