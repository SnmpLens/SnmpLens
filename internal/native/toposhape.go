package native

import (
	"cmp"
	"math"
	"slices"
)

// The shapes a map can be given, besides the one the forces between its devices
// find. Each places blocks: the networks, or the devices when the networks are
// not shown.
const (
	shapeOrganic = ""
	shapeStar    = "star"
	shapeTree    = "tree"
	shapeRing    = "ring"
)

// mapShapes are in the order they are offered in.
var mapShapes = []string{shapeOrganic, shapeStar, shapeTree, shapeRing}

// branch is a block with those that hang from it: what is linked is read as a
// tree from the block that is nearest to all the others, or the one chosen.
type branch struct {
	i    int
	kids []*branch
}

// trees are what is linked, each from its middle, the largest first. first has,
// for those a person chose to start from, how recently: nil when there is none.
func trees(blocks []*block, ties []map[int]int, first []int) []*branch {
	n := len(blocks)
	near := make([][]int, n)
	for i, t := range ties {
		for j := range t {
			near[i] = append(near[i], j)
		}
		slices.Sort(near[i])
	}
	sums := farness(blocks, near)
	reached := make([]bool, n)
	var out []*branch
	size := map[*branch]int{}
	for i := range n {
		if reached[i] {
			continue
		}
		reached[i] = true
		part := []int{i}
		for at := 0; at < len(part); at++ {
			for _, o := range near[part[at]] {
				if !reached[o] {
					reached[o] = true
					part = append(part, o)
				}
			}
		}
		root, least, last := i, math.MaxInt, 0
		for _, c := range part {
			if first != nil && first[c] > last {
				root, last = c, first[c]
			}
		}
		for _, c := range part {
			if last > 0 {
				break
			}
			if sum := sums[c]; sum < least || sum == least && len(near[c]) > len(near[root]) {
				root, least = c, sum
			}
		}
		made := map[int]*branch{root: {i: root}}
		for next := []int{root}; len(next) > 0; next = next[1:] {
			for _, k := range near[next[0]] {
				if made[k] == nil {
					made[k] = &branch{i: k}
					made[next[0]].kids = append(made[next[0]].kids, made[k])
					next = append(next, k)
				}
			}
		}
		out = append(out, made[root])
		size[made[root]] = len(part)
	}
	slices.SortStableFunc(out, func(a, b *branch) int { return size[b] - size[a] })
	return out
}

// farness is how far each block is from all those it is joined to: the sum of the
// links to go through to each of their devices. near is what each is linked to.
//
// What hangs from one link alone is taken off first, as many times as it takes: such a
// block is one link farther than what it hangs from from everything but what hangs from
// it. Only what is left, the switches with several ways between them, is gone
// through from each.
func farness(blocks []*block, near [][]int) []int {
	n := len(blocks)
	links, up := make([]int, n), make([]int, n)
	// under is how many devices a block stands for, with what was taken off it, and
	// below how far these are from it.
	under, below := make([]int, n), make([]int, n)
	var off []int
	for i := range n {
		links[i], up[i], under[i] = len(near[i]), -1, len(blocks[i].ids)
		if links[i] == 1 {
			off = append(off, i)
		}
	}
	taken := off[:0:0]
	for at := 0; at < len(off); at++ {
		i := off[at]
		if links[i] != 1 {
			continue // the last of its part
		}
		for _, o := range near[i] {
			if up[o] >= 0 {
				continue
			}
			up[i] = o
			under[o], below[o] = under[o]+under[i], below[o]+below[i]+under[i]
			if links[o]--; links[o] == 1 {
				off = append(off, o)
			}
			break
		}
		links[i] = 0
		taken = append(taken, i)
	}
	sums, whole := make([]int, n), make([]int, n)
	far := make([]int, n)
	for i := range far {
		far[i] = -1
	}
	for i := range n {
		if up[i] >= 0 {
			continue
		}
		far[i] = 0
		reached := []int{i}
		for at := 0; at < len(reached); at++ {
			o := reached[at]
			sums[i], whole[i] = sums[i]+far[o]*under[o]+below[o], whole[i]+under[o]
			for _, k := range near[o] {
				if up[k] < 0 && far[k] < 0 {
					far[k] = far[o] + 1
					reached = append(reached, k)
				}
			}
		}
		for _, o := range reached {
			far[o] = -1
		}
	}
	for _, i := range slices.Backward(taken) {
		whole[i] = whole[up[i]]
		sums[i] = sums[up[i]] + whole[i] - 2*under[i]
	}
	return sums
}

// shapeBlocks places the blocks in a shape, on a drawing w by h or one of its
// proportions. gap is the room between two of them.
func shapeBlocks(shape string, blocks []*block, ties []map[int]int, first []int, w, h, gap float64) {
	if len(blocks) < 2 {
		return
	}
	roots := trees(blocks, ties, first)
	switch shape {
	case shapeTree:
		// As many columns of leaves under each as make the whole the largest.
		best, most := 1, 0.0
		for cols := 1; cols <= 12; cols++ {
			placeTrees(blocks, roots, cols, w/h, gap)
			x0, y0, x1, y1 := bounds(blocks)
			if k := min(w/(x1-x0), h/(y1-y0)); k > most*1.001 {
				best, most = cols, k
			}
		}
		placeTrees(blocks, roots, best, w/h, gap)
	case shapeStar:
		var parts []mapPart
		for _, r := range roots {
			at, radius := star(r, blocks, gap)
			parts = append(parts, mapPart{at, topoPoint{-radius, -radius}, topoPoint{radius, radius}})
		}
		pack(blocks, parts, w/h, gap)
		widen(blocks, w/h, 1.4)
	case shapeRing:
		best, most := 1, 0.0
		for cols := 1; cols <= 12; cols++ {
			placeRings(blocks, roots, cols, w/h, gap)
			x0, y0, x1, y1 := bounds(blocks)
			if k := min(w/(x1-x0), h/(y1-y0)); k > most*1.001 {
				best, most = cols, k
			}
		}
		placeRings(blocks, roots, best, w/h, gap)
		widen(blocks, w/h, 1.4)
	}
}

// widen spreads the blocks sideways to the drawing's proportions, no more than
// so many times.
func widen(blocks []*block, aspect, most float64) {
	x0, y0, x1, y1 := bounds(blocks)
	if k := min(aspect*(y1-y0)/(x1-x0), most); k > 1 {
		for _, b := range blocks {
			b.x *= k
		}
	}
}

// mapPart is some blocks placed among themselves, and the corners of what they
// cover.
type mapPart struct {
	at       map[int]topoPoint
	min, max topoPoint
}

// pack puts parts beside each other in rows, on a drawing aspect times as wide
// as high.
func pack(blocks []*block, parts []mapPart, aspect, gap float64) {
	area, widest := 0.0, 0.0
	for _, p := range parts {
		w, h := p.max.X-p.min.X+gap, p.max.Y-p.min.Y+gap
		area, widest = area+w*h, max(widest, w)
	}
	slices.SortStableFunc(parts, func(a, b mapPart) int { return cmp.Compare(b.max.Y-b.min.Y, a.max.Y-a.min.Y) })
	row := max(widest, math.Sqrt(area*aspect))
	x, y, high := 0.0, 0.0, 0.0
	for _, p := range parts {
		w, h := p.max.X-p.min.X+gap, p.max.Y-p.min.Y+gap
		if x > 0 && x+w > row {
			x, y, high = 0, y+high, 0
		}
		for i, q := range p.at {
			blocks[i].x, blocks[i].y = x+q.X-p.min.X, y+q.Y-p.min.Y
		}
		x, high = x+w, max(high, h)
	}
}

// placeTrees draws each tree from the top down, those that nothing hangs from
// in cols columns under what they hang from.
func placeTrees(blocks []*block, roots []*branch, cols int, aspect, gap float64) {
	var parts []mapPart
	for _, r := range roots {
		parts = append(parts, tree(r, blocks, cols, gap))
	}
	pack(blocks, parts, aspect, gap)
}

// placeRings draws each tree around what it hangs from: what hangs from that on a
// circle, and so on outwards.
func placeRings(blocks []*block, roots []*branch, cols int, aspect, gap float64) {
	var parts []mapPart
	for _, r := range roots {
		p := tree(r, blocks, cols, gap)
		// The tree is rolled up: across it is around, down it is outwards, far
		// enough for what is nearest to have its room.
		around, first := p.max.X-p.min.X+gap, math.Inf(1)
		for i, q := range p.at {
			if i != r.i {
				first = min(first, q.Y)
			}
		}
		out := max(0, around/(2*math.Pi)-first)
		rolled := mapPart{at: map[int]topoPoint{r.i: {}}}
		reach := blocks[r.i].r
		for i, q := range p.at {
			if i == r.i {
				continue
			}
			s, c := math.Sincos((q.X-p.min.X)/around*2*math.Pi - math.Pi/2)
			rolled.at[i] = topoPoint{(q.Y + out) * c, (q.Y + out) * s}
			reach = max(reach, q.Y+out+blocks[i].r)
		}
		rolled.min, rolled.max = topoPoint{-reach, -reach}, topoPoint{reach, reach}
		parts = append(parts, rolled)
	}
	pack(blocks, parts, aspect, gap)
}

func tree(b *branch, blocks []*block, cols int, gap float64) mapPart {
	r := blocks[b.i].r
	out := mapPart{map[int]topoPoint{b.i: {}}, topoPoint{-r, -r}, topoPoint{r, r}}
	var under []mapPart
	var leaves []*branch
	for _, k := range b.kids {
		if len(k.kids) == 0 {
			leaves = append(leaves, k)
			continue
		}
		p := tree(k, blocks, cols, gap)
		// Its head is at the top of it, whatever its size.
		under = append(under, p)
	}
	if len(leaves) > 0 {
		cell := 0.0
		for _, k := range leaves {
			cell = max(cell, 2*blocks[k.i].r+gap)
		}
		n := min(cols, len(leaves))
		grid := mapPart{at: map[int]topoPoint{}, max: topoPoint{float64(n)*cell - gap, float64((len(leaves)+n-1)/n)*cell - gap}}
		for j, k := range leaves {
			in := min(n, len(leaves)-j/n*n)
			grid.at[k.i] = topoPoint{(float64(j%n)+float64(n-in)/2+0.5)*cell - gap/2, (float64(j/n)+0.5)*cell - gap/2}
		}
		if len(leaves) > n && gap > 20 {
			// Room beside a column of networks for the links of those below.
			grid.min.X, grid.max.X = grid.min.X-gap, grid.max.X+gap
		}
		under = slices.Insert(under, len(under)/2, grid)
	}
	if len(under) == 0 {
		return out
	}
	whole := -gap
	for _, p := range under {
		whole += p.max.X - p.min.X + gap
	}
	x, top := -whole/2, r+1.6*gap
	for _, p := range under {
		for i, q := range p.at {
			out.at[i] = topoPoint{x + q.X - p.min.X, top + q.Y - p.min.Y}
		}
		x += p.max.X - p.min.X + gap
		out.max.Y = max(out.max.Y, top+p.max.Y-p.min.Y)
	}
	out.min.X, out.max.X = min(-r, -whole/2), max(r, whole/2)
	return out
}

// star places a block in the middle of those that hang from it, each of them in
// the middle of its own, and says how far the whole reaches from its middle. The
// head is on the side the rest of the map is on: at the left of it.
func star(b *branch, blocks []*block, gap float64) (map[int]topoPoint, float64) {
	r := blocks[b.i].r
	at := map[int]topoPoint{b.i: {}}
	if len(b.kids) == 0 {
		return at, r
	}
	var leaves, heads []*branch
	for _, k := range b.kids {
		if len(k.kids) == 0 {
			leaves = append(leaves, k)
		} else {
			heads = append(heads, k)
		}
	}
	reach := r
	const open = math.Pi / 9 // left open for the link that comes in
	// The leaves close around it, in rings.
	for len(leaves) > 0 {
		size := 0.0
		for _, k := range leaves {
			size = max(size, blocks[k.i].r)
		}
		ring := reach + gap + size
		each := 2 * math.Asin(min((size+gap/2)/ring, 1))
		n := max(min(int((2*math.Pi-open)/each), len(leaves)), 1)
		step := (2*math.Pi - open) / float64(n)
		for j, k := range leaves[:n] {
			s, c := math.Sincos((float64(j) - float64(n-1)/2) * step)
			at[k.i] = topoPoint{ring * c, ring * s}
		}
		leaves, reach = leaves[n:], ring+size
	}
	if len(heads) > 0 {
		subs, need, large := make([]map[int]topoPoint, len(heads)), make([]float64, len(heads)), 0.0
		for j, k := range heads {
			var size float64
			subs[j], size = star(k, blocks, gap)
			need[j], large = size+gap/2, max(large, size)
		}
		ring := ringOf(need, reach+gap+large, 2*math.Pi-open)
		used := 0.0
		for _, s := range need {
			used += 2 * math.Asin(min(s/ring, 1))
		}
		spare := (2*math.Pi - open - used) / float64(len(heads))
		angle := -math.Pi + open/2
		for j := range heads {
			half := math.Asin(min(need[j]/ring, 1)) + spare/2
			angle += half
			s, c := math.Sincos(angle)
			for i, q := range subs[j] {
				// Turned, so that its head faces this one.
				at[i] = topoPoint{ring*c + q.X*c - q.Y*s, ring*s + q.X*s + q.Y*c}
			}
			angle += half
		}
	}
	// From the middle of what it covers.
	low, high := topoPoint{math.Inf(1), math.Inf(1)}, topoPoint{math.Inf(-1), math.Inf(-1)}
	for i, q := range at {
		d := blocks[i].r
		low, high = topoPoint{min(low.X, q.X-d), min(low.Y, q.Y-d)}, topoPoint{max(high.X, q.X+d), max(high.Y, q.Y+d)}
	}
	mid, far := topoPoint{(low.X + high.X) / 2, (low.Y + high.Y) / 2}, 0.0
	for i, q := range at {
		at[i] = topoPoint{q.X - mid.X, q.Y - mid.Y}
		far = max(far, math.Hypot(at[i].X, at[i].Y)+blocks[i].r)
	}
	return at, far
}

// ringOf is how far from the middle circles of these radii are to be for all of
// them to fit side by side in an angle, and no nearer than least.
func ringOf(radii []float64, least, angle float64) float64 {
	low := least
	for _, r := range radii {
		low = max(low, r)
	}
	fits := func(d float64) bool {
		sum := 0.0
		for _, r := range radii {
			sum += 2 * math.Asin(min(r/d, 1))
		}
		return sum <= angle
	}
	if fits(low) {
		return low
	}
	high := low * 2
	for !fits(high) {
		high *= 2
	}
	for range 40 {
		if mid := (low + high) / 2; fits(mid) {
			high = mid
		} else {
			low = mid
		}
	}
	return high
}
