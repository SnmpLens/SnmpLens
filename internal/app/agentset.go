package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/textual"
)

// A value the assistant proposes to write. Its process says whether it could
// be written and what it would replace; the window works the same out again
// for itself, from the proposal alone, shows that and not what the agent says
// of it, and is the one that sends it when the person presses the button.

// ErrWritesOff is a proposal to write while the person allows none.
var ErrWritesOff = errors.New("proposing values to write is switched off in SnmpLens: it is switched on in SnmpLens, Settings > Agent, by the person using it")

// maxSet is how many objects one proposal writes, in one request.
const maxSet = 10

// PlannedSet is one object that would be written.
type PlannedSet struct {
	Name, OID string
	// Value and Type are what is sent, Octets in the place of Value when they are
	// not its letters; Shown is the value as it reads, an enumeration's by its name.
	Value, Type, Shown string
	Octets             string
	// Current is what the device answers now, Absent that it has no such
	// instance yet.
	Current string
	Absent  bool
}

// SetPlan is what a proposal comes to on its device.
type SetPlan struct {
	Target, Label string
	Changes       []PlannedSet
}

// writeTo is the device a proposal is for, when writing to it may be proposed.
func (r *AgentReader) writeTo(name string) (AgentDevice, error) {
	acc, err := r.access()
	if err != nil {
		return AgentDevice{}, err
	}
	if !acc.Writes {
		return AgentDevice{}, ErrWritesOff
	}
	return r.Device(name)
}

// CheckSet is what a proposal comes to, for the agent's process.
func (r *AgentReader) CheckSet(ctx context.Context, p agent.SetProposal) (SetPlan, error) {
	dev, err := r.writeTo(p.Target)
	if err != nil {
		return SetPlan{}, err
	}
	mibs, err := r.MIBs(ctx)
	if err != nil {
		return SetPlan{}, err
	}
	return planSet(mibs, dev, p.Changes, func(oids []string) (*snmp.MultiResult, error) { return r.Get(ctx, dev.Address, oids) })
}

// PlanSet is what a proposal comes to, for the window.
func (l *Lifecycle) PlanSet(p agent.SetProposal) (SetPlan, error) {
	a := l.a
	dev, err := (&AgentReader{a: a}).writeTo(p.Target)
	if err != nil {
		return SetPlan{}, err
	}
	return planSet(a.mibService, dev, p.Changes, func(oids []string) (*snmp.MultiResult, error) {
		id, err := a.open(targetIdentity(a.loadSettings(), dev.Address))
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res := a.snmpClient.GetMany(ctx, []string{dev.Address}, oids, id.Community, id.SnmpVersion, id.Port, id.Timeout, id.Retries, id.v3())
		if len(res) == 0 {
			return nil, fmt.Errorf("%s did not answer", dev.Address)
		}
		return res[0], nil
	})
}

// SendSet writes a plan, in one request the device takes whole or refuses
// whole. What was allowed when it was shown is asked again.
func (l *Lifecycle) SendSet(plan SetPlan) error {
	a := l.a
	dev, err := (&AgentReader{a: a}).writeTo(plan.Target)
	if err != nil {
		return err
	}
	if dev.Address != plan.Target || len(plan.Changes) == 0 {
		return ErrNotGranted
	}
	vars := make([]snmp.SetVar, len(plan.Changes))
	for i, c := range plan.Changes {
		vars[i] = snmp.SetVar{Oid: c.OID, Value: c.Value, Type: c.Type}
		if c.Octets != "" {
			vars[i].Octets = []byte(c.Octets)
		}
	}
	start := time.Now()
	res, err := a.writeRow(dev.Address, vars)
	if err != nil {
		return err
	}
	// Kept in the history as a SET made by hand is, an entry an object.
	version := targetIdentity(a.loadSettings(), dev.Address).SnmpVersion
	for _, c := range plan.Changes {
		a.remember(map[string]any{
			"operation": OpSet, "targets": []string{dev.Address}, "oid": c.OID, "version": version, "value": c.Value, "valueType": c.Type,
			"results": []*snmp.BulkResult{res}, "success": res.Error == "",
		}, start, "")
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}

func planSet(mibs *mib.Service, dev AgentDevice, changes []agent.SetChange, get func([]string) (*snmp.MultiResult, error)) (SetPlan, error) {
	plan := SetPlan{Target: dev.Address, Label: dev.Label}
	switch n := len(changes); {
	case n == 0:
		return plan, errors.New("there is nothing to write: give at least one object and its value")
	case n > maxSet:
		return plan, fmt.Errorf("%d objects: at most %d are written at once", n, maxSet)
	}
	oids := make([]string, len(changes))
	infos := make([]mib.ObjectInfo, len(changes))
	for i, c := range changes {
		o, err := mibs.Describe(c.Object)
		if err != nil {
			return plan, err
		}
		switch {
		case o.Kind == "Scalar" && (o.Instance == "" || o.Instance == "0"):
			o.Instance = "0"
		case o.Kind == "Column" && o.Instance != "":
		case o.Kind == "Column":
			return plan, fmt.Errorf("%s is a table's column: say which row, by its instance (%s.1)", o.Name, o.Name)
		default:
			return plan, fmt.Errorf("the loaded MIBs give no object that can be written at %s, only %s", c.Object, o.Name)
		}
		if !strings.Contains(strings.ToLower(o.Access), "write") {
			return plan, fmt.Errorf("%s cannot be written: its MIB says %s", o.Name, o.Access)
		}
		s := PlannedSet{Name: o.Name + "." + o.Instance, OID: o.Oid + "." + o.Instance, Type: o.WireType, Value: c.Value}
		if s.Value, err = enumNumber(o, c.Value); err != nil {
			return plan, err
		}
		if s.Type == "" {
			return plan, fmt.Errorf("the loaded MIBs do not say what type %s is sent as", o.Name)
		}
		sent, err := o.Typed(s.Value, "")
		if err != nil {
			return plan, err
		}
		if err := snmp.CheckSetValue(snmp.SetVar{Oid: s.OID, Value: sent.Value, Type: sent.Type, Octets: sent.Octets}); err != nil {
			return plan, fmt.Errorf("%s: %w", s.Name, err)
		}
		if s.Value, s.Octets = sent.Value, string(sent.Octets); s.Octets == "" {
			s.Shown = enumShown(o, s.Value)
		} else if said, ok := octetsShown(mibs, o, s.OID, sent.Octets); ok {
			s.Shown = said
		} else {
			s.Shown = textual.Hex(sent.Octets)
		}
		oids[i], infos[i] = s.OID, o
		for _, other := range plan.Changes {
			if other.OID == s.OID {
				return plan, fmt.Errorf("%s is written twice", s.Name)
			}
		}
		plan.Changes = append(plan.Changes, s)
	}
	res, err := get(oids)
	if err != nil {
		return plan, err
	}
	for i := range plan.Changes {
		c, o := &plan.Changes[i], infos[i]
		v, ok := res.Results[c.OID]
		if !ok {
			return plan, fmt.Errorf("%s could not be read first: %s", c.Name, cmpError(res.Errors[c.OID]))
		}
		switch v.Type {
		case "NoSuchObject", "NoSuchInstance", "EndOfMibView":
			c.Absent = true
			continue
		}
		c.Current = enumShown(o, fmt.Sprint(v.Value))
		b, octets := v.Octets()
		if !octets {
			continue
		}
		if s, ok := octetsShown(mibs, o, c.OID, b); ok {
			c.Current = s
		}
		if ports, ok := mib.ParsePorts(changes[i].Value); ok && o.Writing.Ports {
			// As long as what is there: a device may refuse a set that is shorter than its own.
			c.Octets = string(mib.PortOctets(ports, len(b)))
		}
	}
	return plan, nil
}

// octetsShown writes octets as their MIB says to, and a set of ports by their numbers, which say
// more than its octets.
func octetsShown(mibs *mib.Service, o mib.ObjectInfo, oid string, b []byte) (string, bool) {
	if o.Writing.Ports {
		return "ports " + cmp.Or(mib.PortsText(mib.PortsIn(b)), "none"), true
	}
	return mibs.ResolveOid(oid).Octets(b, "none")
}

func cmpError(s string) string {
	if s == "" {
		return "the device did not answer"
	}
	return s
}

// enumNumber is an enumeration's value by its number, given either by it or
// by its name; any other object's value as it is, that of a BITS included, whose
// names are places.
func enumNumber(o mib.ObjectInfo, value string) (string, error) {
	if len(o.EnumValues) == 0 || o.Writing.Bits {
		return value, nil
	}
	value = strings.TrimSpace(value)
	name, _, _ := strings.Cut(value, "(")
	if n, ok := o.EnumValues[name]; ok {
		return strconv.FormatInt(n, 10), nil
	}
	if n, err := strconv.ParseInt(value, 10, 64); err == nil {
		for _, v := range o.EnumValues {
			if v == n {
				return value, nil
			}
		}
	}
	return "", fmt.Errorf("%q is not a value of %s: mib_describe gives them", value, o.Name)
}

func enumShown(o mib.ObjectInfo, value string) string {
	if ticks, err := strconv.ParseUint(value, 10, 32); err == nil && o.WireType == "TimeTicks" {
		return textual.SpanText(uint32(ticks)) + " (" + value + ")"
	}
	for name, v := range o.EnumValues {
		if strconv.FormatInt(v, 10) == value {
			return name + "(" + value + ")"
		}
	}
	switch said := o.Writing.Figure(value); {
	case said == "":
		return value
	case o.Writing.Measure().Power != 0:
		return said + " (" + value + ")"
	default:
		return said
	}
}
