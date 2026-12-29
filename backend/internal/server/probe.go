package server

import (
	"errors"
	"os"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/files"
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
