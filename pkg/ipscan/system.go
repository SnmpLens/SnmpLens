//go:build !js

package ipscan

import (
	"context"
	"net"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"time"

	probing "github.com/prometheus-community/pro-bing"

	"SnmpLens/pkg/netaddr"
)

// System is the probes this machine sends: an echo through pro-bing, as the
// Network tab's ping does, a TCP connection, reverse DNS, and the system's
// table of link-layer addresses.
func System() (Probes, error) { return systemProbes{}, nil }

type systemProbes struct{}

func (systemProbes) Echo(ctx context.Context, a netip.Addr, timeout time.Duration) (Echo, error) {
	p, err := probing.NewPinger(a.String())
	if err != nil {
		return Echo{}, err
	}
	p.Count = 1
	p.Timeout = timeout
	// Windows answers echoes through its ICMP API, which pro-bing reaches in
	// its privileged mode, without the rights the name suggests: as
	// network.Ping does.
	if runtime.GOOS == "windows" {
		p.SetPrivileged(true)
	}
	var e Echo
	p.OnRecv = func(pkt *probing.Packet) {
		e = Echo{Replied: true, RTT: pkt.Rtt, TTL: pkt.TTL}
	}
	if err := p.RunWithContext(ctx); err != nil {
		if ctx.Err() != nil {
			return Echo{}, nil
		}
		return Echo{}, netaddr.EchoError(err)
	}
	return e, nil
}

func (systemProbes) Connect(ctx context.Context, a netip.Addr, port int, timeout time.Duration) Answer {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(a.String(), strconv.Itoa(port)))
	if err == nil {
		c.Close()
		return Open
	}
	if netaddr.Refused(err) {
		return Refused
	}
	return Silent
}

func (systemProbes) Name(ctx context.Context, a netip.Addr) string {
	names, err := net.DefaultResolver.LookupAddr(ctx, a.String())
	if err != nil || len(names) == 0 {
		return ""
	}
	return strings.TrimSuffix(names[0], ".")
}

func (systemProbes) OwnName(ctx context.Context, a netip.Addr) OwnName { return askName(ctx, a) }

func (systemProbes) Ask(ctx context.Context, a netip.Addr, port int) Service {
	return ask(ctx, a, port, wayOf(port))
}

func (systemProbes) Neighbours() map[netip.Addr]string {
	out := neighbours()
	if out == nil {
		out = map[netip.Addr]string{}
	}
	// This machine's own addresses are in no neighbour table: they are its
	// interfaces'.
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if len(ifc.HardwareAddr) == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, ad := range addrs {
			if ipn, ok := ad.(*net.IPNet); ok {
				if a, ok := netip.AddrFromSlice(ipn.IP); ok {
					out[a.Unmap()] = ifc.HardwareAddr.String()
				}
			}
		}
	}
	return out
}

// LocalPrefix is the network this machine is on, to offer as the range: the
// first IPv4 address of an interface that is up and not the loopback, with
// its prefix, narrowed to a /24 when it is wider. False when it has none.
func LocalPrefix() (netip.Prefix, bool) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return netip.Prefix{}, false
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, ad := range addrs {
			ipn, ok := ad.(*net.IPNet)
			if !ok {
				continue
			}
			a, ok := netip.AddrFromSlice(ipn.IP)
			if !ok || !a.Unmap().Is4() || a.IsLinkLocalUnicast() {
				continue
			}
			ones, _ := ipn.Mask.Size()
			return netip.PrefixFrom(a.Unmap(), max(ones, 24)).Masked(), true
		}
	}
	return netip.Prefix{}, false
}
