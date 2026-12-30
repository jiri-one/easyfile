package operations

import (
	"path"
	"slices"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func relative(spec api.JobSpec, source string) string {
	return strings.TrimPrefix(path.Clean(source), strings.TrimSuffix(path.Clean(spec.Base.Path), "/")+"/")
}

func (p *plan) syncParents(t *item) error {
	dir := path.Clean(p.spec.Dest.Path)
	for part := range strings.SplitSeq(path.Dir(t.relative()), "/") {
		if part == "." {
			break
		}
		dir = join(dir, part)
		if _, ok := p.conflicts.Folders[dir]; ok {
			continue
		}
		info, err := p.dest.Stat(p.ctx, dir)
		if err == nil && info.Entry.Kind != files.Dir {
			return &files.Error{Code: files.Exists, Path: dir}
		}
		if err := p.destination(dir, info, err); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) syncConflict(t *item, rel string, info files.Details) error {
	previous, known := p.options.Approved[rel]
	if p.options.Resume {
		if !known || previous.Identity != "" && t.entry.Kind == info.Entry.Kind {
			handled, err := p.resumeConflict(t, rel, info)
			if handled || err != nil {
				return err
			}
			t.replace = true
			return nil
		}
	} else {
		seen, ok := p.spec.Seen[rel]
		t.replace = ok && seen.Dest.Matches(info.Entry)
	}
	// A refused target must not look like damaged output on the next run.
	if p.conflicts.Targets == nil {
		p.conflicts.Targets = make(map[string]Approval)
	}
	var approval Approval
	if t.replace {
		approval.Identity = info.Identity()
	} else {
		code := files.Exists
		if _, seen := p.spec.Seen[rel]; seen {
			code = files.Changed
		}
		p.problem(t, &files.Error{Code: code, Path: t.target()}, t.entry.Kind == files.Dir)
		t.skip = true
	}
	p.conflicts.Targets[rel] = approval
	return nil
}

func (p *plan) wholeRemoval() bool {
	return p.spec.Kind == api.Trash || p.spec.Kind == api.Delete && p.spec.Base != nil
}

func (p *plan) checkRemoval(t *item) error {
	name := t.source().Path
	seen := p.spec.Seen[t.relative()]
	if seen.Tree == nil {
		return p.unchanged(t)
	}
	var children []files.Entry
	var collect func(string, files.Entry)
	if p.spec.Kind == api.Delete {
		collect = func(name string, e files.Entry) {
			e.Name = name
			children = append(children, e)
		}
	}
	if err := compare.CheckTree(p.ctx, t.place(), name, *seen.Tree, collect); err != nil {
		return err
	}
	d, err := t.place().Stat(p.ctx, name)
	if err != nil || d.Mounted != "" || d.Inode != t.paths.inode || !sameEntry(t.entry, d.Entry) {
		return changed(name)
	}
	// Delete only names from the checked walk. A new child will keep its folder.
	for _, e := range slices.Backward(children) {
		if err := p.control.Check(); err != nil {
			return err
		}
		now, err := t.place().Stat(p.ctx, e.Name)
		if err != nil || now.Entry.Kind != e.Kind || e.Kind != files.Dir && !sameEntry(now.Entry, e) {
			return changed(e.Name)
		}
		if err := t.place().Remove(p.ctx, e.Name); err != nil {
			return err
		}
	}
	return nil
}
