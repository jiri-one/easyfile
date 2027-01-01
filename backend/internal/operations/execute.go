package operations

import (
	"context"
	"errors"
	"path"
	"slices"
	"sync"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func (p *plan) execute(cancel context.CancelCauseFunc) error {
	defer p.closeDisks()
	if err := p.openDisks(); err != nil {
		return err
	}
	levels, err := p.prepareDirectories(cancel)
	if err != nil {
		return err
	}
	stop := p.watch(cancel)
	defer stop()
	if err := p.work(cancel, false); err != nil {
		return err
	}
	p.bottomUp(levels, false)
	if err := context.Cause(p.ctx); err != nil {
		return err
	}
	if err := p.finishWrites(stop); err != nil {
		return err
	}
	if p.spec.Kind == api.Move {
		if err := p.work(cancel, true); err != nil {
			return err
		}
	}
	if p.spec.Kind == api.Move || p.spec.Kind == api.Delete {
		p.bottomUp(levels, true)
	}
	return context.Cause(p.ctx)
}

func (p *plan) work(cancel context.CancelCauseFunc, remove bool) error {
	pending := make(chan []*item, p.workers)
	large := make(chan struct{}, 8)
	var workers sync.WaitGroup
	for range p.workers {
		workers.Go(func() {
			for group := range pending {
				if p.ctx.Err() != nil {
					return
				}
				var results []remote.BatchResult
				if len(group) > 1 {
					results = p.copySmall(group)
				}
				for i, t := range group {
					if p.ctx.Err() != nil {
						return
					}
					var err error
					switch {
					case remove:
						err = p.remove(t)
					case results != nil:
						err = p.file(t, &results[i])
					case !t.large():
						err = p.file(t, nil)
					default:
						select {
						case large <- struct{}{}:
						case <-p.ctx.Done():
							return
						}
						err = p.file(t, nil)
						<-large
					}
					t.complete = err == nil
					if err != nil {
						if errors.Is(err, files.ErrDiskChanged) || files.CodeOf(err) == files.NoSpace || p.lostAccess(err) {
							cancel(err)
							return
						}
						if p.ctx.Err() == nil {
							p.problem(t, err, false)
						}
					}
					if !remove {
						p.recordWrite(t, err)
					}
				}
			}
		})
	}
	if remove {
		p.originals(pending)
	} else {
		p.schedule(pending, cancel)
	}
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

type directories [][]*item

func (levels *directories) add(items []*item) {
	for _, t := range items {
		if t.entry.Kind != files.Dir {
			continue
		}
		if t.parent != nil {
			t.paths.level = t.parent.paths.level + 1
		}
		level := int(t.paths.level)
		if level == len(*levels) {
			*levels = append(*levels, nil)
		}
		(*levels)[level] = append((*levels)[level], t)
	}
}

func (p *plan) prepareDirectories(cancel context.CancelCauseFunc) (directories, error) {
	if p.wholeRemoval() {
		return nil, nil
	}
	original := p.items
	expanded := make(map[*item][]*item)
	var levels directories
	levels.add(original)
	for i := 0; i < len(levels); i++ {
		var create, check []*item
		for _, t := range levels[i] {
			if err := p.control.Check(); err != nil {
				return nil, err
			}
			if !t.skip {
				if err := p.checkTree(t); err != nil {
					p.problem(t, err, true)
					t.skip = true
				}
			}
			switch {
			case t.skip || t.parent != nil && t.parent.skip:
				t.skip = true
			case p.dest == nil:
			case t.whole:
				// A cross-device rename can add new descendants to the plan.
				count := len(p.items)
				p.prepare(t, cancel, nil)
				if count < len(p.items) {
					expanded[t] = p.items[count:]
					levels.add(expanded[t])
				}
			case t.existing != nil:
				check = append(check, t)
			default:
				create = append(create, t)
			}
		}
		_, batch := p.dest.(files.BatchStatter)
		_, disk := p.dest.(*local.FS)
		if (batch || disk) && len(check) > 0 {
			for group := range slices.Chunk(check, files.MaxStats) {
				if err := p.checkFolders(group, cancel); err != nil {
					return nil, err
				}
			}
		} else {
			create = append(create, check...)
		}
		p.folders(create, "mkdir", func(t *item, result *remote.BatchResult) {
			p.prepare(t, cancel, result)
		})
		if err := context.Cause(p.ctx); err != nil {
			return nil, err
		}
	}
	if len(expanded) != 0 {
		// Checkpoints must use the same depth-first order as the next scan.
		ordered := make([]*item, 0, len(p.items))
		for _, t := range original {
			ordered = append(ordered, t)
			ordered = append(ordered, expanded[t]...)
		}
		p.items = ordered
	}
	return levels, nil
}

func (p *plan) checkFolders(group []*item, cancel context.CancelCauseFunc) error {
	paths := make([]string, len(group))
	for i, t := range group {
		paths[i] = t.target()
	}
	var found []files.StatResult
	err := retry(p.control, func() error {
		var err error
		found, err = p.stats(p.dest, paths)
		return err
	})
	if err != nil {
		return err
	}
	for i, t := range group {
		r := found[i]
		if r.Err != nil {
			p.prepare(t, cancel, nil)
			continue
		}
		if !sameFolder(t, r.Details) {
			p.problem(t, changed(t.target()), true)
			t.skip = true
		}
	}
	return nil
}

func (p *plan) prepare(t *item, cancel context.CancelCauseFunc, result *remote.BatchResult) {
	if p.ctx.Err() != nil {
		return
	}
	if err := p.write(t, p.directory, result); err != nil {
		if p.spec.Kind == api.Sync && files.CodeOf(err) == files.Exists {
			info, e := p.dest.Stat(p.ctx, t.target())
			if e == nil && info.Entry.Kind == files.Dir {
				t.existing = &info
				return
			}
		}
		if files.CodeOf(err) == files.NoSpace || p.lostAccess(err) {
			cancel(err)
			return
		}
		if p.ctx.Err() == nil {
			p.problem(t, err, true)
		}
		t.skip = true
		return
	}
	if t.renamed {
		t.complete = true
	}
}

func (p *plan) schedule(pending chan<- []*item, cancel context.CancelCauseFunc) {
	send := func(group []*item) bool {
		if len(group) == 0 {
			return true
		}
		select {
		case pending <- group:
			return true
		case <-p.ctx.Done():
			return false
		}
	}
	var small []*item
	var peer *remote.Client
	for i, current := range p.items {
		if err := p.control.Check(); err != nil {
			cancel(err)
			return
		}
		if current.skip || current.parent != nil && current.parent.skip {
			current.skip = true
			p.recordWrite(current, nil)
			p.control.Count(current.entry.Name, 1, current.size())
			continue
		}
		if current.resumed || current.renamed {
			current.complete = true
			p.recordWrite(current, nil)
			p.control.Count(current.entry.Name, 1, current.size())
			continue
		}
		if current.entry.Kind == files.Dir && !p.wholeRemoval() {
			continue
		}
		next := p.smallPeer(current)
		if next != peer || len(small) == remote.BatchSize {
			if !send(small) {
				return
			}
			small = nil
			peer = next
		}
		if next != nil {
			small = append(small, current)
		} else if !send(p.items[i : i+1]) {
			return
		}
	}
	send(small)
}

func sameFolder(t *item, now files.Details) bool {
	return now.Entry.Kind == files.Dir && now.Device == t.existing.Device && now.Inode == t.existing.Inode
}

func (p *plan) directory(task *item) error {
	if task.existing != nil {
		info, err := p.dest.Stat(p.ctx, task.target())
		if err != nil {
			return err
		}
		if !sameFolder(task, info) {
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
	err := task.place().Rename(identified(p.writeContext(task), task), task.source().Path, task.target(), task.replace)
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

func (p *plan) file(task *item, result *remote.BatchResult) error {
	if err := p.write(task, p.apply, result); err != nil {
		code := files.CodeOf(err)
		if task.replace && p.spec.Kind == api.Sync && code == files.Exists {
			err = changed(task.target())
		}
		if p.spec.Base != nil && p.dest == nil && (code == files.NotFound || code == files.NotEmpty) {
			err = changed(task.source().Path)
		}
		if p.dest != nil && task.entry.Kind == files.File && task.size() >= 1<<20 {
			cancelled := errors.Is(context.Cause(p.ctx), context.Canceled)
			if cancelled || !p.interruptsResume(err) && !errors.Is(err, files.ErrDiskChanged) {
				p.dropPart(task)
			}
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
	p.control.Count(task.entry.Name, 1, removed)
	return nil
}

func (p *plan) apply(task *item) error {
	if p.spec.Kind == api.Delete || p.spec.Kind == api.Trash && p.spec.Base != nil {
		if err := p.checkRemoval(task); err != nil {
			return err
		}
	}
	switch p.spec.Kind {
	case api.Trash:
		bin, ok := task.place().(TrashFS)
		if !ok {
			return &files.Error{Code: files.NoTrash, Path: task.source().Path}
		}
		id, err := bin.Trash(files.WithIdentity(p.ctx, p.spec.Identity), task.source().Path)
		task.paths.trashID = id
		return err
	case api.Delete:
		return task.place().Remove(identified(p.ctx, task), task.source().Path)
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
				p.control.Count(task.entry.Name, 0, task.size())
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
	return &files.Error{Code: files.Changed, Path: name, Err: errors.New("file changed after scan")}
}

func (p *plan) unchanged(task *item) error {
	info, err := task.place().Stat(p.ctx, task.source().Path)
	if err != nil {
		return err
	}
	return task.rememberSource(info)
}

func (task *item) rememberSource(info files.Details) error {
	if !sameEntry(info.Entry, task.entry) {
		return changed(task.source().Path)
	}
	v := task.stamps()
	if v.source != "" && !info.MatchesIdentity(v.source) {
		return changed(task.source().Path)
	}
	v.source = info.Identity()
	return nil
}

func (p *plan) bottomUp(levels directories, remove bool) {
	if len(levels) == 0 {
		return
	}
	for _, t := range p.items {
		if t.entry.Kind != files.Dir && !t.complete && t.parent != nil {
			t.parent.incomplete = true
		}
	}
	for _, level := range slices.Backward(levels) {
		if p.ctx.Err() != nil {
			return
		}
		if remove {
			p.parallel(len(level), func(i int) {
				t := level[i]
				if !t.skip && !t.renamed && p.ctx.Err() == nil {
					p.removeDirectory(t)
				}
			})
		} else {
			var set []*item
			for _, t := range level {
				if t.skip || t.renamed {
					continue
				}
				if p.needsMetadata(t) {
					set = append(set, t)
				} else {
					p.finishedDirectory(t, nil)
				}
			}
			p.folders(set, "attributes", p.finishDirectory)
		}
		// Siblings must not update their shared parent concurrently.
		for _, t := range level {
			if (!t.complete || t.incomplete) && t.parent != nil {
				t.parent.incomplete = true
			}
		}
	}
}

func (p *plan) finishDirectory(t *item, result *remote.BatchResult) {
	err := retry(p.control, func() error {
		if result != nil && !result.Interrupted() {
			return metadataError(result.Err())
		}
		return p.finishDir(t)
	})
	p.finishedDirectory(t, err)
}

func (p *plan) finishedDirectory(t *item, err error) {
	if err != nil {
		t.incomplete = true
		p.problem(t, err, false)
	}
	t.complete = !t.incomplete
	p.control.Count(t.entry.Name, 1, 0)
}

func (p *plan) originals(pending chan<- []*item) {
	for i, task := range p.items {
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
		case pending <- p.items[i : i+1]:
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
			task.resumed && !info.MatchesIdentity(task.existing.Identity()) ||
			task.versions != nil && task.versions.output != "" && task.versions.output != info.ETag {
			return changed(task.target())
		}
	}
	// A previous runner's removal can arrive after this runner's scan.
	if task.entry.Kind != files.Dir {
		if err := p.unchanged(task); err != nil {
			if files.CodeOf(err) == files.NotFound {
				return nil
			}
			return err
		}
	}
	err := task.place().Remove(identified(p.ctx, task), task.source().Path)
	if err == nil && p.options.Removed != nil {
		p.options.Removed()
	}
	if files.CodeOf(err) == files.NotFound {
		return nil
	}
	return err
}

// A request to another machine can be held up until something newer has the name.
func identified(ctx context.Context, task *item) context.Context {
	if _, peer := task.place().(*remote.Client); !peer {
		return ctx
	}
	if task.entry.Kind == files.Dir {
		return files.WithIdentity(ctx, files.AnyDir)
	}
	return files.WithIdentity(ctx, task.stamps().source)
}

func (p *plan) removeDirectory(t *item) {
	if t.complete && !t.incomplete {
		if err := p.remove(t); err != nil {
			p.problem(t, err, false)
			t.complete = false
		}
	}
}

func (p *plan) needsMetadata(task *item) bool {
	_, merged := p.options.Folders[task.target()]
	return p.dest != nil && (task.existing == nil || p.options.Resume && !merged) &&
		(task.entry.Mode != 0 || task.entry.Modified != 0)
}

func (p *plan) finishDir(task *item) error {
	_, srcLocal := task.place().(*local.FS)
	_, dstLocal := p.dest.(*local.FS)
	if srcLocal && dstLocal {
		return local.CopyDirMetadata(task.source().Path, task.target(), task.entry)
	}
	attrs := files.Attributes{Mode: &task.entry.Mode, Modified: &task.entry.Modified}
	return metadataError(p.dest.SetAttributes(files.WithIdentity(p.ctx, files.AnyDir), task.target(), attrs))
}

func metadataError(err error) error {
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
	if p.spec.Kind == api.Sync {
		result.Kind = string(api.Copy)
	}
	for _, task := range p.items {
		if task.parent != nil && task.parent.covered {
			task.covered = true
			continue
		}
		if task.replace && !task.repair && p.spec.Kind.IsCopy() {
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
		return files.WithReplacement(p.ctx, task.existing.Identity())
	}
	return p.ctx
}

func (p *plan) checkTarget(task *item) error {
	if task.replace || task.resumed {
		info, err := p.dest.Stat(p.ctx, task.target())
		if err != nil {
			return err
		}
		if !info.MatchesIdentity(task.existing.Identity()) {
			return &files.Error{Code: files.Exists, Path: task.target()}
		}
	}
	return nil
}

func (p *plan) openDisks() error {
	opener, ok := p.dest.(files.Syncer)
	if !ok {
		return nil
	}
	switch p.dest.(type) {
	case *local.FS, *remote.Client:
		p.syncEach = !p.lowSpace && len(p.items) <= 16 && (p.spec.Kind.IsCopy() || p.spec.Kind == api.Move)
	}
	required := false
	for _, t := range p.items {
		if t.skip || t.resumed {
			continue
		}
		if t.entry.Kind == files.Dir && !p.needsMetadata(t) {
			p.syncEach = false
			continue
		}
		required = true
		if t.entry.Kind != files.File || t.size() >= 1<<20 || t.location().direct {
			p.syncEach = false
		}
		if !p.syncEach {
			break
		}
	}
	if !required || p.syncEach {
		return nil
	}
	if _, peer := p.dest.(*remote.Client); peer && len(p.disks) > remote.DiskLimit {
		return &files.Error{Code: files.Invalid, Path: p.spec.Dest.Path, Err: errors.New("too many destination disks for one job")}
	}
	return retry(p.control, func() error {
		for _, folder := range p.disks {
			disk, err := opener.OpenDisk(p.ctx, folder)
			if err != nil {
				// Two jobs holding only some of their disks would wait for each other.
				p.closeDisks()
				return err
			}
			p.opened = append(p.opened, disk)
		}
		return nil
	})
}

func (p *plan) closeDisks() {
	for _, disk := range p.opened {
		disk.Close()
	}
	p.opened = nil
}

func (p *plan) flush() error {
	for _, disk := range p.opened {
		if err := retry(p.control, func() error { return disk.Flush(p.ctx) }); err != nil {
			return err
		}
	}
	return nil
}
