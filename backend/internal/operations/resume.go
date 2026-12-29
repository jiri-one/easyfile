package operations

import (
	"bytes"
	"io"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

// Disks round times down: NTFS to 100 ns, UDF to 1 µs, exFAT to 10 ms, servers and old ext to 1 s and FAT to 2 s.
// FAT and exFAT begin in 1980, FAT in local time.
func sameTime(source, target int64) bool {
	first := time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
	if source < target && time.Unix(0, target).Sub(first).Abs() <= 14*time.Hour {
		return true
	}
	stamp := time.Unix(0, source)
	for _, unit := range []time.Duration{1, 100, time.Microsecond, 10 * time.Millisecond, time.Second, 2 * time.Second} {
		if stamp.Truncate(unit).UnixNano() == target {
			return true
		}
	}
	return false
}

func alike(source, target files.Entry) bool {
	return source.Kind == target.Kind && source.Size == target.Size && sameTime(source.Modified, target.Modified)
}

func (p *plan) matches(task *item, dest files.Entry) (bool, error) {
	source := task.entry
	if source.Kind != dest.Kind || source.Kind == files.File && (dest.Size < 0 || source.Size < dest.Size) {
		return false, nil
	}
	if p.spec.Kind == api.Move && task.versions == nil {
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
	_, durable := p.dest.(files.Syncer)
	repairable := durable && (!p.options.Confirmed.Complete || task.failed)
	dated := source.Modified == dest.Modified
	if p.spec.Kind == api.Copy || !durable || p.spec.Dest.FS == api.PeerFS {
		// A move deletes the originals, so where it can it reads both files instead.
		dated = sameTime(source.Modified, dest.Modified)
	}
	if source.Size == dest.Size && (source.Size == 0 || dated) {
		return true, nil
	}
	if source.Size != dest.Size && !repairable {
		return false, nil
	}
	if dest.Size == 0 {
		task.damaged = true
		return true, nil
	}
	if p.spec.Dest.FS == api.PeerFS {
		return false, nil
	}
	if p.compare == nil {
		p.compare = make([]byte, 256<<10)
	}
	return p.compareOutput(task, dest, repairable, p.compare)
}

func (p *plan) compareOutput(task *item, dest files.Entry, repairable bool, buf []byte) (bool, error) {
	source := task.entry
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
	a, b := buf[:len(buf)/2], buf[len(buf)/2:]
	damaged := dest.Size != source.Size
	for remaining := dest.Size; remaining > 0; {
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
			if !repairable {
				return false, nil
			}
			for i, x := range b[:n] {
				if x != 0 && x != a[i] {
					return false, nil
				}
			}
			damaged = true
		}
		remaining -= n
	}
	task.damaged = damaged
	return true, nil
}

// Even an exact match in the page cache can hide a failed disk write.
func (p *plan) reclaim(t *item) error {
	d := t.existing
	if d.ETag == "" {
		return changed(t.target())
	}
	if !t.damaged {
		same, err := p.compareOutput(t, d.Entry, true, make([]byte, 256<<10))
		if err != nil {
			return err
		}
		if !same {
			return &files.Error{Code: files.Exists, Path: t.target()}
		}
	}
	if err := p.unchanged(t); err != nil {
		return err
	}
	var tag string
	opts := files.PutOptions{Replace: true, StoredETag: &tag, Stage: p.stage(t.target())}
	if err := p.dest.Put(p.writeContext(t), t.target(), bytes.NewReader(nil), opts); err != nil {
		return err
	}
	if tag == "" {
		return changed(t.target())
	}
	d.Entry.Size, d.ETag = 0, tag
	return nil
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
	if task.existing != nil && (task.entry.Kind == files.Dir || d.MatchesIdentity(task.existing.Identity())) {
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
	if e.Kind == files.Link && e.Target != task.entry.Target || e.Kind == files.File && !alike(task.entry, e) {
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
	if p.syncEach {
		// With no open disk a lost reply gives no proof of the file sync.
		task.repair = !task.replace
		task.existing, task.replace = &d, true
		return false, nil
	}
	task.existing = &d
	task.resumed = true
	p.control.Count(task.entry.Name, 0, task.size())
	return true, nil
}
