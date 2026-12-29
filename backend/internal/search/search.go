package search

import (
	"context"
	"fmt"
	"path"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type Result struct {
	*api.Found
	Done *api.SearchDone `json:"done,omitempty"`
}

type scan struct {
	ctx        context.Context
	query      api.Search
	names      names
	extensions map[string]bool
	onlyFiles  bool
	mounts     map[string]mountKind

	slots      chan struct{}
	workers    sync.WaitGroup
	results    chan Result
	files      atomic.Int64
	unreadable atomic.Int64
}

func Start(ctx context.Context, disk *local.FS, q api.Search) (<-chan Result, error) {
	if !local.ValidPath(q.Path) || q.Peer != nil || q.Kind != "" && q.Kind != files.Dir && q.Kind != files.File {
		return nil, &files.Error{Code: files.Invalid}
	}
	q.Path = path.Clean(q.Path)
	names, err := parseNames(q.Name)
	if err != nil {
		return nil, &files.Error{Code: files.Invalid, Err: fmt.Errorf("name: %w", err)}
	}
	s := &scan{
		ctx: ctx, query: q, names: names,
		onlyFiles:  q.Size != (api.Limits{}) || len(q.Extensions) != 0 || q.Text.Pattern != "",
		extensions: make(map[string]bool),
		slots:      make(chan struct{}, min(8, runtime.GOMAXPROCS(0))-1),
		results:    make(chan Result, 64),
	}
	for _, ext := range q.Extensions {
		s.extensions[strings.ToLower(ext)] = true
	}

	root, err := openDirectory(local.Decode(q.Path))
	if err != nil {
		return nil, files.Wrap(q.Path, err)
	}
	go func() {
		defer close(s.results)
		s.mounts = mounts(disk.MountInfo)
		s.walk(root, q.Path, nil)
		s.workers.Wait()
		s.send(Result{Done: &api.SearchDone{Files: s.files.Load(), Unreadable: s.unreadable.Load()}})
	}()
	return s.results, nil
}

func (s *scan) run(task func()) {
	select {
	case s.slots <- struct{}{}:
		s.workers.Go(func() {
			defer func() { <-s.slots }()
			task()
		})
	default:
		// When all workers are busy, continue depth first instead of queuing the tree.
		task()
	}
}

func (s *scan) send(r Result) {
	select {
	case s.results <- r:
	case <-s.ctx.Done():
	}
}

func (s *scan) found(p string, e files.Entry) {
	if within(e.Modified, s.query.Modified) && within(e.Size, s.query.Size) {
		s.send(Result{Found: &api.Found{Path: p, Entry: e}})
	}
}
