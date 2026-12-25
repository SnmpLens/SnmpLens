package routes

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"
)

func integer(n int) gosnmp.SnmpPDU { return gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: n} }
func ip(s string) gosnmp.SnmpPDU   { return gosnmp.SnmpPDU{Type: gosnmp.IPAddress, Value: s} }

// row is a row of a table: its index, and its cells by column.
func row(entry, instance string, cells map[string]gosnmp.SnmpPDU) Row {
	r := Row{Instance: instance, Cells: map[string]gosnmp.SnmpPDU{}}
	for c, v := range cells {
		r.Cells[entry+c] = v
	}
	return r
}

// The same routes, as each of the three tables writes them.
func TestTheThreeTablesSayTheSame(t *testing.T) {
	inet := func(instance string, ifIndex, kind, proto, metric int) Row {
		return row(inetCidrRouteEntry, instance, map[string]gosnmp.SnmpPDU{"7": integer(ifIndex), "8": integer(kind),
			"9": integer(proto), "10": {Type: gosnmp.Gauge32, Value: uint(60)}, "11": {Type: gosnmp.Gauge32, Value: uint(0)},
			"12": integer(metric), "17": integer(1)})
	}
	cidr := func(instance string, ifIndex, kind, proto, metric int) Row {
		return row(ipCidrRouteEntry, instance, map[string]gosnmp.SnmpPDU{"5": integer(ifIndex), "6": integer(kind),
			"7": integer(proto), "8": integer(60), "10": integer(0), "11": integer(metric), "16": integer(1)})
	}
	old := func(dest, mask, hop string, ifIndex, kind, proto, metric int) Row {
		return row(ipRouteEntry, dest, map[string]gosnmp.SnmpPDU{"2": integer(ifIndex), "3": integer(metric), "7": ip(hop),
			"8": integer(kind), "9": integer(proto), "10": integer(60), "11": ip(mask)})
	}
	want := []Route{
		{Dest: netip.MustParsePrefix("0.0.0.0/0"), NextHop: netip.MustParseAddr("10.0.0.1"), IfIndex: 2, Proto: ProtoStatic, Metric: 1, Age: 60, Active: true},
		{Dest: netip.MustParsePrefix("10.0.0.0/24"), IfIndex: 2, Kind: Direct, Proto: ProtoLocal, Metric: 0, Age: 60, Active: true},
		{Dest: netip.MustParsePrefix("10.20.0.0/16"), NextHop: netip.MustParseAddr("10.0.0.2"), IfIndex: 2, Proto: 13, Metric: 20, Age: 60, Active: true},
	}
	for i, rows := range [][]Row{
		{
			inet("1.4.0.0.0.0.0.2.0.0.1.4.10.0.0.1", 2, 4, 3, 1),
			inet("1.4.10.0.0.0.24.2.0.0.1.4.0.0.0.0", 2, 3, 2, 0),
			inet("1.4.10.20.0.0.16.2.0.0.1.4.10.0.0.2", 2, 4, 13, 20),
		},
		{
			cidr("0.0.0.0.0.0.0.0.0.10.0.0.1", 2, 4, 3, 1),
			cidr("10.0.0.0.255.255.255.0.0.0.0.0.0", 2, 3, 2, 0),
			cidr("10.20.0.0.255.255.0.0.0.10.0.0.2", 2, 4, 13, 20),
		},
		{
			old("0.0.0.0", "0.0.0.0", "10.0.0.1", 2, 4, 3, 1),
			old("10.0.0.0", "255.255.255.0", "0.0.0.0", 2, 3, 2, 0),
			old("10.20.0.0", "255.255.0.0", "10.0.0.2", 2, 4, 13, 20),
		},
	} {
		var got Table
		if n := got.Add(Sources[i], rows); n != len(rows) || got.Unread != 0 || !got.Enough() || !slices.Equal(got.From, []string{Sources[i].Name}) {
			t.Errorf("%s: %d read, %d not, from %v", Sources[i].Name, n, got.Unread, got.From)
		}
		for j := range got.Routes {
			if !strings.HasPrefix(got.Routes[j].Key, Sources[i].Name+".") {
				t.Errorf("key %q", got.Routes[j].Key)
			}
			got.Routes[j].Key = ""
		}
		if !slices.Equal(got.Routes, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", Sources[i].Name, got.Routes, want)
		}
	}
}

// What devices put in the newest table beside plain IPv4: IPv6, an address with
// its zone, a next hop of no type, a policy of any length, routes that go
// nowhere and one not in use.
func TestTheIndexOfTheNewestTable(t *testing.T) {
	six := func(a string) string {
		var b strings.Builder
		for _, o := range netip.MustParseAddr(a).As16() {
			b.WriteString("." + strconv.Itoa(int(o)))
		}
		return b.String()
	}
	cells := func(kind, status int) map[string]gosnmp.SnmpPDU {
		return map[string]gosnmp.SnmpPDU{"8": integer(kind), "17": integer(status), "12": integer(-1)}
	}
	var got Table
	got.Add(Sources[0], []Row{
		row(inetCidrRouteEntry, "2.16"+six("2001:db8::")+".32.2.0.0.2.16"+six("fd00::1"), cells(4, 1)),
		row(inetCidrRouteEntry, "4.20"+six("fe80::")+".0.0.0.3.64.0.0.0", cells(3, 1)),
		row(inetCidrRouteEntry, "1.4.192.0.2.0.24.7.1.3.6.1.4.1.9.0.0", cells(5, 1)),
		row(inetCidrRouteEntry, "1.4.198.51.100.0.24.0.0.0", cells(2, 1)),
		row(inetCidrRouteEntry, "1.4.203.0.113.0.24.0.1.4.10.0.0.9", cells(4, 2)),
	})
	want := []struct {
		dest, hop string
		kind      Kind
		active    bool
	}{
		{"2001:db8::/32", "fd00::1", Via, true},
		{"fe80::/64", "", Direct, true},
		{"192.0.2.0/24", "", Blackhole, true},
		{"198.51.100.0/24", "", Reject, true},
		{"203.0.113.0/24", "10.0.0.9", Via, false},
	}
	if len(got.Routes) != len(want) || got.Unread != 0 {
		t.Fatalf("%d routes, %d unread", len(got.Routes), got.Unread)
	}
	for i, w := range want {
		hop := ""
		if a := got.Routes[i].NextHop; a.IsValid() {
			hop = a.String()
		}
		if r := got.Routes[i]; r.Dest.String() != w.dest || hop != w.hop || r.Kind != w.kind || r.Active != w.active || r.Metric != -1 || r.Age != -1 {
			t.Errorf("%d: %+v, want %+v", i, r, w)
		}
	}
	// IPv6 alone: the IPv4 routes may be in an older table.
	var v6 Table
	v6.Add(Sources[0], []Row{row(inetCidrRouteEntry, "2.16"+six("2001:db8::")+".32.0.0.0", cells(3, 1))})
	if v6.Enough() {
		t.Error("the IPv4 routes are not looked for")
	}
}

// A row whose index says no route is counted, and read as nothing else.
func TestRowsThatSayNoRoute(t *testing.T) {
	for i, bad := range [][]string{
		{"", "1", "1.4.10.0.0", "1.4.10.0.0.0", "1.4.10.0.0.0.33.0.0.0", "1.4.10.0.0.999.24.0.0.0", "1.4.10.0.0.0.24.9.0",
			"16.3.99.111.109.0.0.0.0", "1.4.10.0.0.0.24.0.1.4.10.0.0.1.7", "0.0.24.0.0.0", "1.4.10.0.0.0.24.0.1.99999999999"},
		{"10.0.0.0.255.0.255.0.0.0.0.0.0", "10.0.0.0.255.0.0.0", "10.0.0.256.255.0.0.0.0.0.0.0.0"},
		{"10.0.0.0", "10.0.0"},
	} {
		var got Table
		for _, instance := range bad {
			got.Add(Sources[i], []Row{{Instance: instance}})
		}
		if len(got.Routes) != 0 || got.Unread != len(bad) || got.From != nil {
			t.Errorf("%s: %+v, %d unread of %d", Sources[i].Name, got.Routes, got.Unread, len(bad))
		}
	}
}

// The longest prefix takes an address, every route to it with the lowest metric
// first, and one not in use takes nothing.
func TestTheRouteOfAnAddress(t *testing.T) {
	add := func(dest string, metric int, active bool) Route {
		return Route{Key: dest, Dest: netip.MustParsePrefix(dest), Metric: metric, Active: active}
	}
	table := Table{Routes: []Route{
		add("0.0.0.0/0", 1, true), add("10.20.0.0/16", 20, true), add("10.20.5.0/24", 30, true), add("10.20.5.0/24", 10, true),
		add("10.20.5.8/32", 0, false), add("2001:db8::/32", -1, true),
	}}
	for a, want := range map[string][]int{
		"10.20.5.8": {3, 2}, "10.20.6.1": {1}, "192.0.2.1": {0}, "::ffff:10.20.6.1": {1}, "2001:db8::7": {5}, "2001:db9::7": nil,
	} {
		if got := table.Lookup(netip.MustParseAddr(a)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", a, got, want)
		}
	}
}

// A device's addresses, from either table: no broadcast, no loopback, none of a
// link alone, and one given twice kept once.
func TestTheAddressesOfADevice(t *testing.T) {
	var got Table
	kind := func(n int) map[string]gosnmp.SnmpPDU { return map[string]gosnmp.SnmpPDU{"4": integer(n)} }
	got.AddAddresses([]Row{
		row(ipAddressEntry, "1.4.10.0.0.1", kind(1)), row(ipAddressEntry, "1.4.10.0.0.255", kind(3)),
		row(ipAddressEntry, "1.4.127.0.0.1", kind(1)), row(ipAddressEntry, "2.16.253.0.0.0.0.0.0.0.0.0.0.0.0.0.0.1", kind(1)),
		row(ipAddressEntry, "2.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1", kind(1)), row(ipAddressEntry, "1.4.10", kind(1)),
	})
	got.AddAddresses([]Row{row(ipAdEntry, "10.0.0.1", nil), row(ipAdEntry, "10.0.1.1", nil), row(ipAdEntry, "10.0", nil)})
	var said []string
	for _, a := range got.Addresses {
		said = append(said, a.String())
	}
	if want := []string{"10.0.0.1", "fd00::1", "10.0.1.1"}; !slices.Equal(said, want) {
		t.Errorf("%v, want %v", said, want)
	}
	if !got.Owns(netip.MustParseAddr("::ffff:10.0.1.1")) || got.Owns(netip.MustParseAddr("10.0.0.255")) {
		t.Error("Owns")
	}
}

// An index is what a device sends: none ends the application.
func FuzzIndex(f *testing.F) {
	f.Add("1.4.10.0.0.0.24.2.0.0.1.4.10.0.0.1")
	f.Add("10.0.0.0.255.0.0.0.0.0.0.0.0")
	f.Add("2.16.1.1")
	f.Add("0.0.0.0.270.0.0.0.0.0.0.0.0")
	f.Fuzz(func(t *testing.T, instance string) {
		var got Table
		for _, s := range Sources {
			got.Add(s, []Row{{Instance: instance}})
		}
		got.AddAddresses([]Row{{Instance: instance}, row(ipAddressEntry, instance, map[string]gosnmp.SnmpPDU{"4": integer(1)})})
		for _, r := range got.Routes {
			if !r.Dest.IsValid() {
				t.Errorf("%q gives %+v", instance, r)
			}
		}
		got.Lookup(netip.MustParseAddr("10.0.0.1"))
	})
}
