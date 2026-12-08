package mib

import (
	"strings"
	"testing"
)

// What pkg/mib assumes about gosmi's parser, asserted against it.
//
// The editor and the lenient reading still parse with gosmi's parser (step 8
// of the gomib migration moves them), and work around it by mirroring rules of
// its own: that it lexes the whole file before parsing (parseSMI), which dates
// its grammar accepts (badDateEdits). An upgrade that changes one of them
// changes nothing in a build and nothing in a diff: the copy goes on
// describing the old rule and the results go quietly wrong. Each test here
// fails instead, at the upgrade — the moment to re-read the parser and move
// the copy. What the loader assumes about gomib is gomibcontract_test.go's.

// parseSMI looks behind a lexer error because participle lexes the WHOLE file
// before the grammar sees a token: a character it cannot lex anywhere is
// reported instead of a grammar error that comes before it.
func TestGosmiReportsALexerErrorBeforeAnEarlierGrammarError(t *testing.T) {
	mod := "CONTRACT-LEX-MIB DEFINITIONS ::= BEGIN\nIMPORTS FROM;\n" + strings.Repeat("\n", 5) + "x – y\nEND\n"
	_, err := parseOnce(mod)
	if err == nil {
		t.Fatal("the control parses")
	}
	if !strings.HasPrefix(err.Error(), "8:") || !strings.Contains(err.Error(), "no match found") {
		t.Errorf("gosmi now reports %q: it no longer lexes ahead, and parseSMI's look-behind can go", err)
	}
}

// neutralise blanks everything the lexer has no token for. What it leaves must
// lex: a lone full stop, a non-ASCII letter, a control character.
func TestNeutralisedProseLexes(t *testing.T) {
	prose := "Stray prose. With – dashes, é accents, 温度 and a\x01control. And a range 1..2"
	mod := "CONTRACT-PROSE-MIB DEFINITIONS ::= BEGIN\n" + prose + "\nEND\n"
	if _, err := parseOnce(mod); err == nil || !strings.Contains(err.Error(), "no match found") {
		t.Fatalf("the control is not a lexer error: %v", err)
	}
	if _, err := parseOnce(neutralise(mod)); err != nil && strings.Contains(err.Error(), "no match found") {
		t.Errorf("neutralise left something the lexer refuses: %v", err)
	}
}

// badDateEdits repairs a date to twelve digits and a Z because the grammar
// wants ten or twelve and refuses the rest.
func TestGosmiAcceptsOnlyTheseDates(t *testing.T) {
	mod := func(date string) string {
		return `CONTRACT-DATE-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;
contractDate MODULE-IDENTITY
    LAST-UPDATED "` + date + `"
    ORGANIZATION "x"
    CONTACT-INFO "x"
    DESCRIPTION  "x"
    ::= { enterprises 99972 }
END
`
	}
	for date, ok := range map[string]bool{
		"1904150000Z": true, "201904150000Z": true, "201904150000z": true,
		"20190415Z": false, "201904150000": false, "2019041500Z0": false,
	} {
		if _, err := parseOnce(mod(date)); (err == nil) != ok {
			t.Errorf("LAST-UPDATED %q: parses=%v, want %v", date, err == nil, ok)
		}
	}
}
