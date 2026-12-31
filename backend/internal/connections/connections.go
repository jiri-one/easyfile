package connections

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/ftp"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/sftp"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

type saved struct {
	api.Connection
	Key      string `json:"key,omitempty"`
	Token    string `json:"token,omitempty"`
	Password string `json:"password,omitempty"`
}

type entry struct {
	saved
	password string
	fs       files.FS
	dialing  chan struct{}
}

type Manager struct {
	mu      sync.Mutex
	path    string
	state   string
	entries map[string]*entry
	join    func() peer.Join
	publish func(api.Event)
	SSH     sftp.Config
	lookup  func(context.Context, string, string) string
}

var (
	invalid = &files.Error{Code: files.Invalid}
	missing = &files.Error{Code: files.NotFound}
)

func Load(d config.Dirs, join func() peer.Join, publish func(api.Event)) (*Manager, error) {
	m := &Manager{
		path: filepath.Join(d.Config, "connections.json"), state: d.State, entries: make(map[string]*entry),
		join: join, publish: publish, lookup: peer.Find,
		SSH: sftp.Config{Home: d.Home, User: os.Getenv("USER"), Agent: os.Getenv("SSH_AUTH_SOCK")},
	}
	b, err := os.ReadFile(m.path)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	var values []saved
	if err = json.Unmarshal(b, &values); err != nil {
		return nil, err
	}
	for _, v := range values {
		if !valid(v.Connection) || slug(v.ID) != v.ID || reserved(v.ID) || m.entries[v.ID] != nil {
			return nil, invalid
		}
		v.State, v.Error = api.Offline, nil
		m.entries[v.ID] = &entry{saved: v}
	}
	return m, nil
}

func (m *Manager) save() error {
	out := make([]saved, 0, len(m.entries))
	for _, e := range m.entries {
		v := e.saved
		v.State, v.Error = api.Offline, nil
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b saved) int { return strings.Compare(a.ID, b.ID) })
	return config.Save(m.path, out)
}

func reserved(id string) bool {
	return id == "" || id == api.Local || id == api.PeerFS
}

func (m *Manager) welcomeName(e *entry, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return e.Name
	}
	taken := make(map[string]bool, len(m.entries))
	for _, other := range m.entries {
		if other != e {
			taken[strings.ToLower(other.Name)] = true
		}
	}
	candidate := name
	for i := 2; taken[strings.ToLower(candidate)]; i++ {
		candidate = name + "-" + strconv.Itoa(i)
	}
	if len(candidate) > 128 {
		return e.Name
	}
	return candidate
}

func slug(s string) string {
	var b strings.Builder
	separator := func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
	for _, word := range strings.FieldsFunc(strings.ToLower(s), separator) {
		if b.Len() != 0 {
			b.WriteByte('-')
		}
		b.WriteString(word)
	}
	return b.String()
}

func valid(c api.Connection) bool {
	if strings.TrimSpace(c.Name) == "" || len(c.Name) > 128 ||
		c.Address == "" || (c.Path != "" && !local.ValidPath(c.Path)) {
		return false
	}
	a := c.Address
	switch c.Kind {
	case api.SFTP, api.EasyFile:
	case api.FTP:
		a = strings.TrimPrefix(strings.TrimPrefix(a, "ftps://"), "ftp://")
	default:
		return false
	}
	if a == "" || strings.ContainsAny(a, "/\\?#@ \t\r\n\x00") {
		return false
	}
	host, port, err := net.SplitHostPort(a)
	if err == nil {
		n, e := strconv.ParseUint(port, 10, 16)
		return e == nil && n > 0 && host != ""
	}
	return !strings.Contains(a, ":") || net.ParseIP(strings.Trim(a, "[]")) != nil
}

func Address(a string) string {
	if _, _, err := net.SplitHostPort(a); err == nil {
		return a
	}
	return net.JoinHostPort(strings.Trim(a, "[]"), strconv.Itoa(api.Port))
}

func (m *Manager) List() []api.Connection {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]api.Connection, 0, len(m.entries))
	for _, v := range m.entries {
		list = append(list, v.Connection)
	}
	slices.SortFunc(list, func(a, b api.Connection) int { return strings.Compare(a.ID, b.ID) })
	return list
}

func (m *Manager) changed(e *entry) {
	c := e.Connection
	m.publish(api.Event{Type: api.ConnectionEvent, Connection: &c})
}

func (m *Manager) Store(id string, c api.Connection) (api.Connection, error) {
	if !valid(c) {
		return api.Connection{}, invalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.entries[id]
	if id == "" {
		base := slug(c.Name)
		if base == "" {
			base = "connection"
		}
		id = base
		for i := 2; reserved(id) || m.entries[id] != nil; i++ {
			id = base + "-" + strconv.Itoa(i)
		}
	} else if old == nil {
		return api.Connection{}, missing
	}
	c.ID, c.State, c.Error = id, api.Offline, nil
	e := &entry{saved: saved{Connection: c}}
	if old != nil && old.Kind == c.Kind {
		if c.Kind != api.FTP || old.Address == c.Address {
			e.Key, e.Token = old.Key, old.Token
		}
		if old.Address == c.Address && old.User == c.User {
			e.Password, e.password = old.Password, old.password
		}
	}
	m.entries[id] = e
	if err := m.save(); err != nil {
		if old != nil {
			m.entries[id] = old
		} else {
			delete(m.entries, id)
		}
		return api.Connection{}, err
	}
	closeFS(old)
	m.changed(e)
	return c, nil
}

func closeFS(e *entry) {
	if e != nil && e.fs != nil {
		if c, ok := e.fs.(io.Closer); ok {
			c.Close()
		}
	}
}

func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[id]
	if e == nil {
		return missing
	}
	delete(m.entries, id)
	if err := m.save(); err != nil {
		m.entries[id] = e
		return err
	}
	closeFS(e)
	m.publish(api.Event{Type: api.ConnectionRemoved, ID: id})
	return nil
}

func (m *Manager) Disconnect(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[id]
	if e == nil {
		return missing
	}
	next := &entry{saved: e.saved}
	next.State, next.Error = api.Offline, nil
	m.entries[id] = next
	closeFS(e)
	m.changed(next)
	return nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		closeFS(e)
	}
	clear(m.entries)
}

func (m *Manager) Peer(id string) (api.Peer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[id]
	if e == nil || e.Kind != api.EasyFile {
		return api.Peer{}, false
	}
	return api.Peer{Key: e.Key, Address: Address(e.Address), Token: e.Token}, true
}

func (m *Manager) Keys() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make(map[string]string)
	for id, e := range m.entries {
		if e.Kind == api.EasyFile && e.Key != "" {
			keys[id] = e.Key
		}
	}
	return keys
}

func (m *Manager) Resolve(ctx context.Context, l api.Location) (files.FS, error) {
	_, f, err := m.Connect(ctx, l.FS, api.Connect{})
	return f, err
}

func (m *Manager) Connect(ctx context.Context, id string, a api.Connect) (api.Connection, files.FS, error) {
	m.mu.Lock()
	e := m.entries[id]
	if e == nil {
		m.mu.Unlock()
		return api.Connection{}, nil, missing
	}
	if e.dialing != nil {
		done := e.dialing
		m.mu.Unlock()
		select {
		case <-done:
			return m.Connect(ctx, id, a)
		case <-ctx.Done():
			return api.Connection{}, nil, ctx.Err()
		}
	}
	if e.fs != nil && e.State == api.Online && a == (api.Connect{}) {
		c, f := e.Connection, e.fs
		m.mu.Unlock()
		return c, f, nil
	}
	closeFS(e)
	e.fs, e.State, e.Error = nil, api.Connecting, nil
	e.dialing = make(chan struct{})
	m.changed(e)
	in := e.saved
	if a.Password == "" {
		a.Password = e.password
		if a.Password == "" {
			a.Password = in.Password
		}
	}
	m.mu.Unlock()
	next := in
	f, err := m.dial(ctx, e, &next, a)
	m.mu.Lock()
	defer m.mu.Unlock()
	close(e.dialing)
	e.dialing = nil
	if m.entries[id] != e {
		closeFS(&entry{fs: f})
		return api.Connection{}, nil, missing
	}
	if in.Kind == api.EasyFile {
		if err == nil && next.Token != e.Token {
			err = &files.Error{Code: files.Offline}
		}
	} else if err == nil || in.Kind == api.FTP && next.Key != "" && files.CodeOf(err) == files.NeedsPassword {
		e.Key = next.Key
		if err == nil && a.Save {
			e.Password = a.Password
		}
		if e.Key != in.Key || e.Password != in.Password {
			if saveErr := m.save(); saveErr != nil {
				err = saveErr
				e.saved = in
			}
		}
	}
	if err != nil {
		closeFS(&entry{fs: f})
		e.State = api.Offline
		e.Error = &api.Error{Code: files.CodeOf(err), Message: err.Error()}
		m.changed(e)
		return e.Connection, nil, err
	}
	e.State, e.fs, e.password = api.Online, f, a.Password
	m.changed(e)
	if ssh, ok := f.(*sftp.FS); ok {
		ssh.Reconnect = func(ctx context.Context) (*sftp.FS, error) {
			m.mu.Lock()
			valid := m.entries[id] == e
			m.mu.Unlock()
			if !valid {
				return nil, missing
			}
			_, current, err := m.Connect(ctx, id, api.Connect{})
			if err != nil {
				return nil, err
			}
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.entries[id] != e {
				return nil, missing
			}
			return current.(*sftp.FS), nil
		}
		go func() {
			ssh.Wait()
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.entries[id] == e && e.fs == ssh {
				e.State, e.fs = api.Offline, nil
				e.Error = &api.Error{Code: files.Offline, Message: "connection lost"}
				m.changed(e)
			}
		}()
	}
	return e.Connection, f, nil
}

func (m *Manager) savePairing(e *entry, v saved) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries[e.ID] != e {
		return missing
	}
	e.Key, e.Token = v.Key, v.Token
	if e.Name == e.Address {
		e.Name = m.welcomeName(e, v.Name)
	}
	for _, other := range m.entries {
		if other != e && other.Kind == api.EasyFile && other.Key == v.Key {
			closeFS(other)
			other.Token, other.fs, other.State, other.Error = v.Token, nil, api.Offline, nil
			m.changed(other)
		}
	}
	// The server has already invalidated the previous token.
	return m.save()
}

func (m *Manager) dial(ctx context.Context, e *entry, v *saved, a api.Connect) (files.FS, error) {
	switch v.Kind {
	case api.SFTP:
		f, err := m.SSH.Dial(ctx, v.Connection, a)
		if err != nil {
			return nil, err
		}
		return f, nil
	case api.FTP:
		f, key, err := ftp.Dial(ctx, v.Connection, a, v.Key)
		v.Key = key
		if err != nil {
			return nil, err
		}
		f.StateDir = m.state
		return f, nil
	}
	target := api.Peer{Address: Address(v.Address), Key: v.Key, Token: v.Token}
	if a.Code != "" {
		var err error
		join := m.join()
		join.Code = a.Code
		target, v.Name, err = peer.Pair(ctx, target, join)
		if err != nil {
			return nil, err
		}
		v.Key, v.Token = target.Key, target.Token
		if err := m.savePairing(e, *v); err != nil {
			return nil, err
		}
	}
	if target.Key == "" || target.Token == "" {
		return nil, &files.Error{Code: files.NeedsCode}
	}
	client := m.paired(e, target)
	_, err := client.Info(ctx)
	if files.CodeOf(err) == files.Unauthorized {
		err = &files.Error{Code: files.NeedsCode}
	}
	return client, err
}
