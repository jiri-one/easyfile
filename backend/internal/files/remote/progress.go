package remote

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"
)

const Timeout = 30 * time.Second

// Upload replies may wait for the whole body, so traffic in either direction counts.
type Conn struct {
	net.Conn
	mu     sync.Mutex
	active int
	limit  time.Duration
}

func Bound(conn net.Conn) *Conn { return &Conn{Conn: conn, limit: Timeout} }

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
	d := net.Dialer{Timeout: 4 * time.Second, KeepAlive: 15 * time.Second}
	raw, err := d.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	conn := Bound(raw)
	conn.Active()
	return conn, nil
}

// A disk can take longer than the connection timeout to list or flush.
func (c *Client) waitForHeaders(req *http.Request, interval time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	var conn atomic.Pointer[Conn]
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
		if secure, ok := info.Conn.(*tls.Conn); ok {
			bounded, _ := secure.NetConn().(*Conn)
			conn.Store(bounded)
		}
	}}
	timer := time.AfterFunc(interval, func() {
		for ctx.Err() == nil {
			// Even a ticket can request an empty batch without touching any files.
			probe, stop := context.WithTimeout(ctx, 5*time.Second)
			_, err := c.Stats(probe, []string{})
			stop()
			if err != nil || ctx.Err() != nil {
				return
			}
			if active := conn.Load(); active != nil {
				active.progress()
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(interval):
			}
		}
	})
	defer timer.Stop()
	return c.transport.RoundTrip(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
}
