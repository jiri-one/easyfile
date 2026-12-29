//go:build linux && !android && (amd64 || arm64)

package server

import (
	"path/filepath"

	"github.com/jiri-one/easyfile/backend/internal/mount"
)

func (s *Server) startMount() func() {
	m := mount.New(filepath.Dir(s.Dirs.Socket), s.Dirs.State, s, s.net.connections.List)
	if s.LocalPath == nil {
		s.LocalPath = m.LocalPath
	}
	busy := s.Busy
	s.Busy = func() bool { return m.Busy() || busy != nil && busy() }
	return m.Close
}
