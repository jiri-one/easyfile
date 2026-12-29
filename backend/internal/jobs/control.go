package jobs

import (
	"errors"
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
	for t.Job.State == api.Paused || t.Job.State == api.Asking {
		wake := t.wake
		t.manager.mu.Unlock()
		select {
		case <-wake:
		case <-t.ctx.Done():
			t.manager.mu.Lock()
			return t.ctx.Err()
		}
		t.manager.mu.Lock()
	}
	return t.ctx.Err()
}

func (t *task) Plan(count, bytes int64, conflicts []api.Conflict) (api.Answer, error) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if err := t.waitForUser(); err != nil {
		return api.Answer{}, err
	}
	next := t.record
	next.Job.Files = api.Progress{Total: count}
	next.Job.Bytes = api.Progress{Total: bytes}
	if next.Answer.Conflicts == "" {
		next.Answer.Conflicts = next.Spec.Conflicts
	}
	if len(conflicts) > 0 && !operations.ResolutionValid(next.Answer.Conflicts) {
		next.Job.Conflicts = conflicts
		next.Job.State = api.Asking
	} else {
		next.rememberChoices(conflicts)
		next.Job.State = api.Running
	}
	if err := t.persist(next); err != nil {
		return api.Answer{}, err
	}
	t.lastEvent = time.Now()
	t.emit()
	if err := t.waitForUser(); err != nil {
		return api.Answer{}, err
	}
	return t.Answer, nil
}

// A skipped destination must never count as a completed move after a restart.
func (t *record) rememberChoices(conflicts []api.Conflict) {
	if len(conflicts) == 0 || t.Spec.Kind != api.Copy && t.Spec.Kind != api.Move {
		return
	}
	if t.Original == nil {
		t.Original = make(map[string]api.Resolution, len(conflicts))
	}
	for _, conflict := range conflicts {
		t.Original[conflict.Path] = operations.Choice(t.Answer, conflict)
	}
}

func (t *task) Grow(count, bytes int64) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	t.Job.Files.Total += count
	t.Job.Bytes.Total += bytes
}

func (t *task) Advance(name string, count, bytes int64) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.waitForUser() != nil {
		return
	}
	t.Job.Current = path.Base(name)
	t.Job.Files.Done += count
	t.Job.Bytes.Done += bytes
	elapsed := time.Since(t.lastEvent)
	if elapsed < time.Second/4 {
		return
	}
	t.Job.Speed = max(0, int64(float64(t.Job.Bytes.Done-t.lastBytes)/elapsed.Seconds()))
	t.lastEvent = time.Now()
	t.lastBytes = t.Job.Bytes.Done
	t.emit()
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
	t.addError(failed.Location, err)
	if failed.Path != "" {
		t.Failed = append(t.Failed, failed)
	}
}

func (t *task) addError(loc api.Location, err error) {
	t.Job.ErrorCount++
	if len(t.Job.Errors) >= 100 {
		t.Job.Errors = t.Job.Errors[1:]
	}
	t.Job.Errors = append(t.Job.Errors, problem(loc, err))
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
		if t.Job.State == api.Paused {
			t.pause = api.Running
		} else {
			t.Job.State = api.Running
			t.emit()
		}
	}
	return t.waitForUser()
}
