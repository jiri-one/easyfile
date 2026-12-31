package jobs

import (
	"errors"
	"log/slog"
	"maps"
	"path"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func (t *task) Check() error {
	m := t.manager
	m.mu.Lock()
	defer m.mu.Unlock()
	return t.waitForUser()
}

func (t *task) waitForUser() error {
	ctx := t.ctx
	for t.Job.State == api.Paused || t.Job.State == api.Asking {
		wake := t.wake
		t.manager.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			t.manager.mu.Lock()
			return ctx.Err()
		}
		t.manager.mu.Lock()
	}
	return ctx.Err()
}

func (r *record) accept(answer api.Answer) {
	r.Answer = answer
	r.Job.State = api.Running
	r.Planned = true
	for name, target := range r.Approved {
		if target.Choice(answer, name) == api.Skip {
			r.Job.Skipped = true
			break
		}
	}
}

func (t *task) Plan(count, bytes int64, conflicts operations.Conflicts) (api.Answer, error) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if err := t.waitForUser(); err != nil {
		return api.Answer{}, err
	}
	next := t.record
	next.Folders = conflicts.Folders
	next.RetryFolders = false
	if conflicts.Confirmed != nil {
		next.Confirmed = *conflicts.Confirmed
	}
	next.Job.Files = api.Progress{Total: count}
	next.Job.Bytes = api.Progress{Total: bytes}
	if next.Answer.Conflicts == "" && next.ArchiveTag == "" {
		next.Answer.Conflicts = next.Spec.Conflicts
	}
	if len(conflicts.Targets) > 0 {
		if next.Approved == nil {
			next.Approved = conflicts.Targets
		} else {
			next.Approved = maps.Clone(next.Approved)
			maps.Copy(next.Approved, conflicts.Targets)
		}
	}
	if len(conflicts.Sample) > 0 && !operations.ResolutionValid(next.Answer.Conflicts) {
		next.Job.Conflicts = conflicts.Sample
		next.Job.ConflictCount = int64(len(conflicts.Targets))
		next.Job.State = api.Asking
	} else {
		next.accept(next.Answer)
	}
	next.Items, next.Gone = int(count), 0
	if t.Planned {
		next.Gone = max(0, t.Items+t.Gone-next.Items)
	}
	if err := t.persist(next); err != nil {
		return api.Answer{}, err
	}
	t.speed.reset()
	t.emit()
	if err := t.waitForUser(); err != nil {
		return api.Answer{}, err
	}
	return t.Answer, nil
}

func (t *task) RememberNames(names map[string]string) error {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return err
	}
	next := t.record
	next.Names = maps.Clone(names)
	maps.Copy(next.Names, t.Names)
	return t.persist(next)
}

func (t *task) RememberArchive(tag string) error {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return err
	}
	next := t.record
	next.ArchiveTag = tag
	return t.persist(next)
}

func (t *task) Grow(count, bytes int64) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	t.Job.Files.Total += count
	t.Job.Bytes.Total += bytes
}

func (t *task) Advance(name string, bytes int64) { t.progress(name, 0, bytes, bytes) }

func (t *task) Count(name string, items, bytes int64) { t.progress(name, items, bytes, 0) }

func (t *task) progress(name string, items, bytes, moved int64) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.waitForUser() != nil {
		return
	}
	if t.stored == api.Waiting && t.Job.State == api.Running {
		t.saveState()
	}
	if name != "" {
		t.Job.Current = path.Base(name)
	}
	t.Job.Files.Done += items
	t.Job.Bytes.Done += bytes
	if speed, due := t.speed.add(moved); due {
		t.Job.Speed = speed
		t.emit()
	}
}

func (t *task) confirm(point operations.Checkpoint) error {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if err := t.ctx.Err(); err != nil {
		return err
	}
	prev := t.Confirmed
	if prev.Next == point.Next && prev.Complete == point.Complete && prev.Count == point.Count &&
		maps.Equal(prev.Parts, point.Parts) && maps.Equal(prev.Except, point.Except) {
		return nil
	}
	next := t.record
	if point.Next != prev.Next || point.Count > prev.Count || point.Complete && !prev.Complete {
		next.Restarts = 0
	}
	for part, n := range point.Parts {
		if n > prev.Parts[part] {
			next.Restarts = 0
		}
	}
	next.Confirmed = point
	return t.persist(next)
}

func (t *task) removed() {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.Restarts > 0 && t.ctx.Err() == nil {
		t.Restarts = 0
		if err := t.save(); err != nil {
			slog.Warn("Could not save move progress")
		}
	}
}

func (t *task) flushing(active bool) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.ctx.Err() == nil {
		t.Job.Flushing = active
		t.Job.Speed = 0
		t.speed.reset()
		t.emit()
	}
}

func problem(loc api.Location, err error) api.Error {
	item := api.Error{Code: files.CodeOf(err), Path: loc.Path, Message: err.Error()}
	if e, ok := errors.AsType[*files.Error](err); ok {
		if e.Path != "" {
			item.Path = e.Path
		}
		item.Message = string(e.Code)
		if e.Err != nil {
			item.Message = e.Err.Error()
		}
	}
	return item
}

func (t *task) Problem(failed operations.Failure, err error) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.ctx != nil && t.ctx.Err() != nil {
		return
	}
	t.addError(failed.Location, err)
	if failed.Path != "" {
		t.failed(failed)
	}
}

func (t *task) addError(loc api.Location, err error) {
	t.Job.ErrorCount++
	if len(t.Job.Errors) >= 100 {
		t.Job.Errors = t.Job.Errors[1:]
	}
	t.Job.Errors = append(t.Job.Errors, problem(loc, err))
}

// saveState lets a restart tell an interrupted job, which can be to blame, from a waiting one.
func (t *task) saveState() {
	if err := t.save(); err != nil {
		slog.Warn("Could not save job state")
	}
}

func (t *task) Wait(err error, delay time.Duration) error {
	m := t.manager
	m.mu.Lock()
	if e := t.waitForUser(); e != nil {
		m.mu.Unlock()
		return e
	}
	t.waiters++
	if t.waiters == 1 {
		reason := problem(api.Location{}, err)
		t.waiting = &reason
		t.Job.State = api.Waiting
		if t.stored != api.Waiting {
			t.saveState()
		}
		t.Job.Speed = 0
		t.emit()
	}
	m.mu.Unlock()
	select {
	case <-t.ctx.Done():
	case <-time.After(delay):
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t.waiters--
	if t.waiters == 0 {
		t.waiting = nil
		t.speed.reset()
		if t.Job.State == api.Paused {
			t.pause = api.Running
		} else {
			t.Job.State = api.Running
			t.emit()
		}
	}
	return t.waitForUser()
}
