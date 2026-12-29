package server

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/connections"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

type connectionKey struct{}

type incoming struct {
	conn         net.Conn
	host, device string
	ticket       bool
}

type network struct {
	mu          sync.Mutex
	openMu      sync.Mutex
	open        []incoming
	connections *connections.Manager
	address     string
	listener    net.Listener
	server      *http.Server
	cancel      context.CancelFunc
}

func (s *Server) registerNetwork() error {
	join := func() peer.Join { return peer.Join{Name: s.Settings().Name, Machine: s.Identity.Key()} }
	m, err := connections.Load(s.Dirs, join, s.Publish)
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
	for _, route := range []string{
		"POST /v1/pairing", "DELETE /v1/pairing", "GET /v1/devices",
		"DELETE /v1/devices", "DELETE /v1/devices/{id}",
	} {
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
	n.listener = tls.NewListener(ln, &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return s.Identity.ServerTLS(), nil
		},
	})
	s.Identity.Respond(ctx, ln.Addr())
	n.server = &http.Server{
		Handler: http.HandlerFunc(s.authenticated), ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout: 90 * time.Second, MaxHeaderBytes: 64 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnState:   n.track,
		ConnContext: func(ctx context.Context, conn net.Conn) context.Context {
			return context.WithValue(ctx, connectionKey{}, conn)
		},
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go n.server.Serve(n.listener)
	return nil
}

func (n *network) track(conn net.Conn, state http.ConnState) {
	switch state {
	case http.StateNew:
		if drop := n.admit(conn); drop != nil {
			drop.Close()
		}
	case http.StateClosed, http.StateHijacked:
		n.openMu.Lock()
		n.open = slices.DeleteFunc(n.open, func(c incoming) bool { return c.conn == conn })
		n.openMu.Unlock()
	}
}

func (n *network) admit(conn net.Conn) net.Conn {
	host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	n.openMu.Lock()
	defer n.openMu.Unlock()
	count, oldest, local := 0, -1, -1
	for i, c := range n.open {
		if c.device == "" && oldest == -1 {
			oldest = i
		}
		if c.host == host {
			count++
			if c.device == "" && local == -1 {
				local = i
			}
		}
	}
	var drop net.Conn
	if count >= 64 || len(n.open) >= 256 {
		// A client behind the same NAT still needs a chance to authenticate.
		if count >= 64 {
			oldest = local
		}
		if oldest < 0 {
			return conn
		}
		drop = n.open[oldest].conn
		n.open = slices.Delete(n.open, oldest, oldest+1)
	}
	n.open = append(n.open, incoming{conn: conn, host: host})
	return drop
}

func (n *network) authorized(conn net.Conn, a *peer.Access) bool {
	n.openMu.Lock()
	defer n.openMu.Unlock()
	own, tickets := -1, 0
	for i, c := range n.open {
		if c.conn == conn {
			own = i
		} else if c.ticket {
			tickets++
		}
	}
	if own < 0 {
		return false
	}
	c := &n.open[own]
	// A machine with many addresses must leave room for the devices that can take its ticket away.
	if a.ID != "" && !c.ticket && tickets >= 192 {
		return false
	}
	c.device, c.ticket = a.Subject, a.ID != ""
	if !c.ticket {
		c.host = ""
	}
	return true
}

func (n *network) closeDevice(id string) {
	n.openMu.Lock()
	conns := slices.Clone(n.open)
	n.openMu.Unlock()
	for _, c := range conns {
		if id == "" || c.device == id {
			c.conn.Close()
		}
	}
}

func (s *Server) closeNetwork() {
	s.setListen(false)
	s.disks.close()
	s.net.connections.Close()
}

func refuse(w http.ResponseWriter) {
	// net/http otherwise waits for an unread body before sending a refusal.
	http.NewResponseController(w).SetReadDeadline(time.Now())
	w.Header().Set("Connection", "close")
	writeError(w, unauthorized)
}

func (s *Server) authenticated(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || r.URL.RawPath != "" || !strings.HasPrefix(r.URL.Path, "/v1/") {
		refuse(w)
		return
	}
	if r.Method == "POST" && r.URL.Path == "/v1/pair" {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
		var p peer.Join
		if !decode(w, r, &p) {
			return
		}
		token, d, err := s.Identity.Accept(p)
		if err != nil {
			writeError(w, err)
			return
		}
		s.Publish(api.Event{Type: api.Paired, Device: &d})
		writeJSON(w, peer.Welcome{Name: s.Settings().Name, Token: token})
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		refuse(w)
		return
	}
	a, err := s.Identity.Authorize(token)
	if err != nil {
		refuse(w)
		return
	}
	var restricted files.FS
	if a.ID != "" {
		if !permits(a, r) {
			refuse(w)
			return
		}
		restricted = &ticketFS{access: a, disk: s.Local}
		if r.Method != "PUT" || r.URL.Path != "/v1/content" {
			r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
		}
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	conn, _ := ctx.Value(connectionKey{}).(net.Conn)
	if conn != nil && !s.net.authorized(conn, a) {
		conn.Close()
		return
	}
	stop := context.AfterFunc(a.Context, func() {
		cancel()
		if conn != nil {
			conn.SetDeadline(time.Now())
		}
	})
	defer stop()
	if a.Context.Err() != nil {
		refuse(w)
		return
	}
	if r.URL.Path == "/v1/sync" {
		ctx = context.WithValue(ctx, diskSession{}, a.Context)
	}
	s.ServeHTTP(w, r.WithContext(WithMachine(ctx, a.Subject, restricted)))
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
	case r.URL.Path == "/v1/devices":
		s.net.mu.Lock()
		defer s.net.mu.Unlock()
		err := s.Identity.Reset()
		s.net.closeDevice("")
		s.Jobs.End("")
		respond(w, nil, err)
	default:
		id := r.PathValue("id")
		err := s.Identity.Forget(id)
		if files.CodeOf(err) != files.NotFound {
			s.net.closeDevice(id)
			s.Jobs.End(id)
		}
		respond(w, nil, err)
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
		err = s.Jobs.RemoveConnection(id, m.Remove)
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
