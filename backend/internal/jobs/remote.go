package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

type mirror struct {
	Machine, ID string
	Issuer      string
	Ticket      api.Ticket
	Push        bool
	Sent        bool
}

type Peers interface {
	Peer(string) (api.Peer, bool)
}

func route(spec api.JobSpec, peers Peers) *mirror {
	if len(spec.Sources) == 0 || peers == nil {
		return nil
	}
	from := spec.Sources[0].FS
	if _, ok := peers.Peer(from); !ok {
		return nil
	}
	for _, src := range spec.Sources {
		if src.FS != from {
			return nil
		}
	}
	if spec.Dest == nil || spec.Dest.FS == from {
		return &mirror{Machine: from}
	}
	if _, ok := peers.Peer(spec.Dest.FS); !ok {
		return nil
	}
	return &mirror{Machine: spec.Dest.FS, Issuer: from}
}

func (m *Manager) client(ctx context.Context, id string) (*remote.Client, error) {
	fs, err := m.resolver.Resolve(ctx, api.Location{FS: id})
	if err != nil {
		return nil, err
	}
	c, ok := fs.(*remote.Client)
	if !ok {
		return nil, invalid
	}
	return c, nil
}

func (d *mirror) spec(ctx context.Context, m *Manager, spec api.JobSpec) (api.JobSpec, error) {
	spec.Sources = slices.Clone(spec.Sources)
	if spec.Dest != nil {
		dest := *spec.Dest
		spec.Dest = &dest
	}
	if d.Issuer != "" {
		client, err := m.client(ctx, d.Issuer)
		if err != nil {
			return spec, err
		}
		if d.Ticket.ID == "" {
			req := api.TicketRequest{Rights: api.Read}
			if spec.Kind == api.Move {
				req.Rights = api.ReadMove
			}
			if d.Push {
				req = operations.WriteTicket(spec)
			} else {
				for _, src := range spec.Sources {
					req.Paths = append(req.Paths, src.Path)
				}
			}
			if err := client.JSON(ctx, "POST", "tickets", nil, req, &d.Ticket); err != nil {
				return spec, err
			}
		}
		spec.Peer = client.WithTicket(d.Ticket)
	}
	for i := range spec.Sources {
		spec.Sources[i].FS = api.Local
		if !d.Push && spec.Peer != nil {
			spec.Sources[i].FS = api.PeerFS
		}
	}
	if spec.Dest != nil {
		spec.Dest.FS = api.Local
		if d.Push {
			spec.Dest.FS = api.PeerFS
		}
	}
	return spec, nil
}

func (d *mirror) revoke(ctx context.Context, m *Manager) error {
	if d.Ticket.ID == "" {
		return nil
	}
	client, err := m.client(ctx, d.Issuer)
	if err != nil {
		return err
	}
	err = client.JSON(ctx, "DELETE", "tickets/"+d.Ticket.ID, nil, nil, nil)
	if err == nil || files.CodeOf(err) == files.NotFound {
		d.Ticket = api.Ticket{}
		return nil
	}
	return err
}

func (t *task) rememberRemote(ctx context.Context, d mirror) error {
	m := t.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	next := t.record
	if d.ID != "" {
		next.Restarts = 0
	}
	next.Remote = &d
	next.Job.Machine = d.Machine
	return t.persist(next)
}

func (t *task) poll(ctx context.Context, d *mirror, request string, input api.JobSpec) (api.Job, error) {
	m := t.manager
	var job api.Job
	runner, err := m.client(ctx, d.Machine)
	if err != nil {
		return job, err
	}
	if d.ID != "" {
		err = runner.JSON(ctx, "GET", "jobs/"+d.ID, url.Values{"follow": {"1"}}, nil, &job)
		return job, err
	}
	if _, err := runner.Info(ctx); err != nil {
		return job, err
	}
	spec, err := d.spec(ctx, m, input)
	if err != nil {
		return job, err
	}
	d.Sent = true
	if err = t.rememberRemote(ctx, *d); err != nil {
		if m.ctx.Err() == nil {
			d.revoke(m.ctx, m)
		}
		return job, err
	}
	err = runner.JSON(ctx, "POST", "jobs", url.Values{"request": {request}, "follow": {"1"}}, spec, &job)
	e, ok := errors.AsType[*files.Error](err)
	if ok && e.Code == files.Offline && e.Path == "peer" && d.Issuer != "" {
		if err := d.revoke(ctx, m); err != nil {
			return job, err
		}
		if d.Push || spec.Kind == api.Unpack {
			return job, &files.Error{Code: files.Offline, Path: "peer",
				Err: fmt.Errorf("%s and %s cannot reach each other", d.Machine, d.Issuer)}
		}
		d.Machine, d.Issuer, d.Push, d.Sent = d.Issuer, d.Machine, true, false
		if err := t.rememberRemote(ctx, *d); err != nil {
			return job, err
		}
		return t.poll(ctx, d, request, input)
	}
	if err != nil {
		return job, err
	}
	if job.ID == "" || strings.ContainsAny(job.ID, "/\\.") {
		return job, invalid
	}
	d.ID = job.ID
	return job, t.rememberRemote(ctx, *d)
}

func (t *task) follow(ctx context.Context, d mirror, request string, input api.JobSpec) {
	m := t.manager
	delay := time.Second
	for ctx.Err() == nil {
		m.mu.Lock()
		wake := t.wake
		m.mu.Unlock()
		job, err := t.poll(ctx, &d, request, input)
		if ctx.Err() != nil {
			return
		}
		transient := files.CodeOf(err) == files.Offline
		if e, ok := errors.AsType[*files.Error](err); ok && e.Path == "peer" {
			transient = false
		}
		done := job.Finished != 0 || err != nil && !transient
		if done && d.Ticket.ID != "" {
			if e := d.revoke(ctx, m); e != nil && files.CodeOf(e) == files.Offline {
				err, transient, done = e, true, false
			}
		}
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		switch {
		case transient:
			t.Job.State = api.Waiting
			reason := problem(api.Location{}, err)
			t.waiting = &reason
		case err != nil:
			t.waiting = nil
			t.Job.State = api.Failed
			t.Job.Finished = time.Now().UnixNano()
			t.addError(api.Location{}, err)
		default:
			t.waiting = nil
			job.ID, job.Machine, job.Sources, job.Dest = t.Job.ID, d.Machine, t.Job.Sources, t.Job.Dest
			job.Started = t.Job.Started
			if job.Finished != 0 {
				job.Finished = time.Now().UnixNano()
			}
			t.Job = job
		}
		if done {
			t.Restarts = 0
			t.Remote = &d
			if e := t.save(); e != nil {
				t.addError(api.Location{}, e)
			}
			t.cancel()
		} else if err == nil && d.ID != "" {
			t.clearRestarts()
		}
		t.emit()
		if done {
			m.prune()
		}
		m.mu.Unlock()
		if done {
			return
		}
		interval := time.Second / 4
		switch job.State {
		case api.Scanning:
			interval = 40 * time.Millisecond
		case api.Asking, api.Paused:
			interval = 2 * time.Second
		}
		if transient {
			interval = delay
			delay = min(2*delay, 30*time.Second)
		} else {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-time.After(interval):
		}
	}
}

func (m *Manager) beforeDispatch(t *task, action string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return notFound
	}
	if t.Remote.ID != "" {
		return invalid
	}
	if t.Job.Finished != 0 {
		return m.apply(t, action, api.Answer{})
	}
	if action != "cancel" || t.ctx.Err() != nil {
		return invalid
	}
	d := *t.Remote
	// A lost reply can hide a running job that has no ticket to revoke.
	if d.Sent && d.Ticket.ID == "" {
		return &files.Error{Code: files.Offline, Err: errors.New("waiting for the machine to confirm the job")}
	}
	t.cancel()
	if d.Ticket.ID != "" {
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
		err := d.revoke(ctx, m)
		cancel()
		m.mu.Lock()
		if m.jobs[t.Job.ID] != t || m.ctx.Err() != nil {
			return notFound
		}
		if err != nil {
			t.launch()
			return err
		}
	}
	next := t.record
	next.Remote = &d
	next.Restarts = 0
	next.Job.State = api.Cancelled
	next.Job.Finished = time.Now().UnixNano()
	if err := t.persist(next); err != nil {
		t.launch()
		return err
	}
	t.waiting = nil
	t.emit()
	m.prune()
	return nil
}

func (m *Manager) forgetHere(t *task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return notFound
	}
	return m.apply(t, "forget", api.Answer{})
}

// No manager lock may be held while the other backend is answering.
func (m *Manager) forward(t *task, d mirror, finished bool, action string, answer api.Answer,
	input api.JobSpec) error {
	if d.ID == "" {
		return m.beforeDispatch(t, action)
	}
	if action == "retry" && !finished {
		return invalid
	}
	if action == "forget" {
		if err := m.forgetHere(t); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(m.ctx, time.Second)
		defer cancel()
		if client, err := m.client(ctx, d.Machine); err == nil {
			client.JSON(ctx, "DELETE", "jobs/"+d.ID, nil, nil, nil)
		}
		return nil
	}
	if !slices.Contains([]string{"pause", "resume", "cancel", "answer", "retry"}, action) {
		return invalid
	}
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	client, err := m.client(ctx, d.Machine)
	if err != nil {
		return err
	}
	var body any
	if action == "answer" {
		body = answer
	}
	if action == "retry" && d.Issuer != "" {
		spec, err := d.spec(ctx, m, input)
		if err != nil {
			return err
		}
		body = spec
	}
	if err = client.JSON(ctx, "POST", "jobs/"+d.ID+"/"+action, nil, body, nil); err != nil {
		if action == "retry" {
			d.revoke(ctx, m)
		}
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return notFound
	}
	if action == "retry" {
		next := t.record
		next.Remote = &d
		next.Job.State, next.Job.Finished = api.Scanning, 0
		next.Job.Started = time.Now().UnixNano()
		if err := t.persist(next); err != nil {
			return err
		}
		t.launch()
	} else {
		close(t.wake)
		t.wake = make(chan struct{})
	}
	return nil
}

func (m *Manager) RetryWithTicket(owner, id string, spec api.JobSpec) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.find(owner, id)
	if t == nil {
		return notFound
	}
	if t.Job.Finished == 0 || owner == "" {
		return invalid
	}
	if t.Spec.Peer == nil || spec.Peer == nil || t.Spec.Peer.Key != spec.Peer.Key {
		return invalid
	}
	next := t.record
	next.Spec.Peer = spec.Peer
	return t.retry(next)
}

type peerResolver struct {
	operations.Resolver
	client *remote.Client
}

func (r peerResolver) Resolve(ctx context.Context, loc api.Location) (files.FS, error) {
	if loc.FS == api.PeerFS {
		return r.client, nil
	}
	return r.Resolver.Resolve(ctx, loc)
}

func (t *task) execute(spec api.JobSpec, options operations.Options) (operations.Undo, error) {
	resolver := t.manager.resolver
	if spec.Peer != nil {
		client := remote.New(*spec.Peer)
		defer client.Close()
		resolver = peerResolver{resolver, client}
	}
	return operations.Run(t.ctx, resolver, spec, t, options)
}

func CheckPeer(ctx context.Context, spec api.JobSpec) error {
	var first *api.Location
	check := func(loc api.Location) error {
		switch loc.FS {
		case "", api.Local:
		case api.PeerFS:
			if first == nil {
				first = &loc
			}
		default:
			return &files.Error{Code: files.Unauthorized}
		}
		return nil
	}
	for _, src := range spec.Sources {
		if err := check(src); err != nil {
			return err
		}
	}
	if spec.Dest != nil {
		if err := check(*spec.Dest); err != nil {
			return err
		}
	}
	if first == nil {
		if spec.Peer != nil {
			return invalid
		}
		return nil
	}
	if spec.Peer == nil || spec.Peer.Token == "" || len(spec.Peer.Key) != 52 || spec.Peer.Address == "" {
		return invalid
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := remote.New(*spec.Peer)
	defer client.Close()
	_, err := client.Stat(ctx, first.Path)
	if files.CodeOf(err) == files.Offline || ctx.Err() != nil {
		return &files.Error{Code: files.Offline, Path: "peer", Err: errors.New("cannot reach ticket issuer")}
	}
	if files.CodeOf(err) == files.NotFound {
		return nil
	}
	return err
}
