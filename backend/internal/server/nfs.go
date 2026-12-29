package server

import (
	"context"
	"slices"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/mount"
)

func (s *Server) mapNFS(ctx context.Context, locations []api.Location) {
	if Machine(ctx) == "" {
		mount.Map(ctx, s.Dirs.MountInfo, s.net.connections.List(), s, locations)
	}
}

func (s *Server) MapNFS(ctx context.Context, location api.Location) api.Location {
	locations := []api.Location{location}
	s.mapNFS(ctx, locations)
	return locations[0]
}

func (s *Server) mapJob(ctx context.Context, spec *api.JobSpec) {
	if spec.Kind == api.Delete || spec.Kind == api.Trash {
		return
	}
	locations := slices.Clone(spec.Sources)
	if spec.Dest != nil {
		locations = append(locations, *spec.Dest)
	}
	s.mapNFS(ctx, locations)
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
