package peer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type Proof struct {
	Name  string `json:"name"`
	Proof string `json:"proof"`
}

var errCode = &files.Error{Code: files.WrongCode}

func (id *Identity) Begin(addresses []string) api.Pairing {
	id.mu.Lock()
	defer id.mu.Unlock()
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var b [12]byte
	rand.Read(b[:])
	for i, v := range b {
		b[i] = alphabet[v&31]
	}
	code := string(b[:4]) + "-" + string(b[4:8]) + "-" + string(b[8:])
	id.pairing = api.Pairing{Code: code, Expires: time.Now().Add(10 * time.Minute).UnixNano(), Addresses: addresses}
	id.attempts = 0
	return id.pairing
}

func (id *Identity) End() {
	id.mu.Lock()
	defer id.mu.Unlock()
	id.pairing = api.Pairing{}
}

func (id *Identity) Pairing() bool {
	id.mu.Lock()
	defer id.mu.Unlock()
	return id.pairing.Expires > time.Now().UnixNano()
}

func proof(s *tls.ConnectionState, code, role string) (string, error) {
	binding, err := s.ExportKeyingMaterial("EXPORTER-EasyFile-pair-v1", nil, 32)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(strings.ToUpper(strings.ReplaceAll(code, "-", ""))))
	mac.Write([]byte(role))
	mac.Write(binding)
	return base64.RawStdEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (id *Identity) Accept(s *tls.ConnectionState, name string, p Proof) (Proof, api.Device, error) {
	id.mu.Lock()
	defer id.mu.Unlock()
	key := Key(s)
	now := time.Now().UnixNano()
	if key == "" || id.pairing.Expires <= now {
		return Proof{}, api.Device{}, errCode
	}
	want, err := proof(s, id.pairing.Code, "client")
	if err != nil || !hmac.Equal([]byte(want), []byte(p.Proof)) {
		id.attempts++
		if id.attempts >= 5 {
			id.pairing = api.Pairing{}
		}
		return Proof{}, api.Device{}, errCode
	}
	reply, err := proof(s, id.pairing.Code, "server")
	if err != nil {
		return Proof{}, api.Device{}, err
	}
	d := api.Device{Key: key, Name: p.Name, Paired: now, Seen: now}
	next := id.state
	next.Devices = append(slices.DeleteFunc(slices.Clone(next.Devices), func(old api.Device) bool { return old.Key == key }), d)
	if err := id.save(next); err != nil {
		return Proof{}, api.Device{}, err
	}
	id.pairing = api.Pairing{}
	return Proof{Name: name, Proof: reply}, d, nil
}

func (id *Identity) Pair(ctx context.Context, address, name, code string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cfg := id.ClientTLS("")
	// Only this connection uses a mutual proof in place of a stored pin.
	cfg.VerifyConnection = func(s tls.ConnectionState) error {
		if Key(&s) == "" {
			return errUnauthorized
		}
		return nil
	}
	dial := tls.Dialer{Config: cfg}
	conn, err := dial.DialContext(ctx, "tcp", address)
	if err != nil {
		return "", &files.Error{Code: files.Offline, Err: err}
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	s := conn.(*tls.Conn).ConnectionState()
	client, err := proof(&s, code, "client")
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(Proof{Name: name, Proof: client})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+address+"/v1/pair", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Close = true
	if err := req.Write(conn); err != nil {
		return "", &files.Error{Code: files.Offline, Err: err}
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return "", &files.Error{Code: files.Offline, Err: err}
	}
	defer resp.Body.Close()
	var reply Proof
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&reply) != nil {
		return "", errCode
	}
	want, err := proof(&s, code, "server")
	if err != nil || !hmac.Equal([]byte(want), []byte(reply.Proof)) {
		return "", errCode
	}
	return Key(&s), nil
}
