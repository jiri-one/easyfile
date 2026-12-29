package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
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
