package kit

import (
	"gioui.org/f32"
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// LabelStyle is text, on one line unless it says otherwise, cut with an
// ellipsis where it does not fit.
type LabelStyle struct {
	th       *Theme
	Text     string
	Size     unit.Sp
	Colour   color.NRGBA
	Weight   font.Weight
	Face     font.Typeface
	Align    text.Alignment
	MaxLines int
}

// Label is a line of text in the interface's face.
func (th *Theme) Label(size unit.Sp, col color.NRGBA, s string) LabelStyle {
	return LabelStyle{th: th, Text: s, Size: size, Colour: col, Face: Typeface, MaxLines: 1}
}

// Body is a line of body text in the text colour.
func (th *Theme) Body(s string) LabelStyle {
	return th.Label(unit.Sp(th.TextSize), th.C.Text, s)
}

// Code is a line in the monospace: an OID, a value, an identifier.
func (th *Theme) Code(size unit.Sp, col color.NRGBA, s string) LabelStyle {
	l := th.Label(size, col, s)
	l.Face = Mono
	return l
}

// Bold is the weight the stylesheet calls bold, Inter's SemiBold: the
// heaviest face of Inter embedded. It asks for 700 and not for SemiBold's 600,
// which draws the same Latin, because 700 is the weight most of the system's
// fonts have, and the search Gio falls back to takes no other (faces.go).
func (l LabelStyle) Bold() LabelStyle { l.Weight = font.Bold; return l }

// Medium and Wrapped return the label changed.
func (l LabelStyle) Medium() LabelStyle { l.Weight = font.Medium; return l }
func (l LabelStyle) Wrapped(lines int) LabelStyle {
	l.MaxLines = lines
	return l
}
func (l LabelStyle) Aligned(a text.Alignment) LabelStyle { l.Align = a; return l }

func (l LabelStyle) Layout(gtx C) D {
	face := l.th.FaceFor(l.Face, l.Text)
	if face == l.Face {
		return l.in(gtx, face)
	}
	return l.th.onLine(gtx, l.Face, l.Size, l.MaxLines == 1, func(gtx C) D { return l.in(gtx, face) })
}

// in lays the text out in a typeface.
func (l LabelStyle) in(gtx C, face font.Typeface) D {
	w := widget.Label{Alignment: l.Align, MaxLines: l.MaxLines, Truncator: "…"}
	return w.Layout(gtx, l.th.Shaper, font.Font{Typeface: face, Weight: l.Weight}, l.Size, l.Text, colourOp(gtx, l.Colour))
}

// onLine lays out w, text the system's fonts may draw, on the line face makes:
// its first baseline where face's is and, when it is one line, as tall. A
// font's own line may be half as tall again, and all of it below the text:
// left to it, the text sat above the middle of a row grown for it.
func (th *Theme) onLine(gtx C, face font.Typeface, size unit.Sp, one bool, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	line := LabelStyle{th: th, Text: "0", Size: size, MaxLines: 1}.in(gtx, face)
	m.Stop()
	m = op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()

	base := line.Size.Y - line.Baseline
	up := base - (dims.Size.Y - dims.Baseline)
	t := op.Offset(image.Pt(0, up)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	t.Pop()
	dims.Size.Y += up
	if one {
		dims.Size.Y = line.Size.Y
	}
	dims.Size = gtx.Constraints.Constrain(dims.Size)
	dims.Baseline = dims.Size.Y - base
	return dims
}

// colourOp is the material text is painted with.
func colourOp(gtx C, col color.NRGBA) op.CallOp {
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: col}.Add(gtx.Ops)
	return m.Stop()
}

// Fill paints a rectangle, rounded by r.
func Fill(gtx C, col color.NRGBA, r image.Rectangle, radius int) {
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(r, radius).Op(gtx.Ops))
}

// Outline strokes a rectangle's edge, rounded by r, inside it.
func Outline(gtx C, col color.NRGBA, r image.Rectangle, radius int, width int) {
	// Two edges, one going round and the other back, and what is between them
	// filled: asked to stroke, Gio works the outline out again at every frame.
	half := float32(width) / 2
	x0, y0, x1, y1 := float32(r.Min.X), float32(r.Min.Y), float32(r.Max.X), float32(r.Max.Y)
	round := min(float32(radius), (x1-x0)/2, (y1-y0)/2)
	var p clip.Path
	p.Begin(gtx.Ops)
	roundEdge(&p, x0-half, y0-half, x1+half, y1+half, round+half, false)
	if x1-x0 > 2*half && y1-y0 > 2*half {
		roundEdge(&p, x0+half, y0+half, x1-half, y1-half, max(round-half, 0), true)
	}
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: p.End()}.Op())
}

// roundEdge is a rectangle's edge with rounded corners, clockwise or back.
func roundEdge(p *clip.Path, x0, y0, x1, y1, r float32, back bool) {
	const c = 1 - 0.55228475 // how far from the corner the curve is held
	k := r * c
	at := f32.Pt
	type side struct{ from, to, near, far, end f32.Point }
	sides := [4]side{
		{at(x0+r, y0), at(x1-r, y0), at(x1-k, y0), at(x1, y0+k), at(x1, y0+r)},
		{at(x1, y0+r), at(x1, y1-r), at(x1, y1-k), at(x1-k, y1), at(x1-r, y1)},
		{at(x1-r, y1), at(x0+r, y1), at(x0+k, y1), at(x0, y1-k), at(x0, y1-r)},
		{at(x0, y1-r), at(x0, y0+r), at(x0, y0+k), at(x0+k, y0), at(x0+r, y0)},
	}
	p.MoveTo(sides[0].from)
	if !back {
		for _, s := range sides {
			p.LineTo(s.to)
			if r > 0 {
				p.CubeTo(s.near, s.far, s.end)
			}
		}
	} else {
		for i := 3; i >= 0; i-- {
			s := sides[i]
			if r > 0 {
				p.CubeTo(s.far, s.near, s.to)
			}
			p.LineTo(s.from)
		}
	}
	p.Close()
}

// FocusRing is drawn around what has the keyboard's focus: the accent, two dp
// outside the control, as the webview's :focus-visible outline.
func FocusRing(gtx C, th *Theme, size image.Point, radius int) {
	o := gtx.Dp(2)
	r := image.Rect(-o, -o, size.X+o, size.Y+o)
	Outline(gtx, th.C.Accent, r, radius+o, gtx.Dp(2))
}

// Mark is a state's square mark, like the LED beside a switch's port: square,
// so that it reads as an indicator and not as a bullet.
func (th *Theme) Mark(gtx C, col color.NRGBA, side unit.Dp) D {
	s := gtx.Dp(side)
	Fill(gtx, col, image.Rect(0, 0, s, s), gtx.Dp(1))
	return D{Size: image.Pt(s, s)}
}

// Stated is a mark beside the word that says the same: never colour alone.
func (th *Theme) Stated(gtx C, state State, word string, size unit.Sp) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return th.Mark(gtx, th.C.Kind(state), unit.Dp(float32(size)*0.6)) }),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, th.Label(size, th.C.Muted, word).Layout)
		}),
	)
}

// BadgeStyle is a count on a pill: a tab's traps, a button's targets.
type BadgeStyle struct {
	th    *Theme
	Text  string
	State State // StateValue fills with the accent, the others with their colour
}

func (th *Theme) Badge(s string) BadgeStyle { return BadgeStyle{th: th, Text: s, State: StateValue} }

// WithState draws the badge in a state's colour: the Events tab's count of
// what is not acknowledged.
func (b BadgeStyle) WithState(s State) BadgeStyle { b.State = s; return b }

func (b BadgeStyle) Layout(gtx C) D {
	bg, fg := b.th.C.Fill, b.th.C.OnFill
	if b.State != StateValue {
		bg, fg = b.th.C.Kind(b.State), b.th.C.OnStatus
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6), Top: unit.Dp(1), Bottom: unit.Dp(1)}.Layout(gtx,
		b.th.Label(11, fg, b.Text).Bold().Layout)
	call := m.Stop()
	if dims.Size.X < dims.Size.Y {
		// A narrow figure is a circle, not a sliver of a pill.
		dims.Size.X = dims.Size.Y
	}
	Fill(gtx, bg, image.Rectangle{Max: dims.Size}, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}

// Card is a panel: the lighter background, a border, rounded.
func (th *Theme) Card(gtx C, pad unit.Dp, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(pad).Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	Fill(gtx, th.C.Card, r, gtx.Dp(6))
	Outline(gtx, th.C.Border, r, gtx.Dp(6), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// CardPiece is the part of a card a piece of it draws, when a card is laid out
// in pieces so that a list lays out only the pieces on screen.
type CardPiece int

const (
	CardTop CardPiece = iota
	CardMiddle
	CardBottom
)

// CardPart is a piece of a Card: its part of the fill and the border, rounded
// at the card's own corners alone, and the card's padding on the edges it has.
// The pieces of one card, one under another, draw what Card draws.
func (th *Theme) CardPart(gtx C, pad unit.Dp, piece CardPiece, w layout.Widget) D {
	in := layout.Inset{Left: pad, Right: pad}
	switch piece {
	case CardTop:
		in.Top = pad
	case CardBottom:
		in.Bottom = pad
	}
	m := op.Record(gtx.Ops)
	dims := in.Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	radius, edge := gtx.Dp(6), gtx.Dp(1)
	// The card's rectangle carried past the edges the piece shares with the
	// next, then cut at them: the corners there, and the border across, are
	// the whole card's and not this piece's.
	whole, cut := r, image.Rect(-edge, 0, r.Max.X+edge, r.Max.Y)
	if piece != CardTop {
		whole.Min.Y -= 2 * radius
	} else {
		cut.Min.Y -= edge
	}
	if piece != CardBottom {
		whole.Max.Y += 2 * radius
	} else {
		cut.Max.Y += edge
	}
	c := clip.Rect(cut).Push(gtx.Ops)
	Fill(gtx, th.C.Card, whole, radius)
	Outline(gtx, th.C.Border, whole, radius, edge)
	c.Pop()
	call.Add(gtx.Ops)
	return dims
}

// Rule is a horizontal line across the width given.
func (th *Theme) Rule(gtx C) D {
	h := gtx.Dp(1)
	paint.FillShape(gtx.Ops, th.C.Border, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())
	return D{Size: image.Pt(gtx.Constraints.Max.X, h)}
}

// Tag is a word on a tint of its own colour, the webview's .type-badge and
// .access-badge: what kind of thing something is, where a Badge is a count.
func (th *Theme) Tag(gtx C, col color.NRGBA, s string) D {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 7, Right: 7, Top: 2, Bottom: 2}.Layout(gtx, th.Label(11, col, s).Bold().Layout)
	call := m.Stop()
	Fill(gtx, Wash(col, 0.2), image.Rectangle{Max: dims.Size}, gtx.Dp(3))
	call.Add(gtx.Ops)
	return dims
}
