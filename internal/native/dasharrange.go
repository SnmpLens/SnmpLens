package native

import (
	"cmp"
	"image"
	"math"
	"slices"

	"SnmpLens/pkg/preset"
)

// Where the widgets of a dashboard go while it is arranged: which cell the
// pointer is over, and what makes room for the one being moved. Pure, but for
// the pixels the rows came to.

// minCells is the narrowest a widget is made: two columns of the twelve.
const minCells = 2

// grid is a board as it was laid out, in pixels.
type grid struct {
	cells []cell
	rowH  []int
	tops  []int
	colW  float64
	gap   int
	// spare is how high a row nothing is in yet would be.
	spare int
}

func (g grid) left(x int) int { return int(math.Round(float64(x) * (g.colW + float64(g.gap)))) }

func (g grid) widthOf(w int) int { return int(math.Round(g.colW*float64(w))) + (w-1)*g.gap }

// top is where row y starts, those past the last as high as an empty one.
func (g grid) top(y int) int {
	n := len(g.tops) - 1
	if n < 0 {
		return y * (g.spare + g.gap)
	}
	if y <= n {
		return g.tops[y]
	}
	return g.tops[n] + (y-n)*(g.spare+g.gap)
}

// rect is where a cell is drawn.
func (g grid) rect(c cell) image.Rectangle {
	x, y := g.left(c.x), g.top(c.y)
	return image.Rect(x, y, x+g.widthOf(c.w), g.top(c.y+c.h)-g.gap)
}

// height is the board's.
func (g grid) height() int { return max(0, g.top(len(g.rowH))-g.gap) }

// at is which card is under a point, -1 for none.
func (g grid) at(p image.Point) int {
	return slices.IndexFunc(g.cells, func(c cell) bool { return p.In(g.rect(c)) })
}

// movedTo is the cell a card of size c goes to when its corner is at p: the
// nearest column, and the row whose top is nearest.
func (g grid) movedTo(c cell, p image.Point) cell {
	c.x = min(max(0, int(math.Round(float64(p.X)/(g.colW+float64(g.gap))))), preset.LayoutColumns-c.w)
	c.y = 0
	for c.y < preset.MaxLayoutRow && abs(g.top(c.y+1)-p.Y) <= abs(g.top(c.y)-p.Y) {
		c.y++
	}
	return c
}

// sizedTo is the cell once its bottom right corner is at p.
func (g grid) sizedTo(c cell, p image.Point) cell {
	columns := float64(p.X-g.left(c.x)+g.gap) / (g.colW + float64(g.gap))
	c.w = min(max(minCells, int(math.Round(columns))), preset.LayoutColumns-c.x)
	c.h = 1
	for c.h < preset.MaxLayoutHeight && abs(g.top(c.y+c.h+1)-g.gap-p.Y) <= abs(g.top(c.y+c.h)-g.gap-p.Y) {
		c.h++
	}
	return c
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (c cell) over(o cell) bool {
	return c.x < o.x+o.w && o.x < c.x+c.w && c.y < o.y+o.h && o.y < c.y+c.h
}

// pushed are the cells once i has gone to a place: what is in the way goes
// down, and pushes in turn what is under it. The others stay where base has
// them, which while a card is dragged is where they were when it was taken:
// a card carried over the board leaves it as it was.
func pushed(base []cell, i int, to cell) []cell {
	out := slices.Clone(base)
	out[i] = to
	order := make([]int, 0, len(base))
	for k := range base {
		if k != i {
			order = append(order, k)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Or(cmp.Compare(base[a].y, base[b].y), cmp.Compare(base[a].x, base[b].x))
	})
	set := []cell{to}
	for _, k := range order {
		c := base[k]
		for {
			n := slices.IndexFunc(set, c.over)
			if n < 0 {
				break
			}
			c.y = set[n].y + set[n].h
		}
		out[k] = c
		set = append(set, c)
	}
	return out
}

// compacted takes out the rows nothing is in.
func compacted(cells []cell) []cell {
	used := map[int]bool{}
	last := 0
	for _, c := range cells {
		for y := c.y; y < c.y+c.h; y++ {
			used[y] = true
		}
		last = max(last, c.y+c.h)
	}
	up := make([]int, last+1)
	for y := 1; y <= last; y++ {
		up[y] = up[y-1]
		if !used[y-1] {
			up[y]++
		}
	}
	out := slices.Clone(cells)
	for i := range out {
		out[i].y -= up[out[i].y]
	}
	return out
}

// nudged moves card i a cell, or as many as it takes to change anything: over
// a card below it, one row is that card pushed down and the row left empty
// taken out, which is where it was.
func nudged(cells []cell, i, dx, dy int) []cell {
	to := cells[i]
	for {
		to.x, to.y = to.x+dx, to.y+dy
		if to.x < 0 || to.y < 0 || to.x+to.w > preset.LayoutColumns || to.y+to.h > bottom(cells)+to.h || to.y > preset.MaxLayoutRow {
			return cells
		}
		if out := compacted(pushed(cells, i, to)); !slices.Equal(out, cells) {
			return out
		}
	}
}

// resized gives card i another size, within its bounds.
func resized(cells []cell, i, dw, dh int) []cell {
	to := cells[i]
	to.w = min(max(min(minCells, to.w), to.w+dw), preset.LayoutColumns-to.x)
	to.h = min(max(1, to.h+dh), preset.MaxLayoutHeight)
	return compacted(pushed(cells, i, to))
}

// bottom is the first row under everything.
func bottom(cells []cell) int {
	n := 0
	for _, c := range cells {
		n = max(n, c.y+c.h)
	}
	return n
}

// roomFor is where a new widget goes: the first room as wide and high as it is
// asked for, under everything when there is none.
func roomFor(cells []cell, w, h int) cell {
	for y := range bottom(cells) + 1 {
		for x := 0; x+w <= preset.LayoutColumns; x++ {
			c := cell{x, y, w, h}
			if !slices.ContainsFunc(cells, c.over) {
				return c
			}
		}
	}
	return cell{0, bottom(cells), w, h}
}
