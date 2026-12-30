package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/peer"
	"github.com/jiri-one/easyfile/backend/internal/server"
)

// The test APK needs its own loopback port beside the installed app.
var listen string

type options struct {
	Name    string
	Dir     string
	Storage []string
}

type network struct {
	Name      string
	Index     int
	Tunnel    bool
	Addresses []string
}

type backend struct {
	*server.Server
	changed   chan struct{}
	done      chan error
	networks  atomic.Pointer[[]peer.Interface]
	storage   atomic.Pointer[[]string]
	transfers atomic.Int32
	media     *media
}

func (b *backend) setNetworks(values []network) {
	var list []peer.Interface
	for _, v := range values {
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
	select {
	case peer.Changed <- struct{}{}:
	default:
	}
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
	b.Server = s
	s.Notify = b.wake
	handler := s.Mux
	s.Mux = http.NewServeMux()
	s.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/content" && server.Machine(r.Context()) != "" {
			b.transfers.Add(1)
			b.wake()
			defer func() { b.transfers.Add(-1); b.wake() }()
		}
		handler.ServeHTTP(w, r)
	})
	b.done = make(chan error, 1)
	go func() { b.done <- s.Serve(ctx, 0) }()
	for {
		select {
		case err := <-b.done:
			if err == nil {
				err = context.Canceled
			}
			return nil, err
		case <-time.After(5 * time.Millisecond):
			conn, err := net.DialTimeout("unix", dirs.Socket, time.Second)
			if err == nil {
				conn.Close()
				b.wake()
				return b, nil
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

type progress struct {
	Listening bool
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
	p := progress{Listening: b.Settings().Listen, Moving: b.transfers.Load() > 0}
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
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", b.Dirs.Socket)
	}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 10 * time.Second}
	send := func(method, path string, body []byte) error {
		req, err := http.NewRequest(method, "http://backend/v1/"+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		if resp.StatusCode >= 400 {
			return errors.New(resp.Status)
		}
		return nil
	}
	var err error
	if settings := b.Settings(); settings.Listen {
		settings.Listen = false
		body, _ := json.Marshal(settings)
		err = send(http.MethodPut, "settings", body)
	}
	for _, job := range b.jobs() {
		err = errors.Join(err, send(http.MethodPost, "jobs/"+url.PathEscape(job.ID)+"/cancel", nil))
	}
	b.wake()
	return err
}

func main() {}
