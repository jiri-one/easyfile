package server

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/connections"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

type network struct {
	mu          sync.Mutex
	connections *connections.Manager
	address     string
	listener    net.Listener
	server      *http.Server
	cancel      context.CancelFunc
}

func (s *Server) registerNetwork() error {
	m, err := connections.Load(s.Dirs, s.Identity, func() string { return s.Settings().Name }, s.Publish)
	if err != nil {
		return err
	}
	s.net.connections = m
	s.Resolver = m
	s.SetListen = s.setListen
	s.InitialEvents = func() []api.Event {
		var events []api.Event
		for _, c := range m.List() {
			events = append(events, api.Event{Type: api.ConnectionEvent, Connection: &c})
		}
		return events
	}
	for _, route := range []string{"GET /v1/connections", "POST /v1/connections",
		"PUT /v1/connections/{id}", "DELETE /v1/connections/{id}",
		"POST /v1/connections/{id}/connect", "POST /v1/connections/{id}/disconnect", "GET /v1/ssh-hosts"} {
		s.Mux.HandleFunc(route, s.connection)
	}
	for _, route := range []string{"POST /v1/pairing", "DELETE /v1/pairing", "GET /v1/devices", "DELETE /v1/devices/{key}"} {
		s.Mux.HandleFunc(route, s.devices)
	}
	s.Mux.HandleFunc("POST /v1/tickets", s.tickets)
	s.Mux.HandleFunc("DELETE /v1/tickets/{id}", s.tickets)
	return nil
}

func (s *Server) ListenOn(address string) {
	s.net.address = address
	s.settings.Listen = true
}

func (s *Server) setListen(enabled bool) error {
	n := &s.net
	n.mu.Lock()
	defer n.mu.Unlock()
	if enabled == (n.listener != nil) {
		return nil
	}
	if !enabled {
		s.Identity.End()
		n.cancel()
		n.server.Close()
		n.listener.Close()
		n.listener = nil
		return nil
	}
	address := n.address
	if address == "" {
		address = ":13279"
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel
	n.listener = tls.NewListener(ln, s.Identity.ServerTLS())
	n.server = &http.Server{
		Handler: http.HandlerFunc(s.authenticated), ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    log.New(io.Discard, "", 0),
	}
	go n.server.Serve(n.listener)
	return nil
}

func (s *Server) closeNetwork() {
	s.setListen(false)
	s.net.connections.Close()
}

func (s *Server) authenticated(w http.ResponseWriter, r *http.Request) {
	key := peer.Key(r.TLS)
	if key == "" || r.URL.RawPath != "" || !strings.HasPrefix(r.URL.Path, "/v1/") {
		writeError(w, unauthorized)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/v1/pair" {
		if !s.Identity.Pairing() {
			writeError(w, unauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
		defer http.NewResponseController(w).SetReadDeadline(time.Time{})
		var p peer.Proof
		if !decode(w, r, &p) {
			return
		}
		reply, d, err := s.Identity.Accept(r.TLS, s.Settings().Name, p)
		if err != nil {
			writeError(w, err)
			return
		}
		s.Publish(api.Event{Type: api.Paired, Device: &d})
		writeJSON(w, reply)
		return
	}
	var restricted files.FS
	if auth := r.Header.Get("Authorization"); auth != "" {
		token, ok := strings.CutPrefix(auth, "Ticket ")
		a, err := s.Identity.Authorize(key, token)
		if !ok || err != nil || !permits(a, r) {
			writeError(w, unauthorized)
			return
		}
		restricted = &ticketFS{access: a, disk: s.Local}
	} else if !s.Identity.Recognize(key) {
		writeError(w, unauthorized)
		return
	}
	if r.Method != "PUT" || r.URL.Path != "/v1/content" {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	}
	s.ServeHTTP(w, r.WithContext(WithMachine(r.Context(), key, restricted)))
}

func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == "POST":
		s.net.mu.Lock()
		defer s.net.mu.Unlock()
		if s.net.listener == nil {
			writeError(w, &files.Error{Code: files.Offline})
			return
		}
		writeJSON(w, s.Identity.Begin(peer.Addresses(s.net.listener.Addr())))
	case r.Method == "GET":
		writeJSON(w, s.Identity.Devices())
	case r.URL.Path == "/v1/pairing":
		s.Identity.End()
		w.WriteHeader(http.StatusNoContent)
	default:
		if err := s.Identity.Forget(r.PathValue("key")); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) connection(w http.ResponseWriter, r *http.Request) {
	m := s.net.connections
	id := r.PathValue("id")
	var result any
	var err error
	switch {
	case r.URL.Path == "/v1/ssh-hosts":
		result, err = m.SSH.Hosts()
	case r.Method == "GET":
		result = m.List()
	case r.Method == "DELETE":
		err = m.Remove(id)
	case strings.HasSuffix(r.URL.Path, "/disconnect"):
		err = m.Disconnect(id)
	case strings.HasSuffix(r.URL.Path, "/connect"):
		var a api.Connect
		if r.ContentLength != 0 && !decode(w, r, &a) {
			return
		}
		result, _, err = m.Connect(r.Context(), id, a)
	default:
		var c api.Connection
		if !decode(w, r, &c) {
			return
		}
		result, err = m.Store(id, c)
	}
	if err != nil {
		writeError(w, err)
	} else if result != nil {
		writeJSON(w, result)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}
