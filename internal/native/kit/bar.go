package kit

import (
	"image"
	"image/color"
	"strconv"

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

// BarHeight is how high everything in a bar of one line is, and Bar what it is at
// the density chosen.
const BarHeight = unit.Dp(34)

func (th *Theme) Bar() unit.Dp {
	if th.compact {
		return 28
	}
	return BarHeight
}

// PanelButtonStyle opens a panel: what it is about, what is chosen in it in a
// quieter voice, how many, and what is wrong.
type PanelButtonStyle struct {
	called string
	th     *Theme
	click  *widget.Clickable
	Icon   string
	// Label may be left out where there is no room for it.
	Label string
	Value string
	Count int
	Alarm int
	Open  bool
}

func (th *Theme) PanelButton(click *widget.Clickable, icon, label string) PanelButtonStyle {
	return PanelButtonStyle{th: th, click: click, Icon: icon, Label: label}
}

// Called names one whose name there is no room to write.
func (b PanelButtonStyle) Called(name string) PanelButtonStyle  { b.called = name; return b }
func (b PanelButtonStyle) Saying(value string) PanelButtonStyle { b.Value = value; return b }
func (b PanelButtonStyle) Counting(n int) PanelButtonStyle      { b.Count = n; return b }
func (b PanelButtonStyle) Alarming(n int) PanelButtonStyle      { b.Alarm = n; return b }
func (b PanelButtonStyle) On(open bool) PanelButtonStyle        { b.Open = open; return b }

// Width is how wide it is, for a bar that decides what to leave out.
func (b PanelButtonStyle) Width(gtx C) int {
	m := op.Record(gtx.Ops)
	defer m.Stop()
	return b.content(gtx, b.th.C.Text, b.th.C.Muted).Size.X
}

func (b PanelButtonStyle) content(gtx C, fg, quiet color.NRGBA) D {
	gtx.Constraints.Min = image.Point{}
	size := unit.Sp(b.th.TextSize)
	var row []layout.FlexChild
	add := func(left unit.Dp, w layout.Widget) {
		row = append(row, layout.Rigid(func(gtx C) D { return layout.Inset{Left: left}.Layout(gtx, w) }))
	}
	add(0, func(gtx C) D { return icon.Layout(gtx, b.Icon, 15, fg) })
	if b.Label != "" {
		add(8, b.th.Label(size, fg, b.Label).Medium().Layout)
	}
	if b.Value != "" {
		add(8, b.th.Label(size, quiet, b.Value).Layout)
	}
	if b.Count > 0 {
		add(8, b.th.Label(size, fg, strconv.Itoa(b.Count)).Medium().Layout)
	}
	if b.Alarm > 0 {
		add(8, b.th.Badge(strconv.Itoa(b.Alarm)).WithState(StateBad).Layout)
	}
	add(8, func(gtx C) D { return icon.Layout(gtx, "chevron-down", 13, quiet) })
	return layout.Inset{Left: 12, Right: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
	})
}

func (b PanelButtonStyle) Layout(gtx C) D {
	return b.th.saying(gtx, func() a11y.Said {
		s := a11y.Said{Role: a11y.Button, Key: b.click, Name: b.Label, About: b.Value}
		s.State = a11y.Opens | a11y.Open.When(b.Open) | active(gtx.Focused(b.click))
		if s.Picture = b.called; b.called == "" {
			s.Picture = b.th.picture(b.Icon)
		}
		return s
	}, b.laid)
}

func (b PanelButtonStyle) laid(gtx C) D {
	c := b.th.C
	return b.click.Layout(gtx, func(gtx C) D {
		bg, border, fg, quiet := color.NRGBA{}, c.Border, c.Text, c.Muted
		switch {
		case b.Open:
			bg, border, fg, quiet = c.Fill, color.NRGBA{}, c.OnFill, c.OnFill
		case b.click.Hovered():
			bg, border = c.Cell, c.BorderHover
		}
		m := op.Record(gtx.Ops)
		dims := b.content(gtx, fg, quiet)
		call := m.Stop()
		size := image.Pt(dims.Size.X, max(dims.Size.Y, gtx.Dp(b.th.Bar())))
		r, radius := image.Rectangle{Max: size}, gtx.Dp(4)
		if bg.A > 0 {
			Fill(gtx, bg, r, radius)
		}
		if border.A > 0 {
			Outline(gtx, border, r, radius, gtx.Dp(1))
		}
		middle(gtx, call, dims.Size, size)
		if gtx.Focused(b.click) {
			FocusRing(gtx, b.th, size, radius)
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return D{Size: size}
	})
}

// middle draws what was recorded in the middle of a larger box.
func middle(gtx C, call op.CallOp, inner, outer image.Point) {
	defer op.Offset(outer.Sub(inner).Div(2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// fillHalf fills one half of a button cut in two: the corners of its own side
// alone are round.
func fillHalf(gtx C, col color.NRGBA, r image.Rectangle, radius int, left bool) {
	half := clip.RRect{Rect: r}
	if left {
		half.NW, half.SW = radius, radius
	} else {
		half.NE, half.SE = radius, radius
	}
	paint.FillShape(gtx.Ops, col, half.Op(gtx.Ops))
}
