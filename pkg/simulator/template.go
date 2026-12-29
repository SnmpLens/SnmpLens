package simulator

import (
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Spot is which row of a parameter something is about: 0 for none. Where the
// parameter goes by another, as the ports of each member of a stack, Of is which
// of those the row is of and Place its place there, both from 1.
type Spot struct {
	Row   int `json:"row"`
	Of    int `json:"of,omitempty"`
	Place int `json:"place,omitempty"`
	// Number is how its device numbers it, ge-0/0/13 being 0/13: given where a
	// person reads it, and empty when that is what the above says.
	Number string `json:"number,omitempty"`
}

// spot is an instance a template is written for: as it is written, which may be
// several arcs, and the row it is, when it is one.
type spot struct {
	inst string
	Spot
	// of is the device it is filled for, nil where a file is only checked.
	of *liveShape
}

func rowSpot(s Spot) spot { return spot{inst: strconv.Itoa(s.Row), Spot: s} }

// at is a row of each, or what is about none, as a text of the device is filled.
func (s *liveShape) at(each, row int) spot {
	if each < 0 {
		return spot{of: s}
	}
	at := rowSpot(s.spot(each, row))
	at.of = s
	return at
}

// A template is a text of a model file with what stands for an instance in it.
// {#} is the instance; a number may be added to it, or take it several times:
// {#+4}, {100*#}. For the rows of a parameter that goes by another, {##} is the
// place in its group and {#members} the group, members being that other.
type template struct {
	parts []templatePart
}

type templatePart struct {
	text string
	// sum is what is in the braces, nil for a text.
	sum []templateTerm
	// own is what is the device's own: selfName, selfAddress, selfProvider, selfLine, or
	// the pattern of a serial number.
	own string
}

// selfName stands for the name the device was given, selfAddress for the address it
// has on its network, selfProvider for the one its provider has at the other end of its
// line, and selfLine for the one it has there itself.
const (
	selfName     = "{name}"
	selfAddress  = "{address}"
	selfProvider = "{provider}"
	selfLine     = "{line}"
)

var ownPattern = regexp.MustCompile(`\{name\}|\{address\}|\{provider\}|\{line\}|\{serial [^{}#]{1,60}\}`)

// readText is readTemplate for a text a device says, which may hold what is its
// own besides: its name, {name}, its address, {address}, its provider's, {provider},
// the one that gave it, {line}, and a serial number drawn for it, {serial 5A9999E?}, each 9 being a digit and each
// ? a letter or a digit. The same pattern is the same number wherever the device says
// it, and another for each row.
func (m *liveModel) readText(s string, each int) (template, error) {
	t, err := m.readTemplate(s, each)
	if err != nil || m.format < 2 {
		return t, err
	}
	return t.withOwn(), nil
}

// withOwn is t with what is the device's own told from its texts.
func (t template) withOwn() template {
	var parts []templatePart
	for _, p := range t.parts {
		at := 0
		for _, r := range ownPattern.FindAllStringIndex(p.text, -1) {
			if r[0] > at {
				parts = append(parts, templatePart{text: p.text[at:r[0]]})
			}
			parts = append(parts, templatePart{own: strings.TrimSuffix(strings.TrimPrefix(p.text[r[0]:r[1]], "{serial "), "}")})
			if is := p.text[r[0]:r[1]]; is == selfName || is == selfAddress || is == selfProvider || is == selfLine {
				parts[len(parts)-1].own = is
			}
			at = r[1]
		}
		if at < len(p.text) || p.sum != nil {
			parts = append(parts, templatePart{text: p.text[at:], sum: p.sum})
		}
	}
	return template{parts: parts}
}

// serialLetters are those a make writes serial numbers with: no vowel, to spell nothing.
const serialLetters = "0123456789BCDFGHJKLMNPQRSTVWXYZ"

// own is what is the device's own in a text: its name, its address, or the serial
// number pattern says. Where there is no device, what is as long.
func (at spot) own(pattern string) string {
	if pattern == selfName {
		if at.of == nil {
			return strings.Repeat("x", MaxDeviceName)
		}
		return at.of.name
	}
	if pattern == selfAddress {
		if at.of == nil || at.of.address == "" {
			return "0.0.0.0"
		}
		return at.of.address
	}
	if pattern == selfProvider {
		if at.of == nil || !at.of.provider.IsValid() {
			return "0.0.0.0"
		}
		return at.of.provider.String()
	}
	if pattern == selfLine {
		if at.of == nil || !at.of.line.IsValid() {
			return "0.0.0.0"
		}
		return at.of.line.String()
	}
	if at.of == nil {
		return pattern
	}
	h := fnv.New64a()
	h.Write([]byte(pattern))
	seed := mix(at.of.seed ^ h.Sum64() ^ uint64(at.Row)<<32)
	out := []byte(pattern)
	for i, c := range out {
		switch n := mix(seed + uint64(i)); c {
		case '9':
			out[i] = byte('0' + n%10)
		case '?':
			out[i] = serialLetters[n%uint64(len(serialLetters))]
		}
	}
	return string(out)
}

// templateTerm is times of one of the three, or a number when it is of none.
type templateTerm struct {
	of    byte // 0, '#' for the instance, 'p' for its place, 'g' for its group
	times int
}

// maxTemplateNumber bounds the numbers of a template: an OID's arc is no more.
const maxTemplateNumber = 1 << 31

var (
	bracesPattern = regexp.MustCompile(`\{[^{}]*#[^{}]*\}`)
	// firstBraces is what the first version of the format had: anything else is
	// text there.
	firstBraces = regexp.MustCompile(`^\{#(?:[+-][0-9]{1,6})?\}$`)
	termPattern = regexp.MustCompile(`^(?:([0-9]{1,10})\*)?#(#|[A-Za-z][A-Za-z0-9]*)?$`)
)

// readTemplate reads a text about the rows of each, or -1 for a list of
// instances or none.
func (m *liveModel) readTemplate(s string, each int) (template, error) {
	var t template
	at := 0
	text := func(s string) {
		if n := len(t.parts); s != "" && n > 0 && t.parts[n-1].sum == nil {
			t.parts[n-1].text += s
		} else if s != "" {
			t.parts = append(t.parts, templatePart{text: s})
		}
	}
	for _, r := range bracesPattern.FindAllStringIndex(s, -1) {
		text(s[at:r[0]])
		at = r[1]
		in := s[r[0]:r[1]]
		if m.format < 2 && !firstBraces.MatchString(in) {
			text(in)
			continue
		}
		sum, err := m.readBraces(in, each)
		if err != nil {
			return template{}, err
		}
		t.parts = append(t.parts, templatePart{sum: sum})
	}
	text(s[at:])
	return t, nil
}

func (m *liveModel) readBraces(in string, each int) ([]templateTerm, error) {
	return bracesTerms(in, func(word string) (byte, error) {
		by := -1
		if each >= 0 {
			by = m.rows[each].per
		}
		switch {
		case by < 0:
			return 0, fmt.Errorf("%s: {##} and the like are for the rows of a parameter with a \"per\"", in)
		case word == "#":
			return 'p', nil
		case word == m.params[by].Name:
			return 'g', nil
		}
		return 0, fmt.Errorf("%s: %q is not what %s go by", in, word, m.params[each].Name)
	})
}

// bracesTerms reads what is in braces, of saying what a word after the # stands for.
func bracesTerms(in string, of func(word string) (byte, error)) ([]templateTerm, error) {
	bad := fmt.Errorf("%s is not something that stands for a row: {#}, {#+4}, {100*#}", in)
	s := strings.ReplaceAll(in[1:len(in)-1], " ", "")
	var out []templateTerm
	for s != "" {
		sign := 1
		if s[0] == '+' || s[0] == '-' {
			if s[0] == '-' {
				sign = -1
			}
			s = s[1:]
		} else if len(out) > 0 {
			return nil, bad
		}
		end := strings.IndexAny(s, "+-")
		if end < 0 {
			end = len(s)
		}
		one := s[:end]
		s = s[end:]
		if n, err := strconv.Atoi(one); err == nil && n <= maxTemplateNumber {
			out = append(out, templateTerm{times: sign * n})
			continue
		}
		g := termPattern.FindStringSubmatch(one)
		if g == nil {
			return nil, bad
		}
		term := templateTerm{of: '#', times: sign}
		if g[1] != "" {
			n, err := strconv.Atoi(g[1])
			if err != nil || n > maxTemplateNumber {
				return nil, bad
			}
			term.times *= n
		}
		if g[2] != "" {
			what, err := of(g[2])
			if err != nil {
				return nil, err
			}
			term.of = what
		}
		out = append(out, term)
	}
	if len(out) == 0 {
		return nil, bad
	}
	return out, nil
}

// varies says that t is not the same for every instance.
func (t template) varies() bool {
	return slices.ContainsFunc(t.parts, func(p templatePart) bool { return p.sum != nil || p.own != "" })
}

// numbered says that t is not the same for every row, whatever the device.
func (t template) numbered() bool {
	return slices.ContainsFunc(t.parts, func(p templatePart) bool { return p.sum != nil })
}

func (t template) holds(own string) bool {
	return slices.ContainsFunc(t.parts, func(p templatePart) bool { return p.own == own })
}

// with is t with what stands for one thing of the device's own said.
func (t template) with(own, said string) template {
	if !t.holds(own) {
		return t
	}
	t.parts = slices.Clone(t.parts)
	for i, p := range t.parts {
		if p.own == own {
			t.parts[i] = templatePart{text: said}
		}
	}
	return t
}

// alone says that t is nothing but what stands for an instance: a number.
func (t template) alone() bool { return len(t.parts) == 1 && t.parts[0].sum != nil }

func (t template) fill(at spot) string {
	if len(t.parts) == 1 && !t.varies() {
		return t.parts[0].text
	}
	var b strings.Builder
	for _, p := range t.parts {
		if p.own != "" {
			b.WriteString(at.own(p.own))
			continue
		}
		if p.sum == nil {
			b.WriteString(p.text)
			continue
		}
		b.WriteString(at.sum(p.sum))
	}
	return b.String()
}

func (at spot) sum(terms []templateTerm) string {
	if len(terms) == 1 && terms[0] == (templateTerm{of: '#', times: 1}) {
		return at.inst // which may be several arcs
	}
	inst, _ := strconv.Atoi(at.inst)
	n := 0
	for _, t := range terms {
		of := 1
		switch t.of {
		case '#':
			of = inst
		case 'p':
			of = at.Place
		case 'g':
			of = at.Of
		}
		n += t.times * of
	}
	return strconv.Itoa(n)
}

// NameAt is a name of a model file about one row: "Port {#members}/{##}" is
// "Port 2/14". Anything that stands for no row is left as it is.
func NameAt(name string, at Spot) string {
	if at.Row == 0 || !strings.Contains(name, "#") {
		return name
	}
	return bracesPattern.ReplaceAllStringFunc(name, func(in string) string { return numberFor(in, at) })
}

// NumberAt is what a name says of the row it is about and nothing else, 0/13 for
// ge-0/0/13 written ge-{#members-1}/0/{##-1}: how the device numbers it. What follows a
// comma is what the row is for, as in "Eth1/{#+48}, to spine {#}". It is empty for a
// name that does not say.
func NumberAt(name string, at Spot) string {
	name, _, _ = strings.Cut(name, ",")
	said := bracesPattern.FindAllString(name, -1)
	for i, in := range said {
		said[i] = numberFor(in, at)
	}
	return strings.Join(said, "/")
}

// numberFor is what is in braces for a row, as it is written when it stands for none.
func numberFor(in string, at Spot) string {
	terms, err := bracesTerms(in, func(word string) (byte, error) {
		if at.Of == 0 {
			return 0, errNoGroup
		} else if word == "#" {
			return 'p', nil
		}
		return 'g', nil
	})
	if err != nil {
		return in
	}
	return rowSpot(at).sum(terms)
}

var errNoGroup = errors.New("these go by nothing")

// Numbered says that a name holds which row it is about.
func Numbered(name string) bool { return bracesPattern.MatchString(name) }
