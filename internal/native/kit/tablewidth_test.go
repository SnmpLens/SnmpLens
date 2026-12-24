package kit

import (
	"image"
	"maps"
	"slices"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/unit"
)

// at sends the pointer to x in the headers, held or not, at a time.
func (h *harness) header(kind pointer.Kind, x int, at time.Duration) {
	h.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(x), 10), Time: at})
}

// The line at the end of a header follows the pointer whatever the columns
// around it do: those before it stay, those after it share what is left.
func TestAColumnIsAsWideAsItIsMade(t *testing.T) {
	h := newHarness(500)
	var tb Table
	w := walkOf(3)
	draw := h.table(&tb, w)
	h.frame(draw)
	h.frame(draw)
	if !slices.Equal(tb.edges, []int{0, 120, 420, 500}) {
		t.Fatalf("columns at %v", tb.edges)
	}
	h.header(pointer.Press, 121, time.Second)
	h.frame(draw)
	for _, x := range []int{141, 171, 161} {
		h.header(pointer.Move, x, time.Second)
		h.frame(draw)
		if want := []int{0, x - 1, 420, 500}; !slices.Equal(tb.edges, want) {
			t.Errorf("the pointer at %d: columns at %v, want %v", x, tb.edges, want)
		}
	}
	h.header(pointer.Release, 161, time.Second)
	h.frame(draw)
	if tb.Sort.On || !slices.Equal(tb.Order(), []int{0, 1, 2}) {
		t.Errorf("widening sorted %+v, or moved %v", tb.Sort, tb.Order())
	}
	// Value grows, and still stands where it is while Type, after it, is made
	// wider; the last column takes the rest.
	h.drag(image.Pt(420, 10), image.Pt(360, 10))
	h.frame(draw)
	h.frame(draw)
	if !slices.Equal(tb.edges, []int{0, 160, 360, 500}) {
		t.Fatalf("made narrower: columns at %v", tb.edges)
	}
	// Moved, a column keeps its width; and what is before the one being
	// widened does not move, though it would grow.
	tb.SetWidths(nil)
	tb.MoveColumn(1, 0)
	h.frame(draw)
	h.drag(image.Pt(420, 10), image.Pt(400, 10))
	h.frame(draw)
	h.frame(draw)
	if !slices.Equal(tb.edges, []int{0, 300, 400, 500}) {
		t.Errorf("after a column that grows: columns at %v", tb.edges)
	}
	if want := (map[string]unit.Dp{"Value": 300, "OID": 100}); !maps.Equal(tb.Widths(), want) {
		t.Errorf("kept %v, want %v", tb.Widths(), want)
	}
	tb.ResetColumns()
	h.frame(draw)
	if len(tb.Widths()) != 0 || !slices.Equal(tb.edges, []int{0, 120, 420, 500}) {
		t.Errorf("reset: %v, columns at %v", tb.Widths(), tb.edges)
	}
}

// Past what the others can give up the table scrolls across, and a column is
// never made so narrow that its line is lost.
func TestAColumnWiderThanTheTable(t *testing.T) {
	h := newHarness(500)
	var tb Table
	draw := h.table(&tb, walkOf(3))
	h.frame(draw)
	h.frame(draw)
	h.header(pointer.Press, 120, time.Second)
	h.frame(draw)
	h.header(pointer.Move, 490, time.Second)
	h.frame(draw)
	if !slices.Equal(tb.edges, []int{0, 490, 690, 770}) {
		t.Errorf("columns at %v", tb.edges)
	}
	h.header(pointer.Move, -50, time.Second)
	h.frame(draw)
	h.header(pointer.Release, -50, time.Second)
	h.frame(draw)
	if tb.edges[1] != int(MinColumnWidth) {
		t.Errorf("made as narrow as %d", tb.edges[1])
	}
	// Scrolled to its end, the line moves as the pointer does.
	tb.SetWidths(map[string]unit.Dp{"OID": 400, "Value": 400, "nobody": 5})
	h.frame(draw)
	tb.scrollX = 10000
	h.frame(draw)
	h.header(pointer.Press, 420, time.Second)
	h.frame(draw)
	for range 3 {
		h.header(pointer.Move, 390, time.Second)
		h.frame(draw)
	}
	if want := (map[string]unit.Dp{"OID": 400, "Value": 370}); !maps.Equal(tb.Widths(), want) {
		t.Errorf("scrolled, widths %v, want %v", tb.Widths(), want)
	}
}

// Two presses on the line give the column its own width back; two far apart,
// or a press before a drag, do not.
func TestADoublePressGivesAColumnItsWidthBack(t *testing.T) {
	h := newHarness(500)
	var tb Table
	draw := h.table(&tb, walkOf(3))
	press := func(at time.Duration) {
		h.header(pointer.Press, 200, at)
		h.header(pointer.Release, 200, at)
		h.frame(draw)
	}
	h.frame(draw)
	tb.SetWidths(map[string]unit.Dp{"OID": 200})
	h.frame(draw)
	press(time.Second)
	press(2 * time.Second)
	if tb.edges[1] != 200 {
		t.Fatalf("two presses a second apart: %v", tb.edges)
	}
	press(2*time.Second + 100*time.Millisecond)
	h.frame(draw)
	if tb.edges[1] != 120 || len(tb.Widths()) != 0 {
		t.Errorf("a double press: %v, %v", tb.edges, tb.Widths())
	}
}

// The last column has no line, nor have the boxes, nor a table turned round.
func TestWhichColumnsAreWidened(t *testing.T) {
	tb := Table{cols: []TableColumn{{Tick: true}, {Title: "a"}, {Title: "b"}}, order: []int{0, 1, 2}, edges: []int{0, 40, 100, 200}}
	if tb.resizes(0) || !tb.resizes(1) || tb.resizes(2) || tb.resizes(-1) {
		t.Error("the boxes or the last column are widened, or the others are not")
	}
	tb.Transposed = true
	if tb.resizes(1) {
		t.Error("a column of a table turned round is widened")
	}
}
