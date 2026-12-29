package jobs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

const pageSize = 4096

type failureLog struct {
	Run        int64
	Pages      int
	Incomplete bool
}

func (m *Manager) failurePath(id string, run int64, page int) string {
	return filepath.Join(m.dir, fmt.Sprintf("%s.%d.%d.failures", id, run, page))
}

func (t *task) failed(f operations.Failure) {
	if t.Overflow.Incomplete {
		return
	}
	if len(t.Failed) >= pageSize {
		t.Overflow.Run = t.Job.Started
		name := t.manager.failurePath(t.Job.ID, t.Overflow.Run, t.Overflow.Pages)
		if err := config.Save(name, t.Failed); err != nil {
			t.Overflow.Incomplete = true
			return
		}
		t.Overflow.Pages++
		clear(t.Failed)
		t.Failed = t.Failed[:0]
	}
	t.Failed = append(t.Failed, f)
}

func (m *Manager) retrySet(input record) (operations.RetrySet, error) {
	var selection operations.RetrySet
	if len(input.Retry) == 0 && input.RetryLog.Pages == 0 {
		return nil, nil
	}
	selection = make(operations.RetrySet, len(input.Retry))
	for _, f := range input.Retry {
		selection.Add(f)
	}
	for i := range input.RetryLog.Pages {
		data, err := os.ReadFile(m.failurePath(input.Job.ID, input.RetryLog.Run, i))
		if err != nil {
			return nil, err
		}
		var page []operations.Failure
		if json.Unmarshal(data, &page) != nil || len(page) != pageSize {
			return nil, invalid
		}
		for _, f := range page {
			selection.Add(f)
		}
	}
	return selection, nil
}

func (m *Manager) discardFailures(id string, log failureLog) {
	for i := range log.Pages {
		os.Remove(m.failurePath(id, log.Run, i))
	}
}
