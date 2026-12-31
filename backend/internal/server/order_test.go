package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func holdMove(t *testing.T, pc, nas *Server) (api.Job, api.JobSpec) {
	t.Helper()
	id := connectPeer(t, pc, nas, "nas", true)
	from, to := t.TempDir(), t.TempDir()
	for _, p := range []string{from, to} {
		if err := os.WriteFile(p+"/data", []byte(p), 0600); err != nil {
			t.Fatal(err)
		}
	}
	spec := api.JobSpec{Kind: api.Move, Sources: []api.Location{{FS: id, Path: from + "/data"}}, Dest: &api.Location{FS: id, Path: to}}
	job := postJob(t, pc, "jobs", &spec)
	waitJob(t, pc, job.ID, api.Asking)
	return job, api.JobSpec{Kind: api.Delete, Sources: []api.Location{{FS: id, Path: from}}}
}

func TestRemovalKeepsRemoteAfter(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", ordinary)
	requests := make(chan api.JobSpec, 2)
	nas.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var spec api.JobSpec
		if err != nil || json.Unmarshal(body, &spec) != nil {
			t.Error("could not read order")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if spec.Kind == api.Delete {
			out := httptest.NewRecorder()
			ordinary.ServeHTTP(out, r)
			requests <- spec
			<-r.Context().Done()
			return
		}
		ordinary.ServeHTTP(w, r)
	})
	_, removal := holdMove(t, pc, nas)
	wanted := nas.Jobs.List("")[0].ID
	read := func() {
		select {
		case spec := <-requests:
			if !slices.Equal(spec.After, []string{wanted}) {
				t.Fatalf("after %v, want %s", spec.After, wanted)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("runner did not receive removal")
		}
	}
	postJob(t, pc, "jobs", &removal)
	read()
	restartUndoServer(t, pc)
	read()
	jobs := nas.Jobs.List("")
	if len(jobs) != 2 || jobs[0].State != api.Waiting {
		t.Fatal(jobs)
	}
}

func TestOldRunnerWaitsHere(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", ordinary)
	info := make(chan struct{}, 8)
	nas.Mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.Info{API: api.Version, Key: nas.Identity.Key()})
		info <- struct{}{}
	})
	move, removal := holdMove(t, pc, nas)
	for len(info) > 0 {
		<-info
	}
	job := postJob(t, pc, "jobs", &removal)
	select {
	case <-info:
	case <-time.After(5 * time.Second):
		t.Fatal("no capability check")
	}
	call(t, pc, "POST", "jobs/"+job.ID+"/pause", "", 204)
	waitJob(t, pc, job.ID, api.Paused)
	call(t, pc, "POST", "jobs/"+move.ID+"/cancel", "", 204)
	waitJob(t, pc, move.ID, api.Cancelled)
	call(t, pc, "POST", "jobs/"+job.ID+"/resume", "", 204)
	done := waitJob(t, pc, job.ID, api.Failed)
	if done.Errors[0].Code != files.Unfinished || len(nas.Jobs.List("")) != 1 {
		t.Fatal(done)
	}
}

func TestRemoteRetryBehindLocalJob(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	move, removal := holdMove(t, pc, nas)
	call(t, pc, "POST", "jobs/"+move.ID+"/cancel", "", 204)
	waitJob(t, pc, move.ID, api.Cancelled)
	out := t.TempDir()
	if err := os.WriteFile(out+"/data", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	file := removal.Sources[0]
	file.Path += "/data"
	copy := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Copy, Sources: []api.Location{file}, Dest: &api.Location{Path: out}})
	waitJob(t, pc, copy.ID, api.Asking)
	if err := pc.Jobs.Action("", move.ID, "retry", api.Answer{}); files.CodeOf(err) != files.Busy {
		t.Fatal(err)
	}
	waitJob(t, pc, move.ID, api.Cancelled)
	call(t, pc, "POST", "jobs/"+copy.ID+"/cancel", "", 204)
	waitJob(t, pc, copy.ID, api.Cancelled)
	call(t, pc, "POST", "jobs/"+move.ID+"/retry", "", 204)
	waitJob(t, pc, move.ID, api.Asking)
}
