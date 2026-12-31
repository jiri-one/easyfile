package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func holdMove(t *testing.T, pc, nas *Server) (api.Job, api.JobSpec) {
	t.Helper()
	job, removal := orderMove(t, pc, nas)
	waitJob(t, pc, job.ID, api.Asking)
	return job, removal
}

func orderMove(t *testing.T, pc, nas *Server) (api.Job, api.JobSpec) {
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

func pretendOld(nas *Server) chan struct{} {
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", ordinary)
	info := make(chan struct{}, 8)
	nas.Mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.Info{API: api.Version, Key: nas.Identity.Key()})
		info <- struct{}{}
	})
	return info
}

func TestOldRunnerDoesNotReportSkippedFiles(t *testing.T) {
	for _, tc := range []struct {
		there  bool
		choice api.Resolution
		want   api.JobState
	}{
		{false, api.Overwrite, api.Done},
		{false, api.Skip, api.Failed},
		{true, api.Overwrite, api.Failed},
	} {
		pc, nas := testServer(t), testServer(t)
		defer pc.closeNetwork()
		defer pc.Jobs.Close()
		pretendOld(nas)
		move, removal := holdMove(t, pc, nas)
		job := postJob(t, pc, "jobs", &removal)
		at, id := pc, move.ID
		if tc.there {
			at, id = nas, nas.Jobs.List("")[0].ID
		}
		if err := at.Jobs.Action("", id, "answer", api.Answer{Conflicts: tc.choice}); err != nil {
			t.Fatal(err)
		}
		waitJob(t, pc, move.ID, api.Done)
		waitJob(t, pc, job.ID, tc.want)
	}
}

func TestOldRunnerAsksOutOfSight(t *testing.T) {
	for _, off := range []bool{false, true} {
		pc, nas := testServer(t), testServer(t)
		defer pc.closeNetwork()
		defer pc.Jobs.Close()
		pretendOld(nas)
		ordinary := nas.Mux
		nas.Mux = http.NewServeMux()
		nas.Mux.Handle("/", ordinary)
		var lost atomic.Bool
		asking, answered := make(chan struct{}), make(chan struct{})
		nas.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
			if lost.Swap(true) {
				ordinary.ServeHTTP(w, r)
				return
			}
			ordinary.ServeHTTP(httptest.NewRecorder(), r)
			close(asking)
			<-answered
			panic(http.ErrAbortHandler)
		})
		move, removal := orderMove(t, pc, nas)
		job := postJob(t, pc, "jobs", &removal)
		<-asking
		if off {
			pc.Jobs.Close()
		}
		id := nas.Jobs.List("")[0].ID
		waitJob(t, nas, id, api.Asking)
		if err := nas.Jobs.Action("", id, "answer", api.Answer{Conflicts: api.Skip}); err != nil {
			t.Fatal(err)
		}
		waitJob(t, nas, id, api.Done)
		close(answered)
		if off {
			pc = restartUndoServer(t, pc)
		}
		waitJob(t, pc, move.ID, api.Done)
		waitJob(t, pc, job.ID, api.Failed)
	}
}

func TestOldRunnerIsAskedAgainOnRetry(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	pretendOld(nas)
	move, removal := holdMove(t, pc, nas)
	if err := os.Chmod(move.Dest.Path, 0500); err != nil {
		t.Fatal(err)
	}
	if err := pc.Jobs.Action("", move.ID, "answer", api.Answer{Conflicts: api.Overwrite}); err != nil {
		t.Fatal(err)
	}
	if job := waitJob(t, pc, move.ID, api.Done); job.ErrorCount != 1 {
		t.Fatal(job)
	}
	if err := os.Chmod(move.Dest.Path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := pc.Jobs.Action("", move.ID, "retry", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	waitJob(t, pc, move.ID, api.Asking)
	job := postJob(t, pc, "jobs", &removal)
	if err := nas.Jobs.Action("", nas.Jobs.List("")[0].ID, "answer", api.Answer{Conflicts: api.Skip}); err != nil {
		t.Fatal(err)
	}
	waitJob(t, pc, move.ID, api.Done)
	waitJob(t, pc, job.ID, api.Failed)
}

func TestOldRunnerWaitsHere(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	info := pretendOld(nas)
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
