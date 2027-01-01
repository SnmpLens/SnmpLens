package native

import (
	"cmp"
	"math"
	"slices"
)

// Placing many blocks. Each is pushed by all the others, and a thousand devices
// gathered by nothing are a thousand blocks: one by one, the window was held for
// seconds.

// manyBlocks is past how many of them those far away push a block as one, and only
// those beside each other are looked at to part them.
const manyBlocks = 200

// pushBetween is how hard a block is pushed away by another, by the gap between them.
func pushBetween(gap, blockGap float64) float64 {
	if gap < blockGap {
		return (blockGap - gap) / 2
	}
	return blockGap * blockGap / gap * 0.5
}

// pullBetween is how hard a block is pulled by another it has links to.
func pullBetween(gap, blockGap float64, links int) float64 {
	return (gap - blockGap) * 0.12 * (1 + math.Log(float64(links)))
}

const (
	// farLeaf is how many blocks a square holds that is not cut in four, and
	// farSide the side of the smallest: several blocks may be at one place.
	farLeaf, farSide = 8, 1.0
	// farSeen is how wide a square may look from a block, its side over its
	// distance, for what is in it to push as one.
	farSeen = 0.7
)

// farSquare is a square of the drawing with the blocks in it.
type farSquare struct {
	from, to int     // its blocks, in farField.order
	side     float64 // 0 for one that is not cut further
	x, y     float64 // the middle of them
	r        float64 // how far they reach, on average
	kids     [4]int  // 0 for one with nothing in it
}

// farField is a drawing cut in four, and each part again, as far as there are
// blocks in it.
type farField struct {
	blocks  []*block
	gap     float64
	order   []int
	squares []farSquare
	// next and parts are kept from one use to the next, and mean nothing between.
	next  []int
	parts [4][]int
}

func newFarField(blocks []*block, blockGap float64) *farField {
	f := &farField{blocks: blocks, gap: blockGap, order: make([]int, len(blocks))}
	for i := range f.order {
		f.order[i] = i
	}
	return f
}

// read cuts the drawing as the blocks are now.
func (f *farField) read() {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, b := range f.blocks {
		x0, y0, x1, y1 = min(x0, b.x), min(y0, b.y), max(x1, b.x), max(y1, b.y)
	}
	f.squares = f.squares[:0]
	f.cut(0, len(f.order), x0, y0, max(x1-x0, y1-y0))
}

// cut makes the square whose corner is at x and y, and those in it, and says
// which it is.
func (f *farField) cut(from, to int, x, y, side float64) int {
	s := farSquare{from: from, to: to}
	for _, i := range f.order[from:to] {
		b := f.blocks[i]
		s.x, s.y, s.r = s.x+b.x, s.y+b.y, s.r+b.r
	}
	n := float64(to - from)
	s.x, s.y, s.r = s.x/n, s.y/n, s.r/n
	at := len(f.squares)
	f.squares = append(f.squares, s)
	if to-from <= farLeaf || side <= farSide {
		return at
	}
	half := side / 2
	parts := [4][]int{}
	for q := range parts {
		parts[q] = f.parts[q][:0]
	}
	for _, i := range f.order[from:to] {
		b, q := f.blocks[i], 0
		if b.x >= x+half {
			q = 1
		}
		if b.y >= y+half {
			q += 2
		}
		parts[q] = append(parts[q], i)
	}
	var ends [4]int
	end := from
	for q, in := range parts {
		end += copy(f.order[end:], in)
		ends[q], f.parts[q] = end, in
	}
	var kids [4]int
	for q, end := range ends {
		if end > from {
			kids[q] = f.cut(from, end, x+float64(q%2)*half, y+float64(q/2)*half, half)
		}
		from = end
	}
	f.squares[at].side, f.squares[at].kids = side, kids
	return at
}

// push is how a block is pushed by all the others.
func (f *farField) push(i int) (p topoPoint) {
	a := f.blocks[i]
	f.next = append(f.next[:0], 0)
	for len(f.next) > 0 {
		s := &f.squares[f.next[len(f.next)-1]]
		f.next = f.next[:len(f.next)-1]
		if s.side > 0 {
			dx, dy := a.x-s.x, a.y-s.y
			if d := math.Sqrt(dx*dx + dy*dy); d*farSeen > s.side && d-a.r-s.r > f.gap {
				by := float64(s.to-s.from) * pushBetween(d-a.r-s.r, f.gap) / d
				p.X, p.Y = p.X+dx*by, p.Y+dy*by
				continue
			}
			for _, k := range s.kids {
				if k > 0 {
					f.next = append(f.next, k)
				}
			}
			continue
		}
		for _, j := range f.order[s.from:s.to] {
			if i == j {
				continue
			}
			b := f.blocks[j]
			dx, dy := a.x-b.x, a.y-b.y
			d := math.Sqrt(dx*dx + dy*dy)
			if d < 0.01 {
				dx, dy = float64(i-j), math.Copysign(0.5, float64(j-i))
				d = math.Hypot(dx, dy)
			}
			by := pushBetween(d-a.r-b.r, f.gap) / d
			p.X, p.Y = p.X+dx*by, p.Y+dy*by
		}
	}
	return p
}

// pull is two blocks linked to each other, and by how many links.
type pull struct{ a, b, links int }

// pullsOf are the links between blocks, always in the same order: the same map is
// laid out the same way every time.
func pullsOf(ties []map[int]int) []pull {
	var out []pull
	for a, t := range ties {
		for b, links := range t {
			if a < b && links > 0 {
				out = append(out, pull{a, b, links})
			}
		}
	}
	slices.SortFunc(out, func(p, q pull) int { return cmp.Or(p.a-q.a, p.b-q.b) })
	return out
}

// partedMany is parted for many blocks: from left to right, each is compared with
// those that begin before it ends. What a move brings over another is seen in the next
// round, and a round that moves nothing has seen them all.
func partedMany(blocks []*block, rounds int, blockGap float64) {
	order, left := make([]int, len(blocks)), make([]float64, len(blocks))
	for i := range order {
		order[i] = i
	}
	for range rounds {
		for i, b := range blocks {
			left[i] = b.x - b.r
		}
		slices.SortFunc(order, func(i, j int) int { return cmp.Or(cmp.Compare(left[i], left[j]), i-j) })
		apart := true
		for at, i := range order {
			a := blocks[i]
			for _, j := range order[at+1:] {
				if left[j] > a.x+a.r+blockGap {
					break
				}
				if partTwo(a, blocks[j], blockGap) {
					apart = false
				}
			}
		}
		if apart {
			return
		}
	}
}

// partTwo pushes two blocks apart when one is over the other, and says whether it
// was.
func partTwo(a, b *block, blockGap float64) bool {
	dx, dy := a.x-b.x, a.y-b.y
	room := a.r + b.r + blockGap
	if dx > room || dx < -room || dy > room || dy < -room {
		return false
	}
	d := max(math.Hypot(dx, dy), 0.01)
	over := room - d
	if over <= 0.5 {
		return false
	}
	a.x, a.y = a.x+dx/d*over/2, a.y+dy/d*over/2
	b.x, b.y = b.x-dx/d*over/2, b.y-dy/d*over/2
	return true
}
