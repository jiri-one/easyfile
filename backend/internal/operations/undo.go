package operations

import (
	"context"
	"errors"
	"path"
	"slices"
	"syscall"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func Reverse(ctx context.Context, resolver Resolver, undo Undo, control Control) error {
	if _, err := control.Plan(int64(len(undo.Steps)), 0, Conflicts{}); err != nil {
		return err
	}
	for _, step := range undo.Steps {
		ordered := false
		err := retry(control, func() error {
			place, err := resolver.Resolve(ctx, step.Location)
			if err != nil {
				return err
			}
			if step.DirectoryMode != nil {
				if err := place.Mkdir(ctx, step.Location.Path, *step.DirectoryMode|0700); err != nil {
					return err
				}
				attrs := files.Attributes{Mode: step.DirectoryMode}
				err := place.SetAttributes(files.WithIdentity(ctx, files.AnyDir), step.Location.Path, attrs)
				if files.CodeOf(err) == files.Unsupported {
					return nil
				}
				return local.MetadataError(err)
			}
			if undo.Kind != "trash" {
				info, err := place.Stat(ctx, step.Location.Path)
				// An order can end during an outage.
				if err != nil && !(ordered && files.CodeOf(err) == files.NotFound) {
					return err
				}
				if err == nil && info.Identity() != step.Identity {
					return changed(step.Location.Path)
				}
			}
			switch undo.Kind {
			case "copy", "trash":
				bin, ok := place.(TrashFS)
				if !ok {
					return &files.Error{Code: files.NoTrash, Path: step.Location.Path}
				}
				if undo.Kind == "trash" {
					return bin.Restore(ctx, []string{step.TrashID})
				}
				ordered = true
				_, err := bin.Trash(files.WithIdentity(ctx, step.Identity), step.Location.Path)
				return err
			case "mkdir":
				return place.Remove(files.WithIdentity(ctx, files.AnyDir), step.Location.Path)
			case "move", "rename":
				if sameFS(step.Location, step.Original) {
					err := place.Rename(files.WithIdentity(ctx, step.Identity), step.Location.Path, step.Original.Path, false)
					if !errors.Is(err, syscall.EXDEV) {
						return err
					}
				}
				dest := step.Original
				dest.Path = path.Dir(dest.Path)
				spec := api.JobSpec{Kind: api.Move, Sources: []api.Location{step.Location}, Dest: &dest,
					Name: path.Base(step.Original.Path), Conflicts: api.Skip}
				_, err = Run(ctx, resolver, spec, reverseControl{control}, Options{})
				return err
			default:
				return invalid("")
			}
		})
		if err != nil {
			if step.DirectoryMode != nil {
				return err
			}
			control.Problem(Failure{Location: step.Location}, err)
		} else {
			control.Count(step.Location.Path, 1, 0)
		}
	}
	return ctx.Err()
}

type reverseControl struct{ Control }

func (c reverseControl) Plan(_, _ int64, conflicts Conflicts) (api.Answer, error) {
	if len(conflicts.Sample) > 0 {
		return api.Answer{}, &files.Error{Code: files.Exists, Path: conflicts.Sample[0].Path}
	}
	return api.Answer{}, nil
}
func (c reverseControl) Advance(string, int64)      {}
func (c reverseControl) Count(string, int64, int64) {}

func (p *plan) verifyUndo(steps []Step) []Step {
	valid := steps[:0]
	for block := range slices.Chunk(steps, files.MaxStats) {
		var paths []string
		for _, step := range block {
			if step.DirectoryMode == nil {
				paths = append(paths, step.Location.Path)
			}
		}
		found, err := p.stats(p.dest, paths)
		if err != nil {
			return nil
		}
		for _, step := range block {
			if step.DirectoryMode == nil {
				info := found[0]
				found = found[1:]
				if info.Err != nil || step.Identity != "" && step.Identity != info.Details.Identity() {
					continue
				}
				step.Identity = info.Details.Identity()
			}
			valid = append(valid, step)
		}
	}
	return valid
}
