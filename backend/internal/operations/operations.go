package operations

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type Resolver interface {
	Resolve(context.Context, api.Location) (files.FS, error)
}

type Control interface {
	Check() error
	Plan(int64, int64, Conflicts) (api.Answer, error)
	RememberNames(map[string]string) error
	RememberArchive(tag string) error
	Grow(count, bytes int64)
	Advance(name string, bytes int64)
	// Count settles items and bytes for which no data moved now.
	Count(name string, items, bytes int64)
	Problem(Failure, error)
	Wait(error, time.Duration) error
}

type Options struct {
	Paused       <-chan struct{}
	RetryFolders bool
	Confirmed    Checkpoint
	Save         func(Checkpoint) error
	Flushing     func(bool)
	Removed      func()
	ArchiveTag   string
	Folders      map[string]Folder
	JobID        string
	Answer       api.Answer
	Approved     map[string]Approval
	Names        map[string]string
	Resume       bool
	Retry        RetrySet
	Items        int // of the last plan
	Gone         int // more items in an earlier plan
}

type Failure struct {
	api.Location
	Tree     bool   `json:",omitempty"`
	Member   string `json:",omitempty"`
	Identity string `json:",omitempty"`
}

func (p *plan) problem(task *item, err error, tree bool) {
	failed := Failure{Location: task.source(), Tree: tree}
	if p.spec.Kind == api.Unpack {
		failed.Member = task.relative()
	}
	if task.versions != nil {
		failed.Identity = task.versions.source
	}
	p.control.Problem(failed, err)
}

// Without a word the user would not learn that a file or a mounted disk has left the source of a resumed copy.
func (p *plan) reportGone() {
	gone := p.options.Items + p.options.Gone - len(p.items)
	if !p.options.Resume || !p.spec.Kind.IsCopy() || gone <= 0 || len(p.lost) > 0 {
		return
	}
	for _, t := range p.items {
		if t.skip && t.entry.Kind == files.Dir {
			return
		}
	}
	err := fmt.Errorf("items gone from the source: %d, their copies can be missing or incomplete", gone)
	p.control.Problem(Failure{}, &files.Error{Code: files.NotFound, Path: p.spec.Dest.Path, Err: err})
}

type Undo struct {
	Kind  string
	Steps []Step
}

type Step struct {
	DirectoryMode *uint32 `json:",omitempty"`
	Identity      string
	Location      api.Location
	Original      api.Location
	TrashID       string
}

type TrashFS interface {
	Trash(context.Context, string) (string, error)
	Restore(context.Context, []string) error
	ListTrash(context.Context) ([]api.Trashed, error)
	DeleteTrash(context.Context, []string) error
}

func invalid(name string) error { return &files.Error{Code: files.Invalid, Path: name} }

func ResolutionValid(value api.Resolution) bool {
	switch value {
	case api.Overwrite, api.Skip, api.Newer, api.Rename:
		return true
	}
	return false
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00") &&
		local.ValidPath("/"+name)
}

func Validate(spec api.JobSpec) error {
	if len(spec.Sources) == 0 {
		return invalid("")
	}
	if spec.Name != "" && (len(spec.Sources) != 1 || !validName(spec.Name)) {
		return invalid(spec.Name)
	}
	if spec.Identity != "" && (len(spec.Sources) != 1 || spec.Kind != api.Trash) {
		return invalid("")
	}
	if spec.Conflicts != "" && spec.Conflicts != api.Ask && !ResolutionValid(spec.Conflicts) {
		return invalid("")
	}
	if spec.Kind != api.Sync && spec.LeaveOut != "" {
		return invalid("")
	}
	switch spec.Kind {
	case api.Copy, api.Sync, api.Move, api.Pack, api.Unpack:
		if spec.Kind == api.Unpack && (len(spec.Sources) != 1 || !canUnpack(spec.Sources[0].Path)) {
			return invalid("")
		}
		if spec.Kind == api.Pack && (spec.Dest == nil || !canPack(spec.Dest.Path)) {
			return invalid("")
		}
		if (spec.Kind == api.Pack || spec.Kind == api.Unpack) && spec.Name != "" {
			return invalid(spec.Name)
		}
		if spec.Dest == nil || !local.ValidPath(spec.Dest.Path) {
			return invalid("")
		}
	case api.Trash, api.Delete:
		if spec.Dest != nil || spec.Name != "" {
			return invalid("")
		}
	default:
		return invalid("")
	}
	usesPeer := spec.Dest != nil && spec.Dest.FS == api.PeerFS
	for _, src := range spec.Sources {
		usesPeer = usesPeer || src.FS == api.PeerFS
		if !local.ValidPath(src.Path) || path.Clean(src.Path) == "/" {
			return invalid(src.Path)
		}
	}
	if usesPeer != (spec.Peer != nil) {
		return invalid("")
	}
	if spec.After != nil && spec.Kind != api.Trash && spec.Kind != api.Delete {
		return invalid("")
	}
	if spec.Kind == api.Sync || spec.Base != nil || spec.Seen != nil {
		return compare.Validate(spec)
	}
	return nil
}

func sameFS(a, b api.Location) bool {
	return orLocal(a.FS) == orLocal(b.FS)
}
func orLocal(id string) string {
	if id == "" {
		return api.Local
	}
	return id
}

func retry(control Control, fn func() error) error {
	delay := time.Second
	for {
		if err := control.Check(); err != nil {
			return err
		}
		err := fn()
		if files.CodeOf(err) != files.Offline {
			return err
		}
		if err := control.Wait(err, delay); err != nil {
			return err
		}
		delay = min(30*time.Second, 2*delay)
	}
}

func Run(ctx context.Context, resolver Resolver, spec api.JobSpec,
	control Control, options Options) (Undo, error) {
	if err := Validate(spec); err != nil {
		return Undo{}, err
	}
	if spec.Kind == api.Pack {
		return Undo{}, pack(ctx, resolver, spec, control, options)
	}
	if spec.Kind == api.Unpack {
		return Undo{}, unpack(ctx, resolver, spec, control, options)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var plan *plan
	err := retry(control, func() error {
		var err error
		plan, err = scan(ctx, resolver, spec, control, options)
		return err
	})
	if err != nil {
		return Undo{}, err
	}
	if err := plan.restoreCheckpoint(); err != nil {
		return Undo{}, err
	}
	plan.reportGone()
	answer, err := control.Plan(int64(len(plan.items)), plan.bytes, plan.conflicts)
	if err != nil {
		return Undo{}, err
	}
	if err = plan.decide(answer); err != nil {
		return Undo{}, err
	}
	if err = plan.execute(cancel); err != nil {
		return Undo{}, err
	}
	return plan.undo(), nil
}

func unsupported(path string) error { return files.Wrap(path, errors.ErrUnsupported) }
