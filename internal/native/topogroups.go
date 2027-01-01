package native

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"SnmpLens/pkg/topology"
)

// The devices of a map gathered by network: each network laid out by itself,
// round, then the networks by the links between them, none over another.

const (
	// areaPad is how far a network's outline runs from its devices, and
	// areaDrop how much lower than them, for the names under them.
	areaPad, areaDrop = 48.0, 8.0
	// blockPad is the room of a network past its farthest device, blockGap
	// between two of them, where the name of one is.
	blockPad, blockGap = areaPad + areaDrop, 46.0
)

// block is what is placed as one: a network's devices, or a device in none.
type block struct {
	ids []string
	// at is where each device is from the middle, and r how far the block
	// reaches around it.
	at   []topoPoint
	r    float64
	x, y float64
	// stacked is a rack: its devices are where they are in it.
	stacked bool
}

// crowded is how many devices are too many for layOut, which has nowhere to put
// them but against the edges of the drawing.
const crowded = 60

// layOutNetworks places a whole map by network, in a shape. of has the network of
// each device that is in one. The drawing is made k times as wide and as high as w
// and h when they do not have the room.
//
// start has the nodes a person had it start from, the last chosen having the
// highest number, and racked how far from the top of its rack each device is.
func layOutNetworks(g topology.Graph, linked map[string][]string, of map[string]string, shape string, start, racked map[string]int, w, h float64) mapLaid {
	var blocks []*block
	var alone []string
	in, byNet := map[string]int{}, map[string]int{}
	for _, n := range g.Nodes {
		net := of[n.ID]
		i, ok := byNet[net]
		switch {
		case net == "" && len(linked[n.ID]) == 0:
			alone = append(alone, n.ID)
			continue
		case net == "" || !ok:
			i = len(blocks)
			blocks = append(blocks, &block{})
			if net != "" {
				byNet[net] = i
			}
		}
		blocks[i].ids = append(blocks[i].ids, n.ID)
		in[n.ID] = i
	}
	ties := make([]map[int]int, len(blocks))
	for i := range ties {
		ties[i] = map[int]int{}
	}
	for _, l := range g.Links {
		a, okA := in[l.A]
		b, okB := in[l.B]
		if okA && okB && a != b && !l.Over {
			ties[a][b]++
			ties[b][a]++
		}
	}
	for _, b := range blocks {
		if racked[b.ids[0]] > 0 {
			slices.SortStableFunc(b.ids, func(a, b string) int { return racked[a] - racked[b] })
			b.stack()
			continue
		}
		b.arrange(g, linked, of[b.ids[0]] != "")
	}
	for _, n := range g.Nodes {
		if isFold(n.ID) {
			blocks[in[n.ID]].r = foldRadius(n.Many) + 14
		}
	}
	first := make([]int, len(blocks))
	for id, n := range start {
		if i, ok := in[id]; ok {
			first[i] = max(first[i], n)
		}
	}
	gap := blockGap
	if len(byNet) == 0 {
		gap = 14 // devices, which have their room around them already
	}
	if shape == shapeOrganic {
		placeBlocks(blocks, ties, first, w/h, gap)
	} else {
		shapeBlocks(shape, blocks, ties, first, w, h, gap)
	}
	turnBlocks(blocks, linked, in)
	if swapInBlocks(blocks, linked, in) {
		turnBlocks(blocks, linked, in)
	}

	// What is linked to nothing and in no network is in rows under the rest.
	minX, minY, maxX, maxY := bounds(blocks)
	row := max(1, int((max(maxX-minX, w-2*spotMargin))/rowStep))
	rows := (len(alone) + row - 1) / row
	minY -= 0.03 * (maxY - minY) // for the names, which are over their networks
	k := max(1, (maxX-minX)/w, (maxY-minY+float64(rows)*rowHeight)/h)
	w, h = w*k, h*k
	dx, dy := w/2-(minX+maxX)/2, (h-float64(rows)*rowHeight)/2-(minY+maxY)/2
	out := make(map[string]mapSpot, len(g.Nodes))
	for _, b := range blocks {
		for i, id := range b.ids {
			out[id] = mapSpot{X: b.x + b.at[i].X + dx, Y: b.y + b.at[i].Y + dy, Alone: len(linked[id]) == 0}
		}
	}
	top := maxY + dy
	for i, id := range alone {
		n := min(row, len(alone)-i/row*row)
		out[id] = mapSpot{X: w/2 + (float64(i%row)-float64(n-1)/2)*rowStep, Y: top + (float64(i/row)+0.5)*rowHeight, Alone: true}
	}
	laid := mapLaid{places: out, k: k}
	roots := map[int]bool{}
	for _, r := range trees(blocks, ties, first) {
		roots[r.i] = true
		if len(r.kids) == 0 {
			continue // alone, it starts nothing
		}
		id := blocks[r.i].ids[0]
		if key := of[id]; key != "" {
			id = key
		} else if isFold(id) {
			id = id[len(foldID("")):]
		}
		laid.from = append(laid.from, id)
	}
	laid.from = laid.from[:min(len(laid.from), maxStarts)]
	for id, n := range start {
		if i, ok := in[id]; ok && (!roots[i] || first[i] != n) {
			laid.lost = append(laid.lost, id)
		}
	}
	return laid
}

// mapLaid is a map laid out: the places, how many times larger the drawing is
// than what it was to be on, the devices and the groups it starts from, and those
// it was to start from and does not, as another chosen since is linked to them.
type mapLaid struct {
	places     map[string]mapSpot
	k          float64
	from, lost []string
}

// arrange places a block's devices around its middle: those linked to each
// other by the forces between them, the others around, as close as their names
// allow.
func (b *block) arrange(g topology.Graph, linked map[string][]string, network bool) {
	n := len(b.ids)
	b.at = make([]topoPoint, n)
	if n == 1 {
		if b.r = spotRoom * 0.45; network {
			b.r = blockPad
		}
		return
	}
	inside := make(map[string]int, n)
	for i, id := range b.ids {
		inside[id] = i
	}
	sub := topology.Graph{}
	for _, l := range g.Links {
		_, okA := inside[l.A]
		_, okB := inside[l.B]
		if okA && okB && l.A != l.B && !l.Over {
			sub.Links = append(sub.Links, l)
		}
	}
	tied := map[int]bool{}
	for _, l := range sub.Links {
		tied[inside[l.A]], tied[inside[l.B]] = true, true
	}
	var rest []int
	for i, id := range b.ids {
		if tied[i] {
			sub.Nodes = append(sub.Nodes, topology.Node{ID: id})
		} else {
			rest = append(rest, i)
		}
	}
	place := spots{taken: map[[2]int][]mapSpot{}}
	at := fans(sub, len(sub.Nodes) > manyBlocks)
	if m := len(sub.Nodes); at == nil && m > 0 {
		side := math.Sqrt(mapRoom(m)) + 2*spotMargin
		at = make(map[string]topoPoint, m)
		for id, q := range topoLayout(sub, side, side) {
			at[id] = topoPoint{q.X - side/2, q.Y - side/2}
		}
		// The forces leave two devices as close as their links pull them:
		// apart enough to read both names, the whole is made wider.
		near := math.Inf(1)
		for i, p := range sub.Nodes {
			for _, q := range sub.Nodes[i+1:] {
				near = min(near, math.Hypot(at[p.ID].X-at[q.ID].X, at[p.ID].Y-at[q.ID].Y))
			}
		}
		if k := max(spotRoom*0.95/max(near, 1), 1); k <= 2.5 {
			for id, q := range at {
				at[id] = topoPoint{q.X * k, q.Y * k}
			}
		} else {
			// Two with the same links, as the two switches a floor goes up to, were
			// all but on each other.
			at = fans(sub, true)
		}
	}
	for _, n := range sub.Nodes {
		q := at[n.ID]
		b.at[inside[n.ID]] = q
		place.take(mapSpot{X: q.X, Y: q.Y})
	}
	if len(rest) > 0 {
		for _, p := range lattice(n + 6*len(sub.Nodes)) {
			if len(rest) == 0 {
				break
			}
			if s := (mapSpot{X: p.X, Y: p.Y}); place.clear(s) >= spotRoom*0.95 {
				b.at[rest[0]], rest = p, rest[1:]
				place.take(s)
			}
		}
	}
	// Its middle is the middle of what it covers.
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range b.at {
		minX, minY, maxX, maxY = min(minX, p.X), min(minY, p.Y), max(maxX, p.X), max(maxY, p.Y)
	}
	for i := range b.at {
		b.at[i].X -= (minX + maxX) / 2
		b.at[i].Y -= (minY + maxY) / 2
		b.r = max(b.r, math.Hypot(b.at[i].X, b.at[i].Y))
	}
	b.r += blockPad
}

// fanned is how many devices linked to each other are too many for the forces
// between them, which leave most against the edges of what they are given.
const fanned = 20

// fans places many devices linked to each other: what hangs from one alone is
// around it, and these are placed by the links between them. Unless it is to do so
// anyhow, it has nothing to say of a few, nor when hardly any hangs from another.
func fans(g topology.Graph, anyhow bool) map[string]topoPoint {
	if !anyhow && len(g.Nodes) <= fanned {
		return nil
	}
	near := make(map[string]map[string]bool, len(g.Nodes))
	for _, l := range g.Links {
		for _, e := range [][2]string{{l.A, l.B}, {l.B, l.A}} {
			if near[e[0]] == nil {
				near[e[0]] = map[string]bool{}
			}
			near[e[0]][e[1]] = true
		}
	}
	from := map[string]string{}
	for _, n := range g.Nodes {
		for o := range near[n.ID] {
			if len(near[n.ID]) == 1 && len(near[o]) > 1 {
				from[n.ID] = o
			}
		}
	}
	if !anyhow && 2*len(from) < len(g.Nodes) {
		return nil
	}
	var blocks []*block
	in := map[string]int{}
	for _, n := range g.Nodes {
		if from[n.ID] == "" {
			in[n.ID] = len(blocks)
			blocks = append(blocks, &block{ids: []string{n.ID}})
		}
	}
	for _, n := range g.Nodes {
		if hub := from[n.ID]; hub != "" {
			b := blocks[in[hub]]
			b.ids = append(b.ids, n.ID)
		}
	}
	for _, b := range blocks {
		b.fan()
	}
	ties := make([]map[int]int, len(blocks))
	for i := range ties {
		ties[i] = map[int]int{}
	}
	for _, l := range g.Links {
		a, okA := in[l.A]
		b, okB := in[l.B]
		if okA && okB && a != b {
			ties[a][b]++
			ties[b][a]++
		}
	}
	placeBlocks(blocks, ties, nil, 1, spotRoom*0.2)
	out := make(map[string]topoPoint, len(g.Nodes))
	for _, b := range blocks {
		for i, id := range b.ids {
			out[id] = topoPoint{b.x + b.at[i].X, b.y + b.at[i].Y}
		}
	}
	return out
}

// fan places a block's devices around its first, in as many rings as keep it
// small, each device before the gap between two of the ring inside.
func (b *block) fan() {
	b.at, b.r = make([]topoPoint, len(b.ids)), spotRoom*0.45
	n := len(b.ids) - 1
	if n == 0 {
		return
	}
	rings := max(1, int(math.Round(math.Sqrt(float64(n)/9))))
	places := (n + rings - 1) / rings * rings
	first := spotRoom
	if places/rings > 6 {
		first = spotRoom / (2 * math.Sin(math.Pi*float64(rings)/float64(places)))
	}
	for i := range n {
		at, r := 2*math.Pi*float64(i)/float64(places)-math.Pi/2, first+float64(i%rings)*spotRoom*0.96
		b.at[i+1] = topoPoint{r * math.Cos(at), r * math.Sin(at)}
	}
	b.r += first + float64(rings-1)*spotRoom*0.96
}

// lattice is at least n places a device's room apart from each other, the
// closest to the middle first.
func lattice(n int) []topoPoint {
	reach := int(math.Sqrt(float64(n))) + 2
	var out []topoPoint
	for row := -reach; row <= reach; row++ {
		for col := -reach; col <= reach; col++ {
			x := float64(col) * spotRoom
			if row%2 != 0 {
				x += spotRoom / 2
			}
			out = append(out, topoPoint{x, float64(row) * spotRoom * math.Sqrt(3) / 2})
		}
	}
	slices.SortStableFunc(out, func(a, b topoPoint) int {
		return cmp.Or(cmp.Compare(math.Round(a.X*a.X+a.Y*a.Y), math.Round(b.X*b.X+b.Y*b.Y)), cmp.Compare(a.Y, b.Y), cmp.Compare(a.X, b.X))
	})
	return out
}

// starRoom is how many times as wide as all its blocks side by side a map may be when
// the forces between them begin.
const starRoom = 6

// placeBlocks places the blocks by the links between them, on a drawing aspect
// times as wide as high: from a star, where no link crosses another that need
// not, pulled together by their links and pushed apart where they would touch.
func placeBlocks(blocks []*block, ties []map[int]int, first []int, aspect, blockGap float64) {
	n := len(blocks)
	if n < 2 {
		return
	}
	weight := func(i int) int {
		w := 0
		for _, c := range ties[i] {
			w += c
		}
		return w
	}
	hub, most := blocks[0], 1.0
	for i, b := range blocks {
		if w := float64(weight(i)); w > most {
			hub, most = b, w
		}
	}
	// How much each is held in the middle: as much as the rest hangs from it, or
	// the one that was chosen and no other.
	middle := func(i int) float64 { return float64(weight(i)) / most }
	if last := slices.Max(append([]int{0}, first...)); last > 0 {
		hub = blocks[slices.Index(first, last)]
		middle = func(i int) float64 { return float64(min(first[i], 1)) }
	}
	area := 0.0
	for _, b := range blocks {
		area += (2*b.r + blockGap) * (2*b.r + blockGap)
	}
	spread := math.Sqrt(area / float64(n))
	wide := math.Sqrt(aspect)
	shapeBlocks(shapeStar, blocks, ties, first, aspect, 1, blockGap)
	// About its middle, and no larger than the blocks in it need: the star has
	// more room between its branches than they do, and where many are one behind the
	// other, each twice as far as the one before, hundreds of times more.
	minX, minY, maxX, maxY := bounds(blocks)
	k := min(1, starRoom*math.Sqrt(area)/math.Hypot(maxX-minX, maxY-minY))
	for _, b := range blocks {
		b.x, b.y = (b.x-(minX+maxX)/2)*k, (b.y-(minY+maxY)/2)*k
	}

	steps := 400
	if n > 100 {
		steps = max(60, 400*100*100/(n*n))
	}
	move := make([]topoPoint, n)
	var far *farField
	var pulls []pull
	if n > manyBlocks {
		far, pulls = newFarField(blocks, blockGap), pullsOf(ties)
	}
	for step := range steps {
		clear(move)
		heat := spread * 0.25 * (1 - float64(step)/float64(steps))
		if far != nil {
			far.read()
			for i := range n {
				move[i] = far.push(i)
			}
			for _, l := range pulls {
				a, b := blocks[l.a], blocks[l.b]
				dx, dy := a.x-b.x, a.y-b.y
				d := max(math.Hypot(dx, dy), 0.01)
				if gap := d - a.r - b.r; gap > blockGap {
					by := pullBetween(gap, blockGap, l.links) / d
					move[l.a].X, move[l.a].Y = move[l.a].X-dx*by, move[l.a].Y-dy*by
					move[l.b].X, move[l.b].Y = move[l.b].X+dx*by, move[l.b].Y+dy*by
				}
			}
		}
		for i := range n {
			if far != nil {
				break
			}
			for j := i + 1; j < n; j++ {
				a, b := blocks[i], blocks[j]
				dx, dy := a.x-b.x, a.y-b.y
				d := math.Hypot(dx, dy)
				if d < 0.01 {
					dx, dy, d = float64(i-j), 0.5, math.Hypot(float64(i-j), 0.5)
				}
				gap := d - a.r - b.r
				push := pushBetween(gap, blockGap)
				if c := ties[i][j]; c > 0 && gap > blockGap {
					push -= pullBetween(gap, blockGap, c)
				}
				move[i].X += dx / d * push
				move[i].Y += dy / d * push
				move[j].X -= dx / d * push
				move[j].Y -= dy / d * push
			}
		}
		for i, b := range blocks {
			// Towards the middle, more so along the drawing's short side, and
			// for the one the others hang from.
			pull := 0.03 * (1 + 6*math.Pow(middle(i), 3))
			m := topoPoint{move[i].X - b.x*pull/wide, move[i].Y - b.y*pull*wide}
			if d := math.Hypot(m.X, m.Y); d > heat {
				m.X, m.Y = m.X/d*heat, m.Y/d*heat
			}
			b.x += m.X
			b.y += m.Y
		}
	}
	parted(blocks, 300, blockGap)

	// The forces make it round: brought to the drawing's shape, as far as the
	// blocks have room beside each other.
	for range 40 {
		minX, minY, maxX, maxY := bounds(blocks)
		if (maxX-minX)/(maxY-minY) > aspect*0.95 {
			break
		}
		was, mid := make([]topoPoint, n), topoPoint{hub.x, hub.y}
		for i, b := range blocks {
			was[i] = topoPoint{b.x, b.y}
			b.x, b.y = (b.x-mid.X)*1.01, (b.y-mid.Y)*0.95
		}
		if parted(blocks, 60, blockGap); !fits(blocks, aspect, maxY-minY) {
			for i, b := range blocks {
				b.x, b.y = was[i].X, was[i].Y
			}
			break
		}
	}
	parted(blocks, 300, blockGap)
}

// fits says whether the blocks take less height than they did, and no more of
// the drawing.
func fits(blocks []*block, aspect, height float64) bool {
	minX, minY, maxX, maxY := bounds(blocks)
	return maxY-minY < height && (maxX-minX)/aspect <= height
}

// parted pushes apart the blocks that are over each other.
func parted(blocks []*block, rounds int, blockGap float64) {
	if len(blocks) > manyBlocks {
		partedMany(blocks, rounds, blockGap)
		return
	}
	for range rounds {
		apart := true
		for i, a := range blocks {
			for _, b := range blocks[i+1:] {
				if partTwo(a, b, blockGap) {
					apart = false
				}
			}
		}
		if apart {
			return
		}
	}
}

// swapInBlocks exchanges the places of devices linked to the same ones of their
// block, when what they are linked to outside is nearer that way: the switch of
// a floor on the side its floor is.
func swapInBlocks(blocks []*block, linked map[string][]string, in map[string]int) bool {
	index := map[string]int{}
	for _, b := range blocks {
		for i, id := range b.ids {
			index[id] = i
		}
	}
	any := false
	for at, b := range blocks {
		if b.stacked {
			continue
		}
		alike := map[string][]int{}
		out := make([][]topoPoint, len(b.ids))
		for i, id := range b.ids {
			var with []string
			for _, o := range linked[id] {
				if j, ok := in[o]; ok && j == at {
					with = append(with, o)
				} else if ok {
					q := blocks[j].at[index[o]]
					out[i] = append(out[i], topoPoint{blocks[j].x + q.X - b.x, blocks[j].y + q.Y - b.y})
				}
			}
			slices.Sort(with)
			key := strings.Join(slices.Compact(with), " ")
			alike[key] = append(alike[key], i)
		}
		cost := func(i int, p topoPoint) float64 {
			sum := 0.0
			for _, q := range out[i] {
				sum += math.Hypot(p.X-q.X, p.Y-q.Y)
			}
			return sum
		}
		for _, set := range alike {
			for range 4 {
				better := false
				for x, i := range set {
					for _, j := range set[x+1:] {
						p, q := b.at[i], b.at[j]
						if cost(i, q)+cost(j, p) < cost(i, p)+cost(j, q)-1 {
							b.at[i], b.at[j] = q, p
							better, any = true, true
						}
					}
				}
				if !better {
					break
				}
			}
		}
	}
	return any
}

// turnBlocks turns each block so that its devices face those of the others they
// are linked to.
func turnBlocks(blocks []*block, linked map[string][]string, in map[string]int) {
	index := map[string]int{}
	for _, b := range blocks {
		for i, id := range b.ids {
			index[id] = i
		}
	}
	const turns = 24
	for range 2 {
		for at, b := range blocks {
			if len(b.ids) < 2 || b.stacked {
				continue
			}
			type out struct {
				i  int
				to topoPoint
			}
			var links []out
			for i, id := range b.ids {
				for _, o := range linked[id] {
					if j, ok := in[o]; ok && j != at {
						q := blocks[j].at[index[o]]
						links = append(links, out{i, topoPoint{blocks[j].x + q.X - b.x, blocks[j].y + q.Y - b.y}})
					}
				}
			}
			if len(links) == 0 {
				continue
			}
			turned := func(p topoPoint, t int) topoPoint {
				if t >= turns {
					p.X = -p.X
				}
				s, c := math.Sincos(2 * math.Pi * float64(t%turns) / turns)
				return topoPoint{p.X*c - p.Y*s, p.X*s + p.Y*c}
			}
			best, least := 0, math.Inf(1)
			for t := range 2 * turns {
				sum := 0.0
				for _, l := range links {
					p := turned(b.at[l.i], t)
					sum += math.Hypot(p.X-l.to.X, p.Y-l.to.Y)
				}
				if sum < least-0.5 {
					best, least = t, sum
				}
			}
			for i := range b.at {
				b.at[i] = turned(b.at[i], best)
			}
		}
	}
}

func bounds(blocks []*block) (minX, minY, maxX, maxY float64) {
	if len(blocks) == 0 {
		return 0, 0, 0, 0
	}
	minX, minY, maxX, maxY = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, b := range blocks {
		r := b.r + blockGap/2
		minX, minY, maxX, maxY = min(minX, b.x-r), min(minY, b.y-r), max(maxX, b.x+r), max(maxY, b.y+r)
	}
	return minX, minY, maxX, maxY
}

// outline is the line around some places, as a loop of corners that is
// everywhere pad away from them once it is drawn with round ones.
func outline(places []topoPoint) []topoPoint {
	ps := slices.Clone(places)
	slices.SortFunc(ps, func(a, b topoPoint) int { return cmp.Or(cmp.Compare(a.X, b.X), cmp.Compare(a.Y, b.Y)) })
	ps = slices.Compact(ps)
	if len(ps) < 3 {
		return ps
	}
	half := func(ps []topoPoint) []topoPoint {
		var out []topoPoint
		for _, p := range ps {
			for len(out) > 1 {
				a, b := out[len(out)-2], out[len(out)-1]
				if (b.X-a.X)*(p.Y-a.Y)-(b.Y-a.Y)*(p.X-a.X) > 0 {
					break
				}
				out = out[:len(out)-1]
			}
			out = append(out, p)
		}
		return out[:len(out)-1]
	}
	lower := half(ps)
	slices.Reverse(ps)
	return append(lower, half(ps)...)
}

// rounded is the outline drawn pad away from its corners, round them.
func rounded(corners []topoPoint, pad float64) []topoPoint {
	n := len(corners)
	var out []topoPoint
	arc := func(o topoPoint, from, to float64) {
		for to < from {
			to += 2 * math.Pi
		}
		steps := max(1, int(math.Ceil((to-from)/(math.Pi/16))))
		for i := range steps + 1 {
			s, c := math.Sincos(from + (to-from)*float64(i)/float64(steps))
			out = append(out, topoPoint{o.X + pad*c, o.Y + pad*s})
		}
	}
	if n == 0 {
		return nil
	}
	if n == 1 {
		arc(corners[0], 0, 2*math.Pi)
		return out
	}
	// The side a corner is left by is away from the inside by its normal.
	normal := func(a, b topoPoint) float64 { return math.Atan2(-(b.X - a.X), b.Y-a.Y) }
	for i, p := range corners {
		arc(p, normal(corners[(i+n-1)%n], p), normal(p, corners[(i+1)%n]))
	}
	return out
}

// within says whether a place is in an outline drawn pad away from its corners.
func within(p topoPoint, corners []topoPoint, pad float64) bool {
	n := len(corners)
	inside := n > 2
	for i, a := range corners {
		b := corners[(i+1)%n]
		dx, dy := b.X-a.X, b.Y-a.Y
		if dx*(p.Y-a.Y)-dy*(p.X-a.X) < 0 {
			inside = false
		}
		t := 0.0
		if d := dx*dx + dy*dy; d > 0 {
			t = min(max(((p.X-a.X)*dx+(p.Y-a.Y)*dy)/d, 0), 1)
		}
		if math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy) <= pad {
			return true
		}
	}
	return inside
}
