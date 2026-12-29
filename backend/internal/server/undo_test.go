package server

import (
	"encoding/json"
	"net/url"
	"os"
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
	undoHistory(t, nas, "")
}
