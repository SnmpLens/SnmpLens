package kit

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// A panel stays open while what it holds is used. It closes on a press beside it, or on
// Escape; the bar it is under answers without closing it first.
func TestAPopoverStaysWhileItIsUsed(t *testing.T) {
	h := newHarness(800)
	var p Popover
	var on widget.Bool
	var chips Choice
	var other widget.Clickable
	bar := image.Rect(0, 0, 800, 34)
	pressed := false
	draw := func(gtx C) D {
		// Read before they are laid out, as a page reads them.
		on.Update(gtx)
		chips.Update(gtx)
		pressed = other.Clicked(gtx)
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(100, 34)}
		h.th.PanelButton(&other, "eye", "Other").Layout(g)
		h.th.Popover(&p, 300).Under(bar).Layout(gtx, image.Pt(100, 40),
			h.th.Entry(&on, "eye", "A switch").Switched(on.Value).Layout,
			h.th.Chips(&chips, "One", "Two"))
		return D{Size: gtx.Constraints.Max}
	}
	step := func(x, y int) {
		h.click(image.Pt(x, y))
		h.frame(draw)
	}
	h.frame(draw)
	step(200, 60)
	if on.Value {
		t.Fatal("what a closed panel holds answers")
	}
	p.Open()
	h.frame(draw)
	step(200, 60)
	if !on.Value || !p.IsOpen() {
		t.Errorf("the switch is %v, the panel open %v", on.Value, p.IsOpen())
	}
	step(170, 100)
	if chips.Selected != 1 || !p.IsOpen() {
		t.Errorf("chip %d, the panel open %v", chips.Selected, p.IsOpen())
	}
	step(20, 17)
	if !pressed || !p.IsOpen() {
		t.Error("the bar does not answer while a panel is open")
	}
	step(600, 300)
	if p.IsOpen() {
		t.Error("a press beside it leaves it open")
	}
	p.Open()
	h.frame(draw)
	h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame(draw)
	if p.IsOpen() {
		t.Error("Escape leaves it open")
	}
}

// It goes no further than the window, and what has no room in it scrolls.
func TestAPopoverIsHeldInTheRoomThereIs(t *testing.T) {
	h := newHarness(400)
	var p Popover
	var last widget.Clickable
	rows := make([]layout.Widget, 30)
	for i := range rows {
		rows[i] = h.th.PanelTitle("A title")
	}
	rows[29] = h.th.Entry(&last, "eye", "The last").Layout
	at := image.Point{}
	rows[0] = func(gtx C) D {
		at.X = gtx.Constraints.Max.X
		return D{Size: image.Pt(10, 10)}
	}
	draw := func(gtx C) D {
		h.th.Popover(&p, 300).High(200).Layout(gtx, image.Pt(350, 40), rows...)
		return D{Size: gtx.Constraints.Max}
	}
	p.Open()
	h.frame(draw)
	if at.X != 300-2*int(popoverPad) {
		t.Errorf("its rows are %d wide", at.X)
	}
	if p.list.Position.BeforeEnd != true || p.list.Position.Count >= len(rows) {
		t.Errorf("all of it is laid out: %+v", p.list.Position)
	}
	// Moved to the left to be whole: a press at its right end is inside.
	h.click(image.Pt(395, 100))
	h.frame(draw)
	if !p.IsOpen() {
		t.Error("it goes past the window")
	}
}

// A bar decides from the width of its buttons what to leave out, so it is the one they
// are drawn at.
func TestAPanelButtonIsAsWideAsItSays(t *testing.T) {
	h := newHarness(800)
	var c widget.Clickable
	for _, b := range []PanelButtonStyle{h.th.PanelButton(&c, "eye", ""), h.th.PanelButton(&c, "eye", "View").Saying("Site"),
		h.th.PanelButton(&c, "eye", "View").Counting(3), h.th.PanelButton(&c, "eye", "View").Alarming(12).On(true)} {
		var width int
		dims := h.frame(func(gtx C) D {
			width = b.Width(gtx)
			return b.Layout(gtx)
		})
		if dims.Size != image.Pt(width, int(BarHeight)) {
			t.Errorf("%q: %v, and it says %d", b.Label, dims.Size, width)
		}
	}
}

// What a line that is off holds is not pressed.
func TestAnEntryThatIsOff(t *testing.T) {
	h := newHarness(300)
	var c widget.Clickable
	for _, off := range []bool{true, false} {
		h.frame(h.th.Entry(&c, "eye", "A line").Saying("what it is").Off(off).Layout)
		h.click(image.Pt(50, 15))
		if c.Clicked(h.gtx) == off {
			t.Errorf("off %v and pressed %v", off, !off)
		}
	}
	// A switch says what it is by where its knob is.
	m := op.Record(h.gtx.Ops)
	if d := h.th.switchMark(true)(h.gtx); d.Size != image.Pt(32, 18) {
		t.Errorf("a switch of %v", d.Size)
	}
	m.Stop()
}
