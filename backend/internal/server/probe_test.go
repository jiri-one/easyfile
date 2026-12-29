package server

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func TestSourceFolderIdentityWithMoveTicket(t *testing.T) {
	dir := t.TempDir() + "/disk"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := dir + "/item"
	ticket := &ticketFS{access: &peer.Access{Rights: api.ReadMove, Paths: map[string]bool{name: true}}}
	ids, err := sourceParents(ticket, []string{name})
	if err != nil || ids[0] == nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	next, err := sourceParents(ticket, []string{name})
	if err != nil || next[0] != nil {
		t.Fatal(err, next)
	}
	if _, err := sourceParents(ticket, []string{dir}); err != unauthorized {
		t.Fatal(err)
	}
}

func TestWriteTicketCanProbeOnlyItsOwnPartial(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	ctx := t.Context()
	target, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	issuer := remote.New(target)
	defer issuer.Close()
	dir := t.TempDir()
	var ticket api.Ticket
	req := api.TicketRequest{Rights: api.Write, Paths: []string{dir}, Names: []string{"item"}}
	if err := issuer.JSON(ctx, "POST", "tickets", nil, req, &ticket); err != nil {
		t.Fatal(err)
	}
	target.Token = ticket.Token
	client := remote.New(target)
	defer client.Close()
	part := "easyfile-probe-" + strings.Repeat("A", 26)
	q := url.Values{"path": {dir + "/item"}, "part": {part}}
	var reply struct {
		Name string `json:"name"`
	}
	for range 2 {
		if err := client.JSON(ctx, "PUT", "partial", q, nil, &reply); err != nil || reply.Name != ".item."+part+".part" {
			t.Fatal(reply, err)
		}
	}
	marker := dir + "/" + reply.Name
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := client.JSON(ctx, "PUT", "partial", q, nil, &reply); files.CodeOf(err) != files.Exists {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "keep" {
		t.Fatal(string(data), err)
	}
	for _, p := range []string{dir, dir + "/other"} {
		q.Set("path", p)
		if err := client.JSON(ctx, "PUT", "partial", q, nil, &reply); files.CodeOf(err) != files.Unauthorized {
			t.Fatal(p, err)
		}
	}
}
