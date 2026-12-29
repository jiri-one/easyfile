package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/search"
)

func TestSearch(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	root := t.TempDir()
	if err := os.Mkdir(root+"/sub", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/sub/notes", []byte("Needle"), 0600); err != nil {
		t.Fatal(err)
	}
	q := fmt.Sprintf(`{"path":%q,"text":{"pattern":"needle"}}`, root)
	w := call(t, s, "POST", "search", q, 200)
	if !w.Flushed || w.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatal("expected streaming response")
	}
	lines := strings.Split(strings.TrimSpace(w.Body.String()), "\n")
	var hit, summary search.Result
	if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &hit) != nil ||
		json.Unmarshal([]byte(lines[1]), &summary) != nil || hit.Found == nil || hit.Match == nil ||
		hit.Path != root+"/sub/notes" || hit.Line != 1 || !strings.Contains(lines[0], `"offset":0`) ||
		summary.Done == nil || summary.Done.Files != 1 {
		t.Fatal(w.Body)
	}
	for _, field := range []string{"name", "text"} {
		bad := fmt.Sprintf(`{"path":%q,%q:{"pattern":"[","regexp":true}}`, root, field)
		w := call(t, s, "POST", "search", bad, 400)
		if w.Flushed || !strings.Contains(w.Body.String(), field+": ") {
			t.Fatal(w.Body)
		}
	}
	call(t, s, "POST", "search", fmt.Sprintf(`{"path":%q}`, root+"/missing"), 404)
	call(t, s, "POST", "search", `{"path":"relative"}`, 400)
}

func TestSearchPeer(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	place := connectPeer(t, pc, nas, "nas", true)
	root := t.TempDir()
	if err := os.WriteFile(root+"/remote", []byte("first\nPřehled"), 0600); err != nil {
		t.Fatal(err)
	}
	query := fmt.Sprintf(`{"fs":%q,"path":%q,"text":{"pattern":"prehled"}}`, place, root)
	w := call(t, pc, "POST", "search", query, 200)
	if !strings.Contains(w.Body.String(), `"line":2,"offset":6`) ||
		!strings.Contains(w.Body.String(), `"done":{"files":1,"unreadable":0}`) {
		t.Fatal(w.Body)
	}
	bad := fmt.Sprintf(`{"fs":%q,"path":%q,"name":{"pattern":"[","regexp":true}}`, place, root)
	call(t, pc, "POST", "search", bad, 400)
}

func TestSearchMappedFolder(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	base := t.TempDir()
	root, alias := base+"/disk/share", base+"/mount/share"
	if err := os.MkdirAll(root+"/nested", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base+"/disk", base+"/mount"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/nested/hit", []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	pc.Dirs.MountInfo = base + "/mounts"
	mapping := "1 0 0:1 / " + alias + " rw - nfs4 127.0.0.1:" + root + " rw\n"
	if err := os.WriteFile(pc.Dirs.MountInfo, []byte(mapping), 0600); err != nil {
		t.Fatal(err)
	}
	// The folder is visible only to a search running on the peer.
	pc.Local.MountInfo = base + "/local-mounts"
	hidden := "2 0 0:2 / " + alias + "/nested rw - autofs auto rw\n"
	if err := os.WriteFile(pc.Local.MountInfo, []byte(hidden), 0600); err != nil {
		t.Fatal(err)
	}
	connectPeer(t, pc, nas, "nas", true)
	query := fmt.Sprintf(`{"path":%q,"name":{"pattern":"hit"}}`, alias)
	w := call(t, pc, "POST", "search", query, 200)
	if !strings.Contains(w.Body.String(), alias+"/nested/hit") || strings.Contains(w.Body.String(), root) {
		t.Fatal(w.Body)
	}
}

type slowFolder struct {
	files.FS
	root    string
	stopped chan struct{}
}

func (f slowFolder) Resolve(context.Context, api.Location) (files.FS, error) { return f, nil }

func (f slowFolder) List(ctx context.Context, p string) ([]files.Entry, error) {
	if p == f.root {
		return []files.Entry{{Name: "first", Kind: files.File}, {Name: "slow", Kind: files.Dir}}, nil
	}
	<-ctx.Done()
	close(f.stopped)
	return nil, ctx.Err()
}

func TestSearchStreamsAndStopsAtDisconnect(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	fs := slowFolder{FS: s.Local, root: t.TempDir(), stopped: make(chan struct{})}
	s.Resolver = fs
	server := httptest.NewServer(s)
	defer server.Close()
	client := server.Client()
	client.Timeout = 2 * time.Second
	start := time.Now()
	q := fmt.Sprintf(`{"fs":"slow","path":%q,"kind":"file"}`, fs.root)
	response, err := client.Post(server.URL+"/v1/search", "application/json", strings.NewReader(q))
	if err != nil {
		t.Fatal(err)
	}
	headers := time.Since(start)
	first, err := bufio.NewReader(response.Body).ReadString('\n')
	elapsed := time.Since(start)
	disconnect := time.Now()
	response.Body.Close()
	if err != nil || !strings.Contains(first, `"name":"first"`) {
		t.Fatalf("%q: %v", first, err)
	}
	select {
	case <-fs.stopped:
		t.Logf("headers %s, first result %s, cancellation %s", headers, elapsed, time.Since(disconnect))
	case <-time.After(100 * time.Millisecond):
		t.Fatal("search continued after disconnect")
	}
}

func TestLargeSearchLine(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.closeNetwork()
	defer pc.Jobs.Close()
	original := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", original)
	nas.Mux.HandleFunc("POST /v1/search", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, strings.Repeat(" ", 1<<20)+`{"done":{"files":0}}`)
	})
	id := connectPeer(t, pc, nas, "nas", true)
	f, err := pc.Resolve(t.Context(), api.Location{FS: id, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := peerSearch(t.Context(), f.(*remote.Client), api.Search{}, "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := <-ch; ok {
		t.Fatal("oversized search result accepted")
	}
}
