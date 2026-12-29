package peer

import (
	"net"
	"slices"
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
	for _, network := range networks {
		for _, ip := range network.Addresses {
			if ip.IsGlobalUnicast() {
				out = append(out, net.JoinHostPort(ip.String(), port))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
