package remote

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestSilentConnection(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	conn := Bound(a)
	conn.limit = 25 * time.Millisecond
	defer conn.Active()()
	if _, err := conn.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected timeout")
	}
}

func TestSlowListingWhileMachineAnswers(t *testing.T) {
	var checks atomic.Int32
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/stats" {
			checks.Add(1)
			fmt.Fprint(w, "[]")
			return
		}
		time.Sleep(300 * time.Millisecond)
		fmt.Fprint(w, `{"entries":[]}`)
	})
	c.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err == nil {
			conn.(*Conn).limit = 150 * time.Millisecond
		}
		return conn, err
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", "https://"+c.address()+"/v1/list", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.waitForHeaders(req, 40*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if checks.Load() < 2 {
		t.Fatal("machine was never asked if it was still there")
	}
}
