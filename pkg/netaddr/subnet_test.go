package netaddr

import (
	"errors"
	"testing"
)

func TestASubnetIsReadInEveryWayItIsWritten(t *testing.T) {
	for _, s := range []string{"10.1.18.3/20", " 10.1.18.3 / 20 ", "10.1.18.3 255.255.240.0", "10.1.18.3/255.255.240.0",
		"10.1.18.3 0.0.15.255", "::ffff:10.1.18.3/20"} {
		n, err := ParseSubnet(s)
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		got := []string{n.Address.String(), n.Network.String(), n.First.String(), n.Last.String(), n.Broadcast.String(),
			n.Mask, n.Wildcard, n.Addresses.String(), n.Hosts.String(), n.Scope}
		want := []string{"10.1.18.3", "10.1.16.0/20", "10.1.16.1", "10.1.31.254", "10.1.31.255",
			"255.255.240.0", "0.0.15.255", "4096", "4094", ScopePrivate}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%q: %q, not %q", s, got[i], want[i])
			}
		}
	}
}

func TestTheEdgesOfASubnet(t *testing.T) {
	for _, c := range []struct {
		in, network, first, last, broadcast, hosts, mask, scope string
	}{
		// RFC 3021: both addresses of a /31 are hosts', and a /32 is one host.
		{"192.0.2.5/31", "192.0.2.4/31", "192.0.2.4", "192.0.2.5", "", "2", "255.255.255.254", ScopeDocumentation},
		{"8.8.8.8/32", "8.8.8.8/32", "8.8.8.8", "8.8.8.8", "", "1", "255.255.255.255", ScopePublic},
		{"8.8.8.8 255.255.255.255", "8.8.8.8/32", "8.8.8.8", "8.8.8.8", "", "1", "255.255.255.255", ScopePublic},
		{"8.8.8.8/30", "8.8.8.8/30", "8.8.8.9", "8.8.8.10", "8.8.8.11", "2", "255.255.255.252", ScopePublic},
		// Everything, which is of no one kind; a mask of zeros is a mask.
		{"1.2.3.4 0.0.0.0", "0.0.0.0/0", "0.0.0.1", "255.255.255.254", "255.255.255.255", "4294967294", "0.0.0.0", ""},
		{"172.16.0.0/11", "172.0.0.0/11", "172.0.0.1", "172.31.255.254", "172.31.255.255", "2097150", "255.224.0.0", ""},
		{"100.100.0.1/16", "100.100.0.0/16", "100.100.0.1", "100.100.255.254", "100.100.255.255", "65534", "255.255.0.0", ScopeShared},
		{"2001:db8::5/126", "2001:db8::4/126", "2001:db8::4", "2001:db8::7", "", "4", "", ScopeDocumentation},
		{"[fd20::1]/64", "fd20::/64", "fd20::", "fd20::ffff:ffff:ffff:ffff", "", "18446744073709551616", "", ScopePrivate},
		{"2a00:1450::/29", "2a00:1450::/29", "2a00:1450::", "2a00:1457:ffff:ffff:ffff:ffff:ffff:ffff", "", "633825300114114700748351602688", "", ScopePublic},
	} {
		n, err := ParseSubnet(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		broadcast := ""
		if n.Broadcast.IsValid() {
			broadcast = n.Broadcast.String()
		}
		if n.Network.String() != c.network || n.First.String() != c.first || n.Last.String() != c.last ||
			broadcast != c.broadcast || n.Hosts.String() != c.hosts || n.Mask != c.mask || n.Scope != c.scope {
			t.Errorf("%q: %+v (hosts %s, broadcast %q)", c.in, n, n.Hosts, broadcast)
		}
	}
}

func TestWhatIsNoSubnetIsRefused(t *testing.T) {
	for _, s := range []string{"10.0.0.1", "10.0.0.1/", "10.0.0.1 "} {
		if _, err := ParseSubnet(s); !errors.Is(err, ErrNoSubnetSize) {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range []string{"", "switch-01/24", "10.0.0.1/33", "10.0.0.1/-1", "10.0.0.1 255.0.255.0", "10.0.0.1/abc",
		"2001:db8::1/129", "2001:db8::1 255.255.255.0", "10.0.0.1 24 1", "fe80::1%eth0/64", "10.0.0.1/2001:db8::"} {
		if n, err := ParseSubnet(s); !errors.Is(err, ErrNotASubnet) {
			t.Errorf("%q was read as %v (%v)", s, n.Network, err)
		}
	}
}

func TestASubnetIsDivided(t *testing.T) {
	n, _ := ParseSubnet("192.168.4.0/22")
	parts, total, err := n.Split(24, 100)
	if err != nil || total.String() != "4" || len(parts) != 4 || parts[0].String() != "192.168.4.0/24" || parts[3].String() != "192.168.7.0/24" {
		t.Errorf("%v of %v (%v)", parts, total, err)
	}
	// The end of the address space ends the division.
	n, _ = ParseSubnet("255.255.255.252/30")
	if parts, total, _ := n.Split(32, 100); len(parts) != 4 || total.String() != "4" || parts[3].String() != "255.255.255.255/32" {
		t.Errorf("%v of %v", parts, total)
	}
	n, _ = ParseSubnet("2001:db8::/32")
	if parts, total, _ := n.Split(64, 3); len(parts) != 3 || total.String() != "4294967296" || parts[2].String() != "2001:db8:0:2::/64" {
		t.Errorf("%v of %v", parts, total)
	}
	for _, bits := range []int{31, 129} {
		if _, _, err := n.Split(bits, 3); err == nil {
			t.Errorf("a /32 was divided into /%d", bits)
		}
	}
}
