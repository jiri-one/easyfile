package operations

import (
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type Approval struct {
	Identity string
	Newer    bool
	Refused  bool `json:",omitempty"`
}

type Conflicts struct {
	Confirmed *Checkpoint
	Folders   map[string]Folder
	Sample    []api.Conflict
	Targets   map[string]Approval
}

func (a Approval) choice(answer api.Answer, name string) api.Resolution {
	choice := answer.Conflicts
	if one, ok := answer.Files[name]; ok {
		choice = one
	}
	if choice != api.Newer {
		return choice
	}
	if a.Newer {
		return api.Overwrite
	}
	return api.Skip
}

func newer(source, target files.Entry) bool {
	return source.Modified > target.Modified && !alike(source, target)
}

func (p *plan) restoreName(task *item) error {
	if len(p.options.Names) > 0 {
		if chosen := p.options.Names[task.relative()]; chosen != "" {
			if !validName(chosen) {
				return invalid(chosen)
			}
			task.setTarget(join(path.Dir(task.target()), chosen))
		}
	}
	return nil
}

func (p *plan) inspectTarget(task *item, cached *files.StatResult) error {
	if p.options.Resume && len(p.options.Confirmed.Except) > 0 {
		task.failed = p.options.Confirmed.Except[task.relative()] || task.parent != nil && task.parent.failed
	}
	if p.options.Resume && p.spec.Kind == api.Sync {
		rel := task.relative()
		approved, known := p.options.Approved[rel]
		_, seen := p.spec.Seen[rel]
		if approved.Refused || seen != known {
			p.refuse(task)
			return nil
		}
	} else if p.options.Resume && len(p.options.Approved) > 0 {
		if p.previous(task.relative()) == api.Skip {
			task.skip = true
			return nil
		}
	}
	if !task.mayExist() {
		return nil
	}
	if cached == nil {
		if err := p.restoreName(task); err != nil {
			return err
		}
		info, err := p.dest.Stat(p.ctx, task.target())
		cached = &files.StatResult{Details: info, Err: err}
	}
	info, err := cached.Details, cached.Err
	if _, merged := p.options.Folders[task.target()]; merged && err != nil {
		return p.destination(task.target(), info, err)
	}
	if files.CodeOf(err) == files.NotFound {
		if _, seen := p.spec.Seen[task.relative()]; seen && !p.options.Resume {
			return changed(task.target())
		}
		return nil
	}
	if err != nil {
		return err
	}
	task.existing = &info
	if p.spec.Kind == api.Move && task.entry.Kind == info.Entry.Kind {
		if err := p.distinct(task); err != nil {
			return err
		}
	}
	if task.entry.Kind == files.Dir && info.Entry.Kind == files.Dir {
		if _, merged := p.options.Folders[task.target()]; merged || !p.options.Resume {
			return p.destination(task.target(), info, nil)
		}
		p.rememberDisk(task.target(), info.Device)
		if info.Entry.Modified != 0 && info.Entry.Modified < task.entry.Modified {
			task.entry.Modified = info.Entry.Modified
		}
		return nil
	}
	rel := task.relative()
	if p.options.Resume {
		handled, err := p.resumeConflict(task, rel, info)
		if handled || err != nil {
			return err
		}
	}
	if p.conflicts.Targets == nil {
		p.conflicts.Targets = make(map[string]Approval)
	}
	if p.spec.Kind == api.Sync {
		seen, ok := p.spec.Seen[rel]
		task.replace = ok && seen.Dest.Matches(info.Entry)
		if !task.replace {
			p.conflicts.Targets[rel] = Approval{Refused: true}
			p.refuse(task)
			return nil
		}
	}
	p.conflicts.Targets[rel] = Approval{Identity: info.Identity(), Newer: newer(task.entry, info.Entry)}
	if p.spec.Kind == api.Unpack || p.spec.Kind == api.Pack {
		p.sample(task)
	}
	return nil
}

func (p *plan) sample(task *item) {
	if len(p.conflicts.Sample) < 1000 {
		c := api.Conflict{Path: task.relative(), Source: task.entry, Dest: task.existing.Entry}
		p.conflicts.Sample = append(p.conflicts.Sample, c)
	}
}

func (p *plan) previous(rel string) api.Resolution {
	if approved, known := p.options.Approved[rel]; known {
		if p.spec.Kind == api.Sync {
			return api.Overwrite
		}
		return approved.choice(p.options.Answer, rel)
	}
	return ""
}

// A device number can change on reboot.
func restartIdentity(identity string) string {
	return identity[strings.IndexByte(identity, '-')+1:]
}

func matchesApproval(info files.Details, identity string) bool {
	if info.ETag != "" && info.Entry.Kind != files.Dir {
		info.ETag = "-" + restartIdentity(info.ETag)
		identity = "-" + restartIdentity(identity)
	}
	return info.MatchesIdentity(identity)
}

// Unpacking cannot compare contents, so name, size and time have to tell its own file from a stranger's.
func (task *item) unpacked(now files.Entry) bool {
	member := task.entry
	if now.Kind != member.Kind || member.Kind == files.Link {
		return now.Kind == member.Kind && now.Target == member.Target
	}
	dated := files.SameTime(member.Modified, now.Modified)
	task.damaged = now.Size < member.Size && (dated || now.Size == 0)
	return task.damaged || now.Size == member.Size && (dated || now.Size == 0)
}

func (p *plan) resumeConflict(task *item, rel string, info files.Details) (bool, error) {
	approved, known := p.options.Approved[rel]
	choice := p.previous(rel)
	renamed := p.options.Names[rel] != ""
	if !renamed && (choice == api.Rename || known && matchesApproval(info, approved.Identity)) {
		return false, nil
	}
	var same bool
	var err error
	switch p.spec.Kind {
	case api.Move, api.Copy, api.Sync:
		same, err = p.matches(task, info.Entry)
	case api.Unpack:
		same = task.unpacked(info.Entry)
	}
	if err != nil {
		return false, err
	}
	if same {
		task.resumed = true
		task.skip = p.spec.Kind == api.Unpack
		task.replace = choice == api.Overwrite
		if task.failed {
			task.rewrite()
		} else if task.entry.Kind == files.File && task.versions != nil && !task.damaged {
			if copied := local.ChangeTime(info.ETag); copied > 0 && local.ChangeTime(task.versions.source) > copied {
				task.rewrite()
			}
		}
		return true, nil
	}
	rule := p.spec.Conflicts
	// After a power cut a file of this job can hold old data of the disk, and only its date gives it away.
	suspect := info.Entry.Kind == files.File && info.Entry.Size <= task.entry.Size && files.SameTime(task.entry.Modified, info.Entry.Modified)
	if !renamed && (rule == api.Overwrite || !suspect && (known && ResolutionValid(rule) || rule == api.Rename)) {
		return false, nil
	}
	// The other rules would leave a damaged file of this job there without a word.
	p.refuse(task)
	return true, nil
}

func (p *plan) refuse(task *item) {
	code := files.Exists
	if _, seen := p.spec.Seen[task.relative()]; seen {
		code = files.Changed
	}
	p.problem(task, &files.Error{Code: code, Path: task.target()}, task.entry.Kind == files.Dir)
	task.skip = true
}

func (p *plan) freeName(target string) (string, error) {
	dir, name := path.Split(target)
	if p.reserved == nil {
		p.reserved = make(map[string]bool)
		for _, t := range p.items {
			p.reserved[t.target()] = true
		}
	}
	for i := 2; ; i++ {
		if err := p.control.Check(); err != nil {
			return "", err
		}
		candidate := dir + numbered(name, i)
		if p.reserved[candidate] {
			continue
		}
		err := retry(p.control, func() error { _, err := p.dest.Stat(p.ctx, candidate); return err })
		if files.CodeOf(err) == files.NotFound {
			p.reserved[candidate] = true
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
	}
}
