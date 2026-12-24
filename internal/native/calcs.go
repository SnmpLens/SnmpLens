package native

import (
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/storage"
)

// A computed value (pkg/calc) is a series of its session like any other, but
// for four things: it is called by the name it was given, written in the unit
// it was given, has no rate of its own, and may be one the device has not got.

// shownIn is what a session's reading is called: a computed value's own name,
// its formula under the pointer, or what oidShownFor makes of an OID.
//
// By session, and not in one map of names: port 3 of two devices is one key,
// and each calls it by its own name.
func (u *ui) shownIn(s storage.Session, oid string) oidShown {
	c, ok := s.Calc(oid)
	if !ok {
		return u.oidShownFor(oid)
	}
	formula := u.formulaShown(c.Formula)
	return oidShown{name: cmpOr(c.Name, formula), tip: formula}
}

// formulaShown is a formula with its objects named, or as written when it is
// not one.
func (u *ui) formulaShown(formula string) string {
	f, err := calc.ParseTemplate(formula)
	if err != nil {
		return formula
	}
	return f.Show(func(oid string) string {
		if strings.Contains(oid, calc.Instance) {
			base := strings.TrimSuffix(oid, "."+calc.Instance)
			if name := u.oidShownFor(base).name; name != base {
				return name + "." + calc.Instance
			}
			return oid
		}
		return u.oidShownFor(oid).name
	})
}

// eventOID is the object of an event: a threshold's on a computed value has a
// key for one, and carries the name.
func (u *ui) eventOID(e events.Event) oidShown {
	if name, ok := e.Params["oid"].(string); ok && calc.IsKey(e.OID) {
		return oidShown{name: u.anon.shownText(name), tip: u.anon.shownText(name)}
	}
	return u.oidShownFor(e.OID)
}

// measureOf is unitFor for a session's reading.
func (u *ui) measureOf(s storage.Session, oid, typ string, mode int) (string, func(float64) string) {
	if c, ok := s.Calc(oid); ok && mode != modeLatency {
		return c.Unit, inUnit(c.Unit)
	}
	obj, _ := u.names.of(oid)
	return u.unitFor(obj, typ, mode)
}

// scaledUnits are the units a number is written with a prefix in: 1.2 Mbit/s.
// In any other, what is written is the number: a million euros is no M€.
var scaledUnits = []string{"bit/s", "b/s", "bps", "B/s", "pkt/s", "pps", "/s", "Hz", "W", "VA"}

// inUnit writes a figure in the unit a person gave it.
func inUnit(unit string) func(float64) string { return inUnitTo(unit, nil) }

func inUnitTo(unit string, decimals *int) func(float64) string {
	return func(v float64) string {
		switch {
		case unit == "":
			return scaleTo(v, 1000, []string{"", "k", "M", "G", "T"}, "", 2, decimals)
		case unit == "%" && decimals == nil:
			return percent(v)
		case unit == "B":
			return scaleTo(v, 1024, []string{"B", "KiB", "MiB", "GiB", "TiB"}, "", 1, decimals)
		case slices.Contains(scaledUnits, unit):
			return scaleTo(v, 1000, []string{"", "k", "M", "G", "T"}, unit, 1, decimals)
		case decimals != nil:
			return strconv.FormatFloat(v, 'f', *decimals, 64) + " " + unit
		}
		return trim(v) + " " + unit
	}
}

// percent keeps two figures of a small share: errors are worth looking at from
// a hundredth of a percent, which one decimal writes 0.0 %.
func percent(v float64) string {
	digits := 1
	if v > -1 && v < 1 && v != 0 {
		digits = 2
	}
	return strconv.FormatFloat(v, 'f', digits, 64) + " %"
}

// absent reports a computed value the device has not got: a port with no
// speed, a disk of no size. It is no figure, and no failure either.
func (p point) absent() bool { return p.typ == calc.Type && calc.Unavailable(p.err) }

// failed reports a reading that gave no figure and should have.
func (p point) failed() bool { return !p.absent() && (p.err != "" || p.value == nil) }

// why is a reading's error as a cell has room for it: a computed value's names
// the object that failed first.
func (p point) why() string {
	if _, after, ok := strings.Cut(p.err, ": "); ok && p.typ == calc.Type {
		return after
	}
	return p.err
}

// bandApplies reports whether a mode shows the figure a band is about: what
// was read, which is what a computed value is in every mode but the response
// time.
func bandApplies(oid string, mode int) bool {
	return mode == modeRaw || mode != modeLatency && calc.IsKey(oid)
}
