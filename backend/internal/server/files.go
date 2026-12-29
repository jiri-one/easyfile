package server

import (
	"context"
	"errors"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"net/http"
	"path"
	"strings"
)

func (s *Server) registerFiles() {
	for _, p := range []string{"GET /v1/places", "GET /v1/list", "GET /v1/stat", "GET /v1/size", "GET /v1/content", "PUT /v1/content", "GET /v1/partial", "DELETE /v1/partial", "DELETE /v1/entry", "POST /v1/mkdir", "POST /v1/create", "POST /v1/symlink", "POST /v1/rename", "POST /v1/attributes", "POST /v1/localpath"} {
		s.Mux.HandleFunc(p, s.file)
	}
}

type fileRequest struct {
	api.Location
	files.Attributes
	From    string
	To      string
	Target  string
	Replace bool
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	op := path.Base(r.URL.Path)
	var req fileRequest
	if r.Method == http.MethodPost {
		if !decode(w, r, &req) {
			return
		}
		if op == "rename" {
			if !local.ValidPath(req.From) || !local.ValidPath(req.To) {
				writeError(w, invalid)
				return
			}
			req.Path = path.Clean(req.From)
			req.To = path.Clean(req.To)
		}
	} else {
		req.FS = q.Get("fs")
		req.Path = q.Get("path")
	}
	if op != "places" {
		if !local.ValidPath(req.Path) {
			writeError(w, invalid)
			return
		}
		req.Path = path.Clean(req.Path)
	}
	f, err := s.Resolve(ctx, req.Location)
	if err != nil {
		writeError(w, err)
		return
	}
	p := req.Path
	var result any
	switch op {
	case "places":
		if v, ok := f.(interface {
			Places(context.Context) ([]api.Place, error)
		}); ok {
			result, err = v.Places(ctx)
		} else {
			result = []api.Place{{Path: "/", Kind: api.Root}}
		}
	case "list":
		if l, ok := f.(interface {
			Listing(context.Context, string) (api.Listing, error)
		}); ok {
			result, err = l.Listing(ctx, p)
			break
		}
		var entries []files.Entry
		entries, err = f.List(ctx, p)
		if err == nil {
			if entries == nil {
				entries = []files.Entry{}
			}
			listing := api.Listing{Path: p, Entries: entries}
			if space, e := f.Space(ctx, p); e == nil {
				listing.Space = &space
			}
			result = listing
		}
	case "stat":
		result, err = f.Stat(ctx, p)
	case "size":
		var size api.TreeSize
		err = count(ctx, f, p, &size)
		result = size
	case "content":
		if r.Method != "PUT" {
			getContent(w, r, f, p)
			return
		}
		opts, e := putOptions(r)
		if e != nil {
			err = e
		} else {
			err = f.Put(ctx, p, r.Body, opts)
		}
	case "partial":
		part := q.Get("part")
		if r.Method == "DELETE" {
			err = f.DropPartial(ctx, p, part)
		} else {
			var size int64
			size, err = f.Partial(ctx, p, part)
			result = map[string]int64{"size": size}
		}
	case "entry":
		err = f.Remove(ctx, p)
	case "mkdir":
		err = f.Mkdir(ctx, p)
	case "symlink":
		err = f.Symlink(ctx, req.Target, p)
	case "rename":
		err = f.Rename(ctx, p, req.To, req.Replace)
	case "create":
		err = f.Put(ctx, p, strings.NewReader(""), files.PutOptions{})
	case "attributes":
		err = f.SetAttributes(ctx, p, req.Attributes)
	case "localpath":
		target := p
		if f != s.Local {
			if s.LocalPath == nil {
				err = errors.ErrUnsupported
			} else {
				target, err = s.LocalPath(ctx, req.Location)
			}
		}
		result = map[string]string{"path": target}
	}
	if err != nil {
		writeError(w, err)
	} else if result != nil {
		writeJSON(w, result)
	} else {
		w.WriteHeader(http.StatusNoContent)
	}
}

func count(ctx context.Context, f files.FS, p string, size *api.TreeSize) error {
	entries, err := f.List(ctx, p)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Kind == files.Dir {
			size.Dirs++
			if err := count(ctx, f, path.Join(p, e.Name), size); err != nil {
				return err
			}
		} else {
			size.Files++
			size.Bytes += e.Size
		}
	}
	return nil
}
