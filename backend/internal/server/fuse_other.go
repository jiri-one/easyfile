//go:build !linux || android || (!amd64 && !arm64)

package server

func (s *Server) startMount() func() { return func() {} }
