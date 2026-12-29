package peer

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestUnicastDiscovery(t *testing.T) {
	id := load(t, t.TempDir())
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	go id.answer(t.Context(), c, 13279)
	r := route{network: "udp4", group: c.LocalAddr().(*net.UDPAddr)}
	lookup := func(key string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		return r.lookup(ctx, key)
	}
	if addr := lookup(id.Key()); addr != "" {
		t.Fatal("unpaired server answered")
	}
	_, device, err := id.Accept(Join{Name: "pc", Machine: otherKey(t), Code: id.Begin(nil).Code})
	if err != nil {
		t.Fatal(err)
	}
	if addr := lookup(id.Key()); addr != "127.0.0.1:13279" {
		t.Fatal(addr)
	}
	if addr := lookup(load(t, t.TempDir()).Key()); addr != "" {
		t.Fatal("unrelated response")
	}
	if err = id.Forget(device.ID); err != nil {
		t.Fatal(err)
	}
	if addr := lookup(id.Key()); addr != "" {
		t.Fatal("forgotten server answered")
	}
	old := id.Key()
	if err := id.Reset(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := id.Accept(Join{Name: "pc", Machine: device.ID, Code: id.Begin(nil).Code}); err != nil {
		t.Fatal(err)
	}
	if lookup(old) != "" || lookup(id.Key()) != "127.0.0.1:13279" {
		t.Fatal("discovery did not switch keys")
	}
}
