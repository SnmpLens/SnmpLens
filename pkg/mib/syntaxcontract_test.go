package mib

import (
	"strings"
	"testing"

	"github.com/gosnmp/gomib/syntax"
)

// What the editor assumes of gomib's syntax package, asserted against it.
//
// smi.go reads gomib's concrete syntax tree, and syntax.go works around three
// things the package does or does not do. An upgrade that changes one changes
// nothing in a build and nothing in a diff: the copy goes on describing the old
// behaviour and the editor quietly says less. Each test here fails instead, at
// the upgrade — the moment to re-read the package and move the copy. What the
// loader assumes of gomib is gomibcontract_test.go's.

const contractHead = "CONTRACT-MIB DEFINITIONS ::= BEGIN\nIMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;\n"

// syntax.Parse runs the lexer with every diagnostic switched off, so what it
// cannot read is found by lexProblem, from the token stream. The day it says
// so itself, parseSMI can read its diagnostics and lexProblem can go.
func TestGomibsParseSaysNothingOfWhatItsLexerCannotRead(t *testing.T) {
	for name, mod := range map[string]string{
		"an unreadable character":   contractHead + "contract OBJECT IDENTIFIER ::= { enterprises 1 } –\nEND\n",
		"a string never closed":     contractHead + "contract OBJECT IDENTIFIER ::= { enterprises 1 }\n\"never closed\nEND\n",
		"a hex string never closed": contractHead + "contract OBJECT IDENTIFIER ::= { enterprises 1 }\n'0A\nEND\n",
	} {
		_, diags := syntax.Parse([]byte(mod))
		for _, d := range diags {
			switch d.Code {
			case "unexpected-character", "unterminated-string", "unterminated-hex-bin-string":
				t.Errorf("%s: syntax.Parse now reports %s: parseSMI can read it, and lexProblem can go", name, d.Code)
			}
		}
		if _, ok := lexProblem([]byte(mod), syntax.Tokenize([]byte(mod))); !ok {
			t.Errorf("%s: lexProblem does not find it", name)
		}
	}
}

// lexProblem finds an unreadable character as a gap between two tokens, and
// gomib's lexer leaves one because it drops the character and the rest of its
// line. The gap is whitespace otherwise, and the whitespace is isLexSpace's.
func TestGomibsLexerDropsAnUnreadableCharacterWithItsLine(t *testing.T) {
	mod := contractHead + "contract OBJECT IDENTIFIER ::= { enterprises 1 } – dropped words\nEND\n"
	at := strings.Index(mod, "–")
	end := 0
	for _, tok := range syntax.Tokenize([]byte(mod)) {
		if int(tok.Span.Start) > at && end <= at {
			if gap := mod[at:tok.Span.Start]; !strings.Contains(gap, "dropped words\n") {
				t.Errorf("the gap after the character is %q: the lexer no longer drops the rest of the line", gap)
			}
		}
		if s := mod[tok.Span.Start:tok.Span.End]; strings.Contains(s, "dropped") {
			t.Errorf("the lexer read %q after an unreadable character", s)
		}
		end = int(tok.Span.End)
	}

	// A form feed, which old MIBs put between pages, is not whitespace to it;
	// a tab, a carriage return and a line feed are.
	for ws, readable := range map[string]bool{"\t": true, "\r\n": true, "\n": true, "\f": false} {
		text := contractHead + "contract OBJECT IDENTIFIER" + ws + "::= { enterprises 1 }\nEND\n"
		if _, found := lexProblem([]byte(text), syntax.Tokenize([]byte(text))); found == readable {
			t.Errorf("%q between two tokens: a problem = %v, want %v", ws, found, !readable)
		}
		_, diags := syntax.Parse([]byte(text))
		if readable && len(diags) > 0 {
			t.Errorf("%q between two tokens: %+v", ws, diags)
		}
	}
}

// The parser takes any string for a date, so parseSMI checks them.
func TestGomibsParserTakesAnyStringForADate(t *testing.T) {
	mod := `CONTRACT-DATE-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;
contractDate MODULE-IDENTITY
    LAST-UPDATED "the fifteenth of April"
    ORGANIZATION "x"
    CONTACT-INFO "x"
    DESCRIPTION  "x"
    REVISION     "2019-04-15"
    DESCRIPTION  "x"
    ::= { enterprises 99972 }
END
`
	if _, diags := syntax.Parse([]byte(mod)); len(diags) != 0 {
		t.Errorf("gomib's parser now checks dates (%+v): parseSMI's date check may go", diags)
	}
	m := readModule(mod, mustParse(t, mod))
	if m.Identity == nil || len(m.Identity.Dates) != 2 || m.Identity.Dates[1] != "2019-04-15" {
		t.Fatalf("the dates are not read: %+v", m.Identity)
	}
}

// After an error the parser goes on at the next definition, which is what puts
// everything after a syntax error in the outline.
func TestGomibsParserGoesOnAfterAnError(t *testing.T) {
	mod := contractHead + `contract OBJECT IDENTIFIER ::= { enterprises 1 }
contractBroken OBJECT-TYPE
    SYNTAX      Integer32 ((((
    ::= { contract 1 }
contractAfter OBJECT IDENTIFIER ::= { contract 2 }
END
`
	file, diags := syntax.Parse([]byte(mod))
	if len(diags) == 0 {
		t.Fatal("the control parses")
	}
	m := readModule(mod, file)
	if m == nil || len(m.Nodes) == 0 || m.Nodes[len(m.Nodes)-1].Name != "contractAfter" {
		t.Errorf("nothing after the error is read: %+v", m)
	}
}

// A parse error names the token the parser wanted by its kind, and
// grammarMessage spells the kinds the way a MIB writes them.
func TestAParseErrorNamesTheTokenItWanted(t *testing.T) {
	for _, c := range []struct{ body, want string }{
		{"contract OBJECT IDENTIFIER { enterprises 1 }\n", "expected ::="},
		{"contract OBJECT IDENTIFIER ::= enterprises 1 }\n", "expected {"},
		{"contract OBJECT-TYPE\n    SYNTAX Integer32\n    STATUS current\n    ::= { enterprises 1 }\n", "expected MAX-ACCESS"},
	} {
		_, err := parseSMI(contractHead + c.body + "END\n")
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want it to say %q", c.body, err, c.want)
		}
	}
}

func mustParse(t *testing.T, text string) *syntax.ModuleFile {
	t.Helper()
	file, _ := syntax.Parse([]byte(text))
	if file == nil {
		t.Fatal("no parse")
	}
	return file
}
