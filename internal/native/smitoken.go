package native

import (
	"strings"
	"unicode"
)

// The MIB editor's colours are mibeditor/tokenize.js's tokeniser, ported: a
// stream read line by line, the state — inside a string or not — carried from
// one line to the next, since a DESCRIPTION spans many; a comment from `--` to
// the next `--` or the end of its line; a word coloured by the closed
// vocabularies below. testdata/smitokens.json, which tokenize.test.mjs reads
// too, holds the two to the same runs.

// The token classes, as tokenize.js names them.
const (
	smiMacro   = "mac"
	smiClause  = "kw"
	smiType    = "ty"
	smiValue   = "val"
	smiString  = "str"
	smiComment = "com"
	smiNumber  = "num"
	smiOp      = "op"
	smiPunct   = "pun"
)

var (
	smiMacros = smiWords(`MODULE-IDENTITY OBJECT-IDENTITY OBJECT-TYPE NOTIFICATION-TYPE
		TEXTUAL-CONVENTION OBJECT-GROUP NOTIFICATION-GROUP MODULE-COMPLIANCE
		AGENT-CAPABILITIES TRAP-TYPE`)
	smiClauses = smiWords(`DEFINITIONS BEGIN END IMPORTS EXPORTS FROM
		SYNTAX UNITS MAX-ACCESS ACCESS MIN-ACCESS STATUS
		DESCRIPTION REFERENCE INDEX AUGMENTS IMPLIED DEFVAL
		LAST-UPDATED ORGANIZATION CONTACT-INFO REVISION
		OBJECTS NOTIFICATIONS OBJECT MODULE MANDATORY-GROUPS
		GROUP WRITE-SYNTAX PRODUCT-RELEASE SUPPORTS VARIABLES
		IDENTIFIER SEQUENCE OF CHOICE SIZE`)
	smiTypes = smiWords(`INTEGER Integer32 Unsigned32 Counter32 Counter64 Gauge32
		TimeTicks OCTET STRING OBJECT NULL BITS IpAddress
		Opaque DisplayString TruthValue RowStatus PhysAddress
		MacAddress TimeStamp TimeInterval DateAndTime AutonomousType
		TestAndIncr RowPointer StorageType TDomain TAddress`)
	smiValues = smiWords(`read-only read-write read-create not-accessible
		accessible-for-notify write-only
		current deprecated obsolete mandatory optional
		true false`)
)

func smiWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// classifyWord is tokenize.js's: a bare word's class, or "" to leave it plain.
func classifyWord(w string) string {
	switch {
	case smiMacros[w]:
		return smiMacro
	case smiClauses[w]:
		return smiClause
	case smiTypes[w]:
		return smiType
	case smiValues[w]:
		return smiValue
	case strings.Trim(w, "0123456789") == "":
		return smiNumber
	}
	return ""
}

// smiToken is one token: a class over the runes from start to end.
type smiToken struct {
	start, end int
	class      string
}

// jsSpace is JavaScript's \s: Go's spaces but U+0085, and U+FEFF.
func jsSpace(r rune) bool {
	return r != 0x85 && (unicode.IsSpace(r) || r == 0xfeff)
}

func smiWordStart(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
}

func smiWordRune(r rune) bool { return smiWordStart(r) || r == '_' || r == '-' }

// tokeniseSMI is the text's tokens, classed ones only, in rune offsets.
func tokeniseSMI(text string) []smiToken {
	var out []smiToken
	inString := false
	base := 0
	for _, line := range strings.Split(text, "\n") {
		rs := []rune(line)
		at := func(i int) rune {
			if i < len(rs) {
				return rs[i]
			}
			return 0
		}
		for pos := 0; pos < len(rs); {
			start := pos
			class := ""
			switch {
			case inString:
				for pos < len(rs) {
					pos++
					if rs[pos-1] == '"' {
						inString = false
						break
					}
				}
				class = smiString
			case jsSpace(rs[pos]):
				for pos < len(rs) && jsSpace(rs[pos]) {
					pos++
				}
			case rs[pos] == '"':
				pos++
				inString, class = true, smiString
			case rs[pos] == '-' && at(pos+1) == '-':
				pos += 2
				for pos < len(rs) {
					if rs[pos] == '-' && at(pos+1) == '-' {
						pos += 2
						break
					}
					pos++
				}
				class = smiComment
			case smiWordStart(rs[pos]):
				pos++
				for pos < len(rs) && smiWordRune(rs[pos]) {
					pos++
				}
				class = classifyWord(string(rs[start:pos]))
			case rs[pos] == ':' && at(pos+1) == ':' && at(pos+2) == '=':
				pos += 3
				class = smiOp
			default:
				if strings.ContainsRune("{}(),;|", rs[pos]) {
					class = smiPunct
				}
				pos++
			}
			if class != "" {
				out = append(out, smiToken{start: base + start, end: base + pos, class: class})
			}
		}
		base += len(rs) + 1
	}
	return out
}
