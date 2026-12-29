package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/fsnotify/fsnotify"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type hub struct {
	sync.Mutex
	clients map[*client]bool
}

type client struct {
	queue  chan api.Event
	cancel context.CancelFunc
	owner  string
}

func (c *client) enqueue(e api.Event) {
	select {
	case c.queue <- e:
	default:
		c.cancel()
	}
}

func (s *Server) Publish(e api.Event) {
	s.publish("", e)
}

func (s *Server) publish(owner string, e api.Event) {
	s.events.Lock()
	for c := range s.events.clients {
		if c.owner != "" && c.owner != owner {
			continue
		}
		c.enqueue(e)
	}
	s.events.Unlock()
	if e.Type == api.JobEvent || e.Type == api.JobRemoved {
		s.notify()
	}
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := &client{queue: make(chan api.Event, 128), cancel: cancel, owner: Machine(ctx)}
	s.events.Lock()
	if s.events.clients == nil {
		s.events.clients = make(map[*client]bool)
	}
	s.events.clients[c] = true
	s.events.Unlock()
	defer func() {
		s.events.Lock()
		delete(s.events.clients, c)
		s.events.Unlock()
	}()
	go s.readWatches(ctx, c, ws)
	for _, job := range s.Jobs.List(c.owner) {
		if wsjson.Write(ctx, ws, api.Event{Type: api.JobEvent, Job: &job}) != nil {
			return
		}
	}
	if s.InitialEvents != nil && c.owner == "" {
		for _, e := range s.InitialEvents() {
			if wsjson.Write(ctx, ws, e) != nil {
				return
			}
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-c.queue:
			if wsjson.Write(ctx, ws, e) != nil {
				return
			}
		}
	}
}

func (s *Server) readWatches(ctx context.Context, c *client, ws *websocket.Conn) {
	defer c.cancel()
	stop := func() {}
	for {
		var msg api.Watch
		if wsjson.Read(ctx, ws, &msg) != nil || len(msg.Watch) > 64 {
			return
		}
		stop()
		stop = s.watchAll(ctx, c, msg.Watch)
	}
}

func (s *Server) watchAll(ctx context.Context, c *client, locations []api.Location) context.CancelFunc {
	current, stop := context.WithCancel(ctx)
	for _, l := range locations {
		if !local.ValidPath(l.Path) {
			continue
		}
		if l.FS == "" {
			l.FS = api.Local
		}
		go s.watch(current, c, l)
	}
	return stop
}

func (s *Server) watch(ctx context.Context, c *client, l api.Location) {
	f, err := s.Resolve(ctx, l)
	if err != nil {
		return
	}
	changed := func() { c.enqueue(api.Event{Type: api.Changed, Location: &l}) }
	if f != s.Local {
		if w, ok := f.(interface {
			Watch(context.Context, string, func()) error
		}); ok {
			w.Watch(ctx, l.Path, changed)
		}
		return
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return
	}
	defer w.Close()
	if w.Add(local.Decode(l.Path)) != nil {
		return
	}
	var tick <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-w.Events:
			if !ok {
				return
			}
			if tick == nil {
				tick = time.After(75 * time.Millisecond)
			}
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
			changed()
		case <-tick:
			tick = nil
			changed()
		}
	}
}
