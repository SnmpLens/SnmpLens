package simulator

import (
	"fmt"
	"net/netip"

	"github.com/gosnmp/gosnmp"
)

// What the routers of the bench say to each other: OSPF between those of a subnet,
// and VRRP between two of a site that are plugged into the same one.

// BenchArea is a subnet a router speaks OSPF on.
type BenchArea struct {
	At netip.Prefix // the router's own address there
	// First and Second are the routers the others leave it to, by address: the
	// designated one and its backup, which is none when there is one router.
	First, Second netip.Addr
	Others        []BenchRouter
}

// BenchRouter is another router of a subnet.
type BenchRouter struct {
	Addr, Router netip.Addr
	State        int // ospfNbrState
}

// The states of an OSPF neighbour the bench has.
const (
	ospfTwoWay  = 4
	ospfExStart = 5
	ospfFull    = 8
)

// BenchShare is an address two routers of a site have between them.
type BenchShare struct {
	Port string // by ifName
	// Address is the first one's own, and Router this one's.
	Address, Router netip.Addr
	First           bool
}

// ospfOf is what a router says of the others on a subnet, those there being in the
// order they came: the first two are who the rest leave it to.
func ospfOf(id string, there []benchOn, routerID func(string) netip.Addr) BenchArea {
	a := BenchArea{First: there[0].at}
	if len(there) > 1 {
		a.Second = there[1].at
	}
	me := 0
	for i, r := range there {
		if r.id == id {
			a.At, me = netip.PrefixFrom(r.at, 24), i
		}
	}
	for i, r := range there {
		if i == me {
			continue
		}
		o := BenchRouter{Addr: r.at, Router: routerID(r.id), State: ospfFull}
		switch {
		case i > 1 && me > 1:
			o.State = ospfTwoWay
		case r.stuck || there[me].stuck:
			o.State = ospfExStart
		}
		a.Others = append(a.Others, o)
	}
	return a
}

// addOSPF adds OSPF-MIB: the router, its area, the subnets it speaks it on and who
// it met there.
func addOSPF(o *objects, s stack) {
	w := s.wiring
	const ospf = "1.3.6.1.2.1.14."
	o.add(ospf+"1.1.0", gosnmp.IPAddress, Const(w.OSPF[0].At.Addr().String()))
	o.add(ospf+"1.2.0", gosnmp.Integer, Const(1))
	o.add(ospf+"1.3.0", gosnmp.Integer, Const(2))
	o.add(ospf+"1.4.0", gosnmp.Integer, Const(2))
	o.add(ospf+"1.5.0", gosnmp.Integer, Const(2))
	o.add(ospf+"1.6.0", gosnmp.Gauge32, Const(uint32(0)))
	o.add(ospf+"1.7.0", gosnmp.Integer, Const(0))
	o.add(ospf+"1.8.0", gosnmp.Integer, Const(2))
	refreshed := Counter(1.0/1800, 40, Swing{}) // each one half an hour
	o.add(ospf+"1.9.0", gosnmp.Counter32, refreshed)
	o.add(ospf+"1.10.0", gosnmp.Counter32, Counter(1.0/300, 200, Swing{}))

	area := func(c int) string { return fmt.Sprintf(ospf+"2.1.%d.0.0.0.0", c) }
	o.add(area(1), gosnmp.IPAddress, Const("0.0.0.0"))
	o.add(area(2), gosnmp.Integer, Const(0))
	o.add(area(3), gosnmp.Integer, Const(1))
	o.add(area(4), gosnmp.Counter32, Const(uint32(12)))
	o.add(area(5), gosnmp.Gauge32, Const(uint32(0)))
	o.add(area(6), gosnmp.Gauge32, Const(uint32(0)))
	o.add(area(7), gosnmp.Gauge32, Const(uint32(2*len(w.OSPF))))
	o.add(area(8), gosnmp.Integer, Const(0x3f2a1))
	o.add(area(9), gosnmp.Integer, Const(2))
	o.add(area(10), gosnmp.Integer, Const(1))

	text := func(a netip.Addr) string {
		if !a.IsValid() {
			return "0.0.0.0"
		}
		return a.String()
	}
	for _, a := range w.OSPF {
		at := a.At.Addr()
		state := 7
		switch at {
		case a.First:
			state = 5
		case a.Second:
			state = 6
		}
		col := func(c int) string { return fmt.Sprintf(ospf+"7.1.%d.%s.0", c, addrArcs(at)) }
		o.add(col(1), gosnmp.IPAddress, Const(at.String()))
		for _, v := range [][2]int{{2, 0}, {4, 1}, {5, 1}, {6, 1}, {7, 1}, {8, 5}, {9, 10}, {10, 40}, {11, 120}, {12, state}} {
			o.add(col(v[0]), gosnmp.Integer, Const(v[1]))
		}
		o.add(col(3), gosnmp.IPAddress, Const("0.0.0.0"))
		o.add(col(13), gosnmp.IPAddress, Const(text(a.First)))
		o.add(col(14), gosnmp.IPAddress, Const(text(a.Second)))
		o.add(col(15), gosnmp.Counter32, Const(uint32(2)))
		for _, r := range a.Others {
			nbr := func(c int) string { return fmt.Sprintf(ospf+"10.1.%d.%s.0", c, addrArcs(r.Addr)) }
			o.add(nbr(1), gosnmp.IPAddress, Const(r.Addr.String()))
			o.add(nbr(3), gosnmp.IPAddress, Const(r.Router.String()))
			for _, v := range [][2]int{{2, 0}, {4, 2}, {5, 1}, {6, r.State}, {9, 1}, {10, 1}, {11, 2}} {
				o.add(nbr(v[0]), gosnmp.Integer, Const(v[1]))
			}
			o.add(nbr(7), gosnmp.Counter32, Const(uint32(6)))
			o.add(nbr(8), gosnmp.Gauge32, Const(uint32(0)))
		}
	}
}

// addVRRP adds VRRP-MIB for the address a router shares. The one whose own it is
// has priority 255, as RFC 3768 has it, and answers for it.
func addVRRP(o *objects, s stack) {
	v := s.wiring.Shared
	index := 0
	for _, f := range s.ifs {
		if f.ifName() == v.Port {
			index = f.index
		}
	}
	if index == 0 {
		return
	}
	state, priority := 2, 100
	if v.First {
		state, priority = 3, 255
	}
	const group = 1
	o.add("1.3.6.1.2.1.68.1.1.0", gosnmp.Integer, Const(2)) // vrrpNodeVersion
	o.add("1.3.6.1.2.1.68.1.2.0", gosnmp.Integer, Const(2)) // vrrpNotificationCntl: disabled
	col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.68.1.3.1.%d.%d.%d", c, index, group) }
	o.add(col(2), gosnmp.OctetString, Const([]byte{0, 0, 0x5e, 0, 1, group}))
	for _, x := range [][2]int{{3, state}, {4, 1}, {5, priority}, {6, 1}, {9, 1}, {11, 1}, {12, 1}, {14, 1}, {15, 1}} {
		o.add(col(x[0]), gosnmp.Integer, Const(x[1]))
	}
	o.add(col(7), gosnmp.IPAddress, Const(v.Address.String()))
	o.add(col(8), gosnmp.IPAddress, Const(v.Router.String()))
	o.add(col(10), gosnmp.OctetString, Const(""))
	o.add(col(13), gosnmp.TimeTicks, Uptime())
	o.add(fmt.Sprintf("1.3.6.1.2.1.68.1.4.1.2.%d.%d.%s", index, group, addrArcs(v.Address)), gosnmp.Integer, Const(1))
}
