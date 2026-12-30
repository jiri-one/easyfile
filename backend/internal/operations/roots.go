package operations

import (
	"path"
	"slices"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type sourceGroup struct {
	place   files.FS
	paths   []string
	indices []int
}

func WriteTicket(spec api.JobSpec) api.TicketRequest {
	req := api.TicketRequest{Rights: api.Write, Paths: []string{spec.Dest.Path}}
	switch {
	case spec.Kind == api.Sync:
		for _, src := range spec.Sources {
			req.Names = append(req.Names, relative(spec, src.Path))
		}
	case spec.Kind == api.Pack:
		req.Paths[0] = path.Dir(spec.Dest.Path)
		req.Names = []string{path.Base(spec.Dest.Path)}
	case spec.Name != "":
		req.Names = []string{spec.Name}
	default:
		used := names{}
		for _, src := range spec.Sources {
			req.Names = append(req.Names, used.reserve(path.Base(path.Clean(src.Path))))
		}
	}
	return req
}

func (p *plan) roots(resolver Resolver) error {
	used := names{}
	for block := range slices.Chunk(p.spec.Sources, files.MaxStats) {
		if err := p.control.Check(); err != nil {
			return err
		}
		var roots []*item
		groups := map[string]*sourceGroup{}
		for _, src := range block {
			src.Path = path.Clean(src.Path)
			name := p.spec.Name
			if p.spec.Base != nil {
				name = relative(p.spec, src.Path)
			} else if name == "" {
				name = used.reserve(path.Base(src.Path))
			}
			if _, wanted := p.options.Retry[retryKey(src)]; len(p.options.Retry) > 0 && !wanted {
				continue
			}
			key := orLocal(src.FS)
			group := groups[key]
			if group == nil {
				place, err := resolver.Resolve(p.ctx, src)
				if err != nil {
					return err
				}
				p.use(place)
				group = &sourceGroup{place: place}
				groups[key] = group
			}
			group.indices = append(group.indices, len(roots))
			group.paths = append(group.paths, src.Path)
			source := &paths{source: src, place: group.place, relative: name}
			roots = append(roots, &item{paths: source})
		}
		input := make([]files.StatResult, len(roots))
		for id, group := range groups {
			found, err := p.stats(group.place, group.paths)
			if err != nil {
				return err
			}
			if err := p.parents(id, group, found); err != nil {
				return err
			}
			for i, index := range group.indices {
				input[index] = found[i]
			}
		}
		if err := p.addRoots(roots, input); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) addRoots(roots []*item, input []files.StatResult) error {
	selected := roots[:0]
	takes := p.spec.Kind == api.Delete || p.spec.Kind == api.Move || p.spec.Kind == api.Trash
	var targets []string
	for i, t := range roots {
		info, err := input[i].Details, input[i].Err
		src := t.source()
		if info.Mounted != "" && takes {
			err = &files.Error{Code: files.Mounted, Path: info.Mounted}
		}
		if seen, ok := p.spec.Seen[t.relative()]; ok && files.CodeOf(err) != files.Offline &&
			(err != nil || seen.Source.Kind != info.Entry.Kind || seen.Tree == nil && !seen.Source.Matches(info.Entry)) {
			err = changed(src.Path)
		}
		if err != nil {
			if files.CodeOf(err) == files.Offline {
				return err
			}
			if !p.options.Resume || !takes || files.CodeOf(err) != files.NotFound {
				p.lose(t)
				p.problem(t, err, true)
				continue
			}
			if p.spec.Kind != api.Move {
				continue
			}
		}
		t.entry, t.paths.inode = info.Entry, info.Inode
		if p.spec.Kind == api.Sync {
			if err := p.syncParents(t); err != nil {
				if files.CodeOf(err) == files.Offline {
					return err
				}
				p.lose(t)
				p.problem(t, err, true)
				continue
			}
		}
		if p.options.Resume && (t.entry.Kind == files.File || t.entry.Kind == files.Link) {
			t.stamps().source = info.Identity()
		}
		if dest := p.spec.Dest; dest != nil {
			t.setTarget(path.Join(dest.Path, t.relative()))
			if err := p.restoreName(t); err != nil {
				return err
			}
			if err == nil && sameFS(src, *dest) {
				if err := safeDestination(t.place(), src.Path, t.target(), t.entry.Kind); err != nil {
					return err
				}
				if p.spec.Kind == api.Move {
					_, disk := t.place().(*local.FS)
					t.paths.direct = !disk || local.SameDevice(src.Path, dest.Path)
				}
			}
			targets = append(targets, t.target())
		}
		selected = append(selected, t)
	}
	var output []files.StatResult
	if len(targets) > 0 {
		found, err := p.stats(p.dest, targets)
		if err != nil {
			return err
		}
		output = found
	}
	w := walk{plan: p}
	for i, t := range selected {
		var cached *files.StatResult
		if output != nil {
			cached = &output[i]
			if t.entry.Kind == "" {
				if files.CodeOf(cached.Err) == files.Offline {
					return cached.Err
				}
				if cached.Err != nil {
					p.problem(t, &files.Error{Code: files.NotFound, Path: t.source().Path}, true)
				}
				continue
			}
		}
		if err := w.add(t, cached, len(p.options.Retry) == 0); err != nil {
			return err
		}
	}
	if err := w.scanFolders(); err != nil {
		return err
	}
	p.items = slices.Grow(p.items, w.count)
	for _, t := range selected {
		w.collect(t)
	}
	return nil
}
