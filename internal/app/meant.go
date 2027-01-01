package app

import (
	"cmp"
	"fmt"
	"unicode/utf8"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// meant is a value to write, as its object's MIB has it sent: the six octets of a card's address
// for the seventeen letters that say it, and the type of the object whatever the one given. Every
// road that writes goes through it before anything is sent. An object no loaded MIB describes is
// written by the type it was given, and octets that are known already, those a device was read
// of, as they are.
func (a *App) meant(v snmp.SetVar, as mib.Reading) (snmp.SetVar, error) {
	o, err := a.mibService.Describe(v.Oid)
	known := err == nil && o.WireType != ""
	switch {
	case v.Octets != nil:
		if v.Type = "OctetString"; known {
			v.Type = o.WireType
		}
	case known:
		sent, err := o.Typed(v.Value, as)
		if err != nil {
			return v, err
		}
		v.Value, v.Type, v.Octets = sent.Value, sent.Type, sent.Octets
	}
	if a.team != nil && !utf8.Valid(v.Octets) && !a.team.keeps(team.TakesOctets) {
		return v, team.Earlier
	}
	if err := snmp.CheckSetValue(v); err != nil {
		return v, fmt.Errorf("%s: %w", cmp.Or(o.Name, v.Oid), err)
	}
	return v, nil
}

// allMeant is meant, of a SET of several objects: one that cannot be written keeps them all.
func (a *App) allMeant(vars []snmp.SetVar) ([]snmp.SetVar, error) {
	out := make([]snmp.SetVar, len(vars))
	for i, v := range vars {
		var err error
		if out[i], err = a.meant(v, ""); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// notWritten is the answer for targets that were sent nothing.
func notWritten(targets []string, err error) []*snmp.BulkResult {
	out := make([]*snmp.BulkResult, len(targets))
	for i, t := range targets {
		out[i] = &snmp.BulkResult{Target: t, Error: err.Error()}
	}
	return out
}
