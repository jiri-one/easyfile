package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"syscall"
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

func TestConnectionEndsWithReset(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := dial(t.Context(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	other, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn.Close()
	other.SetReadDeadline(time.Now().Add(5 * time.Second))
	// Only a reset makes the system drop what it has not sent yet.
	if _, err := other.Read(make([]byte, 1)); !errors.Is(err, syscall.ECONNRESET) {
		t.Fatal(err)
	}
}

func TestSlowListingWhileMachineAnswers(t *testing.T) {
	var checks atomic.Int32
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/stats" {
			if checks.Add(1) == 1 {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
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
		t.Fatal("failed check was not retried")
	}
	time.Sleep(40 * time.Millisecond)
	last := checks.Load()
	time.Sleep(100 * time.Millisecond)
	if checks.Load() != last {
		t.Fatal("liveness checks continued after the reply")
	}
}

func TestSearchKeepsCheckingUntilItEnds(t *testing.T) {
	for _, end := range []string{"eof", "close", "cancel"} {
		t.Run(end, func(t *testing.T) {
			var checks atomic.Int32
			finish := make(chan struct{})
			c := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/stats" {
					checks.Add(1)
					fmt.Fprint(w, "[]")
					return
				}
				w.(http.Flusher).Flush()
				select {
				case <-finish:
					fmt.Fprintln(w, `{"done":{}}`)
				case <-r.Context().Done():
				}
			})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, "POST", "https://"+c.address()+"/v1/search", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.waitForHeaders(req, 20*time.Millisecond)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			time.Sleep(120 * time.Millisecond)
			if checks.Load() == 0 {
				t.Fatal("no liveness checks during silent search")
			}
			switch end {
			case "eof":
				close(finish)
				if _, err := io.ReadAll(resp.Body); err != nil {
					t.Fatal(err)
				}
			case "close":
				resp.Body.Close()
			case "cancel":
				cancel()
			}
			time.Sleep(30 * time.Millisecond)
			last := checks.Load()
			time.Sleep(80 * time.Millisecond)
			if checks.Load() != last {
				t.Fatal("liveness checks continued after search ended")
			}
		})
	}
}
