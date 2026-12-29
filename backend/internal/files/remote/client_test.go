package remote

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func serve(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	id, err := peer.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = id.ServerTLS()
	srv.StartTLS()
	t.Cleanup(srv.Close)
	client, err := peer.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := New(client, api.Peer{Key: id.Key(), Address: srv.Listener.Addr().String(), Ticket: "opaque"})
	t.Cleanup(func() { c.Close() })
	return c
}

func TestInterruptedRead(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Ticket opaque" || r.URL.Query().Get("path") != "/a + #?" {
			t.Error("wrong request")
		}
		switch r.Header.Get("Range") {
		case "":
			w.Header().Set("Content-Length", "6")
			fmt.Fprint(w, "abc")
		case "bytes=3-":
			w.Header().Set("Content-Range", "bytes 3-5/6")
			w.WriteHeader(206)
			fmt.Fprint(w, "def")
		default:
			fmt.Fprint(w, "changed")
		}
	})
	read := func(off int64) (string, error) {
		r, err := c.Open(t.Context(), "/a + #?", off)
		if err != nil {
			return "", err
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		return string(b), err
	}
	first, err := read(0)
	if first != "abc" || files.CodeOf(err) != files.Offline {
		t.Fatal(first, err)
	}
	tail, err := read(int64(len(first)))
	if err != nil || first+tail != "abcdef" {
		t.Fatal(tail, err)
	}
	if _, err := read(2); err == nil {
		t.Fatal("range silently ignored")
	}
}

func TestResumeUpload(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v1/partial":
			fmt.Fprint(w, `{"size":3}`)
		case "/v1/content":
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != "def" || q.Get("part") != "p" || q.Get("offset") != "3" || q.Get("size") != "6" || q.Get("mode") != "420" || q.Get("replace") != "1" {
				t.Error("bad resume")
			}
			w.WriteHeader(204)
		default:
			w.WriteHeader(409)
			fmt.Fprint(w, `{"error":{"code":"exists","path":"/file","message":"already exists"}}`)
		}
	})
	ctx := t.Context()
	n, err := c.Partial(ctx, "/file", "p")
	if err != nil || n != 3 {
		t.Fatal(n, err)
	}
	mode := uint32(0644)
	if err := c.Put(ctx, "/file", strings.NewReader("def"), files.PutOptions{Attributes: files.Attributes{Mode: &mode}, Part: "p", Size: 6, Offset: n, Replace: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx, "/file"); files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
}

func TestEarlyRefusal(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Expect") != "100-continue" {
			t.Error("body sent without permission")
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"error":{"code":"denied","message":"denied"}}`)
	})
	data := strings.Repeat("x", 1<<20)
	err := c.Put(t.Context(), "/file", strings.NewReader(data), files.PutOptions{Size: int64(len(data))})
	if files.CodeOf(err) != files.Denied {
		t.Fatal(err)
	}
}
