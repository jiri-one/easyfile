package server

import (
	"context"
	"errors"
	"os"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func validProbe(name string) bool {
	suffix, ok := strings.CutPrefix(name, "easyfile-probe-")
	return ok && len(suffix) == 26 && strings.Trim(suffix, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

func probePartial(_ context.Context, req *fileRequest) (any, error) {
	f, ok := req.place.(*ticketFS)
	if !ok || f.access.Rights != api.Write || len(f.access.Names) == 0 {
		return nil, unauthorized
	}
	part := req.request.URL.Query().Get("part")
	if !validProbe(part) {
		return nil, invalid
	}
	var name string
	err := f.write(req.Path, true, func(at string) error {
		var err error
		name, err = local.ProbePartial(at, part)
		return err
	})
	return map[string]string{"name": name}, err
}

func (f *ticketFS) probe(p, name string) (any, error) {
	if !validProbe(name) {
		return nil, invalid
	}
	root, rel, err := f.root(p, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, files.Wrap(p, err)
	}
	if !info.IsDir() {
		rel = path.Dir(rel)
	}
	_, err = root.Lstat(path.Join(rel, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, files.Wrap(p, err)
	}
	return map[string]bool{"probe": err == nil}, nil
}

func sourceParents(place files.FS, paths []string) ([]*operations.Folder, error) {
	ids := make([]*operations.Folder, len(paths))
	var disk *local.FS
	switch f := place.(type) {
	case *local.FS:
		disk = f
	case *ticketFS:
		disk = f.disk
	}
	ctx := context.Background()
	if disk != nil {
		ctx = disk.WithMountTable(ctx)
	}
	for i, p := range paths {
		if !local.ValidPath(p) {
			return nil, invalid
		}
		p = path.Clean(p)
		switch f := place.(type) {
		case *local.FS:
		case *ticketFS:
			if (f.access.Rights != api.Read && f.access.Rights != api.ReadMove) || !f.access.Paths[p] {
				return nil, unauthorized
			}
		default:
			return nil, invalid
		}
		d, err := operations.DirectoryID(ctx, disk, path.Dir(p))
		if files.CodeOf(err) == files.NotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		ids[i] = &operations.Folder{Mount: d.Mount, Type: d.FSType, Inode: d.Inode}
	}
	return ids, nil
}
