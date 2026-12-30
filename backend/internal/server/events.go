package server

import (
	"cmp"
	"context"
	"net/http"
	"sync"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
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
	sent   map[string]int64
}

func (c *client) brief(e api.Event) api.Event {
	if e.Type == api.JobRemoved {
		delete(c.sent, e.ID)
	}
	if e.Job != nil {
		job := *e.Job
		if c.owner != "" {
			job.Sources = []api.Location{}
		} else if started, ok := c.sent[job.ID]; ok && started == job.Started {
			job.Sources = nil
		} else {
			c.sent[job.ID] = job.Started
		}
		e.Job = &job
	}
	return e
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
	c := &client{queue: make(chan api.Event, 128), cancel: cancel, owner: Machine(ctx), sent: make(map[string]int64)}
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
		if wsjson.Write(ctx, ws, c.brief(api.Event{Type: api.JobEvent, Job: &job})) != nil {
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
			if wsjson.Write(ctx, ws, c.brief(e)) != nil {
				return
			}
		}
	}
}

func (s *Server) readWatches(ctx context.Context, c *client, ws *websocket.Conn) {
	defer c.cancel()
	type watch struct {
		context.Context
		stop context.CancelFunc
	}
	watches := map[api.Location]watch{}
	for {
		var msg api.Watch
		if wsjson.Read(ctx, ws, &msg) != nil || len(msg.Watch) > 64 {
			return
		}
		wanted := map[api.Location]watch{}
		for _, l := range msg.Watch {
			l.FS = cmp.Or(l.FS, api.Local)
			if _, twice := wanted[l]; twice || !local.ValidPath(l.Path) {
				continue
			}
			// A new watch would miss what happens until it is ready.
			w, ok := watches[l]
			if !ok || w.Err() != nil {
				w.Context, w.stop = context.WithCancel(ctx)
				go func() {
					defer w.stop()
					s.watch(w, c, l)
				}()
			}
			wanted[l] = w
			delete(watches, l)
		}
		for _, w := range watches {
			w.stop()
		}
		watches = wanted
	}
}

func (s *Server) watch(ctx context.Context, c *client, l api.Location) {
	f, err := s.Resolve(ctx, l)
	if err != nil {
		return
	}
	if w, ok := f.(interface {
		Watch(context.Context, string, func()) error
	}); ok {
		w.Watch(ctx, l.Path, func() { c.enqueue(api.Event{Type: api.Changed, Location: &l}) })
	}
}
