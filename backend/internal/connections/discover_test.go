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

func TestRediscoverPairedMachine(t *testing.T) {
	for _, same := range []bool{false, true} {
		id, err := peer.Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		serve := func(id *peer.Identity) *httptest.Server {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/pair" {
					var join peer.Join
					if err := json.NewDecoder(r.Body).Decode(&join); err != nil {
						t.Error(err)
					}
					token, _, err := id.Accept(join)
					if err != nil {
						t.Error(err)
					}
					json.NewEncoder(w).Encode(peer.Welcome{Token: token})
					return
				}
				if _, err := id.Authorize(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); err != nil {
					t.Error("an untrusted server received a request")
					w.WriteHeader(401)
					return
				}
				json.NewEncoder(w).Encode(api.Info{API: api.Version})
			}))
			srv.TLS = id.ServerTLS()
			srv.StartTLS()
			t.Cleanup(srv.Close)
			return srv
		}
		first := serve(id)
		next := id
		if !same {
			next, err = peer.Load(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
		}
		second := serve(next)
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
