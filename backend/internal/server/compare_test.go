package server

import (
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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
