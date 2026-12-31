package jobs

import (
	"cmp"
	"context"
	"path"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/operations"
	"golang.org/x/text/unicode/norm"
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
	// An older runner does not say whether it skipped anything.
	silent := r.Remote != nil && !r.Remote.Queue && r.canSkip()
	return r.Job.State == api.Done && r.Job.ErrorCount == 0 && !r.Job.Skipped && !silent
}

func (r *record) canSkip() bool {
	return r.Spec.Dest != nil && r.Spec.Kind != api.Sync && r.Spec.Conflicts != api.Overwrite
}

func (r *record) partial() bool {
	return r.Spec.Kind != api.Pack && (len(r.Retry) > 0 || r.RetryLog.Pages > 0)
}

func (m *Manager) machine(r *record, id string) string {
	if id == "" || id == api.Local {
		return api.Local
	}
	if key := cmp.Or(r.Keys[id], m.key(id)); key != "" {
		return "key:" + key
	}
	return id
}

// Phones and USB sticks ignore case, phones also the form of accents. Elsewhere a job can only wait needlessly.
func fold(name string) string { return strings.ToLower(strings.ToUpper(norm.NFD.String(name))) }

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
	for len(loc.Path) > 1 {
		loc.Path = loc.Path[:max(1, strings.LastIndexByte(loc.Path, '/'))]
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
	entry := p[loc]
	found := entry.below | entry.here
	for len(loc.Path) > 1 {
		loc.Path = loc.Path[:max(1, strings.LastIndexByte(loc.Path, '/'))]
		found |= p[loc].here
	}
	return found
}

// A small job rarely needs the numbered names of a large selection.
func (p places) targets(dest api.Location, spec api.JobSpec) []string {
	if p != nil && len(p) < pageSize && len(p) < len(spec.Sources) && spec.Kind != api.Sync && spec.Name == "" {
		wanted := map[string]bool{}
		for at := range p {
			if at.FS == dest.FS && path.Dir(at.Path) == dest.Path {
				name := path.Base(at.Path)
				if strings.Contains(name, " (") {
					return operations.WriteTicket(spec).Names
				}
				wanted[name] = true
			}
		}
		for _, src := range spec.Sources {
			if name := path.Base(path.Clean(src.Path)); wanted[fold(name)] {
				return []string{name}
			}
		}
		// The folder itself or an ancestor can still be a source.
		return []string{path.Base(path.Clean(spec.Sources[0].Path))}
	}
	return operations.WriteTicket(spec).Names
}

func (m *Manager) visit(r *record, visit func(api.Location, access) bool, relevant places) {
	keys := map[string]string{"": api.Local, api.Local: api.Local}
	if r.Spec.Peer != nil {
		keys[api.PeerFS] = "key:" + r.Spec.Peer.Key
	}
	place := func(loc api.Location) api.Location {
		if _, ok := keys[loc.FS]; !ok {
			keys[loc.FS] = m.machine(r, loc.FS)
		}
		return api.Location{FS: keys[loc.FS], Path: fold(path.Clean(loc.Path))}
	}
	mode := readSource
	if r.Spec.Kind == api.Move || r.removal() || r.Undo != nil {
		mode = takeSource
	}
	for _, list := range [][]api.Location{r.Spec.Sources, r.Aliases.Sources} {
		var outside api.Location
		for i, loc := range list {
			if outside.Path != "" && loc.FS == outside.FS && strings.HasPrefix(loc.Path, outside.Path) {
				continue
			}
			if i == 0 && relevant != nil && len(list) >= pageSize {
				dir, _ := path.Split(loc.Path)
				parent := api.Location{FS: loc.FS, Path: dir}
				if relevant.at(place(parent)) == 0 {
					outside = parent
					continue
				}
			}
			if visit(place(loc), mode) {
				return
			}
		}
	}
	if r.Undo != nil && (r.Undo.Kind == "move" || r.Undo.Kind == "rename") {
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
		for _, name := range relevant.targets(dest, r.Spec) {
			if visit(place(api.Location{FS: d.FS, Path: path.Join(d.Path, name)}), writeTarget) {
				return
			}
		}
		for name, renamed := range r.Names {
			if !strings.Contains(name, "/") && visit(place(api.Location{FS: d.FS, Path: path.Join(d.Path, renamed)}), writeTarget) {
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
		first := m.find(r.Owner, id)
		if first == nil {
			id = ""
		}
		r.depend(id, first, true)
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
			next.at(api.Location{FS: m.machine(&first.record, first.Remote.Machine), Path: "/"})&sourceAccess != 0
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

func (m *Manager) pending(r *record, d *mirror) (wait, failed bool, after []string) {
	for id, dep := range r.Behind {
		first := m.jobs[id]
		same := first != nil && first.Job.Started == dep.Started
		if !same || first.Job.Finished != 0 {
			if dep.Clean && (!same || !first.clean()) {
				return false, true, nil
			}
			continue
		}
		u := first.Remote
		if d == nil || d.Issuer != "" || d.UndoID != "" || u == nil || u.ID == "" || u.Issuer != "" || u.UndoID != "" || first.retrying ||
			m.machine(&first.record, u.Machine) != m.machine(r, d.Machine) {
			wait = true
			continue
		}
		if dep.Clean {
			after = append(after, u.ID)
		}
	}
	return wait, failed, after
}

func (t *task) ready(ctx context.Context, d *mirror) bool {
	m := t.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	for ctx.Err() == nil && t.waitForUser() == nil {
		wait, failed, after := m.pending(&t.record, d)
		if !wait {
			if failed {
				t.cancel()
				t.Job.State = api.Failed
				t.addError(api.Location{}, &files.Error{Code: files.Unfinished})
				t.finish()
				return false
			}
			if d != nil {
				d.After = after
			} else if t.Behind != nil {
				next := t.record
				next.Behind = nil
				next.Job.State = api.Scanning
				if err := t.persist(next); err != nil {
					t.cancel()
					t.Job.State = api.Failed
					t.addError(api.Location{}, err)
					t.finish()
					return false
				}
				t.emit()
			}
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
