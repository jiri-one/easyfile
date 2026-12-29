package peer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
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

func TestJoinCode(t *testing.T) {
	id := load(t, t.TempDir())
	var calls atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var p Join
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		token, _, err := id.Accept(p)
		if err != nil {
			w.WriteHeader(409)
			return
		}
		json.NewEncoder(w).Encode(Welcome{Name: "nas", Token: token})
	}))
	srv.TLS = id.ServerTLS()
	srv.StartTLS()
	defer srv.Close()
	address := srv.Listener.Addr().String()
	machine := load(t, t.TempDir()).Key()
	pair := func(code string) (api.Peer, error) {
		join := Join{Machine: machine, Name: "phone", Code: code}
		target, _, err := Pair(t.Context(), api.Peer{Address: address}, join)
		return target, err
	}
	code := id.Begin(nil).Code
	if len(code) != 19 {
		t.Fatal("wrong code length")
	}
	otherCode := load(t, t.TempDir()).Begin(nil).Code
	if _, err := pair(otherCode); files.CodeOf(err) != files.WrongCode || calls.Load() != 0 {
		t.Fatal("wrong machine received join request")
	}
	other := "A"
	if code[len(code)-1] == 'A' {
		other = "B"
	}
	for range 5 {
		if _, err := pair(code[:len(code)-1] + other); files.CodeOf(err) != files.WrongCode {
			t.Fatal(err)
		}
	}
	if _, err := pair(code); err == nil {
		t.Fatal("accepted after five mistakes")
	}
	code = id.Begin(nil).Code
	id.mu.Lock()
	id.pairing.Expires = time.Now().Add(-time.Second).UnixNano()
	id.mu.Unlock()
	if _, err := pair(code); err == nil {
		t.Fatal("expired code accepted")
	}
	code = id.Begin(nil).Code
	target, err := pair(strings.ToLower(strings.ReplaceAll(code, "-", " ")))
	if err != nil || target.Key != id.Key() {
		t.Fatal(err)
	}
	if _, err = pair(code); err == nil {
		t.Fatal("reused code")
	}
	a, err := id.Authorize(target.Token)
	if err != nil || a.Subject != id.Devices()[0].ID || a.ID != "" {
		t.Fatal(err)
	}
}

func TestTokenValidation(t *testing.T) {
	dir := t.TempDir()
	id := load(t, dir)
	token, d, err := id.Accept(Join{Name: "phone", Machine: otherKey(t), Code: id.Begin(nil).Code})
	if err != nil {
		t.Fatal(err)
	}
	other := load(t, t.TempDir())
	if _, err := other.Authorize(token); err == nil {
		t.Fatal("other server accepted device")
	}
	for _, test := range []struct {
		name      string
		algorithm jwt.SigningMethod
		secret    any
		issuer    string
	}{
		{"wrong secret", jwt.SigningMethodHS256, other.state.Secret, id.Key()},
		{"wrong issuer", jwt.SigningMethodHS256, id.state.Secret, other.Key()},
		{"unsigned", jwt.SigningMethodNone, jwt.UnsafeAllowNoneSignatureType, id.Key()},
	} {
		claims := jwt.RegisteredClaims{Subject: d.ID, Issuer: test.issuer, IssuedAt: jwt.NewNumericDate(time.Now())}
		bad, err := jwt.NewWithClaims(test.algorithm, claims).SignedString(test.secret)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = id.Authorize(bad); err == nil {
			t.Error(test.name)
		}
	}
	req := api.TicketRequest{Paths: []string{"/srv/data"}, Rights: api.Read}
	ticket, err := id.Issue(d.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(ticket.Token, ".")
	parts[1] = strings.Split(token, ".")[1]
	if _, err = id.Authorize(strings.Join(parts, ".")); err == nil {
		t.Fatal("modified payload")
	}
	id = load(t, dir)
	a, err := id.Authorize(ticket.Token)
	if err != nil || a.Subject != d.ID || a.Rights != api.Read ||
		a.ID != ticket.ID || !a.Paths[req.Paths[0]] {
		t.Fatal("ticket lost on restart")
	}
	if err = id.Revoke(d.ID, ticket.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = id.Authorize(ticket.Token); err == nil {
		t.Fatal("revoked ticket still works")
	}
	second, err := id.Issue(d.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	if err = id.Forget(d.ID); err != nil {
		t.Fatal(err)
	}
	id = load(t, dir)
	for _, tok := range []string{token, second.Token} {
		if _, err = id.Authorize(tok); err == nil {
			t.Fatal("removed device still works")
		}
	}
}

func TestTicketSizeIndependentOfSelection(t *testing.T) {
	dir := t.TempDir()
	id := load(t, dir)
	_, d, err := id.Accept(Join{Name: "phone", Machine: otherKey(t), Code: id.Begin(nil).Code})
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 20000)
	for i := range paths {
		paths[i] = fmt.Sprintf("/share/document-%d", i)
	}
	ticket, err := id.Issue(d.ID, api.TicketRequest{Paths: paths, Rights: api.Read})
	if err != nil {
		t.Fatal(err)
	}
	if len(ticket.Token) > 1024 {
		t.Fatalf("ticket has %d bytes", len(ticket.Token))
	}
	a, err := load(t, dir).Authorize(ticket.Token)
	if err != nil || len(a.Paths) != len(paths) {
		t.Fatal("lost selection after restart", err)
	}
}

func otherKey(t *testing.T) string {
	t.Helper()
	return load(t, t.TempDir()).Key()
}

func TestDeviceClockMovesBack(t *testing.T) {
	id := load(t, t.TempDir())
	d := api.Device{ID: otherKey(t), Paired: time.Now().Add(time.Hour).UnixNano()}
	id.state.Devices = []api.Device{d}
	token, err := id.sign(d.ID, claims{Paired: d.Paired})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := id.Authorize(token); err != nil {
		t.Fatal(err)
	}
}

func TestResetEndsGrantsEvenWhenSavingFails(t *testing.T) {
	dir := t.TempDir()
	id := load(t, dir)
	machine := otherKey(t)
	token, d, err := id.Accept(Join{Name: "pc", Machine: machine, Code: id.Begin(nil).Code})
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := id.Issue(d.ID, api.TicketRequest{Paths: []string{"/shared"}, Rights: api.Read})
	if err != nil {
		t.Fatal(err)
	}
	device, err := id.Authorize(token)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := id.Authorize(ticket.Token)
	if err != nil {
		t.Fatal(err)
	}
	code := id.Begin(nil).Code
	before, secret, path := id.Key(), id.state.Secret, id.path
	id.path = dir
	if err := id.Reset(); err == nil || id.Key() != before || len(id.Devices()) != 0 {
		t.Fatal("failed reset changed the key or kept devices", err)
	}
	if device.Context.Err() == nil || grant.Context.Err() == nil {
		t.Fatal("failed reset left sessions active")
	}
	if _, _, err := id.Accept(Join{Name: "pc", Machine: machine, Code: code}); err == nil {
		t.Fatal("old pairing code accepted")
	}
	id.path = path
	if err := id.Reset(); err != nil {
		t.Fatal(err)
	}
	after := load(t, dir)
	if bytes.Equal(secret, after.state.Secret) || after.Key() == before || len(after.state.Tickets) != 0 {
		t.Fatal("reset did not persist")
	}
}

func TestRevocationSurvivesFailedSaveAndRetry(t *testing.T) {
	for _, forget := range []bool{false, true} {
		dir := t.TempDir()
		id := load(t, dir)
		token, d, err := id.Accept(Join{Name: "pc", Machine: otherKey(t), Code: id.Begin(nil).Code})
		if err != nil {
			t.Fatal(err)
		}
		ticket, err := id.Issue(d.ID, api.TicketRequest{Paths: []string{"/shared"}, Rights: api.Read})
		if err != nil {
			t.Fatal(err)
		}
		device, err := id.Authorize(token)
		if err != nil {
			t.Fatal(err)
		}
		grant, err := id.Authorize(ticket.Token)
		if err != nil {
			t.Fatal(err)
		}
		remove := func() error {
			if forget {
				return id.Forget(d.ID)
			}
			return id.Revoke(d.ID, ticket.ID)
		}
		path := id.path
		id.path = dir
		if err := remove(); err == nil {
			t.Fatal("missing save error")
		}
		if grant.Context.Err() == nil || (device.Context.Err() != nil) != forget {
			t.Fatal("wrong session after revocation", forget)
		}
		check := func(id *Identity) {
			t.Helper()
			if _, err := id.Authorize(ticket.Token); err == nil {
				t.Fatal("ticket accepted")
			}
			if _, err := id.Authorize(token); (err != nil) != forget {
				t.Fatal("device state", forget, err)
			}
		}
		check(id)
		id.path = path
		if err := remove(); err != nil {
			t.Fatal(err)
		}
		check(load(t, dir))
	}
}

func TestPairingAgainRevokesOnlyThisDevicesTickets(t *testing.T) {
	dir := t.TempDir()
	id := load(t, dir)
	first, other := otherKey(t), otherKey(t)
	pair := func(machine string) {
		t.Helper()
		_, _, err := id.Accept(Join{Name: "pc", Machine: machine, Code: id.Begin(nil).Code})
		if err != nil {
			t.Fatal(err)
		}
	}
	issue := func(machine string) api.Ticket {
		t.Helper()
		ticket, err := id.Issue(machine, api.TicketRequest{Paths: []string{"/shared"}, Rights: api.Read})
		if err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	pair(first)
	pair(other)
	old, keep := issue(first), issue(other)
	access, err := id.Authorize(old.Token)
	if err != nil {
		t.Fatal(err)
	}
	pair(first)
	if access.Context.Err() == nil {
		t.Fatal("old session still open")
	}
	for _, machine := range []*Identity{id, load(t, dir)} {
		if _, err := machine.Authorize(old.Token); err == nil {
			t.Fatal("old grant still valid")
		}
		if _, err := machine.Authorize(keep.Token); err != nil {
			t.Fatal(err)
		}
	}
}
