package kit

import (
	"image"
	"strings"

	"gioui.org/font"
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

// FieldStyle is a text field: Gio's editor in a bordered box, with what to
// type shown while it is empty, an icon before it, and the accent's border
// while it has the focus.
type FieldStyle struct {
	name        string
	th          *Theme
	ed          *widget.Editor
	Placeholder string
	Icon        string
	// Mono sets what is typed in the monospace: an OID, an address.
	Mono bool
	// Invalid draws the border in the error colour.
	Invalid bool
	Width   unit.Dp
	// Lines is how many lines a field of several shows at least; 0 is a
	// field of one.
	Lines int
	// Disabled draws it faded, and it takes no input.
	Disabled bool
	// Settled is one to read and to copy from, which is not theirs to change.
	Settled bool
	// Said is at its end, about what is typed: how many it finds.
	Said string
	// InBar is as high as what stands in a bar of one line.
	InBar bool
	// End is a button at its very end, which helps with what is typed.
	End layout.Widget
}

// Field is a one-line text field over ed, which keeps what is typed.
func (th *Theme) Field(ed *widget.Editor, placeholder string) FieldStyle {
	ed.SingleLine = true
	return FieldStyle{th: th, ed: ed, Placeholder: placeholder}
}

func (f FieldStyle) WithIcon(name string) FieldStyle   { f.Icon = name; return f }
func (f FieldStyle) Code() FieldStyle                  { f.Mono = true; return f }
func (f FieldStyle) Wrong(bad bool) FieldStyle         { f.Invalid = bad; return f }
func (f FieldStyle) Wide(w unit.Dp) FieldStyle         { f.Width = w; return f }
func (f FieldStyle) Off(disabled bool) FieldStyle      { f.Disabled = disabled; return f.shut() }
func (f FieldStyle) Fixed(on bool) FieldStyle          { f.Settled = on; return f.shut() }
func (f FieldStyle) Saying(s string) FieldStyle        { f.Said = s; return f }
func (f FieldStyle) Tall() FieldStyle                  { f.InBar = true; return f }
func (f FieldStyle) Ending(w layout.Widget) FieldStyle { f.End = w; return f }

// shut has the editor take nothing that is typed while it is off or settled, whoever
// reads its events.
func (f FieldStyle) shut() FieldStyle { f.ed.ReadOnly = f.Disabled || f.Settled; return f }

// Rows makes it a field of several lines, the webview's <textarea>, showing
// at least n of them; Enter starts a new line.
func (f FieldStyle) Rows(n int) FieldStyle {
	f.ed.SingleLine, f.Lines = false, n
	return f
}

// Called names the field for a screen reader, where nothing written beside it does.
func (f FieldStyle) Called(name string) FieldStyle { f.name = name; return f }

func (f FieldStyle) Layout(gtx C) D {
	return f.th.saying(gtx, func() a11y.Said { return f.said(gtx) }, f.laid)
}

// said is the field, with what is typed in it: how long it is and nothing more when it
// is drawn hidden, a passphrase being nobody's to read out.
func (f FieldStyle) said(gtx C) a11y.Said {
	s := a11y.Said{Role: a11y.Entry, Key: f.ed, Name: f.name, About: f.Placeholder}
	if s.Name == "" && f.Icon == "search" { // what is above it is what was found
		s.Name, s.About = f.Placeholder, ""
	}
	s.State = active(gtx.Focused(f.ed)) | a11y.Off.When(f.Disabled) | a11y.Fixed.When(f.Settled) | a11y.Wrong.When(f.Invalid) | a11y.Lines.When(f.Lines > 0)
	caret, other := f.ed.Selection()
	s.Typed = &a11y.Typed{Text: f.ed.Text(), Caret: caret, Start: min(caret, other), End: max(caret, other)}
	if f.ed.Mask != 0 {
		s.Role, s.Typed.Text = a11y.Password, strings.Repeat("•", f.ed.Len())
	}
	return s
}

func (f FieldStyle) laid(gtx C) D {
	c := f.th.C
	if gtx.Focused(f.ed) {
		caret, _ := f.ed.Selection()
		f.th.Typing(f.ed, caret, f.ed.Len(), gtx.Now)
	}
	if f.Disabled {
		gtx = gtx.Disabled()
		defer paint.PushOpacity(gtx.Ops, 0.5).Pop()
	}
	if f.Width > 0 {
		w := gtx.Dp(f.Width)
		if w < gtx.Constraints.Max.X {
			gtx.Constraints.Max.X = w
		}
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	gtx.Constraints.Min.Y = 0
	own := font.Typeface(Typeface)
	if f.Mono {
		own = Mono
	}
	// What is typed is anybody's: in the system's faces past Latin, as a
	// label shows it afterwards.
	typed := font.Font{Typeface: f.th.stacks[own].theirs}
	size := unit.Sp(f.th.TextSize - 1)

	m := op.Record(gtx.Ops)
	right := unit.Dp(10)
	if f.End != nil {
		right = 42
	}
	dims := layout.Inset{Left: 10, Right: right, Top: f.th.Pad(7), Bottom: f.th.Pad(7)}.Layout(gtx, func(gtx C) D {
		align := layout.Middle
		if f.Lines > 0 {
			align = layout.Start
		}
		return layout.Flex{Alignment: align}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if f.Icon == "" {
					return D{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, f.Icon, 14, c.Muted) })
			}),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if f.Lines > 0 {
					// A line is the text's size and a third.
					gtx.Constraints.Min.Y = min(gtx.Constraints.Max.Y, gtx.Sp(size)*4/3*f.Lines)
				}
				// The placeholder sits under the editor while there is no text.
				if f.ed.Len() == 0 && f.Placeholder != "" && !f.Settled {
					ph := f.th.Label(size, c.Muted, f.Placeholder)
					ph.Face = own
					if f.Lines > 0 {
						ph.MaxLines = 0
					}
					pm := op.Record(gtx.Ops)
					g := gtx
					g.Constraints.Min = image.Point{}
					ph.Layout(g)
					pm.Stop().Add(gtx.Ops)
				}
				selection := Wash(c.Accent, 0.3)
				return f.th.onLine(gtx, own, size, f.Lines == 0, func(gtx C) D {
					return f.ed.Layout(gtx, f.th.Shaper, typed, size, colourOp(gtx, c.Text), colourOp(gtx, selection))
				})
			}),
			layout.Rigid(func(gtx C) D {
				if f.Said == "" {
					return D{}
				}
				gtx.Constraints.Min = image.Point{}
				return layout.Inset{Left: 8}.Layout(gtx, f.th.Label(size-1, c.Muted, f.Said).Layout)
			}),
		)
	})
	call := m.Stop()
	inner := dims.Size
	if f.InBar {
		dims.Size.Y = max(dims.Size.Y, gtx.Dp(f.th.Bar()))
	}
	var end op.CallOp
	var endSize image.Point
	if f.End != nil {
		g := gtx
		g.Constraints.Min = image.Point{}
		em := op.Record(gtx.Ops)
		endSize = f.End(g).Size
		end = em.Stop()
	}
	r := image.Rectangle{Max: dims.Size}
	radius := gtx.Dp(4)
	border := c.Border
	if f.Settled {
		border = Wash(c.Border, 0.6)
	} else {
		Fill(gtx, c.Bg, r, radius)
	}
	switch {
	case f.Invalid:
		border = c.Bad
	case gtx.Focused(f.ed):
		border = c.Accent
	}
	Outline(gtx, border, r, radius, gtx.Dp(1))
	middle(gtx, call, inner, dims.Size)
	// The whole box is the editor's: a click on its padding focuses it too.
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	pointer.CursorText.Add(gtx.Ops)
	if f.End != nil {
		defer op.Offset(image.Pt(dims.Size.X-endSize.X-gtx.Dp(4), (dims.Size.Y-endSize.Y)/2)).Push(gtx.Ops).Pop()
		end.Add(gtx.Ops)
	}
	return dims
}
