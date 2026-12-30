package compare

import (
	"context"
	"errors"
	"path"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/ftp"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type side struct {
	place files.FS
	root  string
	count atomic.Int64
}

type scan struct {
	ctx         context.Context
	stop        context.CancelFunc
	sides       [2]side
	filter      Filter
	content     bool
	same, bytes atomic.Int64
	results     chan api.Difference
	collected   []files.Entry
	slots       chan struct{}
	buffers     Buffers
	workers     sync.WaitGroup
}

func Supported(place files.FS) bool {
	server, ok := place.(*ftp.FS)
	return !ok || server.HasMLSD()
}

func Start(ctx context.Context, left, right files.FS, q api.Compare) (<-chan api.Difference, error) {
	filter, err := Parse(q.LeaveOut)
	if err != nil {
		return nil, err
	}
	s := &scan{filter: filter, content: q.Content, buffers: NewBuffers(), results: make(chan api.Difference, 64), slots: make(chan struct{}, 7)}
	s.ctx, s.stop = context.WithCancel(ctx)
	for i, loc := range []api.Location{q.Left, q.Right} {
		side := &s.sides[i]
		side.place = []files.FS{left, right}[i]
		side.root = loc.Path
		if disk, ok := side.place.(*local.FS); ok {
			s.ctx = disk.WithMountTable(s.ctx)
		}
		if peer, ok := side.place.(*remote.Client); ok && q.Content {
			if err := peer.Checksums(s.ctx, []string{}, nil); err != nil {
				s.stop()
				return nil, err
			}
		}
	}
	root := make([]folder, 1)
	s.read(root)
	for _, err := range root[0].err {
		if err != nil {
			s.stop()
			return nil, err
		}
	}
	go s.run(&root[0])
	return s.results, nil
}

func samePlace(a, b string) bool {
	return a == b || (a == "" || a == api.Local) && (b == "" || b == api.Local)
}

func (s *scan) run(root *folder) {
	defer close(s.results)
	defer s.stop()
	finished := make(chan struct{})
	go func() {
		s.walk(root, nil)
		s.workers.Wait()
		close(finished)
	}()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.ctx.Done():
			<-finished
			return
		case <-finished:
			if s.ctx.Err() == nil {
				s.send(api.Difference{Done: &api.CompareDone{Same: s.same.Load(), Left: s.sides[0].count.Load(), Right: s.sides[1].count.Load()}})
			}
			return
		case <-tick.C:
			s.send(api.Difference{Progress: &api.CompareProgress{Files: s.sides[0].count.Load() + s.sides[1].count.Load(), Bytes: s.bytes.Load()}})
		}
	}
}

func (s *scan) send(d api.Difference) {
	select {
	case s.results <- d:
	case <-s.ctx.Done():
	}
}

func (s *scan) problem(rel string, i int, err error) {
	if s.results == nil || files.CodeOf(err) == files.Offline {
		s.stop()
		return
	}
	p := path.Join(s.sides[i].root, rel)
	msg := err.Error()
	if e, ok := errors.AsType[*files.Error](err); ok && e.Err != nil {
		msg = e.Err.Error()
	}
	s.send(api.Difference{Path: rel, Side: []string{"left", "right"}[i], Error: &api.Error{Code: files.CodeOf(err), Path: p, Message: msg}})
}
