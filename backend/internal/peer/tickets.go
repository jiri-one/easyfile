package peer

import (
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
	ID, Subject string
	Paths       map[string]bool
	Rights      api.Rights
}

type claims struct {
	jwt.RegisteredClaims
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

func (id *Identity) Forget(device string) error {
	id.mu.Lock()
	defer id.mu.Unlock()
	next := id.state
	next.Devices = slices.DeleteFunc(slices.Clone(next.Devices), func(d api.Device) bool {
		return d.ID == device
	})
	if len(next.Devices) == len(id.state.Devices) {
		return &files.Error{Code: files.NotFound}
	}
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool {
		return g.Subject == device
	})
	return id.save(next)
}

func (id *Identity) sign(device string, a claims) (string, error) {
	a.Issuer, a.Subject, a.IssuedAt = id.Key(), device, jwt.NewNumericDate(time.Now())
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
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool { return g.Expires <= now })
	next.Tickets = append(next.Tickets, grant{
		Access:  Access{ID: a.ID, Subject: device, Paths: set(req.Paths), Rights: req.Rights},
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
	next := id.state
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool {
		return g.Subject == device && g.ID == tid
	})
	if len(next.Tickets) == len(id.state.Tickets) {
		return &files.Error{Code: files.NotFound}
	}
	return id.save(next)
}

func (id *Identity) Authorize(token string) (*Access, error) {
	id.mu.Lock()
	secret := id.state.Secret
	id.mu.Unlock()
	var a claims
	_, err := jwt.ParseWithClaims(token, &a, func(*jwt.Token) (any, error) { return secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(id.Key()), jwt.WithIssuedAt())
	denied := &files.Error{Code: files.Unauthorized}
	if err != nil || a.IssuedAt == nil || a.Subject == "" {
		return nil, denied
	}
	id.mu.Lock()
	defer id.mu.Unlock()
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
			if time.Since(time.Unix(0, d.Seen)) >= time.Minute {
				id.state.Devices[i].Seen = time.Now().UnixNano()
				_ = id.save(id.state)
			}
			return &access, nil
		}
	}
	return nil, denied
}
