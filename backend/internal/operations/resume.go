package operations

import (
	"bytes"
	"io"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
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
	if source.Size == 0 {
		return true, nil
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
