package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

type selection struct {
	Aliases []api.Location `json:",omitempty"`
	Sources []api.Location
	Seen    map[string]api.Seen
}

func (m *Manager) selectionPath(id string) string { return filepath.Join(m.dir, id+".selection") }

func (t *task) create() error {
	// A checkpoint should not rewrite a large selection that never changes.
	if len(t.Spec.Sources) >= pageSize {
		if err := config.Save(t.manager.selectionPath(t.Job.ID), selection{t.Aliases.Sources, t.Spec.Sources, t.Spec.Seen}); err != nil {
			return err
		}
		t.SplitSources = true
	}
	return t.save()
}

func (t *task) loadSelection() bool {
	if !t.SplitSources {
		return true
	}
	data, err := os.ReadFile(t.manager.selectionPath(t.Job.ID))
	var selected selection
	if err != nil || json.Unmarshal(data, &selected) != nil || len(selected.Sources) == 0 {
		return false
	}
	t.Spec.Sources, t.Spec.Seen, t.Aliases.Sources = selected.Sources, selected.Seen, selected.Aliases
	t.Job.Sources = publicSources(selected.Sources)
	return true
}

func New(state string, resolver operations.Resolver, publish func(string, api.Event)) (*Manager, error) {
	dir := filepath.Join(state, "jobs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	m := &Manager{changed: make(chan struct{}), dir: dir, resolver: resolver, publish: publish, jobs: make(map[string]*task)}
	for _, name := range names {
		if id, ok := strings.CutSuffix(name.Name(), ".selection"); ok && name.Type().IsRegular() {
			if _, err := os.Stat(m.path(id)); errors.Is(err, os.ErrNotExist) {
				os.Remove(m.selectionPath(id))
			}
			continue
		}
		if !strings.HasSuffix(name.Name(), ".json") || !name.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name.Name()))
		t := &task{manager: m}
		if err != nil || json.Unmarshal(data, &t.record) != nil || t.Job.ID == "" ||
			t.Job.ID+".json" != name.Name() || !t.loadSelection() || t.Undo == nil && operations.Validate(t.Spec) != nil {
			slog.Warn("Skipping an unreadable job record")
			continue
		}
		m.jobs[t.Job.ID] = t
	}
	for _, t := range m.jobs {
		// Version 0.2.3 kept the list even after the removal had begun.
		if t.Planned {
			t.Spec.After = nil
		}
		m.after(&t.record)
	}
	data, err := os.ReadFile(m.undoPath())
	if err == nil {
		err = json.Unmarshal(data, &m.undo)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("Ignoring unreadable undo history")
		m.undo = nil
	}
	ctx, stop := context.WithCancelCause(context.Background())
	m.ctx, m.cancel = ctx, func() { stop(operations.ErrStopping) }
	return m, nil
}

func (m *Manager) known(owner string) bool {
	return owner == "" || m.devices == nil ||
		slices.ContainsFunc(m.devices(), func(d api.Device) bool { return d.ID == owner })
}

func (m *Manager) SetDevices(devices func() []api.Device) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.devices = devices
	m.dropHistory(func(u undoEntry) bool { return !m.known(u.Owner) })
	for _, t := range m.jobs {
		if !m.known(t.Owner) {
			m.end(t)
		}
	}
}

func (m *Manager) end(t *task) {
	if t.cancel != nil {
		t.cancel()
	}
	if err := m.forget(t); err != nil {
		delete(m.jobs, t.Job.ID)
		m.changedOrder()
		slog.Warn("Could not remove a revoked device's job record")
	}
}

func (m *Manager) End(owner string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropHistory(func(u undoEntry) bool { return u.Owner != "" && (owner == "" || owner == u.Owner) })
	for _, t := range m.jobs {
		if t.Owner != "" && (owner == "" || owner == t.Owner) {
			m.end(t)
		}
	}
}

func (r *record) resumes() bool {
	// Version 0.2.3 saved what a removal waits for only in its order.
	waits := r.Behind != nil || len(r.Spec.After) > 0 && !r.Planned
	return r.Job.Finished == 0 && (r.Remote != nil || waits || !r.removal() && r.Undo == nil)
}

func (t *task) restart() error {
	if !t.resumes() {
		return errors.New("interrupted by restart")
	}
	t.Job.Flushing = false
	if t.Stopped {
		t.Stopped = false
		return t.save()
	}
	if t.Remote != nil || t.Job.State == api.Paused || t.Behind != nil {
		return nil
	}
	if t.Job.State == api.Waiting {
		t.Job.State = api.Scanning
		t.saveState()
		return nil
	}
	return t.interrupted()
}

func (t *task) interrupted() error {
	t.Restarts++
	if t.Restarts >= 3 {
		return errors.New("job stopped after three interruptions without progress")
	}
	return t.save()
}

// Version 0.2.3 saved neither the machines of its jobs nor whether they had skipped anything.
func (m *Manager) adopt() {
	old := false
	for i := range m.undo {
		if u := &m.undo[i]; u.Keys == nil {
			u.Keys, old = m.keys(), true
		}
	}
	if old && m.saveHistory() != nil {
		slog.Warn("Could not save undo history")
	}
	for _, t := range m.jobs {
		if t.Keys == nil {
			t.Keys = m.keys()
			t.Job.Skipped = t.canSkip() && (t.Job.Finished != 0 || t.partial())
			t.saveState()
		}
	}
}

func (m *Manager) Restart() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.adopt()
	m.prune()
	for _, t := range m.jobs {
		if t.Job.Finished != 0 || t.ctx != nil {
			continue
		}
		if err := t.restart(); err != nil {
			t.Job.State = api.Failed
			t.Job.Finished = time.Now().UnixNano()
			t.addError(api.Location{}, err)
			t.save()
			t.emit()
			m.changedOrder()
			continue
		}
		if t.Remote != nil && t.Remote.Sent {
			t.launch()
			continue
		}
		if !t.Planned {
			t.Approved = nil
		}
		state := api.Scanning
		if t.Behind != nil {
			state = api.Waiting
		}
		if t.Job.State == api.Paused {
			t.pause = state
		} else {
			t.Job.State = state
		}
		t.Job.Errors = []api.Error{}
		t.Job.ErrorCount = 0
		t.Job.Conflicts = []api.Conflict{}
		t.Job.ConflictCount = 0
		m.discardFailures(t.Job.ID, t.Overflow)
		t.Overflow = failureLog{}
		t.Failed = nil
		t.launch()
	}
}

func (m *Manager) prune() {
	cutoff := time.Now().AddDate(0, 0, -7).UnixNano()
	var done []*task
	for _, t := range m.jobs {
		if t.Job.Finished != 0 {
			done = append(done, t)
		}
	}
	slices.SortFunc(done, func(a, b *task) int { return cmp.Compare(b.Job.Finished, a.Job.Finished) })
	for i, t := range done {
		if i >= 100 || t.Job.Finished < cutoff {
			if m.forget(t) == nil && t.Job.State != api.Done {
				go m.cleanParts(t.record)
			}
		}
	}
}

type undoEntry struct {
	operations.Undo
	Keys    map[string]string
	Owner   string `json:",omitempty"`
	JobID   string `json:",omitempty"`
	Machine string `json:",omitempty"`
	Count   int    `json:",omitempty"`
	Started int64  `json:",omitempty"`
}

func (m *Manager) undoPath() string { return filepath.Join(m.dir, "..", "undo.json") }

func (m *Manager) Remember(undo operations.Undo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.remember(undoEntry{Undo: undo, Keys: m.keys(), Started: time.Now().UnixNano()})
}

func (m *Manager) saveHistory() error {
	return config.Save(m.undoPath(), m.undo)
}

func (m *Manager) dropHistory(drop func(undoEntry) bool) {
	before := len(m.undo)
	m.undo = slices.DeleteFunc(m.undo, drop)
	if len(m.undo) != before && m.saveHistory() != nil {
		slog.Warn("Could not remove revoked undo history")
	}
}

func (t *task) rememberUndo(undo operations.Undo) {
	if t.Undo != nil {
		return
	}
	switch t.Spec.Kind {
	case api.Copy, api.Sync, api.Move, api.Trash:
	default:
		return
	}
	// After a ticket expires only a pulled copy can be undone entirely here.
	if t.Spec.Peer != nil && (!t.Spec.Kind.IsCopy() || t.Spec.Dest == nil || t.Spec.Dest.FS == api.PeerFS) {
		return
	}
	entry := undoEntry{Undo: undo, Keys: t.Keys, Owner: t.Owner, JobID: t.Job.ID, Started: t.Job.Started}
	if d := t.Remote; d != nil {
		entry.Machine, entry.JobID = d.Machine, d.ID
	}
	if len(undo.Steps) == 0 {
		// An irreversible operation must not leave the previous action under Ctrl+Z.
		if t.Remote == nil && (t.Owner != "" || t.manager.lastUndo("", "") < 0) {
			return
		}
		entry.Kind, entry.Count = string(t.Spec.Kind), len(t.Spec.Sources)
		if t.Spec.Kind == api.Sync {
			entry.Kind = string(api.Copy)
		}
	}
	t.manager.remember(entry)
}

func (m *Manager) remember(u undoEntry) {
	at := len(m.undo)
	// A slow disk can finish an earlier command after a later one.
	for at > 0 && m.undo[at-1].Started > u.Started {
		at--
	}
	m.undo = slices.Insert(m.undo, at, u)
	count := 0
	for i := len(m.undo) - 1; i >= 0; i-- {
		if m.undo[i].Owner == u.Owner {
			count++
			if count > 20 {
				m.undo = slices.Delete(m.undo, i, i+1)
				break
			}
		}
	}
	if err := m.saveHistory(); err != nil {
		slog.Warn("Could not save undo history")
	}
}

func (m *Manager) lastUndo(owner, id string) int {
	for i := len(m.undo) - 1; i >= 0; i-- {
		u := m.undo[i]
		if u.Owner == owner && (id == "" || u.JobID == id) {
			return i
		}
	}
	return -1
}

// nextUndo refuses to skip a command that is only waiting for its disk, because its files already look finished.
func (m *Manager) nextUndo() (int, error) {
	i := m.lastUndo("", "")
	for _, t := range m.jobs {
		if t.Owner != "" || t.Job.Finished != 0 {
			continue
		}
		flushing := t.Job.Flushing && (i < 0 || t.Job.Started > m.undo[i].Started)
		if flushing || t.Undo != nil && t.Job.State != api.Waiting {
			return -1, &files.Error{Code: files.Busy}
		}
	}
	return i, nil
}

func (m *Manager) Undoable() (*api.Undo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, err := m.nextUndo()
	if i < 0 {
		return nil, err
	}
	last := m.undo[i]
	return &api.Undo{Kind: last.Kind, Count: cmp.Or(last.Count, len(last.Steps))}, nil
}

// UndoPlaces lets the caller look for other names without holding up the jobs.
func (m *Manager) UndoPlaces() (started int64, places []api.Location) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, _ := m.nextUndo()
	if i < 0 {
		return -1, nil
	}
	last := m.undo[i]
	for _, step := range last.Steps {
		places = append(places, step.Location)
		if last.Kind != string(api.Copy) {
			places = append(places, step.Original)
		}
	}
	return last.Started, places
}

func (m *Manager) Undo(queue bool, started int64, aliases []api.Location) (api.Job, error) {
	return m.UndoJob("", "", "", queue, started, aliases)
}

func (m *Manager) UndoJob(owner, id, request string, queue bool, started int64, aliases []api.Location) (api.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if (owner == "") != (id == "") || !m.known(owner) {
		return api.Job{}, &files.Error{Code: files.Unauthorized}
	}
	if request != "" {
		request = id + "/" + request
		for _, t := range m.jobs {
			if t.Owner == owner && t.Undo != nil && t.Request == request {
				return t.snapshot(), nil
			}
		}
	}
	i := m.lastUndo(owner, id)
	if owner == "" {
		var err error
		if i, err = m.nextUndo(); err != nil {
			return api.Job{}, err
		}
	}
	if i < 0 {
		if id != "" && m.find(owner, id) != nil {
			return api.Job{}, &files.Error{Code: files.Unsupported}
		}
		return api.Job{}, notFound
	}
	last := m.undo[i]
	if started != 0 && started != last.Started {
		return api.Job{}, &files.Error{Code: files.Busy}
	}
	spec := api.JobSpec{Kind: api.Move, Queue: queue}
	if last.Kind == "copy" {
		spec.Kind = api.Trash
	}
	if last.Kind == "mkdir" {
		spec.Kind = api.Delete
	}
	for _, step := range last.Steps {
		spec.Sources = append(spec.Sources, step.Location)
	}
	rec := record{Owner: owner, Request: request, Spec: spec, Undo: &last.Undo, Keys: last.Keys, Aliases: Aliases{Sources: aliases}}
	if last.Machine != "" {
		rec.Remote = &mirror{Machine: last.Machine, UndoID: last.JobID}
	}
	job, err := m.start(rec)
	if err != nil {
		return api.Job{}, err
	}
	m.undo = slices.Delete(m.undo, i, i+1)
	return job, m.saveHistory()
}
