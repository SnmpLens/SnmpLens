package simulator

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
)

// ringBench is three switches cabled in a ring, the core and the Aruba by two
// cables that work as one, and a server that fell to half duplex.
func ringBench(t *testing.T) testBench {
	b := newTestBench(t)
	b.links = []Link{
		{ID: "l1", A: LinkEnd{b.access.ID, "Gi0/1"}, B: LinkEnd{b.core.ID, "Te1/1/1"}},
		{ID: "l2", A: LinkEnd{b.aruba.ID, "25"}, B: LinkEnd{b.core.ID, "Te1/1/2"}, Bundle: true},
		{ID: "l3", A: LinkEnd{b.core.ID, "Te1/1/3"}, B: LinkEnd{b.aruba.ID, "27"}, Bundle: true},
		{ID: "l4", A: LinkEnd{b.access.ID, "Gi0/2"}, B: LinkEnd{b.aruba.ID, "26"}},
		{ID: "l5", A: LinkEnd{b.phone.ID, "eth0"}, B: LinkEnd{b.aruba.ID, "18"}},
		{ID: "l6", A: LinkEnd{b.srv.ID, "eth0"}, B: LinkEnd{b.access.ID, "Fa0/5"}, Fault: CableHalf},
		{ID: "l7", A: LinkEnd{b.ap.ID, "eth0"}, B: LinkEnd{b.core.ID, "Gi1/0/5"}, Fault: CableSlow},
	}
	if err := CheckLinks(b.devices(), b.links); err != nil {
		t.Fatal(err)
	}
	wiring := PlanBench(b.devices(), b.links)
	for _, d := range []*Device{&b.core, &b.access, &b.aruba, &b.phone, &b.ap, &b.srv} {
		d.Wiring = wiring[d.ID]
	}
	return b
}

func one(t *testing.T, of *tree, oid string) any {
	t.Helper()
	v, ok := under(of, oid[:strings.LastIndexByte(oid, '.')])[oid[strings.LastIndexByte(oid, '.')+1:]]
	if !ok {
		t.Fatalf("%s: no such object", oid)
	}
	return v
}

// The two ends of a cable agree on its speed, its duplex and what it is made of.
func TestBothEndsOfACableAgree(t *testing.T) {
	b := ringBench(t)
	for _, c := range []struct {
		d       Device
		index   int
		mbps    int
		duplex  int
		mau     int
		module  string
		partner string
	}{
		{b.access, 25, 1000, 3, 26, "GLC-SX-MMD", "fibre, at the speed of the slower"},
		{b.core, c9300Uplink(1), 1000, 3, 26, "GLC-SX-MMD", "a gigabit module in a port of ten"},
		{b.aruba, 25, 10_000, 3, 36, "J9150D", "fibre"},
		{b.core, c9300Uplink(2), 10_000, 3, 36, "SFP-10G-SR", "fibre"},
		{b.access, 5, 100, 2, 15, "", "half duplex"},
		{b.srv, 2, 100, 3, 0, "", "full at its other end"},
		{b.core, c9300Front(5), 100, 3, 16, "", "a broken pair"},
	} {
		v := viewOf(t, c.d, "")
		if got := intOf(one(t, v, fmt.Sprintf("1.3.6.1.2.1.31.1.1.1.15.%d", c.index))); got != c.mbps {
			t.Errorf("%s port %d (%s): %d Mbit/s", c.d.Name, c.index, c.partner, got)
		}
		if got := intOf(one(t, v, fmt.Sprintf("1.3.6.1.2.1.10.7.2.1.19.%d", c.index))); got != c.duplex {
			t.Errorf("%s port %d (%s): duplex %d", c.d.Name, c.index, c.partner, got)
		}
		mau := textOf(under(v, "1.3.6.1.2.1.26.2.1.1.3")[fmt.Sprintf("%d.1", c.index)])
		if want := fmt.Sprintf(".1.3.6.1.2.1.26.4.%d", c.mau); c.mau != 0 && mau != want || c.mau == 0 && mau != "" {
			t.Errorf("%s port %d (%s): MAU %q", c.d.Name, c.index, c.partner, mau)
		}
		// The port is in the module, by ENTITY-MIB.
		module := ""
		for part, v2 := range under(v, "1.3.6.1.2.1.47.1.3.2.1.2") {
			if textOf(v2) == fmt.Sprintf(".1.3.6.1.2.1.2.2.1.1.%d", c.index) {
				in := intOf(under(v, "1.3.6.1.2.1.47.1.1.1.1.4")[strings.TrimSuffix(part, ".0")])
				if intOf(under(v, "1.3.6.1.2.1.47.1.1.1.1.5")[fmt.Sprint(in)]) == classModule {
					module = textOf(under(v, "1.3.6.1.2.1.47.1.1.1.1.13")[fmt.Sprint(in)])
				}
			}
		}
		if module != c.module {
			t.Errorf("%s port %d (%s): the module %q", c.d.Name, c.index, c.partner, module)
		}
	}
}

// Two cables that work as one are one port of each switch: an interface over
// theirs, where the stations are learnt.
func TestAnAggregateIsOnePort(t *testing.T) {
	b := ringBench(t)
	for _, c := range []struct {
		d       Device
		name    string
		members []int
	}{{b.core, "Po1", []int{c9300Uplink(2), c9300Uplink(3)}}, {b.aruba, "Trk1", []int{25, 27}}} {
		v := viewOf(t, c.d, "")
		if got := textOf(one(t, v, "1.3.6.1.2.1.31.1.1.1.1.5001")); got != c.name {
			t.Errorf("%s: the aggregate is %q", c.d.Name, got)
		}
		if got := intOf(one(t, v, "1.3.6.1.2.1.31.1.1.1.15.5001")); got != 20_000 {
			t.Errorf("%s: at %d Mbit/s", c.d.Name, got)
		}
		stack, attached := under(v, "1.3.6.1.2.1.31.1.2.1.3"), under(v, "1.2.840.10006.300.43.1.2.1.1.13")
		for _, m := range c.members {
			if stack[fmt.Sprintf("5001.%d", m)] == nil || stack[fmt.Sprintf("0.%d", m)] != nil || intOf(attached[fmt.Sprint(m)]) != 5001 {
				t.Errorf("%s: port %d is not under it: %v, %v", c.d.Name, m, stack, attached)
			}
		}
		bridged := map[int]string{}
		for p, i := range under(v, "1.3.6.1.2.1.17.1.4.1.2") {
			bridged[intOf(i)] = p
		}
		if bridged[5001] == "" || bridged[c.members[0]] != "" || bridged[c.members[1]] != "" {
			t.Errorf("%s bridges %v", c.d.Name, bridged)
		}
	}
	// The phone behind it is learnt on it, by the core.
	found := ""
	for _, s := range b.core.Wiring.Ports["Te1/1/2"].Behind {
		if s.VLAN == 30 {
			found = macArcs(s.MAC)
		}
	}
	voice := viewOf(t, b.core, "vlan-30")
	port := intOf(under(voice, "1.3.6.1.2.1.17.4.3.1.2")[found])
	if got := intOf(one(t, voice, fmt.Sprintf("1.3.6.1.2.1.17.1.4.1.2.%d", port))); found == "" || got != 5001 {
		t.Errorf("%s is learnt on the interface %d", found, got)
	}
}

// Switches in a ring have one root, and one end closed: nothing is learnt there.
func TestARingIsClosedByTheSpanningTree(t *testing.T) {
	b := ringBench(t)
	root := net.HardwareAddr(bytesOf(one(t, viewOf(t, b.core, ""), "1.3.6.1.2.1.17.1.1.0")))
	want := string(append([]byte{0x60, 0x00}, root...))
	closed := map[string][]string{}
	for _, d := range []Device{b.core, b.access, b.aruba} {
		v := viewOf(t, d, "")
		if got := bytesOf(one(t, v, "1.3.6.1.2.1.17.2.5.0")); string(got) != want {
			t.Errorf("%s hangs from %x, not %x", d.Name, got, want)
		}
		if at := intOf(one(t, v, "1.3.6.1.2.1.17.2.7.0")); (at == 0) != (d.ID == b.core.ID) {
			t.Errorf("the root port of %s is %d", d.Name, at)
		}
		for p, state := range under(v, "1.3.6.1.2.1.17.2.15.1.3") {
			if intOf(state) == 2 {
				i := intOf(one(t, v, "1.3.6.1.2.1.17.1.4.1.2."+p))
				closed[d.Name] = append(closed[d.Name], textOf(one(t, v, fmt.Sprintf("1.3.6.1.2.1.31.1.1.1.1.%d", i))))
				for mac, on := range under(v, "1.3.6.1.2.1.17.4.3.1.2") {
					if fmt.Sprint(intOf(on)) == p {
						t.Errorf("%s has learnt %s on a port that is closed", d.Name, mac)
					}
				}
			}
		}
	}
	// The way through the aggregate costs less, so the access switch closes its own.
	if len(closed) != 1 || !slices.Equal(closed["sw-floor-2"], []string{"Gi0/2"}) {
		t.Errorf("closed: %v", closed)
	}
	if got := intOf(under(viewOf(t, b.access, ""), "1.3.6.1.4.1.9.9.82.1.12.2.1.3")["10.26"]); got != 4 {
		t.Errorf("the part of the closed port in VLAN 10 is %d", got)
	}
}

// A port to another switch is a trunk at both of its ends, and a VLAN one of them
// does not let through is of neither the port nor what is learnt on it.
func TestAPortToASwitchIsATrunk(t *testing.T) {
	b := ringBench(t)
	b.links[0].Fault = CableCut
	wiring := PlanBench(b.devices(), b.links)
	b.core.Wiring, b.access.Wiring = wiring[b.core.ID], wiring[b.access.ID]
	carries := func(d Device, ifIndex, vlan int) bool {
		v := viewOf(t, d, "")
		if intOf(under(v, "1.3.6.1.4.1.9.9.46.1.6.1.1.14")[fmt.Sprint(ifIndex)]) != 1 {
			t.Errorf("%s port %d is no trunk", d.Name, ifIndex)
		}
		allowed := bytesOf(under(v, "1.3.6.1.4.1.9.9.46.1.6.1.1.4")[fmt.Sprint(ifIndex)])
		return allowed[vlan/8]&(0x80>>(vlan%8)) != 0
	}
	for _, vlan := range []int{1, 10, 20} {
		if !carries(b.access, 25, vlan) || carries(b.core, c9300Uplink(1), vlan) == (vlan == 20) {
			t.Errorf("VLAN %d: access %v, core %v", vlan, carries(b.access, 25, vlan), carries(b.core, c9300Uplink(1), vlan))
		}
	}
	for _, s := range b.core.Wiring.Ports["Te1/1/1"].Behind {
		if s.VLAN == 20 {
			t.Errorf("the core has learnt %s in a VLAN that does not reach it", s.MAC)
		}
	}
	access := viewOf(t, b.access, "")
	if got := intOf(under(access, "1.3.6.1.4.1.9.9.68.1.2.2.1.2")["4"]); got != 10 {
		t.Errorf("port 4 is in VLAN %d", got)
	}
	if v := under(access, "1.3.6.1.4.1.9.9.68.1.2.2.1.2")["25"]; v != nil {
		t.Errorf("a trunk is in VLAN %v", v)
	}
}

// Whatever network is made, each group of switches has one root, and as many
// cables closed as would make a circle.
func TestTheTreesOfANetwork(t *testing.T) {
	for _, devices := range []int{40, 120, 300} {
		n := made(t, NetworkSpec{Name: "Campus", Devices: devices, Sites: 2, Outages: true, Seed: uint64(devices)})
		plan := PlanBench(n.Devices, n.Links)
		roots, switches, ways, closed, bundled := map[string]bool{}, 0, 0, 0, 0
		half, slow, cut := 0, 0, 0
		for _, w := range plan {
			if w.Tree == nil {
				continue
			}
			switches++
			roots[w.Tree.Root.String()] = true
			closed += len(w.Tree.Blocked)
			for name, p := range w.Ports {
				if !p.Peer.Switch {
					continue
				}
				if p.Group == 0 || name == "25" || p.Peer.Port == "25" {
					ways++
				}
				if p.Group != 0 {
					bundled++
				}
			}
		}
		for _, l := range n.Links {
			half, slow, cut = half+btoi(l.Fault == CableHalf), slow+btoi(l.Fault == CableSlow), cut+btoi(l.Fault == CableCut)
		}
		if ways /= 2; len(roots) != 2 || closed != ways-(switches-2) || closed == 0 || bundled == 0 || half+slow+cut == 0 {
			t.Errorf("%d devices: %d roots for %d switches, %d ways, %d closed, %d ports in aggregates, faults %d %d %d",
				devices, len(roots), switches, ways, closed, bundled, half, slow, cut)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
