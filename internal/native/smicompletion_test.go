package native

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/mib"
)

// The word is matchBefore(/[A-Za-z][A-Za-z0-9_-]*/): the run before the
// caret, from its first letter.
func TestTheCompletionWordIsTheWebviews(t *testing.T) {
	for _, c := range []struct {
		text  string
		caret int
		want  int
	}{
		{"foo ifI", 7, 4},
		{"1bar", 4, 1},
		{"x-", 2, 0},
		{"a_b-c9", 6, 0},
		{"12", 2, -1},
		{"", 0, -1},
		{"ifIndex.", 8, -1},
		{"(ifI", 4, 1},
		{"ifIndex", 3, 0},
	} {
		if got := completionWord([]rune(c.text), c.caret); got != c.want {
			t.Errorf("%q at %d: %d, want %d", c.text, c.caret, got, c.want)
		}
	}
}

func TestTheCompletionOffersWhatTheWebviewOffers(t *testing.T) {
	syms := []mib.Symbol{{Name: "ifIndex"}, {Name: "IfThing"}, {Name: "ifDescr"}, {Name: "sysDescr"}, {Name: "if"}}
	names := func(list []mib.Symbol) []string {
		var out []string
		for _, s := range list {
			out = append(out, s.Name)
		}
		return out
	}
	// Whatever the case, in the catalogue's order, the word itself left out.
	if got := names(completionOptions(syms, "if")); !slices.Equal(got, []string{"ifIndex", "IfThing", "ifDescr"}) {
		t.Errorf("if: %v", got)
	}
	var many []mib.Symbol
	for i := range 80 {
		many = append(many, mib.Symbol{Name: fmt.Sprintf("ab%d", i)})
	}
	if got := completionOptions(many, "ab"); len(got) != completionMax {
		t.Errorf("%d offered of 80", len(got))
	}
	toks := tokeniseSMI("x \"ab ifI\" -- ifI\nifI")
	at := func(s string, n int) int { // the rune offset of the nth s
		i := 0
		for range n {
			i += strings.Index("x \"ab ifI\" -- ifI\nifI"[i:], s) + 1
		}
		return i - 1
	}
	for _, c := range []struct {
		at   int
		want bool
	}{{at("ifI", 1), true}, {at("ifI", 2), true}, {at("ifI", 3), false}, {0, false}} {
		if got := inProse(toks, c.at); got != c.want {
			t.Errorf("in prose at %d: %v", c.at, got)
		}
	}
}

// Typed, two letters open the list; the arrows move in it and Enter writes
// the name over the word, never a line break; Escape closes it alone; a
// comment and a string open nothing; Ctrl+Space opens it on one letter.
func TestTheEditorCompletesFromTheLoadedTree(t *testing.T) {
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	s.settle("the catalogue", func() bool { return len(e.catalogue.Symbols) > 0 })
	e.surface.jumpTo(5, 1)
	comp := e.surface.comp

	s.typeText(e, "i")
	if comp.open {
		t.Fatal("one letter opened the list")
	}
	s.typeText(e, "f")
	if !comp.open || len(comp.items) != 2 {
		t.Fatalf("if: open %v, %+v", comp.open, comp.items)
	}
	s.press(key.NameDownArrow, 0)
	s.press(key.NameReturn, 0)
	s.frame()
	if comp.open || !strings.HasSuffix(e.buffer, "END\nifDescr") {
		t.Fatalf("Down and Enter: open %v, buffer %q", comp.open, e.buffer)
	}

	s.typeText(e, " sy")
	if !comp.open || comp.items[0].Name != "sysDescr" {
		t.Fatalf("sy: %+v", comp.items)
	}
	s.press(key.NameEscape, 0)
	if comp.open || e.src == nil {
		t.Fatalf("Escape: list open %v, file %v", comp.open, e.src)
	}
	if !strings.HasSuffix(e.buffer, "ifDescr sy") {
		t.Errorf("Escape changed the text: %q", e.buffer)
	}

	s.typeText(e, "\n-- ifI")
	if comp.open {
		t.Error("a comment opened the list")
	}
	s.typeText(e, "\n\"ifI")
	if comp.open {
		t.Error("a string opened the list")
	}
	s.typeText(e, "\"\ns")
	s.press(key.NameSpace, key.ModCtrl)
	if !comp.open || comp.items[0].Name != "sysDescr" {
		t.Errorf("Ctrl+Space on one letter: %v %+v", comp.open, comp.items)
	}
	// The caret moved off the word closes it.
	e.surface.ed.SetCaret(0, 0)
	comp.OnText(e.surface.ed.GetCompletionContext())
	if comp.open {
		t.Error("the caret moved away and the list stayed")
	}
}

// The word under the pointer, once it rests there: the loaded tree's name
// with its module, OID and description; over an underline, the diagnostic
// with the fix and the mute actionsFor offers, and nothing for an error.
func TestTheEditorSaysWhatIsUnderThePointer(t *testing.T) {
	was := hoverAfter
	hoverAfter = 0
	t.Cleanup(func() { hoverAfter = was })
	s, e := editorShell(t)
	s.openFile(e, "ACME-MIB")
	s.settle("the catalogue", func() bool { return len(e.catalogue.Symbols) > 0 })
	e.catalogue.Symbols[0].Oid, e.catalogue.Symbols[0].Description = "1.3.6.1.2.1.2.2.1.1", "A unique value."
	e.surface.jumpTo(4, 1)
	s.typeText(e, "ifIndex ")
	// The analysis of what was typed, and not the one the file opened with: it
	// would come later, over the diagnostics this test puts there.
	s.settle("the analysis", func() bool { return !e.checking && len(e.surface.diags) > 0 })
	h := &e.surface.hover

	move := func(p image.Point) {
		s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(p.X), float32(p.Y))})
		s.frame()
		s.frame()
	}
	move(image.Pt(1000, 300))
	if !h.over {
		t.Fatal("the pointer is not over the editor")
	}
	origin := h.origin
	// The middle of a word's first letter, in the window.
	wordAt := func(word string) image.Point {
		off := utf8.RuneCountInString(e.buffer[:strings.Index(e.buffer, word)])
		at := e.surface.ed.TextView().RuneCoords(off + 1).Round()
		return origin.Add(image.Pt(at.X+e.surface.ed.GutterWidth(), at.Y-4))
	}

	move(wordAt("ifIndex"))
	if !h.shown || h.symbol == nil || h.symbol.Name != "ifIndex" || len(h.diags) != 0 {
		t.Fatalf("over ifIndex: shown %v, %+v, %+v", h.shown, h.symbol, h.diags)
	}
	move(wordAt("END"))
	if h.shown {
		t.Error("the card stayed over a word nothing defines")
	}
	move(wordAt("Integerr32"))
	if !h.shown || len(h.diags) != 1 || h.diags[0].Code != "unknown-type" {
		t.Fatalf("over the error: shown %v, %+v", h.shown, h.diags)
	}
	if a := h.actions; a.canFix(h.diags[0]) || a.canMute(h.diags[0]) {
		t.Error("an error offers a fix or a mute")
	}

	// Advice with a fix: both are offered, and each does what the table's
	// buttons do.
	advice := mib.Diagnostic{Line: 3, Column: 12, Severity: "warning", Code: "unused-import", Message: "imported, never used", Symbol: "Integerr32"}
	e.surface.setDiagnostics([]mib.Diagnostic{advice}, s.u.th.C)
	move(wordAt("Integerr32").Add(image.Pt(3, 0)))
	if !h.shown || len(h.diags) != 1 || !h.actions.canFix(advice) || !h.actions.canMute(advice) {
		t.Fatalf("over the advice: shown %v, %+v", h.shown, h.diags)
	}
	s.push(&h.fixes[0])
	s.settle("the fix", func() bool {
		s.app.edMu.Lock()
		defer s.app.edMu.Unlock()
		return slices.Contains(s.app.quick, "unused-import:Integerr32")
	})
	if h.shown {
		t.Error("the card stayed open after its fix")
	}
	e.surface.setDiagnostics([]mib.Diagnostic{advice}, s.u.th.C)
	move(wordAt("Integerr32"))
	s.push(&h.mute[0])
	// Muting analyses the file again, and the answer closes the card: waited
	// for, or it closes the one opened next.
	s.settle("muted", func() bool { return slices.Contains(e.muted, "unused-import") && !e.checking })

	// Typing closes it; so does the pointer leaving the editor.
	move(wordAt("ifIndex").Add(image.Pt(2, 0)))
	if !h.shown {
		t.Fatal("the card did not open again")
	}
	move(image.Pt(5, 5))
	if h.shown {
		t.Error("the card stayed with the pointer outside the editor")
	}
}
