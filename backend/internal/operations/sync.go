package operations

import (
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func relative(spec api.JobSpec, source string) string {
	return strings.TrimPrefix(path.Clean(source), strings.TrimSuffix(path.Clean(spec.Base.Path), "/")+"/")
}

func validateSync(spec api.JobSpec) error {
	if spec.Name != "" || spec.Conflicts != "" || spec.Base == nil || !local.ValidPath(spec.Base.Path) ||
		sameFS(*spec.Base, *spec.Dest) && compare.Overlap(path.Clean(spec.Base.Path), path.Clean(spec.Dest.Path)) {
		return invalid("")
	}
	if _, err := compare.Parse(spec.LeaveOut); err != nil {
		return err
	}
	names := make(map[string]bool, len(spec.Sources))
	for _, src := range spec.Sources {
		name := relative(spec, src.Path)
		if !sameFS(src, *spec.Base) || name == "" || path.IsAbs(name) || names[name] {
			return invalid(src.Path)
		}
		names[name] = true
	}
	for name := range names {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if names[parent] {
				return invalid(name)
			}
		}
	}
	for name, e := range spec.Replace {
		if !names[name] || e.Size < 0 || e.Kind != files.File && e.Kind != files.Link ||
			(e.Kind == files.Link) != (e.Target != "") || strings.ContainsRune(e.Target, 0) {
			return invalid(name)
		}
	}
	return nil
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
		seen, ok := p.spec.Replace[rel]
		now := info.Entry
		if ok && t.entry.Kind == now.Kind && seen.Kind == now.Kind && seen.Size == now.Size &&
			seen.Target == now.Target && files.EqualTime(seen.Modified, now.Modified) {
			t.replace = true
		}
	}
	// A refused target must not look like damaged output on the next run.
	if p.conflicts.Targets == nil {
		p.conflicts.Targets = make(map[string]Approval)
	}
	var approval Approval
	if t.replace {
		approval.Identity = info.Identity()
	} else {
		p.problem(t, &files.Error{Code: files.Exists, Path: t.target()}, t.entry.Kind == files.Dir)
		t.skip = true
	}
	p.conflicts.Targets[rel] = approval
	return nil
}
