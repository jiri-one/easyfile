package remote

import (
	"net"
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
