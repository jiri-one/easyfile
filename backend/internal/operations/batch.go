package operations

import (
	"context"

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
				f.entries, f.err = local.ListTree(ctx, t.place(), t.source().Path)
			} else {
				f.entries, f.err = reply[i].Entries, reply[i].Err()
				if f.err == nil {
					f.err = local.CheckTree(t.source().Path, f.entries)
				}
			}
			if f.err == nil && t.entry.Mode == 0 && t.entry.Modified == 0 {
				if d, err := t.place().Stat(p.ctx, t.source().Path); err == nil && d.Entry.Kind == files.Dir {
					t.entry.Mode, t.entry.Modified = d.Entry.Mode, d.Entry.Modified
				}
			}
		}
	})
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
