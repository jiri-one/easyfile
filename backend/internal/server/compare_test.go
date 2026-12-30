package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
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

func TestCompare(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	a, b := t.TempDir(), t.TempDir()
	if err := os.WriteFile(a+"/note", []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	query := func(left, right, filter string) string {
		return fmt.Sprintf(`{"left":{"path":%q},"right":{"path":%q},"leaveOut":%q}`, left, right, filter)
	}
	w := call(t, s, "POST", "compare", query(a, b, ""), 200)
	if !w.Flushed || w.Header().Get("Content-Type") != "application/x-ndjson" ||
		!strings.Contains(w.Body.String(), `"path":"note","left":`) || !strings.Contains(w.Body.String(), `"done":{"same":0,"left":1,"right":0}`) {
		t.Fatal(w.Body)
	}
	w = call(t, s, "POST", "compare", query(a, b, `"bad`), 400)
	if w.Flushed || !strings.Contains(w.Body.String(), "leaveOut: ") {
		t.Fatal(w.Body)
	}
	if err := os.Mkdir(a+"/inside", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, b+"/alias"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{a, a + "/inside", b + "/alias", "relative"} {
		call(t, s, "POST", "compare", query(a, p, ""), 400)
	}
	call(t, s, "POST", "compare", query(b+"/missing", a, ""), 404)
	r := httptest.NewRequest("POST", "/v1/compare", strings.NewReader(query(a, b, "")))
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r.WithContext(WithMachine(r.Context(), "peer", nil)))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestChecksums(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	a := t.TempDir() + "/test"
	if err := os.WriteFile(a, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"paths":[%q,"relative",%q]}`, a, a+"-gone")
	w := call(t, s, "POST", "checksums", body, 200)
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	if len(lines) != 3 || lines[0] != `{"sha256":"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"}` ||
		!strings.Contains(lines[1], `"code":"invalid"`) || !strings.Contains(lines[2], `"code":"not_found"`) || !w.Flushed {
		t.Fatal(w.Body)
	}
	tooMany, _ := json.Marshal(map[string][]string{"paths": slices.Repeat([]string{a}, 1025)})
	call(t, s, "POST", "checksums", string(tooMany), 400)
	r := httptest.NewRequest("POST", "/v1/checksums", strings.NewReader(body))
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r.WithContext(WithMachine(r.Context(), "peer", &ticketFS{})))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestComparePeer(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	old := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", old)
	var batches, hashes, downloads atomic.Int32
	for route, count := range map[string]*atomic.Int32{"POST /v1/batch/list": &batches, "POST /v1/checksums": &hashes, "GET /v1/content": &downloads} {
		nas.Mux.HandleFunc(route, func(w http.ResponseWriter, r *http.Request) { count.Add(1); old.ServeHTTP(w, r) })
	}
	id := connectPeer(t, pc, nas, "nas", true)
	a, b := t.TempDir(), t.TempDir()
	for _, root := range []string{a, b} {
		for i := range 40 {
			sub := fmt.Sprintf("%s/%d", root, i)
			if err := os.Mkdir(sub, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sub+"/note", []byte("left"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(b+"/3/note", []byte("peer"), 0600); err != nil {
		t.Fatal(err)
	}
	q := api.Compare{Left: api.Location{Path: a}, Right: api.Location{FS: id, Path: b}, Content: true}
	for range 2 {
		raw, _ := json.Marshal(q)
		w := call(t, pc, "POST", "compare", string(raw), 200)
		if !strings.Contains(w.Body.String(), `"path":"3/note"`) || !strings.Contains(w.Body.String(), `"done":{"same":39,"left":40,"right":40}`) {
			t.Fatal(w.Body)
		}
		q.Left, q.Right = q.Right, q.Left
	}
	if batches.Load() < 6 || hashes.Load() < 2 || downloads.Load() != 0 {
		t.Fatal(batches.Load(), hashes.Load(), downloads.Load())
	}
}

type slowComparison struct{ slowFolder }

func (f slowComparison) Resolve(context.Context, api.Location) (files.FS, error) { return f, nil }

func TestCompareProgressAndDisconnect(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	disk := slowComparison{slowFolder{FS: s.Local, root: t.TempDir(), stopped: make(chan struct{})}}
	s.Resolver = disk
	srv := httptest.NewServer(s)
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 3 * time.Second
	body := fmt.Sprintf(`{"left":{"fs":"slow","path":%q},"right":{"path":%q}}`, disk.root, t.TempDir())
	resp, err := client.Post(srv.URL+"/v1/compare", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(resp.Body)
	if !lines.Scan() || !strings.Contains(lines.Text(), `"path":"first"`) || !lines.Scan() || !strings.Contains(lines.Text(), `"progress":{"files":1,"bytes":0}`) {
		resp.Body.Close()
		t.Fatal(lines.Text(), lines.Err())
	}
	resp.Body.Close()
	select {
	case <-disk.stopped:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("the walker did not stop")
	}
}

func TestComparePeerLinkAndAutomount(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	id := connectPeer(t, pc, nas, "nas", true)
	left, root, bin := t.TempDir(), t.TempDir(), t.TempDir()
	real, alias, table := root+"/data", root+"/alias", root+"/table"
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("data", alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real+"/note", []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	probe := "#!/bin/sh\n[ \"$1\" = -f ] && [ \"$2\" = \"$ROOT\" ] && : > \"$TABLE\"\n"
	if err := os.WriteFile(bin+"/stat", []byte(probe), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("ROOT", real)
	t.Setenv("TABLE", table)
	pc.Local.MountInfo, nas.Local.MountInfo = table, table
	for _, fs := range []string{api.Local, id} {
		for _, name := range []string{real, alias} {
			mount := "1 0 0:1 / " + real + " rw - autofs auto rw\n"
			if err := os.WriteFile(table, []byte(mount), 0600); err != nil {
				t.Fatal(err)
			}
			q := api.Compare{Left: api.Location{Path: left}, Right: api.Location{FS: fs, Path: name}}
			body, _ := json.Marshal(q)
			w := call(t, pc, "POST", "compare", string(body), 200)
			if !strings.Contains(w.Body.String(), `"path":"note"`) || !strings.Contains(w.Body.String(), `"done":`) {
				t.Fatal(q, w.Body)
			}
		}
	}
}

func TestComparePeerWithoutReal(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	old := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", old)
	nas.Mux.HandleFunc("GET /v1/stat", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, files.Details{Entry: files.Entry{Name: "data", Kind: files.Dir}})
	})
	id := connectPeer(t, pc, nas, "nas", true)
	q := api.Compare{Left: api.Location{Path: t.TempDir()}, Right: api.Location{FS: id, Path: t.TempDir() + "/data"}}
	body, _ := json.Marshal(q)
	w := call(t, pc, "POST", "compare", string(body), 409)
	if !strings.Contains(w.Body.String(), "update_needed") {
		t.Fatal(w.Body)
	}
}
