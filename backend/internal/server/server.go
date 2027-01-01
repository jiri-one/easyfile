package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/jobs"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

const Version = "0.3.3"

type Resolver interface {
	Resolve(context.Context, api.Location) (files.FS, error)
}

type Server struct {
	disks         diskTable
	Jobs          *jobs.Manager
	net           network
	Dirs          config.Dirs
	Mux           *http.ServeMux
	Local         *local.FS
	Identity      *peer.Identity
	Resolver      Resolver
	LocalPath     func(context.Context, api.Location) (string, error)
	SetListen     func(bool) error
	Busy          func() bool
	InitialEvents func() []api.Event
	Notify        func()
	Started       chan struct{}
	settingsMu    sync.RWMutex
	changeMu      sync.Mutex
	settings      api.Settings
	events        hub
}

func New(d config.Dirs) (*Server, error) {
	id, err := peer.Load(d.State)
	if err != nil {
		return nil, err
	}
	s := &Server{
		Dirs: d, Identity: id, Mux: http.NewServeMux(), Started: make(chan struct{}),
		Local: &local.FS{Home: d.Home, DataDir: d.Data, MountInfo: d.MountInfo, Storage: d.Storage, Changed: d.Changed},
	}
	host, _ := os.Hostname()
	s.settings.Name = cmp.Or(d.Name, host)
	data, err := os.ReadFile(s.settingsPath())
	if err == nil {
		err = json.Unmarshal(data, &s.settings)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	s.Mux.HandleFunc("GET /v1/info", s.info)
	s.Mux.HandleFunc("GET /v1/settings", s.settingsHandler)
	s.Mux.HandleFunc("PUT /v1/settings", s.settingsHandler)
	s.Mux.HandleFunc("GET /v1/events", s.subscribe)
	s.registerFiles()
	if err := s.registerNetwork(); err != nil {
		return nil, err
	}
	if err := s.registerJobs(); err != nil {
		return nil, err
	}
	return s, nil
}

type machineKey struct{}
type machine struct {
	key string
	fs  files.FS
}

func WithMachine(ctx context.Context, key string, restricted files.FS) context.Context {
	return context.WithValue(ctx, machineKey{}, machine{key, restricted})
}

func Machine(ctx context.Context) string {
	m, _ := ctx.Value(machineKey{}).(machine)
	return m.key
}

type requestBody struct {
	io.ReadCloser
	ctx     context.Context
	control *http.ResponseController
}

func (b *requestBody) Read(p []byte) (int, error) {
	b.control.SetReadDeadline(time.Now().Add(remote.Timeout))
	// The end of a ticket stops a read with its own deadline, which must not move again.
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := b.ReadCloser.Read(p)
	if err == nil || err == io.EOF {
		b.control.SetReadDeadline(time.Time{})
	} else if errors.Is(err, os.ErrDeadlineExceeded) {
		// A paused or stalled request goes on later, like one that lost its connection.
		err = &files.Error{Code: files.Offline, Err: err}
	}
	return n, err
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 {
		control := http.NewResponseController(w)
		control.SetReadDeadline(time.Now().Add(remote.Timeout))
		r.Body = &requestBody{r.Body, r.Context(), control}
	}
	if r.Header.Get("Content-Encoding") == remote.Packed {
		r.Body = remote.Unpack(r.Body, bodyLimit(r))
	}
	if r.Header.Get("Accept-Encoding") == remote.Packed {
		w = packedWriter{w}
	}
	if r.TLS != nil && Machine(r.Context()) == "" {
		writeError(w, &files.Error{Code: files.Unauthorized})
		return
	}
	if Machine(r.Context()) != "" {
		switch strings.SplitN(strings.TrimPrefix(r.URL.Path, "/v1/"), "/", 2)[0] {
		case "compare", "settings", "localpath", "connections", "ssh-hosts", "pairing", "devices", "undo":
			writeError(w, &files.Error{Code: files.Unauthorized})
			return
		}
	}
	s.Mux.ServeHTTP(w, r)
}

func (s *Server) Resolve(ctx context.Context, l api.Location) (files.FS, error) {
	if l.FS == "" {
		l.FS = api.Local
	}
	if l.FS == api.Local {
		if m, ok := ctx.Value(machineKey{}).(machine); ok && m.fs != nil {
			return m.fs, nil
		}
		return s.Local, nil
	}
	if Machine(ctx) != "" {
		return nil, &files.Error{Code: files.Unauthorized}
	}
	if s.Resolver == nil {
		return nil, &files.Error{Code: files.NotFound, Path: l.FS}
	}
	return s.Resolver.Resolve(ctx, l)
}

func (s *Server) Settings() api.Settings {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.settings
}
func (s *Server) settingsPath() string { return filepath.Join(s.Dirs.Config, "backend.json") }

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	settings := s.Settings()
	writeJSON(w, api.Info{
		Name: settings.Name, API: api.Version, Version: Version, OS: runtime.GOOS, Queue: true, Epoch: s.Jobs.Epoch(Machine(r.Context())),
		Key: s.Identity.Key(), Home: local.Encode(s.Local.Home),
		Listening: settings.Listen && s.SetListen != nil,
	})
}
func (s *Server) settingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == "PUT" {
		var next api.Settings
		if !decode(w, r, &next) {
			return
		}
		if strings.TrimSpace(next.Name) == "" {
			writeError(w, invalid)
			return
		}
		s.changeMu.Lock()
		defer s.changeMu.Unlock()
		if err := s.saveSettings(next); err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, s.Settings())
}

func (s *Server) StopListening() error {
	s.changeMu.Lock()
	defer s.changeMu.Unlock()
	settings := s.Settings()
	if !settings.Listen {
		// A watch opens access without saving it.
		return s.SetListen(false)
	}
	settings.Listen = false
	return s.saveSettings(settings)
}

func (s *Server) saveSettings(next api.Settings) error {
	old := s.Settings()
	changed := old.Listen != next.Listen && s.SetListen != nil
	if changed {
		if err := s.SetListen(next.Listen); err != nil {
			return err
		}
	}
	if err := config.Save(s.settingsPath(), next); err != nil {
		if changed {
			s.SetListen(old.Listen)
		}
		return err
	}
	s.settingsMu.Lock()
	s.settings = next
	s.settingsMu.Unlock()
	if old != next {
		s.notify()
	}
	return nil
}

var invalid = &files.Error{Code: files.Invalid}

func bodyLimit(r *http.Request) int64 {
	if m, _ := r.Context().Value(machineKey{}).(machine); m.fs != nil {
		return 256 << 10
	}
	if r.Method == http.MethodPost && (r.URL.Path == "/v1/jobs" || r.URL.Path == "/v1/tickets" ||
		strings.HasPrefix(r.URL.Path, "/v1/jobs/") && strings.HasSuffix(r.URL.Path, "/retry")) {
		return max(16<<20, min(64<<20, debug.SetMemoryLimit(-1)/2))
	}
	return 16 << 20
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, bodyLimit(r)))
	controller := http.NewResponseController(w)
	err := d.Decode(v)
	if err == nil {
		if err = d.Decode(new(json.RawMessage)); err == io.EOF {
			controller.SetReadDeadline(time.Time{})
			return true
		}
	}
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		err = &files.Error{Code: files.TooLarge}
		// A client that sends the whole body first would lose the answer with the connection.
		io.CopyN(io.Discard, r.Body, 256<<20)
	} else if files.CodeOf(err) != files.Offline {
		err = invalid
	}
	controller.SetReadDeadline(time.Now())
	w.Header().Set("Connection", "close")
	writeError(w, err)
	return false
}

// packedWriter marks a client that accepts packed replies.
type packedWriter struct{ http.ResponseWriter }

func (w packedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func writeJSON(w http.ResponseWriter, v any) { reply(w, http.StatusOK, v) }

func reply(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, err)
		return
	}
	header := w.Header()
	header.Set("Content-Type", "application/json")
	if _, ok := w.(packedWriter); ok && len(body) > 1<<10 {
		header.Set("Content-Encoding", remote.Packed)
		body = remote.Pack(body)
	}
	// A known length lets the peer allocate all entries at once.
	header.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	w.Write(body)
}

func describeError(err error) api.Error {
	e := api.Error{Code: files.CodeOf(err), Message: err.Error()}
	if fe, ok := errors.AsType[*files.Error](err); ok {
		e.Path = fe.Path
		e.Message = string(fe.Code)
		if fe.Err != nil {
			e.Message = fe.Err.Error()
		}
	}
	return e
}

func writeError(w http.ResponseWriter, err error) {
	e := describeError(err)
	status := 409
	switch e.Code {
	case files.Invalid:
		status = 400
	case files.Unauthorized:
		status = 401
	case files.Denied:
		status = 403
	case files.NotFound:
		status = 404
	case files.TooLarge:
		status = http.StatusRequestEntityTooLarge
	case files.Unsupported:
		status = 422
	case files.NoSpace:
		status = 507
	case files.Offline:
		status = 502
	case files.Internal:
		status = 500
	}
	reply(w, status, map[string]api.Error{"error": e})
}

func (s *Server) notify() {
	if s.Notify != nil {
		go s.Notify()
	}
}
