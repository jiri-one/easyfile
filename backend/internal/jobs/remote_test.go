package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type ticketSource struct{ client *remote.Client }

func (s ticketSource) Resolve(context.Context, api.Location) (files.FS, error) {
	return s.client, nil
}

func TestLargeDirectSelection(t *testing.T) {
	client := remote.New(api.Peer{Key: strings.Repeat("x", 52), Address: "localhost"})
	defer client.Close()
	m := &Manager{resolver: ticketSource{client}}
	d := mirror{Machine: "target", Issuer: "source", Ticket: api.Ticket{ID: "test", Token: strings.Repeat("z", 500)}}
	input := api.JobSpec{Kind: api.Copy, Dest: &api.Location{FS: "target", Path: "/to"}}
	for i := range 20000 {
		input.Sources = append(input.Sources, api.Location{FS: "source", Path: fmt.Sprintf("/from/f%05d", i)})
	}
	spec, err := d.spec(t.Context(), orderedPlaces{m, machines{"source": client.Key()}}, input)
	check(t, err)
	payload, err := json.Marshal(spec)
	check(t, err)
	if len(payload) > 16<<20 || bytes.Count(payload, []byte(d.Ticket.Token)) != 1 {
		t.Fatalf("direct request size %d", len(payload))
	}
	if spec.Peer == nil || spec.Dest.FS != api.Local || input.Dest.FS != "target" {
		t.Fatal("wrong destination or missing peer")
	}
	for i, src := range spec.Sources {
		if src.FS != api.PeerFS || input.Sources[i].FS != "source" || src.Path != input.Sources[i].Path {
			t.Fatalf("wrong source at %d", i)
		}
	}
}

func TestPeerScope(t *testing.T) {
	m := manager(t, t.TempDir())
	spec := api.JobSpec{Kind: api.Copy, Sources: []api.Location{{FS: api.PeerFS, Path: "/x"}}, Dest: &api.Location{Path: "/y"}}
	if err := CheckPeer(t.Context(), spec); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
	spec.Peer = &api.Peer{}
	if _, err := m.Start("", spec); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
	spec.Sources[0].FS = "other"
	if err := CheckPeer(t.Context(), spec); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
}

func TestUnreadableRevocationDoesNotPreventStartup(t *testing.T) {
	dir := t.TempDir()
	m := manager(t, dir)
	check(t, os.WriteFile(dir+"/jobs/broken.revoke", []byte("{"), 0600))
	check(t, m.ResumeRevocations(nil))
}
