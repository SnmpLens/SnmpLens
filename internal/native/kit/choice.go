package kit

import (
	"cmp"
	"image"
	"image/color"

	"gioui.org/f32"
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

// Choice is the state of a set of mutually exclusive options: a segmented
// control's or a tab bar's.
type Choice struct {
	Selected int
	// Pointers, since a clickable's address is its tag: one held by value
	// in a slice that grows moves, and the clicks on it go nowhere.
	clicks []*widget.Clickable
	// again says that the option already chosen was pressed, at the last Update.
	again bool
	// row scrolls a Nav laid across.
	row widget.List
}

// click is option i's clickable, made as the options are laid out.
func (c *Choice) click(i int) *widget.Clickable {
	for len(c.clicks) <= i {
		c.clicks = append(c.clicks, new(widget.Clickable))
	}
	return c.clicks[i]
}

// Option is option i's clickable, for whoever presses it as the keyboard
// does: a test, which must go through the clicks the way a person does.
func (c *Choice) Option(i int) *widget.Clickable { return c.click(i) }

// Update says whether an option was chosen since the last frame. Called
// before the options are laid out, as every Gio widget's Update.
func (c *Choice) Update(gtx C) bool {
	changed := false
	c.again = false
	for i := range c.clicks {
		if !c.clicks[i].Clicked(gtx) {
			continue
		}
		if c.Selected == i {
			c.again = true
		} else {
			c.Selected, changed = i, true
		}
	}
	return changed
}

// Again says whether the last Update read a press on the option that was the one already.
func (c *Choice) Again() bool { return c.again }

// SegmentedStyle is a row of options of which one is on, as the header's
// v1 / v2c / v3 and the settings' theme switch.
type SegmentedStyle struct {
	name    string
	th      *Theme
	choice  *Choice
	Options []string
	// Icons go before the labels, one per option.
	Icons []string
	// Stretch shares the width it is given between the options, as the
	// theme switch's flex: 1 does.
	Stretch bool
	// Disabled draws it faded, and it takes no input.
	Disabled bool
	// Fill is behind the option chosen, the accent when it is not given.
	Fill color.NRGBA
	// Barred are the options that cannot be chosen, by their place: drawn faded. The
	// page says why.
	Barred map[int]string
}

func (th *Theme) Segmented(c *Choice, options ...string) SegmentedStyle {
	return SegmentedStyle{th: th, choice: c, Options: options}
}

func (s SegmentedStyle) WithIcons(names ...string) SegmentedStyle { s.Icons = names; return s }

// Called names what is chosen among, for a screen reader.
func (s SegmentedStyle) Called(name string) SegmentedStyle   { s.name = name; return s }
func (s SegmentedStyle) Filled(c color.NRGBA) SegmentedStyle { s.Fill = c; return s }

func (s SegmentedStyle) Stretched() SegmentedStyle        { s.Stretch = true; return s }
func (s SegmentedStyle) Off(disabled bool) SegmentedStyle { s.Disabled = disabled; return s }

func (s SegmentedStyle) Without(barred map[int]string) SegmentedStyle { s.Barred = barred; return s }

// said is what option i of several is, whichever way they are drawn.
func (c *Choice) said(gtx C, i, of int, role a11y.Role, name string) a11y.Said {
	on := c.Selected == i
	s := a11y.Said{Role: role, Key: c.click(i), Name: name, Place: a11y.Place{At: i + 1, Of: of}}
	s.State = a11y.Selects | a11y.Selected.When(on) | active(gtx.Focused(c.click(i)))
	return s
}

// off says that option i takes no input.
func (s SegmentedStyle) off(i int) bool {
	_, no := s.Barred[i]
	return no || s.Disabled
}

// Layout draws App.svelte's .version-switcher: a bordered group, a line
// between two options, the chosen one filled.
func (s SegmentedStyle) Layout(gtx C) D {
	s.th.group(s.choice, 0, len(s.Options), 0)
	return s.th.As(gtx, a11y.Said{Role: a11y.List, Key: s.choice, Name: s.name}, s.laid)
}

func (s SegmentedStyle) laid(gtx C) D {
	if s.Disabled {
		defer paint.PushOpacity(gtx.Ops, 0.5).Pop()
	}
	c := s.th.C
	type placed struct {
		call  op.CallOp
		size  image.Point
		click *widget.Clickable
		on    bool
	}
	opts := make([]placed, len(s.Options))
	h := 0
	measure := func(side unit.Dp, icons []string) (wide int) {
		h, wide = 0, gtx.Dp(1)
		for i, label := range s.Options {
			click := s.choice.click(i)
			on := s.choice.Selected == i
			fg := c.Muted
			if on {
				fg = c.OnFill
			} else if click.Hovered() && !s.off(i) {
				fg = c.Text
			}
			if s.off(i) && !s.Disabled {
				fg.A /= 2
			}
			m := op.Record(gtx.Ops)
			g := gtx
			g.Constraints.Min = image.Point{}
			pad := s.th.Pad(5)
			if s.Stretch {
				pad = s.th.Pad(9)
			}
			dims := layout.Inset{Left: side, Right: side, Top: pad, Bottom: pad}.Layout(g, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if i >= len(icons) || icons[i] == "" {
							return D{}
						}
						return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, icons[i], 15, fg) })
					}),
					layout.Rigid(s.th.Label(12, fg, label).Bold().Layout),
				)
			})
			opts[i] = placed{m.Stop(), dims.Size, click, on}
			h, wide = max(h, dims.Size.Y), wide+dims.Size.X+gtx.Dp(1)
		}
		return wide
	}
	// Where there is little room the names matter more than what is before and between them.
	if room := gtx.Constraints.Max.X; measure(12, s.Icons) > room && !s.Stretch && measure(12, nil) > room {
		measure(6, nil)
	}
	line := gtx.Dp(1)
	if s.Stretch && len(opts) > 0 {
		// Each option the same share of the width, its content centred.
		share := (gtx.Constraints.Max.X - (len(opts)+1)*line) / len(opts)
		for i := range opts {
			if extra := share - opts[i].size.X; extra > 0 {
				m := op.Record(gtx.Ops)
				st := op.Offset(image.Pt(extra/2, 0)).Push(gtx.Ops)
				opts[i].call.Add(gtx.Ops)
				st.Pop()
				opts[i].call, opts[i].size.X = m.Stop(), share
			}
		}
	}
	x := line
	m := op.Record(gtx.Ops)
	for i, o := range opts {
		size := image.Pt(o.size.X, h)
		st := op.Offset(image.Pt(x, line)).Push(gtx.Ops)
		option := func(gtx C) D {
			switch {
			case o.on:
				fill := c.Fill
				if s.Fill.A > 0 {
					fill = s.Fill
				}
				if s.off(i) && !s.Disabled {
					fill.A /= 2
				}
				paint.FillShape(gtx.Ops, fill, clip.Rect{Max: size}.Op())
			case o.click.Hovered() && !s.off(i):
				paint.FillShape(gtx.Ops, c.Hover(), clip.Rect{Max: size}.Op())
			}
			lo := op.Offset(image.Pt(0, (h-o.size.Y)/2)).Push(gtx.Ops)
			o.call.Add(gtx.Ops)
			lo.Pop()
			if gtx.Focused(o.click) {
				Outline(gtx, c.Accent, image.Rectangle{Max: size}, 0, gtx.Dp(2))
			}
			if !s.off(i) {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			return D{Size: size}
		}
		s.th.saying(gtx, func() a11y.Said {
			out := s.choice.said(gtx, i, len(opts), a11y.Option, s.Options[i])
			out.State |= a11y.Off.When(s.off(i))
			out.About = s.Barred[i]
			return out
		}, func(gtx C) D { return pressed(gtx, o.click, s.off(i), option) })
		st.Pop()
		x += o.size.X
		if i < len(opts)-1 {
			paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(x, line), Max: image.Pt(x+line, line+h)}.Op())
			x += line
		}
	}
	inner := m.Stop()
	size := image.Pt(x+line, h+2*line)
	r := image.Rectangle{Max: size}
	radius := gtx.Dp(6)
	// The options are cut to the group's rounded corners.
	cut := clip.UniformRRect(r, radius).Push(gtx.Ops)
	inner.Add(gtx.Ops)
	cut.Pop()
	Outline(gtx, c.Border, r, radius, line)
	return D{Size: size}
}

// Tab is one tab of a TabsStyle.
type Tab struct {
	Label string
	Icon  string
	// Badge is a count beside the label, in the accent's fill, or in
	// BadgeState's colour when it is set (StateBad for what is unacknowledged).
	Badge      string
	BadgeState State
	// Live draws the dot the webview shows on a tab whose work runs on.
	Live bool
	// Hint is the shortcut's figure, Ctrl+Hint.
	Hint string
	// Opens says that the tab shows a list when it is pressed again.
	Opens bool
}

// TabsStyle is the row of tabs under the header. When they do not fit in one
// row the shortcut hints go first, then the tabs wrap onto a second row, as
// the webview's flex-wrap does.
type TabsStyle struct {
	name   string
	th     *Theme
	choice *Choice
	Tabs   []Tab
}

func (th *Theme) Tabs(c *Choice, tabs []Tab) TabsStyle {
	return TabsStyle{th: th, choice: c, Tabs: tabs}
}

func (t TabsStyle) Called(name string) TabsStyle { t.name = name; return t }

func (t TabsStyle) Layout(gtx C) D {
	t.th.group(t.choice, 0, len(t.Tabs), 0)
	return t.th.As(gtx, a11y.Said{Role: a11y.TabList, Key: t.choice, Name: t.name}, t.laid)
}

func (t TabsStyle) laid(gtx C) D {
	c := t.th.C
	// Each tab is measured, then placed: a flow, filling a row before the next.
	type placed struct {
		call op.CallOp
		size image.Point
	}
	width := gtx.Constraints.Max.X
	g := gtx
	g.Constraints.Min = image.Point{}
	hints := t.natural(g, true) <= width
	tabs := make([]placed, len(t.Tabs))
	for i, tab := range t.Tabs {
		if !hints {
			tab.Hint = ""
		}
		m := op.Record(gtx.Ops)
		dims := t.tab(g, i, tab)
		tabs[i] = placed{m.Stop(), dims.Size}
	}
	x, y, rowH := 0, 0, 0
	for _, p := range tabs {
		if x > 0 && x+p.size.X > width {
			x, y = 0, y+rowH
			rowH = 0
		}
		st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		p.call.Add(gtx.Ops)
		st.Pop()
		x += p.size.X
		if p.size.Y > rowH {
			rowH = p.size.Y
		}
	}
	h := y + rowH
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, h-gtx.Dp(1)), Max: image.Pt(width, h)}.Op())
	return D{Size: image.Pt(width, h)}
}

// natural is the width of the tabs in one row, with or without their hints;
// what is drawn to measure it is thrown away.
func (t TabsStyle) natural(gtx C, hints bool) int {
	m := op.Record(gtx.Ops)
	defer m.Stop()
	w := 0
	for i, tab := range t.Tabs {
		if !hints {
			tab.Hint = ""
		}
		w += t.content(gtx, tab, t.choice.Selected == i, t.th.C.Muted).Size.X
	}
	return w
}

func (t TabsStyle) tab(gtx C, i int, tab Tab) D {
	return t.th.saying(gtx, func() a11y.Said {
		s := t.choice.said(gtx, i, len(t.Tabs), a11y.Tab, tab.Label)
		s.About = tab.Badge
		return s
	}, func(gtx C) D { return t.one(gtx, i, tab) })
}

func (t TabsStyle) one(gtx C, i int, tab Tab) D {
	c := t.th.C
	click := t.choice.click(i)
	return click.Layout(gtx, func(gtx C) D {
		on := t.choice.Selected == i
		fg := c.Muted
		if on {
			fg = c.Text
		} else if click.Hovered() {
			fg = c.TextLight
		}
		dims := t.content(gtx, tab, on, fg)
		if on {
			h := gtx.Dp(2)
			paint.FillShape(gtx.Ops, c.Accent, clip.Rect{Min: image.Pt(0, dims.Size.Y-h), Max: dims.Size}.Op())
		}
		if gtx.Focused(click) {
			FocusRing(gtx, t.th, dims.Size, gtx.Dp(3))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// content is what a tab shows: its icon, its label, its badge, its dot and
// its hint.
func (t TabsStyle) content(gtx C, tab Tab, on bool, fg color.NRGBA) D {
	c := t.th.C
	return layout.Inset{Left: 14, Right: 14, Top: t.th.Pad(9), Bottom: t.th.Pad(10)}.Layout(gtx, func(gtx C) D {
		var row []layout.FlexChild
		if tab.Icon != "" {
			row = append(row,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, tab.Icon, 15, fg) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout))
		}
		label := t.th.Label(unit.Sp(t.th.TextSize), fg, tab.Label).Medium()
		if on {
			label = label.Bold()
		}
		row = append(row, layout.Rigid(label.Layout))
		if tab.Opens {
			row = append(row, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 5}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "chevron-down", 12, c.Muted) })
			}))
		}
		if tab.Badge != "" {
			row = append(row, layout.Rigid(func(gtx C) D {
				state := tab.BadgeState
				if state == StateUnknown {
					state = StateValue
				}
				return layout.Inset{Left: 6}.Layout(gtx, BadgeStyle{th: t.th, Text: tab.Badge, State: state}.Layout)
			}))
		}
		if tab.Live {
			row = append(row, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return t.th.Mark(gtx, c.Good, 6) })
			}))
		}
		if tab.Hint != "" {
			row = append(row, layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 7}.Layout(gtx, func(gtx C) D { return t.hint(gtx, tab.Hint) })
			}))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
	})
}

// hint is a shortcut's figure in a small key cap.
func (t TabsStyle) hint(gtx C, s string) D {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 4, Right: 4}.Layout(gtx, t.th.Label(10, t.th.C.Muted, s).Layout)
	call := m.Stop()
	Outline(gtx, t.th.C.Border, image.Rectangle{Max: dims.Size}, gtx.Dp(3), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// CheckboxStyle is a box ticked or not, and its label.
type CheckboxStyle struct {
	th    *Theme
	b     *widget.Bool
	Label string
	// Disabled draws it faded, and it takes no input.
	Disabled bool
	name     string
}

// Called names a box whose label is drawn by whoever lays it out.
func (cb CheckboxStyle) Called(name string) CheckboxStyle { cb.name = name; return cb }

func (th *Theme) Checkbox(b *widget.Bool, label string) CheckboxStyle {
	return CheckboxStyle{th: th, b: b, Label: label}
}

func (cb CheckboxStyle) Off(disabled bool) CheckboxStyle { cb.Disabled = disabled; return cb }

func (cb CheckboxStyle) Layout(gtx C) D {
	return cb.th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Checkbox, Key: cb.b, Name: cmp.Or(cb.name, cb.Label),
			State: a11y.Ticks | a11y.Ticked.When(cb.b.Value) | a11y.Off.When(cb.Disabled) | active(gtx.Focused(cb.b))}
	}, cb.laid)
}

func (cb CheckboxStyle) laid(gtx C) D {
	if cb.Disabled {
		defer paint.PushOpacity(gtx.Ops, 0.5).Pop()
	}
	return pressed(gtx, cb.b, cb.Disabled, func(gtx C) D {
		dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				state := boxEmpty
				if cb.b.Value {
					state = boxTicked
				}
				d := cb.th.box(gtx, state, cb.b.Hovered() && !cb.Disabled)
				if gtx.Focused(cb.b) {
					FocusRing(gtx, cb.th, d.Size, gtx.Dp(3))
				}
				return d
			}),
			layout.Rigid(func(gtx C) D {
				if cb.Label == "" {
					return D{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, cb.th.Body(cb.Label).Wrapped(4).Layout)
			}),
		)
		if !cb.Disabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return dims
	})
}

// boxState is what a box to tick holds: nothing, a tick, or a dash for some of
// what it stands for.
type boxState int

const (
	boxEmpty boxState = iota
	boxTicked
	boxSome
)

// box is a checkbox's box.
func (th *Theme) box(gtx C, state boxState, hovered bool) D {
	c := th.C
	s := gtx.Dp(16)
	r := image.Rect(0, 0, s, s)
	at := func(x, y float32) f32.Point { return f32.Pt(float32(s)*x, float32(s)*y) }
	var p clip.Path
	switch state {
	case boxTicked:
		Fill(gtx, c.Fill, r, gtx.Dp(3))
		p.Begin(gtx.Ops)
		p.MoveTo(at(0.24, 0.52))
		p.LineTo(at(0.42, 0.7))
		p.LineTo(at(0.76, 0.32))
	case boxSome:
		Fill(gtx, c.Fill, r, gtx.Dp(3))
		p.Begin(gtx.Ops)
		p.MoveTo(at(0.26, 0.5))
		p.LineTo(at(0.74, 0.5))
	default:
		Fill(gtx, c.Bg, r, gtx.Dp(3))
		border := c.BorderHover
		if hovered {
			border = c.Accent
		}
		Outline(gtx, border, r, gtx.Dp(3), gtx.Dp(1))
		return D{Size: r.Max}
	}
	paint.FillShape(gtx.Ops, c.OnFill, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(2))}.Op())
	return D{Size: r.Max}
}
