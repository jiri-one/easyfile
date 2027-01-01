package ftp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	ftp "github.com/jlaffaye/ftp"
)

type FS struct {
	StateDir                           string
	address, user, password, home, key string
	tls                                *tls.Config
	mu                                 sync.Mutex
	closed, mlsd                       bool
	slots                              chan *session
	download                           chan struct{}
	idle                               chan *download
}

func Dial(ctx context.Context, conn api.Connection, answer api.Connect, key string) (*FS, string, error) {
	address := strings.TrimPrefix(strings.TrimPrefix(conn.Address, "ftps://"), "ftp://")
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = strings.Trim(address, "[]")
		address = net.JoinHostPort(host, "21")
	}
	f := &FS{
		address: address, user: conn.User, password: answer.Password,
		slots: make(chan *session, 2), download: make(chan struct{}, 1), idle: make(chan *download, 1),
	}
	f.tls = &tls.Config{
		ServerName: host, MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(4),
		// A self-signed certificate can be confirmed by its public key.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			leaf := s.PeerCertificates[0]
			fingerprint := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
			pin := "SHA256:" + base64.RawStdEncoding.EncodeToString(fingerprint[:])
			if f.key != "" {
				if pin != f.key {
					return &files.Error{Code: files.HostKeyChanged}
				}
				return nil
			}
			if key == "" && answer.HostKey != "" && pin != answer.HostKey {
				return &files.Error{Code: files.UnknownHost, Err: errors.New(pin)}
			}
			if pin != key && (key != "" || answer.HostKey == "") {
				chain := x509.NewCertPool()
				for _, cert := range s.PeerCertificates[1:] {
					chain.AddCert(cert)
				}
				if _, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: chain}); err != nil {
					if key != "" {
						return &files.Error{Code: files.HostKeyChanged}
					}
					return &files.Error{Code: files.UnknownHost, Err: errors.New(pin)}
				}
			}
			f.key = pin
			return nil
		},
	}
	if f.user == "" {
		f.user = "anonymous"
		if f.password == "" {
			f.password = "anonymous"
		}
	}
	c, err := f.dial(ctx)
	if files.CodeOf(err) == files.Unsupported {
		if key != "" || answer.HostKey != "" {
			return nil, "", &files.Error{Code: files.HostKeyChanged}
		}
		if !strings.HasPrefix(conn.Address, "ftps://") {
			f.tls = nil
			c, err = f.dial(ctx)
		}
	}
	if err != nil {
		return nil, f.key, err
	}
	home, err := workingDir(c)
	if end := c.end(err); end != nil {
		c.Quit()
		return nil, f.key, end
	}
	if err != nil {
		home = "/"
	}
	f.home = local.Encode(home)
	f.slots <- c
	f.mlsd = c.IsTimePreciseInList()
	if f.mlsd {
		f.slots <- nil
	}
	return f, f.key, nil
}

func workingDir(c *session) (dir string, err error) {
	defer func() {
		// The library panics when the path has only one of its quotes.
		if recover() != nil {
			err = errors.ErrUnsupported
		}
	}()
	return c.CurrentDir()
}

type dataTLS struct {
	*tls.Conn
	uploading bool
}

func (c *dataTLS) Handshake() error {
	c.uploading = true
	return c.Conn.Handshake()
}

func (c *dataTLS) Write(b []byte) (int, error) {
	c.uploading = true
	return c.Conn.Write(b)
}

func (c *dataTLS) Close() error {
	if c.uploading && c.CloseWrite() == nil {
		// Unread TLS 1.3 tickets can otherwise reset TCP before the upload arrives.
		var b [1]byte
		c.Read(b[:])
	}
	return c.Conn.Close()
}

type timedConn struct{ net.Conn }

func (t timedConn) Read(b []byte) (int, error) {
	t.SetReadDeadline(time.Now().Add(30 * time.Second))
	return t.Conn.Read(b)
}

func (t timedConn) Write(b []byte) (int, error) {
	t.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return t.Conn.Write(b)
}

// The FTP library collects a whole reply before returning, including the greeting.
type controlConn struct {
	net.Conn
	size  atomic.Int64
	ended atomic.Pointer[error]
}

var controlLimit = &files.Error{Code: files.Invalid, Err: errors.New("FTP control reply too large")}

func (c *controlConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.size.Add(int64(n)) > 1<<20 {
		n, err = 0, controlLimit
	}
	if err != nil {
		// The next command would get the answer that comes late.
		c.ended.CompareAndSwap(nil, &err)
		c.Close()
	}
	return n, err
}

func (c *controlConn) Write(p []byte) (int, error) {
	c.size.Store(0)
	return c.Conn.Write(p)
}

type session struct {
	*ftp.ServerConn
	tcp             *net.TCPConn
	control         *controlConn
	probed, listAll bool
	listing         *listingConn
}

type listingConn struct {
	net.Conn
	size, lines int
	exceeded    bool
}

func (c *listingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.size += n
	c.lines += bytes.Count(p[:n], []byte{'\n'})
	if c.size > 32<<20 || c.lines > 1<<18 {
		c.exceeded = true
		return 0, io.EOF
	}
	return n, err
}

func (f *FS) dial(ctx context.Context) (*session, error) {
	session := new(session)
	first := true
	dial := func(network, address string) (net.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		call := context.Background()
		if first {
			call = ctx
		}
		raw, err := d.DialContext(call, network, address)
		if err != nil {
			return nil, err
		}
		var c net.Conn = timedConn{raw}
		if first {
			first = false
			session.tcp, session.control = raw.(*net.TCPConn), &controlConn{Conn: c}
			// As in remote.Bound. An upload needs the ordinary end of its own connection.
			session.tcp.SetLinger(0)
			c = session.control
		} else {
			if f.tls != nil {
				c = &dataTLS{Conn: tls.Client(c, f.tls)}
			}
			if session.listing != nil {
				session.listing.Conn = c
				c = session.listing
			}
		}
		return c, nil
	}
	opts := []ftp.DialOption{ftp.DialWithDialFunc(dial), ftp.DialWithShutTimeout(10 * time.Second)}
	if f.tls != nil {
		opts = append(opts, ftp.DialWithExplicitTLS(f.tls))
	}
	c, err := ftp.Dial(f.address, opts...)
	if err != nil {
		if errors.Is(err, controlLimit) {
			return nil, controlLimit
		}
		if f.tls != nil && !first && files.CodeOf(wrap("", err)) == files.Unsupported {
			return nil, &files.Error{Code: files.Unsupported}
		}
		return nil, &files.Error{Code: files.Offline, Err: err}
	}
	if err := c.Login(f.user, f.password); err != nil {
		c.Quit()
		if coded, ok := errors.AsType[*files.Error](err); ok {
			return nil, coded
		}
		if files.CodeOf(wrap("", err)) == files.Offline {
			return nil, &files.Error{Code: files.Offline}
		}
		return nil, &files.Error{Code: files.NeedsPassword}
	}
	session.ServerConn = c
	return session, nil
}

// end returns why no other command can use this session. The library accepts an answer that was cut short.
func (c *session) end(err error) error {
	if ended := c.control.ended.Load(); ended != nil {
		err = *ended
	} else if files.CodeOf(wrap("", err)) != files.Offline {
		return nil
	}
	return wrap("", err)
}

func (c *session) goodbye() {
	// No answer is awaited, and the server has to learn about the end even when the line is down just now.
	c.tcp.SetLinger(-1)
	c.Quit()
}

func (f *FS) Close() error {
	defer f.discardIdle()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.slots)
		for c := range f.slots {
			if c != nil {
				c.goodbye()
			}
		}
	}
	return nil
}

func (f *FS) release(c *session, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c != nil && c.end(err) != nil {
		c.Quit()
		c = nil
	}
	if !f.closed {
		f.slots <- c
	} else if c != nil {
		c.goodbye()
	}
}

func (f *FS) slot(ctx context.Context) (*session, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case d := <-f.idle:
			f.discard(d)
		case c, ok := <-f.slots:
			if !ok {
				return nil, &files.Error{Code: files.Offline}
			}
			return c, nil
		}
	}
}

func (f *FS) acquire(ctx context.Context) (*session, error) {
	c, err := f.slot(ctx)
	if err != nil || c != nil {
		return c, err
	}
	c, err = f.dial(ctx)
	if err == nil && f.mlsd && !c.IsTimePreciseInList() {
		c.Quit()
		f.release(nil, nil)
		return nil, &files.Error{Code: files.Unsupported}
	}
	if err == nil {
		return c, nil
	}
	// Some phones permit a single control connection.
	defer f.release(nil, nil)
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	other, e := f.slot(wait)
	if e == nil {
		if other != nil {
			return other, nil
		}
		f.release(nil, nil)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, err
}

func (f *FS) do(ctx context.Context, p string, fn func(*session) error) error {
	c, err := f.acquire(ctx)
	if err != nil {
		return err
	}
	err = fn(c)
	f.release(c, err)
	return wrap(p, err)
}

func wrap(p string, err error) error {
	if err == nil {
		return nil
	}
	if coded, ok := errors.AsType[*files.Error](err); ok {
		return coded
	}
	if e, ok := errors.AsType[*textproto.Error](err); ok {
		code := files.Denied
		switch e.Code {
		case 421, 425, 426:
			code = files.Offline
		case 500, 502, 504:
			code = files.Unsupported
		case 530:
			code = files.NeedsPassword
		case 550:
			message := strings.ToLower(e.Msg)
			switch {
			case strings.Contains(message, "not empty"):
				code = files.NotEmpty
			case strings.Contains(message, "denied"), strings.Contains(message, "permitted"):
				code = files.Denied
			case strings.Contains(message, "already exists"), strings.Contains(message, "file exists"):
				code = files.Exists
			default:
				code = files.NotFound
			}
		case 452, 552:
			code = files.NoSpace
		case 553:
			code = files.Exists
		}
		return &files.Error{Code: code, Path: p}
	}
	var ne *net.OpError
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &ne) {
		return &files.Error{Code: files.Offline, Path: p, Err: err}
	}
	return files.Wrap(p, err)
}
