package mib

import (
	"math"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	gm "github.com/gosnmp/gomib/mib"

	"SnmpLens/pkg/textual"
)

// Writing is how the values of an object are to be written, as its MIB says:
// what a date, a set of bits or a tenth of a dBm is sent as says nothing to a
// person.
type Writing struct {
	// Hint is the DISPLAY-HINT of its type, or of the one that is made from.
	Hint string `json:"hint,omitempty"`
	// Units is its UNITS clause, as it is.
	Units string `json:"units,omitempty"`
	// Bits says that it is a BITS, whose names are in EnumValues by their places.
	Bits bool `json:"bits,omitempty"`
	// Address says that it is an InetAddress: of which kind, another object says.
	Address bool `json:"address,omitempty"`
	// Ports says that it is a set of ports, eight an octet, of which the first is 1.
	Ports bool `json:"ports,omitempty"`
	// Percent says that it is a percentage by its range or its description, for
	// an object that has no UNITS.
	Percent bool `json:"percent,omitempty"`
}

// writingOf is how the values of o are written.
func writingOf(o *gm.Object) Writing {
	w := Writing{Hint: o.EffectiveDisplayHint(), Units: o.Units(), Bits: len(o.EffectiveEnums()) == 0 && len(o.EffectiveBits()) > 0}
	if t := o.Type(); t != nil {
		w.Address = w.Hint == "" && t.Name() == "InetAddress"
		if w.Ports = portList(t.Name(), t.Description()); w.Hint == "" && (w.Ports || t.Name() == "PortList") {
			// Eight ports an octet, as only its DESCRIPTION says: one of them is no letter.
			w.Hint = "1x:"
		}
	}
	w.Percent = w.Units == "" && len(o.EffectiveEnums()) == 0 && percentage(o.Name(), o.Description(), o.EffectiveRanges())
	return w
}

var (
	percentNameRE = regexp.MustCompile(`(?i)percent|pct|utili|usage|load`)
	percentRE     = regexp.MustCompile(`(?i)percent`)
	// otherwiseRE are the percentages that are counted in something else.
	otherwiseRE = regexp.MustCompile(`(?i)tenth|hundredth|thousandth|times the|number of|0\.\d|\bor percent`)
)

// percentage says whether an object that gives no unit is a percentage. Its name
// alone does not: a memory's usage is in bytes as often. One that goes from 0 to
// 100 is when its name or its description says so; one that may hold anything,
// when both do.
func percentage(name, description string, ranges []gm.Range) bool {
	hundred := false
	for _, r := range ranges {
		// In words, MIN and MAX are no numbers, and bound nothing.
		lo, lowest := strconv.ParseInt(r.Min.String(), 10, 64)
		hi, highest := strconv.ParseInt(r.Max.String(), 10, 64)
		switch {
		case highest != nil:
		case lowest == nil && hi == 100 && lo >= -1 && lo <= 1:
			hundred = true
		case hi < 0: // -1, for what is not known
		case hi < math.MaxInt32:
			return false
		}
	}
	if hundred {
		return percentNameRE.MatchString(name) || percentRE.MatchString(description) || strings.Contains(description, "%")
	}
	return percentNameRE.MatchString(name) && percentRE.MatchString(description) && !otherwiseRE.MatchString(description)
}

// Measure is what the object's figures count. UNITS is what the figure is in
// once its DISPLAY-HINT is applied; those that say a scale there say again what
// the hint does.
func (w Writing) Measure() Measure {
	m := measureOf(w.Units)
	if w.Units == "" && w.Percent {
		m.Unit = "%"
	}
	if places, ok := strings.CutPrefix(w.Hint, "d-"); ok && m.Power == 0 {
		if n, err := strconv.Atoi(places); err == nil && n > 0 && n <= 9 {
			m.Power = -n
		}
	}
	return m
}

// Counted is what one of the object's figures is as they are sent, for whoever
// reads them so: its UNITS, with the scale that only its DISPLAY-HINT gives.
func (w Writing) Counted() string {
	if w.Units == "" && w.Percent {
		return "percent"
	}
	if p := w.Measure().Power; p != measureOf(w.Units).Power {
		_, frac := Shift("1", p)
		return strings.TrimSpace("0." + frac + " " + w.Units)
	}
	return w.Units
}

var wholeRE = regexp.MustCompile(`^-?[0-9]+$`)

// Figure writes a whole number, by its digits, in the unit it counts: -235 in
// tenths of a dBm is -23.5 dBm. It is "" when its MIB gives it none.
func (w Writing) Figure(digits string) string {
	m := w.Measure()
	if m == (Measure{}) || m.Aside || !wholeRE.MatchString(digits) {
		return ""
	}
	whole, frac := Shift(digits, m.Power)
	if frac != "" {
		whole += "." + frac
	}
	return strings.TrimSpace(whole + " " + m.Unit)
}

const (
	dateHint = "2d-1d-1d,1d:1d:1d.1d,1a1d:1d"
	// unnamedMost is how many bits that its MIB does not name a BITS may have
	// set, past which it is something else.
	unnamedMost = 8
	// hexTextLong is how long a text may be and still be taken for the octets its
	// hint has in hexadecimal: a MAC address may look like a word, and some agents
	// send one as the text a person would write.
	hexTextLong = 8
)

var (
	textHintRE = regexp.MustCompile(`^(?:\d+[at])+$`)
	hexHintRE  = regexp.MustCompile(`^(?:\d+x[^0-9]?)+$`)
	ipv6HintRE = regexp.MustCompile(`^2x:(?:2x:)*(?:2x)?(?:%4d)?$`)
	hostRE     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
)

// Octets writes what was sent as octets, and says whether the MIB says how: it
// is written as it always was otherwise, as a text if it is one and else in
// hexadecimal. none is how a set of bits with none set is said.
func (i OidInfo) Octets(b []byte, none string) (string, bool) {
	w := i.Writing
	switch {
	case w.Bits:
		return i.bits(b, none)
	case len(b) == 0:
		return "", false
	case w.Address:
		return inetAddress(b)
	case w.Hint == "":
		return "", false
	case w.Hint == dateHint:
		if d, ok := textual.ReadDate(b); ok {
			return d.String(), true
		}
		return "", false
	case textHintRE.MatchString(w.Hint):
		return textual.Text(b)
	case ipv6HintRE.MatchString(w.Hint) && (len(b) == 16 || len(b) == 20):
		return ipAddress(b), true
	case hexHintRE.MatchString(w.Hint) && len(b) > hexTextLong && textual.Printable(b):
		return "", false
	}
	s, ok := gm.FormatOctets(w.Hint, b, gm.HexUpper)
	return s, ok && textual.Printable([]byte(s))
}

// bits names those that are set, in the order of their places: the first is the
// highest of the first octet (RFC 2578 7.1.4).
func (i OidInfo) bits(b []byte, none string) (string, bool) {
	names := make(map[int64]string, len(i.EnumValues))
	for name, at := range i.EnumValues {
		names[at] = name
	}
	var set []string
	unnamed := 0
	for n, c := range b {
		for k := range 8 {
			if c&(0x80>>k) == 0 {
				continue
			}
			at := int64(n*8 + k)
			name := names[at]
			if name == "" {
				if name, unnamed = "bit", unnamed+1; unnamed > unnamedMost {
					return "", false
				}
			}
			set = append(set, name+"("+strconv.FormatInt(at, 10)+")")
		}
	}
	if len(set) == 0 {
		return none, true
	}
	return strings.Join(set, ", "), true
}

// inetAddress reads an InetAddress without the InetAddressType that says what it
// is: by how many octets there are, which are those of a name only when they
// write one. Four always are an address: a name that short has no domain.
func inetAddress(b []byte) (string, bool) {
	switch len(b) {
	case 4:
		return ipAddress(b), true
	case 8, 16, 20:
		if !hostRE.Match(b) {
			return ipAddress(b), true
		}
	}
	return "", false
}

// ipAddress is an address of 4 or 16 octets, followed or not by the four of its
// zone (RFC 4001).
func ipAddress(b []byte) string {
	at := 4
	if len(b) >= 16 {
		at = 16
	}
	a, _ := netip.AddrFromSlice(b[:at])
	if z := b[at:]; len(z) == 4 {
		return a.String() + "%" + strconv.FormatUint(uint64(z[0])<<24|uint64(z[1])<<16|uint64(z[2])<<8|uint64(z[3]), 10)
	}
	return a.String()
}

// Enum is the name of a value of an enumeration, "" when it is none.
func (i OidInfo) Enum(value int64) string {
	if i.Writing.Bits {
		return ""
	}
	var names []string
	for name, v := range i.EnumValues {
		if v == value {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return slices.Min(names)
}
