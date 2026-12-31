package server

import (
	"net/http"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/jobs"
	"github.com/jiri-one/easyfile/backend/internal/mount"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func (s *Server) registerJobs() error {
	manager, err := jobs.New(s.Dirs.State, s, s.publish)
	if err != nil {
		return err
	}
	manager.SetDevices(s.Identity.Devices)
	s.Jobs = manager
	if err := manager.ResumeRevocations(s.net.connections); err != nil {
		manager.Close()
		return err
	}
	s.Mux.HandleFunc("POST /v1/jobs", s.startJob)
	s.Mux.HandleFunc("GET /v1/jobs", s.listJobs)
	s.Mux.HandleFunc("GET /v1/jobs/{id}", s.getJob)
	s.Mux.HandleFunc("DELETE /v1/jobs/{id}", s.jobAction)
	s.Mux.HandleFunc("POST /v1/jobs/{id}/{action}", s.jobAction)
	s.Mux.HandleFunc("GET /v1/undo", s.undoable)
	s.Mux.HandleFunc("POST /v1/undo", s.undo)
	s.Mux.HandleFunc("GET /v1/trash", s.listTrash)
	s.Mux.HandleFunc("POST /v1/trash/restore", s.changeTrash)
	s.Mux.HandleFunc("POST /v1/trash/delete", s.changeTrash)
	return nil
}

func decodeJob(w http.ResponseWriter, r *http.Request, spec *api.JobSpec) bool {
	request := struct {
		*api.JobSpec
		Name      *string         `json:"name"`
		Conflicts *api.Resolution `json:"conflicts"`
	}{JobSpec: spec}
	if !decode(w, r, &request) {
		return false
	}
	if spec.Kind == api.Sync && (request.Name != nil || request.Conflicts != nil) {
		writeError(w, invalid)
		return false
	}
	if request.Name != nil {
		spec.Name = *request.Name
	}
	if request.Conflicts != nil {
		spec.Conflicts = *request.Conflicts
	}
	return true
}

func (s *Server) startJob(w http.ResponseWriter, r *http.Request) {
	var spec api.JobSpec
	if !decodeJob(w, r, &spec) {
		return
	}
	if spec.Kind == api.Sync {
		if err := operations.Validate(spec); err != nil {
			writeError(w, err)
			return
		}
	}
	owner, request, original := Machine(r.Context()), r.URL.Query().Get("request"), spec
	if owner == "" {
		s.mapJob(r.Context(), &spec)
	} else if job, err := s.Jobs.Ordered(owner, request, spec.Epoch); job.ID != "" || err != nil {
		// The machine with the files can be away by now, but the job already runs or has finished.
		respondJob(w, r, job, err)
		return
	}
	var aliases jobs.Aliases
	aliases.Sources, aliases.Dest = mount.Aliases(r.Context(), s.Dirs.MountInfo, s.net.connections.List(), original, spec)
	if spec.Kind == api.Sync && spec.Peer == nil {
		if _, err := s.comparison(r.Context(), &api.Compare{Left: *spec.Base, Right: *spec.Dest}); err != nil {
			writeError(w, err)
			return
		}
	}
	if owner != "" {
		if err := jobs.CheckPeer(r.Context(), spec); err != nil {
			writeError(w, err)
			return
		}
	} else if spec.Kind == api.Trash {
		for _, src := range spec.Sources {
			if src.FS != "" && src.FS != api.Local {
				if _, ok := s.net.connections.Peer(src.FS); !ok {
					writeError(w, &files.Error{Code: files.NoTrash})
					return
				}
			}
		}
	}
	job, err := s.Jobs.Submit(owner, spec, request, s.net.connections, aliases)
	respondJob(w, r, job, err)
}

func respondJob(w http.ResponseWriter, r *http.Request, job api.Job, err error) {
	if Machine(r.Context()) != "" && r.URL.Query().Get("follow") == "1" {
		job.Sources = []api.Location{}
	}
	respond(w, job, err)
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.Jobs.List(Machine(r.Context())))
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.Jobs.Get(Machine(r.Context()), r.PathValue("id"))
	respondJob(w, r, job, err)
}

func (s *Server) jobAction(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if r.Method == http.MethodDelete {
		action = "forget"
	} else if action == "forget" {
		writeError(w, invalid)
		return
	}
	if action == "undo" {
		q := r.URL.Query()
		job, err := s.Jobs.UndoJob(Machine(r.Context()), r.PathValue("id"), q.Get("request"), q.Get("epoch"), q.Get("queue") == "1", 0, nil)
		respondJob(w, r, job, err)
		return
	}
	if action == "retry" && Machine(r.Context()) != "" && r.ContentLength > 0 {
		var spec api.JobSpec
		if !decode(w, r, &spec) {
			return
		}
		if err := jobs.CheckPeer(r.Context(), spec); err != nil {
			writeError(w, err)
			return
		}
		err := s.Jobs.RetryWith(Machine(r.Context()), r.PathValue("id"), spec)
		respond(w, nil, err)
		return
	}
	var answer api.Answer
	if action == "answer" && !decode(w, r, &answer) {
		return
	}
	err := s.Jobs.Action(Machine(r.Context()), r.PathValue("id"), action, answer)
	respond(w, nil, err)
}

func (s *Server) undoable(w http.ResponseWriter, r *http.Request) {
	last, err := s.Jobs.Undoable()
	respond(w, last, err)
}

func (s *Server) undo(w http.ResponseWriter, r *http.Request) {
	started, places := s.Jobs.UndoPlaces()
	spec := api.JobSpec{Sources: places}
	aliases, _ := mount.Aliases(r.Context(), s.Dirs.MountInfo, s.net.connections.List(), spec, spec)
	job, err := s.Jobs.Undo(r.URL.Query().Get("queue") == "1", started, aliases)
	respond(w, job, err)
}

func (s *Server) trashFS(r *http.Request, id string) (operations.TrashFS, error) {
	place, err := s.Resolve(r.Context(), api.Location{FS: id})
	if err != nil {
		return nil, err
	}
	bin, ok := place.(operations.TrashFS)
	if !ok {
		return nil, &files.Error{Code: files.NoTrash}
	}
	return bin, nil
}

func (s *Server) listTrash(w http.ResponseWriter, r *http.Request) {
	bin, err := s.trashFS(r, r.URL.Query().Get("fs"))
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := bin.ListTrash(r.Context())
	respond(w, items, err)
}

func (s *Server) changeTrash(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FS  string
		IDs []string
	}
	if !decode(w, r, &req) {
		return
	}
	bin, err := s.trashFS(r, req.FS)
	if err != nil {
		writeError(w, err)
		return
	}
	if r.Pattern == "POST /v1/trash/restore" {
		err = bin.Restore(r.Context(), req.IDs)
	} else {
		err = bin.DeleteTrash(r.Context(), req.IDs)
	}
	respond(w, nil, err)
}
