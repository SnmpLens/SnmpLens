package devicesheet

import "github.com/gosnmp/gosnmp"

// Supply is how a UPS is: UPS-MIB (RFC 1628), and what PowerNet-MIB says beside it.
type Supply struct {
	OnBattery bool
	// Seconds is for how long it has been, when it says.
	Seconds int
	// Low is a battery about to end, Replace one the UPS wants changed.
	Low, Replace bool
	// Bypassed says that what is behind it is fed past it, and Off that it feeds
	// nothing.
	Bypassed, Off bool
	// Charge is in percent and Minutes what is left at this load, nil when it does
	// not say.
	Charge, Minutes *int
	// Alarms is how many it has of its own.
	Alarms int
}

const (
	upsMIB   = "1.3.6.1.2.1.33.1."
	powerNet = "1.3.6.1.4.1.318.1.1.1."

	upsBattery = upsMIB + "2.1.0" // unknown, normal, low, depleted
	upsSeconds = upsMIB + "2.2.0"
	upsMinutes = upsMIB + "2.3.0"
	upsCharge  = upsMIB + "2.4.0"
	upsSource  = upsMIB + "4.1.0" // other, none, normal, bypass, battery, booster, reducer
	upsAlarms  = upsMIB + "6.1.0"
	apcBattery = powerNet + "2.1.1.0" // unknown, normal, low, in fault
	apcCharge  = powerNet + "2.2.1.0"
	apcReplace = powerNet + "2.2.4.0" // no, yes
	apcOutput  = powerNet + "4.1.1.0" // unknown, on line, on battery, ...
)

var supplyObjects = []string{upsBattery, upsSeconds, upsMinutes, upsCharge, upsSource, upsAlarms, apcBattery, apcCharge, apcReplace, apcOutput}

// readSupply is nil for a device that is no UPS.
func readSupply(of map[string]gosnmp.SnmpPDU) *Supply {
	num := func(oid string) int {
		v, ok := numberOf(of[oid])
		if !ok {
			return -1
		}
		return int(v)
	}
	source, output := num(upsSource), num(apcOutput)
	if num(upsBattery) < 0 && source < 0 && num(apcBattery) < 0 && output < 0 {
		return nil
	}
	s := &Supply{
		OnBattery: source == 5 || output == 3 || num(upsSeconds) > 0,
		Low:       num(upsBattery) == 3 || num(upsBattery) == 4 || num(apcBattery) == 3,
		Replace:   num(apcReplace) == 2 || num(apcBattery) == 4,
		Bypassed:  source == 4 || output == 6 || output == 9 || output == 10,
		Off:       source == 2 || output == 7,
		Alarms:    max(num(upsAlarms), 0),
	}
	if s.OnBattery {
		s.Seconds = max(num(upsSeconds), 0)
	}
	said := func(oids ...string) *int {
		for _, oid := range oids {
			if n := num(oid); n >= 0 {
				return &n
			}
		}
		return nil
	}
	s.Charge, s.Minutes = said(upsCharge, apcCharge), said(upsMinutes)
	return s
}
