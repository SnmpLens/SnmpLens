package native

import (
	"image"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"github.com/oligo/gvcode"
	gvcolor "github.com/oligo/gvcode/color"
	"github.com/oligo/gvcode/textstyle/decoration"

	"SnmpLens/internal/native/kit"
)

// The editor's search: @codemirror/search's panel over the gvcode surface —
// find and replace, case, regular expression and whole word, F3 and Ctrl+G
// from the text, and the go-to-line panel. What it finds is decided here as
// CodeMirror's SearchQuery decides it.

// searchQuery is SearchQuery: the text looked for and what replaces it.
type searchQuery struct {
	find, replace             string
	matchCase, regexp, byWord bool
}

type searchMatch struct {
	from, to int // runes
	groups   []string
}

// searchCap is how many matches are kept: past it, the highlights stop.
const searchCap = 10000

// searchUnquote is SearchQuery.unquote: \n, \r, \t and \\ in the text, the
// search not being literal.
func searchUnquote(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 'r':
				b.WriteByte('\r')
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// valid is SearchQuery.valid: something to look for, and a regular
// expression that compiles.
func (q searchQuery) compile() (*regexp.Regexp, bool) {
	if q.find == "" {
		return nil, false
	}
	if !q.regexp {
		return nil, true
	}
	flags := "(?m)"
	if !q.matchCase {
		flags = "(?mi)"
	}
	re, err := regexp.Compile(flags + q.find)
	return re, err == nil
}

// isWordRune is the categoriser's Word: letters, figures and the underscore.
func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r)
}

// atWordEdges is stringWordTest: the match starts and ends at a word's edge —
// the characters either side of each end are not both of a word.
func atWordEdges(text []rune, from, to int) bool {
	word := func(i int) bool { return i >= 0 && i < len(text) && isWordRune(text[i]) }
	return (!word(from-1) || !word(from)) && (!word(to) || !word(to-1))
}

// searchMatches is every match of the query in the text, in order, empty
// matches left out.
func searchMatches(text string, q searchQuery) []searchMatch {
	re, ok := q.compile()
	if !ok {
		return nil
	}
	runes := []rune(text)
	var out []searchMatch
	// keep keeps a regular expression's match, and says whether to go on.
	keep := func(m searchMatch) bool {
		if m.to > m.from && (!q.byWord || atWordEdges(runes, m.from, m.to)) {
			out = append(out, m)
		}
		return len(out) < searchCap
	}
	if re != nil {
		// Byte offsets to runes, counted as the matches come.
		bytePos, runePos := 0, 0
		at := func(b int) int {
			runePos += utf8.RuneCountInString(text[bytePos:b])
			bytePos = b
			return runePos
		}
		for _, loc := range re.FindAllStringSubmatchIndex(text, -1) {
			groups := make([]string, len(loc)/2)
			for g := range groups {
				if loc[2*g] >= 0 {
					groups[g] = text[loc[2*g]:loc[2*g+1]]
				}
			}
			from := at(loc[0])
			to := at(loc[1])
			if !keep(searchMatch{from: from, to: to, groups: groups}) {
				break
			}
		}
		return out
	}
	needle := []rune(searchUnquote(q.find))
	hay := runes
	if !q.matchCase {
		hay = lowerRunes(runes)
		needle = lowerRunes(needle)
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		if hay[i] != needle[0] || !slicesEqualRunes(hay[i:i+len(needle)], needle) {
			continue
		}
		if q.byWord && !atWordEdges(runes, i, i+len(needle)) {
			continue
		}
		if out = append(out, searchMatch{from: i, to: i + len(needle)}); len(out) == searchCap {
			break
		}
		i += len(needle) - 1
	}
	return out
}

func lowerRunes(rs []rune) []rune {
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

func slicesEqualRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// replacement is getReplacement: the text unquoted, and in a regular
// expression $& the match, $n a group and $$ a dollar.
func (q searchQuery) replacement(m searchMatch) string {
	text := searchUnquote(q.replace)
	if !q.regexp || !strings.Contains(text, "$") {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '$' || i+1 == len(text) {
			b.WriteByte(text[i])
			continue
		}
		switch c := text[i+1]; {
		case c == '&':
			b.WriteString(m.groups[0])
			i++
		case c == '$':
			b.WriteByte('$')
			i++
		case c >= '0' && c <= '9':
			// The longest number that names a group, as JavaScript's
			// replacement reads $12 when there are twelve groups and $1
			// followed by 2 when there are fewer.
			end := i + 1
			for end < len(text) && text[end] >= '0' && text[end] <= '9' {
				end++
			}
			done := false
			for l := end; l > i+1; l-- {
				if n, _ := strconv.Atoi(text[i+1 : l]); n > 0 && n < len(m.groups) {
					b.WriteString(m.groups[n])
					i = l - 1
					done = true
					break
				}
			}
			if !done {
				b.WriteByte('$')
			}
		default:
			b.WriteByte('$')
		}
	}
	return b.String()
}

// nextMatch is the first match at or after the offset, round to the start;
// prevMatch the last one ending at or before it, round to the end.
func nextMatch(ms []searchMatch, after int) (searchMatch, bool) {
	for _, m := range ms {
		if m.from >= after {
			return m, true
		}
	}
	if len(ms) > 0 {
		return ms[0], true
	}
	return searchMatch{}, false
}

func prevMatch(ms []searchMatch, before int) (searchMatch, bool) {
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i].to <= before {
			return ms[i], true
		}
	}
	if len(ms) > 0 {
		return ms[len(ms)-1], true
	}
	return searchMatch{}, false
}

// replaceAllIn is the text with every match replaced.
func replaceAllIn(text string, ms []searchMatch, q searchQuery) string {
	runes := []rune(text)
	var b strings.Builder
	at := 0
	for _, m := range ms {
		b.WriteString(string(runes[at:m.from]))
		b.WriteString(q.replacement(m))
		at = m.to
	}
	b.WriteString(string(runes[at:]))
	return b.String()
}

// gotoTarget is gotoLine's reading of what was typed — a line, a column after
// a colon, a sign for lines from the caret's, a percent of the document — as
// a line and a column from one, or false.
var gotoPattern = regexp.MustCompile(`^([+-])?(\d+)?(:\d+)?(%)?$`)

func gotoTarget(typed string, caretLine, lines int) (line, col int, ok bool) {
	m := gotoPattern.FindStringSubmatch(strings.TrimSpace(typed))
	if m == nil || m[2] == "" && m[3] == "" {
		return 0, 0, false
	}
	line = caretLine
	if m[2] != "" {
		n, _ := strconv.Atoi(m[2])
		switch {
		case m[4] != "":
			pc := float64(n) / 100
			if m[1] != "" {
				sign := 1.0
				if m[1] == "-" {
					sign = -1
				}
				pc = float64(caretLine)/float64(lines) + sign*pc
			}
			line = int(float64(lines)*pc + 0.5)
		case m[1] == "+":
			line = caretLine + n
		case m[1] == "-":
			line = caretLine - n
		default:
			line = n
		}
	}
	col = 1
	if m[3] != "" {
		col, _ = strconv.Atoi(m[3][1:])
	}
	return min(max(line, 1), lines), max(col, 1), true
}

// The panel.

const searchSource = "search"

type editorSearch struct {
	open, goingTo bool
	focus         *widget.Editor // the field to give the focus next frame

	find, replace, line                widget.Editor
	matchCase, regexp, byWord          widget.Bool
	next, prev, replaceOne, replaceAll widget.Clickable
	close, goBtn                       widget.Clickable
	query                              searchQuery
	matches                            []searchMatch
	seen                               int // the surface's version the matches are of
	// marked is the selection the highlights were drawn with: the match it
	// covers is drawn as the current one.
	marked [2]int
	bad    bool
}

// openSearch is openSearchPanel: the selection, when it is one line, is what
// is looked for, and the field takes the focus with its text selected.
func (u *ui) openSearch() {
	e := &u.editor
	sr := &e.search
	if sel := e.surface.ed.SelectedText(); sel != "" && !strings.ContainsAny(sel, "\r\n") {
		sr.find.SetText(sel)
	}
	sr.open, sr.goingTo = true, false
	sr.find.SetCaret(sr.find.Len(), 0)
	sr.focus = &sr.find
	sr.seen = -1
	// Escape in the text closes the panel, after the completion's list,
	// whose keys are registered later and so matched first.
	s := e.surface
	s.ed.RemoveCommands(sr)
	s.ed.RegisterCommand(sr, key.Filter{Name: key.NameEscape}, func(gtx C, _ key.Event) gvcode.EditorEvent {
		s.wantClose = true
		return nil
	})
	u.m.invalidate()
}

func (u *ui) closeSearch() {
	e := &u.editor
	sr := &e.search
	sr.open, sr.goingTo = false, false
	sr.seen = -1
	e.surface.ed.ClearDecorations(searchSource)
	e.surface.ed.RemoveCommands(sr)
	e.focus = true
	u.m.invalidate()
}

// refreshSearch finds again when what is looked for, or the text, changed,
// and highlights what it found.
func (u *ui) refreshSearch() {
	e := &u.editor
	sr := &e.search
	q := searchQuery{
		find: sr.find.Text(), replace: sr.replace.Text(),
		matchCase: sr.matchCase.Value, regexp: sr.regexp.Value, byWord: sr.byWord.Value,
	}
	s := e.surface
	a, b := s.ed.Selection()
	marked := [2]int{min(a, b), max(a, b)}
	if q == sr.query && sr.seen == s.version && marked == sr.marked {
		return
	}
	if q != sr.query || sr.seen != s.version {
		sr.query, sr.seen = q, s.version
		_, ok := q.compile()
		sr.bad = q.find != "" && !ok
		sr.matches = searchMatches(s.text(), q)
	}
	sr.marked = marked
	s.ed.ClearDecorations(searchSource)
	if !sr.open || len(sr.matches) == 0 {
		return
	}
	// .cm-searchMatch: --warning-subtle under a --warning-border outline;
	// the one selected shows the selection under the accent's outline. Over
	// gvcode's own highlights of the selection's other occurrences.
	c := u.th.C
	bg := gvcolor.MakeColor(kit.Mix(c.Warn, c.Bg, 0.1))
	border := gvcolor.MakeColor(kit.Mix(c.Warn, c.Bg, 0.3))
	current := gvcolor.MakeColor(kit.Mix(c.Accent, c.Bg, 0.6))
	decos := make([]decoration.Decoration, 0, len(sr.matches))
	for _, m := range sr.matches {
		d := decoration.Decoration{Source: searchSource, Priority: 1, Start: m.from, End: m.to}
		if m.from == marked[0] && m.to == marked[1] {
			d.Border = &decoration.Border{Color: current}
		} else {
			d.Background, d.Border = &decoration.Background{Color: bg}, &decoration.Border{Color: border}
		}
		decos = append(decos, d)
	}
	_ = s.ed.AddDecorations(decos...)
}

// searchStep is findNext and findPrevious: the match after the selection,
// or before it, selected and shown. With nothing to look for, the panel.
func (u *ui) searchStep(by int) {
	e := &u.editor
	sr := &e.search
	// The query outlives the panel, as searchState does: F3 finds again
	// with the panel closed, and opens it with nothing to look for.
	u.refreshSearch()
	if _, ok := sr.query.compile(); !ok {
		u.openSearch()
		return
	}
	start, end := e.surface.ed.Selection()
	lo, hi := min(start, end), max(start, end)
	var m searchMatch
	var ok bool
	if by > 0 {
		m, ok = nextMatch(sr.matches, hi)
	} else {
		m, ok = prevMatch(sr.matches, lo)
	}
	if ok {
		e.surface.ed.SetCaret(m.to, m.from)
	}
}

// searchReplace is replaceNext: the selection, when it is a match, is
// replaced and the next one selected; otherwise the next one is selected.
func (u *ui) searchReplace() {
	e := &u.editor
	sr := &e.search
	u.refreshSearch()
	start, end := e.surface.ed.Selection()
	lo, hi := min(start, end), max(start, end)
	m, ok := nextMatch(sr.matches, lo)
	if !ok {
		return
	}
	if m.from != lo || m.to != hi {
		e.surface.ed.SetCaret(m.to, m.from)
		return
	}
	with := sr.query.replacement(m)
	e.surface.ed.SetCaret(m.from, m.to)
	if with == "" {
		e.surface.ed.Delete(1)
	} else {
		e.surface.ed.Insert(with)
	}
	e.surface.colour()
	u.editorChanged()
	u.refreshSearch()
	if n, ok := nextMatch(sr.matches, m.from+utf8.RuneCountInString(with)); ok {
		e.surface.ed.SetCaret(n.to, n.from)
	}
}

// searchReplaceAll replaces every match as one edit.
func (u *ui) searchReplaceAll() {
	e := &u.editor
	sr := &e.search
	u.refreshSearch()
	if len(sr.matches) == 0 {
		return
	}
	e.surface.replaceAll(replaceAllIn(e.surface.text(), sr.matches, sr.query))
	u.editorChanged()
	u.refreshSearch()
}

func (u *ui) openGoto() {
	sr := &u.editor.search
	sr.goingTo = true
	sr.line.SetText("")
	sr.focus = &sr.line
	u.m.invalidate()
}

// goToLine moves the caret where the field says, and gives the text the
// focus back.
func (u *ui) goToLine() {
	e := &u.editor
	sr := &e.search
	text := e.surface.text()
	lines := strings.Count(text, "\n") + 1
	caretLine, _ := e.surface.ed.TextView().CaretPos()
	line, col, ok := gotoTarget(sr.line.Text(), caretLine+1, lines)
	if !ok {
		return
	}
	e.surface.jumpTo(line, col)
	sr.goingTo = false
	e.focus = true
	u.m.invalidate()
}

// updateSearch reads the panel's keys and buttons, and what the text's own
// keys asked, before anything is laid out.
func (u *ui) updateSearch(gtx C) {
	e := &u.editor
	sr := &e.search
	s := e.surface
	if s.wantFind {
		s.wantFind = false
		u.openSearch()
	}
	if s.wantGoto {
		s.wantGoto = false
		u.openGoto()
	}
	if s.wantClose {
		s.wantClose = false
		u.closeSearch()
	}
	if s.step != 0 {
		by := s.step
		s.step = 0
		u.searchStep(by)
	}
	// The panel's fields answer searchKeymap's keys scoped to it: F3 and
	// Ctrl+G, Ctrl+F, Escape; Enter finds in the one and replaces in the
	// other.
	var filters []event.Filter
	for _, f := range []*widget.Editor{&sr.find, &sr.replace} {
		filters = append(filters,
			key.Filter{Focus: f, Name: key.NameReturn, Optional: key.ModShift},
			key.Filter{Focus: f, Name: key.NameEnter, Optional: key.ModShift},
			key.Filter{Focus: f, Name: key.NameEscape},
			key.Filter{Focus: f, Name: "F", Required: key.ModShortcut},
			key.Filter{Focus: f, Name: key.NameF3, Optional: key.ModShift},
			key.Filter{Focus: f, Name: "G", Required: key.ModShortcut, Optional: key.ModShift},
		)
	}
	filters = append(filters,
		key.Filter{Focus: &sr.line, Name: key.NameReturn},
		key.Filter{Focus: &sr.line, Name: key.NameEnter},
		key.Filter{Focus: &sr.line, Name: key.NameEscape},
	)
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		back := ke.Modifiers.Contain(key.ModShift)
		switch {
		case gtx.Focused(&sr.line) && ke.Name == key.NameEscape:
			sr.goingTo = false
			e.focus = true
		case gtx.Focused(&sr.line):
			u.goToLine()
		case ke.Name == key.NameEscape:
			u.closeSearch()
		case ke.Name == "F":
			sr.focus = &sr.find
			sr.find.SetCaret(sr.find.Len(), 0)
		case ke.Name == key.NameF3, ke.Name == "G":
			u.searchStep(map[bool]int{false: 1, true: -1}[back])
		case gtx.Focused(&sr.replace):
			u.searchReplace()
		case back:
			u.searchStep(-1)
		default:
			u.searchStep(1)
		}
	}
	if sr.next.Clicked(gtx) {
		u.searchStep(1)
	}
	if sr.prev.Clicked(gtx) {
		u.searchStep(-1)
	}
	if sr.replaceOne.Clicked(gtx) {
		u.searchReplace()
	}
	if sr.replaceAll.Clicked(gtx) {
		u.searchReplaceAll()
	}
	if sr.close.Clicked(gtx) {
		u.closeSearch()
	}
	if sr.goBtn.Clicked(gtx) {
		u.goToLine()
	}
	if sr.open {
		u.refreshSearch()
	}
}

// searchPanels are the panels over the text: CodeMirror's at its top, on
// the light background, a rule under them.
func (u *ui) searchPanels(gtx C) D {
	e := &u.editor
	sr := &e.search
	if !sr.open && !sr.goingTo {
		return D{}
	}
	th, tr, c := u.th, u.tr, u.th.C
	if sr.focus != nil {
		gtx.Execute(key.FocusCmd{Tag: sr.focus})
		sr.focus = nil
	}
	rec := func(gtx C, w layout.Widget) D {
		m := op.Record(gtx.Ops)
		d := layout.Inset{Top: 5, Bottom: 5, Left: 8, Right: 8}.Layout(gtx, w)
		call := m.Stop()
		r := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, d.Size.Y)}
		kit.Fill(gtx, c.Card, r, 0)
		kit.Fill(gtx, c.Border, image.Rect(0, d.Size.Y-gtx.Dp(1), r.Max.X, d.Size.Y), 0)
		call.Add(gtx.Ops)
		return D{Size: r.Max}
	}
	gap := layout.Rigid(layout.Spacer{Width: 6}.Layout)
	button := func(b *widget.Clickable, word string) layout.FlexChild {
		return layout.Rigid(th.Button(b, kit.Secondary, word).Smaller().Layout)
	}
	var rows []layout.FlexChild
	if sr.goingTo {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return rec(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(12, c.Text, tr.T("mibEditor.cm.goToLine")).Layout),
					gap,
					layout.Rigid(th.Field(&sr.line, "").Code().Wide(120).Layout),
					gap,
					button(&sr.goBtn, tr.T("mibEditor.cm.go")),
				)
			})
		}))
	}
	if sr.open {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return rec(gtx, func(gtx C) D {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(th.Field(&sr.find, tr.T("mibEditor.cm.find")).Code().Wrong(sr.bad).Wide(220).Layout),
									gap,
									button(&sr.next, tr.T("mibEditor.cm.next")),
									gap,
									button(&sr.prev, tr.T("mibEditor.cm.previous")),
									gap,
									layout.Rigid(th.Checkbox(&sr.matchCase, tr.T("mibEditor.cm.matchCase")).Layout),
									gap,
									layout.Rigid(th.Checkbox(&sr.regexp, tr.T("mibEditor.cm.regexp")).Layout),
									gap,
									layout.Rigid(th.Checkbox(&sr.byWord, tr.T("mibEditor.cm.byWord")).Layout),
								)
							}),
							layout.Rigid(layout.Spacer{Height: 5}.Layout),
							layout.Rigid(func(gtx C) D {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(th.Field(&sr.replace, tr.T("mibEditor.cm.replace")).Code().Wide(220).Layout),
									gap,
									button(&sr.replaceOne, tr.T("mibEditor.cm.replaceOne")),
									gap,
									button(&sr.replaceAll, tr.T("mibEditor.cm.replaceAll")),
								)
							}),
						)
					}),
					layout.Rigid(th.IconButton(&sr.close, "x").Smaller().Layout),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}
