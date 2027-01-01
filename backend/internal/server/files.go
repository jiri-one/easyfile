package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/compare"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func (s *Server) registerFiles() {
	s.Mux.HandleFunc("GET /v1/places", s.places)
	s.Mux.HandleFunc("GET /v1/list", s.file(list))
	s.Mux.HandleFunc("GET /v1/stat", s.file(stat))
	s.Mux.HandleFunc("POST /v1/stats", s.stats)
	s.Mux.HandleFunc("POST /v1/batch/{action}", s.batch)
	s.Mux.HandleFunc("GET /v1/size", s.file(size))
	s.Mux.HandleFunc("GET /v1/space", s.file(space))
	s.Mux.HandleFunc("POST /v1/sync", s.syncFolder)
	s.Mux.HandleFunc("GET /v1/content", s.content)
	s.Mux.HandleFunc("PUT /v1/content", s.file(put))
	s.Mux.HandleFunc("GET /v1/partial", s.file(partial))
	s.Mux.HandleFunc("PUT /v1/partial", s.file(probePartial))
	s.Mux.HandleFunc("DELETE /v1/partial", s.file(dropPartial))
	s.Mux.HandleFunc("DELETE /v1/entry", s.file(remove))
	s.Mux.HandleFunc("POST /v1/mkdir", s.file(s.mkdir))
	s.Mux.HandleFunc("POST /v1/create", s.file(create))
	s.Mux.HandleFunc("POST /v1/symlink", s.file(symlink))
	s.Mux.HandleFunc("POST /v1/rename", s.file(s.rename))
	s.Mux.HandleFunc("POST /v1/attributes", s.file(attributes))
	s.Mux.HandleFunc("POST /v1/localpath", s.file(s.localPath))
	s.Mux.HandleFunc("POST /v1/search", s.search)
	s.Mux.HandleFunc("POST /v1/compare", s.compare)
	s.Mux.HandleFunc("POST /v1/checksums", s.checksums)
}

type replacement string

func (v *replacement) UnmarshalJSON(data []byte) error {
	switch string(data) {
	case "true":
		*v = "*"
	case "false":
		*v = ""
	default:
		return json.Unmarshal(data, (*string)(v))
	}
	return nil
}

type fileRequest struct {
	api.Location
	files.Attributes
	From, To, Target string
	Stage, Identity  string
	Replace          replacement
	place            files.FS
	request          *http.Request
	header           http.Header
}

func (s *Server) location(w http.ResponseWriter, r *http.Request) *fileRequest {
	req := &fileRequest{request: r, header: w.Header()}
	if r.Method == http.MethodPost {
		if !decode(w, r, req) {
			return nil
		}
		if r.Pattern == "POST /v1/rename" {
			req.Path = req.From
		}
	} else {
		query := r.URL.Query()
		req.FS = query.Get("fs")
		req.Path = query.Get("path")
		req.Replace = replacement(query.Get("replace"))
		req.Identity = query.Get("identity")
	}
	if !local.ValidPath(req.Path) {
		writeError(w, invalid)
		return nil
	}
	req.Path = path.Clean(req.Path)
	place, err := s.Resolve(r.Context(), req.Location)
	if err != nil {
		writeError(w, err)
		return nil
	}
	req.place = place
	return req
}

func (s *Server) file(handler func(context.Context, *fileRequest) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if request := s.location(w, r); request != nil {
			ctx := files.WithReplacement(files.WithIdentity(r.Context(), request.Identity), string(request.Replace))
			result, err := handler(ctx, request)
			respond(w, result, err)
		}
	}
}

func respond(w http.ResponseWriter, result any, err error) {
	if err != nil {
		writeError(w, err)
	} else if result != nil {
		writeJSON(w, result)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) places(w http.ResponseWriter, r *http.Request) {
	place, err := s.Resolve(r.Context(), api.Location{FS: r.URL.Query().Get("fs")})
	if err != nil {
		writeError(w, err)
		return
	}
	if provider, ok := place.(interface {
		Places(context.Context) ([]api.Place, error)
	}); ok {
		places, err := provider.Places(r.Context())
		respond(w, places, err)
		return
	}
	writeJSON(w, []api.Place{{Path: "/", Kind: api.Root}})
}

func list(ctx context.Context, req *fileRequest) (any, error) {
	if req.request.URL.Query().Get("compare") == "1" && Machine(ctx) != "" {
		entries, err := compare.List(ctx, req.place, req.Path)
		return api.Listing{Path: req.Path, Entries: entries}, err
	}
	if provider, ok := req.place.(interface {
		Listing(context.Context, string) (api.Listing, error)
	}); ok {
		return provider.Listing(ctx, req.Path)
	}
	entries, err := req.place.List(ctx, req.Path)
	if err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []files.Entry{}
	}
	listing := api.Listing{Path: req.Path, Entries: entries}
	if space, err := req.place.Space(ctx, req.Path); err == nil {
		listing.Space = &space
	}
	return listing, nil
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("EasyFile-Batch", "1")
	var req struct {
		FS    string
		Paths []string
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Paths) > files.MaxStats {
		writeError(w, invalid)
		return
	}
	place, err := s.Resolve(r.Context(), api.Location{FS: req.FS})
	if err != nil {
		writeError(w, err)
		return
	}
	if r.URL.Query().Get("parents") == "1" {
		ids, err := sourceParents(place, req.Paths)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, ids)
		return
	}
	out := make([]api.StatResult, len(req.Paths))
	var paths []string
	var positions []int
	for i, p := range req.Paths {
		if !local.ValidPath(p) {
			e := describeError(invalid)
			out[i].Error = &e
			continue
		}
		paths = append(paths, path.Clean(p))
		positions = append(positions, i)
	}
	found, err := files.Stats(s.Local.WithMountTable(r.Context()), place, paths)
	if err != nil {
		writeError(w, err)
		return
	}
	for i, pos := range positions {
		if err := found[i].Err; err != nil {
			e := describeError(err)
			out[pos].Error = &e
		} else {
			out[pos].Details = &found[i].Details
		}
	}
	writeJSON(w, out)
}

func stat(ctx context.Context, req *fileRequest) (any, error) {
	req.header.Set("EasyFile-Batch", "1")
	if name := req.request.URL.Query().Get("probe"); name != "" {
		f, ok := req.place.(*ticketFS)
		if !ok || f.access.Rights == api.Read {
			return nil, unauthorized
		}
		return f.probe(req.Path, name)
	}
	if req.request.URL.Query().Get("compare") == "1" && Machine(ctx) != "" {
		return comparisonRoot(ctx, req.place, req.Path)
	}
	return req.place.Stat(ctx, req.Path)
}

func space(ctx context.Context, req *fileRequest) (any, error) {
	return req.place.Space(ctx, req.Path)
}

func size(ctx context.Context, req *fileRequest) (any, error) {
	var total api.TreeSize
	err := count(ctx, req.place, req.Path, &total)
	return total, err
}

func count(ctx context.Context, place files.FS, dir string, size *api.TreeSize) error {
	entries, err := local.ListTree(ctx, place, dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Kind == files.Dir {
			size.Dirs++
			if err := count(ctx, place, path.Join(dir, entry.Name), size); err != nil {
				return err
			}
		} else {
			size.Files++
			size.Bytes += entry.Size
		}
	}
	return nil
}

func (s *Server) content(w http.ResponseWriter, r *http.Request) {
	if req := s.location(w, r); req != nil {
		getContent(w, r, req.place, req.Path)
	}
}

func put(ctx context.Context, req *fileRequest) (any, error) {
	options, err := putOptions(req.request)
	if err != nil {
		return nil, err
	}
	var stored string
	options.StoredETag = &stored
	err = req.place.Put(ctx, req.Path, req.request.Body, options)
	if err == nil && stored != "" {
		req.header.Set("EasyFile-ETag", stored)
	}
	// A socket client still sending the body would see EPIPE instead of the refusal.
	if err != nil && Machine(ctx) == "" && req.request.Header.Get("Expect") == "" {
		io.Copy(io.Discard, req.request.Body)
	}
	return nil, err
}

func partial(ctx context.Context, req *fileRequest) (any, error) {
	n, err := req.place.Partial(ctx, req.Path, req.request.URL.Query().Get("part"))
	return map[string]int64{"size": n}, err
}

func dropPartial(ctx context.Context, req *fileRequest) (any, error) {
	q := req.request.URL.Query()
	if q.Has("mark") {
		grant, ok := req.place.(*ticketFS)
		mark := q.Get("mark")
		if !ok || len(grant.access.Names) == 0 || len(mark) != 16 || strings.Trim(mark, "0123456789abcdef") != "" {
			return nil, invalid
		}
		stage := q.Get("stage")
		if stage != "" && (!strings.HasPrefix(stage, mark) || !(files.PutOptions{Stage: stage}).ValidStage()) {
			return nil, invalid
		}
		return nil, grant.write(req.Path, true, func(at string) error {
			if err := local.DropMarked(ctx, at, mark); err != nil || stage == "" {
				return err
			}
			tmp, err := remote.PartialName(at, stage)
			if err != nil {
				return err
			}
			info, err := os.Lstat(local.Decode(tmp))
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil || info.Mode()&os.ModeSymlink == 0 {
				return files.Wrap(at, err)
			}
			return grant.disk.Remove(ctx, tmp)
		})
	}
	if q.Has("keep") {
		keep, err := strconv.ParseInt(q.Get("keep"), 10, 64)
		if err != nil || keep <= 0 {
			return nil, invalid
		}
		trimmer, ok := req.place.(files.PartialTrimmer)
		if !ok {
			return nil, errors.ErrUnsupported
		}
		return nil, trimmer.TrimPartial(ctx, req.Path, q.Get("part"), keep)
	}
	return nil, req.place.DropPartial(ctx, req.Path, q.Get("part"))
}

func remove(ctx context.Context, req *fileRequest) (any, error) {
	return nil, req.place.Remove(ctx, req.Path)
}

func (s *Server) mkdir(ctx context.Context, req *fileRequest) (any, error) {
	mode := uint32(0777)
	if req.Mode != nil {
		mode = *req.Mode
	}
	err := req.place.Mkdir(ctx, req.Path, mode)
	if err == nil && Machine(ctx) == "" {
		if info, e := req.place.Stat(ctx, req.Path); e == nil {
			step := operations.Step{Location: req.Location, Identity: info.Identity()}
			s.Jobs.Remember(operations.Undo{Kind: "mkdir", Steps: []operations.Step{step}})
		}
	}
	return nil, err
}

func symlink(ctx context.Context, req *fileRequest) (any, error) {
	// A write ticket cannot rename or delete even a temporary link.
	if grant, ok := req.place.(*ticketFS); ok && req.Replace != "" {
		return nil, grant.write(req.Path, req.Stage != "", func(at string) error {
			return operations.WriteLink(ctx, grant.disk, req.Target, at, true, req.Stage)
		})
	}
	return nil, operations.WriteLink(ctx, req.place, req.Target, req.Path, req.Replace != "", req.Stage)
}

func (s *Server) rename(ctx context.Context, req *fileRequest) (any, error) {
	if !local.ValidPath(req.To) {
		return nil, invalid
	}
	target := req.Location
	target.Path = path.Clean(req.To)
	err := req.place.Rename(ctx, req.Path, target.Path, req.Replace != "")
	if err == nil && Machine(ctx) == "" && req.Replace == "" {
		if info, e := req.place.Stat(ctx, target.Path); e == nil {
			step := operations.Step{Location: target, Original: req.Location, Identity: info.Identity()}
			s.Jobs.Remember(operations.Undo{Kind: "rename", Steps: []operations.Step{step}})
		}
	}
	return nil, err
}

func create(ctx context.Context, req *fileRequest) (any, error) {
	return nil, req.place.Put(ctx, req.Path, strings.NewReader(""), files.PutOptions{})
}

func attributes(ctx context.Context, req *fileRequest) (any, error) {
	return nil, req.place.SetAttributes(ctx, req.Path, req.Attributes)
}

func (s *Server) localPath(ctx context.Context, req *fileRequest) (any, error) {
	target := req.Path
	if req.place != s.Local {
		if s.LocalPath == nil {
			return nil, errors.ErrUnsupported
		}
		p, err := s.LocalPath(ctx, req.Location)
		if err != nil {
			return nil, err
		}
		target = p
	}
	return map[string]string{"path": target}, nil
}
