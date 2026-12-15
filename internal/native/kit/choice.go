package kit

import (
	"image"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
)

// Choice is the state of a set of mutually exclusive options: a segmented
// control's or a tab bar's.
type Choice struct {
	Selected int
	clicks   []widget.Clickable
}

// click is option i's clickable, made as the options are laid out.
func (c *Choice) click(i int) *widget.Clickable {
	for len(c.clicks) <= i {
		c.clicks = append(c.clicks, widget.Clickable{})
	}
	return &c.clicks[i]
}

// Update says whether an option was chosen since the last frame. Called
// before the options are laid out, as every Gio widget's Update.
func (c *Choice) Update(gtx C) bool {
	changed := false
	for i := range c.clicks {
		if c.clicks[i].Clicked(gtx) && c.Selected != i {
			c.Selected, changed = i, true
		}
	}
	return changed
}

// SegmentedStyle is a row of options of which one is on, as the header's
// v1 / v2c / v3.
type SegmentedStyle struct {
	th      *Theme
	choice  *Choice
	Options []string
}

func (th *Theme) Segmented(c *Choice, options ...string) SegmentedStyle {
	return SegmentedStyle{th: th, choice: c, Options: options}
}

func (s SegmentedStyle) Layout(gtx C) D {
	c := s.th.C
	m := op.Record(gtx.Ops)
	children := make([]layout.FlexChild, len(s.Options))
	for i, label := range s.Options {
		children[i] = layout.Rigid(func(gtx C) D {
			click := s.choice.click(i)
			return click.Layout(gtx, func(gtx C) D {
				on := s.choice.Selected == i
				fg := c.Muted
				lm := op.Record(gtx.Ops)
				dims := layout.Inset{Left: 10, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
					if on {
						fg = c.OnFill
					} else if click.Hovered() {
						fg = c.Text
					}
					return s.th.Label(12, fg, label).Medium().Layout(gtx)
				})
				call := lm.Stop()
				if on {
					Fill(gtx, c.Fill, image.Rectangle{Max: dims.Size}, gtx.Dp(3))
				}
				call.Add(gtx.Ops)
				if gtx.Focused(click) {
					FocusRing(gtx, s.th, dims.Size, gtx.Dp(3))
				}
				pointer.CursorPointer.Add(gtx.Ops)
				return dims
			})
		})
	}
	dims := layout.UniformInset(2).Layout(gtx, func(gtx C) D { return layout.Flex{}.Layout(gtx, children...) })
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	Fill(gtx, c.Bg, r, gtx.Dp(5))
	Outline(gtx, c.Border, r, gtx.Dp(5), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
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
}

// TabsStyle is the row of tabs under the header, wrapped onto a second row
// when the window is too narrow for one, as the webview's flex-wrap does.
type TabsStyle struct {
	th     *Theme
	choice *Choice
	Tabs   []Tab
}

func (th *Theme) Tabs(c *Choice, tabs []Tab) TabsStyle {
	return TabsStyle{th: th, choice: c, Tabs: tabs}
}

func (t TabsStyle) Layout(gtx C) D {
	c := t.th.C
	// Each tab is measured, then placed: a flow, filling a row before the next.
	type placed struct {
		call op.CallOp
		size image.Point
	}
	tabs := make([]placed, len(t.Tabs))
	for i, tab := range t.Tabs {
		m := op.Record(gtx.Ops)
		g := gtx
		g.Constraints.Min = image.Point{}
		dims := t.tab(g, i, tab)
		tabs[i] = placed{m.Stop(), dims.Size}
	}
	width := gtx.Constraints.Max.X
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

func (t TabsStyle) tab(gtx C, i int, tab Tab) D {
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
		dims := layout.Inset{Left: 14, Right: 14, Top: 9, Bottom: 10}.Layout(gtx, func(gtx C) D {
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
}

func (th *Theme) Checkbox(b *widget.Bool, label string) CheckboxStyle {
	return CheckboxStyle{th: th, b: b, Label: label}
}

func (cb CheckboxStyle) Layout(gtx C) D {
	c := cb.th.C
	return cb.b.Layout(gtx, func(gtx C) D {
		dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				s := gtx.Dp(16)
				r := image.Rect(0, 0, s, s)
				if cb.b.Value {
					Fill(gtx, c.Fill, r, gtx.Dp(3))
					var p clip.Path
					p.Begin(gtx.Ops)
					p.MoveTo(f32.Pt(float32(s)*0.24, float32(s)*0.52))
					p.LineTo(f32.Pt(float32(s)*0.42, float32(s)*0.7))
					p.LineTo(f32.Pt(float32(s)*0.76, float32(s)*0.32))
					paint.FillShape(gtx.Ops, c.OnFill, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(2))}.Op())
				} else {
					Fill(gtx, c.Bg, r, gtx.Dp(3))
					border := c.BorderHover
					if cb.b.Hovered() {
						border = c.Accent
					}
					Outline(gtx, border, r, gtx.Dp(3), gtx.Dp(1))
				}
				if gtx.Focused(cb.b) {
					FocusRing(gtx, cb.th, r.Max, gtx.Dp(3))
				}
				return D{Size: r.Max}
			}),
			layout.Rigid(func(gtx C) D {
				if cb.Label == "" {
					return D{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, cb.th.Body(cb.Label).Layout)
			}),
		)
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}
