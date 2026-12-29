package peer

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type Identity struct {
	mu       sync.Mutex
	state    state
	path     string
	cert     tls.Certificate
	key      string
	pairing  api.Pairing
	attempts int
}

type state struct {
	Seed    []byte
	Devices []api.Device
	Tickets []grant
}

var (
	errUnauthorized = &files.Error{Code: files.Unauthorized}
	errChanged      = &files.Error{Code: files.HostKeyChanged}
)

func Load(dir string) (*Identity, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	id := &Identity{path: filepath.Join(dir, "identity.json")}
	data, err := os.ReadFile(id.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		id.state.Seed = make([]byte, ed25519.SeedSize)
		rand.Read(id.state.Seed)
		if err := id.save(id.state); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, &id.state); err != nil {
			return nil, err
		}
		if len(id.state.Seed) != ed25519.SeedSize {
			return nil, errors.New("invalid machine key")
		}
	}
	private := ed25519.NewKeyFromSeed(id.state.Seed)
	public := private.Public().(ed25519.PublicKey)
	id.key = fingerprint(public)
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, public, private)
	if err != nil {
		return nil, err
	}
	id.cert = tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}
	return id, nil
}

func (id *Identity) save(next state) error {
	f, err := os.CreateTemp(filepath.Dir(id.path), ".identity-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(next)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), id.path)
	}
	if err == nil {
		id.state = next
	}
	return err
}

func fingerprint(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h[:]))
}

func (id *Identity) Key() string { return id.key }

func Key(s *tls.ConnectionState) string {
	if s == nil || len(s.PeerCertificates) != 1 {
		return ""
	}
	pub, ok := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return ""
	}
	return fingerprint(pub)
}

func (id *Identity) ServerTLS() *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{id.cert}, MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAnyClientCert, SessionTicketsDisabled: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if Key(&s) == "" {
				return errUnauthorized
			}
			return nil
		},
	}
}

func (id *Identity) ClientTLS(pin string) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{id.cert}, MinVersion: tls.VersionTLS13,
		// The key pin replaces verification by a public CA.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			if pin == "" || Key(&s) != pin {
				return errChanged
			}
			return nil
		},
	}
}

func (id *Identity) Devices() []api.Device {
	id.mu.Lock()
	defer id.mu.Unlock()
	return append([]api.Device{}, id.state.Devices...)
}

func (id *Identity) Recognize(key string) bool {
	id.mu.Lock()
	defer id.mu.Unlock()
	for i, d := range id.state.Devices {
		if d.Key == key {
			now := time.Now()
			if now.Sub(time.Unix(0, d.Seen)) >= time.Minute {
				id.state.Devices[i].Seen = now.UnixNano()
				_ = id.save(id.state)
			}
			return true
		}
	}
	return false
}

func (id *Identity) Forget(key string) error {
	id.mu.Lock()
	defer id.mu.Unlock()
	next := id.state
	next.Devices = slices.DeleteFunc(slices.Clone(next.Devices), func(d api.Device) bool { return d.Key == key })
	if len(next.Devices) == len(id.state.Devices) {
		return &files.Error{Code: files.NotFound}
	}
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool { return g.Owner == key || g.Holder == key })
	return id.save(next)
}
