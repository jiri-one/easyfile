//go:build !linux || android

package server

func (s *Server) startMount() func() { return func() {} }
