package native

import (
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

func floorTrees(at time.Time) func(device string) layers.Said {
	return func(device string) layers.Said {
		t := layers.SpanningTree{Root: "00:00:00:00:00:01", Priority: 24577, Changes: 3, Changed: at}
		switch device {
		case "10.0.0.1":
			t.Bridge = t.Root
		case "10.0.0.2":
			t.Bridge, t.Way = "00:00:00:00:00:02", []layers.TreePort{{Name: "Trk1"}, {Name: "25"}, {Name: "27"}}
		case "10.0.0.3":
			t.Bridge, t.Way, t.Closed = "00:00:00:00:00:03", []layers.TreePort{{Name: "Gi0/1"}}, []layers.TreePort{{Name: "Gi0/2"}}
		default:
			t = layers.SpanningTree{}
		}
		return layers.Said{Tree: &t}
	}
}

// The root is named on the map, the links that lead to it are lit, and the one
// that is closed is dashed and says who closes it.
func TestTheSpanningTreeLayer(t *testing.T) {
	s, p := openFloor(t, floorTrees(time.Now().Add(-48*time.Hour)))
	c := s.u.th.C
	ring, l := p.between(t, floorA, floorB, "")
	way, _ := p.between(t, floorCore, floorA, "27")
	served, _ := p.between(t, floorB, floorServer, "")
	s.withLayer(p, layers.Tree)

	if k := p.lookOf(ring, c); k.dash == 0 || k.col != c.Muted || !p.graph.Links[ring].Branch.Closed() {
		t.Errorf("the closed one: %+v", k)
	}
	if k := p.lookOf(way, c); k.dash != 0 || k.col != c.Accent {
		t.Errorf("one that leads to the root: %+v", k)
	}
	if k := p.lookOf(served, c); k.col == c.Accent || k.dash != 0 {
		t.Errorf("what leads to a server: %+v", k)
	}
	s.wants("Root: core", "1 link closed", "closed by sw-b", "root")
	s.panelWants(p, panelLayers, "leads to the root", "1 closed link")
	if n := p.byID[floorCore]; len(s.u.badgesOf(n)) != 1 || len(s.u.badgesOf(p.byID[floorA])) != 0 {
		t.Error("the root alone is said to be")
	}

	s.push(p.layers.rows["stp 00:00:00:00:00:01"])
	s.frame()
	if p.lit == nil || !p.lit.nodes[floorA] || p.lit.nodes[floorServer] || p.linkThere(p.graph.Links[ring]) != 1 {
		t.Errorf("lit: %+v", p.lit)
	}
	s.wants("Tree of core: 3 switches")
	s.push(&p.barClose)

	p.choose(chosen{link: linkKey(*l)})
	s.frame()
	s.wants("closed by sw-b", "Nothing goes through it")
	p.choose(chosen{node: floorB})
	s.frame()
	s.wants("Its root is core, through Gi0/1", "It keeps closed: Gi0/2", "3 changes, the last at")
	p.choose(chosen{node: floorCore})
	s.frame()
	s.wants("It is the root, with priority 24577")

	svg := s.u.svgOf(c, "")
	if !strings.Contains(svg, "closed by sw-b") || !strings.Contains(svg, ">root</text>") {
		t.Error("the file does not say it")
	}
}

// What needs looking at is said of the tree: that it has just changed, then that
// nobody chose its root.
func TestWhatIsSaidOfASpanningTree(t *testing.T) {
	s, p := openFloor(t, floorTrees(time.Now().Add(-5*time.Minute)))
	s.withLayer(p, layers.Tree)
	s.wants("changed at")
	now := time.Now()
	old := &topology.Spanning{Root: "x", At: floorCore, Nodes: []string{floorCore, floorA}, Closed: []int{1, 2}}
	if w, _ := s.u.treeState(old, now); w != "nobody chose the root" {
		t.Error(w)
	}
	old.Chosen = true
	if w, _ := s.u.treeState(old, now); w != "2 links closed" {
		t.Error(w)
	}
	old.At = ""
	if w, _ := s.u.treeState(old, now); w != "the root is not on this map" {
		t.Error(w)
	}
}
