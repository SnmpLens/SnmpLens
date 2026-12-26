package mib

import (
	"fmt"

	"github.com/gosnmp/gomib/syntax"
)

// What is not read, however well it is written.
//
// gomib's parser goes one call deeper for each type inside a type, and nothing in it says how
// far: a file of 800 KB that opens four hundred thousand tags one after the other is a stack
// that overflows, which ends the process, no recover being asked. A file like that in the MIB
// folder ended SnmpLens at every start, and one a team shared ended every window of the team.
// An object identifier of thousands of arcs is only slow, by the square of its length: the one
// of a definition of 100 KB takes longer than anybody waits.
//
// So a text is held to these before gomib is given it, by its own tokens: what a comment or a
// string holds does not count, and what the parser would see does.
const (
	// mostInside is how many brackets may be open at once. A SEQUENCE in a MIB is one level,
	// the size of one of its fields two more.
	mostInside = 500
	// mostTags is how many tags a type may have: [APPLICATION 1] is one, and no MIB has two.
	mostTags = 10
	// mostArcs is how many sub-identifiers an object identifier has at most (RFC 2578, 3.5).
	mostArcs = 128
)

// unread is why a text is not given to gomib, nil when it is.
func unread(text string, toks []syntax.Token) *syntaxError {
	why := func(tok syntax.Token, format string, a ...any) *syntaxError {
		at := newLineIndex(text).at(int(tok.Span.Start))
		return &syntaxError{Line: at.Line, Column: at.Column, Message: fmt.Sprintf(format, a...)}
	}
	open, tags := 0, 0
	// arcs are those of the value being read, which is one from the bracket after ::= to the
	// one that closes it. assigned says that ::= was the last thing read.
	arcs, value, assigned := 0, 0, false
	for _, tok := range toks {
		if tok.Kind == syntax.TokComment {
			continue
		}
		after := assigned
		assigned = tok.Kind == syntax.TokColonColonEqual
		switch tok.Kind {
		case syntax.TokLBracket:
			if tags++; tags > mostTags {
				return why(tok, "a type here has more than %d tags, and SnmpLens reads no further: no MIB is written this way", mostTags)
			}
			continue
		case syntax.TokRBracket, syntax.TokNumber, syntax.TokKwApplication, syntax.TokKwUniversal, syntax.TokKwImplicit:
			// What a tag is made of, and what comes between two of them.
		default:
			tags = 0
		}
		switch tok.Kind {
		case syntax.TokLBrace, syntax.TokLParen:
			if open++; open > mostInside {
				return why(tok, "more than %d brackets are open here, one inside the other, and SnmpLens reads no further: no MIB is written this way", mostInside)
			}
			if after && tok.Kind == syntax.TokLBrace {
				arcs, value = 0, open
			}
		case syntax.TokRBrace, syntax.TokRParen:
			if open < value+1 {
				value = 0
			}
			open = max(0, open-1)
		case syntax.TokNumber, syntax.TokLowercaseIdent, syntax.TokUppercaseIdent:
			if value == 0 || open != value {
				break
			}
			if arcs++; arcs > mostArcs {
				return why(tok, "this object identifier has more than %d numbers, which is the most one may have (RFC 2578)", mostArcs)
			}
		}
	}
	return nil
}

// Unreadable says why a file would not be read at all, whoever has it: nil for one that is, with
// whatever mistakes it has.
func Unreadable(raw []byte) error {
	content, _, _ := DecodeSource(raw)
	if err := unreadText(content); err != nil {
		return fmt.Errorf("line %d: %s", err.Line, err.Message)
	}
	return nil
}

// unreadText is unread of a text nobody has the tokens of.
func unreadText(text string) *syntaxError { return unread(text, syntax.Tokenize([]byte(text))) }
