package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/search"
)

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	query := api.Search{Subfolders: true}
	if !decode(w, r, &query) {
		return
	}
	if !local.ValidPath(query.Path) || query.Peer != nil {
		writeError(w, invalid)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	place, err := s.Resolve(ctx, query.Location)
	if err != nil {
		writeError(w, err)
		return
	}
	disk, ok := place.(*local.FS)
	if !ok {
		writeError(w, &files.Error{Code: files.Unsupported})
		return
	}
	results, err := search.Start(ctx, disk, query)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	controller := http.NewResponseController(w)
	if controller.Flush() != nil {
		return
	}
	encoder := json.NewEncoder(w)
	flush := time.NewTicker(75 * time.Millisecond)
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
			if !ok || encoder.Encode(result) != nil {
				return
			}
			pending = true
		}
	}
}
