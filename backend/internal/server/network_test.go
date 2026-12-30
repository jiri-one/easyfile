package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/fusetest"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func startPeer(t *testing.T, s *Server) string {
	t.Helper()
	s.ListenOn("127.0.0.1:0")
	if err := s.setListen(true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.closeNetwork)
	return s.net.listener.Addr().String()
}

func pairDevice(t *testing.T, s *Server, address string) (api.Peer, error) {
	t.Helper()
	id, err := peer.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	join := peer.Join{Name: "phone", Machine: id.Key(), Code: s.Identity.Begin(nil).Code}
	target, _, err := peer.Pair(t.Context(), api.Peer{Address: address}, join)
	return target, err
}

func TestDeviceAndTicket(t *testing.T) {
	s := testServer(t)
	address := startPeer(t, s)
	ctx := t.Context()
	target, err := pairDevice(t, s, address)
	if err != nil {
		t.Fatal(err)
	}
	client := remote.New(target)
	defer client.Close()
	if _, err = client.Info(ctx); err != nil {
		t.Fatal(err)
	}
	if err = client.JSON(ctx, "GET", "settings", nil, nil, nil); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	s.Local.MountInfo = s.Dirs.Home + "/mounts"
	base := s.Dirs.Home + "/shared"
	mounted := base + "/drive"
	table := "3 2 0:1 / " + mounted + " rw - autofs systemd rw\n"
	if err := os.WriteFile(s.Local.MountInfo, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	if err = client.Mkdir(ctx, base, 0777); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.Dirs.Home+"/outside", []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("..", base+"/link"); err != nil {
		t.Fatal(err)
	}
	issue := func(rights api.Rights) *remote.Client {
		var ticket api.Ticket
		req := api.TicketRequest{Rights: rights, Paths: []string{base}}
		if err := client.JSON(ctx, "POST", "tickets", nil, req, &ticket); err != nil {
			t.Fatal(err)
		}
		p := target
		p.Token = ticket.Token
		c := remote.New(p)
		t.Cleanup(func() { c.Close() })
		return c
	}
	read, write, move := issue(api.Read), issue(api.Write), issue(api.ReadMove)
	for _, c := range []*remote.Client{client, move} {
		if info, err := c.Stat(ctx, base); err != nil || info.Mounted != mounted {
			t.Fatal(info, err)
		}
	}
	batch := []string{base, base + "/missing", s.Dirs.Home + "/outside", "relative", base}
	for _, c := range []*remote.Client{read, write, move} {
		found, err := files.Stats(ctx, c, batch)
		if err != nil || len(found) != len(batch) {
			t.Fatal(err, len(found))
		}
		if found[0].Details.Mounted != mounted || found[0].Details.ETag == "" || found[0] != found[4] ||
			files.CodeOf(found[1].Err) != files.NotFound || files.CodeOf(found[2].Err) != files.Unauthorized ||
			files.CodeOf(found[3].Err) != files.Invalid {
			t.Fatal(found)
		}
	}
	if space, err := write.Space(ctx, base); err != nil || space.Total == 0 {
		t.Fatal(space, err)
	}
	disk, err := write.OpenDisk(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := disk.Close(); err != nil {
		t.Fatal(err)
	}
	if err := disk.Flush(ctx); err != files.ErrDiskChanged {
		t.Fatal(err)
	}
	if _, err := read.OpenDisk(ctx, base); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if _, err := write.OpenDisk(ctx, s.Dirs.Home); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	file := base + "/file"
	put := func(c *remote.Client, p string) error {
		return c.Put(ctx, p, strings.NewReader("inside"), files.PutOptions{Size: 6, Replace: true, Part: "x"})
	}
	if err = put(write, file); err != nil {
		t.Fatal(err)
	}
	if err = put(read, file); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if err = put(write, base+"/link/outside"); err == nil {
		t.Fatal("write escaped")
	}
	if err = write.ReplaceSymlink(ctx, "file", base+"/link/outside"); err == nil {
		t.Fatal("link replacement escaped")
	}
	if err = write.Rename(ctx, file, base+"/other", true); files.CodeOf(err) != files.Unauthorized {
		t.Fatal("write ticket allowed a rename", err)
	}
	if err = write.Remove(ctx, file); files.CodeOf(err) != files.Unauthorized {
		t.Fatal("write ticket allowed a deletion", err)
	}
	if err = move.Remove(ctx, base+"/link/outside"); err == nil {
		t.Fatal("delete escaped")
	}
	for _, name := range []string{s.Dirs.Home + "/outside", base + "/link/outside", base + "/../outside"} {
		if r, err := read.Open(ctx, name, 0); err == nil {
			r.Close()
			t.Fatal("read escaped")
		}
	}
	if _, err := write.Open(ctx, file, 0); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if err = read.Remove(ctx, file); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if _, err = read.Info(ctx); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if got := contents(t, read, file); got != "inside" {
		t.Fatal(got)
	}
	if err := write.Mkdir(ctx, base, 0777); files.CodeOf(err) != files.Exists ||
		!strings.Contains(err.Error(), base) || strings.Contains(err.Error(), "/proc/self/fd") {
		t.Error("internal directory in write error", err)
	}
	var limited api.Ticket
	req := api.TicketRequest{Rights: api.Write, Paths: []string{base}, Names: []string{"note.txt", "folder"}}
	if err = client.JSON(ctx, "POST", "tickets", nil, req, &limited); err != nil {
		t.Fatal(err)
	}
	target.Token = limited.Token
	push := remote.New(target)
	defer push.Close()
	if err := push.Mkdir(ctx, base+"/folder", 0700); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(base + "/folder"); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info.Mode(), err)
	}
	for _, name := range []string{"note.txt", "note (2).txt", "folder/subfile"} {
		opts := files.PutOptions{Stage: strings.Repeat("a", 32), Size: 6}
		if err := push.Put(ctx, base+"/"+name, strings.NewReader("staged"), opts); err != nil {
			t.Fatal("selected name", name, err)
		}
		if err := put(push, base+"/"+name); err != nil {
			t.Fatal("selected name", name, err)
		}
	}
	for _, name := range []string{"unrelated", "note (1).txt", "note (two).txt"} {
		if err := put(push, base+"/"+name); files.CodeOf(err) != files.Unauthorized {
			t.Error("unexpected write permission", name, err)
		}
	}
	if err := push.SetAttributes(ctx, base, files.Attributes{}); files.CodeOf(err) != files.Unauthorized {
		t.Error("allowed change to parent", err)
	}
	if _, err := push.List(ctx, base); files.CodeOf(err) != files.Unauthorized {
		t.Error("allowed listing of parent", err)
	}
	if err := os.Symlink("..", base+"/folder/up"); err != nil {
		t.Fatal(err)
	}
	if err := put(push, base+"/folder/up/extra"); err == nil {
		t.Error("left selected folder")
	}
	if err = move.Remove(ctx, file); err != nil {
		t.Fatal(err)
	}
	if err = s.Identity.Forget(s.Identity.Devices()[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Info(ctx); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if _, err = read.List(ctx, base); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
}

func contents(t *testing.T, f files.FS, p string) string {
	t.Helper()
	r, err := f.Open(context.Background(), p, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTicketForOneFile(t *testing.T) {
	s := testServer(t)
	defer s.closeNetwork()
	defer s.Jobs.Close()
	dir := s.Dirs.Home
	ctx := t.Context()
	file := dir + "/given"
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	grant := &ticketFS{access: &peer.Access{Paths: map[string]bool{file: true}}, disk: s.Local}
	if contents(t, grant, file) != "original" {
		t.Fatal("wrong file")
	}
	stage := strings.Repeat("c", 32)
	sibling := dir + "/.given." + stage + ".part"
	if err := os.WriteFile(sibling, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := grant.Put(ctx, file, strings.NewReader("new"), files.PutOptions{Stage: stage, Size: 3}); files.CodeOf(err) != files.Exists {
		t.Fatal("single path", err)
	}
	if b, err := os.ReadFile(sibling); err != nil || string(b) != "keep" {
		t.Fatal("changed sibling", err)
	}
	if _, err := grant.Partial(ctx, file, "part"); err == nil {
		t.Fatal("allowed sibling access")
	}
	if err := os.Rename(file, dir+"/other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", file); err != nil {
		t.Fatal(err)
	}
	if _, err := grant.Open(ctx, file, 0); err == nil {
		t.Fatal("followed replacement link")
	}
	w := httptest.NewRecorder()
	getContent(w, httptest.NewRequest("GET", "/v1/content", nil), grant, file)
	if w.Code < 400 {
		t.Fatalf("reported success before opening: %d", w.Code)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".", file); err != nil {
		t.Fatal(err)
	}
	if _, err := grant.List(ctx, file); err == nil {
		t.Fatal("listed parent")
	}
	if _, err := grant.Space(ctx, file); err == nil {
		t.Fatal("queried parent")
	}
}

func TestTicketAnnouncesRealPaths(t *testing.T) {
	ctx, folder := t.Context(), t.TempDir()+"/folder"
	var changed []string
	disk := &local.FS{Changed: func(name string) { changed = append(changed, name) }}
	grant := &ticketFS{access: &peer.Access{Paths: map[string]bool{folder: true}}, disk: disk}
	for _, err := range []error{
		disk.Mkdir(ctx, folder, 0700),
		grant.Put(ctx, folder+"/file", strings.NewReader("1"), files.PutOptions{Size: 1}),
		grant.Remove(ctx, folder+"/file"),
		grant.Remove(ctx, folder),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(changed, []string{folder, folder + "/file", folder + "/file", folder}) {
		t.Fatal(changed)
	}
}

func TestVerifiedSmallDownload(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	address := startPeer(t, s)
	ctx := t.Context()
	target, err := pairDevice(t, s, address)
	if err != nil {
		t.Fatal(err)
	}
	c := remote.New(target)
	defer c.Close()
	file := s.Dirs.Home + "/file"
	if err = os.WriteFile(file, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := c.Stat(ctx, file)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.OpenSnapshot(ctx, file, d.Entry)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	r.Close()
	if err != nil || string(b) != "before" {
		t.Fatal(err)
	}
	if _, err = c.OpenSnapshot(ctx, file, d.Entry); files.CodeOf(err) != files.Changed {
		t.Fatal("changed source accepted", err)
	}
}

func TestRevocationInterruptsUpload(t *testing.T) {
	for _, c := range []struct{ byTicket, betweenReads bool }{{false, false}, {true, false}, {true, true}} {
		s := testServer(t)
		defer s.Jobs.Close()
		started, stopped := make(chan struct{}), make(chan error, 1)
		mux := s.Mux
		s.Mux = http.NewServeMux()
		s.Mux.Handle("/", mux)
		s.Mux.HandleFunc("PUT /v1/content", func(w http.ResponseWriter, r *http.Request) {
			close(started)
			if c.betweenReads {
				<-r.Context().Done()
				time.Sleep(20 * time.Millisecond)
			}
			io.Copy(io.Discard, r.Body)
			stopped <- r.Context().Err()
		})
		ctx := t.Context()
		address := startPeer(t, s)
		target, err := pairDevice(t, s, address)
		if err != nil {
			t.Fatal(err)
		}
		device := s.Identity.Devices()[0].ID
		client := remote.New(target)
		defer client.Close()
		uploader := client
		var ticket api.Ticket
		if c.byTicket {
			req := api.TicketRequest{Paths: []string{s.Dirs.Home}, Rights: api.Write}
			if err = client.JSON(ctx, "POST", "tickets", nil, req, &ticket); err != nil {
				t.Fatal(err)
			}
			target.Token = ticket.Token
			uploader = remote.New(target)
			defer uploader.Close()
		}
		in, out := io.Pipe()
		defer out.Close()
		done := make(chan error, 1)
		go func() {
			done <- uploader.Put(ctx, s.Dirs.Home+"/file", in, files.PutOptions{Size: 2})
		}()
		if _, err := out.Write([]byte("a")); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("upload did not start")
		}
		if c.byTicket {
			if err := client.JSON(ctx, "DELETE", "tickets/"+ticket.ID, nil, nil, nil); err != nil {
				t.Fatal(err)
			}
		} else {
			call(t, s, "DELETE", "devices/"+device, "", 204)
		}
		select {
		case err := <-stopped:
			if err != context.Canceled {
				t.Fatal("request still active", err)
			}
		case <-time.After(time.Second):
			t.Fatal("upload still blocked")
		}
		out.Close()
		<-done
	}
}

type deadlineResponse struct {
	*httptest.ResponseRecorder
	deadline time.Time
	renewals int
}

func (w *deadlineResponse) SetReadDeadline(deadline time.Time) error {
	if !deadline.IsZero() {
		w.renewals++
	}
	w.deadline = deadline
	return nil
}

func TestRefusalStopsReadingTheBody(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	for _, path := range []string{"list", "pair"} {
		w := &deadlineResponse{ResponseRecorder: httptest.NewRecorder()}
		req := httptest.NewRequest("POST", "https://example.test/v1/"+path, strings.NewReader("{"))
		s.authenticated(w, req)
		if w.Code < 400 || w.deadline.IsZero() || w.deadline.After(time.Now().Add(10*time.Second)) {
			t.Fatal(path, w.Code, w.deadline)
		}
	}
}

func TestPairingAgainReplacesDevice(t *testing.T) {
	pc, s := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	defer s.Jobs.Close()
	addr := startPeer(t, s)
	m := pc.net.connections
	conn, err := m.Store("", api.Connection{Name: "nas", Kind: api.EasyFile, Address: addr})
	if err != nil {
		t.Fatal(err)
	}
	pair := func() files.FS {
		answer := api.Connect{Code: s.Identity.Begin(nil).Code}
		_, f, err := m.Connect(t.Context(), conn.ID, answer)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	old, current := pair(), pair()
	devices := s.Identity.Devices()
	if len(devices) != 1 || devices[0].ID != pc.Identity.Key() {
		t.Fatal("pairing duplicated the device")
	}
	if _, err := old.Stat(t.Context(), s.Dirs.Home); files.CodeOf(err) != files.Unauthorized {
		t.Fatal("previous pairing still active", err)
	}
	if _, err := current.Stat(t.Context(), s.Dirs.Home); err != nil {
		t.Fatal(err)
	}

	oldKey := s.Identity.Key()
	idle, err := tls.Dial("tcp", addr, peer.ClientTLS(oldKey))
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	err = current.(*remote.Client).JSON(t.Context(), "DELETE", "devices", nil, nil, nil)
	if files.CodeOf(err) != files.Unauthorized {
		t.Fatal("remote identity reset", err)
	}
	call(t, s, "DELETE", "devices", "", 204)
	idle.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := idle.Read(make([]byte, 1)); err == nil {
		t.Fatal("idle connection stayed open")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal(err)
	}
	saved, err := peer.Load(s.Dirs.State)
	if err != nil || len(saved.Devices()) != 0 || saved.Key() == oldKey || saved.Key() != s.Identity.Key() {
		t.Fatal("reset did not persist", err)
	}
	if err := m.Disconnect(conn.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Connect(t.Context(), conn.ID, api.Connect{}); files.CodeOf(err) != files.HostKeyChanged {
		t.Fatal("old pin still works", err)
	}
	if _, err := pair().Stat(t.Context(), s.Dirs.Home); err != nil {
		t.Fatal(err)
	}
}

func TestPairingUsesWelcomeName(t *testing.T) {
	pc, s := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	defer s.Jobs.Close()
	call(t, s, "PUT", "settings", `{"name":"Desk"}`, 200)
	addr := startPeer(t, s)
	m := pc.net.connections
	store := func(name string) api.Connection {
		c, err := m.Store("", api.Connection{Name: name, Kind: api.EasyFile, Address: addr})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	pair := func(c api.Connection, want string) {
		t.Helper()
		got, _, err := m.Connect(t.Context(), c.ID, api.Connect{Code: s.Identity.Begin(nil).Code})
		if err != nil || got.Name != want || got.ID != c.ID {
			t.Fatalf("got %q on %q, want %q on %q, error %v", got.Name, got.ID, want, c.ID, err)
		}
	}
	pair(store("Home"), "Home")
	pair(store(addr), "Desk")
	pair(store(addr), "Desk-2")
	again, err := New(pc.Dirs)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Jobs.Close()
	defer again.closeNetwork()
	if got := again.net.connections.List(); len(got) != 3 || got[0].Name != "Desk" || got[1].Name != "Desk-2" {
		t.Fatal(got)
	}
}

func TestPairingKeepsTheJobUntilRemoval(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	address := startPeer(t, s)
	ctx := t.Context()
	target, err := pairDevice(t, s, address)
	if err != nil {
		t.Fatal(err)
	}
	device := s.Identity.Devices()[0].ID
	dest := t.TempDir()
	for _, dir := range []string{s.Dirs.Home, dest} {
		if err := os.WriteFile(dir+"/file", nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := remote.New(target)
	defer c.Close()
	spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{Path: s.Dirs.Home + "/file"}},
		Dest: &api.Location{Path: dest}}
	var job api.Job
	if err := c.JSON(ctx, "POST", "jobs", nil, spec, &job); err != nil {
		t.Fatal(err)
	}
	waitJob(t, s, job.ID, api.Asking)
	join := peer.Join{Machine: device, Name: "phone", Code: s.Identity.Begin(nil).Code}
	target, _, err = peer.Pair(ctx, target, join)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tr := &http.Transport{TLSClientConfig: peer.ClientTLS(target.Key)}
	defer tr.CloseIdleConnections()
	ws, _, err := websocket.Dial(ctx, "wss://"+address+"/v1/events", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: tr},
		HTTPHeader: http.Header{"Authorization": {"Bearer " + target.Token}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	var event api.Event
	if err := wsjson.Read(ctx, ws, &event); err != nil || event.Job == nil || event.Job.ID != job.ID {
		t.Fatal("job was lost on pairing", err)
	}
	if event.Job.Sources == nil || len(event.Job.Sources) != 0 {
		t.Error("initial event repeated the job selection")
	}
	s.publish(device, api.Event{Type: api.JobEvent, Job: &job})
	event = api.Event{}
	if err := wsjson.Read(ctx, ws, &event); err != nil || event.Job == nil || event.Job.Sources == nil || len(event.Job.Sources) != 0 {
		t.Fatal("live job event did not omit the selection", err)
	}
	if len(job.Sources) != 1 {
		t.Fatal("publishing an event changed the job")
	}
	call(t, s, "DELETE", "devices/"+device, "", 204)
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			break
		}
	}
	if ctx.Err() != nil {
		t.Fatal("event stream stayed open after removal")
	}
	if len(s.Jobs.List("")) != 0 {
		t.Fatal("forgotten device kept a job")
	}
}

func TestJSONBodyLimits(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	target, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	client := remote.New(target)
	defer client.Close()
	var ticket api.Ticket
	req := api.TicketRequest{Paths: []string{s.Dirs.Home}, Rights: api.Read}
	if err := client.JSON(t.Context(), "POST", "tickets", nil, req, &ticket); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"paths": []string{s.Dirs.Home}, "extra": strings.Repeat("x", 256<<10)}
	var reply []api.StatResult
	if err := client.JSON(t.Context(), "POST", "stats", nil, body, &reply); err != nil {
		t.Fatal(err)
	}
	granted := remote.New(*client.WithTicket(ticket))
	defer granted.Close()
	if err := granted.JSON(t.Context(), "POST", "stats", nil, body, &reply); files.CodeOf(err) != files.TooLarge {
		t.Error("ticket body limit", err)
	}
	const empty = `{"paths":[]}`
	send := func(token, body string, in io.Reader) *deadlineResponse {
		w := &deadlineResponse{ResponseRecorder: httptest.NewRecorder()}
		r := httptest.NewRequest("POST", "/v1/stats", in)
		if body != empty {
			r.Header.Set("Content-Encoding", remote.Packed)
		}
		if token == "" {
			s.ServeHTTP(w, r)
		} else {
			r.TLS = &tls.ConnectionState{}
			r.Header.Set("Authorization", "Bearer "+token)
			s.authenticated(w, r)
		}
		return w
	}
	packed := string(remote.Pack([]byte(empty)))
	for _, token := range []string{"", target.Token, ticket.Token} {
		for _, body := range []string{empty, packed} {
			w := send(token, body, iotest.OneByteReader(strings.NewReader(body)))
			if w.Code != 200 || w.renewals < len(body) || !w.deadline.IsZero() {
				t.Error("wrong JSON deadline", w.Code, w.renewals, w.deadline)
			}
		}
	}
	const frame = "\x28\xb5\x2f\xfd\x00\x38\x01\x00\x00" // It holds nothing.
	hollow := strings.Repeat(frame, 256<<10/len(frame)) + packed
	for token, want := range map[string]int{target.Token: 200, ticket.Token: 413} {
		if w := send(token, hollow, strings.NewReader(hollow)); w.Code != want {
			t.Error("packed body limit", w.Code, want)
		}
	}
}

type testConn struct {
	net.Conn
	addr   net.IP
	closed bool
}

func (c *testConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: c.addr} }
func (c *testConn) Close() error         { c.closed = true; return nil }

func TestPendingConnectionsPerAddress(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	target, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	state := s.net.server.ConnState
	open := func(ip string) *testConn {
		c := &testConn{addr: net.ParseIP(ip)}
		state(c, http.StateNew)
		t.Cleanup(func() { state(c, http.StateClosed) })
		return c
	}
	authorize := func(conn *testConn, token string) {
		ctx := s.net.server.ConnContext(t.Context(), conn)
		r := httptest.NewRequestWithContext(ctx, "POST", "https://example.test/v1/stats", strings.NewReader(`{"paths":[]}`))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.authenticated(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	device := s.Identity.Devices()[0].ID
	ticket, err := s.Identity.Issue(device, api.TicketRequest{Paths: []string{s.Dirs.Home}, Rights: api.Read})
	if err != nil {
		t.Fatal(err)
	}
	first := open("192.0.2.1")
	authorize(first, ticket.Token)
	oldest := open("192.0.2.1")
	for range 62 {
		if open("192.0.2.1").closed {
			t.Fatal("closed under limit")
		}
	}
	if open("192.0.2.2").closed || oldest.closed {
		t.Fatal("address limit shared")
	}
	next := open("192.0.2.1")
	if next.closed || !oldest.closed || first.closed {
		t.Fatal("ticket must count against the address and retain its place")
	}
	authorize(next, target.Token)
	last := open("192.0.2.1")
	if last.closed || first.closed || next.closed {
		t.Fatal("device connection still counted")
	}
	call(t, s, "DELETE", "devices/"+device, "", 204)
	if !first.closed || !next.closed || last.closed {
		t.Fatal("idle connections of the wrong device closed")
	}
}

func TestStalledRequestCanBeRepeated(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	target, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	packed := string(remote.Pack([]byte(`{"paths":[]}`)))
	for _, body := range []string{"", `{"pa`, `{"paths":[]}`, packed[:3], packed[:len(packed)-1], packed} {
		w := &deadlineResponse{ResponseRecorder: httptest.NewRecorder()}
		r := httptest.NewRequest("POST", "/v1/stats", io.MultiReader(strings.NewReader(body), iotest.ErrReader(os.ErrDeadlineExceeded)))
		r.TLS = &tls.ConnectionState{}
		r.Header.Set("Authorization", "Bearer "+target.Token)
		if body != "" && body[0] != '{' {
			r.Header.Set("Content-Encoding", remote.Packed)
		}
		s.authenticated(w, r)
		if w.Code != 502 || !strings.Contains(w.Body.String(), `"offline"`) {
			t.Errorf("%q: %d %s", body, w.Code, w.Body)
		}
	}
}

func TestLongRepliesArePacked(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	target, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir()
	for i := range 100 {
		if err := os.WriteFile(fmt.Sprint(folder, "/file ", i), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	list := func(accepted string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/list?path="+folder, nil)
		r.TLS = &tls.ConnectionState{}
		r.Header.Set("Authorization", "Bearer "+target.Token)
		r.Header.Set("Accept-Encoding", accepted)
		s.authenticated(w, r)
		return w
	}
	plain, packed := list(""), list(remote.Packed)
	if packed.Header().Get("Content-Encoding") != remote.Packed || packed.Body.Len() > plain.Body.Len()/3 {
		t.Fatal(packed.Header(), packed.Body.Len(), plain.Body.Len())
	}
	var got api.Listing
	if err := json.NewDecoder(remote.Unpack(io.NopCloser(packed.Body), 1<<20)).Decode(&got); err != nil || len(got.Entries) != 100 {
		t.Fatal(err, len(got.Entries))
	}
}

func TestTicketsLeaveRoomForDevices(t *testing.T) {
	var n network
	open := func(i int, a *peer.Access) *testConn {
		c := &testConn{addr: net.IPv4(192, 0, 2, byte(i))}
		n.track(c, http.StateNew)
		if !n.authorized(c, a) {
			c.Close()
		}
		return c
	}
	var last *testConn
	ticket := &peer.Access{ID: "ticket"}
	for i := range 192 {
		if last = open(i, ticket); last.closed {
			t.Fatal("ticket refused under the limit")
		}
	}
	if !open(200, ticket).closed || !n.authorized(last, ticket) || open(201, &peer.Access{}).closed {
		t.Fatal("tickets took the place of a device")
	}
}

func TestOldestUnconfirmedConnectionMakesRoom(t *testing.T) {
	var n network
	var conns []*testConn
	for i := range 257 {
		c := &testConn{addr: net.IPv4(192, 0, 2, byte(1+i/64))}
		n.track(c, http.StateNew)
		conns = append(conns, c)
	}
	for i, c := range conns {
		if c.closed != (i == 0) {
			t.Fatalf("connection %d closed=%v", i, c.closed)
		}
	}
}

func TestTicketListSkipsNetworkMount(t *testing.T) {
	s := testServer(t)
	defer s.closeNetwork()
	defer s.Jobs.Close()
	shared := t.TempDir()
	if err := os.WriteFile(shared+"/away", []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Local.MountInfo = s.Dirs.Home + "/mountinfo"
	if err := os.WriteFile(s.Local.MountInfo, []byte("3 2 0:3 / "+shared+"/away rw - nfs4 nas:/example rw\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ticket := &ticketFS{access: &peer.Access{Paths: map[string]bool{shared: true}, Rights: api.Read}, disk: s.Local}
	got, err := ticket.List(t.Context(), shared)
	if err != nil || len(got) != 1 || got[0] != (files.Entry{Name: "away", Kind: files.Dir}) {
		t.Fatal(got, err)
	}
}

func TestTicketForACardInAPhone(t *testing.T) {
	s := testServer(t)
	defer s.closeNetwork()
	defer s.Jobs.Close()
	_, card := fusetest.Card(t, 12)
	s.Local.Storage = func() []string { return []string{s.Dirs.Home, card} }
	folder := card + "/DCIM"
	if err := os.Mkdir(folder, 0770); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"/listed", "/one"} {
		if err := os.WriteFile(folder+name, []byte("photo"), 0660); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(folder+name, time.Time{}, time.Unix(1_782_000_001, 123456789)); err != nil {
			t.Fatal(err)
		}
	}
	ticket := &ticketFS{access: &peer.Access{Paths: map[string]bool{card: true}, Rights: api.Read}, disk: s.Local}
	one, err := ticket.Stat(t.Context(), folder+"/one")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := ticket.List(t.Context(), folder)
	if err != nil || len(listed) != 2 {
		t.Fatal(listed, err)
	}
	for _, e := range append(listed, one.Entry) {
		contents(t, ticket, folder+"/"+e.Name)
		now, err := ticket.Stat(t.Context(), folder+"/"+e.Name)
		if err != nil || now.Entry != e || e.Mode != 0644 {
			t.Error(e, "became", now.Entry, err)
		}
	}
	if d, err := ticket.Stat(t.Context(), folder); err != nil || d.Entry.Mode != 0755 {
		t.Error(d.Entry, err)
	}
}

func TestUploadRenewsReadDeadline(t *testing.T) {
	s := testServer(t)
	defer s.closeNetwork()
	defer s.Jobs.Close()
	w := &deadlineResponse{ResponseRecorder: httptest.NewRecorder()}
	r := httptest.NewRequest("PUT", "/v1/content?path="+s.Dirs.Home+"/file", strings.NewReader("a"))
	s.ServeHTTP(w, r)
	if w.Code != 204 || w.renewals == 0 || !w.deadline.IsZero() {
		t.Fatal(w.Code, w.renewals, w.deadline)
	}
}

func TestLargePlanLimits(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(-1))
	for _, path := range []string{"/v1/jobs", "/v1/tickets", "/v1/jobs/id/retry", "/v1/stats"} {
		for memory, want := range map[int64]int64{24: 16, 96: 48, 512: 64} {
			debug.SetMemoryLimit(memory << 20)
			if path == "/v1/stats" {
				want = 16
			}
			if n := bodyLimit(httptest.NewRequest("POST", path, nil)); n != want<<20 {
				t.Fatal(path, memory, n)
			}
		}
	}
	s := testServer(t)
	defer s.Jobs.Close()
	defer s.closeNetwork()
	body := "{}" + strings.Repeat(" ", 16<<20)
	debug.SetMemoryLimit(256 << 20)
	call(t, s, "POST", "jobs", body, 400)
	debug.SetMemoryLimit(32 << 20)
	server := httptest.NewServer(s)
	defer server.Close()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// This client sends the whole body before it reads the answer.
	body += strings.Repeat(" ", 16<<20)
	if _, err := fmt.Fprintf(conn, "POST /v1/jobs HTTP/1.1\r\nHost: pc\r\nContent-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 413 || !strings.Contains(string(answer), "too_large") {
		t.Fatal(resp.Status, string(answer), err)
	}
}
