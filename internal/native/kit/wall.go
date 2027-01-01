package kit

import (
	"image"
	"image/color"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/native/a11y"
)

// WallCell is one of the many of a wall: a port of a switch, an outlet.
type WallCell struct {
	Text string
	// Tone is how it is, and Hollow one with nothing in it.
	Tone   State
	Hollow bool
}

// WallStyle is a line of small numbered squares, coloured by how each is, of
// which one is chosen. Several lines may share a Choice: From is which of its
// options the first square is.
type WallStyle struct {
	th     *Theme
	choice *Choice
	From   int
	Cells  []WallCell
}

func (th *Theme) Wall(c *Choice, from int, cells []WallCell) WallStyle {
	return WallStyle{th: th, choice: c, From: from, Cells: cells}
}

// per is how many squares go on a row where there is room for so many: 24 or 12 when
// they do not all fit, as a device has them on its front.
func (s WallStyle) per(room int) int {
	for _, n := range []int{len(s.Cells), 24, 12} {
		if n > 0 && n <= room {
			return n
		}
	}
	return max(1, room)
}

func (s WallStyle) Layout(gtx C) D {
	c := s.th.C
	size, gap := image.Pt(gtx.Dp(24), gtx.Dp(22)), gtx.Dp(3)
	per := s.per((gtx.Constraints.Max.X + gap) / (size.X + gap))
	if len(s.Cells) > 0 {
		s.th.group(s.choice, s.From, len(s.Cells), per)
	}
	for i, cell := range s.Cells {
		at := image.Pt(i%per*(size.X+gap), i/per*(size.Y+gap))
		click := s.choice.click(s.From + i)
		tone := c.Kind(cell.Tone)
		bg, line, fg := Mix(tone, c.Card, 0.28), tone, c.Text
		if cell.Hollow {
			bg, line, fg = color.NRGBA{}, c.Border, c.Muted
		}
		if click.Hovered() {
			line = c.Accent
		}
		st := op.Offset(at).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(size)
		square := func(gtx C) D {
			box := image.Rectangle{Max: size}
			if bg.A > 0 {
				Fill(gtx, bg, box, gtx.Dp(4))
			}
			width := gtx.Dp(1)
			if s.choice.Selected == s.From+i || gtx.Focused(click) {
				line, width = c.Accent, gtx.Dp(2)
			}
			Outline(gtx, line, box, gtx.Dp(4), width)
			layout.Center.Layout(gtx, s.th.Code(11, fg, cell.Text).Layout)
			pointer.CursorPointer.Add(gtx.Ops)
			return D{Size: size}
		}
		s.th.saying(g, func() a11y.Said { return s.choice.said(g, s.From+i, len(s.Cells), a11y.Option, cell.Text) },
			func(gtx C) D { return click.Layout(gtx, square) })
		st.Pop()
	}
	if len(s.Cells) == 0 {
		return D{}
	}
	rows, wide := (len(s.Cells)-1)/per+1, min(per, len(s.Cells))
	return D{Size: image.Pt(wide*(size.X+gap)-gap, rows*(size.Y+gap)-gap)}
}
