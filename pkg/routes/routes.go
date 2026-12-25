// Package routes reads a device's routing table: where it sends what is not for
// it, as IP-FORWARD-MIB and RFC1213-MIB give it, and which of its routes takes
// an address. It is pure: internal/app walks the device
// (design/routes.md).
package routes

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/netaddr"
)

// The three tables a device may keep its routes in, the newest first. An agent
// that has the first often has the others too, with the same routes.
const (
	inetCidrRouteEntry = "1.3.6.1.2.1.4.24.7.1."
	ipCidrRouteEntry   = "1.3.6.1.2.1.4.24.4.1."
	ipRouteEntry       = "1.3.6.1.2.1.4.21.1."
)

// Kind is what a device does with what a route takes.
type Kind int

const (
	Via       Kind = iota // sent to the next hop
	Direct                // on a network of the device's: delivered to the address itself
	Reject                // refused, and the sender told
	Blackhole             // dropped, and nobody told
)

// Proto is how a route came to be there, as IANAipRouteProtocol numbers it.
type Proto int

const (
	ProtoOther  Proto = 1
	ProtoLocal  Proto = 2
	ProtoStatic Proto = 3
)

var protoNames = map[Proto]string{4: "ICMP", 5: "EGP", 6: "GGP", 7: "HELLO", 8: "RIP", 9: "IS-IS", 10: "ES-IS",
	11: "IGRP", 12: "BBN SPF", 13: "OSPF", 14: "BGP", 15: "IDPR", 16: "EIGRP", 17: "DVMRP", 18: "RPL", 19: "DHCP", 20: "TTDP"}

// String is a protocol's name, "" for what is no protocol: other, local and
// static, which are said in the reader's language.
func (p Proto) String() string { return protoNames[p] }

// Route is one line of a routing table.
type Route struct {
	// Key tells the route from the others of its device: the table's index.
	Key  string
	Dest netip.Prefix
	// NextHop is not valid when the device gives none, as for its own networks.
	NextHop netip.Addr
	IfIndex int
	// Port is the interface's name, when the device gives it.
	Port  string
	Kind  Kind
	Proto Proto
	// Metric and Age, in seconds, are -1 when they are not given.
	Metric int
	Age    int64
	// AS is the autonomous system of the next hop, 0 when there is none.
	AS uint32
	// Active is a route in use: a table may list some that are not.
	Active bool
}

// Row is a row of a table: its index, and its cells by their column's OID.
type Row struct {
	Instance string
	Cells    map[string]gosnmp.SnmpPDU
}

// Source is a table routes are read from.
type Source struct {
	Name    string
	Columns []string
	entry   string
	read    func(cell func(column int) (int64, bool), row Row, index []int) (Route, bool)
}

// Sources are the tables to read, in order: the next is read only while no IPv4
// route has been found (Table.Enough).
var Sources = []Source{
	source("inetCidrRouteTable", inetCidrRouteEntry, readInetCidr, 7, 8, 9, 10, 11, 12, 17),
	source("ipCidrRouteTable", ipCidrRouteEntry, readIPCidr, 5, 6, 7, 8, 10, 11, 16),
	source("ipRouteTable", ipRouteEntry, readIPRoute, 2, 3, 7, 8, 9, 10, 11),
}

func source(name, entry string, read func(func(int) (int64, bool), Row, []int) (Route, bool), columns ...int) Source {
	s := Source{Name: name, entry: entry, read: read}
	for _, c := range columns {
		s.Columns = append(s.Columns, entry+strconv.Itoa(c))
	}
	return s
}

// Table is a device's routes, as far as they were read.
type Table struct {
	Routes []Route
	// From are the tables that held them.
	From []string
	// Unread is how many rows had an index that says no route.
	Unread int
	// More is a table longer than what is read of one.
	More bool
	// Addresses are the device's own.
	Addresses []netip.Addr
}

// Add reads rows of a source, and says how many were routes.
func (t *Table) Add(s Source, rows []Row) int {
	n := 0
	for _, row := range rows {
		index, ok := arcs(row.Instance)
		var r Route
		if ok {
			r, ok = s.read(func(c int) (int64, bool) { return number(row.Cells[s.entry+strconv.Itoa(c)]) }, row, index)
		}
		if !ok {
			t.Unread++
			continue
		}
		r.Key = s.Name + "." + row.Instance
		if r.NextHop.IsValid() && r.NextHop.IsUnspecified() {
			r.NextHop = netip.Addr{}
		}
		if r.Kind == Via && !r.NextHop.IsValid() {
			r.Kind = Direct
		}
		t.Routes = append(t.Routes, r)
		n++
	}
	if n > 0 && !slices.Contains(t.From, s.Name) {
		t.From = append(t.From, s.Name)
	}
	return n
}

// Enough says that the older tables have nothing to add. An agent may give its
// IPv6 routes alone in the newest, and the others where it always did.
func (t *Table) Enough() bool {
	return slices.ContainsFunc(t.Routes, func(r Route) bool { return r.Dest.Addr().Is4() })
}

// NamePorts gives each route the name of its interface.
func (t *Table) NamePorts(names map[int]string) {
	for i := range t.Routes {
		t.Routes[i].Port = names[t.Routes[i].IfIndex]
	}
}

// Lookup is the routes that take an address, by their place in Routes: those of
// the longest prefix that holds it, the lowest metric first, none when nothing
// does. Several may share one prefix, and the table does not say which are used
// at once.
func (t *Table) Lookup(a netip.Addr) []int {
	a = a.Unmap().WithZone("")
	bits := -1
	var found []int
	for i, r := range t.Routes {
		if !r.Active || r.Dest.Bits() < bits || !r.Dest.Contains(a) {
			continue
		}
		if r.Dest.Bits() > bits {
			bits, found = r.Dest.Bits(), found[:0]
		}
		found = append(found, i)
	}
	slices.SortStableFunc(found, func(x, y int) int { return t.Routes[x].cost() - t.Routes[y].cost() })
	return found
}

// cost orders routes to one place: one with no metric is no worse than another.
func (r Route) cost() int { return max(r.Metric, 0) }

// Owns says that an address is one of the device's.
func (t *Table) Owns(a netip.Addr) bool { return slices.Contains(t.Addresses, a.Unmap().WithZone("")) }

// readInetCidr reads a row of inetCidrRouteTable (RFC 4292), indexed by the
// destination, its length, a policy, and the next hop.
func readInetCidr(cell func(int) (int64, bool), _ Row, index []int) (Route, bool) {
	dest, rest, ok := inetAddress(index)
	if !ok || !dest.IsValid() || len(rest) < 2 {
		return Route{}, false
	}
	bits := rest[0]
	policy := rest[1]
	if policy < 0 || len(rest) < 2+policy || bits < 0 || bits > dest.BitLen() {
		return Route{}, false
	}
	hop, rest, ok := inetAddress(rest[2+policy:])
	if !ok || len(rest) != 0 {
		return Route{}, false
	}
	r := Route{Dest: netip.PrefixFrom(dest, bits), NextHop: hop, IfIndex: whole(cell(7)), Proto: Proto(whole(cell(9))),
		Metric: metric(cell(12)), Age: age(cell(10)), AS: system(cell(11)), Active: inUse(cell(17))}
	switch whole(cell(8)) {
	case 2:
		r.Kind = Reject
	case 3:
		r.Kind = Direct
	case 5:
		r.Kind = Blackhole
	}
	return r, true
}

// readIPCidr reads a row of ipCidrRouteTable (RFC 2096), indexed by the
// destination, its mask, the type of service and the next hop.
func readIPCidr(cell func(int) (int64, bool), _ Row, index []int) (Route, bool) {
	if len(index) != 13 {
		return Route{}, false
	}
	dest, okDest := ip4(index[:4])
	mask, okMask := ip4(index[4:8])
	hop, okHop := ip4(index[9:13])
	bits := netaddr.MaskBits(mask.String())
	if !okDest || !okMask || !okHop || bits < 0 {
		return Route{}, false
	}
	r := Route{Dest: netip.PrefixFrom(dest, bits), NextHop: hop, IfIndex: whole(cell(5)), Proto: Proto(whole(cell(7))),
		Metric: metric(cell(11)), Age: age(cell(8)), AS: system(cell(10)), Active: inUse(cell(16))}
	switch whole(cell(6)) {
	case 2:
		r.Kind = Reject
	case 3:
		r.Kind = Direct
	}
	return r, true
}

// readIPRoute reads a row of ipRouteTable (RFC 1213), indexed by the
// destination alone, so that it holds one route to each.
func readIPRoute(cell func(int) (int64, bool), row Row, index []int) (Route, bool) {
	dest, ok := ip4(index)
	if !ok {
		return Route{}, false
	}
	bits := 0
	if mask, given := address(row.Cells[ipRouteEntry+"11"]); given {
		bits = netaddr.MaskBits(mask.String())
	} else if !dest.IsUnspecified() {
		bits = -1 // without its mask, what the route takes is anybody's guess
	}
	if bits < 0 {
		return Route{}, false
	}
	hop, _ := address(row.Cells[ipRouteEntry+"7"])
	r := Route{Dest: netip.PrefixFrom(dest, bits), NextHop: hop, IfIndex: whole(cell(2)), Proto: Proto(whole(cell(9))),
		Metric: metric(cell(3)), Age: age(cell(10)), Active: true}
	switch whole(cell(8)) {
	case 2: // invalid: a row the agent has not taken away yet
		r.Active = false
	case 3:
		r.Kind = Direct
	}
	return r, true
}

// arcs is an index as its numbers.
func arcs(instance string) ([]int, bool) {
	parts := strings.Split(strings.TrimPrefix(instance, "."), ".")
	out := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || int64(n) > 1<<32-1 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// inetAddress reads an InetAddressType and an InetAddress, its length first, off
// an index. An address of the type unknown is none, and one of a type this does
// not know is refused. A zone is an interface of the device's: left out.
func inetAddress(index []int) (a netip.Addr, rest []int, ok bool) {
	if len(index) < 2 || index[1] < 0 || len(index) < 2+index[1] {
		return a, nil, false
	}
	kind, octets, rest := index[0], index[2:2+index[1]], index[2+index[1]:]
	switch {
	case len(octets) == 0:
		return a, rest, true
	case kind == 1 && len(octets) == 4, kind == 3 && len(octets) == 8:
		a, ok = ip4(octets[:4])
	case kind == 2 && len(octets) == 16, kind == 4 && len(octets) == 20:
		var b [16]byte
		for i, n := range octets[:16] {
			if n > 255 {
				return a, nil, false
			}
			b[i] = byte(n)
		}
		a, ok = netip.AddrFrom16(b), true
	}
	return a, rest, ok
}

func ip4(octets []int) (netip.Addr, bool) {
	if len(octets) != 4 {
		return netip.Addr{}, false
	}
	var b [4]byte
	for i, n := range octets {
		if n < 0 || n > 255 {
			return netip.Addr{}, false
		}
		b[i] = byte(n)
	}
	return netip.AddrFrom4(b), true
}

func address(p gosnmp.SnmpPDU) (netip.Addr, bool) {
	s, ok := p.Value.(string)
	if !ok || p.Type != gosnmp.IPAddress {
		return netip.Addr{}, false
	}
	a, err := netip.ParseAddr(s)
	return a, err == nil && a.Is4()
}

func number(p gosnmp.SnmpPDU) (int64, bool) {
	switch p.Value.(type) {
	case nil, string, []byte:
		return 0, false
	}
	return gosnmp.ToBigInt(p.Value).Int64(), true
}

func whole(n int64, _ bool) int { return int(n) }

func metric(n int64, ok bool) int {
	if !ok || n < 0 {
		return -1
	}
	return int(n)
}

func age(n int64, ok bool) int64 {
	if !ok || n < 0 {
		return -1
	}
	return n
}

func system(n int64, ok bool) uint32 {
	if !ok || n < 0 || n > 1<<32-1 {
		return 0
	}
	return uint32(n)
}

// inUse reads a RowStatus: a table without one lists what it uses.
func inUse(n int64, ok bool) bool { return !ok || n == 1 }

// AddressColumns are the columns a device's addresses are read from, each with
// its type beside it when the table has one: the index holds the address.
var AddressColumns = [][]string{
	{ipAddressEntry + "4"}, // ipAddressTable: unicast, anycast, broadcast
	{ipAdEntry + "2"},      // ipAddrTable
}

const (
	ipAddressEntry = "1.3.6.1.2.1.4.34.1."
	ipAdEntry      = "1.3.6.1.2.1.4.20.1."
)

// AddAddresses reads the device's addresses off the rows of one of
// AddressColumns. A broadcast address is nobody's, and those of the loopback and
// of a link are on every device.
func (t *Table) AddAddresses(rows []Row) {
	for _, row := range rows {
		a := netaddr.OfIndex(row.Instance)
		if kind, has := row.Cells[ipAddressEntry+"4"]; !has {
			a, _ = netip.ParseAddr(row.Instance)
		} else if n, _ := number(kind); n == 3 {
			continue
		}
		if !a.IsValid() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() ||
			slices.Contains(t.Addresses, a) {
			continue
		}
		t.Addresses = append(t.Addresses, a)
	}
}
