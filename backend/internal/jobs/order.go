package jobs

import (
	"context"
	"path"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

// A retry reuses the id, but must never inherit jobs waiting for the old attempt.
type dependency struct {
	Started int64
	Clean   bool
}

func (r *record) removal() bool {
	return r.Undo == nil && (r.Spec.Kind == api.Delete || r.Spec.Kind == api.Trash)
}

func (r *record) unfinished() bool {
	return r.Job.State == api.Failed && len(r.Job.Errors) > 0 && r.Job.Errors[0].Code == files.Unfinished
}

func (r *record) clean() bool {
	return r.Job.State == api.Done && r.Job.ErrorCount == 0 && !r.Job.Skipped
}

func (m *Manager) machine(id string) string {
	if id == "" || id == api.Local {
		return api.Local
	}
	if m.peers != nil {
		if p, ok := m.peers.Peer(id); ok && p.Key != "" {
			return "key:" + p.Key
		}
	}
	return id
}

type access uint8

const (
	readSource access = 1 << iota
	takeSource
	writeTarget
	sourceAccess = readSource | takeSource
)

type places map[api.Location]struct{ here, below access }

func (p places) add(loc api.Location, mode access) bool {
	entry := p[loc]
	entry.here |= mode
	p[loc] = entry
	for loc.Path != "/" {
		loc.Path = path.Dir(loc.Path)
		entry = p[loc]
		if entry.below&mode != 0 {
			break
		}
		entry.below |= mode
		p[loc] = entry
	}
	return false
}

func (p places) at(loc api.Location) access {
	found := p[loc].below
	for {
		found |= p[loc].here
		if loc.Path == "/" {
			return found
		}
		loc.Path = path.Dir(loc.Path)
	}
}

func (m *Manager) visit(r *record, visit func(api.Location, access) bool, relevant places) {
	keys := map[string]string{"": api.Local, api.Local: api.Local}
	if r.Spec.Peer != nil {
		keys[api.PeerFS] = "key:" + r.Spec.Peer.Key
	}
	place := func(loc api.Location) api.Location {
		if _, ok := keys[loc.FS]; !ok {
			keys[loc.FS] = m.machine(loc.FS)
		}
		return api.Location{FS: keys[loc.FS], Path: path.Clean(loc.Path)}
	}
	mode := readSource
	if r.Spec.Kind == api.Move || r.removal() || r.Undo != nil {
		mode = takeSource
	}
	for _, list := range [][]api.Location{r.Spec.Sources, r.Aliases.Sources} {
		for _, loc := range list {
			if visit(place(loc), mode) {
				return
			}
		}
	}
	if r.Undo != nil {
		for _, step := range r.Undo.Steps {
			if step.Original.Path != "" && visit(place(step.Original), writeTarget) {
				return
			}
		}
	}
	for _, d := range []*api.Location{r.Spec.Dest, r.Aliases.Dest} {
		if d == nil {
			continue
		}
		dest := place(*d)
		if relevant != nil && relevant.at(dest) == 0 {
			continue
		}
		if r.Spec.Kind == api.Pack || r.Spec.Kind == api.Unpack {
			if visit(dest, writeTarget) {
				return
			}
			continue
		}
		for _, name := range operations.WriteTicket(r.Spec).Names {
			if visit(api.Location{FS: dest.FS, Path: path.Join(dest.Path, name)}, writeTarget) {
				return
			}
		}
	}
}

func (r *record) depend(id string, first *task, clean bool) {
	if r.Behind == nil {
		r.Behind = make(map[string]dependency)
	}
	var started int64
	if first != nil {
		started = first.Job.Started
	}
	r.Behind[id] = dependency{started, clean}
}

func (m *Manager) after(r *record) {
	for _, id := range r.Spec.After {
		r.depend(id, m.find(r.Owner, id), true)
	}
	r.Spec.After = nil
}

func (m *Manager) order(r *record) {
	previous := r.Behind
	r.Behind = nil
	for id, wait := range previous {
		if wait.Clean {
			r.depend(id, m.jobs[id], true)
		}
	}
	m.after(r)
	var next places
	for id, first := range m.jobs {
		active := first.Job.Finished == 0
		recent := r.removal() && !first.removal() && first.Job.State != api.Cancelled &&
			first.Job.ErrorCount > 0 && r.Job.Started-first.Job.Finished < int64(10*time.Second)
		if id == r.Job.ID || r.Behind[id].Clean || !active && !recent {
			continue
		}
		if next == nil {
			next = places{}
			m.visit(r, next.add, nil)
		}
		wait := r.Spec.Queue && r.Owner == first.Owner
		clean := r.removal() && active && first.Undo != nil && first.Remote != nil &&
			next.at(api.Location{FS: m.machine(first.Remote.Machine), Path: "/"})&sourceAccess != 0
		if r.Spec.Kind != api.Unpack || first.Spec.Kind != api.Unpack {
			m.visit(&first.record, func(loc api.Location, mode access) bool {
				at := next.at(loc)
				clean = clean || r.removal() && mode&sourceAccess != 0 && at&sourceAccess != 0
				wait = wait || mode != readSource && at != 0 || at&takeSource != 0
				return clean || wait && !r.removal()
			}, next)
		}
		if clean || active && wait {
			r.depend(id, first, clean)
		}
	}
	if len(r.Behind) > 0 {
		r.Job.State = api.Waiting
	}
}

func (m *Manager) changedOrder() {
	close(m.changed)
	m.changed = make(chan struct{})
}

func (t *task) ready(ctx context.Context) bool {
	m := t.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	for ctx.Err() == nil && t.waitForUser() == nil {
		wait, failed := false, false
		for id, dep := range t.Behind {
			first := m.jobs[id]
			same := first != nil && first.Job.Started == dep.Started
			if same && first.Job.Finished == 0 {
				wait = true
			} else if dep.Clean && (!same || !first.clean()) {
				failed = true
			}
		}
		if !wait {
			if failed {
				t.cancel()
				t.Job.State = api.Failed
				t.addError(api.Location{}, &files.Error{Code: files.Unfinished})
				t.finish()
				return false
			}
			t.Job.State = api.Scanning
			t.emit()
			return true
		}
		changed := m.changed
		m.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		m.mu.Lock()
	}
	if m.ctx.Err() == nil && m.jobs[t.Job.ID] == t && t.ctx == ctx && t.Job.Finished == 0 {
		t.Job.State = api.Cancelled
		t.finish()
	}
	return false
}
