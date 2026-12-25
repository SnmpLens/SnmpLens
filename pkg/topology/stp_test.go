package topology

import (
	"reflect"
	"testing"
	"time"

	"SnmpLens/pkg/layers"
)

// Three switches in a ring, a fourth of another tree, and a router. The ring has
// one link closed, by the end that closes it.
func TestTheSpanningTreeOfAMap(t *testing.T) {
	way := func(name string) []layers.TreePort { return []layers.TreePort{{Name: name}} }
	at := func(hour int) time.Time { return time.Date(2026, 12, 25, hour, 0, 0, 0, time.UTC) }
	g := Graph{Links: []Link{
		{A: "core", B: "s1", APort: "1", BPort: "up"}, {A: "s2", B: "core", APort: "up", BPort: "2"}, {A: "s1", B: "s2", APort: "x", BPort: "x"},
		{A: "s2", B: "s1", APort: "y", BPort: "y"}, {A: "core", B: "other", APort: "9", BPort: "1"}, {A: "core", B: "router", APort: "8"},
		{A: "router", B: "pc"}, {A: "s1", B: "s2", APort: "x", BPort: "x", Tunnel: &Tunnel{}},
	}}
	said := map[string]*layers.SpanningTree{
		"core":   {Bridge: "c", Root: "c", Priority: 24577, Changed: at(9)},
		"s1":     {Bridge: "1", Root: "c", Priority: 24577, Way: way("up"), Changed: at(12)},
		"s2":     {Bridge: "2", Root: "c", Priority: 24577, Way: way("up"), Changed: at(10), Closed: []layers.TreePort{{Name: "x"}, {Name: "y", VLANs: layers.IDSet{10}}}},
		"other":  {Bridge: "o", Root: "far", Priority: 32769, Way: way("7")},
		"router": {},
	}
	AddTree(&g, said)
	want := []*Branch{{ToRoot: "s1"}, {ToRoot: "s2"}, {ClosedAtB: true}, {ClosedAtA: true, VLANs: layers.IDSet{10}}, {Apart: true}, {}, nil, nil}
	for i, w := range want {
		if got := g.Links[i].Branch; !reflect.DeepEqual(got, w) {
			t.Errorf("%s to %s: %+v, want %+v", g.Links[i].A, g.Links[i].B, got, w)
		}
	}
	if !g.Links[2].Branch.Closed() || g.Links[3].Branch.Closed() || g.Links[6].Branch.Closed() {
		t.Error("what carries nothing")
	}
	trees := TreesOf(&g, said)
	if len(trees) != 2 || !reflect.DeepEqual(trees[0], Spanning{Root: "c", At: "core", Priority: 24577, Chosen: true, Nodes: []string{"core", "s1", "s2"}, Changed: "s1", Closed: []int{2, 3}}) {
		t.Errorf("%+v", trees)
	}
	if o := trees[1]; o.At != "" || o.Root != "far" || o.Chosen || len(o.Nodes) != 1 {
		t.Errorf("the other: %+v", o)
	}
}
