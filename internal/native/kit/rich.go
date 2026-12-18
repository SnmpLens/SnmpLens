package kit

import (
	"image"
	"image/color"
	"unicode"

	"gioui.org/font"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

// Span is a run of a paragraph's text: plain, bold, or code in the
// monospace on a cell's colour.
type Span struct {
	Text       string
	Bold, Code bool
}

// RichStyle is a paragraph of spans wrapped at the width it is given, broken
// only where its text has a space: a release's notes, where a word in bold or
// a name in code sits in a sentence. A label has one style for all of it.
type RichStyle struct {
	th     *Theme
	Spans  []Span
	Size   unit.Sp
	Colour color.NRGBA
}

// Rich is a paragraph of spans in the interface's face.
func (th *Theme) Rich(size unit.Sp, col color.NRGBA, spans ...Span) RichStyle {
	return RichStyle{th: th, Spans: spans, Size: size, Colour: col}
}

// richWord is what a line is broken between: a word of a span, or a code
// span whole, and whether the text had a space before it.
type richWord struct {
	text        string
	bold, code  bool
	spaceBefore bool
}

// richWords cuts the spans where their text has a space. A code span is one
// word, so a name with a space in it is never broken; a word that runs from
// one span into the next ("`IF-MIB`," or "**bold**ly") is two words with no
// space between.
func richWords(spans []Span) []richWord {
	var out []richWord
	space := false
	for _, s := range spans {
		if s.Code {
			if s.Text != "" {
				out = append(out, richWord{text: s.Text, code: true, spaceBefore: space})
				space = false
			}
			continue
		}
		start, before := -1, false
		flush := func(end int) {
			if start >= 0 {
				out = append(out, richWord{text: s.Text[start:end], bold: s.Bold, spaceBefore: before})
				start = -1
			}
		}
		for i, r := range s.Text {
			if unicode.IsSpace(r) {
				flush(i)
				space = true
				continue
			}
			if start < 0 {
				start, before, space = i, space, false
			}
		}
		flush(len(s.Text))
	}
	return out
}

// Layout places the words from the left, a line at a time, each word on the
// line's baseline whatever its face.
func (r RichStyle) Layout(gtx C) D {
	width := gtx.Constraints.Max.X
	gap := gtx.Sp(r.Size) * 3 / 10
	pad := gtx.Dp(3)
	type placed struct {
		call    op.CallOp
		x, w, h int
		asc     int
		code    bool
	}
	var lines [][]placed
	var line []placed
	x, widest := 0, 0
	for _, w := range richWords(r.Spans) {
		g := gtx
		g.Constraints.Min = image.Point{}
		g.Constraints.Max.X = width
		f := font.Font{Typeface: Typeface}
		size := r.Size
		if w.bold {
			f.Weight = font.Bold
		}
		if w.code {
			f.Typeface = Mono
			size = r.Size * 0.92
			g.Constraints.Max.X = max(width-2*pad, 0)
		}
		m := op.Record(gtx.Ops)
		dims := widget.Label{MaxLines: 1, Truncator: "…"}.Layout(g, r.th.Shaper, f, size, w.text, colourOp(gtx, r.Colour))
		call := m.Stop()
		p := placed{call: call, w: dims.Size.X, h: dims.Size.Y, asc: dims.Size.Y - dims.Baseline, code: w.code}
		if w.code {
			p.w += 2 * pad
		}
		sp := 0
		if w.spaceBefore && x > 0 {
			sp = gap
		}
		if x > 0 && x+sp+p.w > width {
			lines, line, x, sp = append(lines, line), nil, 0, 0
		}
		p.x = x + sp
		x = p.x + p.w
		widest = max(widest, x)
		line = append(line, p)
	}
	if len(line) > 0 {
		lines = append(lines, line)
	}
	y, lead := 0, gtx.Dp(3)
	for i, l := range lines {
		asc, desc := 0, 0
		for _, p := range l {
			asc, desc = max(asc, p.asc), max(desc, p.h-p.asc)
		}
		for _, p := range l {
			top := y + asc - p.asc
			if p.code {
				Fill(gtx, r.th.C.Cell, image.Rect(p.x, top-1, p.x+p.w, top+p.h+1), gtx.Dp(3))
				t := op.Offset(image.Pt(p.x+pad, top)).Push(gtx.Ops)
				p.call.Add(gtx.Ops)
				t.Pop()
				continue
			}
			t := op.Offset(image.Pt(p.x, top)).Push(gtx.Ops)
			p.call.Add(gtx.Ops)
			t.Pop()
		}
		y += asc + desc
		if i < len(lines)-1 {
			y += lead
		}
	}
	return D{Size: image.Pt(max(widest, gtx.Constraints.Min.X), y)}
}
