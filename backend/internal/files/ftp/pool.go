package ftp

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	ftp "github.com/jlaffaye/ftp"
)

type FS struct {
	address, user, password, home string
	tls                           *tls.Config
	mu                            sync.Mutex
	closed                        bool
	slots                         chan *ftp.ServerConn
	download                      chan struct{}
}

func Dial(ctx context.Context, conn api.Connection, password string) (*FS, error) {
	address := strings.TrimPrefix(strings.TrimPrefix(conn.Address, "ftps://"), "ftp://")
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = strings.Trim(address, "[]")
		address = net.JoinHostPort(host, "21")
	}
	f := &FS{address: address, user: conn.User, password: password, slots: make(chan *ftp.ServerConn, 2), download: make(chan struct{}, 1)}
	if strings.HasPrefix(conn.Address, "ftps://") {
		f.tls = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, ClientSessionCache: tls.NewLRUClientSessionCache(4)}
	}
	if f.user == "" {
		f.user = "anonymous"
		if f.password == "" {
			f.password = "anonymous"
		}
	}
	c, err := f.dial(ctx)
	if err != nil {
		return nil, err
	}
	home, err := c.CurrentDir()
	if err != nil {
		home = "/"
	}
	f.home = local.Encode(home)
	f.slots <- c
	if c.IsTimePreciseInList() {
		f.slots <- nil
	}
	return f, nil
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

func (f *FS) dial(ctx context.Context) (*ftp.ServerConn, error) {
	first := true
	dial := func(network, address string) (net.Conn, error) {
		d := net.Dialer{Timeout: 5 * time.Second}
		call := context.Background()
		if first {
			call = ctx
		}
		c, err := d.DialContext(call, network, address)
		if err != nil {
			return nil, err
		}
		c = timedConn{c}
		if first {
			first = false
		} else if f.tls != nil {
			c = tls.Client(c, f.tls)
		}
		return c, nil
	}
	opts := []ftp.DialOption{ftp.DialWithDialFunc(dial), ftp.DialWithShutTimeout(10 * time.Second)}
	if f.tls != nil {
		opts = append(opts, ftp.DialWithExplicitTLS(f.tls))
	}
	c, err := ftp.Dial(f.address, opts...)
	if err != nil {
		return nil, &files.Error{Code: files.Offline, Err: err}
	}
	if err := c.Login(f.user, f.password); err != nil {
		c.Quit()
		if files.CodeOf(wrap("", err)) == files.Offline {
			return nil, &files.Error{Code: files.Offline}
		}
		return nil, &files.Error{Code: files.NeedsPassword}
	}
	return c, nil
}

func (f *FS) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.slots)
		for c := range f.slots {
			if c != nil {
				c.Quit()
			}
		}
	}
	return nil
}

func (f *FS) release(c *ftp.ServerConn, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c != nil && (f.closed || files.CodeOf(wrap("", err)) == files.Offline) {
		c.Quit()
		c = nil
	}
	if !f.closed {
		f.slots <- c
	}
}

func (f *FS) acquire(ctx context.Context) (*ftp.ServerConn, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case c, ok := <-f.slots:
		if !ok {
			return nil, &files.Error{Code: files.Offline}
		}
		if c != nil {
			return c, nil
		}
		c, err := f.dial(ctx)
		if err != nil {
			// Some phones permit a single control connection.
			select {
			case other, ok := <-f.slots:
				f.release(nil, nil)
				if ok && other != nil {
					return other, nil
				}
				if ok {
					f.release(nil, nil)
				}
			case <-ctx.Done():
				f.release(nil, nil)
				return nil, ctx.Err()
			case <-time.After(5 * time.Second):
				f.release(nil, nil)
			}
		}
		return c, err
	}
}

func (f *FS) do(ctx context.Context, p string, fn func(*ftp.ServerConn) error) error {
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
	var ne net.Error
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &ne) {
		return &files.Error{Code: files.Offline, Path: p, Err: err}
	}
	return files.Wrap(p, err)
}
