package operations

import (
	"context"
	"net/url"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func cleanMarked(ctx context.Context, client *remote.Client, target, stage string) {
	q := url.Values{"path": {target}, "mark": {stage[:16]}, "stage": {stage}}
	client.JSON(ctx, "DELETE", "partial", q, nil, nil)
}

func CleanParts(ctx context.Context, disk files.FS, spec api.JobSpec, id string, names map[string]string) {
	if id == "" {
		return
	}
	req := WriteTicket(spec)
	root := req.Paths[0]
	mark := jobMark(id)
	selected := make(map[string]bool)
	parents := map[string]bool{root: true}
	dirs := []string{root}
	if spec.Dest.FS == api.PeerFS {
		// A named ticket cannot list the parent of the selected files.
		dirs = nil
	}
	for _, name := range req.Names {
		if renamed := names[name]; validName(renamed) {
			name = renamed
		}
		target := join(root, name)
		selected[target] = true
		if spec.Dest.FS == api.PeerFS {
			if ctx.Err() != nil {
				return
			}
			if d, err := disk.Stat(ctx, target); err == nil && d.Entry.Kind == files.Dir {
				dirs = append(dirs, target)
			} else if client, ok := disk.(*remote.Client); ok {
				cleanMarked(ctx, client, target, Stage(id, target))
			}
		} else if dir := path.Dir(target); !parents[dir] {
			parents[dir] = true
			dirs = append(dirs, dir)
		}
	}
	for len(dirs) > 0 && ctx.Err() == nil {
		dir := dirs[len(dirs)-1]
		dirs = dirs[:len(dirs)-1]
		entries, err := local.ListTree(ctx, disk, dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			if !validName(e.Name) {
				continue
			}
			if e.Kind == files.Dir && (!parents[dir] || spec.Kind == api.Unpack || selected[join(dir, e.Name)] && spec.Kind != api.Pack) {
				dirs = append(dirs, join(dir, e.Name))
			}
			if (e.Kind != files.File && e.Kind != files.Link) || !strings.HasPrefix(e.Name, ".") || !strings.HasSuffix(e.Name, ".part") {
				continue
			}
			prefix := strings.TrimSuffix(e.Name[1:], ".part")
			i := strings.LastIndexByte(prefix, '.')
			if i <= 0 {
				continue
			}
			base, part := prefix[:i], prefix[i+1:]
			if strings.HasPrefix(part, mark) && (files.PutOptions{Stage: part}).ValidStage() && validName(base) {
				target := path.Join(dir, base)
				if e.Kind == files.Link {
					if client, ok := disk.(*remote.Client); ok && spec.Dest.FS == api.PeerFS {
						cleanMarked(ctx, client, target, part)
					} else {
						disk.Remove(ctx, join(dir, e.Name))
					}
				} else if _, err := disk.Partial(ctx, target, part); err == nil {
					disk.DropPartial(ctx, target, part)
				}
			}
		}
	}
}
