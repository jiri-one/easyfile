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
	conflicts []api.Conflict
	workers   int
	reserved  map[string]bool
}

func scan(ctx context.Context, resolver Resolver, spec api.JobSpec,
	control Control, options Options) (*plan, error) {
	p := &plan{ctx: ctx, control: control, spec: spec, options: options, workers: 6}
	if spec.Dest != nil {
		dest, err := resolver.Resolve(ctx, *spec.Dest)
		if err != nil {
			return nil, err
		}
		info, err := dest.Stat(ctx, spec.Dest.Path)
		if err != nil {
			return nil, err
		}
		if info.Entry.Kind != files.Dir && info.Entry.TargetKind != files.Dir {
			return nil, invalid(spec.Dest.Path)
		}
		p.dest = dest
		if _, ok := dest.(*local.FS); !ok {
			p.workers = 8
		}
	}
	used := names{}
	for _, src := range spec.Sources {
		src.Path = path.Clean(src.Path)
		name := used.reserve(path.Base(src.Path))
		if spec.Name != "" {
			name = spec.Name
		}
		if wanted, _ := p.selection(src); !wanted {
			continue
		}
		place, err := resolver.Resolve(ctx, src)
		if err != nil {
			return nil, err
		}
		if _, ok := place.(*local.FS); !ok {
			p.workers = 8
		}
		info, err := place.Stat(ctx, src.Path)
		if err != nil {
			if files.CodeOf(err) == files.Offline {
				return nil, err
			}
			if options.Resume && spec.Kind == api.Move && files.CodeOf(err) == files.NotFound {
				continue
			}
			control.Problem(Failure{Location: src, Tree: true}, err)
			continue
		}
		if info.Mounted != "" && (spec.Kind == api.Delete || spec.Kind == api.Move || spec.Kind == api.Trash) {
			control.Problem(Failure{Location: src, Tree: true}, &files.Error{Code: files.Mounted, Path: info.Mounted})
			continue
		}
		if spec.Dest != nil && sameFS(src, *spec.Dest) {
			if err := safeDestination(place, src.Path, path.Join(spec.Dest.Path, name), info.Entry.Kind); err != nil {
				return nil, err
			}
		}
		root := &paths{source: src, place: place, relative: name, inode: info.Inode}
		if spec.Dest != nil {
			root.target = path.Join(spec.Dest.Path, name)
			if spec.Kind == api.Move && sameFS(src, *spec.Dest) {
				_, disk := place.(*local.FS)
				root.direct = !disk || local.SameDevice(src.Path, spec.Dest.Path)
			}
		}
		err = p.add(&item{paths: root, entry: info.Entry})
		if err != nil {
			return nil, err
		}
	}
	return p, nil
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

// A failed rmdir permits retrying rmdir alone. Only an unread tree may select new descendants.
func (p *plan) selection(loc api.Location) (wanted, read bool) {
	if len(p.options.Retry) == 0 {
		return true, true
	}
	for _, failed := range p.options.Retry {
		if !sameFS(loc, failed.Location) {
			continue
		}
		if strings.HasPrefix(failed.Path, loc.Path+"/") ||
			failed.Tree && strings.HasPrefix(loc.Path, failed.Path+"/") {
			return true, true
		}
		if failed.Path == loc.Path {
			wanted = true
			read = read || failed.Tree
		}
	}
	return wanted, read
}

func (p *plan) add(next *item) error {
	if err := p.control.Check(); err != nil {
		return err
	}
	read := true
	if len(p.options.Retry) > 0 {
		src := next.source()
		var wanted bool
		wanted, read = p.selection(src)
		if !wanted {
			return nil
		}
		for _, failed := range p.options.Retry {
			if failed.Identity != "" && sameFS(src, failed.Location) && failed.Path == src.Path {
				next.sourceID = &failed.Identity
				break
			}
		}
	}
	if next.entry.Kind == files.Other {
		next.incomplete = true
		p.problem(next, unsupported(next.source().Path), false)
		return nil
	}
	if next.entry.Kind == files.Dir && next.parent != nil {
		next.setTarget(next.target())
	}
	if p.dest != nil && next.mayExist() {
		info, err := p.dest.Stat(p.ctx, next.target())
		switch files.CodeOf(err) {
		case files.Offline:
			return err
		case files.NotFound:
		default:
			if err != nil {
				next.incomplete = true
				p.problem(next, err, next.entry.Kind == files.Dir)
				return nil
			}
			if err := p.conflict(next, info); err != nil {
				return err
			}
		}
	}
	var children []files.Entry
	next.whole = next.entry.Kind == files.Dir && next.location().direct &&
		next.existing == nil && len(p.options.Retry) == 0
	if read && next.entry.Kind == files.Dir && p.spec.Kind != api.Trash && !next.whole {
		entries, err := local.ListTree(p.ctx, next.place(), next.source().Path)
		if err != nil {
			if files.CodeOf(err) == files.Offline {
				return err
			}
			next.incomplete = true
			p.problem(next, err, next.entry.Kind == files.Dir)
			return nil
		}
		children = entries
	}
	p.items = append(p.items, next)
	p.bytes += next.size()
	return p.children(next, children)
}

func (p *plan) expand(task *item) error {
	entries, err := local.ListTree(p.ctx, task.place(), task.source().Path)
	if err != nil {
		return err
	}
	count, size := len(p.items), p.bytes
	task.paths.direct = false
	if err := p.children(task, entries); err != nil {
		p.items, p.bytes = p.items[:count], size
		return err
	}
	task.whole = false
	p.control.Grow(int64(len(p.items)-count), p.bytes-size)
	return p.space(p.bytes - size)
}

func (p *plan) children(parent *item, entries []files.Entry) error {
	nodes := make([]item, len(entries))
	for i, entry := range entries {
		if !validName(entry.Name) {
			parent.incomplete = true
			p.problem(parent, invalid(entry.Name), false)
			continue
		}
		child := &nodes[i]
		child.parent, child.entry = parent, entry
		if err := p.add(child); err != nil {
			return err
		}
		if child.incomplete {
			parent.incomplete = true
		}
	}
	return nil
}

func (p *plan) conflict(next *item, info files.Details) error {
	next.existing = &info
	if next.entry.Kind == files.Dir && info.Entry.Kind == files.Dir {
		return nil
	}
	rel := next.relative()
	original := p.options.Original[rel]
	if p.options.Resume && original != api.Skip && original != api.Rename {
		same, err := p.matches(next, info.Entry)
		if err != nil {
			return err
		}
		next.resumed = same
		next.replace = same && original == api.Overwrite
	}
	if !next.resumed {
		p.conflicts = append(p.conflicts, api.Conflict{Path: rel, Source: next.entry, Dest: info.Entry})
	}
	return nil
}

func sameEntry(a, b files.Entry) bool {
	return a.Kind == b.Kind && a.Size == b.Size && a.Modified == b.Modified && a.Target == b.Target
}

func Choice(answer api.Answer, conflict api.Conflict) api.Resolution {
	choice := answer.Conflicts
	if perFile, ok := answer.Files[conflict.Path]; ok {
		choice = perFile
	}
	if choice == api.Newer {
		if conflict.Dest.Modified >= conflict.Source.Modified {
			return api.Skip
		}
		return api.Overwrite
	}
	return choice
}

func (p *plan) decide(answer api.Answer) error {
	var needed int64
	for _, item := range p.items {
		if item.parent != nil {
			if item.paths != nil {
				item.setTarget(join(item.parent.target(), item.entry.Name))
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
			choice := Choice(answer, api.Conflict{Path: item.relative(), Source: item.entry, Dest: old})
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
			offset, err := p.partial(item, p.partID(item))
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

func (p *plan) freeName(target string) (string, error) {
	dir, name := path.Split(target)
	if p.reserved == nil {
		p.reserved = make(map[string]bool)
		for _, t := range p.items {
			p.reserved[t.target()] = true
		}
	}
	for i := 2; ; i++ {
		if err := p.control.Check(); err != nil {
			return "", err
		}
		candidate := dir + numbered(name, i)
		if p.reserved[candidate] {
			continue
		}
		_, err := p.dest.Stat(p.ctx, candidate)
		if files.CodeOf(err) == files.NotFound {
			p.reserved[candidate] = true
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
}
