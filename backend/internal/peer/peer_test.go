package peer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func load(t *testing.T, dir string) *Identity {
	t.Helper()
	id, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPair(t *testing.T) {
	dir := t.TempDir()
	server := load(t, dir)
	client := load(t, t.TempDir())
	var old Proof
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p Proof
		if r.URL.Path == "/v1/pair" {
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				t.Error(err)
			}
			reply, _, err := server.Accept(r.TLS, "nas", p)
			if err != nil {
				http.Error(w, "", 409)
				return
			}
			old = p
			json.NewEncoder(w).Encode(reply)
			return
		}
		if !server.Recognize(Key(r.TLS)) {
			w.WriteHeader(401)
			return
		}
		if _, _, err := server.Accept(r.TLS, "nas", old); err == nil {
			t.Error("accepted reused proof")
		}
	}))
	srv.TLS = server.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	address := srv.Listener.Addr().String()
	pair := func(code string) (string, error) { return client.Pair(t.Context(), address, "phone", code) }
	code := server.Begin(nil).Code
	for range 5 {
		if _, err := pair("wrong"); files.CodeOf(err) != files.WrongCode {
			t.Fatal(err)
		}
	}
	if _, err := pair(code); err == nil || server.Pairing() {
		t.Fatal("attempt limit ignored")
	}
	code = server.Begin(nil).Code
	pin, err := pair(strings.ToLower(code))
	if err != nil || pin != server.Key() {
		t.Fatal(err)
	}
	if _, err = pair(code); err == nil {
		t.Fatal("reused code")
	}
	if client.Recognize(pin) || !server.Recognize(client.Key()) {
		t.Fatal("wrong pairing direction")
	}
	again := load(t, dir)
	if again.Key() != pin || !again.Recognize(client.Key()) || again.Devices()[0].Name != "phone" {
		t.Fatal("lost pairing")
	}
	server.mu.Lock()
	server.pairing = api.Pairing{Code: code, Expires: time.Now().Add(time.Minute).UnixNano()}
	server.mu.Unlock()
	get := func(key string) (int, error) {
		tr := &http.Transport{TLSClientConfig: client.ClientTLS(key)}
		defer tr.CloseIdleConnections()
		r, _ := http.NewRequestWithContext(context.Background(), "GET", srv.URL, nil)
		res, err := tr.RoundTrip(r)
		if err != nil {
			return 0, err
		}
		res.Body.Close()
		return res.StatusCode, nil
	}
	if n, err := get(pin); err != nil || n != 200 {
		t.Fatal(n, err)
	}
	if _, err := get(client.Key()); files.CodeOf(err) != files.HostKeyChanged {
		t.Fatal(err)
	}
	if err := server.Forget(client.Key()); err != nil {
		t.Fatal(err)
	}
	if n, err := get(pin); n != 401 || err != nil {
		t.Fatal(n, err)
	}
}

func TestTickets(t *testing.T) {
	dir := t.TempDir()
	id := load(t, dir)
	key := load(t, t.TempDir()).Key()
	base := t.TempDir()
	if err := os.Mkdir(base+"/in", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+"/outside", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", base+"/in/link"); err != nil {
		t.Fatal(err)
	}
	tok, err := id.Issue("owner", api.TicketRequest{Paths: []string{base + "/in"}, Rights: api.Read, Holder: key})
	if err != nil {
		t.Fatal(err)
	}
	id = load(t, dir)
	if _, err := id.Authorize(id.Key(), tok.Ticket); err == nil {
		t.Fatal("wrong holder")
	}
	a, err := id.Authorize(key, tok.Ticket)
	if err != nil || a.Rights != api.Read {
		t.Fatal(err)
	}
	if _, _, err := a.Root(base + "/in/../outside"); err == nil {
		t.Fatal("unconfined path")
	}
	root, p, err := a.Root(base + "/in/link")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if _, err := root.Open(p); err == nil {
		t.Fatal("unconfined link")
	}
	if err := os.Rename(base+"/in", base+"/was"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(base, base+"/in"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Root(base + "/in/outside"); err == nil {
		t.Fatal("replaced directory")
	}
	if id.Revoke(key, tok.ID) == nil {
		t.Fatal("wrong issuer")
	}
	if err := id.Revoke("owner", tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = load(t, dir).Authorize(key, tok.Ticket); err == nil {
		t.Fatal("still valid")
	}
}
