package peer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

var codes = base32.NewEncoding("ABCDEFGHJKLMNPQRSTUVWXYZ23456789").WithPadding(base32.NoPadding)
var errCode = &files.Error{Code: files.WrongCode}

func normalize(code string) string {
	return strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(code))
}

func (id *Identity) Begin(addresses []string) api.Pairing {
	id.mu.Lock()
	defer id.mu.Unlock()
	var b [10]byte
	copy(b[:7], id.digest[:])
	rand.Read(b[7:])
	code := codes.EncodeToString(b[:])
	id.pairing = api.Pairing{
		Code:    code[:4] + "-" + code[4:8] + "-" + code[8:12] + "-" + code[12:],
		Expires: time.Now().Add(10 * time.Minute).UnixNano(), Addresses: addresses,
	}
	id.attempts = 0
	return id.pairing
}

func (id *Identity) End() {
	id.mu.Lock()
	defer id.mu.Unlock()
	id.pairing = api.Pairing{}
}

type Join struct {
	Machine string `json:"machine"`
	Name    string `json:"name"`
	Code    string `json:"code"`
}

type Welcome struct {
	Name  string `json:"name"`
	Token string `json:"token"`
}

func ValidKey(machine string) bool {
	if len(machine) != 52 {
		return false
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(machine))
	return err == nil && len(raw) == 32 && key([32]byte(raw)) == machine
}

func (id *Identity) Accept(p Join) (string, api.Device, error) {
	id.mu.Lock()
	defer id.mu.Unlock()
	now := time.Now().UnixNano()
	if id.pairing.Expires <= now {
		return "", api.Device{}, errCode
	}
	if subtle.ConstantTimeCompare([]byte(normalize(p.Code)), []byte(normalize(id.pairing.Code))) != 1 {
		id.attempts++
		if id.attempts >= 5 {
			id.pairing = api.Pairing{}
		}
		return "", api.Device{}, errCode
	}
	if !ValidKey(p.Machine) {
		return "", api.Device{}, &files.Error{Code: files.Invalid}
	}
	d := api.Device{ID: p.Machine, Name: p.Name, Paired: now, Seen: now}
	token, err := id.sign(d.ID, claims{Paired: now})
	if err != nil {
		return "", api.Device{}, err
	}
	next := id.state
	next.Devices = slices.DeleteFunc(slices.Clone(next.Devices), func(old api.Device) bool {
		return old.ID == d.ID
	})
	next.Devices = append(next.Devices, d)
	next.Tickets = slices.DeleteFunc(slices.Clone(next.Tickets), func(g grant) bool {
		return g.Subject == d.ID
	})
	if err := id.save(next); err != nil {
		return "", api.Device{}, err
	}
	id.stopDevice(d.ID)
	id.pairing = api.Pairing{}
	return token, d, nil
}

func Pair(ctx context.Context, target api.Peer, join Join) (api.Peer, string, error) {
	raw, err := codes.DecodeString(normalize(join.Code))
	if err != nil || len(raw) != 10 {
		return api.Peer{}, "", errCode
	}
	cfg := verify(func(hash [32]byte) error {
		if subtle.ConstantTimeCompare(raw[:7], hash[:7]) != 1 {
			return errCode
		}
		target.Key = key(hash)
		return nil
	})
	tr := &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
	body, err := json.Marshal(join)
	if err != nil {
		return api.Peer{}, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	endpoint := "https://" + target.Address + "/v1/pair"
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return api.Peer{}, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := tr.RoundTrip(req)
	if err != nil {
		if e, ok := errors.AsType[*files.Error](err); ok {
			return api.Peer{}, "", e
		}
		return api.Peer{}, "", &files.Error{Code: files.Offline, Err: err}
	}
	defer resp.Body.Close()
	var reply Welcome
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode != 200 || decoder.Decode(&reply) != nil || reply.Token == "" {
		return api.Peer{}, "", errCode
	}
	target.Token = reply.Token
	return target, reply.Name, nil
}
