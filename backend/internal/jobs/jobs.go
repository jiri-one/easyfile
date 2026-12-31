package jobs

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

type Manager struct {
	changed  chan struct{}
	mu       sync.Mutex
	dir      string
	jobs     map[string]*task
	undo     []undoEntry
	devices  func() []api.Device
	peers    Peers
	resolver operations.Resolver
	publish  func(owner string, event api.Event)
	ctx      context.Context
	cancel   context.CancelFunc
	epoch    atomic.Pointer[string]
}

type Aliases struct {
	Sources []api.Location `json:",omitempty"`
	Dest    *api.Location  `json:",omitempty"`
}

type record struct {
	Behind       map[string]dependency `json:",omitempty"`
	Keys         map[string]string
	Aliases      Aliases                      `json:",omitzero"`
	SplitSources bool                         `json:",omitempty"`
	RetryFolders bool                         `json:",omitempty"`
	Confirmed    operations.Checkpoint        `json:",omitzero"`
	ArchiveTag   string                       `json:",omitempty"`
	Folders      map[string]operations.Folder `json:",omitempty"`
	Stopped      bool                         `json:",omitempty"`
	Restarts     int                          `json:",omitempty"`
	Request      string                       `json:",omitempty"`
	Remote       *mirror                      `json:",omitempty"`
	Job          api.Job
	Spec         api.JobSpec
	Owner        string
	Answer       api.Answer
	Names        map[string]string              `json:",omitempty"`
	Approved     map[string]operations.Approval `json:",omitempty"`
	Planned      bool                           `json:",omitempty"`
	Items        int                            `json:",omitempty"`
	Gone         int                            `json:",omitempty"`
	Failed       []operations.Failure
	Overflow     failureLog `json:",omitzero"`
	RetryLog     failureLog `json:",omitzero"`
	Retry        []operations.Failure
	Undo         *operations.Undo
	epoch        string
}

type task struct {
	record
	manager  *Manager
	volatile bool
	retrying bool
	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	paused   chan struct{}
	pause    api.JobState
	speed    meter
	waiters  int
	waiting  *api.Error
	stored   api.JobState
}

var (
	invalid  = &files.Error{Code: files.Invalid}
	notFound = &files.Error{Code: files.NotFound}
)

func publicLocation(loc api.Location) api.Location {
	if loc.FS == "" {
		loc.FS = api.Local
	}
	return loc
}

func publicSources(sources []api.Location) []api.Location {
	out := make([]api.Location, len(sources))
	for i, source := range sources {
		out[i] = publicLocation(source)
	}
	return out
}

func (m *Manager) Start(owner string, spec api.JobSpec) (api.Job, error) {
	return m.Submit(owner, spec, "", nil, Aliases{})
}

func (m *Manager) Submit(owner string, spec api.JobSpec, request string, peers Peers, aliases Aliases) (api.Job, error) {
	if err := operations.Validate(spec); err != nil {
		return api.Job{}, err
	}
	var d *mirror
	if owner == "" {
		if spec.Peer != nil {
			return api.Job{}, invalid
		}
		d = route(spec, peers)
		request = ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.known(owner) {
		return api.Job{}, &files.Error{Code: files.Unauthorized}
	}
	if job, err := m.ordered(owner, request, spec.Epoch); job.ID != "" || err != nil {
		return job, err
	}
	return m.start(record{Owner: owner, Spec: spec, Request: request, Remote: d, Aliases: aliases})
}

// Epoch changes when an order that came during it leaves the list or its device gets a new key.
// The order would then look like one that never came.
func (m *Manager) Epoch(owner string) string { return *m.epoch.Load() + owner }

func (m *Manager) newEpoch() {
	next := rand.Text()
	m.epoch.Store(&next)
}

func (m *Manager) Ordered(owner, request, epoch string) (api.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ordered(owner, request, epoch)
}

func (m *Manager) ordered(owner, request, epoch string) (api.Job, error) {
	if request == "" {
		return api.Job{}, nil
	}
	for _, t := range m.jobs {
		if t.Owner == owner && t.Request == request {
			return t.snapshot(), nil
		}
	}
	if epoch != "" && epoch != m.Epoch(owner) {
		return api.Job{}, &files.Error{Code: files.Uncertain}
	}
	return api.Job{}, nil
}

func (m *Manager) remove(t *task) {
	delete(m.jobs, t.Job.ID)
	if t.epoch == m.Epoch(t.Owner) {
		m.newEpoch()
	}
	m.changedOrder()
}

func (m *Manager) start(rec record) (api.Job, error) {
	spec := rec.Spec
	now := time.Now()
	job := api.Job{
		ID: now.Format("20060102-") + rand.Text()[:12], Started: now.UnixNano(),
		Kind: spec.Kind, Machine: api.Local, State: api.Scanning,
		Conflicts: []api.Conflict{}, Errors: []api.Error{},
	}
	job.Sources = publicSources(spec.Sources)
	if spec.Base != nil {
		base := publicLocation(*spec.Base)
		job.Base = &base
	}
	if spec.Dest != nil {
		dest := publicLocation(*spec.Dest)
		job.Dest = &dest
	}
	if rec.Remote != nil {
		job.Machine = rec.Remote.Machine
	}
	if rec.Undo != nil {
		job.Undo = rec.Undo.Kind
	}
	rec.Job = job
	if rec.Keys == nil {
		rec.Keys = m.keys()
	}
	rec.epoch = m.Epoch(rec.Owner)
	m.order(&rec)
	t := &task{manager: m, record: rec}
	if err := t.create(); err != nil {
		// The record can be complete even though it could not be flushed.
		os.Remove(m.path(job.ID))
		if rec.Undo != nil || spec.Kind != api.Delete && spec.Kind != api.Trash || files.CodeOf(err) != files.NoSpace {
			return api.Job{}, err
		}
		t.volatile = true
	}
	m.jobs[job.ID] = t
	t.launch()
	return rec.Job, nil
}

func (t *task) launch() {
	t.ctx, t.cancel = context.WithCancel(files.WithRequest(t.manager.ctx, rand.Text()))
	t.wake = make(chan struct{})
	t.paused = make(chan struct{}, 1)
	t.speed.reset()
	t.emit()
	go t.begin(t.ctx, t.record)
}

func (t *task) begin(ctx context.Context, input record) {
	d := input.Remote
	if input.Behind != nil && d == nil && !t.ready(ctx, nil) {
		return
	}
	if d != nil {
		t.follow(ctx, *d, input)
		return
	}
	t.run(input)
}

func (t *task) run(input record) {
	m := t.manager
	var undo operations.Undo
	var err error
	if input.Undo != nil && len(input.Undo.Steps) == 0 {
		err = &files.Error{Code: files.Unsupported}
	} else if input.Undo != nil {
		err = operations.Reverse(t.ctx, orderedPlaces{m, input.Keys}, *input.Undo, t)
	} else {
		for {
			var retry operations.RetrySet
			retry, err = m.retrySet(input)
			options := operations.Options{
				JobID: input.Job.ID, Resume: input.Planned, RetryFolders: input.RetryFolders, Retry: retry, Folders: input.Folders, ArchiveTag: input.ArchiveTag,
				Answer: input.Answer, Approved: input.Approved, Names: input.Names, Confirmed: input.Confirmed, Save: t.confirm, Flushing: t.flushing, Paused: t.paused, Items: input.Items, Gone: input.Gone,
			}
			if input.Restarts > 0 && input.Spec.Kind == api.Move {
				options.Removed = sync.OnceFunc(t.removed)
			}
			if err == nil {
				undo, err = t.execute(input, options)
			}
			if !errors.Is(err, files.ErrDiskChanged) || t.ctx.Err() != nil {
				break
			}
			m.mu.Lock()
			if t.ctx.Err() != nil || m.jobs[t.Job.ID] != t {
				m.mu.Unlock()
				break
			}
			t.Job.Flushing = false
			if t.Job.State == api.Paused {
				t.pause = api.Scanning
			} else {
				t.Job.State = api.Scanning
			}
			t.Job.Errors = []api.Error{}
			t.Job.ErrorCount = 0
			m.discardFailures(t.Job.ID, t.Overflow)
			t.Overflow = failureLog{}
			t.Failed = nil
			if stop := t.interrupted(); stop != nil {
				m.mu.Unlock()
				err = fmt.Errorf("%w, %w", err, stop)
				break
			}
			input = t.record
			t.emit()
			m.mu.Unlock()
		}
	}
	if m.ctx.Err() == nil && (t.ctx.Err() != nil || err == nil && input.Planned) {
		m.mu.Lock()
		snapshot := t.record
		active := m.jobs[t.Job.ID] == t
		m.mu.Unlock()
		if active {
			m.cleanParts(snapshot)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	defer t.cancel()
	if m.ctx.Err() != nil || m.jobs[t.Job.ID] != t {
		return
	}
	t.Job.Flushing = false
	switch {
	case t.ctx.Err() != nil:
		t.Job.State = api.Cancelled
	case err != nil:
		t.Job.State = api.Failed
		t.addError(api.Location{}, err)
	default:
		t.Job.State = api.Done
		t.Confirmed = operations.Checkpoint{}
		t.Approved = nil
		t.rememberUndo(undo)
	}
	t.finish()
}

func (t *task) finish() error {
	m := t.manager
	t.Restarts = 0
	t.Job.Finished = time.Now().UnixNano()
	t.Job.Speed = 0
	t.Job.Flushing = false
	t.Job.Current = ""
	t.Job.Conflicts = []api.Conflict{}
	t.Job.ConflictCount = 0
	err := t.save()
	if err != nil {
		t.addError(api.Location{}, err)
	}
	t.emit()
	m.changedOrder()
	m.prune()
	return err
}

func (t *task) snapshot() api.Job {
	job := t.Job
	job.Errors = slices.Clone(job.Errors)
	if t.waiting != nil {
		job.Errors = append(job.Errors, *t.waiting)
	}
	return job
}

func (t *task) emit() {
	if t.manager.publish == nil || t.manager.jobs[t.Job.ID] != t {
		return
	}
	job := t.snapshot()
	t.manager.publish(t.Owner, api.Event{Type: api.JobEvent, Job: &job})
}

func (m *Manager) find(owner, id string) *task {
	t := m.jobs[id]
	if t == nil || owner != "" && t.Owner != owner {
		return nil
	}
	return t
}

func (m *Manager) Get(owner, id string) (api.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.find(owner, id); t != nil {
		return t.snapshot(), nil
	}
	return api.Job{}, notFound
}

func (m *Manager) List(owner string) []api.Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	jobs := make([]api.Job, 0, len(m.jobs))
	for _, t := range m.jobs {
		if owner == "" || owner == t.Owner {
			jobs = append(jobs, t.snapshot())
		}
	}
	slices.SortFunc(jobs, func(a, b api.Job) int { return cmp.Compare(b.Started, a.Started) })
	return jobs
}

func (m *Manager) Busy() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.jobs {
		if t.Job.Finished == 0 {
			return true
		}
	}
	return false
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return
	}
	for _, t := range m.jobs {
		if t.Remote == nil && t.ctx != nil && t.ctx.Err() != nil && t.Job.Finished == 0 {
			t.Job.State = api.Cancelled
			t.finish()
		}
	}
	m.cancel()
	for _, t := range m.jobs {
		if t.ctx != nil && t.Job.Finished == 0 {
			t.Stopped = true
			t.Restarts = 0
			t.save()
		}
	}
}

func (m *Manager) Action(owner, id, action string, answer api.Answer) error {
	m.mu.Lock()
	t := m.find(owner, id)
	// The last file can finish while cancellation is in flight.
	if t != nil && action == "cancel" && t.Job.Finished != 0 {
		m.mu.Unlock()
		return nil
	}
	if t == nil {
		m.mu.Unlock()
		return notFound
	}
	if action == "retry" && t.Job.Finished != 0 {
		// The order cannot know a machine that was paired later.
		keys := m.keys()
		maps.Copy(keys, t.Keys)
		t.Keys = keys
	}
	if t.Remote != nil && (t.Remote.Sent || action != "pause" && action != "resume") {
		if t.retrying {
			m.mu.Unlock()
			return &files.Error{Code: files.Busy}
		}
		if action == "retry" && t.Remote.ID != "" && t.Job.Finished != 0 {
			defer m.mu.Unlock()
			return m.retryRemote(t)
		}
		r := t.record
		m.mu.Unlock()
		return m.forward(t, r, action, answer)
	}
	err := m.apply(t, action, answer)
	snapshot := t.record
	m.mu.Unlock()
	if err == nil && action == "forget" && snapshot.Job.State != api.Done {
		m.cleanParts(snapshot)
	}
	return err
}

func (t *task) persist(next record) error {
	if err := t.write(next); err != nil {
		return err
	}
	t.record = next
	return nil
}

func (t *task) retry(next record) error {
	done := next.Job.State == api.Done
	named := int64(len(next.Failed) + next.Overflow.Pages*pageSize)
	// The items that left the source have no names here, so only the whole job can bring them back.
	failedItems := done && named == next.Job.ErrorCount
	// A fresh scan could delete files created after cancellation.
	if next.Spec.Kind == api.Delete && !failedItems && (next.Planned || !next.unfinished()) {
		return invalid
	}
	if next.Undo != nil || done && (next.Job.ErrorCount == 0 || next.Overflow.Incomplete) {
		return invalid
	}
	next.Restarts = 0
	next.RetryFolders = true
	next.Job.Started = time.Now().UnixNano()
	next.Job.Finished = 0
	next.Job.Files = api.Progress{}
	next.Job.Bytes = api.Progress{}
	next.Job.State = api.Scanning
	next.Job.Errors = []api.Error{}
	next.Job.ErrorCount = 0
	obsolete := next.Overflow
	if failedItems {
		obsolete = next.RetryLog
		next.Retry, next.RetryLog = next.Failed, next.Overflow
	}
	next.Failed, next.Overflow = nil, failureLog{}
	next.Job.Skipped = next.Job.Skipped && next.partial()
	if done && next.Spec.Base == nil && next.Spec.Conflicts != api.Overwrite {
		// What the job left there must not pass for the user's file.
		next.Spec.Conflicts = api.Ask
	}
	if done || !next.Planned {
		next.Planned = false
		next.Confirmed = operations.Checkpoint{}
		next.Folders = nil
		next.Approved = nil
		next.Answer = api.Answer{}
	}
	t.manager.order(&next)
	if err := t.persist(next); err != nil {
		// The record can be complete even though it could not be flushed.
		t.save()
		return err
	}
	t.manager.discardFailures(next.Job.ID, obsolete)
	t.launch()
	return nil
}

func (m *Manager) apply(t *task, action string, answer api.Answer) error {
	next := t.record
	if next.Job.Finished != 0 {
		switch action {
		case "forget":
			return m.forget(t)
		case "retry":
			if d := next.Remote; d != nil {
				// A lost first reply can leave the cancelled order under its original request ID.
				next.Request = rand.Text()
				next.Remote = &mirror{Machine: d.Machine, Issuer: d.Issuer}
				if d.Push {
					next.Remote.Machine, next.Remote.Issuer = d.Issuer, d.Machine
				}
			}
			return t.retry(next)
		}
		return invalid
	}
	pause := t.pause
	switch action {
	case "pause":
		if next.Job.State == api.Paused || next.Job.State == api.Asking {
			return invalid
		}
		pause, next.Job.State = next.Job.State, api.Paused
	case "resume":
		if next.Job.State != api.Paused {
			return invalid
		}
		next.Job.State = pause
	case "cancel":
		ctx := t.ctx
		t.cancel()
		time.AfterFunc(2*time.Second, func() { m.detach(t, ctx) })
		// A crash can stop the worker before it has a chance to save the cancellation.
		next.Job.State, next.Job.Finished = api.Cancelled, time.Now().UnixNano()
		return t.write(next)
	case "answer":
		if next.Job.State != api.Asking || !operations.ResolutionValid(answer.Conflicts) {
			return invalid
		}
		for _, choice := range answer.Files {
			if !operations.ResolutionValid(choice) {
				return invalid
			}
		}
		next.accept(answer)
		next.Job.ConflictCount = 0
		next.Job.Conflicts = []api.Conflict{}
	default:
		return invalid
	}
	if err := t.persist(next); err != nil {
		return err
	}
	if action == "pause" && pause == api.Running {
		// A paused transfer can be shut down long before the next checkpoint.
		select {
		case t.paused <- struct{}{}:
		default:
		}
	}
	t.pause = pause
	t.speed.reset()
	close(t.wake)
	t.wake = make(chan struct{})
	t.emit()
	return nil
}

func (m *Manager) detach(t *task, ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := t.Job.ID
	if m.ctx.Err() != nil || t.ctx != ctx || m.jobs[id] != t || t.Job.Finished != 0 {
		return
	}
	// An uninterruptible mount call can outlive a retry or the entire job history.
	ended := &task{record: t.record, manager: m, volatile: t.volatile}
	ended.Job.State = api.Cancelled
	m.jobs[id] = ended
	ended.finish()
}

func (m *Manager) forget(t *task) error {
	if t.clean() {
		for _, other := range m.jobs {
			dep, ok := other.Behind[t.Job.ID]
			if ok && dep.Clean && dep.Started == t.Job.Started {
				other.Behind[t.Job.ID] = dependency{}
				// A job that is being cancelled saves this when it ends.
				if err := other.save(); err != nil && other.stored != api.Cancelled {
					return err
				}
			}
		}
	}
	if err := os.Remove(m.path(t.Job.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if t.SplitSources {
		os.Remove(m.selectionPath(t.Job.ID))
	}
	m.discardFailures(t.Job.ID, t.Overflow)
	m.discardFailures(t.Job.ID, t.RetryLog)
	m.remove(t)
	if m.publish != nil {
		m.publish(t.Owner, api.Event{Type: api.JobRemoved, ID: t.Job.ID})
	}
	return nil
}

func (m *Manager) path(id string) string { return filepath.Join(m.dir, id+".json") }
func (t *task) save() error              { return t.write(t.record) }

func (t *task) write(r record) error {
	if t.volatile {
		return nil
	}
	if t.stored == api.Cancelled && t.Job.Finished == 0 && r.Job.Finished == 0 {
		return invalid
	}
	if r.SplitSources {
		r.Spec.Sources, r.Spec.Seen, r.Job.Sources, r.Aliases.Sources = nil, nil, nil, nil
	}
	t.stored = r.Job.State
	name := t.manager.path(r.Job.ID)
	err := config.Save(name, r)
	if err == nil || r.Job.Finished == 0 || r.Job.State != api.Cancelled && !r.removal() && r.Undo == nil {
		return err
	}
	var stored record
	data, readErr := os.ReadFile(name)
	// A missing record is safer than a deletion that starts again.
	if readErr != nil || json.Unmarshal(data, &stored) != nil || stored.resumes() {
		if e := os.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
			return err
		}
	}
	dir, err := os.Open(t.manager.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
