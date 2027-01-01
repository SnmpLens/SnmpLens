package native

import (
	"image"
	"image/color"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
)

// edged is a part of the window whose width a person sets by the line on its
// edge, App.svelte's resize handle: the MIB panel, the two sides of the Targets
// window. Dragged, or moved by the arrows once it has the focus; pressed twice,
// it takes the width it had before anybody touched it.
type edged struct {
	// width is what the person made it, 0 until they did.
	width unit.Dp
	// resize is the handle; drawnAt is the width, in pixels, the part had when
	// the handle was last drawn, and grab how far from that edge the pointer
	// took it.
	resize  gesture.Drag
	drawnAt int
	grab    float32
	// pressed is when the handle was last pressed, and still whether it has
	// not been moved since.
	pressed time.Duration
	still   bool
	// least and most are what it is between, for whoever is told of it.
	least, most unit.Dp
}

// widthIn is the part's width where there are max pixels for it: what it was
// made or standard, never more than the room.
func (p *edged) widthIn(gtx C, standard unit.Dp, max int) int {
	w := p.width
	if w == 0 {
		w = standard
	}
	return min(gtx.Dp(w), max)
}

// update reads the handle before the part is measured, so that this frame draws
// the width it sets: between least and most, and room, what the window has for
// it. atEnd is a part at the right of the window, whose handle is on its left.
//
// A pointer's position comes in coordinates that do not move as the handle
// does: the width is where the pointer is, less how far from the edge it took
// the handle. Adding each frame's distance from the press to the width instead
// counts every move again on the next frame, and the panel ran to its bounds
// well ahead of the pointer.
func (p *edged) update(gtx C, standard, least, most, room unit.Dp, atEnd bool) {
	way := float32(1)
	if atEnd {
		way = -1
	}
	p.least, p.most = least, max(least, min(most, room))
	set := func(w unit.Dp) { p.width = max(least, min(most, room, w)) }
	for {
		ev, ok := p.resize.Update(gtx.Metric, gtx.Source, gesture.Horizontal)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: &p.resize})
			if p.still && ev.Time-p.pressed < 300*time.Millisecond {
				p.width, p.still, p.drawnAt = 0, false, gtx.Dp(standard)
			} else {
				p.still, p.pressed = true, ev.Time
			}
			p.grab = way*ev.Position.X - float32(p.drawnAt)
		case pointer.Drag:
			p.still = false
			set(unit.Dp((way*ev.Position.X - p.grab) / gtx.Metric.PxPerDp))
		}
	}
	cur := unit.Dp(float32(p.drawnAt) / gtx.Metric.PxPerDp)
	if p.drawnAt == 0 {
		cur = standard
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: &p.resize},
			key.Filter{Focus: &p.resize, Name: key.NameLeftArrow, Optional: key.ModShift},
			key.Filter{Focus: &p.resize, Name: key.NameRightArrow, Optional: key.ModShift},
			key.Filter{Focus: &p.resize, Name: key.NameHome},
			key.Filter{Focus: &p.resize, Name: key.NameEnd},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		step := unit.Dp(10 * way)
		if e.Modifiers.Contain(key.ModShift) {
			step *= 5
		}
		switch e.Name {
		case key.NameLeftArrow:
			set(cur - step)
		case key.NameRightArrow:
			set(cur + step)
		case key.NameHome:
			set(least)
		case key.NameEnd:
			set(most)
		}
		cur = p.width
	}
}

// handleWidth is how wide the part of an edge that takes the pointer is.
const handleWidth unit.Dp = 8

// handle draws .resize-handle over area, its bar at x, and takes the pointer
// there; width is the part's, as it is drawn.
func (p *edged) handle(gtx C, th *kit.Theme, area image.Rectangle, x, width int) {
	c := th.C
	p.bar(gtx, th, kit.Mix(c.Border, c.Card, 0.5), area, x, width)
}

func (p *edged) bar(gtx C, th *kit.Theme, col color.NRGBA, area image.Rectangle, x, width int) {
	p.drawnAt = width
	now := gtx.Metric.PxToDp(width)
	th.Grip(gtx, &p.resize, "move-horizontal", float64(p.least), float64(p.most), float64(now), area, func() {
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		p.resize.Add(gtx.Ops)
		event.Op(gtx.Ops, &p.resize)
		pointer.CursorColResize.Add(gtx.Ops)
	})
	// .resize-handle-inner: a short bar, the border's colour at half, the
	// accent's while it is held or focused.
	h := gtx.Dp(60)
	if p.resize.Dragging() || gtx.Focused(&p.resize) {
		col, h = th.C.Accent, gtx.Dp(100)
	}
	mid := (area.Min.Y + area.Max.Y) / 2
	kit.Fill(gtx, col, image.Rect(x, mid-h/2, x+gtx.Dp(3), mid+h/2), gtx.Dp(2))
}

// between draws the handle over the line at x between two parts of a page
// height tall: brighter than the line it is on, or nothing would say it moves.
func (p *edged) between(gtx C, th *kit.Theme, x, height, width int) {
	left := x - gtx.Dp(2)
	p.bar(gtx, th, th.C.BorderHover, image.Rect(left, 0, left+gtx.Dp(handleWidth), height), x-gtx.Dp(1), width)
}
