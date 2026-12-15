package native

import (
	"strings"
	"testing"

	"SnmpLens/pkg/mib"
)

// cmdiagnostics.test.mjs's file and diagnostics, underlined where the
// webview underlines them.
func TestTheUnderlinesAreTheWebviews(t *testing.T) {
	doc := strings.Join([]string{
		"EXAMPLE-MIB DEFINITIONS ::= BEGIN",
		"\tSYNTAX\tIntegerr32",
		"\tDESCRIPTION\t\"Température — 温度\" ::= { geoRot 1 }",
		"x",
		"END",
	}, "\n")
	lines := strings.Split(doc, "\n")
	at := func(line int, needle string) int {
		return len([]rune(lines[line-1][:strings.Index(lines[line-1], needle)])) + 1
	}
	spans := underlineSpans(doc, []mib.Diagnostic{
		{Line: 2, Column: at(2, "Integerr32"), Severity: "error", Symbol: "Integerr32"},
		{Line: 3, Column: at(3, "geoRot"), Severity: "warning", Symbol: "geoRot"},
		{Line: 1, Column: 1, Severity: "info"},
		{Line: 4, Column: 1, Severity: "warning", Symbol: "xxxxxxxx"},
		{Line: 1, Column: 13, Severity: "error"},
		{Line: 99, Column: 1, Severity: "error"},
		{Severity: "error"},
	})
	text := []rune(doc)
	var got []string
	for _, s := range spans {
		got = append(got, string(text[s.from:s.to]))
	}
	if want := []string{"Integerr32", "geoRot", "x", "DEFINITIONS"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("underlined %q, want %q", got, want)
	}
	if spans[0].warning || !spans[1].warning {
		t.Error("the severities")
	}

	// The underline starts at the column and is as long as the word the column
	// is in, counted whole, which the hyphen ends — as CodeMirror's is.
	spans = underlineSpans("ab-cdef gh\n", []mib.Diagnostic{
		{Line: 1, Column: 5, Severity: "error"},
		{Line: 1, Column: 10, Severity: "error"},
	})
	if s := spans[0]; s.from != 4 || s.to != 8 {
		t.Errorf("inside a word: %+v", s)
	}
	if s := spans[1]; s.from != 9 || s.to != 10 {
		t.Errorf("at the end of the line: %+v", s)
	}

	var many []mib.Diagnostic
	for range maxUnderlines + 10 {
		many = append(many, mib.Diagnostic{Line: 1, Column: 1, Severity: "error"})
	}
	if n := len(underlineSpans("abc", many)); n != maxUnderlines {
		t.Errorf("%d underlines", n)
	}
}
