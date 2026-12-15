package native

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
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
func formatter(object, typ, unit string, rate bool) func(float64) string {
	switch {
	case !rate && strings.EqualFold(typ, "TimeTicks"):
		return duration
	case octetRE.MatchString(object) && rate:
		// Octets per second read as a link rate, in bits.
		return func(v float64) string { return scale(v*8, 1000, []string{"", "k", "M", "G", "T"}, "bit/s", 1) }
	case octetRE.MatchString(object):
		return func(v float64) string { return scale(v, 1024, []string{"B", "KiB", "MiB", "GiB", "TiB"}, "", 1) }
	case unit == "%" || (unit == "" && !rate && percentRE.MatchString(object)):
		return func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + " %" }
	case unit != "":
		return func(v float64) string { return trim(v) + " " + unit }
	case rate:
		return func(v float64) string { return scale(v, 1000, []string{"", "k", "M", "G", "T"}, "/s", 2) }
	}
	return func(v float64) string { return scale(v, 1000, []string{"", "k", "M", "G", "T"}, "", 1) }
}

func scale(v, div float64, steps []string, suffix string, digits int) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	i := 0
	for v >= div && i < len(steps)-1 {
		v /= div
		i++
	}
	shown := strconv.FormatFloat(v, 'f', digits, 64)
	if i == 0 && v == math.Trunc(v) {
		shown = strconv.FormatFloat(v, 'f', 0, 64)
	}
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

// stateKind is what colours a state: read off the WORD the author's label map
// gives the number, never the number itself.
type stateKind int

const (
	stateUnknown stateKind = iota
	stateValue
	stateGood
	stateWarn
	stateBad
	stateFailed
)

// stateOf is the word to show and its kind.
func stateOf(p *point, labels map[string]string) (string, stateKind) {
	switch {
	case p == nil:
		return "—", stateUnknown
	case p.err != "":
		return p.err, stateFailed
	case p.value == nil:
		return "—", stateUnknown
	}
	key := strconv.FormatInt(int64(math.Round(*p.value)), 10)
	word := labels[key]
	if word == "" {
		return key, stateValue
	}
	lw := strings.ToLower(word)
	switch {
	case goodRE.MatchString(lw):
		return word, stateGood
	case badRE.MatchString(lw):
		return word, stateBad
	case warnRE.MatchString(lw):
		return word, stateWarn
	}
	return word, stateValue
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
