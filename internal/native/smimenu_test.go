package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/mib"
)

// Ctrl+/ is @codemirror/commands' toggleLineComment with SMI's "--": the
// cases below are what CodeMirror does to the same text and selection.
func TestCtrlSlashCommentsAsCodeMirrorDoes(t *testing.T) {
	for _, c := range []struct {
		name       string
		text       string
		from, to   int
		want       string
		start, end int // the selection after, from and to mapped
	}{
		{"a line, the caret in it", "abc\ndef\n", 1, 1, "-- abc\ndef\n", 4, 4},
		{"the caret at the line's start goes after the comment", "abc\n", 0, 0, "-- abc\n", 3, 3},
		{"a commented line is uncommented, its space with it", "-- abc\n", 4, 4, "abc\n", 1, 1},
		{"a comment with no space", "--abc\n", 3, 3, "abc\n", 1, 1},
		{"at the least indentation", "  ab\n    cd\n", 0, 11, "  -- ab\n  --   cd\n", 0, 17},
		{"a blank line in between is left", "a\n\nb\n", 0, 4, "-- a\n\n-- b\n", 3, 10},
		{"one line uncommented comments them all", "-- a\nb\n", 0, 6, "-- -- a\n-- b\n", 3, 12},
		{"every line commented is uncommented", "-- a\n  -- b\n", 0, 11, "a\n  b\n", 0, 5},
		{"a selection ending at a line's start leaves that line", "a\nb\n", 0, 2, "-- a\nb\n", 3, 5},
		{"an empty line alone is commented", "a\n\nb", 2, 2, "a\n-- \nb", 5, 5},
		{"an empty text", "", 0, 0, "-- ", 3, 3},
		{"wide characters before", "é ü\nx", 1, 1, "-- é ü\nx", 4, 4},
	} {
		text := []rune(c.text)
		changes, adding := toggleLineComment(text, c.from, c.to)
		got := applyChanges(text, changes)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
			continue
		}
		if s, e := mapThrough(changes, c.from, adding), mapThrough(changes, c.to, adding); s != c.start || e != c.end {
			t.Errorf("%s: the selection went to %d-%d, want %d-%d", c.name, s, e, c.start, c.end)
		}
	}
}

// A name of SMI holds a hyphen between two of its letters, never two, which
// start a comment.
func TestAnSMINameIsReadWithItsHyphens(t *testing.T) {
	for _, c := range []struct {
		text string
		at   int
		want string
	}{
		{"{ mib-2 7 }", 4, "mib-2"},
		{"{ mib-2 7 }", 7, "mib-2"},
		{"FROM RFC1213-MIB;", 12, "RFC1213-MIB"},
		{"ifIndex--comment", 3, "ifIndex"},
		{"x ::= { y }", 3, ""},
		{"-a-", 1, "a"},
		{"ifDescr", 7, "ifDescr"},
		{"", 0, ""},
	} {
		text := []rune(c.text)
		from, to := smiWordAt(text, c.at)
		got := ""
		if from >= 0 {
			got = string(text[from:to])
		}
		if got != c.want {
			t.Errorf("%q at %d: %q, want %q", c.text, c.at, got, c.want)
		}
	}
}

func TestANameIsHighlightedWhereItIsWrittenWhole(t *testing.T) {
	text := "mib mib-2 mibX xmib é mib--c {mib}"
	got := occurrencesOf(text, "mib")
	want := [][2]int{{0, 3}, {22, 25}, {30, 33}}
	if !slices.Equal(got, want) {
		t.Errorf("mib is at %v, want %v", got, want)
	}
	if got := occurrencesOf(text, "mib-2"); !slices.Equal(got, [][2]int{{4, 9}}) {
		t.Errorf("mib-2 is at %v", got)
	}
	if got := occurrencesOf(strings.Repeat("a ", maxOccurrences+10), "a"); len(got) != maxOccurrences {
		t.Errorf("%d places marked, the bound is %d", len(got), maxOccurrences)
	}
}

func TestADefinitionIsLookedForHereThenInTheModules(t *testing.T) {
	outline := []mib.OutlineItem{{Name: "acmeTemp", Line: 4, Column: 1}}
	cat := mib.Catalogue{
		Modules: []string{"IF-MIB"},
		Symbols: []mib.Symbol{{Name: "ifIndex", Module: "IF-MIB"}, {Name: "acmeTemp", Module: "OLD-ACME-MIB"}, {Name: "acmeTemp", Module: "ACME-MIB"}},
	}
	files := []mib.FileInfo{{Name: "acme.txt", Module: "ACME-SMI"}}
	for _, c := range []struct {
		word, here, in string
	}{
		{"acmeTemp", "acmeTemp", ""},
		{"ifIndex", "", "IF-MIB"},
		{"IF-MIB", "", "IF-MIB"},
		{"ACME-SMI", "", "ACME-SMI"},
		{"ACME-MIB", "", ""},
		{"nothing", "", ""},
		{"", "", ""},
	} {
		here, in := definitionOf(c.word, "ACME-MIB", outline, cat, files)
		got := ""
		if here != nil {
			got = here.Name
		}
		if got != c.here || in != c.in {
			t.Errorf("%q: here %q, in %q; want %q, %q", c.word, got, in, c.here, c.in)
		}
	}
	// The file's own module first: two modules define acmeTemp.
	if sy := symbolNamed(cat, "acmeTemp", "ACME-MIB"); sy == nil || sy.Module != "ACME-MIB" {
		t.Errorf("acmeTemp of ACME-MIB is %+v", sy)
	}
}

func actions(entries []textEntry) []string {
	var out []string
	for _, e := range entries {
		if e.line {
			out = append(out, "|")
			continue
		}
		a := e.action
		if e.off {
			a += "(off)"
		}
		out = append(out, a)
	}
	return out
}

func TestTheTextMenuOffersWhatApplies(t *testing.T) {
	bare := textMenu(textAbout{})
	want := []string{"undo(off)", "redo(off)", "|", "cut", "copy", "paste", "selectAll", "|", "comment", "find", "goToLine"}
	if got := actions(bare); !slices.Equal(got, want) {
		t.Errorf("nothing at the place: %v", got)
	}

	fixable := func(d mib.Diagnostic) bool { return d.Code == "unused-import" }
	mutable := func(d mib.Diagnostic) bool { return d.Severity != "error" }
	full := textMenu(textAbout{
		undo: true,
		diags: []mib.Diagnostic{
			{Code: "unused-import", Severity: "info", Symbol: "ifIndex"},
			{Code: "unused-import", Severity: "info", Symbol: "ifIndex"},
			{Code: "unknown-type", Severity: "error"},
		},
		canFix: fixable, canMute: mutable,
		word: "ifIndex", in: "IF-MIB", oid: "1.3.6.1.2.1.2.2.1.1", inTree: true, get: true, highlight: true,
	})
	want = []string{"fix", "mute", "|", "definition", "copyOid", "showInTree", "get", "highlight", "|", "undo", "redo(off)", "|", "cut", "copy", "paste", "selectAll", "|", "comment", "find", "goToLine"}
	if got := actions(full); !slices.Equal(got, want) {
		t.Errorf("on an unused import: %v", got)
	}
	if full[0].code != "unused-import" || full[0].symbol != "ifIndex" {
		t.Errorf("the fix is about %q, %q", full[0].code, full[0].symbol)
	}
	if d := full[3]; d.key != "mibEditor.textMenu.goToDefinitionIn" || d.args[1] != "IF-MIB" || d.hint != "F12" {
		t.Errorf("the definition elsewhere: %+v", d)
	}
	here := textMenu(textAbout{word: "acmeTemp", here: true, in: "ignored"})
	if here[0].action != "definition" || here[0].key != "mibEditor.textMenu.goToDefinition" {
		t.Errorf("the definition here: %+v", here[0])
	}
}
