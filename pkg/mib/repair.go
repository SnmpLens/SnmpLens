package mib

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// The lenient reading: three mistakes vendor MIBs make often enough that
// refusing them refuses the vendor.
//
//   - An IMPORTS clause naming a module by a spelling that is not its name —
//     `FROM RFC-1213` for RFC1213-MIB. It parses, loads, and every object whose
//     SYNTAX came from it (a DisplayString, typically) has NO TYPE, while the
//     load reports success.
//   - A quote inside a DESCRIPTION written `\"`. SMI strings have no escape
//     character, so that quote ENDS the string, the parser stops at the first
//     word after it with "unexpected" and a token nobody wrote as one, and the
//     definition it is in is lost.
//   - A LAST-UPDATED or REVISION date of the wrong length, typically
//     "20190415Z" — the day without the time. SMI wants ten or twelve digits
//     and a Z; gosmi refused the whole module for it, and read as midnight the
//     module states the day it means, which is what decides between two
//     versions of it (Preferred).
//
// The repair is applied to what is READ — what gomib is given and what the
// editor analyses — and never to the file. Every change is reported as a
// warning at the place it was made, so a MIB that loads only because of it says
// so, and the editor offers to write the repair into the file (Repair).
//
// A valid file is never touched. A date is repaired only when it is not one,
// and `\"` only in a file that does not parse without the change: it is legal
// SMI at the end of a string that happens to finish with a backslash, and a
// repair that "fixed" one would break it.

// Codes for what the lenient reading changes.
const (
	CodeImportAlias  = "import-alias"
	CodeEscapedQuote = "escaped-quote"
	CodeBadDate      = "bad-date"
)

// moduleAliases are spellings of a module name found in IMPORTS clauses that
// are not the module's name. Only the SMIv1 base modules, whose RFC numbers
// invite the confusion; a vendor module's name is not ours to guess.
var moduleAliases = map[string]string{
	"RFC-1213": "RFC1213-MIB",
	"RFC1213":  "RFC1213-MIB",
	"RFC-1155": "RFC1155-SMI",
	"RFC1155":  "RFC1155-SMI",
	"RFC1212":  "RFC-1212",
	"RFC1215":  "RFC-1215",
}

// repaired is a source as SnmpLens reads it.
type repaired struct {
	// Text is what is parsed and what gomib is given.
	Text string
	// Fixes are the changes, one warning each, located in the ORIGINAL text.
	// No change adds or removes a line, so a line number means the same thing
	// in both.
	Fixes []Diagnostic
	// shifts are the changes by line, to bring a column found in Text back to
	// the text on screen: `\"` becoming `'` moves everything after it on its
	// line one column left, and an underline drawn at the repaired column
	// lands beside the word it is about.
	shifts map[int][]lineShift
}

// lineShift is one change on a line: where it starts in the original text and
// in what is read, and how many characters it replaced with how many.
type lineShift struct {
	col, at, from, to int
}

// original maps a column of Text to the column of the same character in the
// text that was read. A column inside a replacement maps to its start.
func (r repaired) original(line, col int) int {
	shifts := r.shifts[line]
	n := sort.Search(len(shifts), func(i int) bool { return shifts[i].at > col })
	if n == 0 {
		return col
	}
	e := shifts[n-1]
	if col < e.at+e.to {
		return e.col
	}
	return e.col + e.from + col - e.at - e.to
}

// remap brings diagnostics located in Text back to the text that was read.
func (r repaired) remap(diags []Diagnostic) []Diagnostic {
	if len(r.shifts) == 0 {
		return diags
	}
	for i := range diags {
		if diags[i].Line > 0 && diags[i].Column > 0 {
			diags[i].Column = r.original(diags[i].Line, diags[i].Column)
		}
	}
	return diags
}

// edit is one replacement in the original text: Length bytes at Offset. Fix is said at At,
// whose line and column are worked out for all of them at once.
type edit struct {
	Offset, Length int
	Text           string
	At             int
	Fix            Diagnostic
}

// repairSource reads content leniently.
//
// It parses only when there is something to decide: a file without an
// escaped quote costs nothing beyond two scans.
func repairSource(content string) repaired {
	edits := append(importAliasEdits(content), badDateEdits(content)...)

	if quotes := escapedQuoteEdits(content); len(quotes) > 0 {
		if _, err := parseSMI(applyEdits(content, edits)); err != nil {
			edits = append(edits, quotes...)
		}
	}
	if len(edits) == 0 {
		return repaired{Text: content}
	}

	out := repaired{Text: applyEdits(content, edits), shifts: map[int][]lineShift{}}
	lines := newLineIndex(content)
	for _, e := range sortedEdits(edits) {
		said := lines.at(e.At)
		e.Fix.Line, e.Fix.Column = said.Line, said.Column
		out.Fixes = append(out.Fixes, e.Fix)
		p := lines.at(e.Offset)
		s := lineShift{
			col: p.Column, at: p.Column,
			from: utf8.RuneCountInString(content[e.Offset : e.Offset+e.Length]),
			to:   utf8.RuneCountInString(e.Text),
		}
		if on := out.shifts[p.Line]; len(on) > 0 {
			before := on[len(on)-1]
			s.at = before.at + before.to + s.col - before.col - before.from
		}
		out.shifts[p.Line] = append(out.shifts[p.Line], s)
	}
	return out
}

// RepairResult is what Repair did to a buffer.
type RepairResult struct {
	// Content is the buffer with every repair written in. Empty when there was
	// nothing to repair.
	Content string `json:"content,omitempty"`
	// Fixes says what changed, where.
	Fixes []Diagnostic `json:"fixes"`
}

// Repair writes the lenient reading into the text: what the editor's "fix"
// does, so the file loads in other MIB tools as it does in SnmpLens.
func Repair(content string) RepairResult {
	r := repairSource(content)
	if len(r.Fixes) == 0 {
		return RepairResult{Fixes: []Diagnostic{}}
	}
	return RepairResult{Content: r.Text, Fixes: r.Fixes}
}

func applyEdits(content string, edits []edit) string {
	if len(edits) == 0 {
		return content
	}
	var b strings.Builder
	b.Grow(len(content))
	at := 0
	for _, e := range sortedEdits(edits) {
		if e.Offset < at {
			continue // overlapping; the scanners never produce one, but never write twice
		}
		b.WriteString(content[at:e.Offset])
		b.WriteString(e.Text)
		at = e.Offset + e.Length
	}
	b.WriteString(content[at:])
	return b.String()
}

func sortedEdits(edits []edit) []edit {
	return slices.SortedStableFunc(slices.Values(edits), func(a, b edit) int { return cmp.Compare(a.Offset, b.Offset) })
}

// codeSpans walks content as the SMI lexer does — a comment runs from `--` to
// the end of the line, a string from one quote to the next — and calls code
// for every run of text that is neither. Strings are reported to str with the
// offsets of their opening and closing quotes (close is -1 for a string the
// file never closes).
//
// escapes makes a quote preceded by a backslash part of the string, which is
// how the vendor who wrote it read it and how the repair finds it.
func codeSpans(content string, escapes bool, code func(from, to int), str func(open, close int, escaped []int)) {
	i, from := 0, 0
	for i < len(content) {
		switch {
		case content[i] == '-' && i+1 < len(content) && content[i+1] == '-':
			if code != nil {
				code(from, i)
			}
			end := strings.IndexByte(content[i:], '\n')
			if end < 0 {
				return
			}
			i += end
			from = i
		case content[i] == '"':
			if code != nil {
				code(from, i)
			}
			open := i
			var escaped []int
			j := i + 1
			for ; j < len(content); j++ {
				if content[j] != '"' {
					continue
				}
				if escapes && content[j-1] == '\\' {
					escaped = append(escaped, j)
					continue
				}
				break
			}
			if j >= len(content) {
				if str != nil {
					str(open, -1, escaped)
				}
				return
			}
			if str != nil {
				str(open, j, escaped)
			}
			i = j + 1
			from = i
		default:
			i++
		}
	}
	if code != nil {
		code(from, len(content))
	}
}

// nextWord is the first name or semicolon of s from i on, with an end of -1 past the last.
func nextWord(s string, i int) (from, to int) {
	letter := func(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
	for ; i < len(s); i++ {
		if s[i] == ';' {
			return i, i + 1
		}
		if letter(s[i]) {
			for to = i + 1; to < len(s) && (letter(s[to]) || s[to] >= '0' && s[to] <= '9' || s[to] == '_' || s[to] == '-'); {
				to++
			}
			return i, to
		}
	}
	return i, -1
}

// importAliasEdits finds `FROM <alias>` in the IMPORTS clause.
func importAliasEdits(content string) []edit {
	var edits []edit
	inImports, done, afterFrom := false, false, false
	codeSpans(content, false, func(from, to int) {
		if done {
			return
		}
		for at, end := nextWord(content[:to], from); end >= 0; at, end = nextWord(content[:to], end) {
			word := content[at:end]
			switch {
			case !inImports:
				inImports = word == "IMPORTS"
			case word == ";":
				done = true
				return
			case afterFrom:
				afterFrom = false
				if canonical, ok := moduleAliases[word]; ok {
					edits = append(edits, edit{
						Offset: at, Length: len(word), Text: canonical, At: at,
						Fix: Diagnostic{
							Severity: SevWarning, Code: CodeImportAlias, Symbol: word,
							Message: fmt.Sprintf("%q is not a module name; SnmpLens reads it as %s, which is what it means, but other MIB tools will not find it",
								word, canonical),
						},
					})
				}
			default:
				afterFrom = word == "FROM"
			}
		}
	}, nil)
	return edits
}

// escapedQuoteEdits finds `\"` inside strings and rewrites it as an apostrophe.
func escapedQuoteEdits(content string) []edit {
	var edits []edit
	codeSpans(content, true, nil, func(open, close int, escaped []int) {
		for _, q := range escaped {
			edits = append(edits, edit{
				Offset: q - 1, Length: 2, Text: "'", At: q - 1,
				Fix: Diagnostic{
					Severity: SevWarning, Code: CodeEscapedQuote,
					Message: `SMI strings have no escape character, so \" ends the string here; SnmpLens reads it as an apostrophe, but other MIB tools stop at it`,
				},
			})
		}
	})
	return edits
}

// dateClauseRe finds the clauses whose value is an ExtUTCTime. It runs over
// CODE only, so the words inside a DESCRIPTION never match.
var dateClauseRe = regexp.MustCompile(`\b(LAST-UPDATED|REVISION)\s*$`)

// datePartsRe splits a date string's content: the digits and the zone letter.
var datePartsRe = regexp.MustCompile(`^\s*([0-9]+)\s*([zZ]?)\s*$`)

// badDateEdits finds LAST-UPDATED and REVISION values that are not dates and
// that have one obvious reading.
func badDateEdits(content string) []edit {
	var edits []edit
	lastCode := ""
	codeSpans(content, false, func(from, to int) {
		lastCode = content[from:to]
	}, func(open, close int, _ []int) {
		clause := dateClauseRe.FindStringSubmatch(lastCode)
		lastCode = ""
		if clause == nil || close < 0 {
			return
		}
		value := content[open+1 : close]
		parts := datePartsRe.FindStringSubmatch(value)
		if parts == nil {
			return
		}
		digits, zone := parts[1], parts[2]
		var fixed string
		switch len(digits) {
		case 10, 12:
			if zone != "" && value == digits+zone {
				return // valid
			}
			fixed = digits + "Z"
		case 6, 8:
			// The day without the time: midnight is the only reading.
			fixed = digits + "0000Z"
		default:
			return
		}
		edits = append(edits, edit{
			Offset: open + 1, Length: close - open - 1, Text: fixed, At: open,
			Fix: Diagnostic{
				Severity: SevWarning, Code: CodeBadDate, Symbol: value,
				Message: fmt.Sprintf("%s %q is not a valid date (YYYYMMDDHHMMZ); SnmpLens reads it as %q, but other MIB tools reject the module",
					clause[1], value, fixed),
			},
		})
	})
	return edits
}
