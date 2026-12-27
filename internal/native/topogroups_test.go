package native

import (
	"fmt"
	"math"
	"testing"
	"time"

	"SnmpLens/pkg/topology"
)

// aCampus is a core with a network of its own, floors of one switch and some
// phones each, and two devices nobody names.
func aCampus(floors, phones int) (topology.Graph, map[string]string) {
	var g topology.Graph
	of := map[string]string{}
	add := func(id, net string) {
		g.Nodes = append(g.Nodes, topology.Node{ID: id})
		if net != "" {
			of[id] = net
		}
	}
	link := func(a, b string) { g.Links = append(g.Links, topology.Link{A: a, B: b}) }
	add("core", "10.0.0.0/24")
	add("router", "10.0.0.0/24")
	link("core", "router")
	add("cloud", "")
	link("router", "cloud")
	for f := range floors {
		net, sw := fmt.Sprintf("10.0.%d.0/24", f+1), fmt.Sprintf("sw-%d", f)
		add(sw, "10.0.0.0/24")
		link(sw, "core")
		for i := range phones {
			id := fmt.Sprintf("phone-%d-%d", f, i)
			add(id, net)
			link(id, sw)
		}
	}
	add("lost-1", "")
	add("lost-2", "")
	return g, of
}

// In every shape, every network is by itself: no device is in the outline of another, no two
// are on each other, and all are on the drawing.
func TestNetworksAreLaidOutApart(t *testing.T) {
	const w, h = 1300, 700
	for _, shape := range mapShapes {
		for _, size := range [][2]int{{0, 0}, {1, 1}, {2, 3}, {4, 12}, {9, 40}, {40, 10}} {
			g, of := aCampus(size[0], size[1])
			start := time.Now()
			l := layOutNetworks(g, linkedTo(g), of, shape, nil, nil, w, h)
			at, k := l.places, l.k
			took := time.Since(start)
			t.Logf("%s, %d devices: %.2f times the size, %v", shape, len(g.Nodes), k, took)
			if len(at) != len(g.Nodes) || k < 1 || took > 30*time.Second {
				t.Fatalf("%d of %d placed, %v times the size, in %v", len(at), len(g.Nodes), k, took)
			}
			members := map[string][]topoPoint{}
			for id, s := range at {
				if s.X < 20 || s.Y < 20 || s.X > w*k-20 || s.Y > h*k-20 {
					t.Errorf("%s is off the drawing: %+v of %vx%v", id, s, w*k, h*k)
				}
				if net := of[id]; net != "" {
					members[net] = append(members[net], topoPoint{s.X, s.Y})
				}
				for other, o := range at {
					if d := math.Hypot(s.X-o.X, s.Y-o.Y); id < other && d < 60 {
						t.Errorf("%s and %s are %.0f apart", id, other, d)
					}
				}
			}
			for net, places := range members {
				line := outline(places)
				for id, s := range at {
					if in := within(topoPoint{s.X, s.Y}, line, areaPad); in != (of[id] == net) {
						t.Errorf("%v: %s of %q, inside the outline of %s: %v", size, id, of[id], net, in)
					}
				}
			}
		}
	}
}

// Without the networks the devices are placed by the same shapes, none on
// another, and the same map is laid out the same way twice.
func TestDevicesAreLaidOutInEveryShape(t *testing.T) {
	g, _ := aCampus(9, 20)
	for _, shape := range mapShapes {
		l := layOutNetworks(g, linkedTo(g), nil, shape, nil, nil, 1300, 700)
		at, k := l.places, l.k
		again := layOutNetworks(g, linkedTo(g), nil, shape, nil, nil, 1300, 700).places
		if len(at) != len(g.Nodes) || k > 6 {
			t.Errorf("%q: %d of %d placed, on %.1f times the drawing", shape, len(at), len(g.Nodes), k)
		}
		for id, s := range at {
			if s != again[id] {
				t.Fatalf("%q: %s is at %+v, then at %+v", shape, id, s, again[id])
			}
			if s.X < 20 || s.Y < 20 || s.X > 1300*k-20 || s.Y > 700*k-20 {
				t.Errorf("%q: %s is off the drawing: %+v", shape, id, s)
			}
			for other, o := range at {
				if d := math.Hypot(s.X-o.X, s.Y-o.Y); id < other && d < 60 {
					t.Errorf("%q: %s and %s are %.0f apart", shape, id, other, d)
				}
			}
		}
		if shape == shapeTree && at["core"].Y >= at["sw-3"].Y || shape == shapeTree && at["sw-3"].Y >= at["phone-3-1"].Y {
			t.Errorf("a tree that is not from the top down: %+v %+v %+v", at["core"], at["sw-3"], at["phone-3-1"])
		}
	}
}

// The outline goes round the devices, wherever they are, and is drawn as far
// from the outermost as it is said to be.
func TestAnOutlineGoesRoundItsDevices(t *testing.T) {
	for name, places := range map[string][]topoPoint{
		"one":    {{5, 5}},
		"twice":  {{5, 5}, {5, 5}},
		"two":    {{0, 0}, {100, 20}},
		"a line": {{0, 0}, {50, 0}, {100, 0}},
		"square": {{0, 0}, {100, 0}, {100, 100}, {0, 100}, {50, 50}},
	} {
		line := outline(places)
		loop := rounded(line, 30)
		if len(loop) < 8 {
			t.Fatalf("%s: a loop of %d points", name, len(loop))
		}
		for _, q := range loop {
			near := math.Inf(1)
			for i, a := range line {
				b := line[(i+1)%len(line)]
				u, d := 0.0, math.Hypot(b.X-a.X, b.Y-a.Y)
				if d > 0 {
					u = min(max(((q.X-a.X)*(b.X-a.X)+(q.Y-a.Y)*(b.Y-a.Y))/d/d, 0), 1)
				}
				near = min(near, math.Hypot(q.X-a.X-u*(b.X-a.X), q.Y-a.Y-u*(b.Y-a.Y)))
			}
			if math.Abs(near-30) > 0.01 {
				t.Errorf("%s: %+v of the loop is %.2f from the devices", name, q, near)
			}
		}
		for _, p := range places {
			if !within(p, line, 30) || !within(topoPoint{p.X + 20, p.Y - 20}, line, 30) {
				t.Errorf("%s: %+v is not inside", name, p)
			}
		}
		if within(topoPoint{-40, -40}, line, 30) || within(topoPoint{200, 50}, line, 30) {
			t.Errorf("%s: what is outside is inside", name)
		}
	}
}

// A device that is new goes among those of its network, and one of none out of
// all the outlines, on a map somebody arranged.
func TestANewDeviceJoinsItsNetwork(t *testing.T) {
	g, of := aCampus(3, 4)
	l := layOutNetworks(g, linkedTo(g), of, shapeOrganic, nil, nil, 1300, 700)
	at, k := l.places, l.k
	w, h := 1300*k*1.3, 700*k*1.3
	for i := range 6 {
		id := fmt.Sprintf("new-%d", i)
		g.Nodes = append(g.Nodes, topology.Node{ID: id})
		g.Links = append(g.Links, topology.Link{A: id, B: "sw-1"})
		if i < 4 {
			of[id] = "10.0.2.0/24"
		}
	}
	after := placeDevices(g, at, of, w, h)
	var floor []topoPoint
	for id, s := range after {
		if was, ok := at[id]; ok && was != s {
			t.Errorf("%s moved from %+v to %+v", id, was, s)
		}
		if of[id] == "10.0.2.0/24" {
			floor = append(floor, topoPoint{s.X, s.Y})
		}
	}
	line := outline(floor)
	for id, s := range after {
		if in := within(topoPoint{s.X, s.Y}, line, areaPad); in != (of[id] == "10.0.2.0/24") {
			t.Errorf("%s of %q, inside: %v", id, of[id], in)
		}
	}
}
