package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func holdMove(t *testing.T, pc, nas *Server) (api.Job, api.JobSpec) {
	t.Helper()
	id := connectPeer(t, pc, nas, "nas", true)
	from := t.TempDir()
	return heldJob(t, pc, api.Move, id, from, id), api.JobSpec{Kind: api.Delete, Sources: []api.Location{{FS: id, Path: from}}}
}

func heldJob(t *testing.T, s *Server, kind api.JobKind, source, from, target string) api.Job {
	t.Helper()
	to := t.TempDir()
	writeFiles(t, "new", from+"/data")
	writeFiles(t, "old", to+"/data")
	job := postJob(t, s, "jobs", &api.JobSpec{Kind: kind, Sources: []api.Location{{FS: source, Path: from + "/data"}}, Dest: &api.Location{FS: target, Path: to}})
	return waitJob(t, s, job.ID, api.Asking)
}

func writeFiles(t *testing.T, contents string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func jobOnRunner(t *testing.T, runner *Server, state api.JobState, count int) api.Job {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if jobs := runner.Jobs.List(""); len(jobs) == count {
			return waitJob(t, runner, jobs[0].ID, state)
		}
	}
	t.Fatal("the job did not reach its machine")
	return api.Job{}
}

func replacePeer(t *testing.T, pc, other *Server, id string) {
	t.Helper()
	call(t, pc, "DELETE", "connections/"+id, "", 204)
	if again := connectPeer(t, pc, other, id, true); again != id {
		t.Fatal(again)
	}
}

func answerJob(t *testing.T, s *Server, id string, choice api.Resolution) {
	t.Helper()
	if err := s.Jobs.Action("", id, "answer", api.Answer{Conflicts: choice}); err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, s *Server, id string, kept api.Location) {
	t.Helper()
	job := waitJob(t, s, id, api.Failed)
	if _, err := os.Stat(kept.Path); err != nil || job.Errors[0].Code != files.Unfinished {
		t.Fatal(job, err)
	}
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
	for _, rule := range []api.Resolution{api.Ask, api.Overwrite} {
		pc, nas := testServer(t), testServer(t)
		defer pc.closeNetwork()
		defer pc.Jobs.Close()
		pretendOld(nas)
		id := connectPeer(t, pc, nas, "nas", true)
		from := api.Location{FS: id, Path: t.TempDir()}
		writeFiles(t, "data", from.Path+"/data")
		held := heldJob(t, pc, api.Copy, "", t.TempDir(), "")
		postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Move, Queue: true, Conflicts: rule,
			Sources: []api.Location{{FS: id, Path: from.Path + "/data"}}, Dest: &api.Location{FS: id, Path: t.TempDir()}})
		removal := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Delete, Sources: []api.Location{from}})
		call(t, pc, "POST", "jobs/"+held.ID+"/cancel", "", 204)
		if rule == api.Overwrite {
			waitJob(t, pc, removal.ID, api.Done)
		} else {
			refused(t, pc, removal.ID, from)
		}
	}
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
	copy := heldJob(t, pc, api.Copy, removal.Sources[0].FS, removal.Sources[0].Path, "")
	if err := pc.Jobs.Action("", move.ID, "retry", api.Answer{}); files.CodeOf(err) != files.Busy {
		t.Fatal(err)
	}
	waitJob(t, pc, move.ID, api.Cancelled)
	call(t, pc, "POST", "jobs/"+copy.ID+"/cancel", "", 204)
	waitJob(t, pc, copy.ID, api.Cancelled)
	call(t, pc, "POST", "jobs/"+move.ID+"/retry", "", 204)
	waitJob(t, pc, move.ID, api.Asking)
}

func TestRetriedRemovalWaitsOnItsMachine(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", ordinary)
	var hide atomic.Bool
	shown := make(chan struct{})
	nas.Mux.HandleFunc("GET /v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		if hide.Load() {
			select {
			case <-shown:
			case <-r.Context().Done():
				return
			}
		}
		ordinary.ServeHTTP(w, r)
	})
	move, removal := holdMove(t, pc, nas)
	from := removal.Sources[0]
	job := postJob(t, pc, "jobs", &removal)
	jobOnRunner(t, nas, api.Waiting, 2)
	call(t, pc, "POST", "jobs/"+move.ID+"/cancel", "", 204)
	refused(t, pc, job.ID, from)
	call(t, pc, "POST", "jobs/"+move.ID+"/retry", "", 204)
	waitJob(t, pc, move.ID, api.Asking)
	answerJob(t, pc, move.ID, api.Overwrite)
	waitJob(t, pc, move.ID, api.Done)

	heldJob(t, pc, api.Move, from.FS, from.Path, from.FS)
	hide.Store(true)
	second := jobOnRunner(t, nas, api.Asking, 3)
	answerJob(t, nas, second.ID, api.Skip)
	waitJob(t, nas, second.ID, api.Done)
	call(t, pc, "POST", "jobs/"+job.ID+"/retry", "", 204)
	close(shown)
	refused(t, pc, job.ID, from)
}

func TestWaitingJobKeepsItsMachine(t *testing.T) {
	for _, kind := range []api.JobKind{api.Delete, api.Move} {
		pc, nas, other := testServer(t), testServer(t), testServer(t)
		defer pc.closeNetwork()
		defer pc.Jobs.Close()
		id := connectPeer(t, pc, nas, "nas", true)
		file := api.Location{FS: id, Path: t.TempDir() + "/data"}
		writeFiles(t, "data", file.Path)
		held := heldJob(t, pc, api.Copy, "", t.TempDir(), "")
		spec := api.JobSpec{Kind: kind, Queue: true, Sources: []api.Location{file}}
		if kind == api.Move {
			spec.Dest = &api.Location{Path: t.TempDir()}
		}
		job := postJob(t, pc, "jobs", &spec)
		replacePeer(t, pc, other, id)
		call(t, pc, "POST", "jobs/"+held.ID+"/cancel", "", 204)
		done := waitJob(t, pc, job.ID, api.Failed)
		if _, err := os.Stat(file.Path); err != nil || done.Errors[0].Code != files.NotFound {
			t.Fatal(done, err)
		}
	}
}

func TestRetriedTransferKeepsItsSource(t *testing.T) {
	pc, phone, other, nas := testServer(t), testServer(t), testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	from, to := connectPeer(t, pc, phone, "phone", true), connectPeer(t, pc, nas, "nas", true)
	held := heldJob(t, pc, api.Copy, "", t.TempDir(), "")
	job := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Copy, Queue: true, Sources: []api.Location{{FS: from, Path: t.TempDir()}},
		Dest: &api.Location{FS: to, Path: t.TempDir()}})
	for _, id := range []string{job.ID, held.ID} {
		call(t, pc, "POST", "jobs/"+id+"/cancel", "", 204)
		waitJob(t, pc, id, api.Cancelled)
	}
	replacePeer(t, pc, other, from)
	call(t, pc, "POST", "jobs/"+job.ID+"/retry", "", 204)
	if done := waitJob(t, pc, job.ID, api.Failed); done.Errors[0].Code != files.NotFound || ticketCount(t, other) != 0 {
		t.Fatal(done)
	}
}

func TestUndoKeepsItsMachine(t *testing.T) {
	pc, nas, other := testServer(t), testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	id := connectPeer(t, pc, nas, "nas", true)
	from, to := t.TempDir(), t.TempDir()
	writeFiles(t, "data", from+"/data")
	cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Move, Sources: []api.Location{{FS: id, Path: from + "/data"}}, Dest: &api.Location{Path: to}})
	replacePeer(t, pc, other, id)
	done := waitJob(t, pc, postJob(t, pc, "undo", nil).ID, api.Done)
	if _, err := os.Stat(to + "/data"); err != nil || len(done.Errors) != 1 || done.Errors[0].Code != files.NotFound {
		t.Fatal(done, err)
	}
}

func TestRemovedConnectionStillHoldsRemoval(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	id, from := connectPeer(t, pc, nas, "nas", true), t.TempDir()
	copy := heldJob(t, pc, api.Copy, id, from, "")
	call(t, pc, "DELETE", "connections/"+id, "", 204)
	place := api.Location{FS: connectPeer(t, pc, nas, "new", true), Path: from}
	removal := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Delete, Sources: []api.Location{place}})
	waitJob(t, pc, removal.ID, api.Waiting)
	call(t, pc, "POST", "jobs/"+copy.ID+"/cancel", "", 204)
	refused(t, pc, removal.ID, place)
}

func TestTrashWaitsOnItsMachine(t *testing.T) {
	for _, x := range []struct {
		name      string
		undo      bool
		failed    int32
		delivered bool
		then      string
		code      files.Code
		to, other string
	}{
		{"skipped", false, 1, true, string(api.Skip), files.Unfinished, "copied", "moved"},
		{"replaced", true, 2, true, string(api.Overwrite), files.Changed, "moved", ""},
		{"replaced before the order", true, 1, false, string(api.Overwrite), files.Changed, "moved", ""},
		{"trashed", true, 2, true, "cancel", "", "", "moved"},
		{"cancelled", true, 0, true, "cancel undo", "", "copied", "moved"},
		{"cancelled during an outage", true, 2, true, "cancel undo", "", "copied", "moved"},
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			pc, nas := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			id := connectPeer(t, pc, nas, "nas", true)
			from, other, to := t.TempDir(), t.TempDir(), t.TempDir()
			writeFiles(t, "copied", from+"/data")
			writeFiles(t, "moved", other+"/data")
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: from + "/data"}}, Dest: &api.Location{FS: id, Path: to}})
			move := postJob(t, nas, "jobs", &api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: other + "/data"}}, Dest: &api.Location{Path: to}})
			waitJob(t, nas, move.ID, api.Asking)
			ordinary := nas.Mux
			nas.Mux = http.NewServeMux()
			var asked atomic.Int32
			nas.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if x.failed == 0 && r.Method == "POST" {
					// A slow line holds up the order, the cancellation and their replies.
					time.Sleep(50 * time.Millisecond)
					defer time.Sleep(50 * time.Millisecond)
				}
				if !strings.HasPrefix(r.URL.Path, "/v1/jobs") || asked.Add(1) != x.failed {
					ordinary.ServeHTTP(w, r)
					return
				}
				if x.delivered {
					ordinary.ServeHTTP(httptest.NewRecorder(), r)
				}
				writeError(w, &files.Error{Code: files.Offline})
			})
			endpoint, spec := "undo", (*api.JobSpec)(nil)
			if !x.undo {
				endpoint, spec = "jobs", &api.JobSpec{Kind: api.Trash, Sources: []api.Location{{Path: from + "/data"}, {FS: id, Path: other}}}
			}
			job := postJob(t, pc, endpoint, spec)
			if x.failed != 0 {
				waitJob(t, pc, job.ID, api.Waiting)
			}
			orders := 1
			if x.delivered {
				orders = 2
				jobOnRunner(t, nas, api.Waiting, orders)
			}
			switch x.then {
			case "cancel":
				call(t, nas, "POST", "jobs/"+move.ID+"/cancel", "", 204)
			case "cancel undo":
				call(t, pc, "POST", "jobs/"+job.ID+"/cancel", "", 204)
				waitJob(t, pc, job.ID, api.Cancelled)
				if order := nas.Jobs.List("")[0]; x.failed == 0 && order.State != api.Cancelled {
					t.Fatal("cancelled here first", order)
				}
				jobOnRunner(t, nas, api.Cancelled, orders)
			default:
				answerJob(t, nas, move.ID, api.Resolution(x.then))
			}
			if x.then != "cancel undo" {
				var code files.Code
				done := waitJob(t, pc, job.ID, api.Done)
				if len(done.Errors) > 0 {
					code = done.Errors[0].Code
				}
				if code != x.code {
					t.Fatal(done)
				}
			}
			copied, _ := os.ReadFile(to + "/data")
			moved, _ := os.ReadFile(other + "/data")
			if string(copied) != x.to || string(moved) != x.other || len(nas.Jobs.List("")) != orders {
				t.Fatal(string(copied), string(moved), nas.Jobs.List(""))
			}
		})
	}
}

func TestRemovalUnderAnotherNameWaitsForUndo(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	id := connectPeer(t, pc, nas, "nas", true)
	root := t.TempDir()
	pc.Dirs.MountInfo = t.TempDir() + "/mounts"
	writeFiles(t, "1 0 0:1 / "+root+" rw - nfs4 127.0.0.1:"+root+" rw\n", pc.Dirs.MountInfo)
	writeFiles(t, "data", root+"/data")
	if err := os.Mkdir(root+"/box", 0700); err != nil {
		t.Fatal(err)
	}
	call(t, pc, "POST", "rename", fmt.Sprintf(`{"from":%q,"to":%q}`, root+"/data", root+"/box/data"), 204)
	held := heldJob(t, pc, api.Copy, "", t.TempDir(), "")
	undo := postJob(t, pc, "undo?queue=1", nil)
	removal := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Delete, Sources: []api.Location{{FS: id, Path: root + "/box"}}})
	waitJob(t, pc, removal.ID, api.Waiting)
	call(t, pc, "POST", "jobs/"+held.ID+"/cancel", "", 204)
	waitJob(t, pc, undo.ID, api.Done)
	waitJob(t, pc, removal.ID, api.Done)
	if _, err := os.Stat(root + "/data"); err != nil {
		t.Fatal(err)
	}
}
