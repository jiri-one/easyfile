package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/jobs"
)

func connectPeer(t *testing.T, pc, other *Server, name string, reachable bool) string {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/jobs" && r.Method == "POST" && !reachable {
			writeError(w, &files.Error{Code: files.Offline, Path: "peer"})
			return
		}
		other.authenticated(w, r)
	}))
	srv.TLS = other.Identity.ServerTLS()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	t.Cleanup(other.Jobs.Close)
	c, err := pc.net.connections.Store("", api.Connection{
		Name: name, Address: srv.Listener.Addr().String(), Kind: api.EasyFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	code := other.Identity.Begin(nil).Code
	if _, _, err = pc.net.connections.Connect(t.Context(), c.ID, api.Connect{Code: code}); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func waitJob(t *testing.T, s *Server, id string, state api.JobState) api.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err := s.Jobs.Get("", id)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == state {
			return job
		}
		if job.Finished != 0 || time.Now().After(deadline) {
			t.Fatalf("expected %s, got %+v", state, job)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDirectJobs(t *testing.T) {
	for _, test := range []struct {
		name       string
		pull, push bool
	}{{"pull", true, true}, {"push", false, true}, {"unreachable", false, false}} {
		t.Run(test.name, func(t *testing.T) {
			pc, a, b := testServer(t), testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			from := connectPeer(t, pc, a, "phone", test.push)
			to := connectPeer(t, pc, b, "nas", test.pull)
			if err := os.WriteFile(a.Dirs.Home+"/file", []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.Dirs.Home+"/file", []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("file", a.Dirs.Home+"/link"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("old", b.Dirs.Home+"/link"); err != nil {
				t.Fatal(err)
			}
			spec := api.JobSpec{Kind: api.Move, Conflicts: api.Ask,
				Sources: []api.Location{
					{FS: from, Path: a.Dirs.Home + "/file"},
					{FS: from, Path: a.Dirs.Home + "/link"},
				},
				Dest: &api.Location{FS: to, Path: b.Dirs.Home},
			}
			data, _ := json.Marshal(spec)
			resp := call(t, pc, "POST", "jobs", string(data), 200)
			var job api.Job
			if err := json.Unmarshal(resp.Body.Bytes(), &job); err != nil {
				t.Fatal(err)
			}
			if !test.pull && !test.push {
				job = waitJob(t, pc, job.ID, api.Failed)
				if len(job.Errors) == 0 || job.Errors[0].Code != files.Offline ||
					!strings.Contains(job.Errors[0].Message, from) || !strings.Contains(job.Errors[0].Message, to) {
					t.Fatal(job)
				}
				if contents(t, b.Local, b.Dirs.Home+"/file") != "old" {
					t.Fatal("relayed data")
				}
				return
			}
			job = waitJob(t, pc, job.ID, api.Asking)
			if job.Machine != to && test.pull || job.Machine != from && !test.pull {
				t.Fatal(job.Machine)
			}
			pc.Jobs.Close()
			pc.closeNetwork()
			restarted, err := New(pc.Dirs)
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.closeNetwork()
			defer restarted.Jobs.Close()
			restarted.Jobs.Restart()
			waitJob(t, restarted, job.ID, api.Asking)
			err = restarted.Jobs.Action("", job.ID, "answer", api.Answer{Conflicts: api.Overwrite})
			if err != nil {
				t.Fatal(err)
			}
			done := waitJob(t, restarted, job.ID, api.Done)
			if done.ErrorCount != 0 || contents(t, b.Local, b.Dirs.Home+"/file") != "original" {
				t.Fatal(done)
			}
			if link, err := os.Readlink(b.Dirs.Home + "/link"); err != nil || link != "file" {
				t.Fatal("wrong link", link, err)
			}
			for _, name := range []string{"file", "link"} {
				if _, err := os.Lstat(a.Dirs.Home + "/" + name); !os.IsNotExist(err) {
					t.Fatal("move source remained", name)
				}
			}
			for _, s := range []*Server{a, b} {
				waitForRevocation(t, s)
			}
		})
	}
}

func TestCancelBeforeDispatch(t *testing.T) {
	pc, other := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	defer other.Jobs.Close()
	addr := startPeer(t, other)
	c, err := pc.net.connections.Store("", api.Connection{Name: "phone", Kind: api.EasyFile, Address: addr})
	if err != nil {
		t.Fatal(err)
	}
	code := other.Identity.Begin(nil).Code
	if _, _, err = pc.net.connections.Connect(t.Context(), c.ID, api.Connect{Code: code}); err != nil {
		t.Fatal(err)
	}
	if err = pc.net.connections.Disconnect(c.ID); err != nil {
		t.Fatal(err)
	}
	if err = other.setListen(false); err != nil {
		t.Fatal(err)
	}
	spec := api.JobSpec{
		Kind:    api.Copy,
		Sources: []api.Location{{FS: c.ID, Path: other.Dirs.Home + "/file"}},
		Dest:    &api.Location{FS: c.ID, Path: other.Dirs.Home + "/dest"},
	}
	job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, pc, job.ID, api.Waiting)
	if err = pc.Jobs.Action("", job.ID, "cancel", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	waitJob(t, pc, job.ID, api.Cancelled)
	if err = pc.Jobs.Action("", job.ID, "forget", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	if pc.Jobs.Busy() || len(pc.Jobs.List("")) != 0 {
		t.Fatal("cancelled job still pending")
	}
}

func TestInterruptedDownload(t *testing.T) {
	for _, change := range []bool{false, true} {
		pc, other := testServer(t), testServer(t)
		defer pc.Jobs.Close()
		defer pc.closeNetwork()
		name := other.Dirs.Home + "/source"
		data := bytes.Repeat([]byte("abcd"), 512<<10)
		if err := os.WriteFile(name, data, 0600); err != nil {
			t.Fatal(err)
		}
		ordinary := other.Mux
		other.Mux = http.NewServeMux()
		other.Mux.Handle("/", ordinary)
		var first, resumed atomic.Bool
		other.Mux.HandleFunc("GET /v1/content", func(w http.ResponseWriter, r *http.Request) {
			if first.Swap(true) {
				resumed.Store(r.Header.Get("Range") == "bytes=1048576-")
				ordinary.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Length", "2097152")
			w.Write(data[:1<<20])
			if change {
				if err := os.WriteFile(name, []byte("edited"), 0600); err != nil {
					t.Error(err)
				}
			}
		})
		id := connectPeer(t, pc, other, "nas", true)
		spec := api.JobSpec{
			Kind: api.Copy, Sources: []api.Location{{FS: id, Path: name}}, Dest: &api.Location{Path: pc.Dirs.Home},
		}
		job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
		if err != nil {
			t.Fatal(err)
		}
		waitJob(t, pc, job.ID, api.Waiting)
		done := waitJob(t, pc, job.ID, api.Done)
		result, err := os.ReadFile(pc.Dirs.Home + "/source")
		if change {
			if done.ErrorCount != 1 || !os.IsNotExist(err) || resumed.Load() {
				t.Fatal("mixed source versions", done)
			}
		} else if done.ErrorCount != 0 || err != nil || !bytes.Equal(result, data) || !resumed.Load() {
			t.Fatal("failed to resume intact", done, err)
		}
		entries, err := os.ReadDir(pc.Dirs.Home)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".part") {
				t.Fatal("leftover partial file")
			}
		}
	}
}

func TestUnpackNeedsReachableSource(t *testing.T) {
	pc, a, b := testServer(t), testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	from := connectPeer(t, pc, a, "phone", true)
	to := connectPeer(t, pc, b, "nas", false)
	spec := api.JobSpec{Kind: api.Unpack, Sources: []api.Location{{FS: from, Path: a.Dirs.Home + "/f.zip"}},
		Dest: &api.Location{FS: to, Path: b.Dirs.Home}}
	job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	job = waitJob(t, pc, job.ID, api.Failed)
	if len(job.Errors) != 1 || job.Errors[0].Code != files.Offline ||
		!strings.Contains(job.Errors[0].Message, "cannot reach each other") {
		t.Fatal(job)
	}
}

func TestDirectSelectionReusesConnections(t *testing.T) {
	pc, a, b := testServer(t), testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := a.Mux
	a.Mux = http.NewServeMux()
	var clients sync.Map
	a.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/stats" && r.ContentLength > 32<<10 {
			t.Errorf("oversized stats batch %d bytes, parents=%s", r.ContentLength, r.URL.Query().Get("parents"))
		}
		if r.URL.Path == "/v1/content" {
			clients.Store(r.RemoteAddr, true)
		}
		ordinary.ServeHTTP(w, r)
	})
	from := connectPeer(t, pc, a, "phone", true)
	to := connectPeer(t, pc, b, "nas", true)
	spec := api.JobSpec{Kind: api.Copy, Dest: &api.Location{FS: to, Path: b.Dirs.Home}}
	const selected = 256
	for i := range selected {
		dir := fmt.Sprintf("%s/%s%d", a.Dirs.Home, strings.Repeat("&", 175), i)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("%s/item%d", dir, i)
		if err := os.WriteFile(name, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		spec.Sources = append(spec.Sources, api.Location{FS: from, Path: name})
	}
	job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	job = waitJob(t, pc, job.ID, api.Done)
	count := 0
	clients.Range(func(_, _ any) bool { count++; return true })
	if job.ErrorCount != 0 || job.Files.Done != selected || count == 0 || count > selected/2 {
		t.Fatalf("%d connections for %d files, errors %v", count, job.Files.Done, job.Errors)
	}
}

func TestCancelAfterLostReply(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprint("ticket=", direct), func(t *testing.T) {
			pc, target := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			ordinary := target.Mux
			target.Mux = http.NewServeMux()
			target.Mux.Handle("/", ordinary)
			target.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, _ *http.Request) {
				writeError(w, &files.Error{Code: files.Offline})
			})
			to := connectPeer(t, pc, target, "nas", true)
			from, source := to, target
			if direct {
				source = testServer(t)
				from = connectPeer(t, pc, source, "phone", true)
			}
			spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: from, Path: source.Dirs.Home + "/file"}},
				Dest: &api.Location{FS: to, Path: target.Dirs.Home + "/out"}}
			job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, pc, job.ID, api.Waiting)
			err = pc.Jobs.Action("", job.ID, "cancel", api.Answer{})
			if !direct {
				if files.CodeOf(err) != files.Offline {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, pc, job.ID, api.Cancelled)
			if ticketCount(t, source) != 0 {
				t.Fatal("ticket remained after cancellation")
			}
		})
	}
}

func TestCancelWhenRunnerIsOff(t *testing.T) {
	pc, target := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	var off atomic.Bool
	var sent atomic.Int32
	ordinary := target.Mux
	target.Mux = http.NewServeMux()
	target.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/jobs" {
			sent.Add(1)
		}
		if off.Load() {
			writeError(w, &files.Error{Code: files.Offline})
			return
		}
		ordinary.ServeHTTP(w, r)
	})
	id := connectPeer(t, pc, target, "nas", true)
	off.Store(true)
	job, err := pc.Jobs.Submit("", api.JobSpec{Kind: api.Delete,
		Sources: []api.Location{{FS: id, Path: target.Dirs.Home + "/file"}}}, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, pc, job.ID, api.Waiting)
	if err := pc.Jobs.Action("", job.ID, "cancel", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	off.Store(false)
	waitJob(t, pc, job.ID, api.Cancelled)
	if sent.Load() != 0 {
		t.Fatal("sent a job while offline")
	}
}

func TestMoveOntoSameFolderWithTicket(t *testing.T) {
	for _, pull := range []bool{false, true} {
		pc, a, b := testServer(t), testServer(t), testServer(t)
		defer pc.closeNetwork()
		defer pc.Jobs.Close()
		from := connectPeer(t, pc, a, "phone", true)
		to := connectPeer(t, pc, b, "nas", pull)
		dir := t.TempDir()
		if err := os.WriteFile(dir+"/item", []byte("only copy"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir+"/folder", 0700); err != nil {
			t.Fatal(err)
		}
		before, err := os.Lstat(dir + "/item")
		if err != nil {
			t.Fatal(err)
		}
		spec := api.JobSpec{Kind: api.Move, Conflicts: api.Overwrite,
			Sources: []api.Location{{FS: from, Path: dir + "/item"}, {FS: from, Path: dir + "/folder"}}, Dest: &api.Location{FS: to, Path: dir}}
		job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
		if err != nil {
			t.Fatal(err)
		}
		job = waitJob(t, pc, job.ID, api.Done)
		after, err := os.Lstat(dir + "/item")
		if err != nil || !os.SameFile(before, after) {
			t.Fatalf("source replaced, pull=%t", pull)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 2 || job.ErrorCount != 2 || job.Errors[0].Code != files.Invalid || job.Errors[1].Code != files.Invalid {
			t.Fatalf("pull=%t: %v %v %v", pull, entries, job.Errors, err)
		}
		if entries, err := os.ReadDir(dir + "/folder"); err != nil || len(entries) != 0 {
			t.Fatal(entries, err)
		}
	}
}

func TestFinishedJobUsesLocalClockAndCanBeForgotten(t *testing.T) {
	pc, target := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := target.Mux
	target.Mux = http.NewServeMux()
	target.Mux.Handle("/", ordinary)
	var short atomic.Bool
	target.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.Job{ID: "test", Kind: api.Copy, State: api.Running, Started: 1})
	})
	target.Mux.HandleFunc("GET /v1/jobs/test", func(w http.ResponseWriter, r *http.Request) {
		short.Store(r.URL.Query().Get("follow") == "1")
		writeJSON(w, api.Job{ID: "test", Kind: api.Copy, State: api.Done, Started: 1, Finished: 2, ErrorCount: 1})
	})
	id := connectPeer(t, pc, target, "nas", true)
	job, err := pc.Jobs.Submit("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: id, Path: "/x"}}, Dest: &api.Location{FS: id, Path: "/out"}}, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, pc, job.ID, api.Done)
	if done.Started != job.Started || done.Finished < job.Started || done.ErrorCount != 1 || !short.Load() {
		t.Fatal(done)
	}
	call(t, pc, "DELETE", "connections/"+id, "", 204)
	if err := pc.Jobs.Action("", job.ID, "forget", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.Jobs.Get("", job.ID); files.CodeOf(err) != files.NotFound {
		t.Fatal(err)
	}
}

func TestFollowOmitsSources(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	id := connectPeer(t, pc, nas, "nas", true)
	f, err := pc.Resolve(t.Context(), api.Location{FS: id, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	client := f.(*remote.Client)
	spec := api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: nas.Dirs.Home + "/absent"}}}
	var job api.Job
	if err := client.JSON(t.Context(), "POST", "jobs", nil, spec, &job); err != nil {
		t.Fatal(err)
	}
	for _, full := range []bool{false, true} {
		var q url.Values
		if !full {
			q = url.Values{"follow": {"1"}}
		}
		var status api.Job
		if err := client.JSON(t.Context(), "GET", "jobs/"+job.ID, q, nil, &status); err != nil {
			t.Fatal(err)
		}
		if (len(status.Sources) == 1) != full {
			t.Fatal("full", full, "sources", status.Sources)
		}
	}
}

func ticketCount(t *testing.T, s *Server) int {
	t.Helper()
	data, err := os.ReadFile(s.Dirs.State + "/identity.json")
	var stored struct{ Tickets []json.RawMessage }
	if err != nil || json.Unmarshal(data, &stored) != nil {
		t.Fatal("unreadable identity")
	}
	return len(stored.Tickets)
}

func TestDirectCancellationAfterDispatch(t *testing.T) {
	for _, offline := range []bool{false, true} {
		t.Run(fmt.Sprint("offline=", offline), func(t *testing.T) {
			pc, source, target := testServer(t), testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			original := target.Mux
			target.Mux = http.NewServeMux()
			target.Mux.Handle("/", original)
			var stopped, away atomic.Bool
			reply := func(w http.ResponseWriter, r *http.Request) {
				if away.Load() {
					writeError(w, &files.Error{Code: files.Offline})
					return
				}
				job := api.Job{ID: "running", Kind: api.Copy, State: api.Running, Current: "pending", Speed: 15}
				if stopped.Load() {
					job.Finished = 1
					job.State = api.Cancelled
					job.Bytes.Done = 35
				}
				writeJSON(w, job)
			}
			target.Mux.HandleFunc("POST /v1/jobs", reply)
			target.Mux.HandleFunc("GET /v1/jobs/running", reply)
			target.Mux.HandleFunc("POST /v1/jobs/running/cancel", func(w http.ResponseWriter, r *http.Request) {
				if away.Load() {
					writeError(w, &files.Error{Code: files.Offline})
					return
				}
				stopped.Store(true)
				w.WriteHeader(204)
			})
			from := connectPeer(t, pc, source, "phone", true)
			to := connectPeer(t, pc, target, "nas", true)
			spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: from, Path: source.Dirs.Home + "/file"}}, Dest: &api.Location{FS: to, Path: target.Dirs.Home}}
			job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, pc, job.ID, api.Running)
			if ticketCount(t, source) != 1 {
				t.Fatal("no ticket")
			}
			away.Store(offline)
			if offline {
				waitJob(t, pc, job.ID, api.Waiting)
			}
			call(t, pc, "DELETE", "connections/"+from, "", 400)
			if err := pc.Jobs.Action("", job.ID, "cancel", api.Answer{}); err != nil {
				t.Fatal(err)
			}
			done := waitJob(t, pc, job.ID, api.Cancelled)
			if ticketCount(t, source) != 0 || done.Speed != 0 || done.Current != "" ||
				!offline && (!stopped.Load() || done.Bytes.Done != 35) {
				t.Fatal("incomplete cancellation", done)
			}
			call(t, pc, "DELETE", "connections/"+from, "", 204)
		})
	}
}

func TestRevocationAfterForgettingAndRestart(t *testing.T) {
	pc, source, target := testServer(t), testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	original := source.Mux
	source.Mux = http.NewServeMux()
	source.Mux.Handle("/", original)
	var online atomic.Bool
	attempted := make(chan struct{}, 1)
	source.Mux.HandleFunc("DELETE /v1/tickets/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !online.Load() {
			select {
			case attempted <- struct{}{}:
			default:
			}
			writeError(w, &files.Error{Code: files.Offline})
			return
		}
		original.ServeHTTP(w, r)
	})
	from := connectPeer(t, pc, source, "phone", true)
	to := connectPeer(t, pc, target, "nas", true)
	if err := os.WriteFile(source.Dirs.Home+"/file", []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: from, Path: source.Dirs.Home + "/file"}}, Dest: &api.Location{FS: to, Path: target.Dirs.Home}}
	job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-attempted:
	case <-time.After(5 * time.Second):
		t.Fatal("ticket was never revoked")
	}
	if done, err := pc.Jobs.Get("", job.ID); err != nil || done.State != api.Done {
		t.Fatal(done.State, err)
	}
	if err := pc.Jobs.Action("", job.ID, "forget", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	call(t, pc, "DELETE", "connections/"+from, "", 204)
	entries, err := os.ReadDir(pc.Dirs.State + "/jobs")
	if err != nil || len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".revoke") {
		t.Fatal(entries, err)
	}
	if info, err := entries[0].Info(); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("ticket removal not private", err)
	}
	pc.Jobs.Close()
	pc.closeNetwork()
	online.Store(true)
	restarted, err := New(pc.Dirs)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.closeNetwork()
	defer restarted.Jobs.Close()
	restarted.Jobs.Restart()
	waitForRevocation(t, source)
}

func waitForRevocation(t *testing.T, source *Server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for ticketCount(t, source) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("ticket remained after job")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDirectRetryAfterLostReply(t *testing.T) {
	for _, lost := range []string{"order", "retry", "refused"} {
		t.Run(lost, func(t *testing.T) {
			pc, source, runner := testServer(t), testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			original := runner.Mux
			runner.Mux = http.NewServeMux()
			runner.Mux.Handle("/", original)
			ordered := make(chan struct{})
			var first atomic.Pointer[string]
			result := api.Job{ID: "original", Kind: api.Copy, State: api.Cancelled, Finished: 1}
			runner.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
				request := r.URL.Query().Get("request")
				if lost == "order" && first.CompareAndSwap(nil, &request) {
					io.Copy(io.Discard, r.Body)
					close(ordered)
					<-r.Context().Done()
					return
				}
				job := result
				if lost == "order" && request != *first.Load() {
					job.ID, job.State = "second", api.Done
				}
				writeJSON(w, job)
			})
			runner.Mux.HandleFunc("POST /v1/jobs/original/retry", func(w http.ResponseWriter, r *http.Request) {
				if lost == "refused" {
					writeError(w, &files.Error{Code: files.Invalid})
					return
				}
				stored, _ := filepath.Glob(pc.Dirs.State + "/jobs/*.json")
				data, err := os.ReadFile(stored[0])
				if err != nil || strings.Contains(string(data), `"Ticket":{"id":""`) {
					t.Error("a restart would forget the new ticket", err)
				}
				panic(http.ErrAbortHandler)
			})
			runner.Mux.HandleFunc("GET /v1/jobs/original", func(w http.ResponseWriter, r *http.Request) {
				job := result
				job.State = api.Done
				writeJSON(w, job)
			})
			from := connectPeer(t, pc, source, "phone", true)
			to := connectPeer(t, pc, runner, "nas", true)
			spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: from, Path: source.Dirs.Home + "/file"}},
				Dest: &api.Location{FS: to, Path: runner.Dirs.Home}}
			job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
			if err != nil {
				t.Fatal(err)
			}
			if lost == "order" {
				select {
				case <-ordered:
				case <-time.After(3 * time.Second):
					t.Fatal("no order")
				}
				if err := pc.Jobs.Action("", job.ID, "cancel", api.Answer{}); err != nil {
					t.Fatal(err)
				}
			}
			waitJob(t, pc, job.ID, api.Cancelled)
			waitForRevocation(t, source)
			err = pc.Jobs.Action("", job.ID, "retry", api.Answer{})
			if lost == "refused" {
				if files.CodeOf(err) != files.Invalid {
					t.Fatal(err)
				}
				waitJob(t, pc, job.ID, api.Cancelled)
			} else {
				if err != nil {
					t.Fatal(err)
				}
				waitJob(t, pc, job.ID, api.Done)
			}
			waitForRevocation(t, source)
		})
	}
}

func TestFollowChecksJobBeforePublishing(t *testing.T) {
	pc, runner := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := runner.Mux
	runner.Mux = http.NewServeMux()
	runner.Mux.Handle("/", ordinary)
	replies := make(chan api.Job, 1)
	runner.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, <-replies)
	})
	id := connectPeer(t, pc, runner, "nas", true)
	run := func(t *testing.T, reply api.Job) api.Job {
		t.Helper()
		replies <- reply
		job, err := pc.Jobs.Submit("", api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: id, Path: "/file"}},
			Dest: &api.Location{FS: id, Path: "/out"}}, "", pc.net.connections, jobs.Aliases{})
		if err != nil {
			t.Fatal(err)
		}
		return waitJob(t, pc, job.ID, api.Failed)
	}
	for name, change := range map[string]func(*api.Job){
		"state": func(j *api.Job) { j.State = "unknown" },
		"kind":  func(j *api.Job) { j.Kind = "unknown" },
		"count": func(j *api.Job) { j.Bytes.Total = -1 },
		"code":  func(j *api.Job) { j.Errors = []api.Error{{Code: "unknown"}} },
	} {
		t.Run(name, func(t *testing.T) {
			reply := api.Job{ID: "remote", Kind: api.Copy, State: api.Done, Finished: 1}
			change(&reply)
			got := run(t, reply)
			if len(got.Errors) != 1 || got.Errors[0].Code != files.Uncertain {
				t.Fatal(got)
			}
		})
	}
	long := strings.Repeat("€", 2000)
	got := run(t, api.Job{ID: "remote", Kind: api.Copy, State: api.Failed, Finished: 1,
		Errors: []api.Error{{Code: files.Denied, Message: long, Path: long}}, ErrorCount: 1})
	if len(got.Errors) != 1 || got.Errors[0].Message != long[:1023] || got.Errors[0].Path != long[:4095] {
		t.Fatal("error text cut inside a character or left unbounded")
	}
	if got.Conflicts == nil || got.Sources == nil {
		t.Fatal("null lists")
	}
}
