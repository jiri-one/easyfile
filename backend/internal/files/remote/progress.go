package remote

import (
	"context"
	"net"
	"sync"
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
