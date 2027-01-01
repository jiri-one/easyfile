package server

import (
	"bytes"
	"net/http"
	"path"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func (s *Server) batch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if Machine(ctx) == "" {
		writeError(w, unauthorized)
		return
	}
	action := r.PathValue("action")
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	var requests []remote.BatchItem
	if !decode(w, r, &requests) {
		return
	}
	if len(requests) == 0 || len(requests) > remote.BatchSize {
		writeError(w, invalid)
		return
	}
	place, err := s.Resolve(ctx, api.Location{})
	if err != nil {
		writeError(w, err)
		return
	}
	if action == "list" {
		ctx = s.Local.WithMountTable(ctx)
	}
	budget := 512 << 10
	results := make([]remote.BatchResult, len(requests))
	for i, q := range requests {
		if ctx.Err() != nil {
			return
		}
		result := &results[i]
		if !local.ValidPath(q.Path) || q.Mode > 0777 {
			err = invalid
		} else {
			name := path.Clean(q.Path)
			switch action {
			case "list":
				if q.Compare {
					result.Entries, err = compare.List(ctx, place, name)
				} else {
					result.Entries, err = place.List(ctx, name)
				}
				if err != nil {
					result.Entries = nil
				}
				cost := 0
				for _, e := range result.Entries {
					cost += 160 + 6*(len(e.Name)+len(e.Target))
					if cost > budget {
						break
					}
				}
				if cost > budget {
					result.Entries = nil
					result.Separate = true
				} else {
					budget -= cost
				}
			case "get":
				q.Path = name
				result.Data, err = q.Read(ctx, place)
			case "put":
				if int64(len(q.Data)) != q.Size || q.Size > remote.SmallFile || q.Replace == "1" || q.Replace == "*" {
					err = invalid
					break
				}
				opts := files.PutOptions{
					Attributes: files.Attributes{Mode: &q.Mode, Modified: &q.Modified},
					Stage:      q.Stage, Size: q.Size, Replace: q.Replace != "", StoredETag: &result.ETag,
				}
				err = place.Put(files.WithReplacement(ctx, q.Replace), name, bytes.NewReader(q.Data), opts)
			case "mkdir":
				err = place.Mkdir(ctx, name, q.Mode)
			case "attributes":
				err = place.SetAttributes(files.WithIdentity(ctx, files.AnyDir), name, files.Attributes{Mode: &q.Mode, Modified: &q.Modified})
			default:
				writeError(w, invalid)
				return
			}
		}
		result.OK = err == nil
		if err != nil {
			e := describeError(err)
			result.Error = &e
		}
	}
	writeJSON(w, results)
}
