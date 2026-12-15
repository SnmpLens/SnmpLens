package native

import (
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

func matched(text string, q searchQuery) []string {
	runes := []rune(text)
	var out []string
	for _, m := range searchMatches(text, q) {
		out = append(out, string(runes[m.from:m.to]))
	}
	return out
}

// What is found is SearchQuery's: case ignored unless asked, \n and \t in a
// plain search, a whole word at a word's edges, a regular expression in
// multiline mode, empty matches left out.
func TestTheSearchFindsWhatCodeMirrorFinds(t *testing.T) {
	text := "ifIndex IFINDEX xifIndex ifIndex_2\nété Été\n  a.b"
	for _, c := range []struct {
		q    searchQuery
		want string
	}{
		{searchQuery{find: "ifindex"}, "ifIndex|IFINDEX|ifIndex|ifIndex"},
		{searchQuery{find: "ifIndex", matchCase: true}, "ifIndex|ifIndex|ifIndex"},
		{searchQuery{find: "ifindex", byWord: true}, "ifIndex|IFINDEX"},
		{searchQuery{find: "été"}, "été|Été"},
		{searchQuery{find: `_2\n`}, "_2\n"},
		{searchQuery{find: `.b`}, ".b"},
		{searchQuery{find: `.b`, byWord: true}, ".b"},
		{searchQuery{find: `^\s+a`, regexp: true}, "  a"},
		{searchQuery{find: `if(\w)`, regexp: true}, "ifI|IFI|ifI|ifI"},
		{searchQuery{find: `x*`, regexp: true}, "x|X|x|x|x"},
		{searchQuery{find: `(`, regexp: true}, ""},
		{searchQuery{find: ""}, ""},
		{searchQuery{find: "aaa"}, ""},
	} {
		if got := strings.Join(matched(text, c.q), "|"); got != c.want {
			t.Errorf("%+v: %q, want %q", c.q, got, c.want)
		}
	}
	// Matches do not overlap.
	if got := matched("aaaa", searchQuery{find: "aa"}); len(got) != 2 {
		t.Errorf("aa in aaaa: %v", got)
	}
}

func TestTheReplacementIsCodeMirrors(t *testing.T) {
	text := "ifIndex ifDescr"
	for _, c := range []struct {
		q    searchQuery
		want string
	}{
		{searchQuery{find: "if", replace: "IF"}, "IFIndex IFDescr"},
		{searchQuery{find: `if(\w+)`, replace: "$1-$&-$$-$9-$", regexp: true}, "Index-ifIndex-$-$9-$ Descr-ifDescr-$-$9-$"},
		{searchQuery{find: "if", replace: `\t`}, "\tIndex \tDescr"},
		{searchQuery{find: "ifIndex ", replace: ""}, "ifDescr"},
	} {
		if got := replaceAllIn(text, searchMatches(text, c.q), c.q); got != c.want {
			t.Errorf("%+v: %q, want %q", c.q, got, c.want)
		}
	}
	// $12 is group 12 when there are twelve, else group 1 and a 2.
	m := searchMatch{groups: []string{"all", "one"}}
	if got := (searchQuery{replace: "$12", regexp: true}).replacement(m); got != "one2" {
		t.Errorf("$12 with one group: %q", got)
	}
}

func TestGoingToALineReadsWhatGotoLineReads(t *testing.T) {
	for _, c := range []struct {
		typed     string
		line, col int
		ok        bool
	}{
		{"12", 12, 1, true},
		{"12:5", 12, 5, true},
		{"+3", 13, 1, true},
		{"-3", 7, 1, true},
		{"50%", 50, 1, true},
		{":4", 10, 4, true},
		{"500", 100, 1, true},
		{"0", 1, 1, true},
		{"", 0, 0, false},
		{"abc", 0, 0, false},
		{"+", 0, 0, false},
	} {
		line, col, ok := gotoTarget(c.typed, 10, 100)
		if ok != c.ok || ok && (line != c.line || col != c.col) {
			t.Errorf("%q: %d:%d %v, want %d:%d %v", c.typed, line, col, ok, c.line, c.col, c.ok)
		}
	}
}

// Ctrl+F opens the panel on the selection; Enter and F3 go forward, Shift
// back, round the ends; Replace replaces the match selected and selects the
// next; Replace all is one edit; Escape closes it from the field or from the
// text; Ctrl+Alt+G goes to a line.
func TestTheEditorSearchesAndReplaces(t *testing.T) {
	s, e := editorShell(t)
	s.app.edFiles["ACME-MIB"] = "ACME-MIB DEFINITIONS ::= BEGIN\nfoo bar foo\nFOO\nEND\n"
	s.openFile(e, "ACME-MIB")
	sr := &e.search
	sel := func() string {
		a, b := e.surface.ed.Selection()
		r := []rune(e.buffer)
		return string(r[min(a, b):max(a, b)])
	}
	at := func() int { a, b := e.surface.ed.Selection(); return min(a, b) }

	// The first foo selected, Ctrl+F.
	from := strings.Index(e.buffer, "foo")
	e.surface.ed.SetCaret(from+3, from)
	e.focus = true
	s.frame()
	s.press("F", key.ModShortcut)
	s.frame()
	if !sr.open || sr.find.Text() != "foo" || !s.gtx.Focused(&sr.find) {
		t.Fatalf("Ctrl+F: open %v, %q, focused %v", sr.open, sr.find.Text(), s.gtx.Focused(&sr.find))
	}
	if len(sr.matches) != 3 {
		t.Fatalf("%d matches of foo", len(sr.matches))
	}
	s.press(key.NameReturn, 0)
	if at() != strings.LastIndex(e.buffer, "foo") || sel() != "foo" {
		t.Errorf("Enter: at %d, %q", at(), sel())
	}
	s.press(key.NameReturn, 0)
	if sel() != "FOO" {
		t.Errorf("Enter again: %q", sel())
	}
	s.press(key.NameReturn, 0)
	if at() != from {
		t.Errorf("Enter round the end: at %d", at())
	}
	s.press(key.NameReturn, key.ModShift)
	if sel() != "FOO" {
		t.Errorf("Shift+Enter round the start: %q", sel())
	}

	// Match case leaves FOO out.
	sr.matchCase.Value = true
	s.frame()
	if len(sr.matches) != 2 {
		t.Errorf("match case: %d matches", len(sr.matches))
	}

	// Replace: the selection is not a match, so the next is selected; then
	// it is replaced and the one after selected.
	s.gtx.Execute(key.FocusCmd{Tag: &sr.replace})
	s.frame()
	s.r.Queue(key.EditEvent{Text: "qux"})
	s.frame()
	e.surface.ed.SetCaret(0, 0)
	s.press(key.NameReturn, 0)
	if at() != from || sel() != "foo" {
		t.Fatalf("Replace on no match: at %d, %q", at(), sel())
	}
	s.press(key.NameReturn, 0)
	if !strings.Contains(e.buffer, "qux bar foo") || sel() != "foo" {
		t.Errorf("Replace: %q, selected %q", e.buffer, sel())
	}
	s.push(&sr.replaceAll)
	if !strings.Contains(e.buffer, "qux bar qux\nFOO") || !e.dirty() {
		t.Errorf("Replace all: %q", e.buffer)
	}
	if !e.surface.undo() || !strings.Contains(e.surface.text(), "qux bar foo\nFOO") {
		t.Errorf("Replace all is not one edit: %q", e.surface.text())
	}

	// Escape from the field closes it and the highlights with it.
	s.gtx.Execute(key.FocusCmd{Tag: &sr.find})
	s.frame()
	s.press(key.NameEscape, 0)
	if sr.open {
		t.Error("Escape left the panel open")
	}
	// F3 with the panel closed finds again with the last query.
	s.frame()
	e.surface.ed.SetCaret(0, 0)
	s.press(key.NameF3, 0)
	if sel() != "foo" || sr.open {
		t.Errorf("F3 with the panel closed: %q, open %v", sel(), sr.open)
	}
	// Escape from the text closes the panel too.
	s.press("F", key.ModShortcut)
	s.frame()
	e.focus = true
	s.frame()
	s.press(key.NameEscape, 0)
	if sr.open {
		t.Error("Escape in the text left the panel open")
	}

	// Ctrl+Alt+G, 3, Enter.
	s.frame()
	s.press("G", key.ModShortcut|key.ModAlt)
	s.frame()
	if !sr.goingTo || !s.gtx.Focused(&sr.line) {
		t.Fatalf("Ctrl+Alt+G: %v", sr.goingTo)
	}
	s.r.Queue(key.EditEvent{Text: "3"})
	s.frame()
	s.press(key.NameReturn, 0)
	if line, _ := e.surface.ed.TextView().CaretPos(); line != 2 || sr.goingTo {
		t.Errorf("go to 3: line %d, panel %v", line+1, sr.goingTo)
	}
}

// The problem table's grip is ProblemTable.svelte's: dragged, the table
// follows the pointer though the grip moves with it; the arrows move it by
// 20, Shift by 80; it is never under 72 nor so tall the editor has less
// than 180.
func TestTheProblemTableIsResizedByItsGrip(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	s.settle("the problems", func() bool { return len(e.an.Diagnostics) > 0 })
	s.frame()
	tb := &e.table
	if tb.drawnAt != 180 {
		t.Fatalf("the table is %d tall, want 180", tb.drawnAt)
	}
	x := float32(s.size.X - 300)
	ptr := func(kind pointer.Kind, y float32) {
		ev := pointer.Event{Kind: kind, Source: pointer.Mouse, Position: f32.Pt(x, y)}
		if kind != pointer.Release {
			ev.Buttons = pointer.ButtonPrimary
		}
		s.r.Queue(ev)
		s.frame()
	}
	grip := float32(-1)
	for y := float32(s.size.Y - 1); y > 200 && grip < 0; y -= 3 {
		ptr(pointer.Press, y)
		if tb.resize.Dragging() {
			grip = y
		}
		ptr(pointer.Release, y)
	}
	if grip < 0 {
		t.Fatal("no grip above the table")
	}
	ptr(pointer.Press, grip)
	ptr(pointer.Move, grip-50)
	ptr(pointer.Move, grip-100)
	if tb.drawnAt != 280 {
		t.Errorf("dragged up 100: %d tall, want 280", tb.drawnAt)
	}
	ptr(pointer.Move, grip-2000)
	if tb.drawnAt != tb.limit {
		t.Errorf("dragged past the top: %d tall, the column allows %d", tb.drawnAt, tb.limit)
	}
	ptr(pointer.Move, grip+2000)
	if tb.drawnAt != 72 {
		t.Errorf("dragged past the bottom: %d tall", tb.drawnAt)
	}
	ptr(pointer.Release, grip+2000)

	s.press(key.NameUpArrow, 0)
	s.frame()
	s.press(key.NameUpArrow, key.ModShift)
	s.frame()
	if tb.drawnAt != 172 {
		t.Errorf("Up and Shift+Up from 72: %d", tb.drawnAt)
	}
	s.press(key.NameDownArrow, 0)
	s.frame()
	if tb.drawnAt != 152 {
		t.Errorf("Down: %d", tb.drawnAt)
	}
}
