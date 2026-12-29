package operations

import (
	"context"
	"errors"
	"path"
	"strings"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func (p *plan) execute(cancel context.CancelCauseFunc) error {
	if err := p.work(cancel, p.file, func(pending chan<- *item) { p.schedule(pending, cancel) }); err != nil {
		return err
	}
	p.finishDirectories()
	if err := p.flush(); err != nil {
		return err
	}
	if p.spec.Kind == api.Move {
		if err := p.work(cancel, p.remove, p.originals); err != nil {
			return err
		}
	}
	if p.spec.Kind == api.Move || p.spec.Kind == api.Delete {
		p.removeDirectories()
	}
	return p.ctx.Err()
}

func (p *plan) work(cancel context.CancelCauseFunc, do func(*item) error, queue func(chan<- *item)) error {
	pending := make(chan *item, p.workers)
	large := make(chan struct{}, 8)
	var workers sync.WaitGroup
	for range p.workers {
		workers.Go(func() {
			for task := range pending {
				if p.ctx.Err() != nil {
					return
				}
				if task.size() >= 64<<10 {
					select {
					case large <- struct{}{}:
					case <-p.ctx.Done():
						return
					}
				}
				err := do(task)
				if task.size() >= 64<<10 {
					<-large
				}
				task.complete = err == nil
				if err == nil {
					p.control.Stored()
				} else {
					if files.CodeOf(err) == files.NoSpace || p.lostAccess(err) {
						cancel(err)
						return
					}
					if p.ctx.Err() == nil {
						p.problem(task, err, false)
					}
				}
			}
		})
	}
	queue(pending)
	close(pending)
	workers.Wait()
	return context.Cause(p.ctx)
}

func (p *plan) lostAccess(err error) bool {
	if p.dest == nil || files.CodeOf(err) != files.Denied {
		return false
	}
	_, err = p.dest.Stat(p.ctx, p.spec.Dest.Path)
	return files.CodeOf(err) == files.Denied
}

func (p *plan) checkTree(task *item) error {
	if task.parent != nil || task.entry.Kind != files.Dir || p.spec.Kind != api.Move && p.spec.Kind != api.Delete {
		return nil
	}
	return retry(p.control, func() error {
		info, err := task.place().Stat(p.ctx, task.source().Path)
		if err != nil {
			return err
		}
		if info.Mounted != "" {
			return &files.Error{Code: files.Mounted, Path: info.Mounted}
		}
		if info.Entry.Kind != files.Dir || info.Inode != task.paths.inode {
			return changed(task.source().Path)
		}
		return nil
	})
}

func (p *plan) schedule(pending chan<- *item, cancel context.CancelCauseFunc) {
	for i := 0; i < len(p.items); i++ {
		if err := p.control.Check(); err != nil {
			cancel(err)
			return
		}
		current := p.items[i]
		if !current.skip {
			if err := p.checkTree(current); err != nil {
				p.problem(current, err, true)
				current.skip = true
			}
		}
		if current.skip || current.parent != nil && current.parent.skip {
			current.skip = true
			p.control.Advance(current.entry.Name, 1, current.size())
			continue
		}
		if current.resumed {
			current.complete = true
			p.control.Advance(current.entry.Name, 1, current.size())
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
		err := p.write(current, p.directory)
		if err != nil {
			if files.CodeOf(err) == files.NoSpace || p.lostAccess(err) {
				cancel(err)
				return
			}
			p.problem(current, err, true)
			current.skip = true
			continue
		}
		if current.renamed || current.existing == nil {
			p.control.Stored()
		}
		if current.renamed {
			current.complete = true
			p.control.Advance(current.entry.Name, 1, 0)
		}
	}
}

func (p *plan) directory(task *item) error {
	if task.existing != nil {
		info, err := p.dest.Stat(p.ctx, task.target())
		if err != nil {
			return err
		}
		if info.Entry.Kind != files.Dir || info.Inode != task.existing.Inode {
			return changed(task.target())
		}
		return nil
	}
	if task.whole {
		if moved, err := p.rename(task); moved || err != nil {
			return err
		}
		if err := p.expand(task); err != nil {
			return err
		}
	}
	return p.dest.Mkdir(p.ctx, task.target(), task.entry.Mode|0700)
}

func (p *plan) rename(task *item) (bool, error) {
	if !task.location().direct {
		return false, nil
	}
	err := task.place().Rename(p.writeContext(task), task.source().Path, task.target(), task.replace)
	if errors.Is(err, syscall.EXDEV) || files.CodeOf(err) == files.Unsupported {
		return false, nil
	}
	// SFTP and FTP can hide EXDEV behind a general failure or a missing file.
	if _, localDisk := task.place().(*local.FS); !localDisk && err != nil && (files.CodeOf(err) == files.Internal || files.CodeOf(err) == files.NotFound) {
		if check := p.unchanged(task); check != nil {
			return false, check
		}
		return false, nil
	}
	task.renamed = err == nil
	return task.renamed, err
}

func (p *plan) file(task *item) error {
	if err := p.write(task, p.apply); err != nil {
		if p.dest != nil && task.entry.Kind == files.File && task.size() >= 1<<20 && errors.Is(context.Cause(p.ctx), context.Canceled) {
			p.dropPart(task)
		}
		return err
	}
	if p.spec.Kind == api.Delete {
		task.versions = nil
	}
	var removed int64
	if p.dest == nil {
		removed = task.size()
	}
	p.control.Advance(task.entry.Name, 1, removed)
	return nil
}

func (p *plan) apply(task *item) error {
	switch p.spec.Kind {
	case api.Trash:
		bin, ok := task.place().(TrashFS)
		if !ok {
			return &files.Error{Code: files.NoTrash, Path: task.source().Path}
		}
		id, err := bin.Trash(p.ctx, task.source().Path)
		task.paths.trashID = id
		return err
	case api.Delete:
		if err := p.unchanged(task); err != nil {
			return err
		}
		return task.place().Remove(p.ctx, task.source().Path)
	}
	// A peer checks the replacement tag under the final rename lock.
	_, peer := p.dest.(*remote.Client)
	if !peer || !task.replace || task.entry.Kind != files.File || files.Replacement(p.writeContext(task), true) == "*" {
		if err := p.checkTarget(task); err != nil {
			return err
		}
	}
	if p.spec.Kind == api.Move {
		if err := p.unchanged(task); err != nil {
			return err
		}
		if moved, err := p.rename(task); moved || err != nil {
			if moved {
				p.control.Advance(task.entry.Name, 0, task.size())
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
	info, err := task.place().Stat(p.ctx, task.source().Path)
	if err != nil {
		return err
	}
	if !sameEntry(info.Entry, task.entry) {
		return changed(task.source().Path)
	}
	if p.spec.Kind == api.Move || p.spec.Kind == api.Delete {
		v := task.stamps()
		if v.source != "" && v.source != info.Identity() && !(strings.HasSuffix(v.source, "-") && strings.HasPrefix(info.ETag, v.source)) {
			return changed(task.source().Path)
		}
		v.source = info.Identity()
	}
	return nil
}

func (p *plan) finishDirectories() {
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
				p.problem(task, err, false)
			}
			task.complete = !task.incomplete
			p.control.Advance(task.entry.Name, 1, 0)
		}
		if task.incomplete && task.parent != nil {
			task.parent.incomplete = true
		}
	}
}

func (p *plan) originals(pending chan<- *item) {
	for _, task := range p.items {
		if task.renamed {
			continue
		}
		if task.parent != nil && task.parent.skip {
			task.skip = true
			task.complete = false
		}
		if !task.skip {
			if err := p.checkTree(task); err != nil {
				p.problem(task, err, false)
				task.skip = true
				task.complete = false
			}
		}
		if task.entry.Kind == files.Dir || !task.complete {
			continue
		}
		select {
		case pending <- task:
		case <-p.ctx.Done():
			return
		}
	}
}

func (p *plan) remove(task *item) error {
	return retry(p.control, func() error { return p.removeOriginal(task) })
}

func (p *plan) removeOriginal(task *item) error {
	if p.dest != nil {
		info, err := p.dest.Stat(p.ctx, task.target())
		if err != nil {
			return err
		}
		e := info.Entry
		if e.Kind != task.entry.Kind || e.Kind == files.File && e.Size != task.size() ||
			e.Kind == files.Link && e.Target != task.entry.Target ||
			task.resumed && info.Identity() != task.existing.Identity() ||
			task.versions != nil && task.versions.output != "" && task.versions.output != info.ETag {
			return changed(task.target())
		}
	}
	if task.entry.Kind != files.Dir {
		if err := p.unchanged(task); err != nil {
			return err
		}
	}
	return task.place().Remove(p.ctx, task.source().Path)
}

func (p *plan) removeDirectories() {
	for i := len(p.items) - 1; i >= 0; i-- {
		task := p.items[i]
		if task.renamed {
			continue
		}
		if task.entry.Kind == files.Dir && task.complete && !task.incomplete {
			err := p.remove(task)
			if err != nil {
				p.problem(task, err, false)
				task.complete = false
			}
		}
		if (!task.complete || task.incomplete) && task.parent != nil {
			task.parent.incomplete = true
		}
	}
}

func (p *plan) finishDir(task *item) error {
	_, merged := p.options.Folders[task.target()]
	if p.dest == nil || task.existing != nil && (!p.options.Resume || merged) || task.entry.Mode == 0 && task.entry.Modified == 0 {
		return nil
	}
	_, srcLocal := task.place().(*local.FS)
	_, dstLocal := p.dest.(*local.FS)
	if srcLocal && dstLocal {
		return local.CopyDirMetadata(task.source().Path, task.target(), task.entry)
	}
	attrs := files.Attributes{Mode: &task.entry.Mode, Modified: &task.entry.Modified}
	err := p.dest.SetAttributes(p.ctx, task.target(), attrs)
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
	for _, task := range p.items {
		if task.parent != nil && task.parent.covered {
			task.covered = true
			continue
		}
		if task.replace && p.spec.Kind == api.Copy {
			return Undo{}
		}
		if task.skip || !task.complete || task.incomplete {
			continue
		}
		if task.entry.Kind == files.Dir && task.existing != nil {
			if p.spec.Kind == api.Move {
				mode := task.entry.Mode
				result.Steps = append(result.Steps, Step{Location: task.source(), DirectoryMode: &mode})
			}
			continue
		}
		step := Step{Original: task.source(), Location: task.source(), TrashID: task.location().trashID}
		if p.dest != nil {
			step.Location = *p.spec.Dest
			step.Location.Path = path.Clean(task.target())
			if task.versions != nil {
				step.Identity = task.versions.output
			}
		}
		result.Steps = append(result.Steps, step)
		task.covered = true
	}
	if p.dest != nil {
		result.Steps = p.verifyUndo(result.Steps)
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
		info, err := p.dest.Stat(p.ctx, task.target())
		if err != nil {
			return err
		}
		if info.Identity() != task.existing.Identity() {
			return &files.Error{Code: files.Exists, Path: task.target()}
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
	if len(p.disks) == 0 {
		p.disks = map[uint64]string{0: p.spec.Dest.Path}
	}
	for _, folder := range p.disks {
		if err := retry(p.control, func() error { return disk.Sync(p.ctx, folder) }); err != nil {
			return err
		}
	}
	return nil
}
