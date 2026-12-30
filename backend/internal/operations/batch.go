package operations

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func (p *plan) groups(n int, peer *remote.Client, do func(int, int)) {
	size := 1
	if peer != nil {
		size = remote.BatchSize
	}
	p.parallel((n+size-1)/size, func(i int) {
		start := i * size
		do(start, min(start+size, n))
	})
}

func (p *walk) readFolders(ctx context.Context, group []folderScan) {
	peer := remote.BatchPeer(group[0].parent.place())
	for _, f := range group {
		if peer == nil || f.parent.place() != peer || len(f.parent.source().Path) > 2048 {
			peer = nil
			break
		}
	}
	p.groups(len(group), peer, func(start, end int) {
		chunk := group[start:end]
		if err := p.control.Check(); err != nil {
			for i := range chunk {
				chunk[i].err = err
			}
			return
		}
		var reply []remote.BatchResult
		if len(chunk) > 1 {
			req := make([]remote.BatchItem, len(chunk))
			for i, f := range chunk {
				req[i].Path = f.parent.source().Path
				req[i].Compare = p.spec.Kind == api.Sync
			}
			var err error
			reply, err = peer.Batch(ctx, "list", req)
			if err != nil {
				for i := range chunk {
					chunk[i].err = err
				}
				return
			}
		}
		for i := range chunk {
			f := &chunk[i]
			t := f.parent
			if reply == nil || reply[i].Separate {
				if p.spec.Kind == api.Sync {
					f.entries, f.err = compare.List(ctx, t.place(), t.source().Path)
				} else {
					f.entries, f.err = local.ListTree(ctx, t.place(), t.source().Path)
				}
			} else {
				f.entries, f.err = reply[i].Entries, reply[i].Err()
				if f.err == nil {
					f.err = local.CheckTree(t.source().Path, f.entries)
				}
			}
			if f.err == nil {
				slices.SortFunc(f.entries, func(a, b files.Entry) int { return strings.Compare(a.Name, b.Name) })
			}
			if f.err == nil && t.entry.Mode == 0 && t.entry.Modified == 0 {
				if d, err := t.place().Stat(p.ctx, t.source().Path); err == nil && d.Entry.Kind == files.Dir {
					t.entry.Mode, t.entry.Modified = d.Entry.Mode, d.Entry.Modified
				}
			}
		}
	})
}

func (p *plan) resumeSources(tasks []*item, targets []files.StatResult) error {
	var paths []string
	var indices []int
	for i, t := range tasks {
		if targets[i].Err == nil && (t.entry.Kind == files.File || t.entry.Kind == files.Link) {
			paths = append(paths, t.source().Path)
			indices = append(indices, i)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	sources, err := p.stats(tasks[0].place(), paths)
	if err != nil {
		return err
	}
	for i, j := range indices {
		err := sources[i].Err
		if err == nil {
			err = tasks[j].rememberSource(sources[i].Details)
		}
		if err != nil {
			if files.CodeOf(err) == files.Offline {
				return err
			}
			p.problem(tasks[j], err, false)
			tasks[j].skip = true
		}
	}
	return nil
}

func (p *plan) folders(tasks []*item, action string, done func(*item, *remote.BatchResult)) {
	peer := remote.BatchPeer(p.dest)
	if peer != nil {
		for _, t := range tasks {
			if len(t.target()) > 2048 {
				peer = nil
				break
			}
		}
	}
	p.groups(len(tasks), peer, func(start, end int) {
		if p.ctx.Err() != nil {
			return
		}
		group := tasks[start:end]
		if len(group) == 1 {
			done(group[0], nil)
			return
		}
		if err := p.control.Check(); err != nil {
			for _, t := range group {
				done(t, remote.BatchFailure(err))
			}
			return
		}
		req := make([]remote.BatchItem, len(group))
		for i, t := range group {
			req[i] = remote.BatchItem{Path: t.target(), Mode: t.entry.Mode, Modified: t.entry.Modified}
			if action == "mkdir" {
				req[i].Mode |= 0700
			}
		}
		reply, err := peer.Batch(p.ctx, action, req)
		for i, t := range group {
			if err != nil {
				done(t, remote.BatchFailure(err))
			} else {
				done(t, &reply[i])
			}
		}
	})
}

func (p *plan) smallPeer(t *item) *remote.Client {
	if p.lowSpace || !p.spec.Kind.IsCopy() || t.parent == nil || t.entry.Kind != files.File || t.size() < 0 || t.size() > remote.SmallFile {
		return nil
	}
	if _, localTarget := p.dest.(*local.FS); localTarget {
		if peer := remote.BatchPeer(t.place()); peer != nil && len(t.source().Path) <= 1024 {
			return peer
		}
	} else if peer := remote.BatchPeer(p.dest); peer != nil && len(t.target()) <= 1024 {
		if _, ok := t.place().(*local.FS); ok {
			if t.replace && (len(t.existing.ETag) > 256 || files.Replacement(p.writeContext(t), true) == "*") {
				return nil
			}
			return peer
		}
	}
	return nil
}

func (p *plan) copySmall(tasks []*item) []remote.BatchResult {
	peer := p.smallPeer(tasks[0])
	if peer == nil {
		return nil
	}
	action := "get"
	req := make([]remote.BatchItem, len(tasks))
	for i, t := range tasks {
		if err := p.control.Check(); err != nil {
			return nil
		}
		q := remote.BatchItem{Path: t.source().Path, Size: t.size(), Modified: t.entry.Modified}
		if peer == p.dest {
			action = "put"
			if err := p.unchanged(t); err != nil {
				return nil
			}
			data, err := q.Read(p.ctx, t.place())
			if err != nil {
				return nil
			}
			q.Path, q.Data, q.Mode = t.target(), data, t.entry.Mode
			q.Stage = p.stage(q.Path)
			q.Replace = files.Replacement(p.writeContext(t), t.replace)
		}
		req[i] = q
	}
	reply, err := peer.Batch(p.ctx, action, req)
	if err != nil {
		reply = make([]remote.BatchResult, len(tasks))
		for i := range reply {
			reply[i] = *remote.BatchFailure(err)
		}
	}
	return reply
}

func (p *plan) smallResult(t *item, r *remote.BatchResult) error {
	if err := r.Err(); err != nil {
		return err
	}
	if _, localTarget := p.dest.(*local.FS); localTarget {
		if err := p.checkTarget(t); err != nil {
			return err
		}
		if err := p.dest.Put(p.writeContext(t), t.target(), bytes.NewReader(r.Data), p.putOptions(t)); err != nil {
			return err
		}
	} else if t.parent.existing != nil {
		t.stamps().output = r.ETag
	}
	p.control.Advance(t.entry.Name, t.size())
	return nil
}
