package native

import (
	"image"
	"slices"
	"testing"
)

// What is in the way of a card goes down with what is under it, the rest
// stays, and rows left empty go.
func TestCardsMakeRoom(t *testing.T) {
	// a a b b
	// c c c c
	// d d . .
	base := []cell{{0, 0, 6, 1}, {6, 0, 6, 1}, {0, 1, 12, 1}, {0, 2, 6, 2}}
	for _, c := range []struct {
		name string
		i    int
		to   cell
		want []cell
	}{
		{"where it was", 0, cell{0, 0, 6, 1}, base},
		{"over its neighbour", 0, cell{6, 0, 6, 1}, []cell{{6, 0, 6, 1}, {6, 1, 6, 1}, {0, 2, 12, 1}, {0, 3, 6, 2}}},
		{"in free room", 0, cell{6, 2, 6, 1}, []cell{{6, 2, 6, 1}, {6, 0, 6, 1}, {0, 1, 12, 1}, {0, 2, 6, 2}}},
		{"across everything", 3, cell{0, 0, 12, 2}, []cell{{0, 2, 6, 1}, {6, 2, 6, 1}, {0, 3, 12, 1}, {0, 0, 12, 2}}},
		{"leaving a row empty", 2, cell{0, 4, 12, 1}, []cell{{0, 0, 6, 1}, {6, 0, 6, 1}, {0, 3, 12, 1}, {0, 1, 6, 2}}},
	} {
		got := compacted(pushed(base, c.i, c.to))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		for i, a := range got {
			for _, b := range got[i+1:] {
				if a.over(b) {
					t.Errorf("%s: %v is over %v", c.name, a, b)
				}
			}
		}
	}

	// A step that would leave everything as it was goes on to the next.
	column := []cell{{0, 0, 12, 1}, {0, 1, 12, 1}, {0, 2, 12, 1}}
	down := nudged(column, 0, 0, 1)
	if want := []cell{{0, 1, 12, 1}, {0, 0, 12, 1}, {0, 2, 12, 1}}; !slices.Equal(down, want) {
		t.Errorf("down: %v", down)
	}
	if back := nudged(down, 0, 0, -1); !slices.Equal(back, column) {
		t.Errorf("and up again: %v", back)
	}
	for _, step := range [][2]int{{0, -1}, {-1, 0}, {1, 0}} {
		if got := nudged(column, 0, step[0], step[1]); !slices.Equal(got, column) {
			t.Errorf("past the edge, %v: %v", step, got)
		}
	}
	if got := nudged(column, 2, 0, 1); !slices.Equal(got, column) {
		t.Errorf("under the last: %v", got)
	}

	if got := resized(base, 0, 3, 0)[0]; got.w != 9 {
		t.Errorf("wider: %v", got)
	}
	if got := resized(base, 0, 30, 30)[0]; got.w != 12 || got.h != 12 {
		t.Errorf("as large as it can be: %v", got)
	}
	if got := resized(base, 0, -30, -30)[0]; got.w != minCells || got.h != 1 {
		t.Errorf("as small: %v", got)
	}
	if got := roomFor(base, 6, 1); got != (cell{6, 2, 6, 1}) {
		t.Errorf("room for half a row: %v", got)
	}
	if got := roomFor(base, 12, 2); got != (cell{0, 4, 12, 2}) {
		t.Errorf("room for two rows: %v", got)
	}
	if got := roomFor(nil, 6, 1); got != (cell{0, 0, 6, 1}) {
		t.Errorf("room on an empty board: %v", got)
	}
}

// A point of the page is the cell it is nearest to.
func TestAPointIsACell(t *testing.T) {
	g := grid{cells: []cell{{0, 0, 6, 1}, {6, 0, 6, 1}, {0, 1, 12, 1}}, colW: 50, gap: 10, spare: 90,
		rowH: []int{100, 200}, tops: []int{0, 110, 320}}
	if g.height() != 310 {
		t.Errorf("height %d", g.height())
	}
	if r := g.rect(cell{6, 1, 3, 2}); r != image.Rect(360, 110, 530, 410) {
		t.Errorf("rect %v", r)
	}
	for p, want := range map[image.Point]int{{10, 10}: 0, {400, 50}: 1, {355, 50}: -1, {10, 200}: 2, {10, 500}: -1} {
		if got := g.at(p); got != want {
			t.Errorf("at %v: %d, want %d", p, got, want)
		}
	}
	for p, want := range map[image.Point]cell{
		{0, 0}: {0, 0, 6, 1}, {-80, -90}: {0, 0, 6, 1}, {85, 40}: {1, 0, 6, 1}, {95, 60}: {2, 1, 6, 1},
		{900, 230}: {6, 2, 6, 1}, {0, 520}: {0, 4, 6, 1},
	} {
		if got := g.movedTo(g.cells[0], p); got != want {
			t.Errorf("moved to %v: %v, want %v", p, got, want)
		}
	}
	for p, want := range map[image.Point]cell{
		{350, 100}: {0, 0, 6, 1}, {0, 0}: {0, 0, 2, 1}, {420, 300}: {0, 0, 7, 2}, {5000, 420}: {0, 0, 12, 3},
	} {
		if got := g.sizedTo(g.cells[0], p); got != want {
			t.Errorf("sized to %v: %v, want %v", p, got, want)
		}
	}
}
