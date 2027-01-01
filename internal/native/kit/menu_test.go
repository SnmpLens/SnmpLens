package kit

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

var menuItems = []MenuItem{
	{Label: "Copy OID", Icon: "copy"},
	{Line: true},
	{Label: "SNMP SET", Icon: "upload", Off: true},
	{Label: "Walk", Icon: "footprints"},
}

// A menu opens where it is asked, takes the item clicked and closes; an item
// that is off cannot be chosen; a press elsewhere closes it with no choice.
func TestAMenuTakesTheItemClicked(t *testing.T) {
	h := newHarness(800)
	var m Menu
	// Never opened, it has chosen nothing: a page that asks every frame
	// must not take item 0 for an answer.
	if i, ok := m.Chosen(); ok {
		t.Errorf("a menu never opened chose %d", i)
	}
	draw := func(gtx C) D { return h.th.Menu(&m, menuItems).Layout(gtx) }
	m.OpenAt(image.Pt(100, 100))
	h.frame(draw)
	// The fourth item, past a line of about 9 dp and two items of 28.
	h.click(image.Pt(150, 100+4+28+9+28+14))
	h.frame(draw)
	if i, ok := m.Chosen(); !ok || i != 3 || m.IsOpen() {
		t.Errorf("chose %d %v, open %v", i, ok, m.IsOpen())
	}
	m.OpenAt(image.Pt(100, 100))
	h.frame(draw)
	h.click(image.Pt(150, 100+4+28+9+14))
	h.frame(draw)
	if _, ok := m.Chosen(); ok || !m.IsOpen() {
		t.Errorf("an item that is off was chosen, or closed the menu")
	}
	h.click(image.Pt(700, 500))
	h.frame(draw)
	if _, ok := m.Chosen(); ok || m.IsOpen() {
		t.Error("a press outside chose something or left the menu open")
	}
}

// The arrows pass over the lines and the items that are off, and Enter
// chooses; Escape closes.
func TestAMenuFollowsTheArrows(t *testing.T) {
	h := newHarness(800)
	var m Menu
	draw := func(gtx C) D { return h.th.Menu(&m, menuItems).Layout(gtx) }
	m.OpenAt(image.Pt(100, 100))
	h.frame(draw)
	for _, k := range []key.Name{key.NameDownArrow, key.NameDownArrow, key.NameReturn} {
		h.r.Queue(key.Event{Name: k, State: key.Press})
		h.frame(draw)
	}
	if i, ok := m.Chosen(); !ok || i != 3 {
		t.Errorf("down, down, Enter chose %d %v", i, ok)
	}
	m.OpenAt(image.Pt(100, 100))
	h.frame(draw)
	h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame(draw)
	if m.IsOpen() {
		t.Error("Escape left it open")
	}
}

// Whatever has the keyboard under it, and is read earlier in the frame, the keys are the menu's.
func TestAMenuHasItsKeysFirst(t *testing.T) {
	h := newHarness(800)
	var m Menu
	var under widget.Clickable
	pressed := 0
	draw := func(gtx C) D {
		defer h.th.Root(gtx).Pop()
		for under.Clicked(gtx) {
			pressed++
		}
		under.Layout(gtx, func(C) D { return layout.Dimensions{Size: image.Pt(50, 20)} })
		return h.th.Menu(&m, menuItems).Layout(gtx)
	}
	h.frame(draw)
	h.gtx.Execute(key.FocusCmd{Tag: &under})
	h.frame(draw)
	send := func(names ...key.Name) {
		for _, k := range names {
			h.r.Queue(key.Event{Name: k, State: key.Press}, key.Event{Name: k, State: key.Release})
			h.frame(draw)
		}
	}
	if send(key.NameReturn); pressed != 1 {
		t.Fatalf("with no menu the button was pressed %d times", pressed)
	}
	m.OpenAt(image.Pt(100, 100))
	h.frame(draw)
	send(key.NameDownArrow, key.NameDownArrow, key.NameReturn)
	if i, ok := m.Chosen(); !ok || i != 3 || pressed != 1 {
		t.Errorf("chose %d %v, and the button under it was pressed %d times", i, ok, pressed)
	}
	if send(key.NameReturn); pressed != 2 {
		t.Error("closed, the menu has the keys still")
	}
}

// Opened near the bottom right corner, the menu turns back inside the window.
func TestAMenuStaysInsideTheWindow(t *testing.T) {
	h := newHarness(800)
	var m Menu
	draw := func(gtx C) D { return h.th.Menu(&m, menuItems).Layout(gtx) }
	m.OpenAt(image.Pt(790, 590))
	h.frame(draw)
	// Above and to the left of the pointer: the first item is there.
	h.click(image.Pt(700, 590-110+4+14))
	h.frame(draw)
	if i, ok := m.Chosen(); !ok || i != 0 {
		t.Errorf("the menu is not above and left of the corner: chose %d %v", i, ok)
	}
}
