package native

import (
	"image"
	"image/color"
	"io"
	"log"
	"math"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"github.com/oligo/gvcode"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"
	"github.com/oligo/gvcode/textstyle/syntax"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/theme"
)

// smiSurface is the MIB editor's editing surface, the webview's CodeEditor
// drawn by gvcode: the text the person edits, coloured by tokeniseSMI as
// smiLanguage.js colours it, with Go's diagnostics underlined where
// cmDiagnostics.js underlines them. The buffer's state is the editor's
// (mibeditor.go): the surface says when the person changed the text, and is
// told what to show.
type smiSurface struct {
	ed *gvcode.Editor
	// worn and dark are the theme the colours were made for and its side: a
	// scheme follows the theme, and the squiggles carry their colour.
	worn  *theme.Theme
	dark  bool
	diags []mib.Diagnostic
	// save is Ctrl+S pressed in the text, read once by the editor.
	save bool
	// comp is the completion; completed is a name accepted by a click, a
	// change the next update reports.
	comp      *smiCompletion
	completed bool
	hover     smiHover
	// version counts the texts the surface has held; what the search's keys
	// asked of the editor waits in the rest for its frame.
	version                       int
	wantFind, wantGoto, wantClose bool
	// faced is the version the typeface was chosen for.
	faced int
	step  int
	// fresh is a text set and not laid out yet. gvcode places a caret
	// through its layout of the text, made with the shaper of the last
	// frame that drew it: a surface no frame has drawn has none, and an
	// edit placed by offset there lands at the start.
	fresh bool
	// wantMenu is the context menu asked for, by a right-click at menuAt
	// (pressed) or by Shift+F10 at the caret; wantDefinition is F12.
	wantMenu, pressed, wantDefinition bool
	menuAt                            int
	// occurrence is the name highlighted wherever it is written, until the
	// text changes or Escape: unmark is Escape pressed in the text.
	occurrence string
	unmarkKey  bool
}

// diagnosticSource is the decorations' source: one set, replaced whole.
const diagnosticSource = "analysis"

// occurrenceSource is the highlighted name's.
const occurrenceSource = "occurrences"

// maxUnderlines is cmDiagnostics.js's MAX_DIAGNOSTICS: past it a file is
// unreadable under its underlines, and the table lists the rest.
const maxUnderlines = 500

// newSMISurface makes the surface in the theme's colours: gvcode drops the
// tokens it is given before it has a palette.
func newSMISurface(th *kit.Theme) *smiSurface {
	s := &smiSurface{ed: &gvcode.Editor{}}
	s.ed.WithOptions(
		gvcode.WrapLine(false),
		gvcode.WithFont(font.Font{Typeface: kit.Mono}),
		gvcode.WithTextSize(unit.Sp(13)),
		gvcode.WithLineHeight(0, 1.45),
		gvcode.WithTabWidth(4),
		gvcode.WithDefaultGutters(),
		gvcode.WithGutterGap(unit.Dp(14)),
		// The webview's editor closes no bracket and no quote for the person
		// (CodeEditor.svelte has no closeBrackets): an opening one is typed as
		// itself, and the brackets are still matched.
		gvcode.AddTextInputHook(func(ed *gvcode.Editor, ke key.EditEvent) bool {
			r, n := utf8.DecodeRuneInString(ke.Text)
			if n != len(ke.Text) {
				return false
			}
			if c, opening := ed.TextView().BracketsQuotes.GetCounterpart(r); c == 0 || !opening {
				return false
			}
			ed.SetCaret(ke.Range.Start, ke.Range.End)
			ed.Insert(ke.Text)
			return true
		}),
	)
	// Ctrl+Y redoes as CodeMirror's keymap does; gvcode binds Ctrl+Shift+Z.
	s.ed.RegisterCommand(s, key.Filter{Name: "Y", Required: key.ModShortcut}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		if s.redo() {
			return gvcode.ChangeEvent{}
		}
		return nil
	})
	s.ed.RegisterCommand(s, key.Filter{Name: "S", Required: key.ModShortcut}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		s.save = true
		return nil
	})
	// The search's keys, searchKeymap's: Ctrl+F, F3 and Ctrl+G, with Shift
	// backwards, and Ctrl+Alt+G to a line.
	for _, k := range []struct {
		f  key.Filter
		do func()
	}{
		{key.Filter{Name: "F", Required: key.ModShortcut}, func() { s.wantFind = true }},
		{key.Filter{Name: key.NameF3}, func() { s.step = 1 }},
		{key.Filter{Name: key.NameF3, Required: key.ModShift}, func() { s.step = -1 }},
		{key.Filter{Name: "G", Required: key.ModShortcut}, func() { s.step = 1 }},
		{key.Filter{Name: "G", Required: key.ModShortcut | key.ModShift}, func() { s.step = -1 }},
		{key.Filter{Name: "G", Required: key.ModShortcut | key.ModAlt}, func() { s.wantGoto = true }},
	} {
		s.ed.RegisterCommand(s, k.f, func(gtx C, _ key.Event) gvcode.EditorEvent {
			k.do()
			return nil
		})
	}
	// The menu's keys: F12 to a definition, Shift+F10 for the menu itself,
	// and Ctrl+/ comments lines as CodeMirror's toggleComment does — with
	// Shift allowed, which a layout may need for the slash.
	s.ed.RegisterCommand(s, key.Filter{Name: key.NameF12}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		s.wantDefinition = true
		return nil
	})
	s.ed.RegisterCommand(s, key.Filter{Name: key.NameF10, Required: key.ModShift}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		start, _ := s.ed.Selection()
		s.wantMenu, s.pressed, s.menuAt = true, false, start
		return nil
	})
	s.ed.RegisterCommand(s, key.Filter{Name: "/", Required: key.ModShortcut, Optional: key.ModShift}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		if s.toggleComment() {
			return gvcode.ChangeEvent{}
		}
		return nil
	})
	s.comp = newSMICompletion(s, th)
	s.ed.WithOptions(gvcode.WithAutoCompletion(s.comp))
	s.style(th)
	return s
}

// style gives the surface the theme's colours: smiLanguage.js's
// HighlightStyle by the kit's names for the same variables.
func (s *smiSurface) style(th *kit.Theme) {
	if s.worn == th.Worn() && s.dark == th.C.Dark {
		return
	}
	s.worn, s.dark = th.Worn(), th.C.Dark
	c := th.C
	cs := syntax.ColorScheme{}
	cs.Foreground = gvcolor.MakeColor(c.Text)
	cs.Background = gvcolor.MakeColor(c.Bg)
	// --accent-subtle over the page, mixed as the window mixes a wash.
	cs.SelectColor = gvcolor.MakeColor(kit.Mix(c.Accent, c.Bg, 0.3))
	cs.LineColor = gvcolor.MakeColor(lineWash(c))
	cs.LineNumberColor = gvcolor.MakeColor(c.Dimmed)
	none := gvcolor.Color{}
	for _, st := range []struct {
		class string
		style syntax.TextStyle
		col   color.NRGBA
	}{
		{"mac", syntax.Bold, c.Accent},
		{"kw", 0, c.Name},
		{"ty", 0, c.OID},
		{"val", 0, c.Good},
		{"str", 0, c.TextLight},
		{"com", syntax.Italic, c.Dimmed},
		{"num", 0, c.OID},
		{"op", 0, c.Favourite},
		{"pun", 0, c.Muted},
	} {
		cs.AddStyle(syntax.StyleScope("smi."+st.class), st.style, gvcolor.MakeColor(st.col), none)
	}
	s.ed.WithOptions(gvcode.WithColorScheme(cs))
	s.colour()
	s.underline(c)
	s.mark(c)
}

// lineWash is --hover-overlay, the active line's: white at 5% in the dark
// theme, black at 4% in the light one. It must be translucent — gvcode paints
// it over the gutter, and an opaque one hides the line's number — and Gio
// blends in linear light, so the alpha is the one that gives, over the page,
// the colour the stylesheet's blend gives.
func lineWash(c kit.Colours) color.NRGBA {
	over, f := color.NRGBA{R: 255, G: 255, B: 255, A: 255}, 0.05
	if !c.Dark {
		over, f = color.NRGBA{A: 255}, 0.04
	}
	lin := func(v uint8) float64 {
		x := float64(v) / 255
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	target := kit.Mix(over, c.Bg, f)
	a := (lin(target.G) - lin(c.Bg.G)) / (lin(over.G) - lin(c.Bg.G))
	return kit.Wash(over, min(max(a, 0), 1))
}

// setText replaces the text, its history with it: opening another file never
// lets an undo walk back into the previous one.
func (s *smiSurface) setText(text string, th *kit.Theme) {
	s.fresh = true
	s.comp.Cancel()
	s.hover.hide()
	s.ed.SetText(text)
	s.diags = nil
	s.unmark()
	s.colour()
	s.underline(th.C)
	s.mark(th.C)
}

func (s *smiSurface) text() string { return s.ed.Text() }

// colour tokenises the whole text again, as every edit does.
func (s *smiSurface) colour() {
	s.version++
	toks := tokeniseSMI(s.ed.Text())
	out := make([]syntax.Token, len(toks))
	for i, t := range toks {
		out[i] = syntax.Token{Start: t.start, End: t.end, Scope: syntax.StyleScope("smi." + t.class)}
	}
	s.ed.SetSyntaxTokens(out...)
}

// update reads what the person did to the text, and says whether it
// changed.
func (s *smiSurface) update(gtx C) (changed bool) {
	for {
		ev, ok := s.ed.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(gvcode.ChangeEvent); ok {
			changed = true
		}
	}
	if s.completed {
		s.completed, changed = false, true
	}
	if s.unmarkKey {
		s.unmarkKey = false
		s.unmark()
	}
	if changed {
		s.hover.hide()
		s.colour()
		s.unmark()
	}
	return changed
}

// setDiagnostics underlines what the analysis found in the text on screen.
func (s *smiSurface) setDiagnostics(list []mib.Diagnostic, c kit.Colours) {
	s.diags = list
	s.hover.hide()
	s.underline(c)
}

// underline is cmDiagnostics.js's toCodeMirror: a diagnostic with a line,
// not advice, underlines the symbol it names, else the word at its column,
// at least two characters and never past its line.
func (s *smiSurface) underline(c kit.Colours) {
	s.ed.ClearDecorations(diagnosticSource)
	if len(s.diags) == 0 {
		return
	}
	text := s.ed.Text()
	var decos []decoration.Decoration
	for _, sp := range underlineSpans(text, s.diags) {
		col := c.Bad
		if sp.warning {
			col = c.Warn
		}
		decos = append(decos, decoration.Decoration{
			Source: diagnosticSource, Start: sp.from, End: sp.to,
			Squiggle: &decoration.Squiggle{Color: gvcolor.MakeColor(col)},
		})
	}
	if err := s.ed.AddDecorations(decos...); err != nil {
		log.Printf("native: the editor's underlines: %v", err)
	}
}

type underlineSpan struct {
	from, to int // rune offsets into the text
	warning  bool
	diag     int // the diagnostic's place in the list
}

// underlineSpans is where each diagnostic is underlined, as rune offsets.
func underlineSpans(text string, diags []mib.Diagnostic) []underlineSpan {
	var starts []int // the rune offset each line starts at
	var lines []string
	at := 0
	for line := range strings.Lines(text) {
		starts = append(starts, at)
		at += utf8.RuneCountInString(line)
		lines = append(lines, strings.TrimRight(line, "\r\n"))
	}
	if text == "" || strings.HasSuffix(text, "\n") {
		starts, lines = append(starts, at), append(lines, "")
	}
	var out []underlineSpan
	for i, d := range diags {
		if len(out) == maxUnderlines {
			break
		}
		if d.Line < 1 || d.Line > len(lines) || d.Severity == "info" {
			continue
		}
		line := []rune(lines[d.Line-1])
		from := min(max(d.Column-1, 0), len(line))
		length := utf8.RuneCountInString(d.Symbol)
		if length == 0 {
			length = wordAround(line, from)
		}
		if length == 0 {
			length = 6
		}
		to := min(len(line), from+max(2, length))
		if to <= from {
			// A column at the end of its line: CodeMirror marks the point,
			// gvcode only a span, so the line's last character. An empty
			// line has none.
			if len(line) == 0 {
				continue
			}
			from, to = len(line)-1, len(line)
		}
		out = append(out, underlineSpan{
			from: starts[d.Line-1] + from, to: starts[d.Line-1] + to,
			warning: d.Severity == "warning",
			diag:    i,
		})
	}
	return out
}

// wordAround is the length of CodeMirror's state.wordAt: the run of word
// characters — letters, figures and the underscore, not the hyphen, which the
// SMI language does not add — that the position is in or just after.
func wordAround(line []rune, at int) int {
	word := func(r rune) bool {
		return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
	}
	start, end := at, at
	for start > 0 && word(line[start-1]) {
		start--
	}
	for end < len(line) && word(line[end]) {
		end++
	}
	return end - start
}

// replaceAll is CodeEditor.replaceAll: the text a fix wrote, brought in as
// one undoable edit of the part that changed, so that the caret and the
// scroll stay where they were.
func (s *smiSurface) replaceAll(next string) { s.rewrite(next, nil) }

// rewrite is replaceAll with the selection placed by moved, when given.
func (s *smiSurface) rewrite(next string, moved func(int) int) bool {
	from, to, insert := changedSpan(s.ed.Text(), next)
	if from == to && insert == "" {
		return false
	}
	start, end := s.ed.Selection()
	s.ed.SetCaret(from, to)
	if insert == "" {
		// gvcode's Insert does nothing with nothing to insert; Delete
		// takes the selection, and only it, as one edit.
		s.ed.Delete(1)
	} else {
		s.ed.Insert(insert)
	}
	if moved == nil {
		moved = func(p int) int {
			switch {
			case p <= from:
				return p
			case p >= to:
				return p + utf8.RuneCountInString(insert) - (to - from)
			}
			return from + utf8.RuneCountInString(insert)
		}
	}
	s.ed.SetCaret(moved(start), moved(end))
	s.colour()
	return true
}

// toggleComment is Ctrl+/ over the lines the selection covers, one undoable
// edit, the selection kept on the text it was on.
func (s *smiSurface) toggleComment() bool {
	text := []rune(s.ed.Text())
	start, end := s.ed.Selection()
	changes, adding := toggleLineComment(text, min(start, end), max(start, end))
	if len(changes) == 0 {
		return false
	}
	return s.rewrite(applyChanges(text, changes), func(p int) int { return mapThrough(changes, p, adding) })
}

// copyText is Ctrl+C and Ctrl+X from the menu, as gvcode's keys do them:
// the selection, or the caret's line whole when nothing is selected.
func (s *smiSurface) copyText(gtx C, cut bool) bool {
	text, line := s.ed.SelectedText(), false
	if text == "" {
		start, _ := s.ed.Selection()
		all := []rune(s.ed.Text())
		from, to := start, start
		for from > 0 && all[from-1] != '\n' {
			from--
		}
		for to < len(all) && all[to] != '\n' {
			to++
		}
		text, line = string(all[from:to])+"\n", true
	}
	clip := text
	if runtime.GOOS == "windows" {
		clip = gvcode.ToCRLF(text)
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(clip))})
	if !cut {
		return false
	}
	if line {
		return s.ed.DeleteLine() != 0
	}
	return s.ed.Delete(1) != 0
}

// paste asks the clipboard for gvcode, which pastes it as Ctrl+V does.
func (s *smiSurface) paste(gtx C) { gtx.Execute(clipboard.ReadCmd{Tag: s.ed}) }

func (s *smiSurface) selectAll() { s.ed.SetCaret(0, s.ed.Len()) }

// highlight marks every place a name is written, and says how many. Escape
// in the text takes the marks off, after the completion's list: gvcode
// matches the command registered last first.
func (s *smiSurface) highlight(name string, c kit.Colours) int {
	s.occurrence = name
	s.ed.RemoveCommands(&s.occurrence)
	s.ed.RegisterCommand(&s.occurrence, key.Filter{Name: key.NameEscape}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		if s.comp.open {
			s.comp.Cancel()
		} else {
			s.unmarkKey = true
		}
		return nil
	})
	return s.mark(c)
}

func (s *smiSurface) unmark() {
	if s.occurrence != "" {
		s.occurrence = ""
		s.ed.ClearDecorations(occurrenceSource)
		s.ed.RemoveCommands(&s.occurrence)
	}
}

// mark draws the highlighted name: --accent-subtle, lighter than the
// selection, under the glyphs.
func (s *smiSurface) mark(c kit.Colours) int {
	s.ed.ClearDecorations(occurrenceSource)
	if s.occurrence == "" {
		return 0
	}
	found := occurrencesOf(s.ed.Text(), s.occurrence)
	decos := make([]decoration.Decoration, len(found))
	wash := &decoration.Background{Color: gvcolor.MakeColor(kit.Mix(c.Accent, c.Bg, 0.18))}
	for i, f := range found {
		decos[i] = decoration.Decoration{Source: occurrenceSource, Start: f[0], End: f[1], Background: wash}
	}
	if err := s.ed.AddDecorations(decos...); err != nil {
		log.Printf("native: the editor's highlight: %v", err)
	}
	return len(found)
}

// caretBox is where the caret's line is drawn, in the surface's coordinates:
// the menu opened from the keyboard opens under it.
func (s *smiSurface) caretBox() image.Point {
	start, _ := s.ed.Selection()
	tv := s.ed.TextView()
	at := tv.RuneCoords(start).Round()
	box, _ := tv.TextLayout().ClosestToRune(start)
	return image.Pt(at.X+s.ed.GutterWidth(), at.Y+box.Descent.Ceil())
}

// insert writes text at the caret, replacing the selection.
func (s *smiSurface) insert(text string) {
	s.ed.Insert(text)
	s.colour()
}

// jumpTo puts the caret at a line and a column, both from one, and shows it.
func (s *smiSurface) jumpTo(line, col int) {
	text := s.ed.Text()
	at, n := 0, 1
	for l := range strings.Lines(text) {
		if n == line {
			body := []rune(strings.TrimRight(l, "\r\n"))
			at += min(max(col-1, 0), len(body))
			s.ed.SetCaret(at, at)
			return
		}
		at += utf8.RuneCountInString(l)
		n++
	}
	s.ed.SetCaret(at, at)
}

func (s *smiSurface) canUndo() bool { return s.ed.TextView().CanUndo() }
func (s *smiSurface) canRedo() bool { return s.ed.TextView().CanRedo() }

// undo and redo are the toolbar's: gvcode's own are its keys'. The caret
// goes where the change was, as gvcode's keys put it.
func (s *smiSurface) undo() bool {
	pos, ok := s.ed.TextView().Undo()
	if ok && len(pos) > 0 {
		s.ed.SetCaret(pos[len(pos)-1].End, pos[len(pos)-1].Start)
	}
	return s.changedBy(ok)
}

func (s *smiSurface) redo() bool {
	pos, ok := s.ed.TextView().Redo()
	if ok && len(pos) > 0 {
		s.ed.SetCaret(pos[len(pos)-1].End, pos[len(pos)-1].Start)
	}
	return s.changedBy(ok)
}

func (s *smiSurface) changedBy(ok bool) bool {
	if ok {
		s.colour()
	}
	return ok
}

func (s *smiSurface) layout(gtx C, th *kit.Theme, name string) D {
	s.style(th)
	if s.faced != s.version {
		// The system's faces, for a file with comments in Chinese, and for no
		// other: naming them takes a large file half as long again to lay out.
		s.faced = s.version
		s.ed.WithOptions(gvcode.WithFont(font.Font{Typeface: th.FaceFor(kit.Mono, s.ed.Text())}))
	}
	if gtx.Focused(s.ed) {
		caret, _ := s.ed.Selection()
		th.Typing(s.ed, caret, s.ed.Len(), gtx.Now)
	}
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	s.trackHover(gtx, th)
	dims := th.Written(gtx, s.ed, name, func() a11y.Typed {
		start, end := s.ed.Selection()
		return a11y.Typed{Text: s.ed.Text(), Caret: start, Start: min(start, end), End: max(start, end)}
	}, func(gtx C) D { return s.ed.Layout(gtx, th.Shaper) })
	area.Pop()
	s.fresh = false
	s.showHover(gtx, s.comp.symbols())
	s.layoutHover(gtx, th)
	return dims
}
