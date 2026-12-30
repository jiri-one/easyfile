package server

import (
	"context"
	"net/http"
	"path"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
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
	if s.overlappingPeers(q.Left, q.Right) {
		writeError(w, invalid)
		return
	}
	left, err := s.Resolve(ctx, q.Left)
	if err != nil {
		writeError(w, err)
		return
	}
	right, err := s.Resolve(ctx, q.Right)
	if err != nil {
		writeError(w, err)
		return
	}
	results, err := compare.Start(ctx, left, right, q)
	if err != nil {
		writeError(w, err)
		return
	}
	streamResults(ctx, w, results, func(d api.Difference) bool { return d.Done != nil })
}

func (s *Server) overlappingPeers(a, b api.Location) bool {
	if a.FS == b.FS || !compare.Overlap(path.Clean(a.Path), path.Clean(b.Path)) {
		return false
	}
	left, ok := s.net.connections.Peer(a.FS)
	if !ok || left.Key == "" {
		return false
	}
	right, ok := s.net.connections.Peer(b.FS)
	return ok && left.Key == right.Key
}
