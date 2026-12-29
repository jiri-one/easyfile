package remote

import (
	"context"
	"net"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
)

func Paired(target api.Peer, find func(context.Context, string) string, observe func(error)) *Client {
	c := New(target)
	c.find = find
	c.observe = observe
	c.transport.DialContext = c.dial(dial)
	return c
}

func (c *Client) address() string {
	if p := c.current.Load(); p != nil {
		return *p
	}
	return c.target.Address
}

type dialer func(context.Context, string, string) (net.Conn, error)

func (c *Client) dial(connect dialer) dialer {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		old := c.address()
		conn, err := connect(ctx, network, old)
		if err == nil || c.find == nil || ctx.Err() != nil {
			return conn, err
		}
		addr := c.relocate(ctx, old)
		if addr == "" || addr == old {
			return nil, err
		}
		return connect(ctx, network, addr)
	}
}

func (c *Client) relocate(ctx context.Context, old string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if addr := c.address(); addr != old {
		return addr
	}
	if time.Now().Before(c.retry) {
		return ""
	}
	addr := c.find(ctx, old)
	if addr != "" {
		c.current.Store(&addr)
	} else {
		c.retry = time.Now().Add(2 * time.Second)
	}
	return addr
}
