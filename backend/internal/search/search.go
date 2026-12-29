package search

import (
	"context"
	"fmt"
	"io"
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
	text       textPattern
	extensions map[string]bool
	onlyFiles  bool
	mounts     map[string]mountKind

	slots      chan struct{}
	workers    sync.WaitGroup
	results    chan Result
	files      atomic.Int64
	unreadable atomic.Int64
}

func Start(ctx context.Context, place files.FS, q api.Search) (<-chan Result, error) {
	if !local.ValidPath(q.Path) || q.Peer != nil || q.Kind != "" && q.Kind != files.Dir && q.Kind != files.File {
		return nil, &files.Error{Code: files.Invalid}
	}
	q.Path = path.Clean(q.Path)
	names, err := parseNames(q.Name)
	if err != nil {
		return nil, &files.Error{Code: files.Invalid, Err: fmt.Errorf("name: %w", err)}
	}
	text, err := parseText(q.Text)
	if err != nil {
		return nil, &files.Error{Code: files.Invalid, Err: fmt.Errorf("text: %w", err)}
	}
	s := &scan{
		ctx: ctx, query: q, names: names, text: text,
		onlyFiles:  q.Size != (api.Limits{}) || len(q.Extensions) != 0 || q.Text.Pattern != "",
		extensions: make(map[string]bool),
		slots:      make(chan struct{}, min(8, runtime.GOMAXPROCS(0))-1),
		results:    make(chan Result, 64),
	}
	for _, ext := range q.Extensions {
		s.extensions[strings.ToLower(ext)] = true
	}

	var walk func()
	if disk, ok := place.(*local.FS); ok {
		root, err := openDirectory(local.Decode(q.Path))
		if err != nil {
			return nil, files.Wrap(q.Path, err)
		}
		walk = func() {
			s.mounts = mounts(disk.MountInfo)
			s.walk(root, q.Path, nil)
		}
	} else {
		root, err := place.Stat(ctx, q.Path)
		if err != nil {
			return nil, err
		}
		if root.Entry.Kind != files.Dir {
			return nil, &files.Error{Code: files.Invalid, Path: q.Path}
		}
		entries, err := place.List(ctx, q.Path)
		if err != nil {
			return nil, err
		}
		walk = func() { s.walkFS(place, q.Path, entries) }
	}
	go func() {
		defer close(s.results)
		walk()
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

func (s *scan) found(p string, e files.Entry, open func() (io.ReadCloser, error)) {
	if !within(e.Modified, s.query.Modified) || !within(e.Size, s.query.Size) {
		return
	}
	hit := &api.Found{Path: p, Entry: e}
	if s.query.Text.Pattern == "" {
		s.send(Result{Found: hit})
		return
	}
	file, err := open()
	if err != nil {
		s.unreadable.Add(1)
		return
	}
	s.run(func() {
		defer file.Close()
		match, err := s.text.find(s.ctx, file)
		if err != nil {
			s.unreadable.Add(1)
		} else if match != nil {
			hit.Match = match
			s.send(Result{Found: hit})
		}
	})
}
