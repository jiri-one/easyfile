package operations

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type item struct {
	source                           api.Location
	place                            files.FS
	entry                            files.Entry
	parent                           *item
	relative                         string
	target                           string
	existing                         *files.Details
	end                              int
	skip, replace, renamed, complete bool
	incomplete, resumed              bool
	trashID                          string
}

func (item *item) size() int64 {
	if item.entry.Kind == files.File {
		return item.entry.Size
	}
	return 0
}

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
}

func scan(ctx context.Context, resolver Resolver, spec api.JobSpec,
	control Control, options Options) (*plan, error) {
	p := &plan{ctx: ctx, control: control, spec: spec, options: options, workers: 4}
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
	for _, src := range spec.Sources {
		src.Path = path.Clean(src.Path)
		if !p.wanted(src) {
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
			control.Problem(src, err)
			continue
		}
		if info.Mounted != "" && (spec.Kind == api.Delete || spec.Kind == api.Move || spec.Kind == api.Trash) {
			control.Problem(src, &files.Error{Code: files.Mounted, Path: info.Mounted})
			continue
		}
		name := path.Base(src.Path)
		if spec.Name != "" {
			name = spec.Name
		}
		if spec.Dest != nil && sameFS(src, *spec.Dest) {
			if err := safeDestination(place, src.Path, path.Join(spec.Dest.Path, name), info.Entry.Kind); err != nil {
				return nil, err
			}
		}
		err = p.add(&item{source: src, place: place, entry: info.Entry, relative: name})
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

func (p *plan) wanted(loc api.Location) bool {
	if len(p.options.Retry) == 0 {
		return true
	}
	for _, failed := range p.options.Retry {
		if !sameFS(loc, failed) {
			continue
		}
		if loc.Path == failed.Path || strings.HasPrefix(loc.Path, failed.Path+"/") ||
			strings.HasPrefix(failed.Path, loc.Path+"/") {
			return true
		}
	}
	return false
}

func (p *plan) add(next *item) error {
	if err := p.control.Check(); err != nil {
		return err
	}
	if next.entry.Kind == files.Other {
		if next.parent != nil {
			next.parent.incomplete = true
		}
		p.control.Problem(next.source, unsupported(next.source.Path))
		return nil
	}
	if p.dest != nil {
		next.target = path.Join(p.spec.Dest.Path, next.relative)
		if next.parent == nil || next.parent.existing != nil && next.parent.existing.Entry.Kind == files.Dir {
			info, err := p.dest.Stat(p.ctx, next.target)
			switch files.CodeOf(err) {
			case files.Offline:
				return err
			case files.NotFound:
			default:
				if err != nil {
					p.control.Problem(next.source, err)
					return nil
				}
				next.existing = &info
				if next.entry.Kind != files.Dir || info.Entry.Kind != files.Dir {
					original := p.options.Original[next.relative]
					if p.options.Resume && original != api.Skip && original != api.Rename {
						same, err := p.matches(next, info.Entry)
						if err != nil {
							return err
						}
						next.resumed = same
						next.replace = same && original == api.Overwrite
					}
					if !next.resumed {
						conflict := api.Conflict{Path: next.relative, Source: next.entry, Dest: info.Entry}
						p.conflicts = append(p.conflicts, conflict)
					}
				}
			}
		}
	}
	var children []files.Entry
	if next.entry.Kind == files.Dir && p.spec.Kind != api.Trash {
		entries, err := local.ListTree(p.ctx, next.place, next.source.Path)
		if err != nil {
			if files.CodeOf(err) == files.Offline {
				return err
			}
			p.control.Problem(next.source, err)
			return nil
		}
		children = entries
	}
	p.items = append(p.items, next)
	p.bytes += next.size()
	for _, entry := range children {
		if !validName(entry.Name) {
			p.control.Problem(next.source, invalid(entry.Name))
			continue
		}
		child := next.source
		child.Path = path.Join(child.Path, entry.Name)
		if !p.wanted(child) {
			continue
		}
		node := &item{
			source: child, place: next.place, parent: next,
			entry: entry, relative: path.Join(next.relative, entry.Name),
		}
		if err := p.add(node); err != nil {
			return err
		}
		if node.incomplete || node.end == 0 {
			next.incomplete = true
		}
	}
	next.end = len(p.items)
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
			item.target = path.Join(item.parent.target, item.entry.Name)
			if item.parent.skip {
				item.skip = true
			}
		}
		if item.resumed {
			continue
		}
		if item.existing != nil && !item.skip {
			old := item.existing.Entry
			choice := Choice(answer, api.Conflict{Path: item.relative, Source: item.entry, Dest: old})
			switch {
			case item.entry.Kind == files.Dir && old.Kind == files.Dir:
			case choice == api.Skip:
				item.skip = true
			case choice == api.Rename:
				target, err := p.freeName(item.target)
				if err != nil {
					return err
				}
				item.target = target
				item.existing = nil
			case item.entry.Kind == files.Dir || old.Kind == files.Dir || old.Kind == files.Other:
				p.control.Problem(item.source, invalid(item.target))
				item.skip = true
			case choice == api.Overwrite:
				item.replace = true
			default:
				return &files.Error{Code: files.Exists, Path: item.target}
			}
		}

		if item.skip || p.dest == nil {
			continue
		}
		if p.spec.Kind == api.Move && sameFS(item.source, *p.spec.Dest) {
			if _, ok := p.dest.(*local.FS); !ok || local.SameDevice(item.source.Path, p.spec.Dest.Path) {
				continue
			}
		}
		if item.size() > 0 && needed > int64(^uint64(0)>>1)-item.size() {
			return invalid(item.source.Path)
		}
		needed += item.size()
	}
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
	ext := path.Ext(name)
	if ext == name || len(ext) > 100 {
		ext = ""
	}
	base := local.Decode(strings.TrimSuffix(name, ext))
	for i := 2; ; i++ {
		if err := p.control.Check(); err != nil {
			return "", err
		}
		suffix := " (" + strconv.Itoa(i) + ")" + ext
		candidate := dir + local.Encode(base[:min(len(base), 255-len(suffix))]) + suffix
		_, err := p.dest.Stat(p.ctx, candidate)
		if files.CodeOf(err) == files.NotFound {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
}
