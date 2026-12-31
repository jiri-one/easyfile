package mount

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

// An unverified export can delay a job but must never decide where it runs.
func Aliases(ctx context.Context, file string, connections []api.Connection, before, after api.JobSpec) ([]api.Location, *api.Location) {
	var table []export
	if len(connections) > 0 {
		table = exports(file)
		if !slices.ContainsFunc(table, func(e export) bool { return e.host != "" || e.idle }) {
			table = nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	woken := make(map[string]bool)
	alias := func(original, mapped api.Location) api.Location {
		if original != mapped {
			return original
		}
		if len(table) == 0 || original.FS != "" && original.FS != api.Local {
			return api.Location{}
		}
		p := path.Clean(original.Path)
		e := containing(table, p)
		if e.idle && !woken[e.mount] && local.ValidPath(original.Path) {
			woken[e.mount] = true
			if local.ProbeMount(ctx, local.Decode(e.mount)) == nil {
				table = exports(file)
				e = containing(table, p)
			}
		}
		if e.host != "" {
			for _, c := range connections {
				if matches(c, e) {
					return api.Location{FS: c.ID, Path: path.Join(e.root, strings.TrimPrefix(p, e.mount))}
				}
			}
		}
		return api.Location{}
	}
	var sources []api.Location
	for i, src := range before.Sources {
		if other := alias(src, after.Sources[i]); other.Path != "" {
			sources = append(sources, other)
		}
	}
	var dest *api.Location
	if before.Dest != nil {
		if other := alias(*before.Dest, *after.Dest); other.Path != "" {
			dest = &other
		}
	}
	return sources, dest
}
