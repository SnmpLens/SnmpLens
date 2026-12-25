package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/layers"
)

func floorVLANs(device string) layers.Said {
	list := func(ids ...int) []layers.VLAN {
		var out []layers.VLAN
		for _, id := range ids {
			out = append(out, layers.VLAN{ID: id, Name: map[int]string{1: "default", 10: "Users", 20: "Printers", 30: "VLAN0030"}[id]})
		}
		return out
	}
	trunk := func(name string, native int, tagged ...int) layers.VLANPort {
		return layers.VLANPort{Name: name, Trunk: true, Untagged: native, Tagged: tagged}
	}
	of := func(l []layers.VLAN, ports ...layers.VLANPort) layers.Said {
		for i := range ports {
			ports[i].Index = i + 1
		}
		return layers.Said{VLANs: &layers.VLANs{List: l, Ports: ports}}
	}
	switch device {
	case "10.0.0.1":
		return of(list(1, 10, 20, 30), trunk("Te1/1/1", 1, 10, 30), trunk("Te1/1/2", 1, 10, 30), trunk("Gi1/0/5", 1, 10), layers.VLANPort{Name: "Gi1/0/1", Untagged: 30})
	case "10.0.0.2":
		return of(list(1, 10, 20, 30), trunk("25", 1, 10, 30), trunk("27", 1, 10, 30), trunk("26", 1, 10, 20))
	case "10.0.0.3":
		return of(list(1, 10, 20), trunk("Gi0/1", 1, 10, 20), trunk("Gi0/2", 10, 20), layers.VLANPort{Name: "Fa0/5", Untagged: 20})
	}
	return of(nil)
}

// A trunk has a strand for each of its VLANs and a port of one VLAN its colour.
// What a switch stops is said first, and the VLAN pressed is lit wherever it is,
// the rest of the map standing back.
func TestTheVLANLayer(t *testing.T) {
	s, p := openFloor(t, floorVLANs)
	c := s.u.th.C
	aggregated, _ := p.between(t, floorCore, floorA, "25")
	stopped, l := p.between(t, floorCore, floorB, "")
	mixed, _ := p.between(t, floorA, floorB, "")
	served, _ := p.between(t, floorB, floorServer, "")
	routed, _ := p.between(t, floorCore, floorRouter, "")
	s.withLayer(p, layers.Vlans)

	if k := p.lookOf(aggregated, c); len(k.strands) != 3 || k.strands[1] != p.vlanColour(10, c) || k.first != k.last || k.first < 6 {
		t.Errorf("a trunk of three: %+v", k)
	}
	if k := p.lookOf(served, c); k.strands != nil || k.col != p.vlanColour(20, c) {
		t.Errorf("a port of VLAN 20: %+v", k)
	}
	if v := p.graph.Links[stopped].VLANs; !slices.Equal(v.Cut, []int{20}) || !p.graph.Links[mixed].VLANs.NativeDiffers {
		t.Errorf("%+v, %+v", v, p.graph.Links[mixed].VLANs)
	}
	s.wants("2 links to check", "VLAN 20 stopped", "native VLAN 1 and 10", "10 Users", "20 Printers", "stopped on 1 link")
	if strings.Contains(s.drawn(), "VLAN0030") || strings.Contains(s.drawn(), "default") {
		t.Error("a name nobody gave is shown")
	}

	// VLAN 20 is where it is: not on the router's port, nor on the aggregate.
	press := func() {
		s.push(p.layers.rows["vlans 20"])
		s.frame()
	}
	press()
	if p.lit == nil || !p.lit.nodes[floorServer] || !p.lit.nodes[floorB] || p.lit.nodes[floorRouter] || p.linkThere(p.graph.Links[aggregated]) == 1 ||
		p.linkThere(p.graph.Links[served]) != 1 || p.linkThere(p.graph.Links[routed]) == 1 {
		t.Fatalf("lit: %+v", p.lit)
	}
	if k := p.lookOf(stopped, c); k.col != c.Warn || k.dash == 0 || p.lookOf(served, c).col != p.vlanColour(20, c) {
		t.Errorf("where it is stopped: %+v", k)
	}
	s.wants("VLAN 20 Printers: 4 devices · stopped on 1 link", "Show all")
	s.push(&p.barClose)
	if p.lit != nil || p.layers.spot != (spotlight{}) {
		t.Errorf("still lit: %+v", p.layers.spot)
	}
	press()
	press()
	if p.lit != nil {
		t.Error("pressed again, it stays lit")
	}

	// Folded into its switch, a server lights it still.
	press()
	p.showView(true, p.shown().Group)
	s.settle("the core", func() bool { return !p.stale })
	if p.lit == nil || !p.lit.nodes[floorB] || p.linkAt[linkKey(p.graph.Links[0])] != 0 {
		t.Errorf("in the infrastructure: %+v", p.lit)
	}
	p.showView(false, p.shown().Group)
	s.settle("all of it", func() bool { return !p.stale })
	press()

	p.choose(chosen{link: linkKey(*l)})
	s.frame()
	s.wants("Trunk, 2 VLANs", "VLAN 20 stopped", "As core says it", "no tag: 1", "tagged: 10", "tagged: 10, 20")
	p.choose(chosen{node: floorServer})
	s.frame()
	s.wants("VLANs", "20 Printers")

	// In Anonymous Mode a VLAN is its number.
	s.u.anon.on = true
	p.choose(chosen{link: linkKey(*l)})
	s.frame()
	if strings.Contains(s.drawn(), "Users") {
		t.Error("its name is shown")
	}
	s.u.anon.on = false

	// In the file a trunk has its strands too.
	svg := s.u.svgOf(c, "")
	if n := strings.Count(svg, "#"+hexOf(p.vlanColour(30, c))); n != 3 {
		t.Errorf("VLAN 30 is drawn %d times", n)
	}

	// Off, what was lit is let go of.
	press()
	s.push(&p.layers.toggle)
	s.frame()
	s.tick(p.layers.on[layers.Vlans])
	s.frame()
	s.frame()
	if p.lit != nil || p.layers.spot != (spotlight{}) || p.graph.Links[served].VLANs != nil || p.vlans != nil {
		t.Errorf("off: %+v", p.layers.spot)
	}
}
