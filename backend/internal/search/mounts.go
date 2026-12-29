package search

import (
	"context"
	"os/exec"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type mountKind int

const (
	kernel mountKind = iota + 1
	automount
	network
)

func mounts(file string) map[string]mountKind {
	table, _ := local.Mounts(file)
	out := make(map[string]mountKind)
	for _, m := range table {
		p := local.Encode(m.Path)
		switch {
		case m.Kernel():
			out[p] = kernel
		case m.Type == "autofs":
			out[p] = automount
		case m.Kind == api.Network:
			out[p] = network
		default:
			delete(out, p)
		}
	}
	return out
}

func (s *scan) canEnter(p string) bool {
	switch s.mounts[p] {
	case kernel:
		return false
	case network:
		// A blocked statfs on a hard NFS mount cannot be cancelled in a goroutine.
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		defer cancel()
		if exec.CommandContext(ctx, "stat", "-f", local.Decode(p)).Run() == nil {
			return true
		}
		fallthrough
	case automount:
		s.unreadable.Add(1)
		return false
	}
	return true
}
