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
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type Identity struct {
	mu       sync.Mutex
	state    state
	dirty    bool
	path     string
	cert     tls.Certificate
	digest   [32]byte
	pairing  api.Pairing
	attempts int
	sessions map[sessionID]session
}

type state struct {
	Seed, Secret []byte
	Devices      []api.Device
	Tickets      []grant
}

func Load(dir string) (*Identity, error) {
	id := &Identity{path: filepath.Join(dir, "identity.json"), sessions: make(map[sessionID]session)}
	data, err := os.ReadFile(id.path)
	if errors.Is(err, os.ErrNotExist) {
		if err := id.Reset(); err != nil {
			return nil, err
		}
		return id, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &id.state); err != nil {
		return nil, err
	}
	if len(id.state.Seed) != ed25519.SeedSize || len(id.state.Secret) != 32 {
		return nil, errors.New("invalid machine key")
	}
	id.cert, id.digest, err = certificate(id.state.Seed)
	if err != nil {
		return nil, err
	}
	return id, nil
}

func (id *Identity) Reset() error {
	next := state{Seed: make([]byte, ed25519.SeedSize), Secret: make([]byte, 32)}
	rand.Read(next.Seed)
	rand.Read(next.Secret)
	id.mu.Lock()
	defer id.mu.Unlock()
	id.state.Devices, id.state.Tickets = nil, nil
	id.dirty = true
	id.pairing, id.attempts = api.Pairing{}, 0
	for k := range id.sessions {
		id.stop(k)
	}
	cert, digest, err := certificate(next.Seed)
	if err != nil {
		return err
	}
	if err := id.save(next); err != nil {
		return err
	}
	id.cert, id.digest = cert, digest
	return nil
}

func certificate(seed []byte) (tls.Certificate, [32]byte, error) {
	key := ed25519.NewKeyFromSeed(seed)
	pub := key.Public().(ed25519.PublicKey)
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, sha256.Sum256(pub), err
}

func (id *Identity) save(next state) error {
	if err := config.Save(id.path, next); err != nil {
		return err
	}
	id.state, id.dirty = next, false
	return nil
}

func key(hash [32]byte) string {
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(hash[:]))
}

func (id *Identity) Key() string {
	id.mu.Lock()
	defer id.mu.Unlock()
	return key(id.digest)
}

func (id *Identity) ServerTLS() *tls.Config {
	id.mu.Lock()
	defer id.mu.Unlock()
	return &tls.Config{
		Certificates: []tls.Certificate{id.cert}, MinVersion: tls.VersionTLS13, SessionTicketsDisabled: true,
	}
}

func ClientTLS(pin string) *tls.Config {
	return verify(func(hash [32]byte) error {
		if key(hash) != pin {
			return &files.Error{Code: files.HostKeyChanged}
		}
		return nil
	})
}

func verify(check func([32]byte) error) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The key pin replaces verification by a public CA.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			pub, ok := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
			if !ok {
				return &files.Error{Code: files.HostKeyChanged}
			}
			return check(sha256.Sum256(pub))
		},
	}
}
