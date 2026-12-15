package kit

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/widget"
)

func (h *harness) move(at image.Point) {
	h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(at.X), float32(at.Y))})
}

// A tip shows once the pointer has rested on its widget, not at once, never
// after a press, and the widget under it is still pressed.
func TestATipWaitsForThePointerToRest(t *testing.T) {
	h := newHarness(400)
	var tip Tip
	var click widget.Clickable
	start := time.Unix(1000, 0)
	h.gtx.Now = start
	draw := func(gtx C) D {
		defer h.th.Root(gtx).Pop()
		return h.th.Tip(&tip, "Ask with the target's own identifiers").Layout(gtx, h.th.Button(&click, Secondary, "Test").Layout)
	}
	h.frame(draw)
	h.move(image.Pt(10, 10))
	h.frame(draw)
	if !tip.hovered || tip.Showing(h.gtx.Now) {
		t.Fatalf("at once: hovered %v, showing %v", tip.hovered, tip.Showing(h.gtx.Now))
	}
	h.gtx.Now = start.Add(TipDelay)
	h.frame(draw)
	if !tip.Showing(h.gtx.Now) {
		t.Fatal("not shown after the delay")
	}
	if h.th.pointerAt != image.Pt(10, 10) || tip.local != image.Pt(10, 10) {
		t.Errorf("the pointer is at %v in the window and %v in the widget", h.th.pointerAt, tip.local)
	}
	h.click(image.Pt(10, 10))
	if !click.Clicked(h.gtx) {
		t.Error("the button under the tip was not pressed")
	}
	h.frame(draw)
	if tip.Showing(h.gtx.Now) {
		t.Error("still shown after a press")
	}
	h.move(image.Pt(390, 500))
	h.frame(draw)
	if tip.hovered {
		t.Error("still hovered once the pointer left")
	}
}
