package connections

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func serveMachine(t *testing.T, server *peer.Identity, offline *atomic.Bool) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/pair" {
			var join peer.Join
			if err := json.NewDecoder(r.Body).Decode(&join); err != nil {
				t.Error(err)
				return
			}
			token, _, err := server.Accept(join)
			if err != nil {
				t.Error(err)
				return
			}
			json.NewEncoder(w).Encode(peer.Welcome{Name: "Desk", Token: token})
			return
		}
		if offline != nil && offline.Load() {
			w.WriteHeader(502)
			w.Write([]byte(`{"error":{"code":"offline"}}`))
			return
		}
		if _, err := server.Authorize(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err != nil {
			t.Error("an untrusted server received a request")
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"unauthorized"}}`))
			return
		}
		json.NewEncoder(w).Encode(api.Info{API: api.Version})
	}))
	s.TLS = server.ServerTLS()
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

func TestRediscoverPairedMachine(t *testing.T) {
	for _, same := range []bool{false, true} {
		id, err := peer.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		first := serveMachine(t, id, nil)
		next := id
		if !same {
			next, err = peer.Load(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
		}
		second := serveMachine(t, next, nil)
		old, addr := first.Listener.Addr().String(), second.Listener.Addr().String()
		d := config.Dirs{Home: t.TempDir(), Config: t.TempDir()}
		pc, err := peer.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		join := func() peer.Join { return peer.Join{Name: "pc", Machine: pc.Key()} }
		load := func() *Manager {
			m, err := Load(d, join, func(api.Event) {})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			return m
		}
		m := load()
		var calls atomic.Int32
		m.lookup = func(ctx context.Context, key, address string) string {
			if key != id.Key() || address != old {
				t.Error("wrong query")
			}
			calls.Add(1)
			return addr
		}
		stored, err := m.Store("", api.Connection{Address: old, Kind: api.EasyFile, Name: "nas"})
		if err != nil {
			t.Fatal(err)
		}
		ctx := t.Context()
		if _, _, err = m.Connect(ctx, stored.ID, api.Connect{}); files.CodeOf(err) != files.NeedsCode {
			t.Fatal(err)
		}
		_, f, err := m.Connect(ctx, stored.ID, api.Connect{Code: id.Begin(nil).Code})
		if err != nil || calls.Load() != 0 {
			t.Fatal(err, calls.Load())
		}
		first.Close()
		c := f.(*remote.Client)
		_, err = c.Info(ctx)
		if calls.Load() != 1 {
			t.Fatal("missing discovery")
		}
		if same {
			if err != nil || c.WithTicket(api.Ticket{}).Address != addr || load().List()[0].Address != addr {
				t.Fatal(err)
			}
			if _, err = c.Info(ctx); err != nil || calls.Load() != 1 {
				t.Fatal(err, calls.Load())
			}
		} else if files.CodeOf(err) != files.Offline || load().List()[0].Address != old ||
			m.List()[0].State != api.Offline {
			t.Fatal("accepted wrong machine", err)
		}
	}
}

func TestPairingSavedForEveryFolderBeforeInfo(t *testing.T) {
	pc, err := peer.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server, err := peer.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var offline atomic.Bool
	s := serveMachine(t, server, &offline)
	d := config.Dirs{Home: t.TempDir(), Config: t.TempDir()}
	load := func() *Manager {
		m, err := Load(d, func() peer.Join { return peer.Join{Name: "pc", Machine: pc.Key()} }, func(api.Event) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		return m
	}
	m := load()
	for _, name := range []string{"home", "shared"} {
		c, err := m.Store("", api.Connection{
			Address: s.Listener.Addr().String(), Kind: api.EasyFile, Name: name, Path: "/" + name,
		})
		if err != nil {
			t.Fatal(err)
		}
		offline.Store(name == "shared")
		_, _, err = m.Connect(t.Context(), c.ID, api.Connect{Code: server.Begin(nil).Code})
		if offline.Load() && files.CodeOf(err) != files.Offline || !offline.Load() && err != nil {
			t.Fatal(err)
		}
	}
	offline.Store(false)
	for _, mgr := range []*Manager{m, load()} {
		for _, c := range mgr.List() {
			_, f, err := mgr.Connect(t.Context(), c.ID, api.Connect{})
			if err != nil {
				t.Fatal(c.Name, err)
			}
			if _, err := f.(*remote.Client).Info(t.Context()); err != nil {
				t.Fatal(c.Name, err)
			}
		}
	}
}
