package mount

import (
	"context"
	"net"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type Resolver interface {
	Resolve(context.Context, api.Location) (files.FS, error)
}

type export struct {
	id                    uint64
	mount, host, ip, root string
}

func exports(file string) []export {
	table, _ := local.Mounts(file)
	var out []export
	for _, m := range table {
		e := export{id: m.ID, mount: local.Encode(m.Path)}
		if m.Type == "nfs" || m.Type == "nfs4" {
			name := m.Source
			if i := strings.Index(name, ":/"); i > 0 {
				e.host = strings.Trim(name[:i], "[]")
				e.root = local.Encode(path.Join(name[i+1:], m.Root))
				for opt := range strings.SplitSeq(m.Options, ",") {
					if ip, ok := strings.CutPrefix(opt, "addr="); ok {
						e.ip = ip
					}
				}
			}
		}
		// An overlaid mount or a nested automount hides the export below it.
		out = append(out, e)
	}
	return out
}

func matches(c api.Connection, e export) bool {
	if c.Kind != api.EasyFile {
		return false
	}
	host, _, err := net.SplitHostPort(c.Address)
	if err != nil {
		host = strings.Trim(c.Address, "[]")
	}
	return strings.EqualFold(host, e.host) || host != "" && host == e.ip
}

func sameFolder(ctx context.Context, r Resolver, e export, id string) bool {
	there := api.Location{FS: id, Path: e.root}
	remote, err := r.Resolve(ctx, there)
	if err != nil {
		return false
	}
	a, err := remote.Stat(ctx, there.Path)
	if err != nil || a.Entry.Kind != files.Dir || a.Inode == 0 {
		return false
	}
	here := api.Location{FS: api.Local, Path: e.mount}
	disk, err := r.Resolve(ctx, here)
	if err != nil {
		return false
	}
	b, err := disk.Stat(ctx, here.Path)
	return err == nil && b.Entry.Kind == files.Dir && a.Inode == b.Inode &&
		a.Entry.Size == b.Entry.Size && a.Entry.Modified == b.Entry.Modified
}

type probe struct {
	export      export
	id, address string
	done        chan struct{}
	same        bool
}

var probes = struct {
	sync.Mutex
	byMount map[string]*probe
}{byMount: make(map[string]*probe)}

// On a hard NFS mount, stat can hold an OS thread even after its caller times out.
func verify(ctx context.Context, r Resolver, e export, c api.Connection) bool {
	probes.Lock()
	p := probes.byMount[e.mount]
	if p == nil && len(probes.byMount) < 16 {
		p = &probe{export: e, id: c.ID, address: c.Address, done: make(chan struct{})}
		probes.byMount[e.mount] = p
		go func() {
			check, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			p.same = sameFolder(check, r, e, c.ID) && check.Err() == nil
			probes.Lock()
			delete(probes.byMount, e.mount)
			close(p.done)
			probes.Unlock()
		}()
	}
	probes.Unlock()
	if p == nil || p.export != e || p.id != c.ID || p.address != c.Address {
		return false
	}
	select {
	case <-ctx.Done():
		return false
	case <-p.done:
		return p.same && ctx.Err() == nil
	}
}

var resolving = make(chan struct{}, 16)

func containing(table []export, p string) export {
	var e export
	for _, candidate := range table {
		if len(candidate.mount) < len(e.mount) {
			continue
		}
		if p == candidate.mount || strings.HasPrefix(p, strings.TrimSuffix(candidate.mount, "/")+"/") {
			e = candidate
		}
	}
	return e
}

func Map(ctx context.Context, file string, connections []api.Connection,
	r Resolver, locations []api.Location, lastIsFolder bool) {
	if len(connections) == 0 || file == "" {
		return
	}
	table := exports(file)
	if !slices.ContainsFunc(table, func(e export) bool { return e.host != "" }) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	// Link resolution can block indefinitely on a disconnected mount.
	select {
	case resolving <- struct{}{}:
	default:
		return
	}
	mapped := slices.Clone(locations)
	done := make(chan struct{})
	go func() {
		defer func() { <-resolving; close(done) }()
		mapPaths(ctx, table, connections, r, mapped, lastIsFolder)
	}()
	select {
	case <-ctx.Done():
	case <-done:
		copy(locations, mapped)
	}
}

func mapPaths(ctx context.Context, table []export, connections []api.Connection, r Resolver, locations []api.Location, lastIsFolder bool) {
	verified := make(map[export]string)
	parents := make(map[string]string)
	for i, l := range locations {
		if l.FS != "" && l.FS != api.Local || !local.ValidPath(l.Path) {
			continue
		}
		p := path.Clean(l.Path)
		e := containing(table, p)
		if e.host == "" {
			continue
		}
		id, ok := verified[e]
		if !ok {
			for _, c := range connections {
				if ctx.Err() != nil {
					return
				}
				if matches(c, e) && verify(ctx, r, e, c) {
					id = c.ID
					break
				}
			}
			verified[e] = id
		}
		if id != "" {
			dir, name := path.Dir(p), path.Base(p)
			if lastIsFolder && i == len(locations)-1 {
				dir, name = p, ""
			}
			if p != e.mount && dir != e.mount {
				actual, ok := parents[dir]
				if !ok {
					resolved, err := filepath.EvalSymlinks(local.Decode(dir))
					if err == nil {
						actual = local.Encode(resolved)
					}
					parents[dir] = actual
				}
				if actual == "" || containing(table, actual) != e {
					continue
				}
				p = path.Join(actual, name)
			}
			locations[i] = api.Location{FS: id, Path: path.Join(e.root, strings.TrimPrefix(p, e.mount))}
		}
	}
}
