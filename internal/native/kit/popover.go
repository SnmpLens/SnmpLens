package kit

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/a11y"
)

// Popover is the state of a panel opened under the button of a bar. What it holds
// stays there while it is used, unlike a menu's: a press anywhere else closes it,
// or Escape.
type Popover struct {
	open    bool
	outside int
	list    widget.List
}

func (p *Popover) Open()        { p.open, p.list.Position = true, layout.Position{} }
func (p *Popover) Close()       { p.open = false }
func (p *Popover) IsOpen() bool { return p.open }

// Update reads what closes it. Layout does too; Escape goes to who asks for it
// first in the frame, so a window that reads it for something else calls this
// before.
func (p *Popover) Update(gtx C) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &p.outside, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			p.open = false
		}
	}
	for p.open {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			p.open = false
		}
	}
}

// PopoverStyle draws a Popover.
type PopoverStyle struct {
	th    *Theme
	p     *Popover
	Width unit.Dp
	// Bar is what the presses are left to while it is open, from where it is laid
	// out: the bar its button is in, whose other buttons answer at once.
	Bar image.Rectangle
	// Room is how high it may be, in pixels: past it, what it holds scrolls.
	Room int
	// Inside keeps the whole of it in the height there is, wherever it is asked to be:
	// one opened where the pointer is, and under no bar.
	Inside bool
}

func (th *Theme) Popover(p *Popover, width unit.Dp) PopoverStyle {
	return PopoverStyle{th: th, p: p, Width: width}
}

func (s PopoverStyle) Under(bar image.Rectangle) PopoverStyle { s.Bar = bar; return s }
func (s PopoverStyle) High(room int) PopoverStyle             { s.Room = room; return s }
func (s PopoverStyle) Within() PopoverStyle                   { s.Inside = true; return s }

// popoverPad is around what it holds, whose lines have as much again of their own.
const popoverPad = unit.Dp(10)

// Layout draws the open panel at p, over everything else, and no further to the
// right than the room there is.
func (s PopoverStyle) Layout(gtx C, p image.Point, rows ...layout.Widget) {
	s.p.Update(gtx)
	if !s.p.open {
		return
	}
	m := op.Record(gtx.Ops)
	s.draw(gtx, p, rows)
	op.Defer(gtx.Ops, m.Stop())
}

func (s PopoverStyle) draw(gtx C, at image.Point, rows []layout.Widget) {
	c := s.th.C
	const far = 1 << 20
	for _, r := range []image.Rectangle{
		{Min: image.Pt(-far, -far), Max: image.Pt(far, s.Bar.Min.Y)},
		{Min: image.Pt(-far, s.Bar.Max.Y), Max: image.Pt(far, far)},
		{Min: image.Pt(-far, s.Bar.Min.Y), Max: image.Pt(s.Bar.Min.X, s.Bar.Max.Y)},
		{Min: image.Pt(s.Bar.Max.X, s.Bar.Min.Y), Max: image.Pt(far, s.Bar.Max.Y)},
	} {
		if r.Empty() {
			continue
		}
		area := clip.Rect(r).Push(gtx.Ops)
		event.Op(gtx.Ops, &s.p.outside)
		area.Pop()
	}
	room := s.Room
	if room <= 0 {
		room = gtx.Dp(560)
	}
	width := min(gtx.Dp(s.Width), gtx.Constraints.Max.X)
	at.X = max(min(at.X, gtx.Constraints.Max.X-width), 0)
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, room)}
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(popoverPad).Layout(g, func(gtx C) D {
		s.p.list.Axis = layout.Vertical
		list := material.List(s.th.Material(), &s.p.list)
		list.AnchorStrategy = material.Overlay
		return list.Layout(gtx, len(rows), func(gtx C, i int) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return rows[i](gtx)
		})
	})
	call := m.Stop()
	if s.Inside {
		at.Y = max(min(at.Y, gtx.Constraints.Max.Y-dims.Size.Y), 0)
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	radius := gtx.Dp(8)
	Fill(gtx, Wash(RGB(0), 0.12), r.Inset(-gtx.Dp(1)).Add(image.Pt(0, gtx.Dp(6))), radius)
	Fill(gtx, Wash(RGB(0), 0.18), r.Add(image.Pt(0, gtx.Dp(2))), radius)
	Fill(gtx, c.Card, r, radius)
	Outline(gtx, c.Border, r, radius, gtx.Dp(1))
	// It takes the pointer over the area that closes it.
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, s.p)
	area.Pop()
	s.th.keyboard.panel = s.p
	s.th.As(gtx, a11y.Said{Role: a11y.Group, Key: s.p}, func(gtx C) D {
		call.Add(gtx.Ops)
		return dims
	})
}

// PanelTitle is over a part of what a panel holds.
func (th *Theme) PanelTitle(s string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Left: entryPad, Right: entryPad, Top: 6, Bottom: 8}.Layout(gtx, th.Label(12, th.C.TextLight, s).Medium().Layout)
	}
}

// PanelPart lays out what is no line of a panel as wide as its lines' words.
func PanelPart(w layout.Widget) layout.Widget {
	return func(gtx C) D { return layout.Inset{Left: entryPad, Right: entryPad}.Layout(gtx, w) }
}

// PanelRule is a line between two parts of a panel.
func (th *Theme) PanelRule(gtx C) D {
	return layout.Inset{Left: entryPad, Right: entryPad, Top: 10, Bottom: 6}.Layout(gtx, th.Rule)
}
