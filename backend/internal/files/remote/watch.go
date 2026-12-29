package remote

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jiri-one/easyfile/backend/internal/api"
)

func (c *Client) Watch(ctx context.Context, p string, changed func()) error {
	for {
		c.watch(ctx, p, changed)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			changed()
		}
	}
}

func (c *Client) watch(ctx context.Context, p string, changed func()) {
	tr := c.transport.Clone()
	tr.ResponseHeaderTimeout = Timeout
	tr.DialContext = c.dial((&net.Dialer{Timeout: 5 * time.Second}).DialContext)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	ws, _, err := websocket.Dial(ctx, "wss://"+c.address()+"/v1/events", &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: http.Header{"Authorization": {"Bearer " + c.target.Token}},
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	if wsjson.Write(ctx, ws, api.Watch{Watch: []api.Location{{Path: p}}}) != nil {
		return
	}
	for {
		var event api.Event
		if wsjson.Read(ctx, ws, &event) != nil {
			return
		}
		if event.Type == api.Changed && event.Location != nil && event.Location.Path == p {
			changed()
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
}
