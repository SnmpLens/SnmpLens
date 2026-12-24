//go:build !js

package network

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"SnmpLens/pkg/netaddr"
)

// wakePort is where a magic packet is sent when no port is given: discard,
// which nothing listens on. The card reads the frame and not the port.
const wakePort = 9

// Wake sends the magic packet that wakes mac's machine: to an address, or to
// every network this computer is on when to is "". It returns where it was
// sent, which is all that can be known.
func Wake(mac, to string) ([]string, error) {
	m, err := ParseMAC(mac)
	if err != nil {
		return nil, err
	}
	addresses, err := wakeAddresses(to, localNetworks())
	if err != nil {
		return nil, err
	}
	return wakeAt(m, addresses)
}

// localNetworks is the IPv4 networks this computer can broadcast on.
func localNetworks() []netip.Prefix {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Unmap().Is4() {
					bits, _ := n.Mask.Size()
					out = append(out, netip.PrefixFrom(ip.Unmap(), bits))
				}
			}
		}
	}
	return out
}

func magicPacket(mac net.HardwareAddr) []byte {
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(mac, 16)...)
}

// wakeAddresses is where a magic packet goes: to, or the broadcast address of
// every network in addrs. 255.255.255.255 leaves by one interface only, so it
// is what is left when this machine has no network at all.
func wakeAddresses(to string, addrs []netip.Prefix) ([]string, error) {
	if to = strings.TrimSpace(to); to != "" {
		host, port := netaddr.SplitTarget(to, wakePort)
		if err := netaddr.ValidTarget(host); err != nil {
			return nil, err
		}
		return []string{net.JoinHostPort(host, fmt.Sprint(port))}, nil
	}
	var out []string
	seen := map[netip.Addr]bool{}
	for _, p := range addrs {
		if !p.Addr().Is4() || p.Bits() >= 31 {
			continue
		}
		if b := netaddr.LastOf(p); !seen[b] {
			seen[b] = true
			out = append(out, netip.AddrPortFrom(b, wakePort).String())
		}
	}
	if len(out) == 0 {
		out = []string{netip.AddrPortFrom(netip.AddrFrom4([4]byte{255, 255, 255, 255}), wakePort).String()}
	}
	return out, nil
}

// wakeAt sends mac's magic packet to each address, and says where it left for.
// One network that refuses it does not keep it from the others.
func wakeAt(mac net.HardwareAddr, addresses []string) ([]string, error) {
	var (
		sent   []string
		failed []error
	)
	packet := magicPacket(mac)
	for _, a := range addresses {
		err := func() error {
			conn, err := net.Dial("udp", a)
			if err != nil {
				return err
			}
			defer conn.Close()
			_, err = conn.Write(packet)
			return err
		}()
		if err != nil {
			failed = append(failed, err)
			continue
		}
		host, _, _ := net.SplitHostPort(a)
		sent = append(sent, host)
	}
	if len(sent) == 0 {
		return nil, errors.Join(failed...)
	}
	return sent, nil
}
