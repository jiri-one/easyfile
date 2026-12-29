package main

import (
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func TestForget(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	id, err := peer.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	socket := dir + "/sock"
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 10)
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
		w.WriteHeader(204)
	})}
	go s.Serve(ln)
	defer s.Close()
	call := func(args ...string) error { return forget(append([]string{"--socket", socket}, args...)) }
	for _, value := range []string{".", "..", "/", "", strings.Repeat("x", 52)} {
		if call(value) == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	if call() == nil || call("--all", id.Key()) == nil || len(requests) != 0 {
		t.Fatal("invalid arguments reached the backend")
	}
	if err := call(id.Key()); err != nil || <-requests != "DELETE /v1/devices/"+id.Key() {
		t.Fatal("single removal", err)
	}
	if err := call("--all"); err != nil || <-requests != "DELETE /v1/devices" {
		t.Fatal("bulk removal", err)
	}
}
