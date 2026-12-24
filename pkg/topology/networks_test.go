package topology

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/portmap"
)

// What a device says of its addresses, in either of the tables it may answer.
func TestADeviceSaysItsNetworks(t *testing.T) {
	pdus := func(list ...any) portmap.Walk {
		var w portmap.Walk
		for i := 0; i < len(list); i += 2 {
			w = append(w, gosnmp.SnmpPDU{Name: "." + list[i].(string), Value: list[i+1]})
		}
		return w
	}
	const row = "1.3.6.1.2.1.4.32.1.5.3.1.4."
	for _, c := range []struct {
		what, networks, addresses string
		routes                    bool
		walk                      portmap.Walk
	}{
		{"the old table", "10.0.0.1/24 10.9.0.1/22", "10.9.0.1", true, pdus(
			ipForwarding+".0", 1,
			ipAdEntAddr+".10.0.0.1", "10.0.0.1", ipAdEntAddr+".10.9.0.1", "10.9.0.1", ipAdEntAddr+".127.0.0.1", "127.0.0.1",
			ipAdEntNetMask+".10.0.0.1", "255.255.255.0", ipAdEntNetMask+".10.9.0.1", "255.255.252.0", ipAdEntNetMask+".127.0.0.1", "255.0.0.0")},
		{"the new one, IPv6 too", "10.0.0.1/23 fd20:0:0:a::1/64", "fd20:0:0:a::1 10.0.0.9", false, pdus(
			ipForwarding+".0", 2,
			ipAddressPrefix+".1.4.10.0.0.1", "."+row+"10.0.0.0.23",
			ipAddressPrefix+".2.16.253.32.0.0.0.0.0.10.0.0.0.0.0.0.0.1", ".1.3.6.1.2.1.4.32.1.5.3.2.16.253.32.0.0.0.0.0.10.0.0.0.0.0.0.0.0.64",
			ipAddressPrefix+".2.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1", ".0.0",
			ipAddressPrefix+".1.4.10.0.0.9", ".0.0")},
		{"both, of which one gives no mask", "10.0.0.1/24", "", false, pdus(
			ipAdEntAddr+".10.0.0.1", "10.0.0.1", ipAdEntNetMask+".10.0.0.1", "255.0.255.0",
			ipAddressPrefix+".1.4.10.0.0.1", "."+row+"10.0.0.0.24")},
	} {
		s := See(Device{Address: "10.0.0.1", Walk: c.walk})
		if got := strings.Join(s.Networks, " "); got != c.networks || strings.Join(s.Addresses, " ") != c.addresses || s.Routes != c.routes {
			t.Errorf("%s: %q, also at %q, routes %v", c.what, got, s.Addresses, s.Routes)
		}
	}
}

func TestDevicesAreSortedIntoTheirNetworks(t *testing.T) {
	heard := func(name, address string) Heard {
		return Heard{On: "1", Neighbour: portmap.Neighbour{Name: name, Address: address, Protocol: "lldp"}}
	}
	show := func(seen ...Sighting) string {
		g, at := Draw(seen)
		nets, _ := Networks(g, seen, at)
		var out []string
		for _, n := range nets {
			line := n.Prefix
			if n.Assumed {
				line += "?"
			}
			line += " " + strings.Join(n.Nodes, ",")
			if len(n.Routers) > 0 {
				line += " by " + strings.Join(n.Routers, ",")
			}
			out = append(out, line)
		}
		return strings.Join(out, "; ")
	}
	core := Sighting{Address: "10.0.0.1", Name: "core", Networks: []string{"10.0.0.1/22", "10.1.0.1/24", "10.2.0.1/24", "192.0.2.1/30", "10.255.0.1/32"}, Routes: true}
	for _, c := range []struct {
		what, want string
		seen       []Sighting
	}{
		{"no mask is known", "10.0.0.0/24? d:10.0.0.1,d:10.0.0.9:1161; 10.0.3.0/24? d:10.0.3.7; fd20::/64? d:fd20::5",
			[]Sighting{{Address: "10.0.0.1"}, {Address: "10.0.3.7"}, {Address: "10.0.0.9:1161"}, {Address: "fd20::5"}}},
		{"one device's mask is every other's", "10.0.0.0/22 d:10.0.0.1,d:10.0.3.7 by d:10.0.0.1; 10.1.0.0/24 d:10.1.0.8 by d:10.0.0.1",
			[]Sighting{core, {Address: "10.0.3.7"}, {Address: "10.1.0.8"}}},
		{"its own mask, before a narrower one of another's", "10.0.0.0/22 d:10.0.0.1; 10.0.0.0/25 d:10.0.0.9,d:10.0.0.8",
			[]Sighting{{Address: "10.0.0.1", Networks: []string{"10.0.0.1/22"}}, {Address: "10.0.0.9", Networks: []string{"10.0.0.9/25"}}, {Address: "10.0.0.8"}}},
		{"neighbours, by the address they are heard with", "10.0.0.0/22 d:10.0.0.1,n:ap by d:10.0.0.1; 172.16.5.0/24? n:far",
			[]Sighting{func() Sighting {
				s := core
				s.Neighbours = []Heard{heard("ap", "10.0.2.4"), heard("phone", ""), heard("far", "172.16.5.1")}
				return s
			}()}},
		// Asked at this computer's loopback, as simulated devices are, or by a
		// name: by what each says of itself.
		{"asked where nothing is said", "10.1.0.0/24 d:127.0.0.3:161,d:srv,d:127.0.0.2:161 by d:127.0.0.2:161; 10.7.0.0/24? d:printer",
			[]Sighting{{Address: "127.0.0.2:161", Networks: core.Networks, Routes: true}, {Address: "127.0.0.3:161", Networks: []string{"10.1.0.3/24"}},
				{Address: "srv", Networks: []string{"10.1.0.4/24"}}, {Address: "printer", IP: "10.7.0.4"}, {Address: "nowhere"}}},
		{"forwarding between nothing", "10.0.0.0/24 d:10.0.0.1", []Sighting{{Address: "10.0.0.1", Networks: []string{"10.0.0.1/24", "fd20::1/64"}, Routes: true}}},
	} {
		if got := show(c.seen...); got != c.want {
			t.Errorf("%s:\n%s, want\n%s", c.what, got, c.want)
		}
	}
	// A core is where the switches are managed, however many stations it routes for.
	hears := func(name string) []Heard {
		return []Heard{{On: "Te1", Neighbour: portmap.Neighbour{Name: name, Port: "Gi1"}}}
	}
	stations := []Sighting{
		{Address: "127.0.0.2", Name: "core-01", Kind: "switch", Networks: core.Networks, Routes: true, Neighbours: hears("sw-1")},
		{Address: "127.0.0.3", Name: "sw-1", Kind: "switch", Networks: []string{"10.1.0.2/24"}, Neighbours: hears("core-01")},
		{Address: "127.0.0.4", Networks: []string{"10.2.0.3/24"}}, {Address: "127.0.0.5", Networks: []string{"10.2.0.4/24"}},
	}
	if got, want := show(stations...), "10.1.0.0/24 d:127.0.0.3,d:127.0.0.2 by d:127.0.0.2; 10.2.0.0/24 d:127.0.0.4,d:127.0.0.5 by d:127.0.0.2"; got != want {
		t.Errorf("a core asked at the loopback:\n%s, want\n%s", got, want)
	}
	g, at := Draw([]Sighting{core})
	if _, on := Networks(g, []Sighting{core}, at); fmt.Sprint(on["d:10.0.0.1"]) != "[10.0.0.0/22 10.1.0.0/24 10.2.0.0/24]" {
		t.Errorf("the core is on %q", on["d:10.0.0.1"])
	}
	if !OnNetworkOf([]Sighting{core}, "10.0.3.200") || OnNetworkOf([]Sighting{core}, "192.0.2.2") || OnNetworkOf([]Sighting{core}, "a-name") {
		t.Error("which addresses are on a network of the core")
	}
	if !slices.Contains(Roots, ipAdEntNetMask) || !slices.Contains(Roots, ipAddressPrefix) || !slices.Contains(Roots, ipForwarding) {
		t.Error("what is read is not walked")
	}
}
