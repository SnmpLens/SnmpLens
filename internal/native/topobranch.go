package native

import (
	"image/color"
	"math"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// A map is read as a tree is: the trunk from the twigs. A link is as wide as
// what hangs behind it, narrows towards the end, and takes the colour of the
// network it goes to.

// linkRank is a link's place in the map.
type linkRank struct {
	// behind is how many devices are reached through it, itself the last.
	behind int
	// down says that they are on the side of B.
	down bool
	// tunnel is a VPN tunnel and session a routing one, as wide whatever is behind
	// them.
	tunnel, session bool
}

// ranksOf are the ranks of the links, and the tree they are read from, seen from
// the device that is nearest to all the others.
func ranksOf(g *topology.Graph) ([]linkRank, mapTree) {
	at := make(map[string]int, len(g.Nodes))
	blocks, ties := make([]*block, len(g.Nodes)), make([]map[int]int, len(g.Nodes))
	for i, n := range g.Nodes {
		at[n.ID], blocks[i], ties[i] = i, &block{ids: []string{n.ID}}, map[int]int{}
	}
	for _, l := range g.Links {
		a, okA := at[l.A]
		b, okB := at[l.B]
		if okA && okB && a != b && !l.Over {
			ties[a][b]++
			ties[b][a]++
		}
	}
	behind, depth := make([]int, len(blocks)), make([]int, len(blocks))
	tree := mapTree{behind: map[string]int{}, up: map[string]string{}, kids: map[string][]string{}}
	var count func(b *branch, d int) int
	count = func(b *branch, d int) int {
		n := 1
		for _, k := range b.kids {
			n += count(k, d+1)
			id, kid := g.Nodes[b.i].ID, g.Nodes[k.i].ID
			tree.up[kid], tree.kids[id] = id, append(tree.kids[id], kid)
		}
		behind[b.i], depth[b.i], tree.behind[g.Nodes[b.i].ID] = n, d, n
		return n
	}
	for _, t := range trees(blocks, ties, nil) {
		count(t, 0)
	}
	out := make([]linkRank, len(g.Links))
	for i, l := range g.Links {
		a, okA := at[l.A]
		b, okB := at[l.B]
		if !okA || !okB {
			continue
		}
		// A second way to the same place has the rank of the lesser of its ends.
		down := depth[b] > depth[a] || depth[b] == depth[a] && behind[b] <= behind[a]
		if out[i] = (linkRank{behind: behind[a]}); down {
			out[i] = linkRank{behind: behind[b], down: true}
		}
		out[i].tunnel, out[i].session = l.Tunnel != nil, l.Session != nil
	}
	return out, tree
}

// rankWidth is how wide the link to so many devices is, on the drawing.
func rankWidth(behind int) float64 {
	return 1.4 + min(math.Log2(float64(max(behind, 1)))*0.6, 4.2)
}

// A link is wider than that where it leaves, and narrower where it arrives.
const branchFrom, branchTo = 1.2, 0.7

// thick is what widths are multiplied by to be drawn: a map seen from far keeps
// telling its trunk from its twigs, where its lines would all be a pixel wide.
func (p *topoPage) thick(unit float32) float32 { return max(unit, 0.55*p.dp) }

// tinted is a plain link's colour in the group it goes to: what says that it
// is lost, or that part of it is, stays as it is.
func (p *topoPage) tinted(col color.NRGBA, net string, c kit.Colours) color.NRGBA {
	if col != c.Muted || net == "" || !p.shown().gathered() || p.groupAt[net] == nil {
		return col
	}
	return kit.Mix(p.hueOf(net, c), c.Muted, 0.6)
}

// farNet is the group a link goes to.
func (p *topoPage) farNet(i int) string {
	l := p.graph.Links[i]
	if i < len(p.ranks) && !p.ranks[i].down {
		return p.groupOf[l.A]
	}
	return p.groupOf[l.B]
}

// widthsOf are how wide a link is at its two ends.
func (p *topoPage) widthsOf(i int) (a, b float64) {
	if p.graph != nil && p.planned() {
		n := p.shown().Plan
		k := planLook(n.cable(p.graph.Links[i].Key), kit.Colours{})
		return k.first, k.last
	}
	if i >= len(p.ranks) {
		return 2, 2
	}
	if p.ranks[i].session {
		return arcWide, arcWide
	}
	if p.ranks[i].tunnel {
		return tubeWide, tubeWide
	}
	if p.bySpeed {
		w := speedWidth(0)
		if b := p.graph.Links[i].Cable; b != nil {
			w = speedWidth(b.Mbps)
		}
		return w, w
	}
	w := rankWidth(p.ranks[i].behind)
	if p.ranks[i].down {
		return w * branchFrom, w * branchTo
	}
	return w * branchTo, w * branchFrom
}

// softened is an outline without its corners: the mean of itself turned a
// little to one side and to the other, which is as round as what is in it lets
// it be. It is nowhere farther from the outline than softest.
func softened(corners []topoPoint) []topoPoint {
	const around, softest = 48, 12.0
	if len(corners) < 2 {
		return corners
	}
	mid := topoPoint{}
	for _, q := range corners {
		mid.X, mid.Y = mid.X+q.X/float64(len(corners)), mid.Y+q.Y/float64(len(corners))
	}
	// The corner that is the farthest in a direction.
	farthest := func(angle float64) topoPoint {
		s, c := math.Sincos(angle)
		best, far := topoPoint{}, math.Inf(-1)
		for _, q := range corners {
			q = topoPoint{q.X - mid.X, q.Y - mid.Y}
			if d := q.X*c + q.Y*s; d > far {
				best, far = q, d
			}
		}
		return best
	}
	const each = 5 // on each side
	turned := func(turn float64) ([]topoPoint, float64) {
		out, off := make([]topoPoint, around), 0.0
		for i := range out {
			angle := 2 * math.Pi * float64(i) / around
			var sum topoPoint
			whole := 0.0
			for k := -each; k <= each; k++ {
				by := turn * 2 * float64(k) / each
				weight := math.Exp(-2 * float64(k*k) / (each * each))
				q := farthest(angle - by)
				s, c := math.Sincos(by)
				sum.X, sum.Y = sum.X+weight*(q.X*c-q.Y*s), sum.Y+weight*(q.X*s+q.Y*c)
				whole += weight
			}
			sum.X, sum.Y = sum.X/whole, sum.Y/whole
			s, c := math.Sincos(angle)
			q := farthest(angle)
			off = max(off, math.Abs((sum.X-q.X)*c+(sum.Y-q.Y)*s))
			out[i] = topoPoint{mid.X + sum.X, mid.Y + sum.Y}
		}
		return out, off
	}
	turn := 24 * math.Pi / 180
	out, off := turned(turn)
	for range 3 {
		if off <= softest {
			break
		}
		turn *= softest / off * 0.95
		out, off = turned(turn)
	}
	return outline(out) // each of its places once
}

// softHull is an outline that was softened, kept for as long as its devices are
// where they are from each other: a network that is moved keeps its shape.
type softHull struct{ of, soft []topoPoint }

func (p *topoPage) soften(prefix string, corners []topoPoint) []topoPoint {
	if len(corners) < 2 {
		return corners
	}
	from := corners[0]
	kept, ok := p.softs[prefix]
	same := ok && len(kept.of) == len(corners)
	for i := 0; same && i < len(corners); i++ {
		same = math.Abs(corners[i].X-from.X-kept.of[i].X)+math.Abs(corners[i].Y-from.Y-kept.of[i].Y) < 0.01
	}
	if !same {
		kept = softHull{of: make([]topoPoint, len(corners))}
		for i, q := range corners {
			kept.of[i] = topoPoint{q.X - from.X, q.Y - from.Y}
		}
		kept.soft = softened(kept.of)
		if p.softs == nil || len(p.softs) > maxNetworks {
			p.softs = map[string]softHull{}
		}
		p.softs[prefix] = kept
	}
	out := make([]topoPoint, len(kept.soft))
	for i, q := range kept.soft {
		out[i] = topoPoint{q.X + from.X, q.Y + from.Y}
	}
	return out
}
