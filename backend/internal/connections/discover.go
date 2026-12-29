package connections

import (
	"context"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func (m *Manager) paired(e *entry, target api.Peer) *remote.Client {
	var client *remote.Client
	find := func(ctx context.Context, old string) string {
		addr := m.lookup(ctx, target.Key, old)
		if addr == "" || addr == old {
			return ""
		}
		// The DNS reply is a hint until both the key and our token have been verified.
		moved := target
		moved.Address = addr
		candidate := remote.New(moved)
		defer candidate.Close()
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if _, err := candidate.Info(ctx); err != nil {
			return ""
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.entries[e.ID] != e || e.fs != client && e.dialing == nil || Address(e.Address) != old {
			return ""
		}
		previous := e.Address
		e.Address = addr
		if err := m.save(); err != nil {
			e.Address = previous
			return ""
		}
		m.changed(e)
		return addr
	}
	observe := func(err error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.entries[e.ID] != e || e.fs != client {
			return
		}
		if err == nil {
			if e.State == api.Online {
				return
			}
			e.State, e.Error = api.Online, nil
		} else {
			if e.State == api.Offline && e.Error != nil && e.Error.Code == files.CodeOf(err) {
				return
			}
			e.State = api.Offline
			e.Error = &api.Error{Code: files.CodeOf(err), Message: err.Error()}
		}
		m.changed(e)
	}
	client = remote.Paired(target, find, observe)
	return client
}
