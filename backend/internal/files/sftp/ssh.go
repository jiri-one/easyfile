package sftp

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	config "github.com/kevinburke/ssh_config"
	sftp "github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
)

type Config struct {
	Home, User, Agent string
}

func (c Config) read() (*config.Config, error) {
	f, err := os.Open(filepath.Join(c.Home, ".ssh", "config"))
	if errors.Is(err, os.ErrNotExist) {
		return &config.Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return config.Decode(f)
}

func (c Config) resolve(cfg *config.Config, conn api.Connection) api.SSHHost {
	alias, port, err := net.SplitHostPort(conn.Address)
	if err != nil {
		alias = strings.Trim(conn.Address, "[]")
	}
	get := func(key string) string { s, _ := cfg.Get(alias, key); return strings.Trim(s, "\"") }
	host := get("HostName")
	if host == "" {
		host = alias
	}
	if port == "" {
		port = get("Port")
	}
	if port == "" {
		port = "22"
	}
	user := conn.User
	if user == "" {
		user = get("User")
	}
	key := conn.KeyFile
	if key == "" {
		key = get("IdentityFile")
	}
	if strings.HasPrefix(key, "~/") {
		key = filepath.Join(c.Home, key[2:])
	}
	return api.SSHHost{Alias: alias, Address: net.JoinHostPort(host, port), User: user, KeyFile: key}
}

func (c Config) Hosts() ([]api.SSHHost, error) {
	cfg, err := c.read()
	if err != nil {
		return nil, err
	}
	hosts := []api.SSHHost{}
	seen := map[string]bool{}
	for _, host := range cfg.Hosts {
		for _, p := range host.Patterns {
			alias := p.String()
			if strings.ContainsAny(alias, "!*?") || seen[alias] {
				continue
			}
			seen[alias] = true
			hosts = append(hosts, c.resolve(cfg, api.Connection{Address: alias}))
		}
	}
	return hosts, nil
}

var knownMu sync.Mutex

func knownHost(home, approved string) ssh.HostKeyCallback {
	return func(addr string, remote net.Addr, pub ssh.PublicKey) error {
		knownMu.Lock()
		defer knownMu.Unlock()
		file := filepath.Join(home, ".ssh", "known_hosts")
		check, err := knownhosts.New(file)
		if err == nil {
			err = check(addr, remote, pub)
			if err == nil {
				return nil
			}
			e, ok := errors.AsType[*knownhosts.KeyError](err)
			if !ok || len(e.Want) > 0 {
				return &files.Error{Code: files.HostKeyChanged}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		fp := ssh.FingerprintSHA256(pub)
		if approved != fp {
			return &files.Error{Code: files.UnknownHost, Err: errors.New(fp)}
		}
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = f.WriteString("\n" + knownhosts.Line([]string{addr}, pub) + "\n")
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return err
	}
}

func knownAlgorithms(home, addr string, remote net.Addr) []string {
	check, err := knownhosts.New(filepath.Join(home, ".ssh", "known_hosts"))
	if err != nil {
		return nil
	}
	// The knownhosts callback returns all matching keys on a mismatch.
	empty, _ := ssh.NewPublicKey(make(ed25519.PublicKey, ed25519.PublicKeySize))
	mismatch, ok := errors.AsType[*knownhosts.KeyError](check(addr, remote, empty))
	if !ok {
		return nil
	}
	algos := ssh.SupportedAlgorithms().HostKeys
	known := func(algorithm string) bool {
		if algorithm == ssh.KeyAlgoRSASHA256 || algorithm == ssh.KeyAlgoRSASHA512 {
			algorithm = ssh.KeyAlgoRSA
		}
		for _, key := range mismatch.Want {
			if key.Key.Type() == algorithm {
				return true
			}
		}
		return false
	}
	slices.SortStableFunc(algos, func(a, b string) int {
		if known(a) == known(b) {
			return 0
		}
		if known(a) {
			return -1
		}
		return 1
	})
	return algos
}

func (c Config) Dial(ctx context.Context, conn api.Connection, answer api.Connect) (*FS, error) {
	cfg, err := c.read()
	if err != nil {
		return nil, err
	}
	host := c.resolve(cfg, conn)
	if host.User == "" {
		host.User = c.User
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var d net.Dialer
	var signers []ssh.Signer
	if c.Agent != "" {
		if socket, err := d.DialContext(ctx, "unix", c.Agent); err == nil {
			defer socket.Close()
			deadline, _ := ctx.Deadline()
			socket.SetDeadline(deadline)
			signers, _ = agent.NewClient(socket).Signers()
		}
	}
	keys := []string{host.KeyFile}
	if host.KeyFile == "" {
		dir := filepath.Join(c.Home, ".ssh")
		keys = []string{
			filepath.Join(dir, "id_ed25519"), filepath.Join(dir, "id_ecdsa"), filepath.Join(dir, "id_rsa"),
		}
	}
	for _, path := range keys {
		if b, err := os.ReadFile(path); err == nil {
			if s, err := ssh.ParsePrivateKey(b); err == nil {
				if host.KeyFile != "" {
					signers = append([]ssh.Signer{s}, signers...)
				} else {
					signers = append(signers, s)
				}
			}
		}
	}
	var methods []ssh.AuthMethod
	if len(signers) > 0 {
		methods = append(methods, ssh.PublicKeys(signers...))
	}
	if answer.Password != "" {
		methods = append(methods, ssh.Password(answer.Password))
	}
	raw, err := d.DialContext(ctx, "tcp", host.Address)
	if err != nil {
		return nil, &files.Error{Code: files.Offline, Err: err}
	}
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	bounded := remote.Bound(raw)
	cc, ch, req, err := ssh.NewClientConn(bounded, host.Address, &ssh.ClientConfig{
		User: host.User, Auth: methods, HostKeyCallback: knownHost(c.Home, answer.HostKey),
		HostKeyAlgorithms: knownAlgorithms(c.Home, host.Address, raw.RemoteAddr()),
	})
	if err != nil {
		raw.Close()
		if e, ok := errors.AsType[*files.Error](err); ok {
			return nil, e
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, &files.Error{Code: files.NeedsPassword}
		}
		return nil, &files.Error{Code: files.Offline, Err: err}
	}
	sshClient := ssh.NewClient(cc, ch, req)
	f := &FS{ssh: sshClient, conn: bounded}
	if err := f.start(); err != nil {
		sshClient.Close()
		return nil, err
	}
	return f, nil
}

func (f *FS) start() error {
	session, err := f.ssh.NewSession()
	if err != nil {
		return err
	}
	input, err := session.StdinPipe()
	if err != nil {
		return err
	}
	output, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	if err := session.RequestSubsystem("sftp"); err != nil {
		return err
	}
	go f.keepAlive()
	f.packets = &packets{in: bufio.NewReader(output), slot: make(chan struct{}, 1)}
	f.client, err = sftp.NewClientPipe(f.packets, input,
		sftp.MaxConcurrentRequestsPerFile(32), sftp.UseConcurrentWrites(true))
	if err != nil {
		return err
	}
	dir, err := f.client.Getwd()
	if err != nil {
		return err
	}
	f.home = local.Encode(dir)
	return nil
}

func (f *FS) keepAlive() {
	// Session.Wait returns immediately for a subsystem started without a shell.
	done := make(chan struct{})
	go func() {
		f.ssh.Wait()
		close(done)
	}()
	ticker := time.NewTicker(remote.Timeout / 2)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			// Even a negative reply confirms the connection while SFTP waits for disk.
			release := f.conn.Active()
			_, _, err := f.ssh.SendRequest("keepalive@openssh.com", true, nil)
			release()
			if err != nil {
				return
			}
		}
	}
}
