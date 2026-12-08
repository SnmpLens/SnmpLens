package mib

import (
	"strings"
	"testing"
)

func syntaxErrorsOf(t *testing.T, mod string) []Diagnostic {
	t.Helper()
	var out []Diagnostic
	for _, d := range Validate(mod) {
		if d.Code == CodeSyntax {
			out = append(out, d)
		}
	}
	return out
}

func datedModule(date string) string {
	return `EXAMPLE-DATED-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;
exampleDated MODULE-IDENTITY
    LAST-UPDATED "` + date + `"
    ORGANIZATION "x"
    CONTACT-INFO "x"
    DESCRIPTION  "x"
    ::= { enterprises 99971 }
END
`
}

// gomib's parser takes any string for a date; the editor does not, as the
// parser it used before did not. The day without the time is repaired rather
// than refused (TestADateWithoutTheTimeIsReadAsMidnight).
func TestADateThatIsNotOneIsASyntaxError(t *testing.T) {
	for date, valid := range map[string]bool{
		"1904150000Z": true, "201904150000Z": true, "201904150000z": true, "20190415Z": true,
		"2019-04-15": false, "the fifteenth": false, "2019041500000Z": false,
	} {
		errs := syntaxErrorsOf(t, datedModule(date))
		if valid {
			if len(errs) != 0 {
				t.Errorf("%q: %+v", date, errs)
			}
			continue
		}
		if len(errs) != 1 || errs[0].Line != 4 || !strings.Contains(errs[0].Message, "is not a valid date") {
			t.Errorf("%q: %+v, want one on line 4 saying it is not a date", date, errs)
		}
	}
	if got := RevisionDate(datedModule("1904150000Z")); got.Year() != 2019 {
		t.Errorf("a two-digit year reads as %v", got)
	}
}

// A quote that opens a string nothing closes swallows the rest of the file:
// the quote is what to look at.
func TestAStringNeverClosedIsReportedAtItsQuote(t *testing.T) {
	mod := `EXAMPLE-OPEN-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;
example OBJECT IDENTIFIER ::= { enterprises 99970 }
exampleOpen OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "Never closed.
    ::= { example 1 }
END
`
	errs := syntaxErrorsOf(t, mod)
	if len(errs) != 1 || errs[0].Line != 8 || errs[0].Column != 17 || !strings.Contains(errs[0].Message, "never closed") {
		t.Errorf("%+v, want one at the quote on line 8", errs)
	}
}

// The outline lists what the file defines in the order it defines it, which is
// the order a person scrolling through it meets the definitions.
func TestTheOutlineIsInTheOrderOfTheFile(t *testing.T) {
	items := outlineOfSource(outlineSample)
	for i := 1; i < len(items); i++ {
		if items[i].Line < items[i-1].Line {
			t.Errorf("%s (line %d) is listed after %s (line %d)", items[i].Name, items[i].Line, items[i-1].Name, items[i-1].Line)
		}
	}
}

// RFC 1212 lets an SMIv1 INDEX name a type rather than an object.
func TestAnSMIv1IndexMayNameAType(t *testing.T) {
	mod := `EXAMPLE-V1-INDEX-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM RFC1155-SMI OBJECT-TYPE FROM RFC-1212;
example OBJECT IDENTIFIER ::= { enterprises 99969 }
exampleTable OBJECT-TYPE
    SYNTAX  SEQUENCE OF ExampleEntry
    ACCESS  not-accessible
    STATUS  mandatory
    DESCRIPTION "x"
    ::= { example 1 }
exampleEntry OBJECT-TYPE
    SYNTAX  ExampleEntry
    ACCESS  not-accessible
    STATUS  mandatory
    DESCRIPTION "x"
    INDEX   { INTEGER, OCTET STRING }
    ::= { exampleTable 1 }
ExampleEntry ::= SEQUENCE { exampleValue INTEGER }
exampleValue OBJECT-TYPE
    SYNTAX  INTEGER
    ACCESS  read-only
    STATUS  mandatory
    DESCRIPTION "x"
    ::= { exampleEntry 1 }
END
`
	if errs := syntaxErrorsOf(t, mod); len(errs) != 0 {
		t.Fatalf("the control does not parse: %+v", errs)
	}
	for _, d := range Analyse(mod, Catalogue{}) {
		if d.Code == CodeIndexUndefined {
			t.Errorf("%s", d.Message)
		}
	}
}

// gomib reads every module of a file, and the second's imports are its own:
// the checks of the first read the first.
func TestASecondModuleInAFileIsNotReadAsTheFirst(t *testing.T) {
	mod := `EXAMPLE-FIRST-MIB DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;
exampleFirst OBJECT IDENTIFIER ::= { enterprises 99968 }
END
EXAMPLE-SECOND-MIB DEFINITIONS ::= BEGIN
IMPORTS DisplayString FROM SNMPv2-TC;
exampleSecond OBJECT IDENTIFIER ::= { exampleFirst 1 }
END
`
	cat := Catalogue{Modules: []string{"SNMPv2-SMI", "SNMPv2-TC"}, Symbols: []Symbol{
		{Name: "enterprises", Module: "SNMPv2-SMI", Kind: "node"},
		{Name: "exampleFirst", Module: "EXAMPLE-FIRST-MIB", Kind: "node"},
	}}
	a := AnalyseAll(mod, cat)
	if len(a.Missing) != 0 {
		t.Errorf("missing imports read from the second module: %+v", a.Missing)
	}
	if find(a.Outline, "exampleSecond") != nil {
		t.Error("the outline lists the second module's definitions as the first's")
	}
}

// Without its semicolon, gomib's parser reads the first definition's name as
// one more import and stops at the keyword after it. The semicolon is what to
// add, and where it goes is before that name.
func TestAnImportsClauseWithoutItsSemicolonIsSaidSo(t *testing.T) {
	head := "EXAMPLE-SEMI-MIB DEFINITIONS ::= BEGIN\nIMPORTS\n    enterprises, OBJECT-TYPE, Integer32 FROM SNMPv2-SMI\n"
	for name, body := range map[string]string{
		"an OBJECT IDENTIFIER": "example OBJECT IDENTIFIER ::= { enterprises 99967 }\nEND\n",
		"an OBJECT-TYPE":       "example OBJECT-TYPE SYNTAX Integer32 MAX-ACCESS read-only STATUS current DESCRIPTION \"x\" ::= { enterprises 99967 }\nEND\n",
		"a type":               "Example ::= Integer32\nEND\n",
		"the end":              "END\n",
	} {
		errs := syntaxErrorsOf(t, head+body)
		if len(errs) != 1 || errs[0].Line != 4 || errs[0].Column != 1 || !strings.Contains(errs[0].Message, "semicolon") {
			t.Errorf("%s: %+v, want one at the start of line 4 naming the semicolon", name, errs)
		}
	}

	// A name with no FROM after it is a missing comma as well, and that is
	// not the semicolon.
	errs := syntaxErrorsOf(t, "EXAMPLE-COMMA-MIB DEFINITIONS ::= BEGIN\nIMPORTS\n    enterprises FROM SNMPv2-SMI\n    DisplayString TruthValue FROM SNMPv2-TC;\nEND\n")
	if len(errs) != 1 || strings.Contains(errs[0].Message, "semicolon") {
		t.Errorf("a missing comma: %+v", errs)
	}
}

// A DESCRIPTION written as two strings, as C would join them, ends at the first
// string's closing quote.
func TestTwoStringsInARowAreReportedAtTheFirstOnesEnd(t *testing.T) {
	mod := `EXAMPLE-TWO-MIB DEFINITIONS ::= BEGIN
IMPORTS NOTIFICATION-TYPE, enterprises FROM SNMPv2-SMI;
example OBJECT IDENTIFIER ::= { enterprises 99966 }
exampleCleared NOTIFICATION-TYPE
    STATUS current
    DESCRIPTION
            "Cleared, and the system still runs the "
            "previous image"
    ::= { example 1 }
END
`
	errs := syntaxErrorsOf(t, mod)
	if len(errs) != 1 || errs[0].Line != 7 || errs[0].Column != 53 || !strings.Contains(errs[0].Message, "another string follows") {
		t.Errorf("%+v, want one at the quote ending line 7", errs)
	}
}
