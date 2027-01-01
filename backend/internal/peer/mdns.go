package peer

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"maps"
	"net"
	"strconv"
	"strings"
	"time"

	dns "golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

const unicast = dns.ClassINET | 1<<15

type route struct {
	network string
	local   *net.UDPAddr
	group   *net.UDPAddr
	iface   *net.Interface
}

func routes() []route {
	group4 := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	networks, _ := Interfaces()
	var out []route
	for _, iface := range networks {
		if iface.Network.Flags&net.FlagMulticast == 0 {
			continue
		}
		for _, ip := range iface.Addresses {
			if !ip.IsGlobalUnicast() {
				continue
			}
			r := route{network: "udp4", local: &net.UDPAddr{IP: ip}, group: group4, iface: &iface.Network}
			if ip.To4() == nil {
				r.network = "udp6"
				r.group = &net.UDPAddr{IP: net.ParseIP("ff02::fb"), Port: 5353, Zone: iface.Network.Name}
			}
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		out = append(out, route{network: "udp4", group: group4})
	}
	return out
}

func service(key string) string { return key + "._easyfile._tcp.local." }

// Respond also answers in networks that come later, because a phone starts before its Wi-Fi.
func (id *Identity) Respond(ctx context.Context, addr net.Addr) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp.IP.IsLoopback() {
		return
	}
	type link struct {
		network string
		index   int
	}
	open := map[link]context.CancelFunc{}
	for delay := time.Second; ; delay = min(2*delay, time.Minute) {
		gone := maps.Clone(open)
		for _, r := range routes() {
			if !tcp.IP.IsUnspecified() && r.local != nil && !tcp.IP.Equal(r.local.IP) {
				continue
			}
			key := link{network: r.network}
			if r.iface != nil {
				key.index = r.iface.Index
			}
			delete(gone, key)
			if open[key] != nil {
				continue
			}
			c, err := net.ListenMulticastUDP(r.network, r.iface, r.group)
			if err == nil {
				listening, stop := context.WithCancel(ctx)
				open[key] = stop
				go id.answer(listening, c, key.index, uint16(tcp.Port))
			}
		}
		for key, stop := range gone {
			stop()
			delete(open, key)
		}
		select {
		case <-ctx.Done():
			return
		case <-Changed:
			delay = time.Second / 2
		case <-time.After(delay):
		}
	}
}

func (id *Identity) answer(ctx context.Context, c *net.UDPConn, iface int, port uint16) {
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	defer c.Close()
	var buf [1500]byte
	for {
		n, source, err := c.ReadFromUDP(buf[:])
		if err != nil {
			return
		}
		var q dns.Message
		if q.Unpack(buf[:n]) != nil || q.Response || len(q.Questions) != 1 {
			continue
		}
		question := q.Questions[0]
		if question.Class != unicast || question.Type != dns.TypeSRV {
			continue
		}
		id.mu.Lock()
		paired, digest := len(id.state.Devices) > 0, id.digest
		id.mu.Unlock()
		if !paired {
			continue
		}
		machine := key(digest)
		name := dns.MustNewName(service(machine))
		if question.Name != name {
			continue
		}
		target := dns.MustNewName(machine + ".local.")
		m := dns.Message{
			Header:    dns.Header{ID: q.ID, Response: true, Authoritative: true},
			Questions: q.Questions,
			Answers: []dns.Resource{{
				Header: dns.ResourceHeader{Name: name, Class: dns.ClassINET, TTL: 10},
				Body:   &dns.SRVResource{Target: target, Port: port},
			}},
		}
		if reply, err := m.Pack(); err == nil {
			send(c, iface, reply, source)
		}
	}
}

// A watch beside its phone prefers Bluetooth, and an answer sent there comes from the address of the phone.
func send(c *net.UDPConn, iface int, message []byte, to *net.UDPAddr) {
	if to.IP.To4() != nil {
		ipv4.NewPacketConn(c).WriteTo(message, &ipv4.ControlMessage{IfIndex: iface}, to)
	} else {
		ipv6.NewPacketConn(c).WriteTo(message, &ipv6.ControlMessage{IfIndex: iface}, to)
	}
}

func Find(ctx context.Context, key, address string) string {
	host, _, _ := net.SplitHostPort(address)
	if key == "" || net.ParseIP(host).IsLoopback() || strings.EqualFold(host, "localhost") {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	candidates := routes()
	responses := make(chan string, len(candidates))
	for _, r := range candidates {
		go func() { responses <- r.lookup(ctx, key) }()
	}
	for range candidates {
		select {
		case addr := <-responses:
			if addr != "" {
				return addr
			}
		case <-ctx.Done():
			return ""
		}
	}
	return ""
}

func (r route) lookup(ctx context.Context, key string) string {
	name, err := dns.NewName(service(key))
	if err != nil {
		return ""
	}
	var nonce [2]byte
	rand.Read(nonce[:])
	q := dns.Message{
		Header:    dns.Header{ID: binary.BigEndian.Uint16(nonce[:])},
		Questions: []dns.Question{{Name: name, Type: dns.TypeSRV, Class: unicast}},
	}
	request, err := q.Pack()
	if err != nil {
		return ""
	}
	c, err := net.ListenUDP(r.network, r.local)
	if err != nil {
		return ""
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	go func() {
		// Wi-Fi does not notice that it lost a message for a whole group.
		for err := error(nil); err == nil; time.Sleep(200 * time.Millisecond) {
			_, err = c.WriteToUDP(request, r.group)
		}
		c.Close()
	}()
	var buf [1500]byte
	for {
		n, source, err := c.ReadFromUDP(buf[:])
		if err != nil {
			return ""
		}
		var reply dns.Message
		if reply.Unpack(buf[:n]) != nil || !reply.Response || reply.ID != q.ID {
			continue
		}
		for _, rr := range reply.Answers {
			srv, ok := rr.Body.(*dns.SRVResource)
			if ok && rr.Header.Name == name && srv.Port != 0 {
				// Never connect to a third address suggested by an untrusted reply.
				host := source.IP.String()
				if source.Zone != "" {
					host += "%" + source.Zone
				}
				return net.JoinHostPort(host, strconv.Itoa(int(srv.Port)))
			}
		}
	}
}
