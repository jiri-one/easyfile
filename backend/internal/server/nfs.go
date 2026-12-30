package server

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/mount"
)

func (s *Server) mapNFS(ctx context.Context, locations []api.Location, lastIsFolder bool) {
	if Machine(ctx) == "" {
		mount.Map(ctx, s.Dirs.MountInfo, s.net.connections.List(), s, locations, lastIsFolder)
	}
}

func (s *Server) MapNFS(ctx context.Context, location api.Location) api.Location {
	locations := []api.Location{location}
	s.mapNFS(ctx, locations, true)
	return locations[0]
}

func (s *Server) mapJob(ctx context.Context, spec *api.JobSpec) {
	if spec.Kind == api.Delete || spec.Kind == api.Trash {
		return
	}
	if spec.Kind == api.Sync {
		s.mapSync(ctx, spec)
		return
	}
	locations := slices.Clone(spec.Sources)
	if spec.Dest != nil {
		locations = append(locations, *spec.Dest)
	}
	s.mapNFS(ctx, locations, spec.Dest != nil && spec.Kind != api.Pack)
	if spec.Kind == api.Move {
		for i, source := range spec.Sources {
			if source.FS != locations[i].FS {
				if mounted, err := s.Local.Mounted(source.Path); mounted != "" || err != nil {
					locations[i] = source
				}
			}
		}
	}
	spec.Sources = locations[:len(spec.Sources)]
	if spec.Dest != nil {
		spec.Dest = &locations[len(spec.Sources)]
	}
}

func (s *Server) mapSync(ctx context.Context, spec *api.JobSpec) {
	if spec.Base == nil || spec.Dest == nil {
		return
	}
	locations := append(slices.Clone(spec.Sources), *spec.Base)
	s.mapNFS(ctx, locations, true)
	base := locations[len(spec.Sources)]
	prefix := strings.TrimSuffix(path.Clean(spec.Base.Path), "/") + "/"
	for i, src := range spec.Sources {
		rel, ok := strings.CutPrefix(path.Clean(src.Path), prefix)
		// Resolving a parent link must not change the path the user approved.
		if !ok || locations[i].FS != base.FS || locations[i].Path != path.Join(base.Path, rel) {
			return
		}
	}
	spec.Base = &base
	spec.Sources = locations[:len(spec.Sources)]
	dest := s.MapNFS(ctx, *spec.Dest)
	spec.Dest = &dest
}
