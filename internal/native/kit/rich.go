package kit

import (
	"image"
	"image/color"
	"strings"
	"unicode"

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

// Span is a run of a paragraph's text: plain, bold, code in the monospace on a
// cell's colour, or a link.
type Span struct {
	Text       string
	Bold, Code bool
	// Key is a key of the keyboard.
	Key bool
	// Click makes the words a link, and Out one that opens something elsewhere, which an
	// arrow after it says.
	Click *widget.Clickable
	// Link is where it leads, for whoever gives it a Click: it draws nothing by itself.
	Link string
	Out  bool
}

// RichStyle is a paragraph of spans wrapped at the width it is given, broken
// only where its text has a space: a release's notes, where a word in bold or
// a name in code sits in a sentence. A label has one style for all of it.
type RichStyle struct {
	th     *Theme
	Spans  []Span
	Size   unit.Sp
	Colour color.NRGBA
	// Lit says that a word is one of those looked for.
	Lit func(word string) bool
	// Level is a heading's, 0 for a text.
	Level int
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
	key         bool
	spaceBefore bool
	click       *widget.Clickable
	// out is the last word of a link that opens something elsewhere.
	out bool
}

// richWords cuts the spans where their text has a space. A code span is one
// word, so a name with a space in it is never broken; a word that runs from
// one span into the next ("`IF-MIB`," or "**bold**ly") is two words with no
// space between. Code as long as a line is a command, and is broken like the rest.
func richWords(spans []Span) []richWord {
	var out []richWord
	space := false
	for _, s := range spans {
		first := len(out)
		if text := strings.TrimSpace(s.Text); s.Code || s.Key {
			if len(text) != len(s.Text) && strings.TrimLeft(s.Text, " ") != s.Text {
				space = true
			}
			parts := []string{text}
			if len(text) > richCommand {
				parts = strings.Fields(text)
			}
			for i, part := range parts {
				if part != "" {
					out = append(out, richWord{text: part, code: s.Code, key: s.Key, spaceBefore: space || i > 0, click: s.Click})
					space = false
				}
			}
			space = space || strings.TrimRight(s.Text, " ") != s.Text
			if s.Out && len(out) > first {
				out[len(out)-1].out = true
			}
			continue
		}
		start, before := -1, false
		flush := func(end int) {
			if start >= 0 {
				out = append(out, richWord{text: s.Text[start:end], bold: s.Bold, spaceBefore: before, click: s.Click})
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
		if s.Out && len(out) > first {
			out[len(out)-1].out = true
		}
	}
	return out
}

// richCommand is how long some code is before it is broken where it has a space.
const richCommand = 34

// Layout places the words from the left, a line at a time, each word on the
// line's baseline whatever its face.
// Seeing marks the words lit says are looked for; nil marks none.
func (r RichStyle) Seeing(lit func(word string) bool) RichStyle { r.Lit = lit; return r }

// Heading says that it is the title of what follows, under those of a smaller level.
func (r RichStyle) Heading(level int) RichStyle { r.Level = level; return r }

func (r RichStyle) Layout(gtx C) D {
	return r.th.saying(gtx, func() a11y.Said {
		var all strings.Builder
		for _, s := range r.Spans {
			all.WriteString(s.Text)
		}
		said := a11y.Said{Role: a11y.Text, Name: strings.Join(strings.Fields(all.String()), " ")}
		if r.Level > 0 {
			said.Role, said.Place.Level = a11y.Heading, r.Level
		}
		return said
	}, r.laid)
}

// links are the texts of what can be pressed, when they are heard.
func (r RichStyle) links() map[*widget.Clickable]string {
	if !r.th.used.hears {
		return nil
	}
	out := map[*widget.Clickable]string{}
	for _, s := range r.Spans {
		if s.Click != nil {
			out[s.Click] = strings.TrimSpace(out[s.Click] + s.Text)
		}
	}
	return out
}

func (r RichStyle) laid(gtx C) D {
	width := gtx.Constraints.Max.X
	gap := gtx.Sp(r.Size) * 3 / 10
	pad := gtx.Dp(3)
	type placed struct {
		richWord
		call    op.CallOp
		x, w, h int
		asc     int
	}
	c := r.th.C
	var lines [][]placed
	var line []placed
	x, widest := 0, 0
	for _, w := range richWords(r.Spans) {
		g := gtx
		g.Constraints.Min = image.Point{}
		g.Constraints.Max.X = width
		col, boxed := r.Colour, w.code || w.key
		if w.click != nil {
			col = c.Accent
		}
		l := r.th.Label(r.Size, col, w.text)
		switch {
		case w.code:
			l = r.th.Code(r.Size*0.92, col, w.text)
		case w.key:
			l = r.th.Label(r.Size*0.88, col, w.text).Medium()
		}
		if boxed {
			// Longer than the line there is: on several, and never cut.
			g.Constraints.Max.X = max(width-2*pad, 0)
			l = l.Wrapped(8)
		}
		if w.bold || w.click != nil && !w.code {
			l = l.Medium()
		}
		if w.bold {
			l = l.Bold()
		}
		m := op.Record(gtx.Ops)
		dims := l.Layout(g)
		call := m.Stop()
		p := placed{richWord: w, call: call, w: dims.Size.X, h: dims.Size.Y, asc: dims.Size.Y - dims.Baseline}
		if boxed {
			p.w += 2 * pad
		}
		if w.out {
			p.w += gtx.Sp(r.Size)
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
	links := r.links()
	y, lead := 0, gtx.Dp(3)
	for i, l := range lines {
		asc, desc := 0, 0
		for _, p := range l {
			asc, desc = max(asc, p.asc), max(desc, p.h-p.asc)
		}
		for j, p := range l {
			top := y + asc - p.asc
			box := image.Rect(p.x, top-1, p.x+p.w, top+p.h+1)
			switch {
			case p.code:
				Fill(gtx, c.Cell, box, gtx.Dp(3))
			case p.key:
				Fill(gtx, c.Cell, box, gtx.Dp(3))
				Outline(gtx, c.BorderHover, box, gtx.Dp(3), gtx.Dp(1))
			}
			if r.Lit != nil && r.Lit(p.text) {
				Fill(gtx, Wash(c.Warn, 0.1), box, gtx.Dp(3))
			}
			t := op.Offset(image.Pt(p.x, top)).Push(gtx.Ops)
			if p.click != nil {
				// The words of a link answer as one, the space between them too.
				from := 0
				if j > 0 && l[j-1].click == p.click {
					from = l[j-1].x + l[j-1].w - p.x
				}
				under := image.Rect(from, p.asc+gtx.Dp(2), p.w, p.asc+gtx.Dp(2)+max(gtx.Dp(1), 1))
				if p.click.Hovered() || gtx.Focused(p.click) {
					paint.FillShape(gtx.Ops, c.Accent, clip.Rect(under).Op())
				}
				area := clip.Rect(image.Rect(from, -lead, p.w, p.h+lead)).Push(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				g := gtx
				g.Constraints = layout.Exact(image.Pt(p.w-from, p.h+2*lead))
				o := op.Offset(image.Pt(from, -lead)).Push(gtx.Ops)
				link := func(gtx C) D {
					return p.click.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Min} })
				}
				if r.th.used.hears { // one link, however many words it has
					s := a11y.Said{Role: a11y.Hidden}
					if name := links[p.click]; name != "" {
						s = a11y.Said{Role: a11y.Button, Key: p.click, Name: name, State: active(gtx.Focused(p.click))}
						delete(links, p.click)
					}
					r.th.As(g, s, link)
				} else {
					link(g)
				}
				o.Pop()
				area.Pop()
			}
			if p.out {
				side := gtx.Sp(r.Size) * 9 / 10
				o := op.Offset(image.Pt(p.w-side, p.asc-side*9/10)).Push(gtx.Ops)
				icon.Layout(gtx, "arrow-up-right", gtx.Metric.PxToDp(side), c.Accent)
				o.Pop()
			}
			if p.code || p.key {
				in := op.Offset(image.Pt(pad, 0)).Push(gtx.Ops)
				p.call.Add(gtx.Ops)
				in.Pop()
			} else {
				p.call.Add(gtx.Ops)
			}
			t.Pop()
		}
		y += asc + desc
		if i < len(lines)-1 {
			y += lead
		}
	}
	return D{Size: image.Pt(max(widest, gtx.Constraints.Min.X), y)}
}
