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
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func New(state string, resolver operations.Resolver, publish func(string, api.Event)) (*Manager, error) {
	dir := filepath.Join(state, "jobs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	names, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, resolver: resolver, publish: publish, jobs: make(map[string]*task)}
	for _, name := range names {
		if !strings.HasSuffix(name.Name(), ".json") || !name.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name.Name()))
		t := &task{manager: m}
		if err != nil || json.Unmarshal(data, &t.record) != nil || t.Job.ID == "" ||
			t.Job.ID+".json" != name.Name() || t.Undo == nil && operations.Validate(t.Spec) != nil {
			slog.Warn("Skipping an unreadable job record")
			continue
		}
		m.jobs[t.Job.ID] = t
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
		slog.Warn("Could not remove a revoked device's job record")
	}
}

func (m *Manager) End(owner string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.jobs {
		if t.Owner != "" && (owner == "" || owner == t.Owner) {
			m.end(t)
		}
	}
}

func (t *task) clearRestarts() {
	if t.Restarts != 0 {
		t.Restarts = 0
		if err := t.save(); err != nil {
			slog.Warn("Could not clear the job restart counter")
		}
	}
}

func (t *task) restart() error {
	if t.Remote == nil && (t.Spec.Kind == api.Delete || t.Spec.Kind == api.Trash || t.Undo != nil) {
		return errors.New("interrupted by restart")
	}
	if t.Remote == nil && t.Job.State == api.Paused {
		return nil
	}
	t.Restarts++
	if t.Restarts >= 3 {
		return errors.New("job stopped after three interruptions without progress")
	}
	return t.save()
}

func (m *Manager) Restart() {
	m.mu.Lock()
	defer m.mu.Unlock()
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
			continue
		}
		if t.Remote != nil {
			t.launch()
			continue
		}
		if !t.Planned {
			t.Approved = nil
		}
		if t.Job.State == api.Paused {
			t.pause = api.Scanning
		} else {
			t.Job.State = api.Scanning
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
			m.forget(t)
		}
	}
}

func (m *Manager) undoPath() string { return filepath.Join(m.dir, "..", "undo.json") }

func (m *Manager) Remember(undo operations.Undo) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.remember(undo)
}

func (m *Manager) remember(undo operations.Undo) {
	m.undo = append(m.undo, undo)
	if len(m.undo) > 20 {
		m.undo = m.undo[1:]
	}
	config.Save(m.undoPath(), m.undo)
}

func (m *Manager) Undoable() *api.Undo {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.undo) == 0 {
		return nil
	}
	last := m.undo[len(m.undo)-1]
	return &api.Undo{Kind: last.Kind, Count: len(last.Steps)}
}

func (m *Manager) Undo() (api.Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.undo) == 0 {
		return api.Job{}, notFound
	}
	last := m.undo[len(m.undo)-1]
	spec := api.JobSpec{Kind: api.Move}
	if last.Kind == "copy" {
		spec.Kind = api.Trash
	}
	if last.Kind == "mkdir" {
		spec.Kind = api.Delete
	}
	for _, step := range last.Steps {
		spec.Sources = append(spec.Sources, step.Location)
	}
	job, err := m.start(record{Spec: spec, Undo: &last})
	if err != nil {
		return api.Job{}, err
	}
	m.undo = m.undo[:len(m.undo)-1]
	return job, config.Save(m.undoPath(), m.undo)
}
