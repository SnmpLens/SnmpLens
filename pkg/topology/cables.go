package topology

import (
	"cmp"
	"strings"

	"SnmpLens/pkg/layers"
)

// Cable is what a link is, from what the ports at its ends say of themselves.
type Cable struct {
	// AtA and AtB are the ports, nil for an end that does not say.
	AtA, AtB *layers.Port
	// Mbps is the slower of the two, 0 when neither says. Medium is "" when
	// neither does, or when they are not the same: something is between them.
	Mbps   int
	Medium layers.Medium
	// Bundle is the aggregate it is one of the links of, nil when it is of none.
	Bundle *Bundle
	Faults Faults
}

// Bundle is several links that work as one.
type Bundle struct {
	// Name is what the devices at A and at B call it, "" for one that does not
	// have it so.
	AtA, AtB string
	// Ports is how many each has in it, and Up how many of those work.
	Ports, Up int
	// Mbps is what those that work carry together.
	Mbps int
	// OneSided says that the other end works them one by one.
	OneSided bool
}

// Faults are what is not as it should be on a cable, together.
type Faults int

const (
	// DuplexDiffers is one end that is half duplex and the other full: it works,
	// and loses frames as soon as it carries anything.
	DuplexDiffers Faults = 1 << iota
	// HalfDuplex is both ends, or the one that says.
	HalfDuplex
	// SpeedsDiffer cannot be of a cable alone: something is between the two.
	SpeedsDiffer
	// Slow is a link of 100 Mbit/s or less between two gigabit ports: most often
	// a pair of wires that is broken.
	Slow
	// BundleShort is an aggregate that has lost a port, and BundleOneSided one
	// the other end does not know of.
	BundleShort
	BundleOneSided
)

// Bad says that it loses packets or capacity, or will.
func (f Faults) Bad() bool { return f&^SpeedsDiffer != 0 }

// AddCables says what the links of a map are. said is what each node says of its
// ports.
func AddCables(g *Graph, said map[string]*layers.Ports) {
	at := map[string]portsAt{}
	for id, p := range said {
		at[id] = indexed(p)
	}
	for i := range g.Links {
		l := &g.Links[i]
		if !l.Wired() {
			continue
		}
		a, b := at[l.A].port(l.AIndex, l.APort), at[l.B].port(l.BIndex, l.BPort)
		if a == nil && b == nil {
			continue
		}
		c := &Cable{AtA: a, AtB: b}
		l.Cable = c
		one, two := cmp.Or(a, b), cmp.Or(b, a)
		if one.Medium == two.Medium || two.Medium == "" {
			c.Medium = one.Medium
		} else if one.Medium == "" {
			c.Medium = two.Medium
		}
		switch {
		case one.Mbps == 0 || two.Mbps == 0:
			c.Mbps = max(one.Mbps, two.Mbps)
		default:
			c.Mbps = min(one.Mbps, two.Mbps)
		}
		if l.Lost || one.Down || two.Down {
			continue
		}
		if one.Mbps != two.Mbps && one.Mbps > 0 && two.Mbps > 0 {
			c.Faults |= SpeedsDiffer
		}
		switch {
		case one.Duplex == "" && two.Duplex == "":
		case one.Duplex != two.Duplex && one.Duplex != "" && two.Duplex != "":
			c.Faults |= DuplexDiffers
		case cmp.Or(one.Duplex, two.Duplex) == layers.Half:
			c.Faults |= HalfDuplex
		}
		if c.Mbps > 0 && c.Mbps <= 100 && a != nil && b != nil && couldDo(a.Name) >= 1000 && couldDo(b.Name) >= 1000 {
			c.Faults |= Slow
		}
		c.Bundle = bundleOf(a, b, at[l.A], at[l.B])
		if n := c.Bundle; n != nil {
			if n.Up < n.Ports {
				c.Faults |= BundleShort
			}
			if n.OneSided {
				c.Faults |= BundleOneSided
			}
		}
	}
}

// bundleOf is the aggregate two ports are of, by the end that says it: a device
// that lists the ports of its aggregates without their state has them all up.
func bundleOf(a, b *layers.Port, atA, atB portsAt) *Bundle {
	n := &Bundle{}
	for _, end := range []struct {
		p    *layers.Port
		at   portsAt
		name *string
	}{{a, atA, &n.AtA}, {b, atB, &n.AtB}} {
		if end.p == nil || end.p.Into == 0 {
			continue
		}
		*end.name = cmp.Or(end.p.IntoAs, "?")
		ports, up, mbps := 0, 0, 0
		for _, m := range end.at.into[end.p.Into] {
			if ports++; !m.Down {
				up, mbps = up+1, mbps+m.Mbps
			}
		}
		if n.Ports == 0 || up < n.Up {
			n.Ports, n.Up, n.Mbps = ports, up, mbps
		}
	}
	if n.Ports == 0 {
		return nil
	}
	n.OneSided = n.Ports > 1 && a != nil && b != nil && (a.Into == 0 || b.Into == 0) && atA.aggregates == atB.aggregates
	return n
}

// endsAt are the ports of a device as a layer reads them, by what a link names
// them by.
type endsAt[P any] struct {
	index map[int]*P
	name  map[string]*P
}

func endsOf[P any](ports []P, called func(*P) (index int, name string)) *endsAt[P] {
	at := &endsAt[P]{index: map[int]*P{}, name: map[string]*P{}}
	for i := range ports {
		index, name := called(&ports[i])
		at.index[index], at.name[portKey(name)] = &ports[i], &ports[i]
	}
	return at
}

func (at *endsAt[P]) port(index int, name string) *P {
	if at == nil {
		return nil
	}
	if p := at.index[index]; p != nil && index > 0 {
		return p
	}
	if name == "" {
		return nil
	}
	return at.name[portKey(name)]
}

// portsAt are those of the cabling, with the aggregates they make.
type portsAt struct {
	*endsAt[layers.Port]
	into map[int][]*layers.Port
	// aggregates says that the device has some: one that lists none may have no
	// table that says so.
	aggregates bool
}

func indexed(p *layers.Ports) portsAt {
	at := portsAt{endsAt: endsOf(p.Ports, func(x *layers.Port) (int, string) { return x.Index, x.Name }), into: map[int][]*layers.Port{}}
	for i := range p.Ports {
		if x := &p.Ports[i]; x.Into != 0 {
			at.into[x.Into], at.aggregates = append(at.into[x.Into], x), true
		}
	}
	return at
}

// couldDo is the speed a port has in its name, 0 for one whose name says none.
func couldDo(name string) int {
	name = strings.ToLower(name)
	for _, s := range []struct {
		prefix string
		mbps   int
	}{{"fa", 100}, {"gi", 1000}, {"ge-", 1000}, {"te", 10_000}, {"xe-", 10_000}, {"twe", 25_000}, {"tw", 2500}, {"fi", 5000}, {"fo", 40_000}, {"hu", 100_000}} {
		if strings.HasPrefix(name, s.prefix) {
			return s.mbps
		}
	}
	return 0
}
