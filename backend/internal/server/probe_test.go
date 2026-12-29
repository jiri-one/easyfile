package server

import (
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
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
