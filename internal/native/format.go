package native

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
)

// The rules of frontend/src/utils/snmpUnits.js and stateColour.js, in Go. In
// the plan's step 4 they would be the ONLY copy, tested with go test.

var (
	octetRE   = regexp.MustCompile(`(?i)octets|bytes|bandwidth`)
	percentRE = regexp.MustCompile(`(?i)percent|pct|utili|usage|load`)
	goodRE    = regexp.MustCompile(`^(up|ok|on|active|normal|enabled|good|running)$`)
	badRE     = regexp.MustCompile(`^(down|off|fail|failed|error|critical|inactive|disabled)$`)
	warnRE    = regexp.MustCompile(`^(testing|unknown|dormant|warning|degraded)$`)
)

func isCounter(typ string) bool { return strings.Contains(strings.ToLower(typ), "counter") }

// formatter says how to write a reading: from the object's name, its SNMP type
// and whether it is shown as a rate. unit, when the preset gives one, wins.
// decimals, when a widget asks for some, are always that many — a column of
// figures whose length changes is hard to read; nil leaves each unit its own.
func formatter(object, typ, unit string, rate bool, decimals *int) func(float64) string {
	thousand := func(suffix string, digits int) func(float64) string {
		return func(v float64) string {
			return scaleTo(v, 1000, []string{"", "k", "M", "G", "T"}, suffix, digits, decimals)
		}
	}
	switch {
	case !rate && strings.EqualFold(typ, "TimeTicks"):
		return duration
	case octetRE.MatchString(object) && rate:
		// Octets per second read as a link rate, in bits.
		bits := thousand("bit/s", 1)
		return func(v float64) string { return bits(v * 8) }
	case octetRE.MatchString(object):
		return inUnitTo("B", decimals)
	case unit != "":
		return inUnitTo(unit, decimals)
	case !rate && percentRE.MatchString(object):
		return inUnitTo("%", decimals)
	case rate:
		return thousand("/s", 2)
	}
	return thousand("", 1)
}

func scale(v, div float64, steps []string, suffix string, digits int) string {
	return scaleTo(v, div, steps, suffix, digits, nil)
}

func scaleTo(v, div float64, steps []string, suffix string, digits int, decimals *int) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	i := 0
	for v >= div && i < len(steps)-1 {
		v /= div
		i++
	}
	switch {
	case decimals != nil:
		digits = *decimals
	case i == 0 && v == math.Trunc(v):
		digits = 0
	}
	shown := strconv.FormatFloat(v, 'f', digits, 64)
	unit := strings.TrimSpace(steps[i] + suffix)
	if unit == "" {
		return sign + shown
	}
	return sign + shown + " " + unit
}

func trim(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// duration writes TimeTicks, hundredths of a second.
func duration(ticks float64) string {
	s := int64(math.Abs(ticks)) / 100
	d := s / 86400
	s %= 86400
	h := s / 3600
	s %= 3600
	m := s / 60
	s %= 60
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh %dm", d, h, m)
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// stateOf is the word to show and its kind: the colour the widget gives the
// state, else read off the WORD its label map gives the number, never the
// number itself.
func stateOf(p *point, w preset.Widget) (string, kit.State) {
	switch {
	case p == nil || p.absent():
		return "—", kit.StateUnknown
	case p.err != "":
		return p.why(), kit.StateFailed
	case p.value == nil:
		return "—", kit.StateUnknown
	}
	key := strconv.FormatInt(int64(math.Round(*p.value)), 10)
	word := w.Labels[key]
	if word == "" {
		word = key
	}
	if set, ok := w.States[key]; ok {
		return word, stateKinds[set]
	}
	return word, wordKind(w.Labels[key])
}

// stateKinds are the colours a widget may give a state.
var stateKinds = map[string]kit.State{
	preset.StateGood: kit.StateGood, preset.StateWarn: kit.StateWarn, preset.StateBad: kit.StateBad, preset.StateNone: kit.StateValue,
}

// wordKind is a state's colour by its word, when the word is one of those most
// MIBs use: anything else has to be told.
func wordKind(word string) kit.State {
	lw := strings.ToLower(word)
	switch {
	case goodRE.MatchString(lw):
		return kit.StateGood
	case badRE.MatchString(lw):
		return kit.StateBad
	case warnRE.MatchString(lw):
		return kit.StateWarn
	}
	return kit.StateValue
}

var portRE = regexp.MustCompile(`^([A-Za-z]+)([0-9][0-9/.:]*)$`)

// shortPort is a port's name as a switch's CLI abbreviates it, the
// topology's rule: GigabitEthernet0/1 is Gi0/1. A short name (Vlan1) is kept.
func shortPort(name string) string {
	m := portRE.FindStringSubmatch(name)
	if m == nil || len(m[1]) <= 4 {
		return name
	}
	return m[1][:2] + m[2]
}

// instanceOf is what follows the last arc a grid cell's OIDs share: the port.
func instanceOf(oid string) string {
	if i := strings.LastIndexByte(oid, '.'); i >= 0 {
		return oid[i+1:]
	}
	return oid
}

// valueText is formatValueWithEnum (utils/mibTree.js): an enumeration's
// name and number, a TimeTicks as the time it counts and the count, a number
// of a numeric type with five figures or more grouped as the window's
// language groups it — toLocaleString's — and anything else as it came.
func valueText(v any, info mib.OidInfo, typ, locale string) string {
	num, isNum := numberOf(v)
	if isNum && len(info.EnumValues) > 0 {
		names := make([]string, 0, len(info.EnumValues))
		for name := range info.EnumValues {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if float64(info.EnumValues[name]) == num {
				return name + "(" + strconv.FormatFloat(num, 'f', -1, 64) + ")"
			}
		}
	}
	if isNum && numericTypes[typ] {
		if typ == "TimeTicks" {
			return ticksText(v, num) + " (" + grouped(v, num, locale) + ")"
		}
		if math.Abs(num) >= 10000 {
			return grouped(v, num, locale)
		}
	}
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return "null"
	}
	return fmt.Sprint(v)
}

// numericTypes are the SNMP types that carry a number, as gosnmp names them:
// only those are grouped, since an OCTET STRING of digits is text. The same
// list as NUMERIC_TYPES in utils/formatting.js, which a test holds it to.
var numericTypes = map[string]bool{
	"Integer": true, "Counter32": true, "Gauge32": true, "TimeTicks": true, "Counter64": true,
	"Uinteger32": true, "OpaqueFloat": true, "OpaqueDouble": true,
}

// numberOf is JavaScript's Number(value) for the values a result carries:
// the integers and the decimals formatSnmpValue gives, and a string read as a
// decimal, the empty string as 0.
func numberOf(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case int:
		return float64(n), true
	case float64:
		return n, true
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, true
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// ticksText is formatTimeTicks (utils/formatting.js): hundredths of a
// second as days, hours, minutes and seconds, the larger units left out
// while they are zero; a negative count as it came.
func ticksText(v any, ticks float64) string {
	total := int64(math.Floor(ticks / 100))
	if total < 0 {
		return fmt.Sprint(v)
	}
	d, h, m, s := total/86400, total%86400/3600, total%3600/60, total%60
	var parts []string
	if d > 0 {
		parts = append(parts, fmt.Sprintf("%dd", d))
	}
	if h > 0 || d > 0 {
		parts = append(parts, fmt.Sprintf("%dh", h))
	}
	if m > 0 || h > 0 || d > 0 {
		parts = append(parts, fmt.Sprintf("%dm", m))
	}
	return strings.Join(append(parts, fmt.Sprintf("%ds", s)), " ")
}

// separator is how a language writes a number.
type separator struct {
	group, decimal string
	four           bool
}

// separators are how each language of the window writes a number, as the
// CLDR gives them to toLocaleString: between groups of three figures, before
// the fraction, and whether a number of four figures is grouped at all.
var separators = map[string]separator{
	"en": {",", ".", true},
	"fr": {" ", ",", true},
	"de": {".", ",", true},
	"es": {".", ",", false},
	"zh": {",", ".", true},
}

// grouped is a number as toLocaleString writes it in the window's
// language: its figures in groups of three, at most three after the
// decimal separator. An integer is written from its own digits, so a
// Counter64 past 2^53 keeps every one.
func grouped(v any, num float64, locale string) string {
	sep, ok := separators[locale]
	if !ok {
		sep = separators["en"]
	}
	var whole, frac string
	switch n := v.(type) {
	case int64:
		whole = strconv.FormatInt(n, 10)
	case uint64:
		whole = strconv.FormatUint(n, 10)
	case *big.Int:
		whole = n.String()
	default:
		s := strconv.FormatFloat(num, 'f', 3, 64)
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		whole, frac, _ = strings.Cut(s, ".")
	}
	return separated(whole, frac, sep)
}

// fixedNumber is x with so many decimals, written in the window's language.
func fixedNumber(x float64, digits int, locale string) string {
	sep, ok := separators[locale]
	if !ok {
		sep = separators["en"]
	}
	whole, frac, _ := strings.Cut(strconv.FormatFloat(x, 'f', digits, 64), ".")
	return separated(whole, frac, sep)
}

func separated(whole, frac string, sep separator) string {
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	if len(whole) > 4 || (len(whole) == 4 && sep.four) {
		var b strings.Builder
		for i, r := range whole {
			if i > 0 && (len(whole)-i)%3 == 0 {
				b.WriteString(sep.group)
			}
			b.WriteRune(r)
		}
		whole = b.String()
	}
	if frac != "" {
		return sign + whole + sep.decimal + frac
	}
	return sign + whole
}
