package connections

import (
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func TestConnections(t *testing.T) {
	d := config.Dirs{Home: t.TempDir(), Config: t.TempDir(), State: t.TempDir()}
	var events []api.Event
	load := func() *Manager {
		m, err := Load(d, nil, func(e api.Event) { events = append(events, e) })
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := load()
	c, err := m.Store("", api.Connection{Name: "Local", Kind: api.EasyFile, Address: "127.0.0.1"})
	if err != nil || c.State != api.Offline || c.ID == "local" {
		t.Fatal(c, err)
	}
	if _, err := m.Resolve(t.Context(), api.Location{FS: c.ID}); files.CodeOf(err) != files.NeedsCode {
		t.Fatal(err)
	}
	if len(events) != 3 || events[1].Connection.State != api.Connecting ||
		events[2].Connection.Error.Code != files.NeedsCode {
		t.Fatal(events)
	}
	other, err := m.Store("", c)
	if err != nil || c.ID == other.ID {
		t.Fatal(other, err)
	}
	if err := m.Remove(other.ID); err != nil {
		t.Fatal(err)
	}
	m.Close()
	m = load()
	defer m.Close()
	if l := m.List(); len(l) != 1 || l[0] != c {
		t.Fatal(l)
	}
	if i, err := os.Stat(m.path); err != nil || i.Mode().Perm() != 0600 {
		t.Fatal(i, err)
	}
	other, err = m.Store("", api.Connection{Name: "Peer", Kind: api.EasyFile, Address: "127.0.0.1"})
	if err != nil || other.ID != "peer-2" {
		t.Fatal(other, err)
	}
	ftp, err := m.Store("", api.Connection{Name: "phone", Kind: api.FTP, Address: "ftp://phone"})
	if err != nil {
		t.Fatal(err)
	}
	m.entries[ftp.ID].Key = "first key"
	ftp.User = "another"
	if _, err := m.Store(ftp.ID, ftp); err != nil || m.entries[ftp.ID].Key != "first key" {
		t.Fatal("changing the user lost the server key", err)
	}
	ftp.Address = "ftps://other"
	if _, err := m.Store(ftp.ID, ftp); err != nil || m.entries[ftp.ID].Key != "" {
		t.Fatal("another FTP server inherited the old key", err)
	}
}
