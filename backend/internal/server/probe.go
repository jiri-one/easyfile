package server

import (
	"errors"
	"os"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func (f *ticketFS) probe(p, name string) (any, error) {
	const prefix = "easyfile-probe-"
	suffix, ok := strings.CutPrefix(name, prefix)
	if !ok || len(suffix) != 26 || strings.Trim(suffix, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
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
		d, err := operations.DirectoryID(path.Dir(p))
		if files.CodeOf(err) == files.NotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		ids[i] = &operations.Folder{Device: d.Device, Inode: d.Inode}
	}
	return ids, nil
}
