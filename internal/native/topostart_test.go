package native

import (
	"math"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/pkg/topology"
)

// chainOf is a line of switches, each with some telephones.
func chainOf(names []string, phones int) (g topology.Graph) {
	for i, n := range names {
		g.Nodes = append(g.Nodes, topology.Node{ID: n, Kind: "switch", Managed: true})
		if i > 0 {
			g.Links = append(g.Links, topology.Link{A: names[i-1], B: n})
		}
		for k := range phones {
			id := n + string(rune('0'+k))
			g.Nodes = append(g.Nodes, topology.Node{ID: id, Kind: "phone", Managed: true})
			g.Links = append(g.Links, topology.Link{A: n, B: id})
		}
	}
	return g
}

// Every shape starts from the device chosen: the top of the tree, the middle of
// the star and of the rings. The last chosen of two that are linked is the one, and
// one on another part of the map is a start too.
func TestADrawingStartsFromTheOneChosen(t *testing.T) {
	g := chainOf([]string{"a", "b", "c", "d", "e"}, 3)
	other := chainOf([]string{"x", "y", "z"}, 2)
	g.Nodes, g.Links = append(g.Nodes, other.Nodes...), append(g.Links, other.Links...)
	for _, shape := range mapShapes {
		found := layOutNetworks(g, linkedTo(g), nil, shape, nil, nil, 1300, 700)
		if !slices.Equal(found.from, []string{"c", "y"}) || found.lost != nil {
			t.Errorf("%s: found %v, lost %v", shape, found.from, found.lost)
		}
		l := layOutNetworks(g, linkedTo(g), nil, shape, map[string]int{"a": 2, "d": 1, "z": 3}, nil, 1300, 700)
		if !slices.Equal(l.from, []string{"a", "z"}) || !slices.Equal(l.lost, []string{"d"}) {
			t.Errorf("%s: from %v, lost %v", shape, l.from, l.lost)
		}
		if len(l.places) != len(g.Nodes) {
			t.Fatalf("%s: %d places", shape, len(l.places))
		}
		at := func(id string) topoPoint { return topoPoint{l.places[id].X, l.places[id].Y} }
		switch shape {
		case shapeTree:
			for _, n := range g.Nodes[:20] {
				if n.ID != "a" && at(n.ID).Y <= at("a").Y {
					t.Errorf("tree: %s is no lower than where it starts", n.ID)
				}
			}
		case shapeRing:
			far := func(id string) float64 { return math.Hypot((at(id).X-at("a").X)/1.4, at(id).Y-at("a").Y) }
			for _, two := range [][2]string{{"b", "c"}, {"c", "d"}, {"d", "e"}} {
				if far(two[0]) >= far(two[1]) {
					t.Errorf("rings: %s is no nearer than %s", two[0], two[1])
				}
			}
		}
	}
}

// A device is chosen in its menu, which lays the map out again: it is marked, said
// so where it is described, kept with the map, undone with the drawing, and let go
// of. What is said of the network does not change.
func TestTheMapStartsFromWhatIsChosen(t *testing.T) {
	s, p := openLarge(t)
	const core, sw = "d:10.1.1.1", "d:10.2.1.10"
	s.gather(p, byNothing)
	p.shape.Selected = slices.Index(mapShapes, shapeTree)
	s.fromPanel(p, panelLook, &p.relayout)
	s.frame()
	m := p.shown()
	if !slices.Equal(m.From, []string{core}) {
		t.Fatalf("it starts from %v", m.From)
	}
	up, tree, ranks := p.tree.up[sw], len(p.tree.under(sw)), slices.Clone(p.ties)
	p.choose(chosen{node: core})
	s.frame()
	s.wants("The drawing starts here: it is what is nearest to all the rest.")
	if b := s.u.startBadge(p.byID[core]); len(b) != 1 || b[0].col != s.u.th.C.Muted {
		t.Errorf("the one found is marked %+v", b)
	}

	s.u.openMapMenu(chosen{node: sw})
	s.chooseEntry("Lay out from here")
	s.frame()
	if !slices.Equal(m.From, []string{sw}) || !slices.Equal(m.Starts, []string{sw}) {
		t.Fatalf("from %v, chosen %v", m.From, m.Starts)
	}
	for id, q := range p.pos {
		if id != sw && q.Y <= p.pos[sw].Y {
			t.Fatalf("%s is over where it starts", id)
		}
	}
	if p.tree.up[sw] != up || len(p.tree.under(sw)) != tree || !slices.Equal(p.ties, ranks) {
		t.Errorf("what is behind the switch changed")
	}
	p.choose(chosen{node: sw})
	s.frame()
	s.wants("The drawing starts here, as chosen.")
	if b := s.u.badgesOf(p.byID[sw]); len(b) != 1 || b[0].text != "start" || b[0].col != s.u.th.C.Accent {
		t.Errorf("it is marked %+v", b)
	}
	if svg := s.u.svgOf(s.u.th.C, ""); !strings.Contains(svg, ">start</text>") {
		t.Errorf("not in the SVG")
	}
	if kept := s.kept().Maps[0]; !slices.Equal(kept.Starts, []string{sw}) || !slices.Equal(kept.From, []string{sw}) {
		t.Errorf("kept %v, %v", kept.Starts, kept.From)
	}

	// Another chosen takes its place; undone, it is back.
	p.startAt(core)
	s.frame()
	if !slices.Equal(m.Starts, []string{core}) {
		t.Errorf("chosen %v", m.Starts)
	}
	s.fromPanel(p, panelLook, &p.undo)
	s.frame()
	if !slices.Equal(m.Starts, []string{sw}) || !slices.Equal(m.From, []string{sw}) {
		t.Errorf("undone: %v, %v", m.Starts, m.From)
	}
	p.choose(chosen{node: sw})
	s.frame()
	s.push(&p.startFree)
	s.frame()
	if len(m.Starts) != 0 || !slices.Equal(m.From, []string{core}) {
		t.Errorf("let go of: %v, %v", m.Starts, m.From)
	}
}

// Gathered, the map starts from the group of the device chosen, folded or not, and
// a group is chosen as a device is.
func TestTheMapStartsFromAGroup(t *testing.T) {
	s, p := openLarge(t)
	const dev, net, other = "d:10.2.1.10", "10.2.1.0/24", "10.3.1.0/24"
	p.shape.Selected = slices.Index(mapShapes, shapeTree)
	p.startAt(dev)
	s.frame()
	m := p.shown()
	if !slices.Equal(m.From, []string{net}) {
		t.Fatalf("it starts from %v", m.From)
	}
	for _, id := range []string{dev, net} {
		if is, chosen := p.starts(id); !is || !chosen {
			t.Errorf("%s: %v, %v", id, is, chosen)
		}
	}
	if is, _ := p.starts("d:10.2.1.11"); is {
		t.Errorf("another device of the group is a start")
	}
	p.choose(chosen{net: net})
	s.frame()
	s.wants("The drawing starts here, as chosen.")

	p.choose(chosen{net: other})
	s.press(key.NameF9, 0)
	s.frame()
	s.u.openMapMenu(chosen{net: other})
	s.chooseEntry("Lay out from here")
	s.frame()
	if !slices.Equal(m.From, []string{other}) || !slices.Equal(m.Starts, []string{other}) {
		t.Errorf("from %v, chosen %v", m.From, m.Starts)
	}
	top := p.pos[foldID(other)]
	for id, q := range p.pos {
		if id != foldID(other) && q.Y <= top.Y {
			t.Fatalf("%s is over the bubble it starts from", id)
		}
	}
}

// What a map starts from is bounded when it is read.
func TestStartsAreBounded(t *testing.T) {
	list := []string{"", strings.Repeat("x", maxKey+1)}
	for range maxStarts + 5 {
		list = append(list, "d:1")
	}
	if got := readStarts(append(list, "last")); len(got) != maxStarts || got[maxStarts-1] != "last" {
		t.Errorf("%d read, the last %q", len(got), got[len(got)-1])
	}
}
