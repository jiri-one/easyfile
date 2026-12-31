package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
)

func listen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	ln, err := net.Listen("unix", path)
	if errors.Is(err, syscall.EADDRINUSE) {
		conn, e := net.DialTimeout("unix", path, time.Second)
		if e == nil {
			conn.Close()
			return nil, err
		}
		i, statErr := os.Lstat(path)
		if !errors.Is(e, syscall.ECONNREFUSED) || statErr != nil || i.Mode()&os.ModeSocket == 0 {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		ln, err = net.Listen("unix", path)
	}
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

func (s *Server) Serve(ctx context.Context, idle time.Duration) error {
	ln, err := listen(s.Dirs.Socket)
	if err != nil {
		return err
	}
	defer ln.Close()
	defer s.closeNetwork()
	defer s.startMount()()
	defer s.Jobs.Close()
	if s.Settings().Listen {
		if err := s.setListen(true); err != nil {
			return err
		}
	}
	s.Jobs.Restart()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var active atomic.Int64
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active.Add(1)
		defer func() { last.Store(time.Now().UnixNano()); active.Add(-1) }()
		s.ServeHTTP(w, r)
	})
	srv := &http.Server{
		Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	if idle > 0 {
		go func() {
			t := time.NewTimer(idle)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if active.Load() > 0 || s.Settings().Listen || s.Jobs.Busy() || s.Busy != nil && s.Busy() {
						last.Store(time.Now().UnixNano())
					}
					wait := idle - time.Since(time.Unix(0, last.Load()))
					if wait <= 0 {
						cancel()
						return
					}
					t.Reset(wait)
				}
			}
		}()
	}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	close(s.Started)
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
