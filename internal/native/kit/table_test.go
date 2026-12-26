package kit

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/widget"
)

// walkTable is a walk's rows — OID, value, type — and the model of a table
// of them: 120, 200 (growing) and 80 dp wide, the type not sorting.
type walkTable struct {
	rows    [][3]string
	version int
}

func walkOf(n int) *walkTable {
	w := &walkTable{}
	for i := 1; i <= n; i++ {
		w.rows = append(w.rows, [3]string{fmt.Sprintf("1.3.6.1.2.1.2.2.1.2.%d", i), fmt.Sprintf("Gi1/0/%d", i), "OctetString"})
	}
	return w
}

func (w *walkTable) model() TableModel {
	return TableModel{
		Columns: []TableColumn{{Title: "OID", Width: 120, Mono: true}, {Title: "Value", Width: 200, Grow: 1}, {Title: "Type", Width: 80, NoSort: true}},
		Rows:    len(w.rows),
		Version: w.version,
		Key:     func(i int) any { return w.rows[i][0] },
		Text:    func(i, c int) string { return w.rows[i][c] },
	}
}

func (h *harness) table(t *Table, w *walkTable) func(C) D {
	return func(gtx C) D { return h.th.Table(t, w.model()).Layout(gtx) }
}

func (h *harness) clickWith(at image.Point, mods key.Modifiers) {
	p := f32.Pt(float32(at.X), float32(at.Y))
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Modifiers: mods},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Modifiers: mods},
	)
}

func (h *harness) drag(from, to image.Point) {
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(from.X), float32(from.Y))},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(to.X), float32(to.Y))},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(float32(to.X), float32(to.Y))},
	)
}

// rowY is the middle of line i under the headers, 28 px: a line is as tall
// as 13 sp of the monospace and its 10 dp of padding, plus the line under
// it, 29 px.
func rowY(i int) int { return 28 + i*29 + 14 }

// A press selects a row and says which cell; Ctrl adds one, Shift takes the
// rows between; the secondary button asks for the cell's menu, taking the
// row into the selection first. The selection follows its rows when they
// are sorted.
func TestATableSelectsAsADesktopListDoes(t *testing.T) {
	h := newHarness(500)
	var tb Table
	w := walkOf(10)
	draw := h.table(&tb, w)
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
	tb.Sort = TableSort{On: true, Col: 0, Desc: true}
	h.frame(draw)
	if tb.view[0] != 9 || !slices.Equal(tb.Selection(), []int{0}) {
		t.Errorf("sorted the other way: first %d, selection %v", tb.view[0], tb.Selection())
	}
}

// A header sorts, a second press the other way, OIDs arc by arc; one that
// does not sort takes no press.
func TestATablesHeadersSort(t *testing.T) {
	h := newHarness(500)
	var tb Table
	draw := h.table(&tb, walkOf(12))
	h.frame(draw)
	h.frame(draw)
	h.click(image.Pt(30, 10))
	if evs := tb.Update(h.gtx); len(evs) != 1 || evs[0].Kind != TableSorted || tb.Sort != (TableSort{On: true, Col: 0}) {
		t.Fatalf("the first header: %+v, %+v", evs, tb.Sort)
	}
	h.frame(draw)
	if tb.view[8] != 8 || tb.view[9] != 9 {
		t.Errorf("sorted as text, .10 before .9: %v", tb.view)
	}
	h.click(image.Pt(30, 10))
	tb.Update(h.gtx)
	h.frame(draw)
	if !tb.Sort.Desc || tb.view[0] != 11 {
		t.Errorf("a second press did not turn the order round: %v", tb.view)
	}
	h.click(image.Pt(470, 10))
	if evs := tb.Update(h.gtx); len(evs) != 0 || tb.Sort.Col != 0 {
		t.Errorf("the type's header, which does not sort: %+v", evs)
	}
}

func TestNaturalCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"9", "10", -1}, {"-3", "2", -1}, {"1.5", "1.25", 1},
		{"ifIndex.9", "ifIndex.10", -1}, {"1.3.6.1.2.1.2", "1.3.6.1.2.1.10", -1},
		{"Gi1/0/2", "gi1/0/10", -1}, {"abc", "ABC", 1}, {"a", "ab", -1}, {"x007", "x7", -1},
	} {
		if got := NaturalCompare(c.a, c.b); got != c.want {
			t.Errorf("%q against %q: %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// The search keeps the rows any of whose cells it finds, as a regular
// expression or, when it is not one, as typed; the rows' version makes them
// found again.
func TestATableFindsWhatItsSearchAsks(t *testing.T) {
	h := newHarness(500)
	var tb Table
	w := walkOf(30)
	draw := h.table(&tb, w)
	tb.Search.SetText("gi1/0/2$")
	h.frame(draw)
	if !slices.Equal(tb.view, []int{1}) {
		t.Errorf("a regular expression, without regard to case: %v", tb.view)
	}
	tb.Search.SetText("0/1(")
	h.frame(draw)
	if len(tb.view) != 0 {
		t.Errorf("not a regular expression, as typed: %v", tb.view)
	}
	tb.Search.SetText("Gi1/0/1")
	h.frame(draw)
	if tb.Shown() != 11 {
		t.Errorf("1 and 10 to 19: %d", tb.Shown())
	}
	w.rows[29][1], w.version = "Gi1/0/1000", w.version+1
	h.frame(draw)
	if tb.Shown() != 12 {
		t.Errorf("after the rows changed: %d", tb.Shown())
	}

	// What a row does not show is found too, when the model says it.
	tb.Search.SetText("hidden-7$")
	m := w.model()
	m.Also = func(r int) []string { return []string{fmt.Sprintf("hidden-%d", r)} }
	h.frame(func(gtx C) D { return h.th.Table(&tb, m).Layout(gtx) })
	if !slices.Equal(tb.view, []int{7}) {
		t.Errorf("the text no cell shows: %v", tb.view)
	}
}

// A header dragged onto another place moves its column there, without
// sorting; the copy and the grid follow the order shown, and turn with the
// table.
func TestATablesColumnsAreMovedAndTurned(t *testing.T) {
	h := newHarness(500)
	var tb Table
	w := walkOf(3)
	draw := h.table(&tb, w)
	h.frame(draw)
	// Gio delivers to a handler only what it was asked for, which Update
	// asks at every frame of the window.
	tb.Update(h.gtx)
	h.frame(draw)
	// Value (120 to 420) dragged left of OID.
	h.drag(image.Pt(200, 10), image.Pt(10, 10))
	evs := tb.Update(h.gtx)
	if len(evs) != 1 || evs[0].Kind != TableMoved || !slices.Equal(tb.Order(), []int{1, 0, 2}) || tb.Sort.On {
		t.Fatalf("dragged: %+v, order %v, sort %+v", evs, tb.Order(), tb.Sort)
	}
	h.frame(draw)
	// Type (420 to 500) dragged to the middle of OID, now 300 to 420.
	h.drag(image.Pt(450, 10), image.Pt(330, 10))
	tb.Update(h.gtx)
	h.frame(draw)
	if !slices.Equal(tb.Order(), []int{1, 2, 0}) {
		t.Fatalf("dragged again: %v", tb.Order())
	}
	if got := tb.Copy(w.model()); got != "Value\tType\tOID\nGi1/0/1\tOctetString\t1.3.6.1.2.1.2.2.1.2.1\nGi1/0/2\tOctetString\t1.3.6.1.2.1.2.2.1.2.2\nGi1/0/3\tOctetString\t1.3.6.1.2.1.2.2.1.2.3\n" {
		t.Errorf("copied %q", got)
	}
	tb.Transposed = true
	tb.Select(w.rows[1][0])
	if got := tb.Copy(w.model()); got != "Value\tGi1/0/2\nType\tOctetString\nOID\t1.3.6.1.2.1.2.2.1.2.2\n" {
		t.Errorf("transposed, copied %q", got)
	}
	tb.ResetColumns()
	tb.SetOrder([]int{0, 0, 1})
	if !slices.Equal(tb.Order(), []int{0, 1, 2}) {
		t.Errorf("an order that is not one of every column was taken: %v", tb.Order())
	}
}

// Transposed, a line is a column of the model across the rows: a press
// chooses the row under it, the arrows step through the rows, and only the
// rows on screen are laid out.
func TestATransposedTable(t *testing.T) {
	h := newHarness(600)
	var tb Table
	w := walkOf(400)
	tb.Transposed = true
	draw := h.table(&tb, w)
	h.frame(draw)
	h.frame(draw)
	if len(tb.laid) != 2 {
		t.Fatalf("%d lines: the value and the type under the OIDs", len(tb.laid))
	}
	// The first column is 140 dp, each row 200 (the widest column).
	h.click(image.Pt(140+200+50, rowY(0)))
	evs := tb.Update(h.gtx)
	if len(evs) != 1 || evs[0].Kind != TableClick || evs[0].Row != 1 || evs[0].Col != 1 {
		t.Fatalf("a press on the second row's value: %+v", evs)
	}
	h.frame(draw)
	h.r.Queue(key.Event{Name: key.NameRightArrow, State: key.Press})
	tb.Update(h.gtx)
	h.frame(draw)
	if tb.Cursor() != 2 {
		t.Errorf("Right went to %d", tb.Cursor())
	}
	h.r.Queue(key.Event{Name: key.NameEnd, State: key.Press})
	tb.Update(h.gtx)
	h.frame(draw)
	if tb.Cursor() != 399 || tb.scrollX != 400*200-(600-140) {
		t.Errorf("End: cursor %d, scrolled %d", tb.Cursor(), tb.scrollX)
	}
}

// With the table focused, the arrows move the selection, Shift stretches
// it, Ctrl+A takes every row shown, and Return and Ctrl+C are the page's.
func TestATablesKeys(t *testing.T) {
	h := newHarness(500)
	var tb Table
	draw := h.table(&tb, walkOf(100))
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
	tb.Search.SetText("Gi1/0/1")
	tb.Update(h.gtx)
	h.frame(draw)
	press("A", key.ModShortcut)
	if n := len(tb.Selection()); n != 12 {
		t.Errorf("Ctrl+A over what the search keeps selected %d", n)
	}
	if evs := press("C", key.ModShortcut); len(evs) != 1 || evs[0].Kind != TableKey || evs[0].Name != "C" {
		t.Errorf("Ctrl+C: %+v", evs)
	}
	if evs := press(key.NameReturn, 0); len(evs) != 1 || evs[0].Name != key.NameReturn {
		t.Errorf("Return: %+v", evs)
	}
}

// Only the rows on screen are laid out; columns wider than the table scroll
// across, and a press finds the column under it wherever it is scrolled.
func TestATableDrawsWhatIsOnScreen(t *testing.T) {
	h := newHarness(300)
	var tb Table
	draw := h.table(&tb, walkOf(5000))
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
	draw = h.table(&tb, walkOf(3))
	h.frame(draw)
	if want := []int{0, 120, 520, 600}; !slices.Equal(tb.edges, want) || tb.scrollX != 0 {
		t.Errorf("edges %v, scrolled %d", tb.edges, tb.scrollX)
	}
	if !strings.HasPrefix(tb.Copy(walkOf(3).model()), "OID\tValue\tType\n") {
		t.Error("the copy has no titles")
	}
}

// A column of figures is read from the right, its cells as its title.
func TestAColumnOfFiguresIsAlignedRight(t *testing.T) {
	h := newHarness(400)
	var tb Table
	var mark widget.Clickable
	m := walkOf(1).model()
	m.Columns[2].End = true
	m.Cell = func(gtx C, i, col int) D {
		if col != 2 {
			return D{}
		}
		return mark.Layout(gtx, func(C) D { return D{Size: image.Pt(10, 12)} })
	}
	pressed := 0
	draw := func(gtx C) D {
		for mark.Clicked(gtx) {
			pressed++
		}
		return h.th.Table(&tb, m).Layout(gtx)
	}
	h.frame(draw)
	h.frame(draw)
	h.click(image.Pt(tb.edges[2]+8+5, 28+10))
	h.frame(draw)
	if pressed != 0 {
		t.Error("the figure is at the left of its column")
	}
	h.click(image.Pt(tb.edges[3]-8-5, 28+10))
	h.frame(draw)
	if pressed != 1 {
		t.Error("the figure is not at the right of its column")
	}
}

// A button in a cell is pressed with the pointer, and the row's menu still
// opens over it: the menu's area lay over the cells, and a button there
// answered the keyboard alone.
func TestAButtonInACellSeesThePointer(t *testing.T) {
	h := newHarness(400)
	var tb Table
	var button widget.Clickable
	m := walkOf(1).model()
	m.Cell = func(gtx C, i, col int) D {
		if col != 2 {
			return D{}
		}
		return h.th.Button(&button, Ghost, "Add").Smaller().Layout(gtx)
	}
	pressed, menus := 0, 0
	draw := func(gtx C) D {
		for button.Clicked(gtx) {
			pressed++
		}
		for _, e := range tb.Update(gtx) {
			if e.Kind == TableMenu {
				menus++
			}
		}
		return h.th.Table(&tb, m).Layout(gtx)
	}
	h.frame(draw)
	h.frame(draw)
	at := image.Pt(tb.edges[2]+8+12, rowY(0))
	h.click(at)
	h.frame(draw)
	h.rightClick(at)
	h.frame(draw)
	if pressed != 1 || menus != 1 {
		t.Errorf("pressed %d times, %d menus", pressed, menus)
	}
}

// The boxes choose several rows, and are not the row a press opens: ticking
// one starts from nothing, whatever was open. Shift ticks a run, the header's
// box every row shown, and the last one unticked stays open.
func TestATablesBoxesChooseSeveralRows(t *testing.T) {
	h := newHarness(440)
	w := walkOf(20)
	var tab Table
	model := func() TableModel {
		m := w.model()
		m.Columns = append([]TableColumn{{Width: 40, NoSort: true, Tick: true}}, m.Columns...)
		m.Text = func(i, c int) string {
			if c == 0 {
				return ""
			}
			return w.rows[i][c-1]
		}
		return m
	}
	var events []TableEvent
	page := func(gtx C) D {
		events = append(events, tab.Update(gtx)...)
		return h.th.Table(&tab, model()).Layout(gtx)
	}
	key0 := func(i int) string { return w.rows[i][0] }
	ticked := func() []int {
		var out []int
		for i := range w.rows {
			if tab.Ticked(key0(i)) {
				out = append(out, i)
			}
		}
		return out
	}
	step := func(at image.Point, mods key.Modifiers) {
		h.clickWith(at, mods)
		h.frame(page)
		h.frame(page)
	}
	want := func(what string, rows ...int) {
		t.Helper()
		if got := ticked(); !slices.Equal(got, rows) || tab.Ticks() != len(rows) {
			t.Fatalf("%s: ticked %v (%d), want %v", what, got, tab.Ticks(), rows)
		}
	}
	h.frame(page)
	box, value := 16, 200
	step(image.Pt(value, rowY(0)), 0)
	want("a press opens a row and ticks none")
	if tab.Cursor() != 0 || !tab.Selected(key0(0)) {
		t.Fatalf("the row pressed is not open: %d", tab.Cursor())
	}
	step(image.Pt(box, rowY(2)), 0)
	want("the first box, whatever is open", 2)
	step(image.Pt(box, rowY(3)), 0)
	step(image.Pt(box, rowY(5)), 0)
	want("two more at once after another", 2, 3, 5)
	step(image.Pt(box, rowY(7)), key.ModShift)
	want("a run", 2, 3, 5, 6, 7)
	step(image.Pt(box, rowY(3)), 0)
	want("one unticked", 2, 5, 6, 7)
	tab.Search.SetText("Gi1/0/[36]$")
	h.frame(page)
	want("the search hides them and keeps them", 2, 5, 6, 7)
	step(image.Pt(box, 14), 0) // the header's: 3 and 6 shown, both ticked
	want("every row shown was ticked", 6, 7)
	step(image.Pt(box, 14), 0)
	want("and is again", 2, 5, 6, 7)
	tab.Search.SetText("")
	h.frame(page)
	step(image.Pt(value, rowY(1)), key.ModShortcut)
	want("with Ctrl, as a desktop list", 1, 2, 5, 6, 7)
	tab.Release()
	want("released")
	if tab.Cursor() != 1 || !tab.Selected(key0(1)) {
		t.Errorf("released, the row last pressed is not open")
	}
	tab.Focus(h.gtx)
	h.frame(page)
	h.r.Queue(key.Event{Name: key.NameSpace, State: key.Press})
	h.frame(page)
	want("Space", 1)
	step(image.Pt(box, rowY(1)), 0)
	want("the last one unticked")
	if !tab.Selected(key0(1)) {
		t.Error("and it does not stay open")
	}
	if g := tab.Grid(model(), []int{0}); len(g[0]) != 3 || g[0][0] != "OID" {
		t.Errorf("the boxes are copied: %v", g)
	}
	// Dragged to the very left, a column stays after the boxes.
	h.drag(image.Pt(200, 14), image.Pt(4, 14))
	h.frame(page)
	if tab.Order()[0] != 0 {
		t.Errorf("a column went before the boxes: %v", tab.Order())
	}
	if !slices.ContainsFunc(events, func(e TableEvent) bool { return e.Kind == TableClick && e.Row == -1 }) {
		t.Error("the header's box said nothing")
	}
}

// A table whose page reads none of its events sorts, selects and scrolls all
// the same: its headers say that they are pressed.
func TestATableNobodyReadsWorks(t *testing.T) {
	h := newHarness(500)
	var tb Table
	w := walkOf(12)
	draw := h.table(&tb, w)
	h.frame(draw)
	h.clickWith(image.Pt(40, 10), 0)
	h.frame(draw)
	h.clickWith(image.Pt(40, 10), 0)
	h.frame(draw)
	if !tb.Sort.On || !tb.Sort.Desc || tb.Rows()[0] != 11 {
		t.Errorf("sorted %+v, first row %d", tb.Sort, tb.Rows()[0])
	}
	h.clickWith(image.Pt(200, rowY(2)), 0)
	h.frame(draw)
	if got := tb.Selection(); !slices.Equal(got, []int{9}) {
		t.Errorf("selected %v", got)
	}
}

// A table that follows its end has its first rows under the headers, as any table has, and
// goes to the newest once they are more than it shows, unless it was scrolled away.
func TestATableFollowsItsEnd(t *testing.T) {
	h := newHarness(500)
	var tb Table
	tb.Follow(true)
	w := walkOf(3)
	draw := func(n int) (first, last int) {
		w.rows, w.version = walkOf(n).rows, w.version+1
		h.frame(h.table(&tb, w))
		h.frame(h.table(&tb, w))
		p := tb.list.Position
		return p.First, p.First + p.Count
	}
	if first, last := draw(3); first != 0 || last != 3 || tb.list.Position.Offset != 0 {
		t.Errorf("three rows: %d to %d, %d down", first, last, -tb.list.Position.Offset)
	}
	for _, n := range []int{100, 101, 150} {
		if first, last := draw(n); last != n || first == 0 {
			t.Errorf("of %d rows, %d to %d are shown", n, first, last)
		}
	}
	tb.list.ScrollBy(-20)
	if first, last := draw(160); last > 140 {
		t.Errorf("scrolled away, %d to %d are shown", first, last)
	}
	if first, last := draw(2); first != 0 || last != 2 || tb.list.Position.Offset != 0 {
		t.Errorf("begun again: %d to %d, %d down", first, last, -tb.list.Position.Offset)
	}
}
