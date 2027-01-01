package native

import (
	"fmt"
	"math"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

func netOf(devices int, links ...[2]int) topology.Graph {
	var g topology.Graph
	id := func(i int) string { return fmt.Sprintf("d:%d", i) }
	for i := range devices {
		g.Nodes = append(g.Nodes, topology.Node{ID: id(i), Managed: true})
	}
	for _, l := range links {
		g.Links = append(g.Links, topology.Link{A: id(l[0]), B: id(l[1])})
	}
	return g
}

// placed gives the devices their places as a map without networks does.
func placed(g topology.Graph, kept map[string]mapSpot, w, h float64) map[string]mapSpot {
	if unsettled(g, kept) {
		return layOut(g, linkedTo(g), w, h)
	}
	return placeDevices(g, kept, nil, w, h)
}

func TestADeviceKeepsItsPlace(t *testing.T) {
	const w, h = 1200, 700
	first := placed(netOf(4), nil, w, h)
	for id, s := range first {
		if !s.Alone {
			t.Errorf("%s has no link and is settled: %+v", id, s)
		}
	}
	// The links are known: laid out whole, since nobody placed anything.
	drawn := placed(netOf(4, [2]int{0, 1}, [2]int{1, 2}), first, w, h)
	if drawn["d:0"] == first["d:0"] || drawn["d:0"].Alone || !drawn["d:3"].Alone {
		t.Errorf("once linked: %+v, was %+v", drawn, first)
	}
	// One moved by hand; one linked since; two that are new, one behind the
	// other.
	drawn["d:0"] = mapSpot{X: 900, Y: 100}
	after := placed(netOf(6, [2]int{0, 1}, [2]int{1, 2}, [2]int{3, 0}, [2]int{5, 4}, [2]int{4, 0}), drawn, w, h)
	for _, id := range []string{"d:0", "d:1", "d:2"} {
		if after[id] != drawn[id] {
			t.Errorf("%s moved from %+v to %+v", id, drawn[id], after[id])
		}
	}
	far := func(a, b string) float64 {
		return math.Hypot(after[a].X-after[b].X, after[a].Y-after[b].Y)
	}
	if far("d:3", "d:0") > 250 || far("d:4", "d:0") > 250 || far("d:5", "d:4") > 250 {
		t.Errorf("the new ones are far from what they are linked to: %+v", after)
	}
	for a := range after {
		for b := range after {
			if a < b && far(a, b) < 60 {
				t.Errorf("%s and %s are %v apart", a, b, far(a, b))
			}
		}
	}
	// Gone and back: the place it had, which the map keeps.
	if again := placed(netOf(6, [2]int{0, 1}), after, w, h); again["d:5"] != after["d:5"] {
		t.Errorf("a device that lost its links moved: %+v", again["d:5"])
	}
}

func TestALargeMapIsPlacedAtOnce(t *testing.T) {
	var links [][2]int
	for i := 1; i < 300; i++ {
		links = append(links, [2]int{i, i / 8})
	}
	g := netOf(300, links...)
	w, h := mapSize(len(g.Nodes), 1200, 700)
	if math.Abs(w/h-1200.0/700) > 1e-9 || w < 2000 {
		t.Errorf("the drawing is %v x %v", w, h)
	}
	start := time.Now()
	kept := placed(g, nil, w, h)
	t.Log("300 devices laid out in", time.Since(start))
	for i := range 40 {
		delete(kept, fmt.Sprintf("d:%d", 100+i))
	}
	start = time.Now()
	placed(g, kept, w, h)
	t.Log("40 added in", time.Since(start))
}

// Two switches of one name were one node while they were only heard of: once both are
// asked, neither takes the place of the other.
func TestTwoSwitchesOfOneNameHaveAPlaceEach(t *testing.T) {
	s, p := openMap(t)
	a, b := "00:00:00:00:0a:01", "00:00:00:00:0b:01"
	hears := func(chassis string) []topology.Heard {
		return []topology.Heard{{On: "Gi1/0/1", Neighbour: portmap.Neighbour{Chassis: chassis, Name: "switch", Port: "Gi1/0/1", Protocol: "lldp", Kind: "switch"}}}
	}
	s.app.book = &app.TargetBook{List: []app.Target{{Address: "10.0.0.1", Enabled: true}, {Address: "10.0.0.2", Enabled: true}}}
	s.app.seen = []topology.Sighting{
		{Address: "10.0.0.1", Name: "switch", Kind: "switch", Chassis: a, Neighbours: hears(b)},
		{Address: "10.0.0.2", Name: "switch", Kind: "switch", Chassis: b, Neighbours: hears(a)},
	}
	p.shown().Spots["n:switch"] = mapSpot{X: 300, Y: 300}
	s.u.network.bookAt = time.Time{}
	s.settle("the targets", func() bool { return len(p.targets) == 2 })
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && !p.stale && !p.fresh && len(p.graph.Nodes) == 2 })
	s.frame()
	one, two := p.pos["d:10.0.0.1"], p.pos["d:10.0.0.2"]
	if one == nil || two == nil || math.Hypot(one.X-two.X, one.Y-two.Y) < 20 {
		t.Fatalf("they are at %v and %v", one, two)
	}
	if len(p.graph.Links) != 1 || !p.graph.Links[0].Both {
		t.Errorf("between them: %+v", p.graph.Links)
	}
	if got := onesOwn(map[string][]string{"a": {"n:1", "n:switch"}, "b": {"n:2", "n:switch"}, "c": {"n:c", "n:c"}}); len(got["a"]) != 1 || len(got["b"]) != 1 || len(got["c"]) != 2 {
		t.Errorf("what each was called: %v", got)
	}
}
