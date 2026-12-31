package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type brokenLine struct {
	swallow               bool
	old, armed, downgrade atomic.Bool
	broken                chan struct{}
	repair                func()
	late                  func() *httptest.ResponseRecorder
}

func breakLine(nas *Server, line *brokenLine) {
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	line.broken = make(chan struct{})
	repaired := make(chan struct{})
	line.repair = sync.OnceFunc(func() { close(repaired) })
	nas.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		order := r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/jobs")
		if order && line.downgrade.CompareAndSwap(true, false) {
			line.old.Store(true)
		}
		if order && line.old.Load() {
			ignoreEpoch(r)
		}
		if order && line.armed.CompareAndSwap(true, false) {
			body, _ := io.ReadAll(r.Body)
			line.late = func() *httptest.ResponseRecorder {
				again := r.Clone(context.WithoutCancel(r.Context()))
				again.Body = io.NopCloser(bytes.NewReader(body))
				reply := httptest.NewRecorder()
				ordinary.ServeHTTP(reply, again)
				return reply
			}
			if !line.swallow {
				line.late()
			}
			close(line.broken)
			panic(http.ErrAbortHandler)
		}
		select {
		case <-line.broken:
			select {
			case <-repaired:
			case <-r.Context().Done():
				return
			}
		default:
		}
		if r.URL.Path == "/v1/info" && line.old.Load() {
			writeJSON(w, api.Info{API: api.Version, Key: nas.Identity.Key(), Queue: true})
			return
		}
		ordinary.ServeHTTP(w, r)
	})
}

func ignoreEpoch(r *http.Request) {
	query := r.URL.Query()
	query.Del("epoch")
	r.URL.RawQuery = query.Encode()
	var order map[string]json.RawMessage
	if json.NewDecoder(r.Body).Decode(&order) == nil {
		delete(order, "epoch")
		body, _ := json.Marshal(order)
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	}
}

func (l *brokenLine) wait(t *testing.T) {
	t.Helper()
	select {
	case <-l.broken:
	case <-time.After(10 * time.Second):
		t.Fatal("no order")
	}
}

func contentsOf(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(name)
		found[strings.TrimPrefix(name, root+"/")] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func putFiles(t *testing.T, root string, names map[string]string) {
	t.Helper()
	for name, text := range names {
		if err := os.MkdirAll(filepath.Dir(root+"/"+name), 0700); err != nil {
			t.Fatal(err)
		}
		writeFiles(t, text, root+"/"+name)
	}
}

// The user of the other machine clears its list while the line is broken.
func forgetJob(t *testing.T, s *Server, id string) {
	t.Helper()
	if err := s.Jobs.Action("", id, "forget", api.Answer{}); err != nil {
		t.Fatal(err)
	}
}

func waitOffline(t *testing.T, s *Server, id string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, c := range s.net.connections.List() {
			if c.ID == id && c.State == api.Offline {
				return
			}
		}
	}
	t.Fatal("the connection is not broken")
}

func uncertain(t *testing.T, s *Server, id string) {
	t.Helper()
	if job := waitJob(t, s, id, api.Failed); len(job.Errors) != 1 || job.Errors[0].Code != files.Uncertain {
		t.Fatal(job)
	}
}

type repeatedJob struct {
	kind    api.JobKind
	undo    bool
	sources []string
	dest    string
	before  map[string]string
	// What a second run would destroy.
	added   map[string]string
	removed string
}

func (x repeatedJob) order(t *testing.T, pc *Server, id, root string) api.Job {
	t.Helper()
	at := func(name string) api.Location { return api.Location{FS: id, Path: root + "/" + name} }
	spec := api.JobSpec{Kind: x.kind}
	for _, name := range x.sources {
		spec.Sources = append(spec.Sources, at(name))
	}
	if x.dest != "" {
		dest := at(x.dest)
		spec.Dest = &dest
		spec.Conflicts = api.Overwrite
	}
	if x.kind == api.Sync {
		base := at("from")
		spec.Base, spec.Conflicts = &base, ""
	}
	if x.undo {
		return postJob(t, pc, "undo", nil)
	}
	return postJob(t, pc, "jobs", &spec)
}

func repeatedJobs(t *testing.T) []repeatedJob {
	t.Helper()
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	if f, err := w.Create("data"); err != nil {
		t.Fatal(err)
	} else {
		f.Write([]byte("unpacked"))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	files := func(pairs ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i < len(pairs); i += 2 {
			out[pairs[i]] = pairs[i+1]
		}
		return out
	}
	return []repeatedJob{
		{kind: api.Delete, sources: []string{"from"}, before: files("from/data", "old"), added: files("from/data", "new")},
		{kind: api.Trash, sources: []string{"from"}, before: files("from/data", "old"), added: files("from/data", "new")},
		{kind: api.Move, sources: []string{"from/data"}, dest: "to", before: files("from/data", "moved", "to/data", "old"), added: files("from/data", "new")},
		{kind: api.Copy, sources: []string{"from/data"}, dest: "to", before: files("from/data", "copied", "to/data", "old"), added: files("to/data", "edited")},
		{kind: api.Sync, sources: []string{"from/data"}, dest: "to", before: files("from/data", "synced", "to/other", ""), removed: "to/data"},
		{kind: api.Pack, sources: []string{"from/one", "from/two"}, dest: "to/all.zip", before: files("from/one", "1", "from/two", "2", "to/all.zip", "old"), removed: "from/one"},
		{kind: api.Unpack, sources: []string{"from/all.zip"}, dest: "to", before: files("from/all.zip", archive.String(), "to/data", "old"), added: files("to/data", "edited")},
		{kind: api.Trash, undo: true, before: files("from/data", "copied", "to/other", ""), added: files("to/data", "new")},
	}
}

func TestOrderAfterLostReply(t *testing.T) {
	t.Parallel()
	for _, x := range repeatedJobs(t) {
		for _, y := range []struct {
			name                                                       string
			gone, old, updated, downgraded, forgotten, newKey, restart bool
		}{
			{name: "known"},
			{name: "known, its folders are gone", gone: true},
			{name: "known to an old version", old: true, restart: true},
			{name: "forgotten", forgotten: true, restart: true},
			{name: "forgotten by an old version", old: true, forgotten: true},
			{name: "forgotten before an update", old: true, updated: true, forgotten: true},
			{name: "forgotten before a downgrade", downgraded: true, forgotten: true},
			{name: "ordered with another key", newKey: true, restart: true},
		} {
			t.Run(fmt.Sprintf("%s/undo=%t/%s", x.kind, x.undo, y.name), func(t *testing.T) {
				t.Parallel()
				pc, nas := testServer(t), testServer(t)
				line := &brokenLine{}
				line.old.Store(y.old)
				breakLine(nas, line)
				id := connectPeer(t, pc, nas, "nas", true)
				defer func() { pc.Jobs.Close(); pc.closeNetwork() }()
				defer line.repair()
				root := t.TempDir()
				putFiles(t, root, x.before)
				if x.undo {
					copied := x
					copied.kind, copied.undo, copied.sources, copied.dest = api.Copy, false, []string{"from/data"}, "to"
					waitJob(t, pc, copied.order(t, pc, id, root).ID, api.Done)
				}
				line.armed.Store(true)
				job := x.order(t, pc, id, root)
				line.wait(t)
				if y.restart {
					pc.Jobs.Close()
				}
				first := nas.Jobs.List("")[0]
				if done := waitJob(t, nas, first.ID, api.Done); done.ErrorCount != 0 {
					t.Fatal(done)
				}
				if y.forgotten {
					forgetJob(t, nas, first.ID)
				}
				jobs := len(nas.Jobs.List(""))
				putFiles(t, root, x.added)
				if x.removed != "" {
					if err := os.Remove(root + "/" + x.removed); err != nil {
						t.Fatal(err)
					}
				}
				if y.gone {
					if err := errors.Join(os.RemoveAll(root+"/from"), os.RemoveAll(root+"/to")); err != nil {
						t.Fatal(err)
					}
				}
				wanted := contentsOf(t, root)
				if y.updated {
					line.old.Store(false)
				}
				line.downgrade.Store(y.downgraded)
				line.repair()
				if y.newKey {
					call(t, pc, "DELETE", "devices", "", 204)
					if _, _, err := pc.net.connections.Connect(t.Context(), id, api.Connect{Code: nas.Identity.Begin(nil).Code}); err != nil {
						t.Fatal(err)
					}
				}
				if y.restart {
					pc = restartUndoServer(t, pc)
				}
				if y.forgotten || y.newKey {
					uncertain(t, pc, job.ID)
					if line.old.Load() && !x.undo {
						jobs++
						if asked := waitJob(t, nas, nas.Jobs.List("")[0].ID, api.Done); asked.Errors[0].Code != files.NotFound {
							t.Fatal(asked)
						}
					}
				} else if done := waitJob(t, pc, job.ID, api.Done); done.ErrorCount != 0 {
					t.Fatal(done)
				}
				if found := contentsOf(t, root); !maps.Equal(found, wanted) || len(nas.Jobs.List("")) != jobs {
					t.Fatal(found, wanted, nas.Jobs.List(""))
				}
			})
		}
	}
}

func TestUndoAfterLostReply(t *testing.T) {
	t.Parallel()
	for _, swallow := range []bool{false, true} {
		t.Run(fmt.Sprint("swallow=", swallow), func(t *testing.T) {
			t.Parallel()
			pc, nas := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			line := &brokenLine{swallow: swallow}
			breakLine(nas, line)
			id := connectPeer(t, pc, nas, "nas", true)
			root := t.TempDir()
			putFiles(t, root, map[string]string{"from/first": "1", "to/other": ""})
			twice := repeatedJob{kind: api.Copy, sources: []string{"from/first", "from/second"}, dest: "to"}.order(t, pc, id, root)
			if half := waitJob(t, pc, twice.ID, api.Done); half.ErrorCount != 1 {
				t.Fatal(half)
			}
			putFiles(t, root, map[string]string{"from/second": "2"})
			call(t, pc, "POST", "jobs/"+twice.ID+"/retry", "", 204)
			if whole := waitJob(t, pc, twice.ID, api.Done); whole.ErrorCount != 0 {
				t.Fatal(whole)
			}
			line.armed.Store(true)
			undo := postJob(t, pc, "undo", nil)
			line.wait(t)
			if !swallow {
				last := nas.Jobs.List("")[0].ID
				waitJob(t, nas, last, api.Done)
				forgetJob(t, nas, last)
			}
			line.repair()
			if swallow {
				waitJob(t, pc, undo.ID, api.Done)
			} else {
				uncertain(t, pc, undo.ID)
			}
			if left := contentsOf(t, root+"/to"); left["first"] != "1" || len(left) != 2 {
				t.Fatal("one undo reversed two runs", left)
			}
		})
	}
}

func TestOrderThatDidNotArrive(t *testing.T) {
	t.Parallel()
	for _, old := range []bool{false, true} {
		t.Run(fmt.Sprint("old=", old), func(t *testing.T) {
			t.Parallel()
			pc, nas := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			line := &brokenLine{swallow: true}
			line.old.Store(old)
			breakLine(nas, line)
			id := connectPeer(t, pc, nas, "nas", true)
			root := t.TempDir()
			putFiles(t, root, map[string]string{"from/data": "old"})
			line.armed.Store(true)
			job := repeatedJob{kind: api.Delete, sources: []string{"from"}}.order(t, pc, id, root)
			line.wait(t)
			line.repair()
			if old {
				uncertain(t, pc, job.ID)
			} else {
				if done := waitJob(t, pc, job.ID, api.Done); done.ErrorCount != 0 || len(contentsOf(t, root)) != 0 {
					t.Fatal(done)
				}
				forgetJob(t, nas, nas.Jobs.List("")[0].ID)
				putFiles(t, root, map[string]string{"from/data": "new"})
			}
			jobs := len(nas.Jobs.List(""))
			reply := line.late()
			if !old && !strings.Contains(reply.Body.String(), string(files.Uncertain)) {
				t.Fatal(reply)
			}
			time.Sleep(50 * time.Millisecond)
			if len(contentsOf(t, root)) != 1 || len(nas.Jobs.List("")) != jobs {
				t.Fatal("a late order was carried out", nas.Jobs.List(""))
			}
		})
	}
}

func TestOrderThatWasNotAccepted(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		name         string
		old, refused bool
	}{{"another job forgotten", false, false}, {"refused", false, true}, {"refused by an old version", true, true}} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			pc, nas := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			info := &brokenLine{}
			info.old.Store(x.old)
			breakLine(nas, info)
			line := nas.Mux
			nas.Mux = http.NewServeMux()
			nas.Mux.Handle("/", line)
			root := t.TempDir()
			putFiles(t, root, map[string]string{"from/data": "old", "other": "old"})
			other := cleanJob(t, nas, "jobs", &api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: root + "/other"}}})
			var orders atomic.Int32
			nas.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
				if orders.Add(1) == 1 {
					forgetJob(t, nas, other.ID)
					if x.refused {
						writeError(w, &files.Error{Code: files.Offline})
						return
					}
				} else if !x.refused && len(pc.Jobs.List("")[0].Errors) != 0 {
					t.Error("the job waits for a machine that answers", pc.Jobs.List(""))
				}
				line.ServeHTTP(w, r)
			})
			id := connectPeer(t, pc, nas, "nas", true)
			job := repeatedJob{kind: api.Delete, sources: []string{"from"}}.order(t, pc, id, root)
			if done := waitJob(t, pc, job.ID, api.Done); done.ErrorCount != 0 || len(done.Errors) != 0 {
				t.Fatal(done)
			}
			if len(contentsOf(t, root)) != 0 || len(nas.Jobs.List("")) != 1 || orders.Load() != 2 {
				t.Fatal(nas.Jobs.List(""), orders.Load())
			}
		})
	}
}

func TestDirectOrderAfterLostReply(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		name                                                     string
		swallow, running, forgotten, old, late, offline, restart bool
		cut                                                      string
	}{
		{name: "running", running: true},
		{name: "forgotten", forgotten: true},
		{name: "forgotten by an old version", forgotten: true, old: true},
		{name: "arrived behind the second one", swallow: true, late: true},
		{name: "did not arrive", swallow: true, offline: true},
		{name: "did not arrive before a restart", swallow: true, restart: true},
		{name: "has to go the other way", swallow: true},
		{name: "has to go the other way after an unanswered revocation", swallow: true, cut: "DELETE"},
		{name: "has to go the other way and gets lost there", swallow: true, cut: "POST"},
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			pc, phone, nas := testServer(t), testServer(t), testServer(t)
			defer func() { pc.Jobs.Close(); pc.closeNetwork() }()
			source, target := t.TempDir(), t.TempDir()
			line := &brokenLine{swallow: x.swallow}
			line.old.Store(x.old)
			var away, refused, cut atomic.Bool
			asked := make(chan struct{}, 1)
			reachable := phone.Mux
			phone.Mux = http.NewServeMux()
			phone.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				switch {
				case away.Load() && strings.HasPrefix(r.URL.Path, "/v1/stat"):
					refused.Store(true)
					if x.late {
						away.Store(false)
						line.late()
						waitJob(t, nas, nas.Jobs.List("")[0].ID, api.Done)
						writeFiles(t, "second", source+"/data")
					}
				case away.Load() && x.offline:
				case away.Load() && x.cut == r.Method && !cut.Swap(true):
					if r.Method == "DELETE" {
						reachable.ServeHTTP(httptest.NewRecorder(), r)
					}
				default:
					reachable.ServeHTTP(w, r)
					if refused.Load() {
						select {
						case asked <- struct{}{}:
						default:
						}
					}
					return
				}
				panic(http.ErrAbortHandler)
			})
			breakLine(nas, line)
			from, to := connectPeer(t, pc, phone, "phone", true), connectPeer(t, pc, nas, "nas", true)
			writeFiles(t, "first", source+"/data")
			spec := api.JobSpec{Kind: api.Move, Conflicts: api.Overwrite,
				Sources: []api.Location{{FS: from, Path: source + "/data"}}, Dest: &api.Location{FS: to, Path: target}}
			if x.running {
				writeFiles(t, "old", target+"/data")
				spec.Conflicts = ""
			}
			line.armed.Store(true)
			job := postJob(t, pc, "jobs", &spec)
			line.wait(t)
			if x.running {
				waitJob(t, nas, nas.Jobs.List("")[0].ID, api.Asking)
			} else if x.forgotten {
				first := nas.Jobs.List("")[0].ID
				if done := waitJob(t, nas, first, api.Done); done.ErrorCount != 0 {
					t.Fatal(done)
				}
				forgetJob(t, nas, first)
			}
			if !x.late && !x.running {
				writeFiles(t, "second", source+"/data")
			}
			away.Store(true)
			if x.cut != "" {
				pc = restartUndoServer(t, pc)
			}
			line.repair()
			if x.running {
				waitJob(t, pc, job.ID, api.Asking)
				away.Store(false)
				answerJob(t, pc, job.ID, api.Overwrite)
			} else if x.offline {
				waitOffline(t, pc, from)
				away.Store(false)
			} else if x.restart {
				select {
				case <-asked:
				case <-time.After(10 * time.Second):
					t.Fatal("the order was not repeated")
				}
				away.Store(false)
				pc = restartUndoServer(t, pc)
			}
			if x.forgotten {
				uncertain(t, pc, job.ID)
			} else if done := waitJob(t, pc, job.ID, api.Done); done.ErrorCount != 0 {
				t.Fatal(done)
			}
			wanted, left, pushed := "first", 1, 0
			if x.running {
				left = 0
			} else if x.swallow && !x.late {
				wanted, left = "second", 0
				if !x.offline && !x.restart {
					pushed = 1
				}
			}
			if moved := contentsOf(t, target)["data"]; moved != wanted || len(contentsOf(t, source)) != left || len(phone.Jobs.List("")) != pushed {
				t.Fatal(moved, contentsOf(t, source), phone.Jobs.List(""))
			}
			waitForRevocation(t, phone)
			if pushed == 1 {
				away.Store(false)
				writeFiles(t, "third", source+"/data")
				line.late()
				time.Sleep(50 * time.Millisecond)
				if len(contentsOf(t, source)) != 1 || len(nas.Jobs.List("")) != 1 {
					t.Fatal("a late order was carried out", nas.Jobs.List(""))
				}
			}
		})
	}
}

func TestForgottenJobCanBeOrderedAgain(t *testing.T) {
	t.Parallel()
	pc, nas := testServer(t), testServer(t)
	defer func() { pc.Jobs.Close(); pc.closeNetwork() }()
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", ordinary)
	followed := make(chan string, 1000)
	nas.Mux.HandleFunc("GET /v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		followed <- r.PathValue("id")
		ordinary.ServeHTTP(w, r)
	})
	move, removal := holdMove(t, pc, nas)
	removed := postJob(t, pc, "jobs", &removal)
	second := jobOnRunner(t, nas, api.Waiting, 2)
	for <-followed != second.ID {
	}
	pc.Jobs.Close()
	first := nas.Jobs.List("")[1]
	answerJob(t, nas, first.ID, api.Overwrite)
	for _, job := range []api.Job{first, second} {
		waitJob(t, nas, job.ID, api.Done)
		forgetJob(t, nas, job.ID)
	}
	source := move.Sources[0].Path
	putFiles(t, filepath.Dir(source), map[string]string{"data": "newest"})
	pc = restartUndoServer(t, pc)
	uncertain(t, pc, move.ID)
	uncertain(t, pc, removed.ID)
	call(t, pc, "POST", "jobs/"+removed.ID+"/retry", "", 400)
	call(t, pc, "POST", "jobs/"+move.ID+"/retry", "", 204)
	waitJob(t, pc, move.ID, api.Asking)
	left, _ := os.ReadFile(source)
	moved, _ := os.ReadFile(move.Dest.Path + "/data")
	if string(left) != "newest" || string(moved) != "new" || len(nas.Jobs.List("")) != 1 {
		t.Fatal(string(left), string(moved), nas.Jobs.List(""))
	}
}
