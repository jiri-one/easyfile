package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/peer"
	"github.com/jiri-one/easyfile/backend/internal/server"
	"golang.org/x/sys/unix"
)

// The test APK needs its own loopback port beside the installed app.
var listen string

type options struct {
	Name    string
	Dir     string
	Storage []string
	Closed  bool // Access that was open when the app ended stays closed.
}

type network struct {
	Name      string
	Index     int
	Tunnel    bool
	Addresses []string
	Bound     bool // For a watch, which beside its phone prefers Bluetooth, ten times slower.
}

type backend struct {
	*server.Server
	changed  chan struct{}
	done     chan error
	networks atomic.Pointer[[]peer.Interface]
	bound    atomic.Pointer[string]
	storage  atomic.Pointer[[]string]
	reached  atomic.Bool
	requests atomic.Int32
	files    sync.Map
	media    *media
}

func (b *backend) setNetworks(values []network) {
	var list []peer.Interface
	var bound *string
	for _, v := range values {
		if v.Bound {
			bound = &v.Name
		}
		n := peer.Interface{Network: net.Interface{Name: v.Name, Index: v.Index, Flags: net.FlagUp | net.FlagMulticast}}
		if v.Tunnel {
			n.Network.Flags |= net.FlagPointToPoint
		}
		for _, address := range v.Addresses {
			if ip := net.ParseIP(address); ip.IsGlobalUnicast() {
				n.Addresses = append(n.Addresses, ip)
			}
		}
		if len(n.Addresses) > 0 {
			list = append(list, n)
		}
	}
	b.networks.Store(&list)
	b.bound.Store(bound)
	b.reached.Store(false)
	select {
	case peer.Changed <- struct{}{}:
	default:
	}
}

func (b *backend) control(_, _ string, c syscall.RawConn) error {
	name := b.bound.Load()
	if name == nil {
		return nil
	}
	var failed error
	err := c.Control(func(fd uintptr) { failed = unix.BindToDevice(int(fd), *name) })
	return errors.Join(err, failed)
}

func (b *backend) wake() {
	select {
	case b.changed <- struct{}{}:
	default:
	}
}

func start(ctx context.Context, opts options) (*backend, error) {
	if !filepath.IsAbs(opts.Dir) || len(opts.Storage) == 0 || !filepath.IsAbs(opts.Storage[0]) {
		return nil, errors.New("missing private directory or shared storage")
	}
	b := &backend{changed: make(chan struct{}, 1), media: newMedia()}
	b.setNetworks(nil)
	b.storage.Store(&opts.Storage)
	peer.Interfaces = func() ([]peer.Interface, error) { return *b.networks.Load(), nil }
	peer.Control = b.control
	dirs := config.Dirs{
		Name: opts.Name, Home: opts.Storage[0], Data: opts.Dir,
		Storage: func() []string { return *b.storage.Load() }, Changed: b.media.add,
		Config: filepath.Join(opts.Dir, "config"), State: filepath.Join(opts.Dir, "state"),
		Socket: filepath.Join(opts.Dir, "backend.sock"),
	}
	s, err := server.New(dirs)
	if err != nil {
		return nil, err
	}
	if listen != "" {
		s.ListenOn(listen)
	}
	if opts.Closed {
		if err := s.StopListening(); err != nil {
			return nil, err
		}
	}
	b.Server = s
	s.Notify = b.wake
	handler := s.Mux
	s.Mux = http.NewServeMux()
	s.Mux.Handle("/", b.follow(handler))
	b.done = make(chan error, 1)
	go func() { b.done <- s.Serve(ctx, 0) }()
	select {
	case err := <-b.done:
		if err == nil {
			err = context.Canceled
		}
		return nil, err
	case <-s.Started:
		b.wake()
		return b, nil
	}
}

type progress struct {
	Listening bool
	Reached   bool // Another machine has come through the current networks.
	Moving    bool
	Count     int
	Kind      api.JobKind
	State     api.JobState
	Done      int64
	Total     int64
}

func (b *backend) jobs() []api.Job {
	var active []api.Job
	for _, job := range b.Jobs.List("") {
		if job.State != api.Done && job.State != api.Cancelled && job.State != api.Failed {
			active = append(active, job)
		}
	}
	return active
}

func (b *backend) progress() progress {
	p := progress{Listening: b.Settings().Listen, Reached: b.reached.Load(), Moving: b.requests.Load() > 0}
	for _, job := range b.jobs() {
		p.Count++
		p.Kind, p.State = job.Kind, job.State
		if job.State == api.Running && job.Bytes.Done < job.Bytes.Total && job.Kind != api.Delete && job.Kind != api.Trash {
			p.Moving = true
		}
		p.Done += job.Bytes.Done
		p.Total += job.Bytes.Total
	}
	return p
}

func (b *backend) stopWork() error {
	closed := make(chan error, 1)
	go func() { closed <- b.StopListening() }()
	var err error
	select {
	case err = <-closed:
	case <-time.After(10 * time.Second):
		// The settings can wait long for a disk that a copy keeps busy.
		err = context.DeadlineExceeded
	}
	for _, job := range b.jobs() {
		err = errors.Join(err, b.Jobs.Action("", job.ID, "cancel", api.Answer{}))
	}
	b.wake()
	return err
}

func main() {}
