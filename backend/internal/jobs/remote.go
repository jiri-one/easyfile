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
		if src.FS != from || src.Peer != nil {
			return nil
		}
	}
	if spec.Dest == nil || spec.Dest.FS == from {
		return &mirror{Machine: from}
	}
	if _, ok := peers.Peer(spec.Dest.FS); !ok || spec.Dest.Peer != nil {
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
	var target *api.Peer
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
		target = client.WithTicket(d.Ticket)
	}
	for i := range spec.Sources {
		spec.Sources[i].FS = api.Local
		if !d.Push && target != nil {
			spec.Sources[i].FS, spec.Sources[i].Peer = "", target
		}
	}
	if spec.Dest != nil {
		spec.Dest.FS = api.Local
		if d.Push {
			spec.Dest.FS, spec.Dest.Peer = "", target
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

func (t *task) rememberRemote(d mirror) error {
	m := t.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return err
	}
	next := t.record
	next.Remote = &d
	next.Job.Machine = d.Machine
	return t.persist(next)
}

func (t *task) poll(ctx context.Context, d *mirror, request string) (api.Job, error) {
	m := t.manager
	var job api.Job
	runner, err := m.client(ctx, d.Machine)
	if err != nil {
		return job, err
	}
	if d.ID != "" {
		err = runner.JSON(ctx, "GET", "jobs/"+d.ID, nil, nil, &job)
		return job, err
	}
	spec, err := d.spec(ctx, m, t.Spec)
	if err != nil {
		return job, err
	}
	d.Sent = true
	if err = t.rememberRemote(*d); err != nil {
		if m.ctx.Err() == nil {
			d.revoke(m.ctx, m)
		}
		return job, err
	}
	err = runner.JSON(ctx, "POST", "jobs", url.Values{"request": {request}}, spec, &job)
	e, ok := errors.AsType[*files.Error](err)
	if ok && e.Code == files.Offline && e.Path == "peer" && d.Issuer != "" {
		if err := d.revoke(ctx, m); err != nil {
			return job, err
		}
		if d.Push || spec.Kind == api.Unpack {
			return job, &files.Error{Code: files.Offline, Path: "peer",
				Err: fmt.Errorf("%s and %s cannot reach each other", d.Machine, d.Issuer)}
		}
		d.Machine, d.Issuer, d.Push = d.Issuer, d.Machine, true
		return t.poll(ctx, d, request)
	}
	if err != nil {
		return job, err
	}
	if job.ID == "" || strings.ContainsAny(job.ID, "/\\.") {
		return job, invalid
	}
	d.ID = job.ID
	return job, t.rememberRemote(*d)
}

func (t *task) follow(ctx context.Context, d mirror, request string) {
	m := t.manager
	delay := time.Second
	for ctx.Err() == nil {
		m.mu.Lock()
		wake := t.wake
		m.mu.Unlock()
		job, err := t.poll(ctx, &d, request)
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
			t.Job = job
		}
		if done {
			t.Remote = &d
			if e := t.save(); e != nil {
				t.addError(api.Location{}, e)
			}
			t.cancel()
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
	// After a POST the job can already be running even if the reply was lost.
	if action != "cancel" || t.Remote.Sent {
		return invalid
	}
	next := t.record
	next.Job.State = api.Cancelled
	next.Job.Finished = time.Now().UnixNano()
	if err := t.persist(next); err != nil {
		return err
	}
	t.cancel()
	t.waiting = nil
	t.emit()
	m.prune()
	return nil
}

// No manager lock may be held while the other backend is answering.
func (m *Manager) forward(t *task, d mirror, finished bool, action string, answer api.Answer) error {
	if d.ID == "" {
		return m.beforeDispatch(t, action)
	}
	if action == "retry" && !finished {
		return invalid
	}
	if action == "forget" && !finished {
		return invalid
	}
	if !slices.Contains([]string{"pause", "resume", "cancel", "answer", "retry", "forget"}, action) {
		return invalid
	}
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	client, err := m.client(ctx, d.Machine)
	if err != nil {
		return err
	}
	method, endpoint := "POST", "jobs/"+d.ID+"/"+action
	var body any
	if action == "forget" {
		method, endpoint = "DELETE", "jobs/"+d.ID
	}
	if action == "answer" {
		body = answer
	}
	if action == "retry" && d.Issuer != "" {
		spec, err := d.spec(ctx, m, t.Spec)
		if err != nil {
			return err
		}
		body = spec
	}
	if err = client.JSON(ctx, method, endpoint, nil, body, nil); err != nil {
		if action == "retry" {
			d.revoke(ctx, m)
		}
		if action != "forget" || files.CodeOf(err) != files.NotFound {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return notFound
	}
	if action == "forget" {
		return m.forget(t)
	}
	if action == "retry" {
		next := t.record
		next.Remote = &d
		next.Job.State, next.Job.Finished = api.Scanning, 0
		if err := t.persist(next); err != nil {
			return err
		}
		t.launch(false)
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
	if t.Job.Finished == 0 || t.Job.ErrorCount == 0 || owner == "" {
		return invalid
	}
	var target *api.Peer
	if spec.Dest != nil {
		target = spec.Dest.Peer
	}
	if target == nil && len(spec.Sources) > 0 {
		target = spec.Sources[0].Peer
	}
	if target == nil {
		return invalid
	}
	update := func(loc *api.Location) {
		if loc != nil && loc.Peer != nil && loc.Peer.Key == target.Key {
			loc.Peer = target
		}
	}
	next := t.record
	next.Spec.Sources = slices.Clone(t.Spec.Sources)
	for i := range next.Spec.Sources {
		update(&next.Spec.Sources[i])
	}
	if t.Spec.Dest != nil {
		dest := *t.Spec.Dest
		update(&dest)
		next.Spec.Dest = &dest
	}
	return t.retry(next)
}

func CheckPeer(ctx context.Context, spec api.JobSpec) error {
	var first *api.Location
	check := func(loc api.Location) error {
		if loc.FS != "" && loc.FS != api.Local {
			return &files.Error{Code: files.Unauthorized}
		}
		if loc.Peer == nil {
			return nil
		}
		if loc.Peer.Token == "" || len(loc.Peer.Key) != 52 || loc.Peer.Address == "" {
			return invalid
		}
		if first == nil {
			first = &loc
		} else if *loc.Peer != *first.Peer {
			return invalid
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
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := remote.New(*first.Peer)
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
