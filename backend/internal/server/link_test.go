package server

import (
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/operations"
)

func TestPeerReclaimsStagedLinks(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	ctx := t.Context()
	peer, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	issuer := remote.New(peer)
	defer issuer.Close()
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/tree", 0700); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 240)
	spec := api.JobSpec{Kind: api.Copy, Dest: &api.Location{FS: api.PeerFS, Path: dir},
		Sources: []api.Location{{Path: "/link"}, {Path: "/tree"}, {Path: "/" + long}}}
	var ticket api.Ticket
	if err := issuer.JSON(ctx, "POST", "tickets", nil, operations.WriteTicket(spec), &ticket); err != nil {
		t.Fatal(err)
	}
	peer.Token = ticket.Token
	client := remote.New(peer)
	defer client.Close()
	for _, name := range []string{"link", "tree/nested", long} {
		target := dir + "/" + name
		stage := operations.Stage("job", target)
		tmp, err := remote.PartialName(target, stage)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("old", target); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("new", tmp); err != nil {
			t.Fatal(err)
		}
		if err := operations.WriteLink(ctx, client, "new", target, true, stage); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("unfinished", tmp); err != nil {
			t.Fatal("restart did not reclaim the link", err)
		}
		operations.CleanParts(ctx, client, spec, "job", nil)
		if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
			t.Fatal("cleanup left the temporary link", err)
		}
		if got, err := os.Readlink(target); err != nil || got != "new" {
			t.Fatal(got, err)
		}
	}
}
