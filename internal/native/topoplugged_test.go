package native

import (
	"fmt"
	"math"
	"net/netip"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/layers"
)

// floorMachines: two machines on sw-a, a printer and one nobody has an address
// for; on sw-b one computer and a small switch with nine; the core has learnt them
// all on its way there, and the router knows their addresses.
func floorMachines(device string) layers.Said {
	station := func(n int) layers.Station {
		return layers.Station{MAC: fmt.Sprintf("00:1b:63:00:00:%02x", n), VLAN: 20}
	}
	own := func(n int) []string { return []string{fmt.Sprintf("00:00:0c:00:00:%02x", n)} }
	printer := layers.Station{MAC: "00:00:48:aa:bb:cc", VLAN: 20}
	var crowd, all []layers.Station
	for n := 10; n < 19; n++ {
		crowd = append(crowd, station(n))
	}
	all = append(append(all, crowd...), printer, station(1), station(2))
	m := &layers.Machines{}
	switch device {
	case "10.0.0.1":
		m = &layers.Machines{Own: own(1), Ports: []layers.MachinePort{
			{Index: 101, Name: "Te1/1/1", Learnt: []layers.Station{printer, station(1)}},
			{Index: 5, Name: "Gi1/0/5", Learnt: append(crowd[:9:9], station(2))}}}
	case "10.0.0.2":
		m = &layers.Machines{Own: own(2), Ports: []layers.MachinePort{
			{Index: 3, Name: "3", Learnt: []layers.Station{printer}}, {Index: 4, Name: "4", Learnt: []layers.Station{station(1)}},
			{Index: 25, Name: "25", Learnt: append(crowd[:9:9], station(2))}}}
	case "10.0.0.3":
		m = &layers.Machines{Own: own(3), Ports: []layers.MachinePort{
			{Index: 7, Name: "Fa0/7", Learnt: []layers.Station{station(2)}}, {Index: 9, Name: "Fa0/9", Learnt: crowd},
			{Index: 49, Name: "Gi0/1", Learnt: []layers.Station{printer, station(1)}}}}
	case "10.0.0.5":
		m = &layers.Machines{Own: own(5), Held: map[netip.Addr]string{netip.MustParseAddr("10.0.0.51"): printer.MAC}}
		for i, s := range all {
			if s != printer && s != station(1) {
				m.Held[netip.AddrFrom4([4]byte{10, 0, 0, byte(100 + i)})] = s.MAC
			}
		}
	default:
		m = nil
	}
	return layers.Said{Machines: m}
}

// How many machines are on a switch is written over it, and they are drawn
// around the one that is chosen, named, found and tried.
func TestTheMachinesLayer(t *testing.T) {
	s, p := openFloor(t, floorMachines)
	s.size.Y = 2200
	c := s.u.th.C
	devices, cables := len(p.graph.Nodes), len(p.graph.Links)
	s.withLayer(p, layers.Plugged)
	if len(p.graph.Nodes) != devices || len(p.graph.Links) != cables || len(p.drawnMachines()) != 0 {
		t.Fatalf("%d devices, %d links", len(p.graph.Nodes), len(p.graph.Links))
	}
	s.wants("12 machines on 2 switches", "type its name, its IP address", "1 port with several machines", "sw-b · Fa0/9", "10 machines", "2 machines")
	badge := func(id string) string {
		var out []string
		for _, b := range s.u.badgesOf(p.byID[id]) {
			out = append(out, b.text)
			if (b.col == c.Warn) != (id == floorB) {
				t.Errorf("%s is written in %v", id, b.col)
			}
		}
		return strings.Join(out, "|")
	}
	if badge(floorA) != "2 machines" || badge(floorB) != "10 machines" || badge(floorCore) != "" || badge(floorRouter) != "" {
		t.Errorf("over them: %s, %s, %s", badge(floorA), badge(floorB), badge(floorCore))
	}
	// What is behind another switch is let go of, and nothing changes by that.
	if core := p.seen["10.0.0.1"].Machines; len(core.Ports[0].Learnt) != 0 || core.Ports[0].Count != 2 || core.Ports[1].Many() != 10 {
		t.Errorf("the core keeps %+v", core.Ports)
	}
	p.stale = true
	s.frame()
	if n := len(p.plugged.found.All); n != 12 {
		t.Errorf("%d machines once drawn again", n)
	}

	s.push(p.layers.rows["plugged "+floorB])
	s.frame()
	if got := p.drawnMachines()[floorB]; len(got) != 10 || p.lit == nil || !p.lit.nodes[floorB] || p.lit.nodes[floorA] {
		t.Fatalf("lit: %d, %+v", len(got), p.lit)
	}
	s.wants("sw-b: 10 machines around it")
	s.panelWants(p, panelLayers, "machine plugged in")
	if svg := s.u.svgOf(c, ""); strings.Count(svg, "· Fa0/9</title>") != 9 {
		t.Error("the file does not have them")
	}
	s.push(&p.barClose)
	s.frame()

	s.settle("the names", func() bool { return !p.plugged.naming && len(p.plugged.names) == 11 })
	p.choose(chosen{node: floorA})
	s.frame()
	s.wants("2 machines on its ports", "printer-hall.example", "10.0.0.51", "00:00:48:aa:bb:cc", "VLAN 20", "Seiko Epson", "00:1b:63:00:00:01", "Apple")
	s.push(&p.plugged.try)
	s.settle("the answers", func() bool { return p.plugged.stop == nil })
	s.frame()
	s.wants("answers · HTTP · JetDirect")
	if calls := strings.Join(s.app.netCalls(), "\n"); !strings.Contains(calls, "try 1") || !strings.Contains(calls, "names of 11") {
		t.Errorf("asked: %s", calls)
	}
	p.choose(chosen{node: floorB})
	s.push(&p.plugged.try)
	s.settle("the answers", func() bool { return p.plugged.stop == nil })
	s.frame()
	s.wants("does not answer")

	// The pointer on one says which it is, and a press there is on its switch.
	head, _ := s.canvas()
	p.choose(chosen{node: floorA})
	s.frame()
	s.frame()
	if len(p.plugged.dots) != 2 {
		t.Fatalf("%d are drawn", len(p.plugged.dots))
	}
	on := head.Add(p.plugged.dots[0].at)
	s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: on})
	s.frame()
	s.frame()
	s.wants("3 · VLAN 20")
	s.click(int(on.X), int(on.Y))
	if p.selected != floorA || len(p.plugged.dots) != 2 {
		t.Errorf("a press on a machine chose %q", p.selected)
	}
	s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(5, 5)})
	s.frame()
	s.frame()
	if p.plugged.over != nil || strings.Contains(s.drawn(), "3 · VLAN 20") {
		t.Error("it is still said")
	}

	// One is found by whatever is known of it, on the switch it is on.
	for text, on := range map[string]string{"printer-hall": floorA, "10.0.0.51": floorA, "0000.48aa": floorA, "00-00-48-AA": floorA, "seiko": floorA,
		"10.0.0.103": floorB, "nothing": ""} {
		p.find.SetText(text)
		if _, found := s.u.lookedFor(); strings.Join(found, ",") != on {
			t.Errorf("%q is found on %v", text, found)
		}
	}
	p.find.SetText("")

	s.u.anon.on = true
	p.choose(chosen{node: floorA})
	s.frame()
	said := s.drawn() + s.u.svgOf(c, "")
	for _, secret := range []string{"printer-hall", "10.0.0.51", "aa:bb:cc", "Seiko", "Apple"} {
		if strings.Contains(said, secret) {
			t.Errorf("%s is shown in Anonymous Mode", secret)
		}
	}
	p.find.SetText("printer-hall")
	if _, found := s.u.lookedFor(); len(found) != 0 {
		t.Error("a name is found in Anonymous Mode")
	}
}

// The machines around a device do not meet, and leave room for its name.
func TestMachinesDoNotMeet(t *testing.T) {
	for _, n := range []int{1, 2, 13, 48, machinesDrawn} {
		var places []topoPoint
		for _, ring := range machinePlaces(n, 16) {
			places = append(places, ring...)
		}
		if len(places) != n {
			t.Fatalf("%d places for %d", len(places), n)
		}
		for i, a := range places {
			if r := math.Hypot(a.X, a.Y); r < 16+machineSize {
				t.Errorf("%d of %d is at %.1f, on the device", i, n, r)
			}
			if a.Y > 16 && math.Abs(a.X) < 12 {
				t.Errorf("%d of %d is over the name, at %.1f, %.1f", i, n, a.X, a.Y)
			}
			for j := range i {
				if d := math.Hypot(a.X-places[j].X, a.Y-places[j].Y); d < 2*machineSize {
					t.Errorf("%d and %d of %d are %.1f apart", i, j, n, d)
				}
			}
		}
	}
}

// Where nothing gives its name to a machine that has none, it is not asked again
// until the person asks for everything.
func TestNamesAreAskedOnce(t *testing.T) {
	s, p := openFloor(t, floorMachines)
	s.withLayer(p, layers.Plugged)
	s.settle("the names", func() bool { return !p.plugged.naming && len(p.plugged.names) == 11 })
	count := func() (n int) {
		for _, c := range s.app.netCalls() {
			if strings.HasPrefix(c, "names of") {
				n++
			}
		}
		return n
	}
	p.stale = true
	s.frame()
	s.frame()
	if count() != 1 {
		t.Errorf("asked %d times", count())
	}
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && p.layers.stop == nil && !p.plugged.naming && count() == 2 })
	if p.plugged.names[netip.MustParseAddr("10.0.0.51")] == "" {
		t.Error("a name that was given is lost")
	}
}

// They are tried from the server, by whoever may have something leave from it.
func TestTheMachinesAreTriedByWhoeverMay(t *testing.T) {
	s, p := openFloor(t, floorMachines)
	s.size.Y = 2200
	s.withLayer(p, layers.Plugged)
	p.choose(chosen{node: floorA})
	s.frame()
	s.offers(offer{"trying them", &p.plugged.try, accounts.Operator})
	s.app.isAt(atServer(accounts.Operator, func(st *app.TeamState) { st.Groups = []string{"plant"} }))
	s.frame()
	if s.shows(&p.plugged.try) {
		t.Error("an operator who does not see every target tries them")
	}
}
