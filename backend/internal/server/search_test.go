package server

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/search"
)

func TestSearch(t *testing.T) {
	s := testServer(t)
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
