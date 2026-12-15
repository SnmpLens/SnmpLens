package kit

import (
	"fmt"
	"image"
	"slices"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// tableBench is a table of n rows keyed by their name, and the widget that
// draws it in three columns, 120, 200 and 80 dp, the second growing.
func tableBench(h *harness, t *Table, names []string) func(C) D {
	cols := []TableColumn{{Title: "OID", Width: 120, Sort: true}, {Title: "Value", Width: 200, Grow: 1, Sort: true}, {Title: "Type", Width: 80}}
	return func(gtx C) D {
		return h.th.Table(t, cols).Layout(gtx, len(names), func(i int) any { return names[i] }, func(gtx C, row, col int) D {
			return h.th.Label(13, h.th.C.Text, fmt.Sprintf("%s/%d", names[row], col)).Layout(gtx)
		})
	}
}

func names(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("r%d", i)
	}
	return out
}

func (h *harness) clickWith(at image.Point, mods key.Modifiers) {
	p := f32.Pt(float32(at.X), float32(at.Y))
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Modifiers: mods},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Modifiers: mods},
	)
}

// rowY is the middle of row i, under the headers: rows are as tall as a
// line of 13 sp text and their 10 dp of padding, plus the line under them.
func rowY(i int) int {
	return 26 + 1 + i*27 + 13
}

// A press selects a row and says which cell; Ctrl adds one, Shift takes the
// rows between; the secondary button asks for the cell's menu, taking the
// row into the selection first.
func TestATableSelectsAsADesktopListDoes(t *testing.T) {
	h := newHarness(500)
	var tb Table
	rows := names(10)
	draw := tableBench(h, &tb, rows)
	h.frame(draw)
	h.frame(draw)
	h.click(image.Pt(450, rowY(2)))
	evs := tb.Update(h.gtx)
	if len(evs) != 1 || evs[0].Kind != TableClick || evs[0].Row != 2 || evs[0].Col != 2 {
		t.Fatalf("a click on the third row's last cell: %+v", evs)
	}
	h.frame(draw)
	h.clickWith(image.Pt(50, rowY(5)), key.ModShortcut)
	tb.Update(h.gtx)
	h.frame(draw)
	if got := tb.Selection(); !slices.Equal(got, []int{2, 5}) {
		t.Fatalf("Ctrl added: %v", got)
	}
	h.clickWith(image.Pt(50, rowY(7)), key.ModShift)
	tb.Update(h.gtx)
	h.frame(draw)
	if got := tb.Selection(); !slices.Equal(got, []int{5, 6, 7}) {
		t.Fatalf("Shift from the last pressed: %v", got)
	}
	h.rightClick(image.Pt(200, rowY(0)))
	evs = tb.Update(h.gtx)
	if len(evs) != 1 || evs[0].Kind != TableMenu || evs[0].Row != 0 || evs[0].Col != 1 || !slices.Equal(tb.Selection(), []int{0}) {
		t.Fatalf("a right click outside the selection: %+v, %v", evs, tb.Selection())
	}
	h.frame(draw)
	// The selection follows its rows, not their places.
	slices.Reverse(rows)
	h.frame(draw)
	if got := tb.Selection(); !slices.Equal(got, []int{9}) {
		t.Errorf("after the rows were reversed: %v", got)
	}
}

// A sortable header sorts, a second press the other way; one that is not
// sortable takes no click.
func TestATablesHeadersSort(t *testing.T) {
	h := newHarness(500)
	var tb Table
	draw := tableBench(h, &tb, names(3))
	h.frame(draw)
	h.frame(draw)
	h.click(image.Pt(30, 10))
	if evs := tb.Update(h.gtx); len(evs) != 1 || evs[0].Kind != TableSorted || tb.Sort != (TableSort{On: true, Col: 0}) {
		t.Fatalf("the first header: %+v, %+v", evs, tb.Sort)
	}
	h.frame(draw)
	h.click(image.Pt(30, 10))
	tb.Update(h.gtx)
	if !tb.Sort.Desc {
		t.Error("a second press did not turn the order round")
	}
	h.frame(draw)
	h.click(image.Pt(470, 10))
	if evs := tb.Update(h.gtx); len(evs) != 0 || tb.Sort.Col != 0 {
		t.Errorf("the type's header, which does not sort: %+v", evs)
	}
}

// With the table focused, the arrows move the selection, Shift stretches
// it, Ctrl+A takes every row, and Return and Ctrl+C are the page's.
func TestATablesKeys(t *testing.T) {
	h := newHarness(500)
	var tb Table
	draw := tableBench(h, &tb, names(100))
	h.frame(draw)
	h.click(image.Pt(50, rowY(1)))
	tb.Update(h.gtx)
	h.frame(draw)
	press := func(name key.Name, mods key.Modifiers) []TableEvent {
		h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		evs := tb.Update(h.gtx)
		h.frame(draw)
		return evs
	}
	press(key.NameDownArrow, 0)
	press(key.NameDownArrow, key.ModShift)
	if got := tb.Selection(); !slices.Equal(got, []int{2, 3}) || tb.Cursor() != 3 {
		t.Fatalf("Down, then Shift+Down: %v, cursor %d", got, tb.Cursor())
	}
	press(key.NameEnd, 0)
	if got := tb.Selection(); !slices.Equal(got, []int{99}) || tb.list.Position.First == 0 {
		t.Errorf("End: %v, first row on screen %d", got, tb.list.Position.First)
	}
	press("A", key.ModShortcut)
	if n := len(tb.Selection()); n != 100 {
		t.Errorf("Ctrl+A selected %d", n)
	}
	if evs := press("C", key.ModShortcut); len(evs) != 1 || evs[0].Kind != TableKey || evs[0].Name != "C" {
		t.Errorf("Ctrl+C: %+v", evs)
	}
	if evs := press(key.NameReturn, 0); len(evs) != 1 || evs[0].Name != key.NameReturn || evs[0].Row != 99 {
		t.Errorf("Return: %+v", evs)
	}
}

// Only the rows on screen are laid out; columns wider than the table scroll
// across, and a press finds the column under it wherever it is scrolled.
func TestATableDrawsWhatIsOnScreen(t *testing.T) {
	h := newHarness(300)
	var tb Table
	draw := tableBench(h, &tb, names(5000))
	h.frame(draw)
	if n := len(tb.laid); n == 0 || n > 40 {
		t.Fatalf("%d rows laid out of 5000 in 600 px", n)
	}
	if want := []int{0, 120, 320, 400}; !slices.Equal(tb.edges, want) {
		t.Fatalf("edges %v, want %v: the columns are wider than the table and do not grow", tb.edges, want)
	}
	tb.scrollX = 1000
	h.frame(draw)
	if tb.scrollX != 100 {
		t.Errorf("scrolled to %d, past the last column", tb.scrollX)
	}
	h.click(image.Pt(250, rowY(0)))
	if evs := tb.Update(h.gtx); len(evs) != 1 || evs[0].Col != 2 {
		t.Errorf("a press 250 px in, scrolled 100: %+v", evs)
	}
	// Wide enough, the growing column takes what is left.
	h = newHarness(600)
	draw = tableBench(h, &tb, names(3))
	h.frame(draw)
	if want := []int{0, 120, 520, 600}; !slices.Equal(tb.edges, want) || tb.scrollX != 0 {
		t.Errorf("edges %v, scrolled %d", tb.edges, tb.scrollX)
	}
}
