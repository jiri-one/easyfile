package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sync/atomic"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func undoClient(t *testing.T, pc, nas *Server) *remote.Client {
	t.Helper()
	id := connectPeer(t, pc, nas, "nas", true)
	f, err := pc.Resolve(t.Context(), api.Location{FS: id})
	if err != nil {
		t.Fatal(err)
	}
	return f.(*remote.Client)
}

func undoHistory(t *testing.T, s *Server, want string) {
	t.Helper()
	w := call(t, s, "GET", "undo", "", 200)
	var item *api.Undo
	if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	if want == "" {
		if item != nil {
			t.Fatal("unexpected undo", item)
		}
	} else if item == nil || item.Kind != want || item.Count != 1 {
		t.Fatalf("expected %q, got %+v", want, item)
	}
}

func TestUndoBelongsToTheDevice(t *testing.T) {
	pc, other, nas := testServer(t), testServer(t), testServer(t)
	for _, s := range []*Server{pc, other, nas} {
		t.Cleanup(s.closeNetwork)
		t.Cleanup(s.Jobs.Close)
	}
	first, second := undoClient(t, pc, nas), undoClient(t, other, nas)
	name := nas.Dirs.Home + "/file"
	if err := os.WriteFile(name, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	spec := api.JobSpec{Kind: api.Trash, Sources: []api.Location{{Path: name}}}
	var job api.Job
	if err := first.JSON(t.Context(), "POST", "jobs", nil, spec, &job); err != nil {
		t.Fatal(err)
	}
	if done := waitJob(t, nas, job.ID, api.Done); done.ErrorCount != 0 {
		t.Fatal(done)
	}
	undoHistory(t, nas, "")
	endpoint := "jobs/" + job.ID + "/undo"
	var reversed api.Job
	if err := second.JSON(t.Context(), "POST", endpoint, nil, nil, &reversed); files.CodeOf(err) != files.NotFound {
		t.Errorf("other device: %v", err)
	}
	call(t, nas, "POST", endpoint, "", 401)
	if err := first.JSON(t.Context(), "DELETE", "jobs/"+job.ID, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		name := fmt.Sprintf("%s/own-%d", nas.Dirs.Home, i)
		call(t, nas, "POST", "mkdir", fmt.Sprintf(`{"path":%q}`, name), 204)
	}
	query := url.Values{"request": {"once"}, "follow": {"1"}}
	if err := first.JSON(t.Context(), "POST", endpoint, query, nil, &reversed); err != nil {
		t.Fatal(err)
	}
	if len(reversed.Sources) != 0 {
		t.Fatal("unexpected sources", reversed.Sources)
	}
	var retry api.Job
	if err := first.JSON(t.Context(), "POST", endpoint, query, nil, &retry); err != nil || retry.ID != reversed.ID {
		t.Fatal("duplicate undo", err, retry.ID)
	}
	if done := waitJob(t, nas, reversed.ID, api.Done); done.ErrorCount != 0 {
		t.Fatal(done)
	}
	if b, err := os.ReadFile(name); err != nil || string(b) != "original" {
		t.Fatal("missing restored file", err)
	}
	undoHistory(t, nas, "mkdir")
}

func postJob(t *testing.T, s *Server, endpoint string, spec *api.JobSpec) api.Job {
	t.Helper()
	var data []byte
	if spec != nil {
		var err error
		data, err = json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
	}
	w := call(t, s, "POST", endpoint, string(data), 200)
	var job api.Job
	if err := json.Unmarshal(w.Body.Bytes(), &job); err != nil || job.ID == "" {
		t.Fatal(err, w.Body)
	}
	return job
}

func cleanJob(t *testing.T, s *Server, endpoint string, spec *api.JobSpec) api.Job {
	t.Helper()
	job := postJob(t, s, endpoint, spec)
	done := waitJob(t, s, job.ID, api.Done)
	if done.ErrorCount != 0 {
		t.Fatal(done)
	}
	return done
}

func restartUndoServer(t *testing.T, s *Server) *Server {
	t.Helper()
	s.Jobs.Close()
	s.closeNetwork()
	restarted, err := New(s.Dirs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.closeNetwork)
	t.Cleanup(restarted.Jobs.Close)
	restarted.Jobs.Restart()
	return restarted
}

func TestUndoLocalAndRemoteHistory(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	for _, s := range []*Server{pc, nas} {
		t.Cleanup(s.closeNetwork)
		t.Cleanup(s.Jobs.Close)
	}
	addr := startPeer(t, nas)
	c, err := pc.net.connections.Store("", api.Connection{Kind: api.EasyFile, Name: "nas", Address: addr})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := pc.net.connections.Connect(t.Context(), c.ID, api.Connect{Code: nas.Identity.Begin(nil).Code}); err != nil {
		t.Fatal(err)
	}
	root := nas.Dirs.Home
	if err := os.Mkdir(root+"/out", 0700); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []api.JobKind{api.Copy, api.Move, api.Trash} {
		if kind == api.Move {
			call(t, pc, "POST", "mkdir", fmt.Sprintf(`{"path":%q}`, pc.Dirs.Home+"/local"), 204)
		}
		name := root + "/" + string(kind)
		if err := os.WriteFile(name, []byte(kind), 0600); err != nil {
			t.Fatal(err)
		}
		spec := api.JobSpec{Kind: kind, Sources: []api.Location{{FS: c.ID, Path: name}}}
		if kind != api.Trash {
			spec.Dest = &api.Location{FS: c.ID, Path: root + "/out"}
		}
		job := cleanJob(t, pc, "jobs", &spec)
		call(t, pc, "DELETE", "jobs/"+job.ID, "", 204)
		undoHistory(t, nas, "")
	}
	if len(nas.Jobs.List("")) != 0 {
		t.Fatal("remote history still has the finished jobs")
	}
	nas = restartUndoServer(t, nas)
	nas.ListenOn(addr)
	if err := nas.setListen(true); err != nil {
		t.Fatal(err)
	}
	pc = restartUndoServer(t, pc)
	for _, kind := range []string{"trash", "move", "mkdir", "copy"} {
		undoHistory(t, pc, kind)
		job := cleanJob(t, pc, "undo", nil)
		if job.Undo != kind {
			t.Fatalf("undo of %s says %q", kind, job.Undo)
		}
		if kind == "mkdir" {
			if _, err := os.Stat(pc.Dirs.Home + "/local"); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			continue
		}
		if job.Machine != c.ID {
			t.Fatalf("undo ran on %q", job.Machine)
		}
		if b, err := os.ReadFile(root + "/" + kind); err != nil || string(b) != kind {
			t.Fatal("wrong original", kind, err)
		}
		if _, err := os.Stat(root + "/out/" + kind); !os.IsNotExist(err) {
			t.Fatal("target still present", kind, err)
		}
	}
	undoHistory(t, pc, "")
	undoHistory(t, nas, "")
}

func TestDirectUndo(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind api.JobKind
		pull bool
	}{
		{"pull", api.Copy, true},
		{"push", api.Copy, false},
		{"move", api.Move, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pc, phone, nas := testServer(t), testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			from := connectPeer(t, pc, phone, "phone", true)
			to := connectPeer(t, pc, nas, "nas", tc.pull)
			src, dst := phone.Dirs.Home+"/file", nas.Dirs.Home+"/file"
			if err := os.WriteFile(src, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			previous := pc.Dirs.Home + "/earlier"
			call(t, pc, "POST", "mkdir", fmt.Sprintf(`{"path":%q}`, previous), 204)
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: tc.kind, Sources: []api.Location{{FS: from, Path: src}},
				Dest: &api.Location{FS: to, Path: nas.Dirs.Home}})
			waitForRevocation(t, phone)
			waitForRevocation(t, nas)
			undoHistory(t, pc, string(tc.kind))
			if tc.pull && tc.kind == api.Copy {
				job := cleanJob(t, pc, "undo", nil)
				if _, err := os.Stat(dst); !os.IsNotExist(err) || job.Machine != to {
					t.Fatal("copy remained", job, err)
				}
				if _, err := os.Stat(src); err != nil {
					t.Fatal(err)
				}
			} else {
				job := postJob(t, pc, "undo", nil)
				done := waitJob(t, pc, job.ID, api.Failed)
				if len(done.Errors) != 1 || done.Errors[0].Code != files.Unsupported {
					t.Fatal(done)
				}
				if b, err := os.ReadFile(dst); err != nil || string(b) != "original" {
					t.Fatal("destination changed", err)
				}
			}
			if _, err := os.Stat(previous); err != nil {
				t.Fatal("older operation was reversed", err)
			}
			undoHistory(t, pc, "mkdir")
			cleanJob(t, pc, "undo", nil)
			undoHistory(t, pc, "")
			undoHistory(t, nas, "")
			undoHistory(t, phone, "")
		})
	}
}

func TestUndoWaitsForRunner(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		t.Run(fmt.Sprint("cancel=", cancel), func(t *testing.T) {
			pc, nas := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			var away atomic.Bool
			mux := nas.Mux
			nas.Mux = http.NewServeMux()
			nas.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if away.Load() {
					writeError(w, &files.Error{Code: files.Offline})
					return
				}
				mux.ServeHTTP(w, r)
			})
			id := connectPeer(t, pc, nas, "nas", true)
			name := nas.Dirs.Home + "/file"
			if err := os.WriteFile(name, nil, 0600); err != nil {
				t.Fatal(err)
			}
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Trash, Sources: []api.Location{{FS: id, Path: name}}})
			away.Store(true)
			job := postJob(t, pc, "undo", nil)
			waitJob(t, pc, job.ID, api.Waiting)
			if cancel {
				call(t, pc, "POST", "jobs/"+job.ID+"/cancel", "", 204)
				waitJob(t, pc, job.ID, api.Cancelled)
				if _, err := os.Stat(name); !os.IsNotExist(err) {
					t.Fatal(err)
				}
				return
			}
			away.Store(false)
			pc = restartUndoServer(t, pc)
			if done := waitJob(t, pc, job.ID, api.Done); done.ErrorCount != 0 {
				t.Fatal(done)
			}
			if _, err := os.Stat(name); err != nil {
				t.Fatal(err)
			}
			undoHistory(t, pc, "")
		})
	}
}

func TestUndoAfterDeviceRemoval(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	id := connectPeer(t, pc, nas, "nas", true)
	name := nas.Dirs.Home + "/file"
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	previous := pc.Dirs.Home + "/older"
	call(t, pc, "POST", "mkdir", fmt.Sprintf(`{"path":%q}`, previous), 204)
	cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Trash, Sources: []api.Location{{FS: id, Path: name}}})
	call(t, nas, "DELETE", "devices/"+pc.Identity.Key(), "", 204)
	if _, _, err := pc.net.connections.Connect(t.Context(), id, api.Connect{Code: nas.Identity.Begin(nil).Code}); err != nil {
		t.Fatal(err)
	}
	job := postJob(t, pc, "undo", nil)
	done := waitJob(t, pc, job.ID, api.Failed)
	if len(done.Errors) != 1 || done.Errors[0].Code != files.NotFound {
		t.Fatal(done)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("device history was retained", err)
	}
	if _, err := os.Stat(previous); err != nil {
		t.Fatal("older operation was reversed", err)
	}
	undoHistory(t, pc, "mkdir")
}

func TestOverwriteDoesNotUndoAnEarlierRemoteJob(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	id := connectPeer(t, pc, nas, "nas", true)
	remoteFile := nas.Dirs.Home + "/file"
	if err := os.WriteFile(remoteFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Trash, Sources: []api.Location{{FS: id, Path: remoteFile}}})
	src, dest := pc.Dirs.Home+"/a", pc.Dirs.Home+"/out"
	if err := os.Mkdir(dest, 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{src: "new", dest + "/a": "old"} {
		if err := os.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Copy, Conflicts: api.Overwrite,
		Sources: []api.Location{{Path: src}}, Dest: &api.Location{Path: dest}})
	undoHistory(t, pc, "copy")
	job := postJob(t, pc, "undo", nil)
	done := waitJob(t, pc, job.ID, api.Failed)
	if len(done.Errors) != 1 || done.Errors[0].Code != files.Unsupported {
		t.Fatal(done)
	}
	if _, err := os.Stat(remoteFile); !os.IsNotExist(err) {
		t.Fatal("remote trash reversed", err)
	}
	if b, err := os.ReadFile(dest + "/a"); err != nil || string(b) != "new" {
		t.Fatal("overwritten file changed", err)
	}
	undoHistory(t, pc, "trash")
	cleanJob(t, pc, "undo", nil)
	if _, err := os.Stat(remoteFile); err != nil {
		t.Fatal(err)
	}
}
