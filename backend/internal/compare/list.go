package compare

import (
	"context"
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

func List(ctx context.Context, place files.FS, dir string) ([]files.Entry, error) {
	if strict, ok := place.(interface {
		ListCompare(context.Context, string) ([]files.Entry, error)
	}); ok {
		return strict.ListCompare(ctx, dir)
	}
	return local.ListTree(ctx, place, dir)
}

func (s *scan) read(group []folder) {
	var wg sync.WaitGroup
	for i := range s.sides {
		wg.Go(func() { s.readSide(group, i) })
	}
	wg.Wait()
	for j := range group {
		for _, err := range group[j].err {
			if err != nil && files.CodeOf(err) == files.Offline {
				s.stop()
				return
			}
		}
	}
}

func (s *scan) readSide(group []folder, i int) {
	side := &s.sides[i]
	if peer, ok := side.place.(*remote.Client); ok && group[0].row.Path == "" {
		if s.content {
			if err := peer.Checksums(s.ctx, []string{}, nil); err != nil {
				group[0].err[i] = err
				return
			}
		}
		if _, err := peer.Stat(s.ctx, side.root); err != nil {
			group[0].err[i] = err
			return
		}
	}
	peer := remote.BatchPeer(side.place)
	var dirs []remote.BatchItem
	var selected []*folder
	for j := range group {
		f := &group[j]
		if f.row.Path != "" && (i == 0 && f.row.Left == nil || i == 1 && f.row.Right == nil) {
			continue
		}
		name := path.Join(side.root, f.row.Path)
		if len(name) > 2048 {
			peer = nil
		}
		dirs = append(dirs, remote.BatchItem{Path: name, Compare: true})
		selected = append(selected, f)
	}
	var reply []remote.BatchResult
	if peer != nil && len(dirs) > 1 {
		var err error
		reply, err = peer.Batch(s.ctx, "list", dirs)
		if err != nil {
			for _, f := range selected {
				f.err[i] = err
			}
			return
		}
	}
	for j, f := range selected {
		if s.ctx.Err() != nil {
			return
		}
		name := dirs[j].Path
		if reply == nil || reply[j].Separate {
			f.entries[i], f.err[i] = List(s.ctx, side.place, name)
		} else {
			f.entries[i], f.err[i] = reply[j].Entries, reply[j].Err()
			if f.err[i] == nil {
				f.err[i] = local.CheckTree(name, f.entries[i])
			}
		}
		if f.err[i] == nil {
			f.err[i] = order(name, f.entries[i])
		}
	}
}

func order(dir string, entries []files.Entry) error {
	slices.SortFunc(entries, func(a, b files.Entry) int { return strings.Compare(a.Name, b.Name) })
	for i, e := range entries {
		if e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, "/\x00") ||
			i > 0 && e.Name == entries[i-1].Name || e.Size < 0 || e.Kind == files.Link && e.Target == "" ||
			e.Kind != files.File && e.Kind != files.Link && e.Kind != files.Dir && e.Kind != files.Other {
			return &files.Error{Code: files.Invalid, Path: dir}
		}
	}
	return nil
}
