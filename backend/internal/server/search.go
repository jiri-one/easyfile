package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/search"
)

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	query := api.Search{Subfolders: true}
	if !decode(w, r, &query) {
		return
	}
	if !local.ValidPath(query.Path) {
		writeError(w, invalid)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	root := path.Clean(query.Path)
	query.Path = root
	query.Location = s.MapNFS(ctx, query.Location)
	place, err := s.Resolve(ctx, query.Location)
	if err != nil {
		writeError(w, err)
		return
	}
	var results <-chan search.Result
	if peer, ok := place.(*remote.Client); ok {
		results, err = peerSearch(ctx, peer, query, root)
	} else {
		results, err = search.Start(ctx, place, query)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	streamResults(ctx, w, results, func(r search.Result) bool { return r.Done != nil })
}

func streamResults[T any](ctx context.Context, w http.ResponseWriter, results <-chan T, done func(T) bool) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	controller := http.NewResponseController(w)
	if controller.Flush() != nil {
		return
	}
	encoder := json.NewEncoder(w)
	// A forwarded result can wait for one flush on each machine.
	flush := time.NewTicker(40 * time.Millisecond)
	defer flush.Stop()
	pending := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-flush.C:
			if pending && controller.Flush() != nil {
				return
			}
			pending = false
		case result, ok := <-results:
			if !ok {
				if ctx.Err() != nil {
					return
				}
				// A broken peer stream must not look like a completed scan.
				panic(http.ErrAbortHandler)
			}
			if encoder.Encode(result) != nil || done(result) {
				return
			}
			pending = true
		}
	}
}

func peerSearch(ctx context.Context, peer *remote.Client, q api.Search, root string) (
	<-chan search.Result, error,
) {
	body, err := peer.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	results := make(chan search.Result, 64)
	go func() {
		defer close(results)
		defer body.Close()
		prefix := strings.TrimSuffix(q.Path, "/") + "/"
		lines := bufio.NewScanner(body)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var item search.Result
			if json.Unmarshal(lines.Bytes(), &item) != nil {
				return
			}
			if item.Found != nil {
				rel, ok := strings.CutPrefix(item.Path, prefix)
				if !ok || rel == "" || !local.ValidPath(item.Path) || path.Base(item.Path) != item.Entry.Name {
					return
				}
				item.Path = path.Join(root, rel)
			} else if item.Done == nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case results <- item:
			}
			if item.Done != nil {
				return
			}
		}
	}()
	return results, nil
}
