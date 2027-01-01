package native

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"SnmpLens/pkg/topology"
)

// scattered are blocks of several sizes here and there, a few of them at one place.
func scattered(n int) []*block {
	r := rand.New(rand.NewPCG(4, 72))
	var out []*block
	for i := range n {
		b := &block{ids: []string{fmt.Sprint(i)}, r: 40 + 20*r.Float64(), x: 9000 * r.Float64(), y: 5000 * r.Float64()}
		if i%50 == 1 {
			b.x, b.y = out[i-1].x, out[i-1].y
		}
		if i%90 == 0 {
			b.r = 400
		}
		out = append(out, b)
	}
	return out
}

// Blocks far away push as one, and a block is pushed as it would be by each of
// them.
func TestManyBlocksPushAsEachWould(t *testing.T) {
	blocks := scattered(900)
	f := newFarField(blocks, blockGap)
	f.read()
	if in := slices.Sorted(slices.Values(f.order)); len(in) != len(blocks) || in[0] != 0 || in[len(in)-1] != len(blocks)-1 {
		t.Fatalf("%d blocks in the squares", len(in))
	}
	worst, which := 0.0, 0
	for i, a := range blocks {
		var want topoPoint
		all := 0.0
		for j, b := range blocks {
			if i == j {
				continue
			}
			dx, dy := a.x-b.x, a.y-b.y
			d := math.Hypot(dx, dy)
			if d < 0.01 {
				dx, dy = float64(i-j), math.Copysign(0.5, float64(j-i))
				d = math.Hypot(dx, dy)
			}
			by := pushBetween(d-a.r-b.r, blockGap)
			want.X, want.Y, all = want.X+dx/d*by, want.Y+dy/d*by, all+by
		}
		got := f.push(i)
		if off := math.Hypot(got.X-want.X, got.Y-want.Y) / all; off > worst {
			worst, which = off, i
		}
	}
	if worst > 0.02 {
		t.Errorf("block %d is pushed elsewhere, by %.3f of all that pushes it", which, worst)
	}
}

// Hundreds of devices gathered by nothing, or all in one network where none hangs
// from a single other, are placed with the room each needs, near what they are linked
// to, and the same way every time.
func TestHundredsOfDevicesArePlacedApart(t *testing.T) {
	const across, down = 30, 20
	g := topology.Graph{}
	of := map[string]string{}
	id := func(x, y int) string { return fmt.Sprintf("d:%d.%d", x, y) }
	for y := range down {
		for x := range across {
			g.Nodes, of[id(x, y)] = append(g.Nodes, topology.Node{ID: id(x, y), Kind: "switch"}), "10.0.0.0/16"
			if x > 0 {
				g.Links = append(g.Links, topology.Link{A: id(x, y), B: id(x-1, y)})
			}
			if y > 0 {
				g.Links = append(g.Links, topology.Link{A: id(x, y), B: id(x, y-1)})
			}
		}
	}
	for name, in := range map[string]map[string]string{"gathered by nothing": nil, "one network": of} {
		l := layOutNetworks(g, linkedTo(g), in, shapeOrganic, nil, nil, 1500, 800)
		if len(l.places) != len(g.Nodes) {
			t.Fatalf("%s: %d devices placed", name, len(l.places))
		}
		apart := func(a, b string) float64 {
			p, q := l.places[a], l.places[b]
			return math.Hypot(p.X-q.X, p.Y-q.Y)
		}
		all, linked := 0.0, 0.0
		for i, a := range g.Nodes {
			for _, b := range g.Nodes[i+1:] {
				d := apart(a.ID, b.ID)
				if all += d; d < spotRoom*0.9 {
					t.Fatalf("%s: %s and %s are %.0f apart", name, a.ID, b.ID, d)
				}
			}
		}
		for _, k := range g.Links {
			linked += apart(k.A, k.B)
		}
		all, linked = all/float64(len(g.Nodes)*(len(g.Nodes)-1)/2), linked/float64(len(g.Links))
		if linked > all/4 {
			t.Errorf("%s: two devices linked to each other are %.0f apart, any two %.0f", name, linked, all)
		}
		again := layOutNetworks(g, linkedTo(g), in, shapeOrganic, nil, nil, 1500, 800)
		for _, n := range g.Nodes {
			if l.places[n.ID] != again.places[n.ID] {
				t.Fatalf("%s: %s is at %+v, then at %+v", name, n.ID, l.places[n.ID], again.places[n.ID])
			}
		}
	}
}

// How far a block is from all the others is what going through the links from it
// says, whatever hangs from what.
func TestHowFarEachIsFromAllTheOthers(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 1))
	for round := range 400 {
		n := 1 + r.IntN(30)
		blocks, near := make([]*block, n), make([][]int, n)
		for i := range blocks {
			blocks[i] = &block{ids: make([]string, 1+r.IntN(4))}
		}
		link := func(a, b int) {
			if a != b && !slices.Contains(near[a], b) {
				near[a], near[b] = append(near[a], b), append(near[b], a)
			}
		}
		for i := 1; i < n; i++ {
			if r.IntN(8) > 0 { // or it begins another part
				link(i, r.IntN(i))
			}
		}
		for range r.IntN(5) * r.IntN(3) {
			link(r.IntN(n), r.IntN(n))
		}
		got := farness(blocks, near)
		for from := range n {
			far, reached, want := map[int]int{from: 0}, []int{from}, 0
			for at := 0; at < len(reached); at++ {
				o := reached[at]
				want += far[o] * len(blocks[o].ids)
				for _, k := range near[o] {
					if _, ok := far[k]; !ok {
						far[k], reached = far[o]+1, append(reached, k)
					}
				}
			}
			if got[from] != want {
				t.Fatalf("round %d, %v: %d is %d from the others, want %d", round, near, from, got[from], want)
			}
		}
	}
}

// The two switches every other of a network goes up to have the same links: the forces
// put them on one another.
func TestTwoSwitchesWithTheSameLinksAreToldApart(t *testing.T) {
	for _, n := range []int{8, 24, 60, 150} {
		g, of := topology.Graph{}, map[string]string{}
		for i := range n {
			id := fmt.Sprint("d:", i)
			g.Nodes, of[id] = append(g.Nodes, topology.Node{ID: id, Kind: "switch"}), "10.0.0.0/24"
			if i > 1 {
				g.Links = append(g.Links, topology.Link{A: "d:0", B: id}, topology.Link{A: "d:1", B: id})
			}
		}
		at := layOutNetworks(g, linkedTo(g), of, shapeOrganic, nil, nil, 1500, 800).places
		for i, a := range g.Nodes {
			for _, b := range g.Nodes[i+1:] {
				if d := math.Hypot(at[a.ID].X-at[b.ID].X, at[a.ID].Y-at[b.ID].Y); d < spotRoom*0.9 {
					t.Errorf("of %d, %s and %s are %.0f apart", n, a.ID, b.ID, d)
				}
			}
		}
	}
}
