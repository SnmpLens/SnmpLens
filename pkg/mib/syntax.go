package mib

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	gm "github.com/gosnmp/gomib/mib"
	"github.com/gosnmp/gomib/syntax"
)

// Saying where a MIB is wrong, in terms of the file.
//
// gomib's parser reads past an error — it skips to the next definition and
// goes on — and says where it stopped, as a byte span and the token it wanted
// ("expected COLON_COLON_EQUAL"). Three things are SnmpLens's:
//
//   - What its lexer could not read. syntax.Parse runs the lexer with its
//     diagnostics switched off, so a character it has no token for and a
//     string never closed pass without a word (syntaxcontract_test.go). They
//     are found in the token stream instead: the lexer drops an unreadable
//     character with the rest of its line, which leaves a gap no token covers.
//   - The dates. gomib's parser takes any string for a date and the load checks
//     it later; the editor says a date is not one as it is typed, as it did
//     when the parser it used refused one.
//   - The words. Whichever problem comes FIRST in the file is reported, about
//     the file: a word straight after a string is the string ending before its
//     author meant it to, reported at the quote that ended it.

// syntaxError is a located parse error, formatted "line:column: message" so
// that syntaxDiagnostic reads it.
type syntaxError struct {
	Line, Column int
	Message      string
}

func (e *syntaxError) Error() string { return fmt.Sprintf("%d:%d: %s", e.Line, e.Column, e.Message) }

// prepared is a buffer as every check reads it: repaired, then parsed.
type prepared struct {
	repaired
	module *smiModule
	err    error
}

// prepare is the one place text becomes a parsed module, for the editor and
// for the diagnosis alike, so the two can never disagree about a file.
func prepare(content string) prepared {
	p := prepared{repaired: repairSource(content)}
	p.module, p.err = parseSMI(p.Text)
	if se, ok := p.err.(*syntaxError); ok && se.Line > 0 && se.Column > 0 {
		se.Column = p.original(se.Line, se.Column)
	}
	return p
}

// What a syntax problem is.
const (
	problemGrammar    = iota // the parser wanted something else here
	problemUnreadable        // a character the lexer has no token for
	problemUnclosed          // a string that never ends
	problemHexBin            // a 'hex'H or 'binary'B string not closed or without its letter
	problemDate              // a LAST-UPDATED or REVISION that is not a date
	problemImports           // an IMPORTS clause with no semicolon
)

// problem is one thing in a text that is not SMI, at a byte offset.
type problem struct {
	kind     int
	at, end  int
	message  string // gomib's, for a grammar problem
	reported bool
}

// parseSMI parses text and, when something in it is not SMI, reports the
// problem that comes first in the file, in words. The module is whatever was
// read, error or not: the parser goes on past one.
func parseSMI(text string) (*smiModule, error) {
	src := []byte(text)
	if strings.HasPrefix(text, bomPrefix) {
		// Blanked rather than cut, so every offset means the same in both.
		copy(src, strings.Repeat(" ", len(bomPrefix)))
	}
	toks := syntax.Tokenize(src)
	if err := unread(text, toks); err != nil {
		return nil, err
	}
	file, diags := syntax.Parse(src)
	module := readModule(text, file)

	// The first in the file wins; at the same place, what SnmpLens found says
	// more than the grammar, and the grammar's first message more than its
	// second ("expected ',' or FROM", then "unexpected token").
	first := problem{}
	consider := func(p problem) {
		if !first.reported || p.at < first.at || p.at == first.at && first.kind == problemGrammar && p.kind != problemGrammar {
			first = p
			first.reported = true
		}
	}
	if p, ok := lexProblem(src, toks); ok {
		consider(p)
	}
	if p, ok := unendedImports(file, toks, len(src)); ok {
		consider(p)
	}
	for _, d := range diags {
		if !isSyntaxCode(d.Code) || !d.Severity.AtLeast(gm.SeverityError) {
			continue
		}
		p := problem{kind: problemGrammar, at: int(d.Span.Start), end: int(d.Span.End), message: d.Message}
		switch d.Code {
		case "unexpected-character":
			p.kind = problemUnreadable
		case "unterminated-string":
			p.kind = problemUnclosed
		case "unterminated-hex-bin-string", "missing-hex-bin-suffix":
			p.kind = problemHexBin
		}
		consider(p)
	}
	if module != nil && module.Identity != nil {
		for i, date := range module.Identity.Dates {
			if !smiDateRe.MatchString(date) {
				consider(problem{kind: problemDate, at: module.Identity.DateAt[i], message: date})
				break
			}
		}
	}
	if !first.reported {
		return module, nil
	}
	return module, explain(text, first)
}

// smiDateRe is a date as SMI writes it, YYMMDDHHMMZ or YYYYMMDDHHMMZ, with the
// lower-case z the parser SnmpLens used before gomib accepted as well.
var smiDateRe = regexp.MustCompile(`^(\d{10}|\d{12})[Zz]$`)

// lexProblem is the first thing gomib's lexer could not read: a gap between
// two tokens that is not whitespace, a quoted string that runs to the end of
// the file, or the error token of a malformed 'hex'H or 'binary'B string.
//
// The body of a MACRO and of an EXPORTS clause is no tokens at all: the lexer
// skips it to the END or the semicolon, and the gap before that is not read.
func lexProblem(src []byte, toks []syntax.Token) (problem, bool) {
	end, skipped := 0, false
	for _, tok := range toks {
		start := min(int(tok.Span.Start), len(src))
		for i := end; i < start && !skipped; i++ {
			if !isLexSpace(src[i]) {
				return problem{kind: problemUnreadable, at: i}, true
			}
		}
		skipped = tok.Kind == syntax.TokKwMacro || tok.Kind == syntax.TokKwExports
		end = max(end, min(int(tok.Span.End), len(src)))
		switch tok.Kind {
		case syntax.TokQuotedString:
			if s := src[start:end]; len(s) < 2 || s[len(s)-1] != '"' {
				return problem{kind: problemUnclosed, at: start, end: end}, true
			}
		case syntax.TokError:
			return problem{kind: problemHexBin, at: start, end: end}, true
		}
	}
	for i := end; i < len(src); i++ {
		if !isLexSpace(src[i]) {
			return problem{kind: problemUnreadable, at: i}, true
		}
	}
	return problem{}, false
}

// unendedImports is an IMPORTS clause that has no semicolon. gomib's parser
// reads the first definition's name as one more imported symbol and stops at
// the keyword after it, a word away from where the semicolon goes; the problem
// is the first token after the last FROM, as a file would be corrected.
//
// Only when what follows reads as a definition — a name, then neither a comma
// nor FROM nor another name, twice — since a name that is not followed by FROM
// is also what a missing comma in the list looks like.
func unendedImports(file *syntax.ModuleFile, toks []syntax.Token, n int) (problem, bool) {
	if file == nil || len(file.Modules) == 0 {
		return problem{}, false
	}
	imp := file.Modules[0].Imports
	if imp == nil || !imp.Semi.IsZero() {
		return problem{}, false
	}
	end := -1
	for _, g := range imp.Groups {
		if !g.Module.IsZero() {
			end = int(g.Module.Span.End)
		}
	}
	if end < 0 {
		return problem{}, false
	}
	var next []syntax.Token
	for _, t := range toks {
		if int(t.Span.Start) >= end && t.Kind != syntax.TokComment {
			if next = append(next, t); len(next) == 3 {
				break
			}
		}
	}
	listGoesOn := func(i int) bool {
		if i >= len(next) {
			return false
		}
		k := next[i].Kind
		return k == syntax.TokComma || k == syntax.TokKwFrom || i == 1 && k.IsIdentifier()
	}
	switch {
	case len(next) == 0:
		return problem{kind: problemImports, at: n, end: n}, true
	case next[0].Kind == syntax.TokKwEnd || next[0].Kind == syntax.TokEOF:
	case !next[0].Kind.IsIdentifier() || listGoesOn(1) || listGoesOn(2):
		return problem{}, false
	}
	return problem{kind: problemImports, at: int(next[0].Span.Start), end: int(next[0].Span.End)}, true
}

// isLexSpace is the whitespace gomib's lexer skips; anything else between two
// tokens is something it could not read.
func isLexSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

// explain says what is wrong with the FILE at a problem.
func explain(text string, p problem) *syntaxError {
	lines := newLineIndex(text)
	at := lines.at(p.at)
	out := &syntaxError{Line: at.Line, Column: at.Column}
	switch p.kind {
	case problemUnreadable:
		r, _ := utf8.DecodeRuneInString(text[min(p.at, len(text)):])
		out.Message = fmt.Sprintf("the character %q (U+%04X) can only appear inside a string or a comment", string(r), r)
		if strings.ContainsRune("“”„«»", r) {
			out.Message += `; a string is delimited by straight quotes (")`
		}

	case problemUnclosed:
		out.Message = "this quote opens a string that is never closed: everything after it, to the end of the file, is read as its text"

	case problemHexBin:
		if tok := text[p.at:min(p.end, len(text))]; len(tok) > 1 && strings.HasSuffix(tok, "'") {
			out.Message = "a quoted hex or binary string ends with its letter: 'FF'H or '1010'B"
		} else {
			out.Message = "this quote opens a hex or binary string that is never closed"
		}

	case problemImports:
		token := text[min(p.at, len(text)):min(max(p.end, p.at), len(text))]
		out.Message = fmt.Sprintf("a semicolon is missing before %q: the IMPORTS clause ends with one after its last module", token)
		if token == "" {
			out.Message = "the file ends here, and the IMPORTS clause has no semicolon at its end"
		}

	case problemDate:
		out.Message = fmt.Sprintf("%q is not a valid date: SMI writes YYMMDDHHMMZ or YYYYMMDDHHMMZ", p.message)

	default:
		token := text[min(p.at, len(text)):min(max(p.end, p.at), len(text))]
		out.Message = grammarMessage(token, p.message)
		// A word or a string the grammar did not expect, straight after a
		// string: the string ended before its author meant it to. Point at the
		// quote that ended it — that is the character to change.
		if q, ok := closingQuoteBefore(text, p.at); ok {
			quote := lines.at(q)
			switch {
			case strings.HasPrefix(token, `"`):
				// Two strings in a row: a text split as C would split it.
				out.Line, out.Column = quote.Line, quote.Column
				out.Message = "this quote ends the string, and another string follows it: SMI does not join strings, so a text is one string from its first quote to its last"
			case looksLikeProse(token):
				out.Line, out.Column = quote.Line, quote.Column
				out.Message = fmt.Sprintf(
					"this quote ends the string, so %q on line %d is read as SMI rather than as text: a quote inside a string ends it, and SMI strings have no escape",
					token, at.Line)
			}
		}
	}
	return out
}

// grammarMessage says what the parser found and what it wanted, the way the
// file writes it rather than the way gomib names its tokens.
func grammarMessage(token, message string) string {
	found := fmt.Sprintf("unexpected %q", token)
	if token == "" {
		found = "the file ends here"
	}
	if wanted, ok := strings.CutPrefix(message, "expected "); ok {
		return found + ", expected " + tokenWords(wanted)
	}
	if strings.HasPrefix(message, "unexpected token") {
		return found
	}
	return found + ": " + message
}

// tokenSpelling is how the file writes the tokens gomib names by kind.
var tokenSpelling = map[string]string{
	"COLON_COLON_EQUAL": "::=", "LBRACE": "{", "RBRACE": "}", "LPAREN": "(", "RPAREN": ")",
	"LBRACKET": "[", "RBRACKET": "]", "COLON": ":", "SEMICOLON": ";", "COMMA": ",", "DOT": ".",
	"PIPE": "|", "MINUS": "-", "DOT_DOT": "..",
	"UPPERCASE_IDENTIFIER": "a name starting with a capital letter",
	"LOWERCASE_IDENTIFIER": "a name starting with a lower-case letter",
	"NUMBER":               "a number", "NEGATIVENUMBER": "a negative number",
	"QUOTED_STRING": "a quoted string", "HEX_STRING": "a hex string", "BIN_STRING": "a binary string",
	"EOF": "the end of the file",
}

var tokenKindRe = regexp.MustCompile(`^[A-Z][A-Z_]*$`)

func tokenWords(wanted string) string {
	if s, ok := tokenSpelling[wanted]; ok {
		return s
	}
	if tokenKindRe.MatchString(wanted) {
		// A keyword: MAX_ACCESS is written MAX-ACCESS.
		return strings.ReplaceAll(wanted, "_", "-")
	}
	return wanted
}

// looksLikeProse is a token that is a word and not a keyword: what a sentence
// spilling out of a DESCRIPTION looks like to the parser.
func looksLikeProse(token string) bool {
	if token == "" || baseTypes[token] {
		return false
	}
	r, _ := utf8.DecodeRuneInString(token)
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

// closingQuoteBefore finds the quote immediately before an offset, skipping
// only whitespace — the shape of a string that ended too early.
func closingQuoteBefore(text string, at int) (int, bool) {
	i := min(at, len(text)) - 1
	for i >= 0 && strings.IndexByte(" \t\r\n", text[i]) >= 0 {
		i--
	}
	if i < 0 || text[i] != '"' {
		return 0, false
	}
	return i, true
}

// offsetOf maps a 1-based line and character column to a byte offset, or -1.
func offsetOf(text string, line, column int) int {
	at := 0
	for l := 1; l < line; l++ {
		nl := strings.IndexByte(text[at:], '\n')
		if nl < 0 {
			return -1
		}
		at += nl + 1
	}
	for c := 1; c < column; c++ {
		if at >= len(text) || text[at] == '\n' {
			return -1
		}
		_, size := utf8.DecodeRuneInString(text[at:])
		at += size
	}
	if at >= len(text) {
		return -1
	}
	return at
}
