package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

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
	c := New(api.Peer{Key: id.Key(), Address: srv.Listener.Addr().String(), Token: "opaque"})
	t.Cleanup(func() { c.Close() })
	return c
}

type closingConn struct {
	net.Conn
	closed *atomic.Bool
}

func (c closingConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	return c.Conn.Write(p)
}

func TestLostReply(t *testing.T) {
	var away atomic.Bool
	var stop context.CancelFunc
	for name, x := range map[string]struct {
		reply http.HandlerFunc
		lost  bool
		code  files.Code
	}{
		"refused": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"error":{"code":"offline","message":""}}`)
		}, false, files.Offline},
		"away":    {func(http.ResponseWriter, *http.Request) { away.Store(true) }, false, files.Offline},
		"dropped": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, true, files.Offline},
		"cut": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			fmt.Fprint(w, `{"id":`)
		}, true, files.Offline},
		"nonsense": {func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"id":"job","kind":"unknown"}`) }, true, files.Invalid},
		"stopped": {func(_ http.ResponseWriter, r *http.Request) {
			stop()
			<-r.Context().Done()
		}, true, files.Internal},
	} {
		for _, timeout := range []time.Duration{Timeout / 4, time.Hour} {
			t.Run(fmt.Sprint(name, "/", timeout), func(t *testing.T) {
				c := serve(t, func(w http.ResponseWriter, r *http.Request) {
					io.Copy(io.Discard, r.Body)
					x.reply(w, r)
				})
				c.transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
					if away.Load() {
						return nil, syscall.ECONNREFUSED
					}
					conn, err := dial(ctx, network, address)
					return closingConn{conn, &away}, err
				}
				var ctx context.Context
				ctx, stop = context.WithTimeout(t.Context(), timeout)
				defer stop()
				send := func() error {
					var job api.Job
					return c.JSON(ctx, "POST", "jobs", nil, api.JobSpec{}, &job)
				}
				err := send()
				if away.Load() {
					defer away.Store(false)
					err = send()
				}
				if Lost(err) != x.lost || files.CodeOf(err) != x.code {
					t.Fatal(Lost(err), err)
				}
			})
		}
	}
}

func TestCutReplyIsOffline(t *testing.T) {
	const entry = `{"name":"\u00e9","kind":"file","size":10,"modified":1,"mode":420}`
	const list = `{"path":"/","entries":[` + entry + `,` + entry + `],"space":{"free":1,"total":2}}`
	for endpoint, reply := range map[string]string{
		"list":      list,
		"list ":     string(Pack([]byte(list))),
		"stats":     `[{"details":{"entry":` + entry + `,"inode":5}},{"error":{"code":"denied","message":"no"}}]`,
		"batch/get": `[{"ok":true,"data":"YWJj"},{"error":{"code":"denied","message":"no"}}]`,
	} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			n, _ := strconv.Atoi(r.URL.Query().Get("n"))
			if reply[0] != '{' && reply[0] != '[' {
				w.Header().Set("Content-Encoding", Packed)
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(reply)))
			io.WriteString(w, reply[:n])
			w.(http.Flusher).Flush()
			if r.URL.Query().Has("silent") {
				<-r.Context().Done()
			}
			panic(http.ErrAbortHandler)
		})
		c.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dial(ctx, network, addr)
			if err == nil {
				conn.(*Conn).limit = 200 * time.Millisecond
			}
			return conn, err
		}
		var wg sync.WaitGroup
		for n := range len(reply) {
			for _, q := range []url.Values{{"n": {strconv.Itoa(n)}}, {"n": {strconv.Itoa(n)}, "silent": {""}}} {
				wg.Go(func() {
					var out any = new([]BatchResult)
					switch endpoint {
					case "list", "list ":
						out = new(api.Listing)
					case "stats":
						out = new([]api.StatResult)
					}
					if err := c.JSON(t.Context(), "GET", endpoint, q, nil, out); files.CodeOf(err) != files.Offline {
						t.Error(endpoint, reply[:n], q, err)
					}
				})
			}
		}
		wg.Wait()
	}
}

func TestInterruptedRead(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer opaque" || r.URL.Query().Get("path") != "/a + #?" {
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
			if err != nil || string(body) != "def" || q.Get("part") != "p" ||
				q.Get("offset") != "3" || q.Get("size") != "6" || q.Get("mode") != "420" ||
				q.Get("replace") != "*" || q.Get("sync") != "1" {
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
	options := files.PutOptions{
		Attributes: files.Attributes{Mode: &mode}, Part: "p", Size: 6, Offset: n, Replace: true, Sync: true,
	}
	if err := c.Put(ctx, "/file", strings.NewReader("def"), options); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx, "/file", 0777); files.CodeOf(err) != files.Exists {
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

func TestListingAcceptsOnlySingleNames(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", "a\x00b", "\U0010ff00.", "good", "a\U0010ffff"} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			entry := files.Entry{Name: name, Kind: files.Dir}
			detail := files.Details{Entry: entry}
			switch r.URL.Path {
			case "/v1/list":
				json.NewEncoder(w).Encode(api.Listing{Path: "/box", Entries: []files.Entry{entry}})
			case "/v1/stat":
				json.NewEncoder(w).Encode(detail)
			case "/v1/stats":
				json.NewEncoder(w).Encode([]api.StatResult{{Details: &detail}})
			case "/v1/trash":
				json.NewEncoder(w).Encode([]api.Trashed{{Name: name}})
			}
		})
		ctx := t.Context()
		list, a := c.Listing(ctx, "/box")
		_, b := c.Stat(ctx, "/box/file")
		_, d := c.Stats(ctx, []string{"/box/file"})
		_, e := c.ListTrash(ctx)
		valid := name == "good" || name == "a\U0010ffff"
		for _, err := range []error{a, b, d, e} {
			if valid && err != nil || !valid && files.CodeOf(err) != files.Invalid {
				t.Fatalf("name %q, error %v", name, err)
			}
		}
		if !valid && len(list.Entries) != 0 {
			t.Fatal("returned bad entries")
		}
	}
}

func TestOversizedReply(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "134217729")
		fmt.Fprint(w, `{"path":"/box","entries":[]}`)
	})
	if _, err := c.Listing(t.Context(), "/box"); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
}

func TestChunkedReplyLimit(t *testing.T) {
	for _, body := range []string{"{ }", "{ } ", "    {}"} {
		resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}
		err := decodeReply(resp, &api.Listing{}, 3)
		if len(body) == 3 && err != nil || len(body) > 3 && files.CodeOf(err) != files.Invalid {
			t.Fatalf("reply %q, error %v", body, err)
		}
	}
}

func TestPackedReplyLimit(t *testing.T) {
	const hollow = "\x28\xb5\x2f\xfd\x00\x38\x01\x00\x00"
	body := strings.Repeat(hollow, 10) + string(Pack([]byte("{}")))
	for _, missing := range []int{0, 1} {
		packed := io.NopCloser(strings.NewReader(body))
		resp := &http.Response{Body: Unpack(packed, int64(len(body)-missing)), ContentLength: -1}
		// A reply that looks cut off would be requested for ever.
		if err := decodeReply(resp, &api.Listing{}, 1<<20); missing == 0 && err != nil || missing > 0 && files.CodeOf(err) != files.Invalid {
			t.Fatal(missing, err)
		}
	}
}

func TestReplyItemLimits(t *testing.T) {
	for _, test := range []struct {
		name, prefix, suffix string
		limit                int
		reply                any
	}{
		{"stats", "[", "]", files.MaxStats, &[]api.StatResult{}},
		{"conflicts", `{"conflicts":[`, "]}", 1000, &api.Job{}},
		{"errors", `{"errors":[`, "]}", 101, &api.Job{}},
		{"places", "[", "]", 1 << 14, &[]api.Place{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, n := range []int{test.limit, test.limit + 1} {
				body := test.prefix + strings.Repeat("{},", n-1) + "{}" + test.suffix
				resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), ContentLength: -1}
				err := decodeReply(resp, test.reply, 1<<20)
				if n == test.limit && err != nil || n > test.limit && files.CodeOf(err) != files.Invalid {
					t.Fatalf("%d items, error %v", n, err)
				}
			}
		})
	}
}

func TestEntriesNeedTraffic(t *testing.T) {
	const entry = `{"name":"a","kind":"","size":0,"modified":0,"mode":0}`
	for _, item := range []string{entry, "{}"} {
		list := `{"entries":[` + strings.Repeat(item+",", 9999) + item + `]}`
		for body, reply := range map[string]any{list: &api.Listing{}, `[{"data":"QQ=="},` + list + `]`: &[]BatchResult{}} {
			for _, size := range []int64{-1, int64(len(body))} {
				resp := &http.Response{Body: io.NopCloser(strings.NewReader(body)), ContentLength: size}
				if err := decodeReply(resp, reply, 1<<20); (err == nil) != (item == entry) {
					t.Errorf("%T of %s with length %d: %v", reply, item, size, err)
				}
			}
		}
	}
}

func TestSmallReplyLimit(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, strings.Repeat(" ", 1<<20)+"{}")
	})
	if _, err := c.Space(t.Context(), "/"); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
}

func TestBadSource(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body) })
	bad := iotest.ErrReader(syscall.EIO)
	err := c.Put(t.Context(), "/bad", bad, files.PutOptions{Size: 1})
	if files.CodeOf(err) != files.Internal || !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
}

func TestSourceErrorAfterEarlyReply(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.NewResponseController(w).SetReadDeadline(time.Now())
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, `{"error":{"code":"offline","message":"no data"}}`)
	})
	source, disk := io.Pipe()
	c.observe = func(error) { disk.CloseWithError(syscall.EIO) }
	if err := c.Put(t.Context(), "/file", source, files.PutOptions{Size: 1}); !errors.Is(err, syscall.EIO) {
		t.Fatal(err)
	}
}

func TestRepeatedInterruptions(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "10")
		fmt.Fprint(w, "12345")
	})
	for i, want := range []files.Code{files.Offline, files.Offline, files.Internal, files.Offline} {
		f, err := c.Open(t.Context(), "/file", 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, f)
		f.Close()
		if files.CodeOf(err) != want {
			t.Fatal(i, err)
		}
	}
}

func TestReplyValueLimit(t *testing.T) {
	for _, field := range []string{"path", "extra"} {
		body := `{"entries":[],"` + field + `":"` + strings.Repeat("x", 1<<20+5) + `"}`
		for _, size := range []int64{-1, int64(len(body))} {
			r := &http.Response{Body: io.NopCloser(strings.NewReader(body)), ContentLength: size}
			var list api.Listing
			if err := decodeReply(r, &list, 128<<20); files.CodeOf(err) != files.Invalid {
				t.Errorf("field %s, length %d, error %v", field, size, err)
			}
		}
	}
	r := &http.Response{Body: http.NoBody, ContentLength: 16<<20 + 1}
	var job api.Job
	if err := decodeReply(r, &job, replySize(&job)); files.CodeOf(err) != files.Invalid {
		t.Error("job reply limit", err)
	}
}
