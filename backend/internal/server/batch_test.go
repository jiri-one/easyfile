package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/jobs"
)

func groupRequest(t *testing.T, s *Server, action string, items ...remote.BatchItem) []remote.BatchResult {
	t.Helper()
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(WithMachine(t.Context(), "peer", nil), "POST", "/v1/batch/"+action, bytes.NewReader(data))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var results []remote.BatchResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &results) != nil || len(results) != len(items) {
		t.Fatal(w.Code, w.Body.String())
	}
	return results
}

func TestBatchKeepsIndividualFolderResults(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	one := remote.BatchItem{Path: s.Dirs.Home + "/one", Mode: 0700}
	two := remote.BatchItem{Path: s.Dirs.Home + "/two", Mode: 0700}
	created := groupRequest(t, s, "mkdir", one, one, two)
	if !created[0].OK || files.CodeOf(created[1].Err()) != files.Exists || !created[2].OK {
		t.Fatal(created)
	}
	if err := os.WriteFile(one.Path+"/data", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for i := range 500 {
		if err := os.WriteFile(fmt.Sprintf("%s/%04d%s", two.Path, i, strings.Repeat("x", 180)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ls := groupRequest(t, s, "list", one, two)
	if len(ls[0].Entries) != 1 || ls[0].Entries[0].Name != "data" || !ls[1].Separate || len(ls[1].Entries) != 0 {
		t.Fatal(ls)
	}
	one.Mode, two.Mode = 0750, 0711
	one.Modified, two.Modified = 123000000000, 456000000000
	set := groupRequest(t, s, "attributes", one, two)
	for i, item := range []remote.BatchItem{one, two} {
		fi, err := os.Stat(item.Path)
		if err != nil || !set[i].OK || uint32(fi.Mode().Perm()) != item.Mode || fi.ModTime().UnixNano() != item.Modified {
			t.Fatal(fi, err, set)
		}
	}
}

func TestChangedFileInPeerBatch(t *testing.T) {
	for _, action := range []string{"get", "put"} {
		t.Run(action, func(t *testing.T) {
			pc, nas := testServer(t), testServer(t)
			defer pc.closeNetwork()
			defer pc.Jobs.Close()
			var grouped atomic.Bool
			mux := nas.Mux
			nas.Mux = http.NewServeMux()
			nas.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/batch/"+action {
					grouped.Store(true)
				}
				mux.ServeHTTP(w, r)
			})
			peer := connectPeer(t, pc, nas, "nas", true)
			from := api.Location{FS: api.Local, Path: pc.Dirs.Home}
			to := api.Location{FS: peer, Path: nas.Dirs.Home}
			if action == "get" {
				from, to = to, from
			}
			from.Path += "/tree"
			for dir, data := range map[string]string{from.Path: "new", to.Path + "/tree": "old"} {
				if err := os.MkdirAll(dir+"/merged", 0700); err != nil {
					t.Fatal(err)
				}
				for _, file := range []string{"changed", "sibling"} {
					if err := os.WriteFile(dir+"/merged/"+file, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, child := range []string{"one", "two"} {
				if err := os.Mkdir(from.Path+"/"+child, 0750); err != nil {
					t.Fatal(err)
				}
			}
			spec := api.JobSpec{Kind: api.Copy, Conflicts: api.Ask, Sources: []api.Location{from}, Dest: &to}
			job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, pc, job.ID, api.Asking)
			path := nas.Dirs.Home + "/tree/merged/changed"
			if err := os.WriteFile(path, []byte("edited"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := pc.Jobs.Action("", job.ID, "answer", api.Answer{Conflicts: api.Overwrite}); err != nil {
				t.Fatal(err)
			}
			done := waitJob(t, pc, job.ID, api.Done)
			if !grouped.Load() || done.ErrorCount != 1 {
				t.Fatal(grouped.Load(), done.Errors)
			}
			for name, want := range map[string]string{path: "edited", to.Path + "/tree/merged/sibling": "new"} {
				got, err := os.ReadFile(name)
				if err != nil || string(got) != want {
					t.Fatal(name, string(got), err)
				}
			}
			if action == "get" {
				data, err := os.ReadFile(to.Path + "/tree/merged/changed")
				if err != nil || string(data) != "old" {
					t.Fatal(string(data), err)
				}
			}
		})
	}
}

func TestLostBatchReplies(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	ordinary := nas.Mux
	nas.Mux = http.NewServeMux()
	var lost atomic.Int32
	nas.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/batch/") {
			rec := httptest.NewRecorder()
			ordinary.ServeHTTP(rec, r)
			if rec.Code != 200 {
				t.Error(rec.Code)
			}
			lost.Add(1)
			writeError(w, &files.Error{Code: files.Offline})
			return
		}
		ordinary.ServeHTTP(w, r)
	})
	dest := connectPeer(t, pc, nas, "nas", true)
	src := pc.Dirs.Home + "/tree"
	for i := range remote.BatchSize {
		dir := fmt.Sprintf("%s/%d", src, i)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir+"/data", []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: src}}, Dest: &api.Location{FS: dest, Path: nas.Dirs.Home}}
	job, err := pc.Jobs.Submit("", spec, "", pc.net.connections, jobs.Aliases{})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, pc, job.ID, api.Done)
	if lost.Load() != 3 || done.ErrorCount != 0 || done.Files.Done != done.Files.Total || done.Bytes.Done != 3*remote.BatchSize {
		t.Fatal(lost.Load(), done)
	}
	for i := range remote.BatchSize {
		data, err := os.ReadFile(fmt.Sprintf("%s/tree/%d/data", nas.Dirs.Home, i))
		if err != nil || string(data) != "new" {
			t.Fatal(string(data), err)
		}
	}
}
