package server

import (
	"encoding/json"
	"net/http"
	"path"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

func (s *Server) checksums(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if m, _ := ctx.Value(machineKey{}).(machine); m.fs != nil {
		writeError(w, unauthorized)
		return
	}
	var req struct{ Paths []string }
	if !decode(w, r, &req) {
		return
	}
	if req.Paths == nil || len(req.Paths) > files.MaxStats {
		writeError(w, invalid)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flush := http.NewResponseController(w)
	if flush.Flush() != nil {
		return
	}
	enc := json.NewEncoder(w)
	buffers := compare.NewBuffers()
	for _, p := range req.Paths {
		if ctx.Err() != nil {
			return
		}
		var d api.Checksum
		var err error
		if local.ValidPath(p) {
			d.SHA256, err = buffers.Checksum(ctx, s.Local, path.Clean(p), -1, nil)
		} else {
			err = &files.Error{Code: files.Invalid, Path: p}
		}
		if err != nil {
			e := describeError(err)
			d.Error = &e
		}
		if enc.Encode(d) != nil || flush.Flush() != nil {
			return
		}
	}
}
