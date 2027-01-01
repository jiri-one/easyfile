package remote

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/peer"
)

const Timeout = 30 * time.Second

// Upload replies may wait for the whole body, so traffic in either direction counts.
type Conn struct {
	net.Conn
	mu     sync.Mutex
	active int
	limit  time.Duration
}

func Bound(conn net.Conn) *Conn {
	if tcp, ok := conn.(*net.TCPConn); ok {
		// Otherwise the kernel goes on sending a request that was given up, and it can arrive after a repeated one.
		tcp.SetLinger(0)
	}
	return &Conn{Conn: conn, limit: Timeout}
}

func (c *Conn) Active() func() {
	c.mu.Lock()
	c.active++
	c.SetDeadline(time.Now().Add(c.limit))
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.active--
		if c.active == 0 {
			c.SetDeadline(time.Time{})
		}
	}
}

func (c *Conn) progress() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active > 0 {
		c.SetDeadline(time.Now().Add(c.limit))
	}
}
func (c *Conn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.progress()
	}
	return n, err
}
func (c *Conn) Write(p []byte) (int, error) {
	c.progress()
	return c.Conn.Write(p)
}

func dial(ctx context.Context, network, address string) (net.Conn, error) {
	d := net.Dialer{Timeout: 4 * time.Second, KeepAlive: 15 * time.Second, Control: peer.Control}
	raw, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	conn := Bound(raw)
	conn.Active()
	return conn, nil
}

// A disk can stay silent longer than the connection timeout.
func (c *Client) waitForHeaders(req *http.Request, interval time.Duration) (resp *http.Response, err error) {
	var conn atomic.Pointer[Conn]
	var sent atomic.Bool
	trace := &httptrace.ClientTrace{
		// The transport tries again when a connection closes before it takes anything.
		GetConn: func(string) { sent.Store(false) },
		GotConn: func(info httptrace.GotConnInfo) {
			if secure, ok := info.Conn.(*tls.Conn); ok {
				bounded, _ := secure.NetConn().(*Conn)
				conn.Store(bounded)
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) { sent.Store(info.Err == nil) },
	}
	defer func() {
		if err != nil && sent.Load() {
			err = lostReply{err}
		}
	}()
	traced := req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	if deadline, ok := req.Context().Deadline(); ok && time.Until(deadline) <= interval {
		return c.transport.RoundTrip(traced)
	}
	ctx, cancel := context.WithCancel(req.Context())
	timer := time.AfterFunc(interval, func() {
		for ctx.Err() == nil {
			// Even a ticket can request an empty batch without touching any files.
			probe, stop := context.WithTimeout(ctx, 5*time.Second)
			_, err := c.Stats(probe, []string{})
			stop()
			if ctx.Err() != nil {
				return
			}
			wait := interval
			if err != nil {
				wait /= 5
			} else if active := conn.Load(); active != nil {
				active.progress()
			}
			pause := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				pause.Stop()
				return
			case <-pause.C:
			}
		}
	})
	stop := func() { timer.Stop(); cancel() }
	resp, err = c.transport.RoundTrip(traced)
	if err == nil && (req.URL.Path == "/v1/search" || req.URL.Path == "/v1/checksums") {
		// The first match or digest can take longer than the connection timeout.
		detach := context.AfterFunc(req.Context(), stop)
		resp.Body = &streamBody{resp.Body, func() { detach(); stop() }}
	} else {
		stop()
	}
	return resp, err
}

type streamBody struct {
	io.ReadCloser
	stop func()
}

func (b *streamBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.stop()
	}
	return n, err
}

func (b *streamBody) Close() error {
	b.stop()
	return b.ReadCloser.Close()
}
