package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	d := t.TempDir()
	s, err := New(config.Dirs{
		Home: d, Data: d + "/data", Config: d + "/cfg", State: d + "/state", Socket: d + "/socket",
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func call(t *testing.T, s *Server, method, endpoint, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/v1/"+endpoint, strings.NewReader(body))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", method, endpoint, w.Code, w.Body.String())
	}
	return w
}
func TestFiles(t *testing.T) {
	s := testServer(t)
	d := s.Dirs.Home + "/files"
	p := d + "/a"
	loc := func(path string) string { return fmt.Sprintf(`{"path":%q}`, path) }
	call(t, s, "POST", "mkdir", loc(d), 204)
	call(t, s, "POST", "mkdir", loc(d), 409)
	call(t, s, "PUT", "content?path="+p+"&size=6", "abcdef", 204)
	call(t, s, "POST", "create", loc(p), 409)
	call(t, s, "POST", "symlink", fmt.Sprintf(`{"path":%q,"target":"a"}`, d+"/b"), 204)
	call(t, s, "POST", "attributes", fmt.Sprintf(`{"path":%q,"mode":384}`, p), 204)
	call(t, s, "GET", "stat?path="+p, "", 200)
	call(t, s, "GET", "list?path="+d, "", 200)
	call(t, s, "POST", "localpath", loc(d), 200)
	size := call(t, s, "GET", "size?path="+d, "", 200)
	if !strings.Contains(size.Body.String(), `"files":2`) {
		t.Fatal(size.Body)
	}
	resp := call(t, s, "GET", "content?path="+p, "", 200)
	tag := resp.Header().Get("ETag")
	if tag == "" || resp.Body.String() != "abcdef" {
		t.Fatal(resp.Body)
	}
	for _, match := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/v1/content?path="+p, nil)
		r.Header.Set("Range", "bytes=1-3")
		if match {
			r.Header.Set("If-Range", tag)
		} else {
			r.Header.Set("If-Range", `"old"`)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if match && (w.Code != 206 || w.Body.String() != "bcd") || !match && w.Body.String() != "abcdef" {
			t.Fatal(w.Code, w.Body)
		}
	}
	call(t, s, "PUT", "content?path="+d+"/../evil", "x", 400)
	call(t, s, "PUT", "content?path=rel", "x", 400)
	call(t, s, "PUT", "content?path="+p+"&offset=1", "x", 400)
	call(t, s, "POST", "rename", fmt.Sprintf(`{"from":%q,"to":%q}`, p, d+"/c"), 204)
	call(t, s, "DELETE", "entry?path="+d, "", 409)
	call(t, s, "DELETE", "entry?path="+d+"/c", "", 204)
	call(t, s, "GET", "stat?path="+p, "", 404)
}
func TestSettingsAndMachine(t *testing.T) {
	s := testServer(t)
	call(t, s, "PUT", "settings", `{"name":"nas"}`, 200)
	next, err := New(s.Dirs)
	if err != nil || next.Settings().Name != "nas" || next.Identity.Key() != s.Identity.Key() {
		t.Fatal(err)
	}
	for _, route := range []string{"settings", "places?fs=phone", "localpath", "connections", "undo"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(WithMachine(t.Context(), "peer", nil), "GET", "/v1/"+route, nil)
		s.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal(route, w.Code)
		}
	}
}
func TestStopListening(t *testing.T) {
	s := testServer(t)
	opening, stopped := make(chan bool), make(chan error)
	s.SetListen = func(on bool) error {
		if on {
			close(opening)
			time.Sleep(20 * time.Millisecond)
		}
		return nil
	}
	go func() { <-opening; stopped <- s.StopListening() }()
	call(t, s, "PUT", "settings", `{"name":"nas","listen":true}`, 200)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	next, err := New(s.Dirs)
	if err != nil || s.Settings() != (api.Settings{Name: "nas"}) || next.Settings() != s.Settings() {
		t.Fatal(s.Settings(), err)
	}
}
func TestSocketWatch(t *testing.T) {
	s := testServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, 0) }()
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", s.Dirs.Socket)
	}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: time.Second}
	for {
		if _, err := os.Stat(s.Dirs.Socket); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatal(err)
		case <-time.After(time.Millisecond):
		}
	}
	res, err := c.Get("http://backend/v1/info")
	if err != nil {
		t.Fatal(err)
	}
	var info api.Info
	err = json.NewDecoder(res.Body).Decode(&info)
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if err != nil || info.API != api.Version || info.Home != s.Dirs.Home {
		t.Fatal(info, err)
	}
	ws, _, err := websocket.Dial(ctx, "ws://backend/v1/events", &websocket.DialOptions{HTTPClient: c})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	l := api.Location{FS: api.Local, Path: t.TempDir()}
	if err := wsjson.Write(ctx, ws, api.Watch{Watch: []api.Location{l}}); err != nil {
		t.Fatal(err)
	}
	go func() {
		for ctx.Err() == nil {
			os.WriteFile(l.Path+"/file", []byte("1"), 0600)
			time.Sleep(25 * time.Millisecond)
		}
	}()
	var event api.Event
	if err := wsjson.Read(ctx, ws, &event); err != nil || event.Type != api.Changed || *event.Location != l {
		t.Fatal(event, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type watchedFS struct {
	files.FS
	log chan string
}

func (f watchedFS) Resolve(context.Context, api.Location) (files.FS, error) { return f, nil }

func (f watchedFS) Watch(ctx context.Context, p string, _ func()) error {
	f.log <- "start " + p
	if p == "/ends" {
		return nil
	}
	<-ctx.Done()
	f.log <- "stop " + p
	return ctx.Err()
}

func TestOtherWatchesStay(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	fs := watchedFS{log: make(chan string, 9)}
	s.Resolver = fs
	httpServer := httptest.NewServer(s)
	defer httpServer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(httpServer.URL, "http")+"/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	for _, step := range []struct{ paths, want []string }{
		{[]string{"/ends", "/left"}, []string{"start /ends", "start /left"}},
		{[]string{"/ends", "/left", "/right"}, []string{"start /ends", "start /right"}},
		{[]string{"/right"}, []string{"stop /left"}},
	} {
		var watch api.Watch
		for _, p := range step.paths {
			watch.Watch = append(watch.Watch, api.Location{FS: "nas", Path: p})
		}
		if err := wsjson.Write(ctx, ws, watch); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		var got []string
		for len(fs.log) > 0 {
			got = append(got, <-fs.log)
		}
		slices.Sort(got)
		if !slices.Equal(got, step.want) {
			t.Fatal(got, step.want)
		}
	}
}

func TestConditionalReplacement(t *testing.T) {
	s := testServer(t)
	target, source := s.Dirs.Home+"/target", s.Dirs.Home+"/source"
	call(t, s, "PUT", "content?path="+source, "source", 204)
	initial := call(t, s, "PUT", "content?path="+target, "first", 204)
	info := call(t, s, "GET", "stat?path="+target, "", 200)
	var file struct{ ETag string }
	if err := json.Unmarshal(info.Body.Bytes(), &file); err != nil || file.ETag == "" {
		t.Fatal(err, file)
	}
	if initial.Header().Get("EasyFile-ETag") != file.ETag {
		t.Fatal(initial.Header())
	}
	put := "content?path=" + target + "&replace=" + file.ETag
	call(t, s, "PUT", put, "saved", 204)
	call(t, s, "PUT", put, "stale", 409)
	rename := fmt.Sprintf(`{"from":%q,"to":%q,"replace":%q}`, source, target, file.ETag)
	call(t, s, "POST", "rename", rename, 409)
	link := fmt.Sprintf(`{"path":%q,"target":"link","replace":%q}`, target, file.ETag)
	call(t, s, "POST", "symlink", link, 409)
	if got := call(t, s, "GET", "content?path="+target, "", 200).Body.String(); got != "saved" {
		t.Fatal(got)
	}
	call(t, s, "GET", "stat?path="+source, "", 200)
}

func TestJobEventSelection(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	httpServer := httptest.NewServer(s)
	defer httpServer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	src := api.Location{FS: api.Local, Path: t.TempDir() + "/missing"}
	spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{src}, Dest: &api.Location{Path: t.TempDir()}}
	job, err := s.Jobs.Start("", spec)
	if err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, job.ID, api.Done)
	connect := func() *websocket.Conn {
		ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(httpServer.URL, "http")+"/v1/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.CloseNow() })
		return ws
	}
	read := func(ws *websocket.Conn, full bool) api.JobState {
		var event api.Event
		if err := wsjson.Read(ctx, ws, &event); err != nil {
			t.Fatal(err)
		}
		got := event.Job
		if got == nil || got.ID != job.ID || full && (len(got.Sources) != 1 || got.Sources[0] != src) || !full && got.Sources != nil {
			t.Fatal(got)
		}
		return got.State
	}
	ws := connect()
	read(ws, true)
	if err := s.Jobs.Action("", job.ID, "retry", api.Answer{}); err != nil {
		t.Fatal(err)
	}
	if read(ws, true) != api.Scanning {
		t.Fatal("missing retry")
	}
	for read(ws, false) != api.Done {
	}
	read(connect(), true)
}
