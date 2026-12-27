//go:build !js

package network

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strconv"

	"SnmpLens/pkg/netaddr"
)

// addressOf is the address of a target, the IPv4 one first when it has both.
func addressOf(ctx context.Context, target string) (netip.Addr, error) {
	target = netaddr.NormaliseTarget(target)
	if a, err := netip.ParseAddr(target); err == nil {
		return a.Unmap(), nil
	}
	list, err := net.DefaultResolver.LookupNetIP(ctx, "ip", target)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, a := range list {
		if a.Unmap().Is4() {
			return a.Unmap(), nil
		}
	}
	if len(list) == 0 {
		return netip.Addr{}, &net.DNSError{Err: "no such host", Name: target, IsNotFound: true}
	}
	return list[0], nil
}

// linkMTU is the largest packet the network this computer reaches an address by takes, 0
// when it is not known.
func linkMTU(to netip.Addr) int {
	c, err := net.Dial("udp", netip.AddrPortFrom(to, 9).String()) // sends nothing
	if err != nil {
		return 0
	}
	defer c.Close()
	from, ok := c.LocalAddr().(*net.UDPAddr)
	if !ok {
		return 0
	}
	list, _ := net.Interfaces()
	for _, i := range list {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(from.IP) {
				return i.MTU
			}
		}
	}
	return 0
}

// zoneOf is the interface a link-local address is reached by.
func zoneOf(to netip.Addr) (uint32, error) {
	z := to.Zone()
	if z == "" {
		return 0, nil
	}
	if i, err := net.InterfaceByName(z); err == nil {
		return uint32(i.Index), nil
	}
	if n, err := strconv.ParseUint(z, 10, 32); err == nil {
		return uint32(n), nil
	}
	return 0, fmt.Errorf("no network interface is called %q here", z)
}
