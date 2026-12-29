package jobs

import (
	"context"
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

func (t *task) Plan(count, bytes int64, conflicts operations.Conflicts) (api.Answer, error) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if err := t.waitForUser(); err != nil {
		return api.Answer{}, err
	}
	next := t.record
	next.Folders = conflicts.Folders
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
		next.Job.State = api.Running
		next.Planned = true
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

func (t *task) trackPart(name, part string, offset int64) {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.ctx.Err() != nil {
		return
	}
	if old := t.Parts[name]; old != part {
		delete(t.Reached, old)
	}
	t.Parts = maps.Clone(t.Parts)
	if part == "" {
		delete(t.Parts, name)
		return
	}
	if t.Parts == nil {
		t.Parts = make(map[string]string)
	}
	t.Parts[name] = part
	// Only the target can confirm what survived an interruption.
	if offset > t.Reached[part] {
		if t.Reached == nil {
			t.Reached = make(map[string]int64)
		}
		t.Reached[part] = offset
		t.Restarts = 0
		if err := t.save(); err != nil {
			slog.Warn("Could not save confirmed file progress")
		}
	}
}

// Cancellation can precede a fresh scan when the source has gone offline.
func (t *task) dropPreviousParts(input record) {
	if d := input.Spec.Dest; d == nil || d.FS != "" && d.FS != api.Local {
		return
	}
	ctx, cancel := context.WithTimeout(t.manager.ctx, 2*time.Second)
	defer cancel()
	dest := *input.Spec.Dest
	d, err := operations.DirectoryID(dest.Path)
	if err != nil || input.Folders[dest.Path] != (operations.Folder{Device: d.Device, Inode: d.Inode}) {
		return
	}
	fs, err := t.manager.resolver.Resolve(ctx, dest)
	if err != nil {
		return
	}
	for name, part := range input.Parts {
		if ctx.Err() != nil {
			return
		}
		fs.DropPartial(ctx, name, part)
	}
}

func (t *task) Stored() {
	t.manager.mu.Lock()
	defer t.manager.mu.Unlock()
	if t.ctx.Err() == nil {
		t.clearRestarts()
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
