package app

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"SnmpLens/pkg/topology"
)

// CablesKey is the document of what people say of the cables: their type, and what each is
// called in the records of whoever looks after them. It is one of its own, a field a cable:
// an earlier version writes the maps again from what it knows of them.
const CablesKey = cablesKey

// CableNote is what is said of one cable.
type CableNote struct {
	Type string `json:"type,omitempty"`
	ID   string `json:"id,omitempty"`
}

// MaxCables is how many are kept, and maxCableText how long each of the two is, in letters.
const (
	MaxCables    = 20_000
	maxCableText = 80
)

var (
	// ErrTooManyCables is one more than there is room for.
	ErrTooManyCables = errors.New("no more cables can be described")
	// ErrCableNowhere is a cable that has no port to be known by.
	ErrCableNowhere = errors.New("no port of this cable is known")
)

// Tidy is what is said of a cable as it is kept, its type as everybody writes it.
func (n CableNote) Tidy() CableNote {
	n.Type, _ = topology.CableType(cutRunes(PlanText(n.Type), maxCableText))
	n.ID = cutRunes(PlanText(n.ID), maxCableText)
	return n
}

// CableEnd is a port of a device that is asked, by which a cable is known: the same on every
// map, whichever of the two ends says it.
type CableEnd struct{ Address, Port string }

func (e CableEnd) key() string { return e.Address + "|" + topology.PortKey(e.Port) }

// CableNotes are all of them, by the port of one of their ends.
type CableNotes map[string]CableNote

// ReadCableNotes reads the document. What is out of bounds is taken as absent: a backup may
// have been written by anybody.
func ReadCableNotes(raw string) CableNotes {
	var fields map[string]json.RawMessage
	if raw == "" || json.Unmarshal([]byte(raw), &fields) != nil {
		return CableNotes{}
	}
	out := CableNotes{}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		var n CableNote
		address, port, ok := strings.Cut(key, "|")
		if !ok || address == "" || port == "" || len(key) > 512 || json.Unmarshal(fields[key], &n) != nil {
			continue
		}
		if n = n.Tidy(); n != (CableNote{}) && len(out) < MaxCables {
			out[key] = n
		}
	}
	return out
}

// Of is what is said of the cable between these ends.
func (c CableNotes) Of(ends ...CableEnd) CableNote {
	for _, e := range ends {
		if n, ok := c[e.key()]; ok {
			return n
		}
	}
	return CableNote{}
}

// Say keeps what is said of the cable between these ends, or lets go of it when that is
// nothing. It is kept at the first of them alone: were it at both, a cable moved at one end
// would be two.
func (c CableNotes) Say(n CableNote, ends ...CableEnd) error {
	n = n.Tidy()
	held := false
	for _, e := range ends {
		if _, ok := c[e.key()]; ok {
			held = true
		}
	}
	switch {
	case len(ends) == 0:
		return ErrCableNowhere
	case n != (CableNote{}) && !held && len(c) >= MaxCables:
		return ErrTooManyCables
	}
	at := ends[0].key()
	for _, e := range ends {
		if _, ok := c[e.key()]; ok {
			at = e.key() // where it is already
			break
		}
	}
	for _, e := range ends {
		delete(c, e.key())
	}
	if n != (CableNote{}) {
		c[at] = n
	}
	return nil
}

// Readdress has the cables of a device follow it to another address, and says how many did.
func (c CableNotes) Readdress(from, to string) (n int) {
	for _, key := range slices.Collect(maps.Keys(c)) {
		if port, ok := strings.CutPrefix(key, from+"|"); ok && from != to {
			c[to+"|"+port] = c[key]
			delete(c, key)
			n++
		}
	}
	return n
}

// cableOfDevice says whose port a cable is known by.
func cableOfDevice(key string) string {
	address, _, _ := strings.Cut(key, "|")
	return address
}
