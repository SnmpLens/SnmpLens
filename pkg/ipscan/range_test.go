package ipscan

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func addrs(list ...string) []netip.Addr {
	out := make([]netip.Addr, len(list))
	for i, s := range list {
		out[i] = netip.MustParseAddr(s)
	}
	return out
}

// A range is read as a person types it: an address, a prefix without its
// network and broadcast, a span written whole or by its last part, several
// of them, each address once in the order written.
func TestARangeIsReadAsItIsTyped(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []netip.Addr
	}{
		{"192.168.1.7", addrs("192.168.1.7")},
		{" [2001:db8::5] ", addrs("2001:db8::5")},
		{"192.168.1.0/30", addrs("192.168.1.1", "192.168.1.2")},
		{"192.168.1.5/30", addrs("192.168.1.5", "192.168.1.6")},
		{"10.0.0.8/31", addrs("10.0.0.8", "10.0.0.9")},
		{"10.0.0.8/32", addrs("10.0.0.8")},
		// IPv6 has no broadcast: every address of the prefix is a host's.
		{"2001:db8::/127", addrs("2001:db8::", "2001:db8::1")},
		{"10.0.0.254-10.0.1.1", addrs("10.0.0.254", "10.0.0.255", "10.0.1.0", "10.0.1.1")},
		{"192.168.1.10-12", addrs("192.168.1.10", "192.168.1.11", "192.168.1.12")},
		{"192.168.1.3, 192.168.1.1-3;192.168.1.9", addrs("192.168.1.3", "192.168.1.1", "192.168.1.2", "192.168.1.9")},
		{"::ffff:10.1.1.1", addrs("10.1.1.1")},
	} {
		got, err := ParseRange(c.in)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("ParseRange(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	if got, err := ParseRange("10.0.0.0/16"); err != nil || len(got) != 65534 {
		t.Errorf("a /16: %d addresses, %v", len(got), err)
	}
}

// What cannot be scanned is refused before anything is listed, saying why.
func TestARangeThatCannotBeScannedIsRefused(t *testing.T) {
	for _, c := range []struct{ in, says string }{
		{"", "no address"},
		{"  , ", "no address"},
		{"10.0.0.0/8", "/16 or longer"},
		{"2001:db8::/64", "/112 or longer"},
		{"10.0.0.0/16, 10.1.0.0/24", "more than 65536"},
		{"10.0.0.0-10.2.0.0", "more than 65536"},
		{"192.168.1.20-10", "ends before it starts"},
		{"192.168.1.1-300", "not the last part"},
		{"192.168.1.1-2001:db8::1", "not of one family"},
		{"core-sw-01", "not an IP address"},
		{"10.0.0.0/33", "not a prefix"},
		{strings.Repeat("10.0.0.0/16,", 1000), "more than 65536"},
		{strings.Repeat("10.0.0.1,", 1<<20), "too long"},
	} {
		if _, err := ParseRange(c.in); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("ParseRange(%q): %v, want it to say %q", c.in, err, c.says)
		}
	}
}

// Ports are numbers and spans, each once and in order; none is a scan by echo
// alone.
func TestPortsAreReadAsTheyAreTyped(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []int
	}{
		{"", nil},
		{"443, 22 80,22", []int{22, 80, 443}},
		{"8000-8003;21", []int{21, 8000, 8001, 8002, 8003}},
	} {
		got, err := ParsePorts(c.in)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("ParsePorts(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, c := range []struct{ in, says string }{
		{"0", "not a TCP port"},
		{"65536", "not a TCP port"},
		{"http", "not a TCP port"},
		{"90-80", "ends before it starts"},
		{"1-1000", "more than 256"},
		{strings.Repeat("1-256,", 1000), "more than 256"},
	} {
		if _, err := ParsePorts(c.in); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("ParsePorts(%q): %v, want it to say %q", c.in, err, c.says)
		}
	}
}
