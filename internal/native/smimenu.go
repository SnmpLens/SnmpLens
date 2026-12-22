package native

import (
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"SnmpLens/pkg/mib"
)

// What a right-click in the MIB editor's text offers, or Shift+F10: the
// editing every text has, what the editor already does from its keys and its
// hover card, and what SnmpLens knows of the word under the pointer — where it
// is defined, its OID, its place in the tree, a GET or a WALK of it. An entry
// is offered only where it applies. This menu is the native window's own; the
// webview's editor has CodeMirror's keys and no menu.

// textEntry is one entry of the menu, or a line between two groups. key is the
// whole i18n key, args its values; code is the rule a fix or a mute is about,
// symbol the diagnostic's.
type textEntry struct {
	action string
	key    string
	args   []any
	icon   string
	hint   string
	off    bool
	line   bool
	code   string
	symbol string
}

// textAbout is what the menu is about: the place it was opened at and what
// the editor knows of the word there.
type textAbout struct {
	undo, redo bool
	// diags are the problems underlined at the place, with what can be done
	// about each.
	diags           []mib.Diagnostic
	canFix, canMute func(mib.Diagnostic) bool
	// word is the name at the place, defined here when the file defines it,
	// else in the module that does.
	word string
	here bool
	in   string
	// oid is what the loaded MIBs give the word, inTree whether the tree has
	// that node, get and walk what the tree's menu offers on it.
	oid       string
	inTree    bool
	get, walk bool
	// highlight offers to mark every place the word is written.
	highlight bool
	// ask offers the assistant.
	ask bool
}

// textMenu is the menu for what it is about.
func textMenu(a textAbout) []textEntry {
	var problems []*textEntry
	seen := map[string]bool{}
	for _, d := range a.diags {
		if seen[d.Code] {
			continue
		}
		seen[d.Code] = true
		if a.canFix != nil && a.canFix(d) {
			problems = append(problems, &textEntry{action: "fix", key: "mibEditor.textMenu.fix", args: []any{"code", d.Code}, icon: "check", code: d.Code, symbol: d.Symbol})
		}
		if a.canMute != nil && a.canMute(d) {
			problems = append(problems, &textEntry{action: "mute", key: "mibEditor.cm.mute", args: []any{"code", d.Code}, icon: "eye-off", code: d.Code})
		}
	}
	when := func(ok bool, e textEntry) *textEntry {
		if !ok {
			return nil
		}
		return &e
	}
	definition := when(a.here, textEntry{action: "definition", key: "mibEditor.textMenu.goToDefinition", icon: "target", hint: "F12"})
	if !a.here && a.in != "" {
		definition = &textEntry{action: "definition", key: "mibEditor.textMenu.goToDefinitionIn", args: []any{"module", a.in}, icon: "target", hint: "F12"}
	}
	word := []*textEntry{
		definition,
		when(a.oid != "", textEntry{action: "copyOid", key: "mib.contextMenu.copyOid", icon: "copy"}),
		when(a.inTree, textEntry{action: "showInTree", key: "mibEditor.fileMenu.showInTree", icon: "list-filter"}),
		when(a.get, textEntry{action: "get", key: "mib.contextMenu.snmpGet", icon: "download"}),
		when(a.walk, textEntry{action: "walk", key: "mib.contextMenu.snmpWalk", icon: "footprints"}),
		when(a.highlight, textEntry{action: "highlight", key: "mibEditor.textMenu.highlight", args: []any{"name", a.word}, icon: "eye"}),
	}
	history := []*textEntry{
		{action: "undo", key: "mibEditor.undo", icon: "undo-2", hint: shortcut("Z"), off: !a.undo},
		{action: "redo", key: "mibEditor.redo", icon: "redo-2", hint: shortcut("Y"), off: !a.redo},
	}
	clip := []*textEntry{
		{action: "cut", key: "mibEditor.textMenu.cut", hint: shortcut("X")},
		{action: "copy", key: "mibEditor.textMenu.copy", icon: "copy", hint: shortcut("C")},
		{action: "paste", key: "mibEditor.textMenu.paste", hint: shortcut("V")},
		{action: "selectAll", key: "mibEditor.textMenu.selectAll", hint: shortcut("A")},
	}
	text := []*textEntry{
		{action: "comment", key: "mibEditor.textMenu.toggleComment", hint: shortcut("/")},
		{action: "find", key: "mibEditor.cm.find", icon: "search", hint: shortcut("F")},
		{action: "goToLine", key: "mibEditor.cm.goToLine", icon: "arrow-right-to-line", hint: shortcut("Alt+G")},
	}
	ask := []*textEntry{when(a.ask, textEntry{action: "ask", key: "native.assistant.ask", icon: "message-square"})}
	var out []textEntry
	for _, g := range [][]*textEntry{problems, ask, word, history, clip, text} {
		var items []textEntry
		for _, e := range g {
			if e != nil {
				items = append(items, *e)
			}
		}
		if len(items) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, textEntry{line: true})
		}
		out = append(out, items...)
	}
	return out
}

// shortcut writes a key with the shortcut modifier as the system writes it.
func shortcut(k string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + strings.ReplaceAll(k, "Alt+", "⌥")
	}
	return "Ctrl+" + k
}

// definitionOf says where a word is defined: in the file, by its outline; or
// in another module, the one it is the name of or the one the loaded MIBs say
// defines it. Nothing for the file's own module, or a word nothing defines.
func definitionOf(word, module string, outline []mib.OutlineItem, cat mib.Catalogue, files []mib.FileInfo) (here *mib.OutlineItem, in string) {
	if word == "" || word == module {
		return nil, ""
	}
	for i := range outline {
		if outline[i].Name == word {
			return &outline[i], ""
		}
	}
	if slices.Contains(cat.Modules, word) || slices.ContainsFunc(files, func(f mib.FileInfo) bool { return f.Module == word }) {
		return nil, word
	}
	if sy := symbolNamed(cat, word, module); sy != nil && sy.Module != module {
		return nil, sy.Module
	}
	return nil, ""
}

// symbolNamed is the loaded MIBs' definition of a name: the file's own module's
// when it is loaded, else the first that defines it.
func symbolNamed(cat mib.Catalogue, name, module string) *mib.Symbol {
	var first *mib.Symbol
	for i := range cat.Symbols {
		if cat.Symbols[i].Name != name {
			continue
		}
		if cat.Symbols[i].Module == module {
			return &cat.Symbols[i]
		}
		if first == nil {
			first = &cat.Symbols[i]
		}
	}
	return first
}

// smiWordAt is the SMI name the offset is in or just after: letters, figures
// and underscores, and a hyphen between two of the first two — mib-2,
// RFC1213-MIB — never two, which start a comment. -1 when there is none.
func smiWordAt(text []rune, at int) (int, int) {
	at = min(max(at, 0), len(text))
	from, to := at, at
	for from > 0 && joins(text, from-1) {
		from--
	}
	for to < len(text) && joins(text, to) {
		to++
	}
	// A hyphen is never the first or the last of a name.
	for from < to && text[from] == '-' {
		from++
	}
	for to > from && text[to-1] == '-' {
		to--
	}
	if from == to {
		return -1, -1
	}
	return from, to
}

func nameRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// joins says whether the rune at i belongs to a name: a hyphen only between
// two runes that do.
func joins(text []rune, i int) bool {
	if text[i] != '-' {
		return nameRune(text[i])
	}
	return i > 0 && i+1 < len(text) && nameRune(text[i-1]) && nameRune(text[i+1])
}

// maxOccurrences bounds what one highlight marks.
const maxOccurrences = 2000

// occurrencesOf are the places the name is written as a whole name, as rune
// offsets: mib is not found in mib-2, nor ifIndex in ifIndexMapping.
func occurrencesOf(text, name string) [][2]int {
	if name == "" {
		return nil
	}
	n := utf8.RuneCountInString(name)
	var out [][2]int
	runes, bytes := 0, 0
	for len(out) < maxOccurrences {
		i := strings.Index(text[bytes:], name)
		if i < 0 {
			break
		}
		at := bytes + i
		runes += utf8.RuneCountInString(text[bytes:at])
		end := at + len(name)
		if !nameContinues(text[:at], true) && !nameContinues(text[end:], false) {
			out = append(out, [2]int{runes, runes + n})
		}
		// On past the first rune of the match.
		_, size := utf8.DecodeRuneInString(text[at:])
		bytes = at + size
		runes++
	}
	return out
}

// nameContinues says whether the name a match is part of goes on beyond it,
// before it when back, after it otherwise: a name rune there, or a hyphen
// with a name rune beyond it.
func nameContinues(s string, back bool) bool {
	next := func(s string) (rune, string) {
		if back {
			r, n := utf8.DecodeLastRuneInString(s)
			return r, s[:len(s)-n]
		}
		r, n := utf8.DecodeRuneInString(s)
		return r, s[n:]
	}
	if s == "" {
		return false
	}
	r, rest := next(s)
	if nameRune(r) {
		return true
	}
	if r != '-' || rest == "" {
		return false
	}
	r, _ = next(rest)
	return nameRune(r)
}

// textChange is one change of a text, in rune offsets.
type textChange struct {
	from, to int
	insert   string
}

// commentToken is the SMI's comment, as smiLanguage.js declares it.
const commentToken = "--"

// toggleLineComment is @codemirror/commands' toggleLineComment over one
// selection: when a line it covers is not commented, every line that is not
// blank is, at the indentation of the least indented; otherwise the comment
// and the space after it are taken off each. A selection ending at the start
// of a line does not cover it.
func toggleLineComment(text []rune, from, to int) (changes []textChange, adding bool) {
	type line struct {
		start, indent, comment int
		empty, single          bool
	}
	var lines []line
	minIndent := -1
	lineAt := func(pos int) (start, end int) {
		start, end = pos, pos
		for start > 0 && text[start-1] != '\n' {
			start--
		}
		for end < len(text) && text[end] != '\n' {
			end++
		}
		return start, end
	}
	for pos := from; pos <= to; {
		start, end := lineAt(pos)
		if from == to || to > start {
			indent := start
			for indent < end && (text[indent] == ' ' || text[indent] == '\t') {
				indent++
			}
			l := line{start: start, indent: indent - start, comment: -1, empty: indent == end}
			if indent+len(commentToken) <= end && string(text[indent:indent+len(commentToken)]) == commentToken {
				l.comment = indent - start
			}
			if !l.empty && (minIndent < 0 || l.indent < minIndent) {
				minIndent = l.indent
			}
			lines = append(lines, l)
		}
		pos = end + 1
	}
	if minIndent >= 0 {
		for i := range lines {
			if !lines[i].empty {
				lines[i].indent = minIndent
			}
		}
	}
	if len(lines) == 1 {
		lines[0].single = true
	}
	if slices.ContainsFunc(lines, func(l line) bool { return l.comment < 0 && (!l.empty || l.single) }) {
		for _, l := range lines {
			if l.single || !l.empty {
				at := l.start + l.indent
				changes = append(changes, textChange{from: at, to: at, insert: commentToken + " "})
			}
		}
		return changes, true
	}
	for _, l := range lines {
		if l.comment < 0 {
			continue
		}
		at := l.start + l.comment
		end := at + len(commentToken)
		if end < len(text) && text[end] == ' ' {
			end++
		}
		changes = append(changes, textChange{from: at, to: end})
	}
	return changes, false
}

// applyChanges writes changes, in order and apart, into a text.
func applyChanges(text []rune, changes []textChange) string {
	var b strings.Builder
	at := 0
	for _, c := range changes {
		b.WriteString(string(text[at:c.from]))
		b.WriteString(c.insert)
		at = c.to
	}
	b.WriteString(string(text[at:]))
	return b.String()
}

// mapThrough is where an offset is once the changes are made: after what is
// inserted at it when after is set, at the start of what is taken out around
// it.
func mapThrough(changes []textChange, p int, after bool) int {
	shift := 0
	for _, c := range changes {
		n := utf8.RuneCountInString(c.insert)
		switch {
		case p > c.to || (p == c.to && c.from < c.to):
			shift += n - (c.to - c.from)
			continue
		case p < c.from:
			return p + shift
		case c.from == c.to:
			if after {
				shift += n
			}
			return p + shift
		}
		return c.from + shift
	}
	return p + shift
}
