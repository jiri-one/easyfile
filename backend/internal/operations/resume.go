package operations

import (
	"bytes"
	"io"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

// A mount may round or refuse timestamps even when the copy succeeded.
func (p *plan) matches(task *item, dest files.Entry) (bool, error) {
	source := task.entry
	if source.Kind != dest.Kind || source.Size != dest.Size {
		return false, nil
	}
	if p.spec.Kind == api.Move {
		if err := p.unchanged(task); err != nil {
			return false, err
		}
	}
	if source.Kind == files.Link {
		return source.Target == dest.Target, nil
	}
	if source.Kind != files.File {
		return false, nil
	}
	if source.Size == 0 || source.Modified == dest.Modified {
		return true, nil
	}
	if p.spec.Dest.FS == api.PeerFS {
		return false, nil
	}
	left, err := task.place().Open(p.ctx, task.source().Path, 0)
	if err != nil {
		return false, err
	}
	defer left.Close()
	right, err := p.dest.Open(p.ctx, task.target(), 0)
	if err != nil {
		return false, err
	}
	defer right.Close()
	if p.compare == nil {
		p.compare = make([]byte, 256<<10)
	}
	a, b := p.compare[:128<<10], p.compare[128<<10:]
	for remaining := source.Size; remaining > 0; {
		if err := p.control.Check(); err != nil {
			return false, err
		}
		n := min(int64(len(a)), remaining)
		if _, err := io.ReadFull(left, a[:n]); err != nil {
			return false, err
		}
		if _, err := io.ReadFull(right, b[:n]); err != nil {
			return false, err
		}
		if !bytes.Equal(a[:n], b[:n]) {
			return false, nil
		}
		remaining -= n
	}
	return true, nil
}

func (p *plan) write(task *item, do func(*item) error, result *remote.BatchResult) error {
	// After a lost batch reply, reconcile each item without a separate backoff.
	again := result != nil && result.Interrupted()
	return retry(p.control, func() error {
		if again && p.dest != nil {
			done, err := p.stored(task)
			if done || err != nil {
				return err
			}
		}
		if !again && result != nil {
			again = true
			if task.entry.Kind == files.Dir {
				return result.Err()
			}
			return p.smallResult(task, result)
		}
		again = true
		return do(task)
	})
}

// A reply can be lost after the other side commits the write.
func (p *plan) stored(task *item) (bool, error) {
	d, err := p.dest.Stat(p.ctx, task.target())
	if files.CodeOf(err) == files.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if task.existing != nil && (task.entry.Kind == files.Dir || d.Identity() == task.existing.Identity()) {
		return false, nil
	}
	e := d.Entry
	if e.Kind != task.entry.Kind {
		return false, nil
	}
	if e.Kind == files.Dir {
		if task.whole {
			_, err := task.place().Stat(p.ctx, task.source().Path)
			if files.CodeOf(err) != files.NotFound {
				return false, err
			}
			task.renamed = true
		}
		return true, nil
	}
	if e.Kind == files.Link && e.Target != task.entry.Target || e.Kind == files.File && !sameEntry(e, task.entry) {
		return false, nil
	}
	if p.spec.Kind == api.Move {
		err := p.unchanged(task)
		if files.CodeOf(err) == files.NotFound && task.location().direct {
			task.renamed = true
		} else if err != nil {
			return false, err
		}
	}
	task.existing = &d
	task.resumed = true
	p.control.Advance(task.entry.Name, 0, task.size())
	return true, nil
}
