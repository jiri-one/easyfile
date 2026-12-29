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

func CleanParts(ctx context.Context, disk files.FS, spec api.JobSpec, id string, names map[string]string) {
	req := WriteTicket(spec)
	root := req.Paths[0]
	mark := jobMark(id)
	selected := make(map[string]bool)
	dirs := []string{root}
	if spec.Dest.FS == api.PeerFS {
		// A named ticket cannot list the parent of the selected files.
		dirs = nil
	}
	for _, name := range req.Names {
		if renamed := names[name]; validName(renamed) {
			name = renamed
		}
		selected[name] = true
		if spec.Dest.FS == api.PeerFS {
			target := join(root, name)
			if ctx.Err() != nil {
				return
			}
			if d, err := disk.Stat(ctx, target); err == nil && d.Entry.Kind == files.Dir {
				dirs = append(dirs, target)
			} else if client, ok := disk.(*remote.Client); ok {
				client.JSON(ctx, "DELETE", "partial", url.Values{"path": {target}, "mark": {mark}}, nil, nil)
			}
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
			if e.Kind == files.Dir && (dir != root || spec.Kind == api.Unpack || selected[e.Name] && spec.Kind != api.Pack) {
				dirs = append(dirs, join(dir, e.Name))
			}
			if e.Kind != files.File || !strings.HasPrefix(e.Name, ".") || !strings.HasSuffix(e.Name, ".part") {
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
				if _, err := disk.Partial(ctx, target, part); err == nil {
					disk.DropPartial(ctx, target, part)
				}
			}
		}
	}
}
