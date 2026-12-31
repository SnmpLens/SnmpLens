package devicesheet

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/topology"

	"github.com/gosnmp/gosnmp"
)

const (
	sysServices  = "1.3.6.1.2.1.1.7.0"
	ipForwarding = "1.3.6.1.2.1.4.1.0"
	printerOf    = "1.3.6.1.2.1.43.5.1.1.1.1"
	upsOf        = "1.3.6.1.2.1.33.1.1.1.0"
)

// Who is what a device is in the line of a list: less than its Facts, for a question every
// agent answers and one or two short ones.
type Who struct {
	Name, Location, Description string
	ObjectID, Vendor, Model     string
	// Kind is one of topology's, "" when nothing says it.
	Kind string
	// Up is how long it has been up, zero when it does not say.
	Up time.Duration
}

// AsksWho is the first question, which every agent has an answer to: the time it takes is
// the device's.
func AsksWho() []string {
	return []string{sysDescr, sysObjectID, sysUpTime, sysName, sysLocation, sysServices}
}

// AsksWhoMore is what is asked then, first being what it answered: whether it is one of the
// devices no sysServices tells apart, and its model where its make has it, no other make's.
// An SNMPv1 agent refuses what it has not one object at a time.
func AsksWhoMore(first Answer) Question {
	q := Question{
		Objects: []string{hostUptime, bridgePorts, ipForwarding, printerOf, upsOf},
		// The chassis is among the first of a stack's.
		Tables: []Table{{columns(entity, 2, 5, 12, 13), 8}},
	}
	of := enterpriseOf(strings.TrimPrefix(textOf(first.Objects[sysObjectID]), "."))
	for _, m := range makers {
		if by := enterpriseOf(m.model); m.model != "" && (by == "" || by == of || of == netSnmp) {
			q.Objects = append(q.Objects, m.model)
		}
	}
	return q
}

const (
	enterprises = "1.3.6.1.4.1."
	// netSnmp is whose agent many makers put in what they make, which then says so and
	// not whose it is.
	netSnmp = "8072"
)

// enterpriseOf is the number of the make an OID is under, "" under none.
func enterpriseOf(oid string) string {
	rest, ok := strings.CutPrefix(oid, enterprises)
	if !ok {
		return ""
	}
	n, _, _ := strings.Cut(rest, ".")
	return n
}

// ReadWho reads the answers to both questions, put together.
func ReadWho(a Answer) Who {
	text := func(oid string) string { return textOf(a.Objects[oid]) }
	num := func(oid string) (int, bool) {
		v, ok := numberOf(a.Objects[oid])
		return int(v), ok
	}
	w := Who{Name: text(sysName), Location: text(sysLocation), Description: text(sysDescr), ObjectID: text(sysObjectID)}
	w.Vendor = enterprise.Vendor(w.ObjectID)
	for _, oid := range []string{hostUptime, sysUpTime} {
		if v, ok := numberOf(a.Objects[oid]); ok && v > 0 && w.Up == 0 {
			w.Up = ticks(v)
		}
	}
	for _, m := range makers {
		if m.model != "" && w.Model == "" {
			if w.Model = text(m.model); w.Model != "" && enterpriseOf(strings.TrimPrefix(w.ObjectID, ".")) == netSnmp {
				w.Vendor = cmp.Or(enterprise.Vendor(m.model), w.Vendor)
			}
		}
	}
	for _, r := range a.table(0) {
		if class, _ := r.num(entity + "5"); class != 3 { // chassis
			continue
		}
		w.Model = cmp.Or(w.Model, r.text(entity+"13"), r.text(entity+"2"))
		w.Vendor = cmp.Or(w.Vendor, r.text(entity+"12"))
	}
	services, _ := num(sysServices)
	bridged, _ := num(bridgePorts)
	forwards, says := num(ipForwarding)
	_, printer := a.Objects[printerOf]
	w.Kind = topology.IsA(services, bridged, says && forwards == 2)
	switch {
	case w.Kind == "router":
	case printer:
		w.Kind = "printer"
	case text(upsOf) != "":
		w.Kind = "ups"
	}
	return w
}

// Add puts what was answered to another question with a.
func (a Answer) Add(o Answer) Answer {
	out := Answer{At: a.At, Objects: map[string]gosnmp.SnmpPDU{}, Tables: slices.Concat(a.Tables, o.Tables), More: a.More || o.More}
	for _, of := range []Answer{a, o} {
		for oid, p := range of.Objects {
			out.Objects[oid] = p
		}
	}
	return out
}
