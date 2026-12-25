package native

import (
	"image/color"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

// The floor: a core switch, two access switches that are cabled to it and to each
// other, a server on the second and the router. The first has two cables to the
// core.
const floorCore, floorA, floorB, floorServer, floorRouter = "d:10.0.0.1", "d:10.0.0.2", "d:10.0.0.3", "d:10.0.0.4", "d:10.0.0.5"

var floorCables = [][4]string{
	{"10.0.0.1", "Te1/1/1", "10.0.0.2", "25"}, {"10.0.0.1", "Te1/1/2", "10.0.0.2", "27"},
	{"10.0.0.1", "Gi1/0/5", "10.0.0.3", "Gi0/1"}, {"10.0.0.2", "26", "10.0.0.3", "Gi0/2"},
	{"10.0.0.3", "Fa0/5", "10.0.0.4", "eth0"}, {"10.0.0.1", "Gi1/0/1", "10.0.0.5", "Gi0/0/1"},
}

// openFloor is the map of it, said being what each device answers of a layer.
func openFloor(t *testing.T, said func(device string) layers.Said) (*shell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	s.size.X = 1900
	var book []app.Target
	var seen []topology.Sighting
	of := map[string]int{}
	for _, d := range [][3]string{{"10.0.0.1", "core", "switch"}, {"10.0.0.2", "sw-a", "switch"}, {"10.0.0.3", "sw-b", "switch"},
		{"10.0.0.4", "srv", "host"}, {"10.0.0.5", "rtr", "router"}} {
		of[d[0]] = len(seen)
		book = append(book, app.Target{Address: d[0], Label: d[1], Enabled: true})
		seen = append(seen, topology.Sighting{Address: d[0], Name: d[1], Kind: d[2], Addresses: []string{d[0]}, Networks: []string{d[0] + "/24"}})
	}
	hears := func(at, on, name, port string) {
		g := &seen[of[at]]
		g.Neighbours = append(g.Neighbours, topology.Heard{On: on, Neighbour: portmap.Neighbour{Name: seen[of[name]].Name, Port: port, Protocol: "lldp", Kind: seen[of[name]].Kind}})
	}
	for _, c := range floorCables {
		hears(c[0], c[1], c[2], c[3])
		hears(c[2], c[3], c[0], c[1])
	}
	s.app.book = &app.TargetBook{List: book}
	s.app.seen = seen
	s.app.layered = func(device string) app.LayerReading { return app.LayerReading{At: time.Now(), Said: said(device)} }
	s.u.network.bookAt = time.Time{}
	s.settle("the targets", func() bool { return len(p.targets) == len(seen) })
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) == len(floorCables) && !p.stale })
	s.fromPanel(p, panelLook, &p.relayout)
	s.frame()
	return s, p
}

// between is a link of the map by what it is plugged into.
func (p *topoPage) between(t *testing.T, a, b, port string) (int, *topology.Link) {
	t.Helper()
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		if (l.A == a && l.B == b || l.A == b && l.B == a) && (port == "" || l.APort == port || l.BPort == port) {
			return i, l
		}
	}
	t.Fatalf("nothing joins %s and %s by %s", a, b, port)
	return 0, nil
}

func floorPorts(device string) layers.Said {
	of := func(ports ...layers.Port) layers.Said {
		for i := range ports {
			ports[i].Index = i + 1
		}
		return layers.Said{Ports: &layers.Ports{Ports: ports}}
	}
	fibre := func(name string, whole string) layers.Port {
		return layers.Port{Name: name, Mbps: 10_000, Medium: layers.Fibre, Module: "SFP-10G-SR", Duplex: layers.Full, Into: 99, IntoAs: whole}
	}
	copper := func(name string, mbps int, d layers.Duplex) layers.Port {
		return layers.Port{Name: name, Mbps: mbps, Medium: layers.Copper, Type: "1000BASE-T", Duplex: d}
	}
	switch device {
	case "10.0.0.1":
		return of(fibre("Te1/1/1", "Po1"), fibre("Te1/1/2", "Po1"), copper("Gi1/0/5", 100, layers.Full), copper("Gi1/0/1", 1000, layers.Full))
	case "10.0.0.2":
		return of(fibre("25", "Trk1"), fibre("27", "Trk1"), copper("26", 1000, layers.Full))
	case "10.0.0.3":
		return of(copper("Gi0/1", 100, layers.Full), copper("Gi0/2", 1000, layers.Full), copper("Fa0/5", 100, layers.Half))
	case "10.0.0.4":
		return of(layers.Port{Name: "eth0", Mbps: 100, Duplex: layers.Full})
	}
	return of()
}

// Off, a link is as wide as what is behind it and no device is asked for its
// ports. On, it is as wide as it is fast, of the colour of what it is made of, and
// what is wrong is listed first.
func TestTheCablingLayer(t *testing.T) {
	s, p := openFloor(t, floorPorts)
	for range 3 {
		s.frame()
	}
	if slices.ContainsFunc(s.app.netCalls(), func(c string) bool { return strings.HasPrefix(c, "layers") }) {
		t.Fatalf("read before it was asked for: %q", s.app.netCalls())
	}
	c := s.u.th.C
	aggregated, _ := p.between(t, floorCore, floorA, "25")
	slow, _ := p.between(t, floorCore, floorB, "")
	served, _ := p.between(t, floorB, floorServer, "")
	routed, _ := p.between(t, floorCore, floorRouter, "")
	before := p.lookOf(routed, c)
	s.withLayer(p, layers.Links)

	look := func(i int) lineLook { return p.lookOf(i, c) }
	if k := look(aggregated); k.first != speedWidth(10_000) || k.first != k.last || k.col != mediumColour(layers.Fibre, c) || k.core.A == 0 {
		t.Errorf("fibre at 10 Gbit/s: %+v", k)
	}
	if k := look(routed); k.first != speedWidth(1000) || k.col != mediumColour(layers.Copper, c) || k.core.A != 0 || k.col == before.col {
		t.Errorf("copper at 1 Gbit/s: %+v", k)
	}
	if look(slow).col != c.Warn || look(served).col != c.Warn {
		t.Errorf("what is wrong: %+v and %+v", look(slow), look(served))
	}
	if len(p.rings) != 1 || len(p.rings[0]) != 2 {
		t.Errorf("the aggregates: %v", p.rings)
	}
	// Two links side by side leave room for each other.
	if a, b := p.lanes[p.rings[0][0]], p.lanes[p.rings[0][1]]; laneApart*max(a-b, b-a) < speedWidth(10_000) {
		t.Errorf("%v and %v from the middle", a, b)
	}
	s.wants("2 links to check", "duplex mismatch", "slower than its ports", "core Gi1/0/5 — sw-b Gi0/1", "10 Gbit/s · fibre", "1 Gbit/s · copper")
	if drawn := s.drawn(); strings.Index(drawn, "sw-b Fa0/5 — srv eth0") > strings.Index(drawn, "core Gi1/0/5 — sw-b Gi0/1") {
		t.Error("the worst is not the first")
	}

	// A link is described by both of its ends, one pressed in the list too.
	l := p.graph.Links[aggregated]
	p.choose(chosen{link: linkKey(l)})
	s.frame()
	s.wants("2 links as one, 20 Gbit/s · fibre", "As core says it", "As sw-a says it", "SFP-10G-SR", "in Po1", "in Trk1", "full duplex")
	p.openBoard(boardLayers)
	s.frame()
	s.push(p.layers.rows["link "+linkKey(p.graph.Links[served])])
	s.frame()
	if p.link != linkKey(p.graph.Links[served]) {
		t.Errorf("chosen: %q", p.link)
	}
	s.wants("duplex mismatch", "half duplex", "As srv says it")

	// The drawing in a file is the one of the window.
	svg := s.u.svgOf(c, "")
	if n := strings.Count(svg, "10 Gbit/s"); n != 2 || !strings.Contains(svg, "stroke=\"#"+hexOf(mediumColour(layers.Fibre, c))+"\"") {
		t.Errorf("%d links at 10 Gbit/s in the file", n)
	}

	// Off, the map is as it was.
	p.openPanel(panelLayers)
	s.frame()
	s.tick(p.layers.on[layers.Links])
	s.frame()
	s.frame()
	if !reflect.DeepEqual(p.lookOf(routed, c), before) || len(p.rings) != 0 || p.graph.Links[aggregated].Cable != nil {
		t.Errorf("off: %+v, %v", p.lookOf(routed, c), p.rings)
	}
}

func hexOf(c color.NRGBA) string {
	const digits = "0123456789abcdef"
	var b strings.Builder
	for _, v := range []uint8{c.R, c.G, c.B} {
		b.WriteByte(digits[v>>4])
		b.WriteByte(digits[v&15])
	}
	return b.String()
}
