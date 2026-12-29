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
