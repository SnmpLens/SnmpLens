package topology

import (
	"maps"
	"slices"

	"SnmpLens/pkg/layers"
)

// Branch is what a link is of the spanning tree.
type Branch struct {
	// ToRoot is the end that reaches the root through it, "" for one that is of no
	// tree: a second way, or what leads to a machine.
	ToRoot string
	// ClosedAtA and ClosedAtB say which end carries nothing, and VLANs for which
	// of them when it carries others.
	ClosedAtA, ClosedAtB bool
	VLANs                layers.IDSet
	// Apart says that the two ends are switches that do not have the same root:
	// no tree goes through, and none protects from a loop made there.
	Apart bool
}

// Closed says that nothing goes through the link.
func (b *Branch) Closed() bool { return b != nil && (b.ClosedAtA || b.ClosedAtB) && len(b.VLANs) == 0 }

// AddTree says which links of a map are of the spanning tree. said is what each
// node says of it.
func AddTree(g *Graph, said map[string]*layers.SpanningTree) {
	closed, way := map[string]*endsAt[layers.TreePort]{}, map[string]*endsAt[layers.TreePort]{}
	called := func(p *layers.TreePort) (int, string) { return p.Index, p.Name }
	for id, s := range said {
		if s.Root == "" {
			continue
		}
		closed[id] = endsOf(s.Closed, called)
		way[id] = endsOf(s.Way, called)
	}
	for i := range g.Links {
		l := &g.Links[i]
		if !l.Wired() || l.Lost || closed[l.A] == nil && closed[l.B] == nil {
			continue
		}
		b := &Branch{}
		if p := closed[l.A].port(l.AIndex, l.APort); p != nil {
			b.ClosedAtA, b.VLANs = true, p.VLANs
		}
		if p := closed[l.B].port(l.BIndex, l.BPort); p != nil {
			b.ClosedAtB, b.VLANs = true, p.VLANs
		}
		if closed[l.A] != nil && closed[l.B] != nil {
			b.Apart = said[l.A].Root != said[l.B].Root
			switch {
			case b.Apart:
			case way[l.A].port(l.AIndex, l.APort) != nil:
				b.ToRoot = l.A
			case way[l.B].port(l.BIndex, l.BPort) != nil:
				b.ToRoot = l.B
			}
		}
		l.Branch = b
	}
}

// Spanning is a spanning tree of a map.
type Spanning struct {
	// Root is its root's address and At the node that is, "" for one that is not
	// on the map.
	Root, At string
	Priority int
	// Chosen says that somebody made it the root: it has another priority than
	// the one all switches come with.
	Chosen bool
	// Nodes are the switches that take it for theirs, and Changed the one that saw
	// it change last, "" when none did.
	Nodes   []string
	Changed string
	// Closed are the places in the graph of the links that are closed.
	Closed []int
}

// defaultPriority is what a switch has when nobody chose. The twelve bits under
// it are the VLAN's number, where there is a tree for each.
const defaultPriority = 32768

// TreesOf are the spanning trees of a map AddTree has been over, the largest
// first.
func TreesOf(g *Graph, said map[string]*layers.SpanningTree) []Spanning {
	all, at := map[string]*Spanning{}, map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(said)) {
		s := said[id]
		if s.Root == "" {
			continue
		}
		if at[s.Bridge] == "" && s.Bridge != "" {
			at[s.Bridge] = id
		}
		t := all[s.Root]
		if t == nil {
			t = &Spanning{Root: s.Root, Priority: s.Priority, Chosen: s.Priority&^0xfff != defaultPriority}
			all[s.Root] = t
		}
		t.Nodes = append(t.Nodes, id)
		if !s.Changed.IsZero() && (t.Changed == "" || s.Changed.After(said[t.Changed].Changed)) {
			t.Changed = id
		}
	}
	for i := range g.Links {
		l := &g.Links[i]
		if b := l.Branch; b != nil && (b.ClosedAtA || b.ClosedAtB) {
			end := l.A
			if !b.ClosedAtA {
				end = l.B
			}
			if t := all[said[end].Root]; t != nil {
				t.Closed = append(t.Closed, i)
			}
		}
	}
	out := make([]Spanning, 0, len(all))
	for _, root := range slices.Sorted(maps.Keys(all)) {
		all[root].At = at[root]
		out = append(out, *all[root])
	}
	slices.SortStableFunc(out, func(a, b Spanning) int { return len(b.Nodes) - len(a.Nodes) })
	return out
}
