package jobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

type mirror struct {
	After       []string `json:",omitempty"`
	Queue       bool     `json:",omitempty"`
	Machine, ID string
	UndoID      string `json:",omitempty"`
	Issuer      string
	Ticket      api.Ticket
	Push        bool
	Sent        bool
	Epoch       string `json:",omitempty"`
	unsure      bool
	refused     bool
}

type Peers interface {
	Peer(string) (api.Peer, bool)
	Keys() map[string]string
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

type orderedPlaces struct {
	manager *Manager
	keys    map[string]string
}

func (r orderedPlaces) Resolve(ctx context.Context, loc api.Location) (files.FS, error) {
	// A new connection to another machine can take over the name of a removed one, even while it is being opened.
	if now := r.manager.key(loc.FS); now != "" && now != r.keys[loc.FS] {
		return nil, notFound
	}
	fs, err := r.manager.resolver.Resolve(ctx, loc)
	if err != nil {
		return nil, err
	}
	opened := ""
	if c, ok := fs.(*remote.Client); ok {
		opened = c.Key()
	}
	if opened != r.keys[loc.FS] {
		return nil, notFound
	}
	return fs, nil
}

func (r orderedPlaces) client(ctx context.Context, id string) (*remote.Client, error) {
	fs, err := r.Resolve(ctx, api.Location{FS: id})
	if err != nil {
		return nil, err
	}
	c, ok := fs.(*remote.Client)
	if !ok {
		return nil, invalid
	}
	return c, nil
}

func (d *mirror) spec(ctx context.Context, places orderedPlaces, spec api.JobSpec) (api.JobSpec, error) {
	spec.Sources = slices.Clone(spec.Sources)
	spec.After = d.After
	spec.Queue = spec.Queue && d.Queue
	if spec.Dest != nil {
		dest := *spec.Dest
		spec.Dest = &dest
	}
	if d.Issuer != "" {
		client, err := places.client(ctx, d.Issuer)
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
				return spec, dispatchError(spec.Kind, err)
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
	if spec.Base != nil {
		base := *spec.Base
		base.FS = spec.Sources[0].FS
		spec.Base = &base
	}
	if spec.Dest != nil {
		spec.Dest.FS = api.Local
		if d.Push {
			spec.Dest.FS = api.PeerFS
		}
	}
	return spec, nil
}

func (d *mirror) revoke(ctx context.Context, places orderedPlaces) error {
	if d.Ticket.ID == "" {
		return nil
	}
	client, err := places.client(ctx, d.Issuer)
	if err != nil {
		return err
	}
	if err := removeTicket(ctx, client, d.Ticket.ID); err != nil {
		return err
	}
	d.Ticket = api.Ticket{}
	return nil
}

func removeTicket(ctx context.Context, client *remote.Client, id string) error {
	err := client.JSON(ctx, "DELETE", "tickets/"+id, nil, nil, nil)
	if files.CodeOf(err) == files.NotFound {
		return nil
	}
	return err
}

type revocation struct {
	Issuer, ID string
	Source     *api.Peer `json:",omitempty"`
	Until      time.Time
	path       string
}

func (m *Manager) retire(d *mirror) (*revocation, error) {
	if d.Ticket.ID == "" {
		return nil, nil
	}
	p := &revocation{Issuer: d.Issuer, ID: d.Ticket.ID, Until: time.Now().Add(7 * 24 * time.Hour),
		path: filepath.Join(m.dir, rand.Text()+".revoke")}
	d.Ticket = api.Ticket{}
	// The user can remove the connection while its issuer is away.
	if m.peers != nil {
		if source, ok := m.peers.Peer(p.Issuer); ok {
			p.Source = &source
		}
	}
	return p, files.Wrap("", config.Save(p.path, p))
}

func (m *Manager) ResumeRevocations(peers Peers) error {
	m.peers = peers
	paths, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	for _, entry := range paths {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".revoke") {
			continue
		}
		p := &revocation{path: filepath.Join(m.dir, entry.Name())}
		data, err := os.ReadFile(p.path)
		if err != nil || json.Unmarshal(data, p) != nil || p.Issuer == "" || p.ID == "" || p.Until.IsZero() {
			slog.Warn("Skipping an unreadable ticket removal")
			continue
		}
		go m.revokeLater(p)
	}
	return nil
}

func (m *Manager) revokeNow(p *revocation, timeout time.Duration) bool {
	ctx, cancel := context.WithTimeout(m.ctx, min(timeout, time.Until(p.Until)))
	defer cancel()
	if time.Now().Before(p.Until) {
		var err error
		if p.Source != nil && !m.sameIssuer(p) {
			client := remote.New(*p.Source)
			defer client.Close()
			err = removeTicket(ctx, client, p.ID)
		} else {
			d := mirror{Issuer: p.Issuer, Ticket: api.Ticket{ID: p.ID}}
			err = d.revoke(ctx, orderedPlaces{m, m.keys()})
		}
		if err != nil && time.Now().Before(p.Until) {
			return false
		}
	}
	err := os.Remove(p.path)
	return err == nil || errors.Is(err, os.ErrNotExist)
}

func (m *Manager) sameIssuer(p *revocation) bool {
	if m.peers == nil {
		return false
	}
	current, ok := m.peers.Peer(p.Issuer)
	return ok && current.Key == p.Source.Key
}

func (m *Manager) revokeLater(p *revocation) {
	for delay := time.Second; m.ctx.Err() == nil && !m.revokeNow(p, 10*time.Second); delay = min(2*delay, time.Minute) {
		pause := delay
		if remaining := time.Until(p.Until); remaining > 0 {
			pause = min(delay, remaining)
		}
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

func (m *Manager) RemoveConnection(id string, remove func(string) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.jobs {
		d := t.Remote
		if t.Job.Finished == 0 && d != nil && d.Issuer != "" && (d.Issuer == id || d.Machine == id) {
			return &files.Error{Code: files.Invalid, Err: errors.New("cancel the direct transfer before removing its connection")}
		}
	}
	return remove(id)
}

func (t *task) rememberRemote(ctx context.Context, d mirror) error {
	m := t.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.Sent && !t.Remote.Sent {
		if err := t.waitForUser(); err != nil {
			return err
		}
	}
	next := t.record
	if d.Sent {
		next.Behind = nil
	}
	if d.ID != "" {
		m.changedOrder()
		next.Restarts = 0
	}
	next.Remote = &d
	next.Job.Machine = d.Machine
	return t.persist(next)
}

func dispatchError(kind api.JobKind, err error) error {
	if kind == api.Sync && files.CodeOf(err) == files.Invalid {
		return &files.Error{Code: files.UpdateNeeded}
	}
	return err
}

// Under the request of an order that must not start again, it returns the job of that order or finds nothing to remove.
func harmless(kind api.JobKind, epoch string) api.JobSpec {
	other := api.Trash
	if kind == api.Trash {
		other = api.Delete
	}
	return api.JobSpec{Kind: other, Sources: []api.Location{{Path: "/" + rand.Text()}}, Epoch: epoch}
}

func (t *task) poll(ctx context.Context, d *mirror, input record) (api.Job, error) {
	m := t.manager
	var job api.Job
	if !d.Sent && !t.ready(ctx, d) {
		return job, ctx.Err()
	}
	places := orderedPlaces{m, input.Keys}
	runner, err := places.client(ctx, d.Machine)
	if err != nil {
		return job, err
	}
	if d.ID != "" {
		err = runner.JSON(ctx, "GET", "jobs/"+d.ID, url.Values{"follow": {"1"}}, nil, &job)
		if files.CodeOf(err) == files.NotFound {
			// A retry has to be a new order.
			d.ID, d.unsure = "", true
		}
		return job, err
	}
	info, err := runner.Info(ctx)
	if err != nil {
		return job, err
	}
	if !d.Sent {
		d.Queue = info.Queue
		if !info.Queue {
			d.After = nil
			if !t.ready(ctx, nil) {
				return job, ctx.Err()
			}
		}
	}
	if !d.unsure {
		d.Epoch = info.Epoch
	} else if d.Epoch == "" {
		// Without an epoch the runner would start the order again.
		d.Epoch = "unknown"
	}
	endpoint := "jobs"
	var body any
	query := url.Values{"request": {cmp.Or(input.Request, input.Job.ID)}, "follow": {"1"}}
	switch {
	case d.UndoID != "":
		endpoint += "/" + d.UndoID + "/undo"
		query.Set("epoch", d.Epoch)
		if input.Spec.Queue && d.Queue {
			query.Set("queue", "1")
		}
	case d.unsure && (d.refused || d.Epoch != info.Epoch):
		body = harmless(input.Spec.Kind, d.Epoch)
	default:
		order, err := d.spec(ctx, places, input.Spec)
		if err != nil {
			return job, err
		}
		order.Epoch = d.Epoch
		body = order
	}
	d.Sent = true
	if err = t.rememberRemote(ctx, *d); err != nil {
		if m.ctx.Err() == nil {
			d.revoke(m.ctx, places)
		}
		return job, err
	}
	err = runner.JSON(ctx, "POST", endpoint, query, body, &job)
	never := false
	if err == nil && job.Kind != input.Spec.Kind {
		err = invalid
		if d.unsure && d.Epoch == info.Epoch {
			// The harmless order took the request, so the first one has not started there and never will.
			never, err = true, &files.Error{Code: files.Offline, Path: "peer"}
		}
	}
	if !d.unsure && files.CodeOf(err) == files.Uncertain {
		// The runner forgot another job after it told its epoch.
		err = &files.Error{Code: files.Offline, Err: err}
	}
	d.unsure = err != nil && (d.unsure || remote.Lost(err))
	e, ok := errors.AsType[*files.Error](err)
	if ok && e.Code == files.Offline && e.Path == "peer" && d.Issuer != "" {
		if d.unsure && !never {
			// The first order can still start there, so it keeps its ticket and nothing may go the other way yet.
			issuer, away := places.client(ctx, d.Issuer)
			if away == nil {
				_, away = issuer.Info(ctx)
			}
			d.refused = away == nil
			return job, &files.Error{Code: files.Offline, Err: err}
		}
		if err := d.revoke(ctx, places); err != nil {
			return job, err
		}
		d.unsure, d.refused = false, false
		if d.Push || input.Spec.Kind == api.Unpack {
			return job, &files.Error{Code: files.Offline, Path: "peer",
				Err: fmt.Errorf("%s and %s cannot reach each other", d.Machine, d.Issuer)}
		}
		d.Machine, d.Issuer, d.Push, d.Sent = d.Issuer, d.Machine, true, false
		if err := t.rememberRemote(ctx, *d); err != nil {
			return job, err
		}
		return t.poll(ctx, d, input)
	}
	if err != nil {
		return job, dispatchError(input.Spec.Kind, err)
	}
	d.ID = job.ID
	return job, t.rememberRemote(ctx, *d)
}

func (t *task) follow(ctx context.Context, d mirror, input record) {
	m := t.manager
	d.unsure = d.Sent && d.ID == ""
	delay := time.Second
	for ctx.Err() == nil {
		m.mu.Lock()
		wake := t.wake
		m.mu.Unlock()
		job, err := t.poll(ctx, &d, input)
		if err == nil && (job.Kind != input.Spec.Kind || job.ID != d.ID) {
			err = invalid
		}
		if ctx.Err() != nil {
			return
		}
		transient := files.CodeOf(err) == files.Offline
		if e, ok := errors.AsType[*files.Error](err); ok && e.Path == "peer" {
			transient = false
		}
		if err != nil && !transient && d.unsure {
			err = &files.Error{Code: files.Uncertain, Err: err}
		}
		done := err == nil && job.Finished != 0 || err != nil && !transient
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		switch {
		case transient:
			if t.Job.State != api.Paused || d.Sent {
				t.Job.State = api.Waiting
			}
			reason := problem(api.Location{}, err)
			t.waiting = &reason
		case err != nil:
			t.waiting = nil
			t.Job.State = api.Failed
			t.addError(api.Location{}, err)
		default:
			t.waiting = nil
			job.ID, job.Machine, job.Sources, job.Dest = t.Job.ID, d.Machine, t.Job.Sources, t.Job.Dest
			job.Started, job.Undo, job.Base = t.Job.Started, t.Job.Undo, t.Job.Base
			t.Job = job
		}
		if done {
			pending, saveErr := m.retire(&d)
			if saveErr != nil {
				t.addError(api.Location{}, saveErr)
			}
			t.Remote = &d
			if t.Job.State == api.Done {
				t.rememberUndo(operations.Undo{})
			}
			t.cancel()
			t.finish()
			m.mu.Unlock()
			if pending != nil {
				m.revokeLater(pending)
			}
			return
		}
		t.emit()
		m.mu.Unlock()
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

func (m *Manager) cancelDirect(t *task) (mirror, *revocation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return mirror{}, nil, notFound
	}
	if t.Job.Finished != 0 || t.ctx.Err() != nil {
		return mirror{}, nil, nil
	}
	d := *t.Remote
	// A lost reply can hide a running job that has no ticket to revoke.
	if d.Sent && d.Ticket.ID == "" {
		return mirror{}, nil, &files.Error{Code: files.Offline, Err: errors.New("waiting for the machine to confirm the job")}
	}
	t.cancel()
	p, err := m.retire(&d)
	t.Remote = &d
	t.Job.State = api.Cancelled
	t.waiting = nil
	return d, p, errors.Join(err, t.finish())
}

func (m *Manager) stopRunner(t *task, places orderedPlaces, d mirror) {
	ctx, cancel := context.WithTimeout(m.ctx, time.Second)
	defer cancel()
	client, err := places.client(ctx, d.Machine)
	if err != nil {
		return
	}
	endpoint := "jobs/" + d.ID
	if client.JSON(ctx, "POST", endpoint+"/cancel", nil, nil, nil) != nil {
		return
	}
	var job api.Job
	for {
		if client.JSON(ctx, "GET", endpoint, url.Values{"follow": {"1"}}, nil, &job) != nil {
			return
		}
		if job.Finished != 0 {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(25 * time.Millisecond):
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] == t && t.Job.State == api.Cancelled && t.Remote.ID == d.ID {
		t.Job.Files, t.Job.Bytes = job.Files, job.Bytes
		if err := t.save(); err != nil {
			t.addError(api.Location{}, err)
		}
		t.emit()
	}
}

func (m *Manager) localAction(t *task, action string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return notFound
	}
	return m.apply(t, action, api.Answer{})
}

func (m *Manager) retryRemote(t *task) error {
	before := t.record
	if before.Job.State == api.Done && before.Job.ErrorCount == 0 ||
		before.Spec.Kind == api.Delete && before.Job.State != api.Done && !before.unfinished() {
		return invalid
	}
	next := before
	next.Job.State, next.Job.Finished, next.Job.Started = api.Scanning, 0, time.Now().UnixNano()
	next.Job.ErrorCount, next.Job.Errors = 0, []api.Error{}
	m.order(&next)
	var runner *mirror
	if before.Remote.Queue {
		runner = before.Remote
	}
	wait, failed, after := m.pending(&next, runner)
	if wait || failed {
		if failed && before.unfinished() {
			return nil
		}
		return &files.Error{Code: files.Busy}
	}
	// A later job must see the retry even while the runner is answering.
	if err := t.persist(next); err != nil {
		return err
	}
	t.retrying = true
	m.mu.Unlock()
	order, d := before, *before.Remote
	order.Remote, d.After = &d, after
	err := m.forward(t, order, "retry", api.Answer{})
	m.mu.Lock()
	t.retrying = false
	m.changedOrder()
	if err != nil && m.jobs[t.Job.ID] == t {
		t.record = before
		return errors.Join(err, t.save())
	}
	return err
}

// No manager lock may be held while the other backend is answering.
func (m *Manager) forward(t *task, r record, action string, answer api.Answer) error {
	d, finished, places := *r.Remote, r.Job.Finished != 0, orderedPlaces{m, r.Keys}
	if action == "cancel" && (d.Issuer != "" || d.ID == "") {
		d, p, err := m.cancelDirect(t)
		if d.ID != "" {
			m.stopRunner(t, places, d)
		}
		if p != nil && !m.revokeNow(p, time.Second) {
			go m.revokeLater(p)
		}
		return err
	}
	if d.ID == "" {
		if !finished {
			return invalid
		}
		return m.localAction(t, action)
	}
	if action == "retry" && !finished {
		return invalid
	}
	if action == "forget" {
		if err := m.localAction(t, action); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(m.ctx, time.Second)
		defer cancel()
		if client, err := places.client(ctx, d.Machine); err == nil {
			client.JSON(ctx, "DELETE", "jobs/"+d.ID, nil, nil, nil)
		}
		return nil
	}
	if !slices.Contains([]string{"pause", "resume", "cancel", "answer", "retry"}, action) {
		return invalid
	}
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Second)
	defer cancel()
	client, err := places.client(ctx, d.Machine)
	if err != nil {
		return err
	}
	var body any
	switch {
	case action == "answer":
		body = answer
	case action == "retry" && d.Issuer != "":
		if body, err = d.spec(ctx, places, r.Spec); err != nil {
			return err
		}
		// Cancelling after a restart can depend on the new ticket.
		err = t.rememberRemote(ctx, d)
	case action == "retry" && len(d.After) > 0:
		body = api.JobSpec{After: d.After}
	}
	if err == nil {
		err = client.JSON(ctx, "POST", "jobs/"+d.ID+"/"+action, nil, body, nil)
	}
	// A runner may have accepted the retry even though the reply never arrived.
	if err != nil && (action != "retry" || !remote.Lost(err)) {
		if action == "retry" {
			p, saveErr := m.retire(&d)
			if p != nil {
				go m.revokeLater(p)
			}
			if saveErr != nil {
				return saveErr
			}
		}
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.jobs[t.Job.ID] != t {
		return notFound
	}
	if action == "retry" {
		t.Remote = &d
		t.Behind = nil
		t.saveState()
		t.launch()
	} else {
		close(t.wake)
		t.wake = make(chan struct{})
	}
	return nil
}

func (m *Manager) RetryWith(owner, id string, spec api.JobSpec) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.find(owner, id)
	if t == nil {
		return notFound
	}
	if t.Job.Finished == 0 || owner == "" {
		return invalid
	}
	if (t.Spec.Peer == nil) != (spec.Peer == nil) || spec.Peer != nil && t.Spec.Peer.Key != spec.Peer.Key ||
		spec.After != nil && !t.removal() {
		return invalid
	}
	next := t.record
	next.Spec.Peer, next.Spec.After = spec.Peer, spec.After
	return t.retry(next)
}

func (m *Manager) key(id string) string {
	if m.peers == nil {
		return ""
	}
	p, _ := m.peers.Peer(id)
	return p.Key
}

func (m *Manager) keys() map[string]string {
	if m.peers == nil {
		return map[string]string{}
	}
	return m.peers.Keys()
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

func (t *task) execute(input record, options operations.Options) (operations.Undo, error) {
	var resolver operations.Resolver = orderedPlaces{t.manager, input.Keys}
	if input.Spec.Peer != nil {
		client := remote.New(*input.Spec.Peer)
		defer client.Close()
		resolver = peerResolver{resolver, client}
	}
	return operations.Run(t.ctx, resolver, input.Spec, t, options)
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
