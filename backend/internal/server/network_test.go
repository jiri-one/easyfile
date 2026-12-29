package server

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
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

func TestDeviceAndTicket(t *testing.T) {
	s := testServer(t)
	address := startPeer(t, s)
	ctx := t.Context()
	target, err := peer.Pair(ctx, api.Peer{Address: address}, "phone", s.Identity.Begin(nil).Code)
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
	if err = client.Mkdir(ctx, base); err != nil {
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
	if err := write.Sync(ctx, base); err != nil {
		t.Fatal(err)
	}
	if err := read.Sync(ctx, base); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if err := write.Sync(ctx, s.Dirs.Home); files.CodeOf(err) != files.Unauthorized {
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

func TestVerifiedSmallDownload(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	address := startPeer(t, s)
	ctx := t.Context()
	target, err := peer.Pair(ctx, api.Peer{Address: address}, "phone", s.Identity.Begin(nil).Code)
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
	if _, err = c.OpenSnapshot(ctx, file, d.Entry); files.CodeOf(err) != files.Invalid {
		t.Fatal("changed source accepted", err)
	}
}
