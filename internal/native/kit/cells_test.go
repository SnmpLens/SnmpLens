package kit

import (
	"image"
	"testing"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

// Each cell is pressed by itself, and a hole is nothing to press.
func TestACellIsPressedByItself(t *testing.T) {
	h := newHarness(300) // three of 98 dp, and two gaps of 3
	c := new(Cells)
	cells := []Cell{{Label: "1"}, {}, {Label: "3"}, {Label: "4"}, {Label: "5", On: true}}
	draw := h.th.Cells(c, 3, cells).Layout
	if dims := h.frame(draw); dims.Size != image.Pt(300, 63) {
		t.Fatalf("two lines of 30 dp are %v", dims.Size)
	}
	for _, p := range []struct {
		at   image.Point
		cell int
		ok   bool
	}{
		{image.Pt(50, 15), 0, true}, {image.Pt(150, 15), 0, false}, {image.Pt(250, 15), 2, true}, {image.Pt(50, 45), 3, true},
		{image.Pt(150, 45), 4, true}, {image.Pt(250, 45), 0, false}, {image.Pt(99, 15), 0, false},
	} {
		h.click(p.at)
		if at, ok := c.Update(h.gtx); at != p.cell || ok != p.ok {
			t.Errorf("pressed at %v: cell %d, %v", p.at, at, ok)
		}
		h.frame(draw)
	}
	// Fewer of them: one that is no longer drawn is not read.
	h.frame(h.th.Cells(c, 3, cells[:1]).Layout)
	h.click(image.Pt(50, 45))
	if _, ok := c.Update(h.gtx); ok {
		t.Error("a cell that is gone is pressed")
	}
}

// They are one stop of the keyboard, at the one that is chosen, and the arrows go inside as they
// are drawn, over the holes.
func TestTheArrowsGoThroughTheCells(t *testing.T) {
	h := newHarness(300)
	c := new(Cells)
	var before, after widget.Clickable
	cells := []Cell{{Label: "1"}, {Label: "2"}, {Label: "3"}, {Label: "4"}, {}, {Label: "6", On: true}}
	draw := func(gtx C) D {
		defer h.th.Root(gtx).Pop()
		dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(h.th.Button(&before, Ghost, "Before").Layout),
			layout.Rigid(h.th.Cells(c, 3, cells).Layout),
			layout.Rigid(h.th.Button(&after, Ghost, "After").Layout))
		h.th.KeepKeyboard(gtx)
		return dims
	}
	press := func(name key.Name) {
		h.r.Queue(key.Event{Name: name, State: key.Press}, key.Event{Name: name, State: key.Release})
		h.frame(draw)
		h.frame(draw)
	}
	h.frame(draw)
	h.gtx.Execute(key.FocusCmd{Tag: &before})
	h.frame(draw)
	for _, p := range []struct {
		key  key.Name
		cell int
	}{{key.NameTab, 5}, {key.NameUpArrow, 2}, {key.NameLeftArrow, 1}, {key.NameLeftArrow, 0}, {key.NameDownArrow, 3}, {key.NameRightArrow, 5}} {
		if press(p.key); !h.gtx.Focused(c.At(p.cell)) {
			t.Fatalf("%s does not go to cell %d", p.key, p.cell)
		}
	}
	h.r.Queue(key.Event{Name: key.NameSpace, State: key.Press}, key.Event{Name: key.NameSpace, State: key.Release})
	if at, ok := c.Update(h.gtx); !ok || at != 5 {
		t.Errorf("Space presses %d, %v", at, ok)
	}
	if press(key.NameTab); !h.gtx.Focused(&after) {
		t.Error("Tab does not leave them")
	}
}

// What ends a field is pressed by itself, and the rest of the field is still the editor's.
func TestAButtonEndsAField(t *testing.T) {
	h := newHarness(300)
	var ed widget.Editor
	var btn widget.Clickable
	draw := func(gtx C) D {
		f := h.th.Field(&ed, "").Ending(h.th.IconButton(&btn, "calendar").Smaller().Layout)
		return f.Layout(gtx)
	}
	dims := h.frame(draw)
	h.click(image.Pt(dims.Size.X-16, dims.Size.Y/2))
	if !btn.Clicked(h.gtx) {
		t.Error("the button is not pressed")
	}
	h.frame(draw)
	if h.gtx.Focused(&ed) {
		t.Error("pressing it goes to the text")
	}
	h.click(image.Pt(20, dims.Size.Y/2))
	h.frame(draw)
	h.frame(draw)
	if btn.Clicked(h.gtx) || !h.gtx.Focused(&ed) {
		t.Error("pressing the text does not go to it")
	}
}
