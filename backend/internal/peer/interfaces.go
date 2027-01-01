package peer

import (
	"net"
	"slices"
	"syscall"
)

type Interface struct {
	Network   net.Interface
	Addresses []net.IP
}

var Interfaces = func() ([]Interface, error) {
	networks, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []Interface
	for _, n := range networks {
		if n.Flags&net.FlagUp == 0 || n.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := n.Addrs()
		if err != nil {
			continue
		}
		in := Interface{Network: n}
		for _, a := range addrs {
			if ip, _, err := net.ParseCIDR(a.String()); err == nil && ip.IsGlobalUnicast() {
				in.Addresses = append(in.Addresses, ip)
			}
		}
		out = append(out, in)
	}
	return out, nil
}

// Control can lead the connections to other machines through a network that is not the default one.
var Control func(network, address string, c syscall.RawConn) error

// Changed tells Respond that Interfaces have a new answer.
var Changed = make(chan struct{}, 1)

func Addresses(addr net.Addr) []string {
	out := []string{}
	if addr == nil {
		return out
	}
	host, port, err := net.SplitHostPort(addr.String())
	if err != nil {
		return out
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		return []string{addr.String()}
	}
	networks, err := Interfaces()
	if err != nil {
		return out
	}
	var tunnels, long []string
	for _, network := range networks {
		for _, ip := range network.Addresses {
			if !ip.IsGlobalUnicast() {
				continue
			}
			// People type the first one, so it should be short and lead straight here.
			list := &out
			if ip.To4() == nil {
				list = &long
			} else if network.Network.Flags&net.FlagPointToPoint != 0 {
				list = &tunnels
			}
			if address := net.JoinHostPort(ip.String(), port); !slices.Contains(*list, address) {
				*list = append(*list, address)
			}
		}
	}
	return append(append(out, tunnels...), long...)
}
