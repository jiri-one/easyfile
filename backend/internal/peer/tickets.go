package peer

import (
	"context"
	"crypto/rand"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type grant struct {
	Access
	Expires int64
}

type Access struct {
	ID, Subject  string
	Paths, Names map[string]bool
	Rights       api.Rights
	Context      context.Context `json:"-"`
}

type sessionID struct{ device, ticket string }

type session struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func (id *Identity) session(a claims) context.Context {
	k := sessionID{a.Subject, a.ID}
	s, ok := id.sessions[k]
	if !ok {
		if a.ExpiresAt == nil {
			s.ctx, s.cancel = context.WithCancel(context.Background())
		} else {
			s.ctx, s.cancel = context.WithDeadline(context.Background(), a.ExpiresAt.Time)
		}
		id.sessions[k] = s
	}
	return s.ctx
}

func (id *Identity) stop(k sessionID) {
	if s, ok := id.sessions[k]; ok {
		s.cancel()
		delete(id.sessions, k)
	}
}

type claims struct {
	jwt.RegisteredClaims
	// Two pairings can share the same whole-second JWT timestamp.
	Paired int64 `json:"paired,omitempty"`
}

func set(names []string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

func (id *Identity) Devices() []api.Device {
	id.mu.Lock()
	defer id.mu.Unlock()
	return append([]api.Device{}, id.state.Devices...)
}

func (id *Identity) stopDevice(device string) {
	for k := range id.sessions {
		if k.device == device {
			id.stop(k)
		}
	}
}

// A failed save must leave access revoked and allow another DELETE to retry it.
func (id *Identity) saveRevocation(removed bool) error {
	if !removed && !id.dirty {
		return &files.Error{Code: files.NotFound}
	}
	id.dirty = true
	return id.save(id.state)
}

func (id *Identity) Forget(device string) error {
	id.mu.Lock()
	defer id.mu.Unlock()
	before := len(id.state.Devices)
	id.state.Devices = slices.DeleteFunc(id.state.Devices, func(d api.Device) bool {
		return d.ID == device
	})
	id.state.Tickets = slices.DeleteFunc(id.state.Tickets, func(g grant) bool {
		return g.Subject == device
	})
	id.stopDevice(device)
	return id.saveRevocation(len(id.state.Devices) < before)
}

func (id *Identity) sign(device string, a claims) (string, error) {
	issued := time.Now()
	if a.ID == "" {
		issued = time.Unix(0, a.Paired)
	}
	a.Issuer, a.Subject, a.IssuedAt = key(id.digest), device, jwt.NewNumericDate(issued)
	return jwt.NewWithClaims(jwt.SigningMethodHS256, a).SignedString(id.state.Secret)
}

func (id *Identity) Issue(device string, req api.TicketRequest) (api.Ticket, error) {
	if len(req.Paths) == 0 || (req.Rights != api.Read && req.Rights != api.ReadMove && req.Rights != api.Write) {
		return api.Ticket{}, &files.Error{Code: files.Invalid}
	}
	id.mu.Lock()
	defer id.mu.Unlock()
	if !slices.ContainsFunc(id.state.Devices, func(d api.Device) bool {
		return d.ID == device
	}) {
		return api.Ticket{}, &files.Error{Code: files.Unauthorized}
	}
	var a claims
	a.ID = rand.Text()
	a.ExpiresAt = jwt.NewNumericDate(time.Now().Add(7 * 24 * time.Hour))
	token, err := id.sign(device, a)
	if err != nil {
		return api.Ticket{}, err
	}
	next := id.state
	now := time.Now().Unix()
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool {
		if g.Expires <= now {
			id.stop(sessionID{g.Subject, g.ID})
			return true
		}
		return false
	})
	next.Tickets = append(next.Tickets, grant{
		Access: Access{
			ID: a.ID, Subject: device, Paths: set(req.Paths), Names: set(req.Names), Rights: req.Rights,
		},
		Expires: a.ExpiresAt.Unix(),
	})
	if err := id.save(next); err != nil {
		return api.Ticket{}, err
	}
	return api.Ticket{ID: a.ID, Token: token}, nil
}

func (id *Identity) Revoke(device, tid string) error {
	id.mu.Lock()
	defer id.mu.Unlock()
	before := len(id.state.Tickets)
	id.state.Tickets = slices.DeleteFunc(id.state.Tickets, func(g grant) bool {
		return g.Subject == device && g.ID == tid
	})
	id.stop(sessionID{device, tid})
	return id.saveRevocation(len(id.state.Tickets) < before)
}

func (id *Identity) Authorize(token string) (*Access, error) {
	id.mu.Lock()
	secret, digest := id.state.Secret, id.digest
	id.mu.Unlock()
	var a claims
	_, err := jwt.ParseWithClaims(token, &a, func(*jwt.Token) (any, error) { return secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(key(digest)))
	denied := &files.Error{Code: files.Unauthorized}
	if err != nil || a.IssuedAt == nil || a.Subject == "" {
		return nil, denied
	}
	id.mu.Lock()
	defer id.mu.Unlock()
	if digest != id.digest {
		return nil, denied
	}
	access := Access{Subject: a.Subject}
	if a.ID != "" {
		i := slices.IndexFunc(id.state.Tickets, func(g grant) bool {
			return g.ID == a.ID && g.Subject == a.Subject && g.Expires > time.Now().Unix()
		})
		if a.ExpiresAt == nil || i < 0 {
			return nil, denied
		}
		access = id.state.Tickets[i].Access
	}
	for i, d := range id.state.Devices {
		if d.ID == a.Subject {
			if a.ID == "" && (a.Paired != d.Paired || a.IssuedAt.Unix() != time.Unix(0, d.Paired).Unix()) {
				return nil, denied
			}
			if time.Since(time.Unix(0, d.Seen)) >= time.Minute {
				id.state.Devices[i].Seen = time.Now().UnixNano()
				_ = id.save(id.state)
			}
			access.Context = id.session(a)
			return &access, nil
		}
	}
	return nil, denied
}
