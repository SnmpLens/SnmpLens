package kit

import (
	"image"
	"image/color"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
)

// entryPad is on either side of a line of a panel.
const entryPad = unit.Dp(8)

// EntryStyle is a line of a panel, pressed as a whole: what it does, what that is
// in a quieter voice, and at its end whether it is on, or how many there are.
type EntryStyle struct {
	th    *Theme
	click Pressed
	Icon  string
	Label string
	Hint  string
	End   layout.Widget
	// Disabled is a line drawn faded that takes no input.
	Disabled bool
	// Tint is the icon's colour when it says something, a state.
	Tint color.NRGBA
	// Lighted is the line the keyboard is on, and Current the one shown already.
	Lighted, Current bool
	field            event.Tag
	moved            bool
	switched         a11y.State
}

func (th *Theme) Entry(click Pressed, icon, label string) EntryStyle {
	return EntryStyle{th: th, click: click, Icon: icon, Label: label}
}

func (e EntryStyle) Saying(hint string) EntryStyle     { e.Hint = hint; return e }
func (e EntryStyle) Ending(w layout.Widget) EntryStyle { e.End = w; return e }
func (e EntryStyle) Off(disabled bool) EntryStyle      { e.Disabled = disabled; return e }
func (e EntryStyle) Lit(on bool) EntryStyle            { e.Lighted = on; return e }

// From is the field whose arrows choose the line that is lit: the keyboard stays there, and
// moved says that it was asked to go to a line.
func (e EntryStyle) From(field event.Tag, moved bool) EntryStyle {
	e.field, e.moved = field, moved
	return e
}

func (e EntryStyle) Here(on bool) EntryStyle         { e.Current = on; return e }
func (e EntryStyle) Tinted(c color.NRGBA) EntryStyle { e.Tint = c; return e }
func (e EntryStyle) Switched(on bool) EntryStyle {
	e.switched = a11y.Ticks | a11y.Ticked.When(on)
	return e.Ending(e.th.switchMark(on))
}

func (e EntryStyle) Layout(gtx C) D {
	if e.field != nil {
		e.th.inner(e.click)
	}
	return e.th.saying(gtx, func() a11y.Said {
		s := a11y.Said{Role: a11y.Button, Key: e.click, Name: e.Label, About: e.Hint}
		s.State = e.switched | a11y.Off.When(e.Disabled) | active(e.Lighted && (e.field == nil || e.moved && gtx.Focused(e.field)) || gtx.Focused(e.click)) | a11y.Selected.When(e.Current)
		if e.switched != 0 {
			s.Role = a11y.Toggle
		}
		return s
	}, e.laid)
}

func (e EntryStyle) laid(gtx C) D {
	if e.Disabled {
		defer paint.PushOpacity(gtx.Ops, 0.5).Pop()
	}
	c := e.th.C
	fg, glyph := c.Text, c.TextLight
	if e.Current {
		fg, glyph = c.Accent, c.Accent
	}
	if e.Tint.A != 0 {
		glyph = e.Tint
	}
	return pressed(gtx, e.click, e.Disabled, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: entryPad, Right: entryPad, Top: e.th.Pad(7), Bottom: e.th.Pad(7)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if e.Icon == "" {
						return D{}
					}
					return layout.Inset{Right: 10}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, e.Icon, 16, glyph) })
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(e.th.Label(unit.Sp(e.th.TextSize-1), fg, e.Label).Medium().Wrapped(2).Layout),
						layout.Rigid(func(gtx C) D {
							if e.Hint == "" {
								return D{}
							}
							if e.Tint.A != 0 { // what it says matters more than its name
								return e.th.Label(13, c.TextLight, e.Hint).Wrapped(4).Layout(gtx)
							}
							return e.th.Label(12, c.Muted, e.Hint).Wrapped(3).Layout(gtx)
						}))
				}),
				layout.Rigid(func(gtx C) D {
					if e.End == nil {
						return D{}
					}
					return layout.Inset{Left: 12}.Layout(gtx, e.End)
				}))
		})
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		if (e.click.Hovered() || e.Lighted) && !e.Disabled {
			Fill(gtx, c.Hover(), r, gtx.Dp(6))
		}
		call.Add(gtx.Ops)
		if gtx.Focused(e.click) {
			FocusRing(gtx, e.th, dims.Size, gtx.Dp(6))
		}
		if !e.Disabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return dims
	})
}

// Lit draws w as a line of a list, washed when it is under the pointer.
func (th *Theme) Lit(gtx C, on bool, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	if on {
		Fill(gtx, th.C.Hover(), image.Rectangle{Max: dims.Size}, gtx.Dp(4))
	}
	call.Add(gtx.Ops)
	return dims
}

// switchMark is what says that something is on, or not: a knob at one end.
func (th *Theme) switchMark(on bool) layout.Widget {
	return func(gtx C) D {
		c := th.C
		size := image.Pt(gtx.Dp(32), gtx.Dp(18))
		track, knob, x := c.ControlHover, c.TextLight, 0
		if on {
			track, knob, x = c.Fill, c.OnFill, size.X-size.Y
		}
		Fill(gtx, track, image.Rectangle{Max: size}, size.Y/2)
		in := gtx.Dp(3)
		at := image.Rect(x+in, in, x+size.Y-in, size.Y-in)
		paint.FillShape(gtx.Ops, knob, clip.Ellipse(at).Op(gtx.Ops))
		return D{Size: size}
	}
}

// ChipStyle is one of several ways to have something, filled when it is the one.
type ChipStyle struct {
	th     *Theme
	click  *widget.Clickable
	Label  string
	Icon   string
	Active bool
	stays  bool
}

func (th *Theme) Chip(click *widget.Clickable, label string) ChipStyle {
	return ChipStyle{th: th, click: click, Label: label}
}

func (s ChipStyle) On(active bool) ChipStyle       { s.Active, s.stays = active, true; return s }
func (s ChipStyle) WithIcon(name string) ChipStyle { s.Icon = name; return s }

func (s ChipStyle) Layout(gtx C) D {
	return s.th.saying(gtx, func() a11y.Said {
		out := a11y.Said{Role: a11y.Button, Key: s.click, Name: s.Label, State: active(gtx.Focused(s.click))}
		if s.stays {
			out.Role, out.State = a11y.Toggle, out.State|a11y.Ticks|a11y.Ticked.When(s.Active)
		}
		return out
	}, s.laid)
}

func (s ChipStyle) laid(gtx C) D {
	c := s.th.C
	return s.click.Layout(gtx, func(gtx C) D {
		fg := c.Text
		if s.Active {
			fg = c.OnFill
		}
		m := op.Record(gtx.Ops)
		gtx.Constraints.Min = image.Point{}
		dims := layout.Inset{Left: 11, Right: 11, Top: s.th.Pad(5), Bottom: s.th.Pad(5)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if s.Icon == "" {
						return D{}
					}
					return layout.Inset{Right: 5}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, s.Icon, 13, fg) })
				}),
				layout.Rigid(s.th.Label(13, fg, s.Label).Medium().Layout))
		})
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		round := dims.Size.Y / 2
		switch {
		case s.Active:
			Fill(gtx, c.Fill, r, round)
		case s.click.Hovered():
			Fill(gtx, c.Hover(), r, round)
			Outline(gtx, c.BorderHover, r, round, gtx.Dp(1))
		default:
			Outline(gtx, c.Border, r, round, gtx.Dp(1))
		}
		call.Add(gtx.Ops)
		if gtx.Focused(s.click) {
			FocusRing(gtx, s.th, dims.Size, round)
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// Chips are the options of a choice, as chips on as many rows as they need.
func (th *Theme) Chips(c *Choice, options ...string) layout.Widget {
	return func(gtx C) D {
		th.group(c, 0, len(options), 0)
		chips := make([]func(C) D, len(options))
		for i, label := range options {
			chips[i] = th.Chip(c.click(i), label).On(c.Selected == i).Layout
		}
		return Flow(gtx, 6, chips...)
	}
}
