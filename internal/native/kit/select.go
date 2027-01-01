package kit

import (
	"image"
	"image/color"
	"maps"

	"gioui.org/io/event"
	"gioui.org/io/key"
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

// Select is the state of a drop-down list, the webview's <select>: the option
// chosen, and whether its list is open.
type Select struct {
	Selected int
	open     bool
	button   widget.Clickable
	options  []*widget.Clickable // by pointer, as Choice's
	// outside is the tag of the area around the open list, a press on
	// which closes it.
	outside int
	changed bool
	// at is where the field is in the window, known when the list was
	// opened by the pointer (pressed holds the press until Layout reads
	// it); the list then opens upwards when there is more room there.
	at      image.Point
	placed  bool
	pressed *image.Point
	scroll  layout.List
	// barred are the options that cannot be chosen, as the last frame drew them.
	barred map[int]string
}

func (s *Select) option(i int) *widget.Clickable {
	for len(s.options) <= i {
		s.options = append(s.options, new(widget.Clickable))
	}
	return s.options[i]
}

// Open says whether its list is shown.
func (s *Select) Open() bool { return s.open }

// Close closes its list.
func (s *Select) Close() { s.open = false }

// Update reads the clicks and keys since the last frame and says whether the
// choice changed. n is how many options there are. Layout reads them too, so
// a page may call it before or not at all, and ask Changed after.
func (s *Select) Update(gtx C, n int) bool {
	s.update(gtx, n)
	return s.Changed()
}

// Changed says whether the choice changed since it was last asked.
func (s *Select) Changed() bool {
	changed := s.changed
	s.changed = false
	return changed
}

func (s *Select) update(gtx C, n int) {
	if s.button.Clicked(gtx) {
		s.open = !s.open
		// A click by the pointer ends the press it made now; one by the
		// keyboard leaves none, and the field's place unknown.
		h := s.button.History()
		s.placed, s.pressed = false, nil
		if l := len(h); s.open && l > 0 && h[l-1].End.Equal(gtx.Now) {
			p := h[l-1].Position
			s.pressed = &p
		}
		s.scroll.Position = layout.Position{}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.outside, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			s.open = false
		}
	}
	for i := 0; i < len(s.options) && i < n; i++ {
		if s.options[i].Clicked(gtx) {
			s.choose(i)
			s.open = false
		}
	}
	// Open, the list takes Escape whatever has the focus — a click does
	// not give it — before a dialog under it reads Escape as Cancel: Layout
	// runs before the window reads its own keys.
	for s.open {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			s.open = false
		}
	}
	// With the focus: the arrows move the choice, as a <select>'s do, and
	// Escape closes the list.
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &s.button, Name: key.NameUpArrow},
			key.Filter{Focus: &s.button, Name: key.NameDownArrow},
			key.Filter{Focus: &s.button, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameUpArrow:
			s.step(-1, n)
		case key.NameDownArrow:
			s.step(1, n)
		case key.NameEscape:
			s.open = false
		}
	}
}

// step chooses the option before or after, over those that cannot be.
func (s *Select) step(by, n int) {
	for i := s.Selected + by; i >= 0 && i < n; i += by {
		if _, no := s.barred[i]; !no {
			s.choose(i)
			return
		}
	}
}

// Choose chooses option i as a click on it does: the next Update says the
// choice changed.
func (s *Select) Choose(i int) { s.choose(i) }

func (s *Select) choose(i int) {
	if i != s.Selected {
		s.Selected, s.changed = i, true
	}
}

// SelectStyle draws a Select as a field holding the option chosen and a
// chevron; its list opens under it, over everything else.
type SelectStyle struct {
	th      *Theme
	s       *Select
	Options []string
	Width   unit.Dp
	// Disabled is a select drawn faded that takes no input: a protocol the
	// security level does not use.
	Disabled bool
	// Icon is before the option chosen.
	Icon string
	// InBar is as high as what stands in a bar of one line, and Halved the second
	// half of a button, whose list is as wide as it needs.
	InBar, Halved bool
	// Heads are written over some of the options, by the option they come before:
	// what those that follow are. Acts end the list, each done and none chosen.
	Heads map[int]string
	Acts  []SelectAct
	// Barred are the options that cannot be chosen, by their place, with why: drawn
	// faded, and passed over by the arrows. One may be the option chosen already.
	Barred map[int]string
	// Name is what is chosen with it, for a screen reader: the option alone does not say.
	// One with its name written beside it has it from there.
	Name string
}

// SelectAct is what a list offers to do beside its options: "New map". The page reads
// its click, and closes the list.
type SelectAct struct {
	Click       *widget.Clickable
	Icon, Label string
}

func (th *Theme) Select(s *Select, options ...string) SelectStyle {
	return SelectStyle{th: th, s: s, Options: options}
}

func (st SelectStyle) Called(name string) SelectStyle { st.Name = name; return st }
func (st SelectStyle) Wide(w unit.Dp) SelectStyle     { st.Width = w; return st }
func (st SelectStyle) Off(disabled bool) SelectStyle  { st.Disabled = disabled; return st }
func (st SelectStyle) WithIcon(n string) SelectStyle  { st.Icon = n; return st }
func (st SelectStyle) Tall() SelectStyle              { st.InBar = true; return st }
func (st SelectStyle) Half() SelectStyle              { st.Halved = true; return st }

// Under writes a heading before option i, and Ending ends the list with what it offers
// to do.
func (st SelectStyle) Under(i int, head string) SelectStyle {
	heads := map[int]string{i: head}
	maps.Copy(heads, st.Heads)
	st.Heads = heads
	return st
}

func (st SelectStyle) Without(barred map[int]string) SelectStyle { st.Barred = barred; return st }

func (st SelectStyle) Ending(acts ...SelectAct) SelectStyle { st.Acts = acts; return st }

func (st SelectStyle) Layout(gtx C) D {
	s := st.s
	if st.Disabled {
		gtx = gtx.Disabled()
		s.open = false
		defer paint.PushOpacity(gtx.Ops, 0.5).Pop()
	}
	s.barred = st.Barred
	s.update(gtx, len(st.Options))
	if s.pressed != nil {
		// The press the root saw is this one: none can come between a
		// press and its release.
		s.at, s.placed, s.pressed = st.th.pressAt.Sub(*s.pressed), true, nil
	}
	if st.Width > 0 {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(st.Width))
	}
	label := ""
	if s.Selected >= 0 && s.Selected < len(st.Options) {
		label = st.Options[s.Selected]
	}
	dims := st.field(gtx, &s.button, s.open, label)
	if s.open {
		// Drawn after everything else, wherever the select sits: the list
		// covers what is under it, and a click anywhere else closes it.
		m := op.Record(gtx.Ops)
		st.list(gtx, dims.Size)
		op.Defer(gtx.Ops, m.Stop())
	}
	return dims
}

// field is the field: what is chosen, and the chevron that says there is more.
func (st SelectStyle) field(gtx C, click *widget.Clickable, open bool, label string) D {
	return st.th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Combo, Key: click, Name: st.Name, Value: label,
			State: a11y.Opens | a11y.Open.When(open) | a11y.Off.When(st.Disabled) | active(gtx.Focused(click))}
	}, func(gtx C) D { return st.drawn(gtx, click, open, label) })
}

func (st SelectStyle) drawn(gtx C, click *widget.Clickable, open bool, label string) D {
	c := st.th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	gtx.Constraints.Min.Y = 0
	size := unit.Sp(st.th.TextSize - 1)
	return pressed(gtx, click, st.Disabled, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 10, Right: 8, Top: st.th.Pad(7), Bottom: st.th.Pad(7)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			shown := st.th.Label(size, c.Text, label)
			if st.Halved {
				shown = shown.Medium()
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if st.Icon == "" {
						return D{}
					}
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, st.Icon, 14, c.TextLight) })
				}),
				layout.Flexed(1, shown.Layout),
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "chevron-down", 14, c.Muted) }),
			)
		})
		call := m.Stop()
		inner := dims.Size
		if st.InBar {
			dims.Size.Y = max(dims.Size.Y, gtx.Dp(st.th.Bar()))
		}
		r := image.Rectangle{Max: dims.Size}
		border := c.Border
		if open || gtx.Focused(click) {
			border = c.Accent
		} else if click.Hovered() && !st.Disabled {
			border = c.BorderHover
		}
		if st.Halved {
			bg := c.Control
			if open || click.Hovered() && !st.Disabled {
				bg = c.ControlHover
			}
			fillHalf(gtx, bg, r, gtx.Dp(4), false)
			Fill(gtx, c.Bg, image.Rect(0, 0, gtx.Dp(1), r.Max.Y), 0)
			if gtx.Focused(click) {
				FocusRing(gtx, st.th, r.Max, gtx.Dp(4))
			}
		} else {
			Fill(gtx, c.Bg, r, gtx.Dp(4))
			Outline(gtx, border, r, gtx.Dp(4), gtx.Dp(1))
		}
		middle(gtx, call, inner, dims.Size)
		if !st.Disabled {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return dims
	})
}

// Opener is a field drawn as a Select's that opens what the page draws: a list with more
// to it than options.
func (th *Theme) Opener(click *widget.Clickable, open bool, label string) OpenerStyle {
	return OpenerStyle{st: SelectStyle{th: th}, click: click, open: open, label: label}
}

type OpenerStyle struct {
	st    SelectStyle
	click *widget.Clickable
	open  bool
	label string
}

func (o OpenerStyle) Wide(w unit.Dp) OpenerStyle     { o.st.Width = w; return o }
func (o OpenerStyle) Called(name string) OpenerStyle { o.st.Name = name; return o }
func (o OpenerStyle) Tall() OpenerStyle              { o.st.InBar = true; return o }
func (o OpenerStyle) WithIcon(n string) OpenerStyle  { o.st.Icon = n; return o }

func (o OpenerStyle) Layout(gtx C) D {
	if o.st.Width > 0 {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(o.st.Width))
	}
	return o.st.field(gtx, o.click, o.open, o.label)
}

// row is a line of the list, with an icon before it or a mark at its end.
func (st SelectStyle) row(gtx C, click *widget.Clickable, label, glyph string, fg color.NRGBA, mark string) D {
	c := st.th.C
	return click.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 8, Right: 8, Top: st.th.Pad(6), Bottom: st.th.Pad(6)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if glyph == "" {
						return D{}
					}
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 14, fg) })
				}),
				layout.Flexed(1, st.th.Label(unit.Sp(st.th.TextSize-1), fg, label).Layout),
				layout.Rigid(func(gtx C) D {
					if mark == "" {
						return D{}
					}
					return icon.Layout(gtx, mark, 14, c.Accent)
				}),
			)
		})
		call := m.Stop()
		if click.Hovered() {
			Fill(gtx, c.Hover(), image.Rectangle{Max: dims.Size}, gtx.Dp(4))
		}
		call.Add(gtx.Ops)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// barred is an option that cannot be chosen, and why.
func (st SelectStyle) barred(gtx C, label, why string) D {
	return layout.Inset{Left: 8, Right: 8, Top: st.th.Pad(6), Bottom: st.th.Pad(6)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(st.th.Label(unit.Sp(st.th.TextSize-1), st.th.C.Muted, label).Layout),
			layout.Rigid(st.th.Label(11, st.th.C.Muted, why).Wrapped(3).Layout))
	})
}

func (st SelectStyle) list(gtx C, field image.Point) {
	c := st.th.C
	s := st.s
	// Not a Clickable: its area would be clipped to the size it returns.
	far := 1 << 20
	around := clip.Rect{Min: image.Pt(-far, -far), Max: image.Pt(far, far)}.Push(gtx.Ops)
	event.Op(gtx.Ops, &s.outside)
	around.Pop()
	gap, margin := gtx.Dp(2), gtx.Dp(8)
	height := gtx.Dp(320)
	below, above := 0, 0
	win := st.th.window
	if s.placed && win.Y > 0 {
		below = win.Y - (s.at.Y + field.Y + gap + margin)
		above = s.at.Y - gap - margin
		height = max(min(height, max(below, above)), field.Y)
	}
	wide := field.X
	if st.Halved {
		wide = max(wide, gtx.Dp(130))
	}
	gtx.Constraints = layout.Constraints{Min: image.Pt(wide, 0), Max: image.Pt(wide, height)}
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(4).Layout(gtx, func(gtx C) D {
		s.scroll.Axis = layout.Vertical
		return s.scroll.Layout(gtx, len(st.Options)+len(st.Acts), func(gtx C, i int) D {
			if i >= len(st.Options) {
				a := st.Acts[i-len(st.Options)]
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if i > len(st.Options) {
							return D{}
						}
						return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, st.th.Rule)
					}),
					layout.Rigid(func(gtx C) D { return st.row(gtx, a.Click, a.Label, a.Icon, c.Accent, "") }))
			}
			fg, mark := c.Text, ""
			if i == s.Selected {
				fg, mark = c.Accent, "check"
			}
			row := func(gtx C) D {
				return st.th.As(gtx, a11y.Said{Role: a11y.Option, Key: s.option(i), Name: st.Options[i],
					State: a11y.Selects | a11y.Selected.When(i == s.Selected), Place: a11y.Place{At: i + 1, Of: len(st.Options)}},
					func(gtx C) D { return st.row(gtx, s.option(i), st.Options[i], "", fg, mark) })
			}
			if why, no := st.Barred[i]; no {
				row = func(gtx C) D { return st.barred(gtx, st.Options[i], why) }
			}
			head := st.Heads[i]
			if head == "" {
				return row(gtx)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if i == 0 {
						return D{}
					}
					return layout.Inset{Top: 4, Bottom: 2}.Layout(gtx, st.th.Rule)
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 8, Right: 8, Top: 6, Bottom: 2}.Layout(gtx, st.th.Label(12, c.Muted, head).Layout)
				}),
				layout.Rigid(row))
		})
	})
	call := m.Stop()
	// Under the field, or over it when there is more room above, as a
	// native list opens.
	y := field.Y + gap
	if s.placed && dims.Size.Y > below && above > below {
		y = -gap - dims.Size.Y
	}
	defer op.Offset(image.Pt(field.X-wide, y)).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	Fill(gtx, Wash(RGB(0), 0.15), r.Add(image.Pt(0, gtx.Dp(2))), gtx.Dp(6))
	Fill(gtx, c.Card, r, gtx.Dp(6))
	Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	// The list takes the pointer over the area that closes it.
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, s)
	area.Pop()
	name := st.Name
	if name == "" && s.Selected >= 0 && s.Selected < len(st.Options) {
		name = st.Options[s.Selected]
	}
	st.th.As(gtx, a11y.Said{Role: a11y.List, Key: s, Name: name}, func(gtx C) D {
		call.Add(gtx.Ops)
		return dims
	})
}
