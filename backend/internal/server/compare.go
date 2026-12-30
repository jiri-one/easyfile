package server

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/ftp"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func (s *Server) compare(w http.ResponseWriter, r *http.Request) {
	var q api.Compare
	if !decode(w, r, &q) {
		return
	}
	if !local.ValidPath(q.Left.Path) || !local.ValidPath(q.Right.Path) {
		writeError(w, invalid)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	q.Left.Path, q.Right.Path = path.Clean(q.Left.Path), path.Clean(q.Right.Path)
	q.Left = s.MapNFS(ctx, q.Left)
	q.Right = s.MapNFS(ctx, q.Right)
	places, err := s.comparison(ctx, &q)
	if err != nil {
		writeError(w, err)
		return
	}
	results, err := compare.Start(ctx, places[0], places[1], q)
	if err != nil {
		writeError(w, err)
		return
	}
	streamResults(ctx, w, results, func(d api.Difference) bool { return d.Done != nil })
}

func (s *Server) comparison(ctx context.Context, q *api.Compare) ([2]files.FS, error) {
	var places [2]files.FS
	var keys [2]string
	for i, loc := range []*api.Location{&q.Left, &q.Right} {
		place, err := s.Resolve(ctx, *loc)
		if err != nil {
			return places, err
		}
		places[i] = place
		loc.Path = path.Clean(loc.Path)
		if _, ok := place.(*ftp.FS); ok {
			if !compare.Supported(place) {
				return places, &files.Error{Code: files.Unsupported, Path: loc.Path}
			}
			continue
		}
		if loc.FS == "" || loc.FS == api.Local {
			keys[i] = s.Identity.Key()
		} else if peer, ok := s.net.connections.Peer(loc.FS); ok {
			keys[i] = peer.Key
		}
		d, err := comparisonRoot(ctx, place, loc.Path)
		if err != nil {
			return places, err
		}
		if d.Entry.Kind != files.Dir && d.Entry.TargetKind != files.Dir {
			return places, invalid
		}
		if _, ok := place.(*remote.Client); ok && d.Real == "" {
			return places, &files.Error{Code: files.UpdateNeeded, Path: loc.Path}
		}
		if !local.ValidPath(d.Real) {
			return places, invalid
		}
		loc.Path = path.Clean(d.Real)
	}
	if q.Left.FS == q.Right.FS || keys[0] != "" && keys[0] == keys[1] {
		a, b := strings.TrimSuffix(q.Left.Path, "/")+"/", strings.TrimSuffix(q.Right.Path, "/")+"/"
		if strings.HasPrefix(a, b) || strings.HasPrefix(b, a) {
			return places, &files.Error{Code: files.Invalid, Err: errors.New("overlap: one folder contains the other")}
		}
	}
	return places, nil
}

func comparisonRoot(ctx context.Context, place files.FS, name string) (files.Details, error) {
	if peer, ok := place.(*remote.Client); ok {
		return peer.ComparisonRoot(ctx, name)
	}
	d, err := place.Stat(ctx, name)
	disk, ok := place.(*local.FS)
	if err != nil || !ok || d.Real == "" {
		return d, err
	}
	if d.Entry.Kind == files.Link {
		if err := disk.FolderMount(ctx, d.Real, &d); err != nil {
			return d, err
		}
	}
	if d.FSType == "autofs" && d.Mount == d.Real {
		if err := local.ProbeMount(ctx, local.Decode(d.Real)); err != nil {
			return d, &files.Error{Code: files.Denied, Path: name, Err: err}
		}
	}
	return d, nil
}
