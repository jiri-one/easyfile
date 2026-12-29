package operations

import (
	"path"

	"github.com/jiri-one/easyfile/backend/internal/api"
)

type retryPath struct {
	fs, peer, name string
}

type selection struct {
	tree, below bool
	identity    string
}

type RetrySet map[retryPath]selection

func retryKey(loc api.Location) retryPath {
	if loc.Peer != nil {
		return retryPath{peer: loc.Peer.Key, name: loc.Path}
	}
	return retryPath{fs: orLocal(loc.FS), name: loc.Path}
}

func (r RetrySet) Add(f Failure) {
	key := retryKey(f.Location)
	if f.Member != "" {
		key.name = f.Member
	}
	entry := r[key]
	entry.tree = entry.tree || f.Tree
	if f.Identity != "" {
		entry.identity = f.Identity
	}
	r[key] = entry
	for {
		parent := path.Dir(key.name)
		if parent == key.name {
			return
		}
		key.name = parent
		ancestor := r[key]
		if ancestor.below {
			return
		}
		ancestor.below = true
		r[key] = ancestor
	}
}

func (r RetrySet) member(loc api.Location, name string) bool {
	if len(r) == 0 {
		return true
	}
	key := retryKey(loc)
	key.name = name
	if _, ok := r[key]; ok {
		return true
	}
	for {
		dir := path.Dir(key.name)
		if dir == key.name {
			return false
		}
		key.name = dir
		if r[key].tree {
			return true
		}
	}
}
