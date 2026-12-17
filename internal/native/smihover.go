package native

import (
	"image"
	"strings"
	"time"
	"unicode"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// What the editor says of the word under the pointer once it rests there:
// CodeEditor.svelte's symbolHover — the loaded tree's name, its module, its
// OID and its description — and @codemirror/lint's tooltip over an underline,
// the diagnostic with the fix and the mute the panel offers for it.

// hoverAfter is CodeMirror's hoverTime.
var hoverAfter = 300 * time.Millisecond

// hoverActions is what the editor offers on a diagnostic: actionsFor.
type hoverActions struct {
	canFix, canMute func(mib.Diagnostic) bool
	fix             func(code string, symbols []string)
	mute            func(code string)
	// words are the window's: the Fix button's and the Mute one's.
	fixWord  func() string
	muteWord func(code string) string
}

// smiHover is one surface's card.
type smiHover struct {
	tag     int
	cardTag int
	// at is where the pointer last was over the surface, in its
	// coordinates; since, when it stopped there; origin, where the surface
	// is in the window, known once the pointer has crossed it.
	at, origin image.Point
	known      bool
	since      time.Time
	over       bool
	overCard   bool
	actions    hoverActions
	shown      bool
	from, to   int // the runes the card is about
	scroll     image.Point
	diags      []mib.Diagnostic
	symbol     *mib.Symbol
	// place is where the card is, in the surface's coordinates, and near
	// that with the gap between it and its word, which the pointer crosses
	// on its way to the card.
	place, near image.Rectangle
	fixes, mute []widget.Clickable
}

// wordAt is CodeMirror's state.wordAt: the run of word characters — letters,
// figures and the underscore — the offset is in or just after, or -1.
func wordAt(text []rune, at int) (int, int) {
	word := func(r rune) bool {
		return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
	}
	at = min(max(at, 0), len(text))
	from, to := at, at
	for from > 0 && word(text[from-1]) {
		from--
	}
	for to < len(text) && word(text[to]) {
		to++
	}
	if from == to {
		return -1, -1
	}
	return from, to
}

// hoverAbout is what the card says at an offset: the diagnostics whose
// underline holds it, and the name the word is, when the tree has it.
func hoverAbout(text []rune, at int, diags []mib.Diagnostic, symbols []mib.Symbol) (from, to int, found []mib.Diagnostic, symbol *mib.Symbol) {
	from, to = at, at
	for _, sp := range underlineSpans(string(text), diags) {
		if sp.from <= at && at <= sp.to {
			found = append(found, diags[sp.diag])
			from, to = min(from, sp.from), max(to, sp.to)
		}
	}
	if wf, wt := wordAt(text, at); wf >= 0 && wt-wf >= 2 {
		word := string(text[wf:wt])
		for i := range symbols {
			if symbols[i].Name == word {
				symbol = &symbols[i]
				from, to = min(from, wf), max(to, wt)
				break
			}
		}
	}
	return from, to, found, symbol
}

func (h *smiHover) hide() {
	h.shown, h.diags, h.symbol, h.overCard = false, nil, nil, false
}

// track reads where the pointer is over the surface, before the editor is
// laid out inside the area it registers.
func (s *smiSurface) trackHover(gtx C, th *kit.Theme) {
	h := &s.hover
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &h.tag, Kinds: pointer.Move | pointer.Enter | pointer.Leave | pointer.Press})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Leave:
			h.over = false
		case pointer.Press:
			// A right-click asks for the menu about where it pressed, and
			// puts the caret there unless it is in the selection, as an IDE
			// does: gvcode reads the primary button alone.
			p := e.Position.Round()
			h.origin, h.known = th.Origin(p), true
			if e.Buttons != pointer.ButtonSecondary {
				continue
			}
			h.hide()
			// The closest place, as a left-click finds it: past a line's
			// end is that line's end, which QueryPos calls no place at all.
			// Placed in the text view, since the editor's SetCaret scrolls
			// to the caret, and a selection kept may run off screen.
			tv := s.ed.TextView()
			start, end := tv.Selection()
			tv.MoveCoord(image.Pt(max(p.X-s.ed.GutterWidth(), 0), p.Y))
			off, _ := tv.Selection()
			if start != end && off >= min(start, end) && off <= max(start, end) {
				tv.SetCaret(start, end)
			} else {
				tv.SetCaret(off, off)
			}
			s.wantMenu, s.pressed, s.menuAt = true, true, off
			gtx.Execute(op.InvalidateCmd{})
		default:
			h.over = true
			if p := e.Position.Round(); p != h.at {
				h.at, h.since, h.origin, h.known = p, gtx.Now, th.Origin(p), true
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(hoverAfter)})
				if h.shown && !p.In(h.near) && !s.overRange(p) {
					h.hide()
				}
			}
		}
	}
	event.Op(gtx.Ops, &h.tag)
}

// overRange says whether a point of the surface is on what the card is about.
func (s *smiSurface) overRange(p image.Point) bool {
	_, _, off := s.ed.TextView().QueryPos(p.Sub(image.Pt(s.ed.GutterWidth(), 0)))
	return off >= 0 && off >= s.hover.from && off <= s.hover.to
}

// showHover opens the card once the pointer has rested on something it has
// to say.
func (s *smiSurface) showHover(gtx C, symbols []mib.Symbol) {
	h := &s.hover
	if h.shown && s.ed.TextView().ScrollOff() != h.scroll {
		h.hide()
	}
	if h.shown || !h.over || h.since.IsZero() || gtx.Now.Sub(h.since) < hoverAfter {
		return
	}
	h.since = time.Time{}
	if h.at.X < s.ed.GutterWidth() {
		return
	}
	_, _, off := s.ed.TextView().QueryPos(h.at.Sub(image.Pt(s.ed.GutterWidth(), 0)))
	if off < 0 {
		return
	}
	from, to, diags, symbol := hoverAbout([]rune(s.ed.Text()), off, s.diags, symbols)
	if len(diags) == 0 && symbol == nil {
		return
	}
	h.shown, h.from, h.to, h.diags, h.symbol = true, from, to, diags, symbol
	h.scroll = s.ed.TextView().ScrollOff()
	h.fixes, h.mute = make([]widget.Clickable, len(diags)), make([]widget.Clickable, len(diags))
}

// layoutHover draws the card under the word, above it when the window has no
// room below, deferred over everything the window draws after the surface.
func (s *smiSurface) layoutHover(gtx C, th *kit.Theme) {
	h := &s.hover
	if !h.shown {
		return
	}
	for i, d := range h.diags {
		if h.fixes[i].Clicked(gtx) {
			h.hide()
			h.actions.fix(d.Code, []string{d.Symbol})
			return
		}
		if h.mute[i].Clicked(gtx) {
			h.hide()
			h.actions.mute(d.Code)
			return
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &h.cardTag, Kinds: pointer.Enter | pointer.Leave | pointer.Move})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			h.overCard = e.Kind != pointer.Leave
		}
	}
	if !h.over && !h.overCard {
		h.hide()
		return
	}
	c := th.C
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(420), gtx.Dp(360))}
	rec := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(g, func(gtx C) D {
		var parts []layout.FlexChild
		for i, d := range h.diags {
			parts = append(parts, layout.Rigid(func(gtx C) D { return s.hoverDiagnostic(gtx, th, i, d) }))
		}
		if sy := h.symbol; sy != nil {
			if len(parts) > 0 {
				parts = append(parts, layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 4, Bottom: 6}.Layout(gtx, func(gtx C) D {
						kit.Fill(gtx, c.Border, image.Rect(0, 0, gtx.Constraints.Max.X, gtx.Dp(1)), 0)
						return D{Size: image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))}
					})
				}))
			}
			parts = append(parts, layout.Rigid(func(gtx C) D { return hoverSymbol(gtx, th, sy) }))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	})
	call := rec.Stop()

	// Under the word's line, in the surface's coordinates, turned above it
	// or to the left when the window has no room. RuneCoords is the
	// baseline; the line's box is its glyphs' ascent and descent, and the
	// underline is in the descent.
	tv := s.ed.TextView()
	at := tv.RuneCoords(h.from).Round()
	box, _ := tv.TextLayout().ClosestToRune(h.from)
	top, foot := at.Y-box.Ascent.Ceil(), at.Y+box.Descent.Ceil()
	p := image.Pt(at.X+s.ed.GutterWidth(), foot+gtx.Dp(2))
	if win := th.Window(); win != (image.Point{}) {
		if h.origin.Y+p.Y+dims.Size.Y > win.Y && h.origin.Y+top-dims.Size.Y-gtx.Dp(2) >= 0 {
			p.Y = top - dims.Size.Y - gtx.Dp(2)
		}
		if h.origin.X+p.X+dims.Size.X > win.X {
			p.X = max(0, win.X-h.origin.X-dims.Size.X-gtx.Dp(4))
		}
	}
	h.place = image.Rectangle{Min: p, Max: p.Add(dims.Size)}
	h.near = h.place
	if p.Y > at.Y {
		h.near.Min.Y = foot
	} else {
		h.near.Max.Y = top
	}
	m := op.Record(gtx.Ops)
	off := op.Offset(p).Push(gtx.Ops)
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Wash(kit.RGB(0), 0.18), r.Add(image.Pt(0, gtx.Dp(2))), gtx.Dp(6))
	kit.Fill(gtx, c.Card, r, gtx.Dp(6))
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, &h.cardTag)
	call.Add(gtx.Ops)
	area.Pop()
	off.Pop()
	op.Defer(gtx.Ops, m.Stop())
}

// hoverDiagnostic is one of lint's: the severity's mark, the message, the
// rule, and the actions.
func (s *smiSurface) hoverDiagnostic(gtx C, th *kit.Theme, i int, d mib.Diagnostic) D {
	h := &s.hover
	c := th.C
	col := c.Warn
	if d.Severity == "error" {
		col = c.Bad
	}
	rows := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					sz := image.Pt(gtx.Dp(3), gtx.Dp(16))
					kit.Fill(gtx, col, image.Rectangle{Max: sz}, gtx.Dp(1))
					return D{Size: sz}
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(12, c.Text, d.Message).Wrapped(6).Layout),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 8}.Layout(gtx, th.Code(11, c.Muted, d.Code).Layout)
				}),
			)
		}),
	}
	var acts []layout.FlexChild
	if h.actions.canFix(d) {
		acts = append(acts, layout.Rigid(th.Button(&h.fixes[i], kit.Secondary, h.actions.fixWord()).Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout))
	}
	if h.actions.canMute(d) {
		acts = append(acts, layout.Rigid(th.Button(&h.mute[i], kit.Secondary, h.actions.muteWord(d.Code)).Smaller().Layout))
	}
	if len(acts) > 0 {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 6, Left: 11}.Layout(gtx, func(gtx C) D { return layout.Flex{}.Layout(gtx, acts...) })
		}))
	}
	return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

// hoverSymbol is the symbol card: the name and its module, the OID, and the
// description as the MIB writes it.
func hoverSymbol(gtx C, th *kit.Theme, sy *mib.Symbol) D {
	c := th.C
	rows := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(th.Code(12, c.Text, sy.Name).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Label(12, c.Muted, sy.Module).Layout),
			)
		}),
	}
	if sy.Oid != "" {
		rows = append(rows, layout.Rigid(th.Code(12, c.Muted, sy.Oid).Layout))
	}
	if desc := strings.TrimSpace(sy.Description); desc != "" {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 4}.Layout(gtx, th.Label(12, c.TextLight, desc).Wrapped(12).Layout)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}
