package peer

import (
	"context"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func networks(t *testing.T, list func() []Interface) {
	original := Interfaces
	t.Cleanup(func() { Interfaces = original })
	Interfaces = func() ([]Interface, error) { return list(), nil }
}

func TestEasiestAddressComesFirst(t *testing.T) {
	vpn := Interface{Network: net.Interface{Flags: net.FlagUp | net.FlagPointToPoint}, Addresses: []net.IP{net.IPv4(10, 0, 0, 2)}}
	home := Interface{Addresses: []net.IP{net.ParseIP("2001:db8::1"), net.IPv4(192, 0, 2, 7)}}
	list := []Interface{vpn, home, {Addresses: []net.IP{net.IPv4(172, 17, 0, 1)}}, home}
	networks(t, func() []Interface { return list })
	any := &net.TCPAddr{Port: 1}
	if got := Addresses(any); !slices.Equal(got, []string{"192.0.2.7:1", "172.17.0.1:1", "10.0.0.2:1", "[2001:db8::1]:1"}) {
		t.Fatal(got)
	}
	list = nil
	if got := Addresses(any); got == nil || len(got) > 0 {
		t.Fatal("the app needs an empty list, not null")
	}
}

func TestAnswerInNetworkThatComesLater(t *testing.T) {
	all, _ := Interfaces()
	i := slices.IndexFunc(all, func(n Interface) bool {
		return n.Network.Flags&net.FlagMulticast != 0 && len(n.Addresses) > 0 && n.Addresses[0].To4() != nil
	})
	if i < 0 {
		t.Skip("no network with multicast")
	}
	home := all[i]
	var connected atomic.Bool
	networks(t, func() []Interface {
		if connected.Load() {
			return []Interface{home}
		}
		return []Interface{{Network: net.Interface{Index: 1, Name: "lo", Flags: net.FlagMulticast}, Addresses: home.Addresses}}
	})
	id := load(t, t.TempDir())
	if _, _, err := id.Accept(Join{Name: "pc", Machine: otherKey(t), Code: id.Begin(nil).Code}); err != nil {
		t.Fatal(err)
	}
	var responder sync.WaitGroup
	responder.Go(func() { id.Respond(t.Context(), &net.TCPAddr{IP: net.IPv6unspecified, Port: 13279}) })
	t.Cleanup(responder.Wait)
	time.Sleep(100 * time.Millisecond)
	connected.Store(true)
	want := net.JoinHostPort(home.Addresses[0].String(), "13279")
	for end := time.Now().Add(5 * time.Second); ; {
		if got := Find(t.Context(), id.Key(), "192.0.2.1:13279"); got == want {
			return
		} else if time.Now().After(end) {
			t.Fatalf("found %q, not %q", got, want)
		}
	}
}

func TestAnswerDoesNotWaitWhenNetworksChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		original := Changed
		defer func() { Changed = original }()
		Changed = make(chan struct{}, 1)
		var looked time.Time
		networks(t, func() []Interface {
			looked = time.Now()
			return []Interface{{Network: net.Interface{Flags: net.FlagMulticast}, Addresses: []net.IP{net.IPv4(192, 0, 2, 1)}}}
		})
		// Bound to another address, it opens no socket.
		go new(Identity).Respond(t.Context(), &net.TCPAddr{IP: net.IPv4(192, 0, 2, 2)})
		time.Sleep(time.Hour)
		Changed <- struct{}{}
		synctest.Wait()
		if since := time.Since(looked); since > 0 {
			t.Fatal(since)
		}
	})
}

func TestLostQuestionIsRepeated(t *testing.T) {
	id := load(t, t.TempDir())
	if _, _, err := id.Accept(Join{Name: "pc", Machine: otherKey(t), Code: id.Begin(nil).Code}); err != nil {
		t.Fatal(err)
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		c.ReadFromUDP(make([]byte, 1500))
		id.answer(t.Context(), c, 0, 13279)
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	r := route{network: "udp4", group: c.LocalAddr().(*net.UDPAddr)}
	if addr := r.lookup(ctx, id.Key()); addr != "127.0.0.1:13279" {
		t.Fatal(addr)
	}
}

func TestAnswerLeavesThroughTheNetworkOfTheQuestion(t *testing.T) {
	id := load(t, t.TempDir())
	if _, _, err := id.Accept(Join{Name: "pc", Machine: otherKey(t), Code: id.Begin(nil).Code}); err != nil {
		t.Fatal(err)
	}
	lo, err := net.InterfaceByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	const missing = 1 << 30
	for iface, want := range map[int]string{lo.Index: "127.0.0.1:13279", missing: ""} {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		go id.answer(t.Context(), c, iface, 13279)
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		r := route{network: "udp4", group: c.LocalAddr().(*net.UDPAddr)}
		if got := r.lookup(ctx, id.Key()); got != want {
			t.Errorf("through network %d: %q, not %q", iface, got, want)
		}
		cancel()
	}
}

func TestUnicastDiscovery(t *testing.T) {
	id := load(t, t.TempDir())
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	go id.answer(t.Context(), c, 0, 13279)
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
