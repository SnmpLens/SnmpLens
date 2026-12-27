package network

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// saidBy is a message of the error queue: struct sock_extended_err and who says it.
func saidBy(origin, kind, code byte, info uint32, from string) []byte {
	a := netip.MustParseAddr(from)
	b := make([]byte, 16+28)
	b[4], b[5], b[6] = origin, kind, code
	binary.NativeEndian.PutUint32(b[8:], info)
	if a.Is4() {
		binary.NativeEndian.PutUint16(b[16:], unix.AF_INET)
		copy(b[20:], a.AsSlice())
	} else {
		binary.NativeEndian.PutUint16(b[16:], unix.AF_INET6)
		copy(b[24:], a.AsSlice())
	}
	return b
}

func TestWhatTheErrorQueueSays(t *testing.T) {
	const router4, router6 = "10.77.1.12", "fd77:1::12"
	for name, c := range map[string]struct {
		v6   bool
		b    []byte
		what string
		mtu  int
	}{
		"a router":        {false, saidBy(unix.SO_EE_ORIGIN_ICMP, 11, 0, 0, router4), PathStep, 0},
		"too big":         {false, saidBy(unix.SO_EE_ORIGIN_ICMP, 3, 4, 1400, router4), PathTooBig, 1400},
		"a firewall":      {false, saidBy(unix.SO_EE_ORIGIN_ICMP, 3, 13, 0, router4), PathFiltered, 0},
		"IPv6, a router":  {true, saidBy(unix.SO_EE_ORIGIN_ICMP6, 3, 0, 0, router6), PathStep, 0},
		"IPv6, too big":   {true, saidBy(unix.SO_EE_ORIGIN_ICMP6, 2, 0, 1280, router6), PathTooBig, 1280},
		"this computer":   {false, saidBy(unix.SO_EE_ORIGIN_LOCAL, 0, 0, 1500, router4), "", 0},
		"cut short":       {false, saidBy(unix.SO_EE_ORIGIN_ICMP, 11, 0, 0, router4)[:20], "", 0},
		"another address": {true, saidBy(unix.SO_EE_ORIGIN_ICMP6, 3, 0, 0, router4), "", 0},
	} {
		level, kind, want := int32(unix.IPPROTO_IP), int32(unix.IP_RECVERR), router4
		if c.v6 {
			level, kind, want = unix.IPPROTO_IPV6, unix.IPV6_RECVERR, router6
		}
		what, mtu, from, ok := extendedError(level, kind, c.b)
		if ok != (c.what != "") || ok && (what != c.what || mtu != c.mtu || from.String() != want) {
			t.Errorf("%s: %q %d %v %v", name, what, mtu, from, ok)
		}
	}
}

func FuzzExtendedError(f *testing.F) {
	f.Add(false, saidBy(unix.SO_EE_ORIGIN_ICMP, 11, 0, 0, "10.77.1.12"))
	f.Add(true, saidBy(unix.SO_EE_ORIGIN_ICMP6, 2, 0, 1280, "fd77:1::12"))
	f.Fuzz(func(t *testing.T, v6 bool, b []byte) {
		level, kind := int32(unix.IPPROTO_IP), int32(unix.IP_RECVERR)
		if v6 {
			level, kind = unix.IPPROTO_IPV6, unix.IPV6_RECVERR
		}
		if what, mtu, from, ok := extendedError(level, kind, b); ok && (what == "" || !from.IsValid() || mtu < 0 || mtu > 1<<16) {
			t.Errorf("%q %d %v", what, mtu, from)
		}
	})
}

// How macOS is listened to, tried where it can be: a raw socket of Linux is given what an
// ICMP socket without rights is given there. It takes root, so most runs skip it.
func TestAListenerHearsEveryKindOfProbe(t *testing.T) {
	for address, network := range map[string]string{"127.0.0.1": "ip4:icmp", "::1": "ip6:ipv6-icmp"} {
		l, err := net.Listen("tcp", net.JoinHostPort(address, "0"))
		if err != nil {
			t.Logf("no %s here: %v", address, err)
			continue
		}
		open := l.Addr().(*net.TCPAddr).Port
		to := netip.MustParseAddr(address)
		for _, c := range []struct{ over, what string }{{PathICMP, PathEnd}, {PathUDP, PathEnd}, {PathTCP, PathOpen}, {PathTCP, PathClosed}} {
			if c.what == PathClosed {
				l.Close()
			}
			link, err := listenPath(network, to, c.over, open)
			if errors.Is(err, os.ErrPermission) {
				l.Close()
				t.Skip("a raw socket takes rights")
			}
			if err != nil {
				t.Fatal(err)
			}
			if a := link.probe(t.Context(), pathPacket{hops: 3, size: pathSize, wait: pathWait}); a.what != c.what || a.from != to {
				t.Errorf("%s over %s: %+v", address, c.over, a)
			}
			link.close()
		}
	}
}
