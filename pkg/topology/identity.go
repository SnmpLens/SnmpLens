package topology

import (
	"net"
	"strings"

	"SnmpLens/pkg/portmap"
)

// Which device is which: one walked at two addresses is one node, and so is one that is
// walked and heard by its neighbours. What tells them, in the order in which it can be
// relied on:
//
//   - the chassis ID of LLDP, when it is an address. It may be any text as well, the name of
//     the interface it is sent by among them, and two machines that both say "eth0" are two;
//   - the name, which people give, and which a switch out of its box shares with the next
//     one. Two devices that say chassis IDs of their own are two whatever their name, and a
//     name two devices have says neither;
//   - an address the device answers on.

type identities struct {
	byChassis, byName, byAddress map[string]string
	// name is what each is called, and has whether its own agent gives a chassis ID.
	name map[string]string
	has  map[string]bool
	// shared are the names of several devices, by what they say of themselves.
	shared map[string]bool
}

func newIdentities(seen []Sighting) *identities {
	w := &identities{byChassis: map[string]string{}, byName: map[string]string{}, byAddress: map[string]string{},
		name: map[string]string{}, has: map[string]bool{}, shared: map[string]bool{}}
	first := map[string]string{}
	for _, s := range seen {
		name, chassis := normName(s.Name), normChassis(s.Chassis)
		if name == "" || chassis == "" {
			continue
		}
		if was, ok := first[name]; !ok {
			first[name] = chassis
		} else if was != chassis {
			w.shared[name] = true
		}
	}
	return w
}

// chassis is the node a chassis ID is of, given with a name or none.
func (w *identities) chassis(chassis, name string) string {
	c := normChassis(chassis)
	id, ok := w.byChassis[c]
	if c == "" || !ok {
		return ""
	}
	if nm := normName(name); !isAddress(c) && nm != "" && nm != normName(chassis) && w.name[id] != "" && w.name[id] != nm {
		return ""
	}
	return id
}

func (w *identities) named(name string) string {
	if nm := normName(name); nm != "" && !w.shared[nm] {
		return w.byName[nm]
	}
	return ""
}

// walked is the node a device walked is already, or "".
func (w *identities) walked(s Sighting) string {
	if id := w.chassis(s.Chassis, s.Name); id != "" {
		return id
	}
	if id := w.named(s.Name); id != "" {
		return id
	}
	return w.byAddress[s.Address]
}

// says keeps what a device walked says of itself.
func (w *identities) says(id string, s Sighting) {
	if c := normChassis(s.Chassis); c != "" {
		w.byChassis[c], w.has[id] = id, true
	}
	if nm := normName(s.Name); nm != "" {
		w.byName[nm], w.name[id] = id, nm
	}
	for _, a := range append([]string{s.Address}, s.Addresses...) {
		if a != "" {
			w.byAddress[a] = id
		}
	}
}

// settle is called once every device walked has its node: a name that looked like several
// devices' is one's when an address showed they are the same.
func (w *identities) settle(seen []Sighting, walked []string) {
	of := map[string]string{}
	several := map[string]bool{}
	for i, s := range seen {
		nm := normName(s.Name)
		if was, ok := of[nm]; ok && was != walked[i] {
			several[nm] = true
		}
		of[nm] = walked[i]
	}
	for nm := range w.shared {
		if !several[nm] {
			delete(w.shared, nm)
		}
	}
}

// heard is the node a neighbour is, heard by from, or "" when it is none yet.
func (w *identities) heard(from string, nb portmap.Neighbour) string {
	if id := w.chassis(nb.Chassis, nb.Name); id != "" {
		return id
	}
	id := w.named(nb.Name)
	if id == "" {
		return w.byAddress[nb.Address]
	}
	// It is called as a device whose own chassis ID is another. Some machines send one of
	// each of their cards, so that alone says nothing: a device that hears another of its
	// name does, and one whose address is not known as that device's.
	if w.has[id] && isAddress(normChassis(nb.Chassis)) {
		if at := w.byAddress[nb.Address]; at != "" {
			return at
		}
		if id == from || nb.Address != "" {
			return ""
		}
	}
	return id
}

// call is what the node of a neighbour that is nobody's yet is called, or "" when nothing
// is said of it.
func (w *identities) call(nb portmap.Neighbour, taken func(id string) bool) string {
	name := normName(nb.Name)
	keys := []string{normChassis(nb.Chassis), name, nb.Address}
	if w.shared[name] {
		keys = []string{normChassis(nb.Chassis), nb.Address, name}
	}
	id := ""
	for _, k := range keys {
		if k == "" {
			continue
		}
		if id = heardPrefix + k; !taken(id) {
			break
		}
	}
	return id
}

// is keeps what is heard of a neighbour nobody walked. It takes no name from a device that
// has it already.
func (w *identities) is(id string, nb portmap.Neighbour) {
	if c := normChassis(nb.Chassis); c != "" && w.byChassis[c] == "" {
		w.byChassis[c] = id
	}
	if nm := normName(nb.Name); nm != "" {
		if w.byName[nm] == "" {
			w.byName[nm] = id
		}
		if w.name[id] == "" {
			w.name[id] = nm
		}
	}
	if nb.Address != "" && w.byAddress[nb.Address] == "" {
		w.byAddress[nb.Address] = id
	}
}

func normChassis(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// isAddress says that a chassis ID, as normChassis writes it, is a MAC address, an IP
// address or other octets, and not a text somebody chose.
func isAddress(chassis string) bool {
	if net.ParseIP(chassis) != nil {
		return true
	}
	if _, err := net.ParseMAC(chassis); err == nil {
		return true
	}
	parts := strings.Split(chassis, ":")
	for _, p := range parts {
		if len(p) != 2 || strings.Trim(p, "0123456789abcdef") != "" {
			return false
		}
	}
	return len(parts) > 3
}

// normName is a name without its domain, lower-cased: one device answers as
// "core-sw-01" and its neighbours name it "core-sw-01.corp.example".
func normName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if net.ParseIP(s) != nil {
		return s
	}
	if i := strings.IndexByte(s, '.'); i > 0 {
		s = s[:i]
	}
	return s
}
