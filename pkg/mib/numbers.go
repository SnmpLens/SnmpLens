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

// What a number typed may be, by the MIB of its object: within its range, and in the unit it is
// shown in.

// Range is one the MIB allows a number in.
type Range struct{ Min, Max int64 }

func (r Range) String() string {
	if r.Min == r.Max {
		return strconv.FormatInt(r.Min, 10)
	}
	return strconv.FormatInt(r.Min, 10) + ".." + strconv.FormatInt(r.Max, 10)
}

// whole is what the types of SNMP hold.
var whole = map[string]Range{
	"Integer": {math.MinInt32, math.MaxInt32}, "Gauge32": {0, math.MaxUint32}, "Counter32": {0, math.MaxUint32}, "TimeTicks": {0, math.MaxUint32},
}

// rangesOf are an object's, none for one whose type bounds it alone, and for an enumeration,
// whose names are what it may be.
func rangesOf(o *gm.Object) []Range {
	all, bounded := whole[gomibWireType(o.Type())]
	if !bounded || len(o.EffectiveEnums()) > 0 {
		return nil
	}
	var out []Range
	for _, r := range o.EffectiveRanges() {
		here := all // in words, MIN and MAX are what its type holds
		if lo, ok := r.Min.AsInt64(); ok {
			here.Min = max(lo, all.Min)
		}
		if hi, ok := r.Max.AsInt64(); ok {
			here.Max = min(hi, all.Max)
		}
		if here == all || here.Min > here.Max {
			return nil // it bounds nothing, or no number at all
		}
		out = append(out, here)
	}
	return out
}

func (o ObjectInfo) inRange(n int64) bool {
	return len(o.Ranges) == 0 || slices.ContainsFunc(o.Ranges, func(r Range) bool { return n >= r.Min && n <= r.Max })
}

// allowed are its ranges, in words.
func (o ObjectInfo) allowed() string {
	parts := make([]string, len(o.Ranges))
	for i, r := range o.Ranges {
		parts[i] = r.String()
	}
	return strings.Join(parts, ", ")
}

// Allows is what the MIB lets a value of it be: the ranges of a number, or how many octets there
// may be, "" when it says neither.
func (o ObjectInfo) Allows() string {
	if len(o.Ranges) > 0 {
		return o.allowed()
	}
	sizes := o.sizes()
	if sizes == "" {
		return ""
	}
	return sizes + " octets"
}

// otherTyped is what a text is sent as for an object that is no octets.
func (o ObjectInfo) otherTyped(text string) (string, *TypedError) {
	switch o.WireType {
	case "IpAddress":
		if a, err := netip.ParseAddr(text); err != nil || !a.Is4() {
			return "", &TypedError{Why: NotIPv4}
		}
		return text, nil
	case "Counter64":
		if _, err := strconv.ParseUint(text, 10, 64); err != nil {
			return "", &TypedError{Why: NotNumber}
		}
		return text, nil
	case "TimeTicks":
		if ticks, ok := textual.ParseSpan(text); ok {
			text = strconv.FormatUint(uint64(ticks), 10)
		}
	}
	all, number := whole[o.WireType]
	if !number {
		return text, nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	switch {
	case (err != nil || n < all.Min || n > all.Max) && o.WireType == "TimeTicks":
		return "", &TypedError{Why: NotSpan}
	case err != nil || n < all.Min || n > all.Max:
		no := &TypedError{Why: NotNumber}
		if o.Writing.Measure().Power != 0 {
			no.Allowed = o.Writing.Counted()
		}
		return "", no
	case !o.inRange(n):
		return "", &TypedError{Why: WrongRange, Allowed: o.allowed()}
	}
	return text, nil
}

// Scaled says that the object's figures are shown in another unit than the one it counts in:
// 235 is 23.5 dBm.
func (w Writing) Scaled() bool {
	m := w.Measure()
	return m.Power != 0 && !m.Aside
}

var shownRE = regexp.MustCompile(`^([+-]?)([0-9]+)(?:[.,]([0-9]*))?$`)

// Raw is the whole number that is shown so once it is scaled: Figure read backwards, 23.5 and
// 23,5 being 235 of an object that counts in tenths. It is false for what it cannot count: 23.55.
func (w Writing) Raw(shown string) (string, bool) {
	m := shownRE.FindStringSubmatch(strings.TrimSpace(shown))
	if m == nil {
		return "", false
	}
	before, after, power := m[2], strings.TrimRight(m[3], "0"), w.Measure().Power
	if power >= 0 {
		// Counted in hundreds: 500 is 5 of them, and 550 no number of them.
		kept := strings.TrimSuffix(before, strings.Repeat("0", power))
		if after != "" || power > 0 && len(kept) == len(before) && strings.Trim(before, "0") != "" {
			return "", false
		}
		before = kept
	} else {
		if len(after) > -power {
			return "", false
		}
		before += after + strings.Repeat("0", -power-len(after))
	}
	if before = strings.TrimLeft(before, "0"); before == "" {
		return "0", true
	}
	return strings.TrimPrefix(m[1], "+") + before, true
}
