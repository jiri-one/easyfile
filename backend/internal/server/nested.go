package server

import (
	"errors"
	"os"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func (f *ticketFS) nested(base, rel string, tree, metadata bool) (*os.Root, string, error) {
	name := rel
	for name != "." && !f.access.Names[name] {
		name = path.Dir(name)
	}
	parent := name == "."
	if parent {
		if !metadata || !f.hasChild(rel) {
			return nil, "", unauthorized
		}
		name = rel
	}
	root, _, err := f.root(base, true)
	if err != nil {
		return nil, "", err
	}
	for rest := local.Decode(name); rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, "/")
		info, err := root.Lstat(part)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			root.Close()
			return nil, "", files.Wrap(path.Join(base, rel), err)
		}
		if info == nil || !info.IsDir() {
			if !parent && !tree && name == rel && rest == "" {
				return root, part, nil
			}
			root.Close()
			if err != nil {
				return nil, "", files.Wrap(path.Join(base, rel), err)
			}
			return nil, "", unauthorized
		}
		child, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, "", files.Wrap(path.Join(base, rel), err)
		}
		now, err := child.Stat(".")
		if err != nil || !os.SameFile(info, now) {
			child.Close()
			return nil, "", unauthorized
		}
		root = child
	}
	if rel == name {
		return root, ".", nil
	}
	return root, local.Decode(strings.TrimPrefix(rel, name+"/")), nil
}

func (f *ticketFS) hasChild(rel string) bool {
	for name := range f.access.Names {
		if strings.HasPrefix(name, rel+"/") {
			return true
		}
	}
	return false
}
