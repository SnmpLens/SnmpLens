package kit

import (
	"fmt"
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/native/a11y"
)

func (h *harness) rightClick(at image.Point) {
	p := f32.Pt(float32(at.X), float32(at.Y))
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
	)
}

func treeRows(n int) []TreeRow {
	rows := make([]TreeRow, n)
	for i := range rows {
		rows[i] = TreeRow{Key: i, Depth: i % 3, Branch: i%3 != 2, Icon: "folder", Label: fmt.Sprintf("node%d", i)}
	}
	return rows
}

// A press on a row says which, the secondary button asks for its menu, two
// presses are a double click, and once a row was pressed the tree has the
// keys.
func TestATreeSaysWhatWasDoneToWhichRow(t *testing.T) {
	h := newHarness(300)
	var tr Tree
	rows := treeRows(5)
	draw := func(gtx C) D { return h.th.Tree(&tr, rows).Layout(gtx) }
	h.frame(draw)
	h.frame(draw)
	// Rows are about 23 dp high: the third one's middle.
	h.click(image.Pt(150, 23*2+11))
	evs := tr.Update(h.gtx)
	if len(evs) != 1 || evs[0].Key != 2 || evs[0].Kind != TreeClick {
		t.Fatalf("a click on the third row: %+v", evs)
	}
	h.frame(draw)
	h.click(image.Pt(150, 23*2+11))
	if evs := tr.Update(h.gtx); len(evs) != 1 || evs[0].Kind != TreeDouble {
		t.Errorf("a second click straight after: %+v", evs)
	}
	h.frame(draw)
	h.rightClick(image.Pt(150, 11))
	if evs := tr.Update(h.gtx); len(evs) != 1 || evs[0].Key != 0 || evs[0].Kind != TreeMenu {
		t.Errorf("a right click on the first row: %+v", evs)
	}
	h.frame(draw)
	for _, k := range []key.Name{key.NameDownArrow, key.NameHome, "/"} {
		h.r.Queue(key.Event{Name: k, State: key.Press})
		evs := tr.Update(h.gtx)
		if len(evs) != 1 || evs[0].Kind != TreeKey || evs[0].Name != k {
			t.Errorf("%s with the tree focused: %+v", k, evs)
		}
		h.frame(draw)
	}
}

// Only the rows on screen are laid out, and Show scrolls to the one asked.
func TestATreeLaysOutWhatIsOnScreen(t *testing.T) {
	h := newHarness(300)
	var tr Tree
	rows := treeRows(5000)
	draw := func(gtx C) D { return h.th.Tree(&tr, rows).Layout(gtx) }
	h.frame(draw)
	if n := len(tr.laid); n == 0 || n > 40 {
		t.Fatalf("%d rows laid out of 5000 in 600 px", n)
	}
	tr.Show(3456)
	h.frame(draw)
	// A list lays out from its first item down, then up when there is room.
	first, last := tr.laid[0].(int), tr.laid[0].(int)
	for _, k := range tr.laid {
		first, last = min(first, k.(int)), max(last, k.(int))
	}
	if 3456 < first || 3456 > last {
		t.Errorf("shown %d..%d, asked 3456", first, last)
	}
	// Scrolled through, what is kept of the rows stays bounded.
	for i := 0; i < 5000; i += 40 {
		tr.Show(i)
		h.frame(draw)
	}
	if len(tr.rows) > 4*len(tr.laid)+256 {
		t.Errorf("%d rows kept", len(tr.rows))
	}
}

// A line is counted among those that hang from the same one, for a screen reader.
func TestALineOfATreeIsCountedAmongItsOwn(t *testing.T) {
	var s TreeStyle
	for _, depth := range []int{0, 0, 1, 2, 2, 1, 0} {
		s.Rows = append(s.Rows, TreeRow{Depth: depth})
	}
	for i, want := range []a11y.Place{{At: 1, Of: 3, Level: 1}, {At: 2, Of: 3, Level: 1}, {At: 1, Of: 2, Level: 2}, {At: 1, Of: 2, Level: 3}, {At: 2, Of: 2, Level: 3}, {At: 2, Of: 2, Level: 2}, {At: 3, Of: 3, Level: 1}} {
		if got := s.place(i); got != want {
			t.Errorf("line %d is %+v and not %+v", i, got, want)
		}
	}
}
