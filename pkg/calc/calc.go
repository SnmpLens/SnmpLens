// Package calc is a computed value: a formula over readings of one device,
// such as the share of a port's speed it uses.
//
//	rate(1.3.6.1.2.1.31.1.1.1.6.3) * 8 / (1.3.6.1.2.1.31.1.1.1.15.3 * 1000000) * 100
//
// A formula can come from a preset somebody else wrote, so it is as small as
// it can be: numbers, + - * /, brackets, OIDs and five functions. No
// variable, no condition, no text, and a bound on its length and on what it
// reads. It is worked out on the poll clock (pkg/monitor), from what a round
// read, and stored as a reading of its own under its Key: a threshold, a chart
// or an export has it as it has any other.
package calc

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// MaxLen bounds a formula, in characters: far more than one that is
	// written, since a row's instance is put in it and a table indexed by a
	// name has long ones.
	MaxLen = 8000
	// MaxOIDs bounds what one formula reads: the processors of a large server.
	MaxOIDs = 128
	// Instance stands for a row's instance in a template, a formula written
	// once for every row of a table (see pkg/preset).
	Instance = "{#}"
	// Type is the type a computed value is stored with, where a reading has
	// its SNMP type.
	Type = "Computed"

	keyPrefix = "calc:"
	// maxArcs and maxArc are what an OID can be on the wire (RFC 2578 7.1.3).
	maxArcs = 128
	maxArc  = math.MaxUint32
)

// Value is a computed value as a session keeps it.
type Value struct {
	// Key stands where a reading's OID does: in the samples, the thresholds
	// and the charts.
	Key string `json:"key,omitempty"`
	// Name is what a person calls it. It is what an alert says, since a key
	// says nothing.
	Name    string `json:"name,omitempty"`
	Formula string `json:"formula"`
	Unit    string `json:"unit,omitempty"`
}

// Key is the key of the value formula computes. It is made from the formula,
// so the same one asked for twice is worked out once; instance, when a
// template was expanded for a row, ends it as it ends an OID, which is what a
// grid's cell shows.
func Key(formula, instance string) string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(formula), "")))
	key := keyPrefix + hex.EncodeToString(sum[:5])
	if instance != "" {
		key += "." + instance
	}
	return key
}

// IsKey reports whether oid is the key of a computed value and not an OID.
func IsKey(oid string) bool { return strings.HasPrefix(oid, keyPrefix) }

// Error is why a formula was refused. Code ends a message's key,
// calc.err.<code>, since who wrote the formula reads it in their language.
type Error struct {
	Code string
	Args map[string]string
}

// The reasons a formula is refused.
const (
	ErrEmpty           = "empty"
	ErrTooLong         = "tooLong"
	ErrTooManyOIDs     = "tooManyOids"
	ErrNoOID           = "noOid"
	ErrNotAnOID        = "notAnOid"
	ErrName            = "name"
	ErrUnknownFunction = "unknownFunction"
	ErrNeedsOID        = "needsOid"
	ErrUnexpected      = "unexpected"
	ErrIncomplete      = "incomplete"
)

func (e *Error) Error() string {
	a := e.Args
	switch e.Code {
	case ErrEmpty:
		return "the formula is empty"
	case ErrTooLong:
		return fmt.Sprintf("the formula has %s characters, at most %s", a["found"], a["max"])
	case ErrTooManyOIDs:
		return fmt.Sprintf("the formula reads %s objects, at most %s", a["found"], a["max"])
	case ErrNoOID:
		return "the formula reads no object"
	case ErrNotAnOID:
		return fmt.Sprintf("%q is not a number or a numeric OID", a["value"])
	case ErrName:
		return fmt.Sprintf("%q is a name, and no loaded MIB defines it", a["value"])
	case ErrUnknownFunction:
		return fmt.Sprintf("there is no function %q: rate, delta, max, mean and pow10", a["name"])
	case ErrNeedsOID:
		return fmt.Sprintf("%s takes one OID", a["name"])
	case ErrUnexpected:
		return fmt.Sprintf("%q is not expected at character %s", a["found"], a["at"])
	}
	return "the formula stops before its end"
}

func refuse(code string, args ...string) *Error {
	e := &Error{Code: code}
	for i := 0; i+1 < len(args); i += 2 {
		if e.Args == nil {
			e.Args = map[string]string{}
		}
		e.Args[args[i]] = args[i+1]
	}
	return e
}

// Reading is what a round read of one OID: its value, and what it moved by
// since the round before when that is known.
type Reading struct {
	Value, Delta, Rate *float64
	// Err is why there is no value.
	Err string
}

// Formula is a formula that was read, and can be worked out.
type Formula struct {
	src  string
	toks []token
	root node
	oids []string
}

// OIDs are what the formula reads, without a leading dot, each once.
func (f *Formula) OIDs() []string { return slices.Clone(f.oids) }

// Newer names what of the formula the first versions with formulas could not read, "" for
// nothing: mean, pow10, max of other than two, and more objects than they took.
func (f *Formula) Newer() string {
	for i, t := range f.toks {
		if t.kind != tokName {
			continue
		}
		if t.text == "mean" || t.text == "pow10" {
			return t.text
		}
		if t.text != "max" {
			continue
		}
		operands, depth := 1, 0
		for _, u := range f.toks[i+2:] {
			if u.text == "(" {
				depth++
			} else if u.text == ")" {
				if depth--; depth < 0 {
					break
				}
			} else if u.text == "," && depth == 0 {
				operands++
			}
		}
		if operands != 2 {
			return t.text
		}
	}
	if len(f.oids) > 16 {
		return strconv.Itoa(len(f.oids))
	}
	return ""
}

// Show is the formula with its OIDs named.
func (f *Formula) Show(name func(oid string) string) string {
	return rewrite(f.src, f.toks, func(t token) string {
		if t.kind == tokOID {
			return name(strings.TrimPrefix(t.text, "."))
		}
		return t.text
	})
}

// Parse reads a formula, or says why it cannot be: the error is an *Error.
func Parse(src string) (*Formula, error) { return parse(src, false) }

// ParseTemplate reads a formula whose OIDs may hold Instance. It says whether
// the template is one, and what it reads; it is worked out once an instance is
// in it.
func ParseTemplate(src string) (*Formula, error) { return parse(src, true) }

func parse(src string, template bool) (*Formula, error) {
	switch n := utf8.RuneCountInString(src); {
	case strings.TrimSpace(src) == "":
		return nil, refuse(ErrEmpty)
	case n > MaxLen:
		return nil, refuse(ErrTooLong, "found", strconv.Itoa(n), "max", strconv.Itoa(MaxLen))
	}
	toks, err := lex(src, template)
	if err != nil {
		return nil, err
	}
	p := parser{toks: toks}
	root, err := p.sum()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tokEnd {
		return nil, unexpected(t)
	}
	f := &Formula{src: src, toks: toks, root: root}
	for _, t := range toks {
		if oid := strings.TrimPrefix(t.text, "."); t.kind == tokOID && !slices.Contains(f.oids, oid) {
			f.oids = append(f.oids, oid)
		}
	}
	switch n := len(f.oids); {
	case n == 0:
		return nil, refuse(ErrNoOID)
	case n > MaxOIDs:
		return nil, refuse(ErrTooManyOIDs, "found", strconv.Itoa(n), "max", strconv.Itoa(MaxOIDs))
	}
	return f, nil
}

// Resolve writes the OID of each object src names, as lookup gives it: a
// person writes ifHCInOctets.3, and a formula is kept with numeric OIDs alone,
// or what it reads would depend on the MIBs loaded.
func Resolve(src string, lookup func(name string) (oid string, ok bool)) (string, error) {
	toks, err := lex(src, false)
	if err != nil {
		return "", err
	}
	for i, t := range toks {
		if t.kind != tokName || i+1 < len(toks) && toks[i+1].text == "(" {
			continue
		}
		if _, ok := lookup(t.text); !ok {
			return "", refuse(ErrName, "value", clip(t.text))
		}
	}
	return rewrite(src, toks, func(t token) string {
		if t.kind == tokName {
			if oid, ok := lookup(t.text); ok {
				return strings.TrimPrefix(oid, ".")
			}
		}
		return t.text
	}), nil
}

// Together writes one formula for all the rows of a table: what max and mean are of, where
// it holds Instance, is written once for each. An Instance outside of them is left.
func Together(template string, instances []string) (string, error) {
	f, err := ParseTemplate(template)
	if err != nil {
		return "", err
	}
	return forEach(template, f.toks, instances), nil
}

func forEach(src string, toks []token, instances []string) string {
	if len(toks) == 0 {
		return ""
	}
	var b strings.Builder
	at := toks[0].at
	for i := 0; i+1 < len(toks); i++ {
		if name := toks[i]; name.kind != tokName || name.text != "max" && name.text != "mean" {
			continue
		}
		b.WriteString(src[at : toks[i+1].at+1])
		first, depth := i+2, 0
		for i = first; i < len(toks) && depth >= 0; i++ {
			switch text := toks[i].text; {
			case text == "(":
				depth++
			case text == ")" && depth > 0:
				depth--
			case depth == 0 && (text == ")" || text == ","):
				each := forEach(src, toks[first:i], instances)
				if strings.Contains(each, Instance) {
					all := make([]string, len(instances))
					for n, in := range instances {
						all[n] = strings.ReplaceAll(each, Instance, in)
					}
					each = strings.Join(all, ", ")
				}
				b.WriteString(each)
				if first = i + 1; text == ")" {
					depth = -1
				} else {
					b.WriteString(", ")
				}
			}
		}
		i--
		at = toks[i].at // the bracket that ends it
	}
	last := toks[len(toks)-1]
	b.WriteString(src[at : last.at+len(last.text)])
	return b.String()
}

func rewrite(src string, toks []token, with func(token) string) string {
	var b strings.Builder
	at := 0
	for _, t := range toks {
		b.WriteString(src[at:t.at])
		b.WriteString(with(t))
		at = t.at + len(t.text)
	}
	b.WriteString(src[at:])
	return b.String()
}

// DividesByZero is what a value says whose divisor is 0: a speed the device
// does not know, a disk of no size.
const DividesByZero = "divides by zero"

// errNotYet is a formula with nothing to say this round: a rate or a delta
// needs a round before this one, and has none after a restart or an outage.
var errNotYet = errors.New("no value yet")

// Eval works the formula out from what read gives for each of its OIDs.
//
// There is no value, and no error, when a rate or a delta it needs has no
// round before it: that is waiting, and neither 0 nor a failure. An object
// that was not read is an error naming it.
func (f *Formula) Eval(read func(oid string) (Reading, bool)) (value float64, ok bool, err error) {
	// Every operand before the arithmetic: what is missing is said even in a
	// round where another has no rate yet.
	for _, oid := range f.oids {
		r, found := read(oid)
		switch {
		case !found:
			return 0, false, fmt.Errorf("%s was not read", oid)
		case r.Err != "":
			return 0, false, fmt.Errorf("%s: %s", oid, r.Err)
		case r.Value == nil:
			return 0, false, fmt.Errorf("%s is not a number", oid)
		}
	}
	v, err := f.root.eval(read)
	switch {
	case errors.Is(err, errNotYet):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	case math.IsNaN(v) || math.IsInf(v, 0):
		return 0, false, errors.New("the result is too large")
	}
	return v, true, nil
}

// Unavailable reports whether text, an error of Eval, says that the device has
// no such value, rather than that it could not be read.
func Unavailable(text string) bool {
	return text == DividesByZero || strings.HasSuffix(text, ": noSuchInstance") || strings.HasSuffix(text, ": noSuchObject")
}

type node interface {
	eval(read func(string) (Reading, bool)) (float64, error)
}

type number float64

func (n number) eval(func(string) (Reading, bool)) (float64, error) { return float64(n), nil }

// object is an OID in the formula: its value, or what rate or delta make of it.
type object struct{ oid, of string }

func (o object) eval(read func(string) (Reading, bool)) (float64, error) {
	r, _ := read(o.oid)
	v := r.Value
	switch o.of {
	case "rate":
		v = r.Rate
	case "delta":
		v = r.Delta
	}
	if v == nil {
		return 0, errNotYet
	}
	return *v, nil
}

type binary struct {
	op   byte
	a, b node
}

func (n binary) eval(read func(string) (Reading, bool)) (float64, error) {
	a, err := n.a.eval(read)
	if err != nil {
		return 0, err
	}
	b, err := n.b.eval(read)
	if err != nil {
		return 0, err
	}
	switch n.op {
	case '+':
		return a + b, nil
	case '-':
		return a - b, nil
	case '*':
		return a * b, nil
	}
	if b == 0 {
		return 0, errors.New(DividesByZero)
	}
	return a / b, nil
}

type tokenKind int

const (
	tokEnd tokenKind = iota
	tokNumber
	tokOID
	tokName
	tokSign // + - * / ( ) ,
)

type token struct {
	kind tokenKind
	text string
	// at is where it starts in the source, in bytes; column the same place as
	// a person counts it, from 1.
	at, column int
}

func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func lex(src string, template bool) ([]token, error) {
	var out []token
	for i := 0; i < len(src); {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		t := token{at: i, column: utf8.RuneCountInString(src[:i]) + 1}
		end := i + 1
		switch {
		case isDigit(c) || c == '.':
			for end < len(src) {
				if template && strings.HasPrefix(src[end:], Instance) {
					end += len(Instance)
				} else if isDigit(src[end]) || src[end] == '.' {
					end++
				} else {
					break
				}
			}
			t.kind = tokNumber
			// 1.3 is a number and 1.3.6 an OID: no object is two arcs deep.
			if strings.Count(strings.TrimPrefix(src[i:end], "."), ".") > 1 {
				t.kind = tokOID
			}
		case isLetter(c):
			t.kind, end = tokName, nameEnd(src, i)
		case strings.IndexByte("+-*/(),", c) >= 0:
			t.kind = tokSign
		default:
			_, size := utf8.DecodeRuneInString(src[i:])
			t.text = src[i : i+size]
			return nil, unexpected(t)
		}
		t.text = src[i:end]
		if t.kind == tokNumber {
			if _, err := strconv.ParseFloat(t.text, 64); err != nil {
				return nil, refuse(ErrNotAnOID, "value", clip(t.text))
			}
		}
		if t.kind == tokOID && !validOID(t.text) {
			return nil, refuse(ErrNotAnOID, "value", clip(t.text))
		}
		out = append(out, t)
		i = end
	}
	return out, nil
}

// nameEnd is where the name at i ends: ifInOctets, ifInOctets.3 or
// IF-MIB::ifInOctets.3. A hyphen is a minus, but in a module's name, which ::
// follows.
func nameEnd(src string, i int) int {
	word := func(j int, hyphen bool) int {
		for j < len(src) && (isLetter(src[j]) || isDigit(src[j]) || hyphen && src[j] == '-') {
			j++
		}
		return j
	}
	end := word(i, false)
	if m := word(i, true); strings.HasPrefix(src[m:], "::") {
		end = word(m+2, false)
	}
	for end+1 < len(src) && src[end] == '.' && isDigit(src[end+1]) {
		for end++; end < len(src) && isDigit(src[end]); end++ {
		}
	}
	return end
}

func validOID(s string) bool {
	arcs := strings.Split(strings.ReplaceAll(strings.TrimPrefix(s, "."), Instance, "1"), ".")
	if len(arcs) > maxArcs || arcs[0] != "0" && arcs[0] != "1" && arcs[0] != "2" {
		return false
	}
	for _, a := range arcs {
		if n, err := strconv.ParseUint(a, 10, 64); err != nil || n > maxArc {
			return false
		}
	}
	return true
}

type parser struct {
	toks []token
	i    int
}

func (p *parser) peek() token {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	return token{}
}

func (p *parser) next() token {
	t := p.peek()
	p.i++
	return t
}

// take passes the sign s, or says what is there instead.
func (p *parser) take(s string) error {
	if t := p.next(); t.text != s {
		return unexpected(t)
	}
	return nil
}

func unexpected(t token) error {
	if t.text == "" {
		return refuse(ErrIncomplete)
	}
	return refuse(ErrUnexpected, "found", clip(t.text), "at", strconv.Itoa(t.column))
}

func (p *parser) sum() (node, error)     { return p.chain("+-", p.product) }
func (p *parser) product() (node, error) { return p.chain("*/", p.factor) }

func (p *parser) chain(ops string, of func() (node, error)) (node, error) {
	a, err := of()
	for err == nil {
		t := p.peek()
		if t.kind != tokSign || !strings.Contains(ops, t.text) {
			return a, nil
		}
		p.next()
		var b node
		if b, err = of(); err == nil {
			a = binary{op: t.text[0], a: a, b: b}
		}
	}
	return nil, err
}

func (p *parser) factor() (node, error) {
	switch t := p.next(); {
	case t.kind == tokNumber:
		v, _ := strconv.ParseFloat(t.text, 64)
		return number(v), nil
	case t.kind == tokOID:
		return object{oid: strings.TrimPrefix(t.text, ".")}, nil
	case t.kind == tokName:
		return p.call(t)
	case t.text == "-":
		n, err := p.factor()
		return binary{op: '-', a: number(0), b: n}, err
	case t.text == "(":
		n, err := p.sum()
		if err != nil {
			return nil, err
		}
		return n, p.take(")")
	default:
		return nil, unexpected(t)
	}
}

// several is the highest of its operands, or their mean.
type several struct {
	of   string
	each []node
}

func (n several) eval(read func(string) (Reading, bool)) (float64, error) {
	var sum, highest float64
	for i, e := range n.each {
		v, err := e.eval(read)
		if err != nil {
			return 0, err
		}
		if sum += v; i == 0 || v > highest {
			highest = v
		}
	}
	if n.of == "mean" {
		return sum / float64(len(n.each)), nil
	}
	return highest, nil
}

// powerOfTen is what a sensor divides its value by, which it gives as a number of
// decimals (RFC 3433).
type powerOfTen struct{ of node }

func (n powerOfTen) eval(read func(string) (Reading, bool)) (float64, error) {
	v, err := n.of.eval(read)
	return math.Pow(10, v), err
}

// call reads what follows a name: a function's operands.
func (p *parser) call(name token) (node, error) {
	if p.peek().text != "(" {
		return nil, refuse(ErrName, "value", clip(name.text))
	}
	p.next()
	switch name.text {
	case "rate", "delta":
		// One OID and nothing else: what a counter moved by is worked out for
		// one counter, with its own wraps.
		t := p.next()
		if t.kind == tokName {
			return nil, refuse(ErrName, "value", clip(t.text))
		}
		if t.kind != tokOID || p.next().text != ")" {
			return nil, refuse(ErrNeedsOID, "name", name.text)
		}
		return object{oid: strings.TrimPrefix(t.text, "."), of: name.text}, nil
	case "pow10":
		n, err := p.sum()
		if err != nil {
			return nil, err
		}
		return powerOfTen{n}, p.take(")")
	case "max", "mean":
		n := several{of: name.text}
		for {
			e, err := p.sum()
			if err != nil {
				return nil, err
			}
			if n.each = append(n.each, e); p.peek().text != "," {
				return n, p.take(")")
			}
			p.next()
		}
	}
	return nil, refuse(ErrUnknownFunction, "name", clip(name.text))
}

func clip(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}
