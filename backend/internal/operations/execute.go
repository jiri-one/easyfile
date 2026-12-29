package operations

import (
	"context"
	"errors"
	"path"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func (p *plan) execute(cancel context.CancelCauseFunc) error {
	pending := make(chan *item, p.workers)
	var workers sync.WaitGroup
	for range min(p.workers, len(p.items)) {
		workers.Go(func() {
			for task := range pending {
				if p.ctx.Err() != nil {
					return
				}
				err := retry(p.control, func() error { return p.file(task) })
				if err != nil {
					if files.CodeOf(err) == files.NoSpace || p.lostAccess(err) {
						cancel(err)
						return
					}
					if p.ctx.Err() == nil {
						p.control.Problem(task.source, err)
					}
					continue
				}
				task.complete = true
				var removed int64
				if p.dest == nil {
					removed = task.size()
				}
				p.control.Advance(task.source.Path, 1, removed)
			}
		})
	}
	p.schedule(pending, cancel)
	close(pending)
	workers.Wait()
	if err := context.Cause(p.ctx); err != nil {
		return err
	}
	return p.finishDirectories()
}

func (p *plan) lostAccess(err error) bool {
	if p.dest == nil || files.CodeOf(err) != files.Denied {
		return false
	}
	_, err = p.dest.Stat(p.ctx, p.spec.Dest.Path)
	return files.CodeOf(err) == files.Denied
}

func (p *plan) schedule(pending chan<- *item, cancel context.CancelCauseFunc) {
	for i := 0; i < len(p.items); i++ {
		if err := p.control.Check(); err != nil {
			cancel(err)
			return
		}
		current := p.items[i]
		if current.skip || current.parent != nil && current.parent.skip {
			current.skip = true
			p.control.Advance(current.source.Path, 1, current.size())
			continue
		}
		if current.resumed {
			current.complete = true
			p.control.Advance(current.source.Path, 1, current.size())
			continue
		}
		if current.entry.Kind != files.Dir || p.spec.Kind == api.Trash {
			select {
			case pending <- current:
			case <-p.ctx.Done():
				return
			}
			continue
		}
		if p.dest == nil {
			continue
		}
		err := retry(p.control, func() error { return p.directory(current) })
		if err != nil {
			if files.CodeOf(err) == files.NoSpace || p.lostAccess(err) {
				cancel(err)
				return
			}
			p.control.Problem(current.source, err)
			current.skip = true
			continue
		}
		if current.renamed {
			for _, task := range p.items[i:current.end] {
				task.complete = true
				task.renamed = true
				p.control.Advance(task.source.Path, 1, task.size())
			}
			i = current.end - 1
		}
	}
}

func (p *plan) directory(task *item) error {
	if task.existing != nil {
		info, err := p.dest.Stat(p.ctx, task.target)
		if err != nil {
			return err
		}
		if info.Entry.Kind != files.Dir || info.Inode != task.existing.Inode {
			return changed(task.target)
		}
		return nil
	}
	if !task.incomplete && len(p.options.Retry) == 0 {
		if moved, err := p.rename(task); moved || err != nil {
			return err
		}
	}
	return p.dest.Mkdir(p.ctx, task.target)
}

func (p *plan) rename(task *item) (bool, error) {
	if p.spec.Kind != api.Move || !sameFS(task.source, *p.spec.Dest) {
		return false, nil
	}
	err := task.place.Rename(p.writeContext(task), task.source.Path, task.target, task.replace)
	if errors.Is(err, syscall.EXDEV) || files.CodeOf(err) == files.Unsupported {
		return false, nil
	}
	task.renamed = err == nil
	return task.renamed, err
}

func (p *plan) file(task *item) error {
	switch p.spec.Kind {
	case api.Trash:
		bin, ok := task.place.(TrashFS)
		if !ok {
			return &files.Error{Code: files.NoTrash, Path: task.source.Path}
		}
		id, err := bin.Trash(p.ctx, task.source.Path)
		task.trashID = id
		return err
	case api.Delete:
		if err := p.unchanged(task); err != nil {
			return err
		}
		return task.place.Remove(p.ctx, task.source.Path)
	}
	if err := p.checkTarget(task); err != nil {
		return err
	}
	if p.spec.Kind == api.Move {
		if err := p.unchanged(task); err != nil {
			return err
		}
		if moved, err := p.rename(task); moved || err != nil {
			if moved {
				p.control.Advance(task.source.Path, 0, task.size())
			}
			return err
		}
	}
	if task.entry.Kind == files.Link {
		return p.copyLink(task)
	}
	return p.copyFile(task)
}

func changed(name string) error {
	return &files.Error{Code: files.Invalid, Path: name, Err: errors.New("file changed after scan")}
}

func (p *plan) unchanged(task *item) error {
	info, err := task.place.Stat(p.ctx, task.source.Path)
	if err != nil {
		return err
	}
	if !sameEntry(info.Entry, task.entry) {
		return changed(task.source.Path)
	}
	return nil
}

func (p *plan) finishDirectories() error {
	for i := len(p.items) - 1; i >= 0; i-- {
		task := p.items[i]
		if task.renamed || p.spec.Kind == api.Trash {
			continue
		}
		if task.skip || task.entry.Kind != files.Dir && !task.complete {
			if task.parent != nil {
				task.parent.incomplete = true
			}
			continue
		}
		if task.entry.Kind == files.Dir {
			err := retry(p.control, func() error { return p.finishDir(task) })
			if err != nil {
				task.incomplete = true
				p.control.Problem(task.source, err)
			}
			task.complete = !task.incomplete
			p.control.Advance(task.source.Path, 1, 0)
		}
		if task.incomplete && task.parent != nil {
			task.parent.incomplete = true
		}
	}
	if err := p.flush(); err != nil {
		return err
	}
	if p.spec.Kind != api.Move && p.spec.Kind != api.Delete {
		return nil
	}
	for i := len(p.items) - 1; i >= 0; i-- {
		task := p.items[i]
		if task.renamed || !task.complete || task.incomplete || task.skip {
			continue
		}
		if task.entry.Kind != files.Dir && p.spec.Kind == api.Delete {
			continue
		}
		err := retry(p.control, func() error {
			if task.entry.Kind != files.Dir {
				if err := p.unchanged(task); err != nil {
					return err
				}
			}
			if task.resumed {
				if err := p.checkTarget(task); err != nil {
					return err
				}
			}
			return task.place.Remove(p.ctx, task.source.Path)
		})
		if err != nil {
			p.control.Problem(task.source, err)
			task.complete = false
			if task.parent != nil {
				task.parent.incomplete = true
			}
		}
	}
	return p.ctx.Err()
}

func (p *plan) finishDir(task *item) error {
	if p.dest == nil || task.existing != nil && !p.options.Resume {
		return nil
	}
	_, srcLocal := task.place.(*local.FS)
	_, dstLocal := p.dest.(*local.FS)
	if srcLocal && dstLocal {
		return local.CopyDirMetadata(task.source.Path, task.target, task.entry)
	}
	attrs := files.Attributes{Mode: &task.entry.Mode, Modified: &task.entry.Modified}
	err := p.dest.SetAttributes(p.ctx, task.target, attrs)
	if files.CodeOf(err) == files.Unsupported {
		return nil
	}
	return local.MetadataError(err)
}

func (p *plan) undo() Undo {
	if p.spec.Kind == api.Delete {
		return Undo{}
	}
	result := Undo{Kind: string(p.spec.Kind)}
	for i := 0; i < len(p.items); i++ {
		task := p.items[i]
		if task.replace && p.spec.Kind == api.Copy {
			return Undo{}
		}
		if task.skip || !task.complete || task.incomplete {
			continue
		}
		if task.entry.Kind == files.Dir && task.existing != nil {
			if p.spec.Kind == api.Move {
				mode := task.entry.Mode
				result.Steps = append(result.Steps, Step{Location: task.source, DirectoryMode: &mode})
			}
			continue
		}
		step := Step{Original: task.source, Location: task.source, TrashID: task.trashID}
		if p.dest != nil {
			step.Location = *p.spec.Dest
			step.Location.Path = path.Clean(task.target)
			info, err := p.dest.Stat(p.ctx, step.Location.Path)
			if err != nil {
				continue
			}
			step.Identity = info.Identity()
		}
		result.Steps = append(result.Steps, step)
		i = task.end - 1
	}
	return result
}

func (p *plan) writeContext(task *item) context.Context {
	if task.replace {
		return files.WithReplacement(p.ctx, task.existing.ETag)
	}
	return p.ctx
}

func (p *plan) checkTarget(task *item) error {
	if task.replace || task.resumed {
		info, err := p.dest.Stat(p.ctx, task.target)
		if err != nil {
			return err
		}
		if info.Identity() != task.existing.Identity() {
			return changed(task.target)
		}
	}
	return nil
}

func (p *plan) flush() error {
	disk, ok := p.dest.(files.Syncer)
	if !ok {
		return nil
	}
	required := false
	for _, task := range p.items {
		if !task.skip && (task.replace || p.spec.Kind == api.Move && !task.renamed) {
			required = true
			break
		}
	}
	if !required {
		return nil
	}
	return retry(p.control, func() error { return disk.Sync(p.ctx, p.spec.Dest.Path) })
}
