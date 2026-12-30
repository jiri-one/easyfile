package compare

import (
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type folder struct {
	row     api.Difference
	entries [2][]files.Entry
	err     [2]error
}

func (s *scan) read(group []folder) {
	var wg sync.WaitGroup
	for i := range s.sides {
		side := &s.sides[i]
		wg.Go(func() {
			for j := range group {
				if s.ctx.Err() != nil {
					return
				}
				f := &group[j]
				if f.row.Path != "" && (i == 0 && f.row.Left == nil || i == 1 && f.row.Right == nil) {
					continue
				}
				name := path.Join(side.root, f.row.Path)
				if disk, ok := side.place.(*local.FS); ok {
					f.entries[i], f.err[i] = disk.ListCompare(s.ctx, name)
				} else {
					f.entries[i], f.err[i] = local.ListTree(s.ctx, side.place, name)
				}
				if f.err[i] == nil {
					f.err[i] = order(name, f.entries[i])
				}
			}
		})
	}
	wg.Wait()
}

func order(dir string, entries []files.Entry) error {
	slices.SortFunc(entries, func(a, b files.Entry) int { return strings.Compare(a.Name, b.Name) })
	for i, e := range entries {
		if e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, "/\x00") ||
			i > 0 && e.Name == entries[i-1].Name || e.Size < 0 ||
			e.Kind != files.File && e.Kind != files.Link && e.Kind != files.Dir && e.Kind != files.Other {
			return &files.Error{Code: files.Invalid, Path: dir}
		}
	}
	return nil
}

func (s *scan) children(group []folder, tree *api.Difference) {
	visit := func() {
		s.read(group)
		for j := range group {
			if s.ctx.Err() != nil {
				return
			}
			f := &group[j]
			row := &f.row
			if tree == nil && (row.Left == nil || row.Right == nil) {
				row.Tree = &api.TreeSize{}
				s.walk(f, row)
				if row.Tree != nil {
					s.send(*row)
				}
			} else {
				s.walk(f, tree)
			}
			*f = folder{}
		}
	}
	if tree == nil {
		select {
		case s.slots <- struct{}{}:
			s.workers.Go(func() { defer func() { <-s.slots }(); visit() })
			return
		default:
		}
	}
	visit()
}

func (s *scan) walk(f *folder, tree *api.Difference) {
	for i, err := range f.err {
		if err != nil {
			s.problem(f.row.Path, i, err)
			if tree != nil {
				tree.Tree = nil
			}
			return
		}
	}
	var children []folder
	var hashes []api.Difference
	a, b := f.entries[0], f.entries[1]
	for len(a)+len(b) > 0 {
		if s.ctx.Err() != nil || tree != nil && tree.Tree == nil {
			return
		}
		var left, right *files.Entry
		if len(b) == 0 || len(a) > 0 && a[0].Name <= b[0].Name {
			left, a = &a[0], a[1:]
		}
		if len(b) > 0 && (left == nil || b[0].Name == left.Name) {
			right, b = &b[0], b[1:]
		}
		if s.filter.Skip(left) || s.filter.Skip(right) {
			if tree != nil {
				tree.LeftOut = true
			}
			continue
		}
		e := left
		if e == nil {
			e = right
		}
		if left != nil && left.Kind != files.Dir {
			s.sides[0].count.Add(1)
		}
		if right != nil && right.Kind != files.Dir {
			s.sides[1].count.Add(1)
		}
		if tree != nil {
			if e.Kind != files.Dir {
				tree.Tree.Files++
				tree.Tree.Bytes += e.Size
				continue
			}
			tree.Tree.Dirs++
		}
		d := api.Difference{Left: left, Right: right}
		both := left != nil && right != nil && left.Kind == right.Kind
		if both && (e.Kind == files.Link && left.Target == right.Target ||
			e.Kind == files.File && left.Size == right.Size && !s.content && files.EqualTime(left.Modified, right.Modified)) {
			s.same.Add(1)
			continue
		}
		d.Path = path.Join(f.row.Path, e.Name)
		if e.Kind == files.Dir && (both || left == nil || right == nil) {
			children = append(children, folder{row: d})
			if len(children) == remote.BatchSize {
				s.children(children, tree)
				children = nil
			}
			continue
		}
		if both && !files.EqualTime(left.Modified, right.Modified) {
			d.Newer = "left"
			if left.Modified < right.Modified {
				d.Newer = "right"
			}
		}
		if both && s.content && e.Kind == files.File && left.Size == right.Size {
			hashes = append(hashes, d)
			if len(hashes) == files.MaxStats {
				s.contents(hashes)
				hashes = nil
			}
		} else {
			s.send(d)
		}
	}
	if len(children) > 0 {
		s.children(children, tree)
	}
	if len(hashes) > 0 {
		s.contents(hashes)
	}
}
