package topology

import (
	"slices"
	"strings"
	"unicode"
)

// What a person drew of a network that was not there yet, beside what its devices say since it
// is (design/planned-map.md). Nothing is asked of a device here, and nothing is guessed: a cable
// that nobody was in a position to report is not one that is missing.

// Wanted is a network as it was drawn.
type Wanted struct {
	Devices []WantedDevice
	Cables  []WantedCable
}

// WantedDevice is a device of it. Address is the one it is to answer at, "" when none was
// written: it is then known by its name alone.
type WantedDevice struct{ ID, Address, Name, Kind string }

// WantedCable joins two of them, by their IDs. Radio is one that has no ports.
type WantedCable struct {
	ID, A, B, APort, BPort string
	Radio                  bool
}

// How a device that was drawn is found.
const (
	// BuiltThere is one that was read, BuiltHeard one that only a neighbour names,
	// BuiltMissing one that nothing known is, and BuiltUnnamed one with neither an address nor
	// a name to look for.
	BuiltThere   = "there"
	BuiltHeard   = "heard"
	BuiltMissing = "missing"
	BuiltUnnamed = "unnamed"
)

// BuiltDevice is what became of a device that was drawn.
type BuiltDevice struct {
	State string
	// Node is where it is on the network.
	Node string
	// Elsewhere is the address it answers at, when it was found by its name and not at the
	// one that was written. Name and Kind are what it says of itself, when that is not what was drawn.
	Elsewhere, Name, Kind string
}

// How a cable that was drawn is found.
const (
	// CableAsDrawn joins its two devices by the ports that were written, those that were.
	CableAsDrawn = "asDrawn"
	// CableOtherPorts joins them by others.
	CableOtherPorts = "otherPorts"
	// CableElsewhere is one whose port, at one end, leads to another device.
	CableElsewhere = "elsewhere"
	// CableThrough has a device between the two that is not on the drawing.
	CableThrough = "through"
	// CableMissing is one that both devices would name, and neither does.
	CableMissing = "missing"
	// CableUnknown is one nobody can tell of: a device that was not found, or that does not
	// say what it is plugged into.
	CableUnknown = "unknown"
)

// BuiltCable is what became of a cable that was drawn.
type BuiltCable struct {
	State string
	// APort and BPort are the ports it is in, as the devices call them.
	APort, BPort string
	// At is the device, as it was drawn, whose port leads to Leads, by Port: for one that is
	// elsewhere. Leads is the device between the two of one that goes through it.
	At, Port, Leads string
	// Mute are the devices, as they were drawn, for want of which nobody can tell.
	Mute []string
	// Supposed is one that no device reports, and that is worked out from the addresses a
	// switch has learnt.
	Supposed bool
}

// Built is a drawing beside the network: an answer for each of its devices and of its cables,
// in their order.
type Built struct {
	Devices []BuiltDevice
	Cables  []BuiltCable
	// Extra are the links between two of its devices that were not drawn, by their place in
	// the graph.
	Extra []int
}

// Compare puts a drawing beside what is remembered of the network.
func (r *Remembered) Compare(w Wanted) Built {
	b := Built{Devices: make([]BuiltDevice, len(w.Devices)), Cables: make([]BuiltCable, len(w.Cables))}
	at := r.placeDrawn(w.Devices, b.Devices)
	drawn, place := map[string]string{}, map[string]int{} // the device of a node, and where it is in the list
	for i, d := range w.Devices {
		place[d.ID] = i
		if at[i] != "" {
			drawn[at[i]] = d.ID
		}
	}
	// What each device is plugged into, by its node.
	plugged := map[string][]int{}
	for i := range r.Graph.Links {
		if l := &r.Graph.Links[i]; l.Wired() {
			plugged[l.A] = append(plugged[l.A], i)
			if l.B != l.A {
				plugged[l.B] = append(plugged[l.B], i)
			}
		}
	}
	taken := map[int]bool{}
	ends := make([][2]string, len(w.Cables))
	for i, c := range w.Cables {
		for k, id := range [2]string{c.A, c.B} {
			if p, ok := place[id]; ok {
				ends[i][k] = at[p]
			}
		}
	}
	// Those in the ports that were written come first, then those with none written: of two
	// cables between the same devices, neither takes the link of the other.
	for turn := range 3 {
		for i, c := range w.Cables {
			if b.Cables[i].State != "" || ends[i][0] == "" || ends[i][1] == "" || turn == 0 && c.APort+c.BPort == "" {
				continue
			}
			for _, k := range plugged[ends[i][0]] {
				l := &r.Graph.Links[k]
				aPort, far, bPort := l.from(ends[i][0])
				if far != ends[i][1] || taken[k] {
					continue
				}
				right := c.Radio || samePlug(c.APort, aPort) && samePlug(c.BPort, bPort)
				if turn < 2 && !right {
					continue
				}
				taken[k] = true
				b.Cables[i] = BuiltCable{State: CableAsDrawn, APort: aPort, BPort: bPort, Supposed: l.Supposed}
				if !right {
					b.Cables[i].State = CableOtherPorts
				}
				break
			}
		}
	}
	for i, c := range w.Cables {
		if b.Cables[i].State == "" {
			b.Cables[i] = r.unplugged(c, ends[i], plugged, taken, drawn)
		}
	}
	for i := range r.Graph.Links {
		l := &r.Graph.Links[i]
		if l.Wired() && !l.Supposed && !taken[i] && l.A != l.B && drawn[l.A] != "" && drawn[l.B] != "" {
			b.Extra = append(b.Extra, i)
		}
	}
	return b
}

// placeDrawn finds each device on the network: by its address first, whoever has its name, and
// by its name then. Two that were drawn are never one.
func (r *Remembered) placeDrawn(list []WantedDevice, out []BuiltDevice) []string {
	on, named, twice := map[string]string{}, map[string]string{}, map[string]bool{}
	node := map[string]*Node{}
	for i := range r.Graph.Nodes {
		n := &r.Graph.Nodes[i]
		if FarEnd(n.Kind) {
			continue
		}
		node[n.ID] = n
		if nm := normName(n.Name); nm != "" {
			if _, is := named[nm]; is {
				twice[nm] = true
			}
			named[nm] = n.ID
		}
		if n.Address != "" {
			on[n.Address] = n.ID
		}
	}
	for i, id := range r.at {
		for _, a := range r.seen[i].Addresses {
			if _, is := on[a]; !is {
				on[a] = id
			}
		}
	}
	for address, id := range r.Node {
		on[address] = id
	}
	at, used := make([]string, len(list)), map[string]bool{}
	take := func(i int, id string) {
		if n := node[id]; n != nil && !used[id] {
			at[i], used[id] = id, true
			out[i].Node, out[i].State = id, BuiltThere
			if !n.Managed {
				out[i].State = BuiltHeard
			}
		}
	}
	for i, d := range list {
		if d.Address != "" {
			take(i, on[d.Address])
		}
	}
	for i, d := range list {
		name := normName(d.Name)
		if at[i] == "" && name != "" && !twice[name] {
			if take(i, named[name]); at[i] != "" && d.Address != "" {
				out[i].Elsewhere = node[at[i]].Address
			}
		}
		switch n := node[at[i]]; {
		case n != nil:
			if name != "" && normName(n.Name) != "" && normName(n.Name) != name {
				out[i].Name = n.Name
			}
			if otherKind(d.Kind, n.Kind) {
				out[i].Kind = n.Kind
			}
		case d.Address == "" && name == "":
			out[i].State = BuiltUnnamed
		default:
			out[i].State = BuiltMissing
		}
	}
	return at
}

// unplugged says what became of a cable no link is.
func (r *Remembered) unplugged(c WantedCable, ends [2]string, plugged map[string][]int, taken map[int]bool, drawn map[string]string) BuiltCable {
	ids, ports := [2]string{c.A, c.B}, [2]string{c.APort, c.BPort}
	for k, at := range ends {
		if at == "" || ports[k] == "" || c.Radio {
			continue
		}
		for _, i := range plugged[at] {
			port, far, _ := r.Graph.Links[i].from(at)
			if port != "" && !taken[i] && far != ends[1-k] && samePlug(ports[k], port) {
				return BuiltCable{State: CableElsewhere, At: ids[k], Port: port, Leads: far, Supposed: r.Graph.Links[i].Supposed}
			}
		}
	}
	if ends[0] != "" && ends[1] != "" && !c.Radio {
		for _, i := range plugged[ends[0]] {
			_, mid, _ := r.Graph.Links[i].from(ends[0])
			if mid == ends[1] || drawn[mid] != "" {
				continue
			}
			if slices.ContainsFunc(plugged[mid], func(j int) bool {
				_, far, _ := r.Graph.Links[j].from(mid)
				return far == ends[1]
			}) {
				return BuiltCable{State: CableThrough, Leads: mid}
			}
		}
	}
	var mute []string
	for k, at := range ends {
		if at == "" || !r.speaks(at) {
			mute = append(mute, ids[k])
		}
	}
	if len(mute) > 0 {
		return BuiltCable{State: CableUnknown, Mute: mute}
	}
	return BuiltCable{State: CableMissing}
}

// speaks says that a device was read and names what it is plugged into: that it does not name
// another then means something.
func (r *Remembered) speaks(node string) bool {
	for i, id := range r.at {
		if id == node && len(r.seen[i].Neighbours) > 0 {
			return true
		}
	}
	return false
}

// from is a link as one of its ends has it: its port, what is at the other end, and the port there.
func (l *Link) from(node string) (port, far, farPort string) {
	if l.A == node {
		return l.APort, l.B, l.BPort
	}
	return l.BPort, l.A, l.APort
}

// samePlug says that a port that was drawn may be the one a device gives: as samePort does,
// "24" being any port 24, and one of the two not being known saying nothing against it.
func samePlug(drawn, given string) bool {
	drawn, given = strings.TrimSpace(drawn), strings.TrimSpace(given)
	if drawn == "" || given == "" || samePort(drawn, given) {
		return true
	}
	if strings.ContainsFunc(drawn, func(r rune) bool { return !unicode.IsDigit(r) }) {
		return false
	}
	return strings.TrimLeft(given[strings.LastIndexFunc(given, func(r rune) bool { return !unicode.IsDigit(r) })+1:], "0") == strings.TrimLeft(drawn, "0")
}

// otherKind says that a device is not of the kind it was drawn as. What the network is made of
// says of itself that it is a switch or a router much as it likes, and a firewall never does:
// those are not told apart.
func otherKind(drawn, given string) bool {
	carries := func(kind string) bool { return slices.Contains([]string{"switch", "router", "firewall", "ap"}, kind) }
	return drawn != "" && given != "" && drawn != given && !(carries(drawn) && carries(given))
}
