package kit

import (
	"image"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
)

// TipDelay is how long the pointer rests on something before its tip shows,
// as a browser waits before a title attribute's.
const TipDelay = 500 * time.Millisecond

// Tip is the state of a tooltip: what the webview says in a title attribute.
type Tip struct {
	hovered bool
	pressed bool // since the last press, until the pointer leaves
	since   time.Time
	local   image.Point // the pointer, in the widget's coordinates
}

// Showing says whether the tip is drawn.
func (t *Tip) Showing(now time.Time) bool {
	return t.hovered && !t.pressed && now.Sub(t.since) >= TipDelay
}

// TipStyle draws a widget and, once the pointer has rested on it, its tip.
type TipStyle struct {
	th   *Theme
	t    *Tip
	Text string
}

func (th *Theme) Tip(t *Tip, text string) TipStyle { return TipStyle{th: th, t: t, Text: text} }

// Layout draws w, and the tip over everything else when it is due. The tip
// opens under the pointer, inside the window: Root says where the pointer is
// in it, and the difference with where it is in w is where w is.
func (s TipStyle) Layout(gtx C, w layout.Widget) D {
	if s.th.used.hears && s.Text != "" {
		drawn := w
		w = func(gtx C) D { return s.th.Named(gtx, s.Text, drawn) }
	}
	t := s.t
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: t, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel | pointer.Press})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Enter, pointer.Move:
			if !t.hovered {
				t.hovered, t.since = true, gtx.Now
			}
			t.local = e.Position.Round()
		case pointer.Press:
			t.pressed = true
		default:
			t.hovered, t.pressed = false, false
		}
	}
	// The widget is drawn inside the tip's area, so that its own handlers
	// are below the tip's and both see the pointer.
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	event.Op(gtx.Ops, t)
	call.Add(gtx.Ops)
	area.Pop()

	if s.Text == "" || !t.hovered || t.pressed {
		return dims
	}
	if !t.Showing(gtx.Now) {
		gtx.Execute(op.InvalidateCmd{At: t.since.Add(TipDelay)})
		return dims
	}
	s.draw(gtx)
	return dims
}

// Of is w with its tip, to be laid out later.
func (s TipStyle) Of(w layout.Widget) layout.Widget {
	return func(gtx C) D { return s.Layout(gtx, w) }
}

func (s TipStyle) draw(gtx C) {
	c, win := s.th.C, s.th.window
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(min(gtx.Dp(320), max(win.X, gtx.Dp(80))), gtx.Dp(400))}
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 8, Right: 8, Top: 5, Bottom: 5}.Layout(g, s.th.Label(unit.Sp(s.th.TextSize-2), c.Text, s.Text).Wrapped(6).Layout)
	call := rec.Stop()

	// Under the pointer, turned back above it or from the side it would
	// cross; in the window's coordinates, then in the widget's.
	origin := s.th.pointerAt.Sub(s.t.local)
	p := s.th.pointerAt.Add(image.Pt(0, gtx.Dp(20)))
	if win != (image.Point{}) {
		if p.X+dims.Size.X > win.X {
			p.X = max(0, win.X-dims.Size.X-gtx.Dp(4))
		}
		if p.Y+dims.Size.Y > win.Y {
			p.Y = max(0, s.th.pointerAt.Y-dims.Size.Y-gtx.Dp(6))
		}
	}
	m := op.Record(gtx.Ops)
	off := op.Offset(p.Sub(origin)).Push(gtx.Ops)
	r := image.Rectangle{Max: dims.Size}
	Fill(gtx, Wash(RGB(0), 0.18), r.Add(image.Pt(0, gtx.Dp(2))), gtx.Dp(5))
	Fill(gtx, c.Card, r, gtx.Dp(5))
	Outline(gtx, c.Border, r, gtx.Dp(5), gtx.Dp(1))
	call.Add(gtx.Ops)
	off.Pop()
	op.Defer(gtx.Ops, m.Stop())
}
