package compare

import (
	"context"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func Validate(spec api.JobSpec) error {
	invalid := &files.Error{Code: files.Invalid}
	if spec.Base == nil || !local.ValidPath(spec.Base.Path) || spec.Name != "" || spec.Conflicts != "" {
		return invalid
	}
	switch spec.Kind {
	case api.Sync:
		if samePlace(spec.Base.FS, spec.Dest.FS) && Overlap(path.Clean(spec.Base.Path), path.Clean(spec.Dest.Path)) {
			return invalid
		}
		if _, err := Parse(spec.LeaveOut); err != nil {
			return err
		}
	case api.Trash, api.Delete:
		if len(spec.Seen) != len(spec.Sources) {
			return invalid
		}
	default:
		return invalid
	}
	names := make(map[string]bool, len(spec.Sources))
	prefix := strings.TrimSuffix(path.Clean(spec.Base.Path), "/") + "/"
	for _, src := range spec.Sources {
		name, ok := strings.CutPrefix(path.Clean(src.Path), prefix)
		if !ok || !samePlace(src.FS, spec.Base.FS) || name == "" || names[name] {
			return invalid
		}
		names[name] = true
	}
	for name := range names {
		for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
			if names[parent] {
				return invalid
			}
		}
	}
	for name, seen := range spec.Seen {
		if !names[name] || !validSeen(spec.Kind, seen) {
			return &files.Error{Code: files.Invalid, Path: name}
		}
	}
	return nil
}

func validSeen(kind api.JobKind, seen api.Seen) bool {
	if kind == api.Sync {
		return seen.Tree == nil && seen.Dest != nil && seen.Source.Kind == seen.Dest.Kind &&
			validVersion(seen.Source) && validVersion(*seen.Dest)
	}
	if seen.Dest != nil {
		return false
	}
	if t := seen.Tree; t != nil {
		return seen.Source.Kind == files.Dir && min(t.Files, t.Dirs, t.Bytes) >= 0
	}
	return validVersion(seen.Source)
}

func validVersion(v api.FileVersion) bool {
	return v.Size != nil && *v.Size >= 0 && v.Modified != nil &&
		(v.Kind == files.File && v.Target == "" || v.Kind == files.Link && v.Target != "" && !strings.ContainsRune(v.Target, 0))
}

func CheckTree(ctx context.Context, place files.FS, dir string, want api.TreeSize, keep bool) ([]files.Entry, error) {
	if disk, ok := place.(*local.FS); ok {
		ctx = disk.WithMountTable(ctx)
	}
	var s scan
	if keep {
		s.collected = []files.Entry{}
	}
	s.sides[0].place = place
	s.ctx, s.stop = context.WithCancel(ctx)
	defer s.stop()
	root := []folder{{row: api.Difference{Path: dir, Left: &files.Entry{Kind: files.Dir}, Tree: &api.TreeSize{}}}}
	s.readSide(root, 0)
	d := &root[0].row
	s.walk(&root[0], d)
	if s.ctx.Err() != nil || d.LeftOut || d.Tree == nil || *d.Tree != want {
		return nil, &files.Error{Code: files.Changed, Path: dir}
	}
	return s.collected, nil
}
