package peer

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type grant struct {
	ID, Owner, Holder string
	Digest            [32]byte
	Expires           int64
	Rights            api.Rights
	Roots             []anchor
}

type anchor struct {
	Path     []byte
	Dir      bool
	Dev, Ino uint64
}

func clean(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}

func randomID(size int) string {
	b := make([]byte, size)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (id *Identity) Issue(owner string, req api.TicketRequest) (api.Ticket, error) {
	if len(req.Paths) == 0 || len(req.Holder) != 52 || (req.Rights != api.Read && req.Rights != api.ReadMove && req.Rights != api.Write) {
		return api.Ticket{}, &files.Error{Code: files.Invalid}
	}
	t := api.Ticket{ID: randomID(16), Ticket: randomID(32)}
	g := grant{ID: t.ID, Owner: owner, Holder: req.Holder, Digest: sha256.Sum256([]byte(t.Ticket)), Expires: time.Now().Add(7 * 24 * time.Hour).UnixNano(), Rights: req.Rights}
	for _, p := range req.Paths {
		if !clean(p) {
			return api.Ticket{}, &files.Error{Code: files.Invalid}
		}
		info, err := os.Lstat(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return api.Ticket{}, files.Wrap(p, err)
		}
		dir := err == nil && info.IsDir()
		if !dir {
			info, err = os.Stat(filepath.Dir(p))
			if err != nil {
				return api.Ticket{}, files.Wrap(p, err)
			}
		}
		s := info.Sys().(*syscall.Stat_t)
		g.Roots = append(g.Roots, anchor{Path: []byte(p), Dir: dir, Dev: uint64(s.Dev), Ino: s.Ino})
	}
	id.mu.Lock()
	defer id.mu.Unlock()
	next := id.state
	now := time.Now().UnixNano()
	next.Tickets = append(slices.DeleteFunc(slices.Clone(next.Tickets), func(old grant) bool { return old.Expires <= now }), g)
	if err := id.save(next); err != nil {
		return api.Ticket{}, err
	}
	return t, nil
}

func (id *Identity) Revoke(owner, tid string) error {
	id.mu.Lock()
	defer id.mu.Unlock()
	next := id.state
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool { return g.Owner == owner && g.ID == tid })
	if len(next.Tickets) == len(id.state.Tickets) {
		return &files.Error{Code: files.NotFound}
	}
	return id.save(next)
}

type Access struct{ grant }

func (id *Identity) Authorize(key, token string) (*Access, error) {
	digest := sha256.Sum256([]byte(token))
	id.mu.Lock()
	defer id.mu.Unlock()
	for _, g := range id.state.Tickets {
		if hmac.Equal(digest[:], g.Digest[:]) && key == g.Holder && g.Expires > time.Now().UnixNano() {
			return &Access{g}, nil
		}
	}
	return nil, errUnauthorized
}

// An absolute grant can be replaced while the service is down.
func (a *Access) Root(path string) (*os.Root, string, error) {
	if clean(path) {
		for _, r := range a.Roots {
			base := string(r.Path)
			if path != base && (!r.Dir || !strings.HasPrefix(path, strings.TrimSuffix(base, "/")+"/")) {
				continue
			}
			if !r.Dir {
				base = filepath.Dir(base)
			}
			root, err := os.OpenRoot(base)
			if err != nil {
				return nil, "", files.Wrap(path, err)
			}
			info, err := root.Stat(".")
			if err == nil {
				st := info.Sys().(*syscall.Stat_t)
				if uint64(st.Dev) == r.Dev && st.Ino == r.Ino {
					rel, err := filepath.Rel(base, path)
					if err == nil {
						return root, rel, nil
					}
				}
			}
			root.Close()
		}
	}
	return nil, "", errUnauthorized
}

func (a *Access) Tree(p string) bool {
	for _, r := range a.Roots {
		base := string(r.Path)
		if r.Dir && (p == base || strings.HasPrefix(p, strings.TrimSuffix(base, "/")+"/")) {
			return true
		}
	}
	return false
}
