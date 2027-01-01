package topology

import (
	"cmp"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"

	"SnmpLens/pkg/portmap"
)

// Where the devices that say nothing are plugged in. A device without LLDP or
// CDP names nobody and is named by nobody, but its switch has learnt its
// hardware address on the port it is on. So has every other switch of the
// network, each on the port that leads there: the one it is plugged into is the
// one with no other switch between the two.

const (
	ifPhysAddress  = "1.3.6.1.2.1.2.2.1.6"
	dot1dBridge    = "1.3.6.1.2.1.17.1.1"
	ifNameColumn   = "1.3.6.1.2.1.31.1.1.1.1"
	ifDescrColumn  = "1.3.6.1.2.1.2.2.1.2"
	ethernetLength = 6
)

// TableRoots are what to walk on each device to suppose links: its own
// hardware addresses and, on a switch, those it has learnt.
var TableRoots = append([]string{ifPhysAddress, dot1dBridge}, portmap.TableRoots...)

// Behind is where a switch has learnt a device.
type Behind struct {
	// Switch is the address the switch is asked at, Port the port of it.
	Switch string `json:"switch"`
	Port   string `json:"port,omitempty"`
	// On is the device's own port, when it can be told.
	On string `json:"on,omitempty"`
	// Others is how many other addresses are learnt on the port: none, and the
	// device is most likely plugged into it.
	Others int `json:"others,omitempty"`
	// Index is the switch's port's ifIndex.
	Index int `json:"index,omitempty"`
}

// Learnt is a device's own hardware addresses, and those it has learnt when it
// is a switch.
type Learnt struct {
	Address string
	// Own is each address and the interface that has it.
	Own map[string]string
	// Ports is what is learnt on each port, by its name.
	Ports map[string][]string
	// Index is the ifIndex of each of them.
	Index map[string]int
	// Members are the interfaces that work as one in a port, by their names.
	Members map[string][]string
	// Stations is how many addresses it has learnt.
	Stations int
}

// Learn reads a walk of TableRoots, byVLAN being a Cisco switch's tables of its
// other VLANs.
func Learn(address string, walk portmap.Walk, byVLAN map[int]portmap.Walk) Learnt {
	l := Learnt{Address: address, Own: map[string]string{}, Ports: map[string][]string{}, Index: map[string]int{}, Members: map[string][]string{}}
	names, descrs := map[string]string{}, map[string]string{}
	for _, p := range walk {
		oid := strings.TrimPrefix(p.Name, ".")
		if i, ok := strings.CutPrefix(oid, ifNameColumn+"."); ok {
			names[i] = str(p.Value)
		} else if i, ok := strings.CutPrefix(oid, ifDescrColumn+"."); ok {
			descrs[i] = str(p.Value)
		}
	}
	for _, p := range walk {
		oid := strings.TrimPrefix(p.Name, ".")
		i, own := strings.CutPrefix(oid, ifPhysAddress+".")
		if !own && oid != dot1dBridge+".0" {
			continue
		}
		b, _ := p.Value.([]byte)
		if len(b) != ethernetLength || b[0]&1 != 0 || !slices.ContainsFunc(b, func(o byte) bool { return o != 0 }) {
			continue
		}
		mac := net.HardwareAddr(b).String()
		// The first interface that has it: the others are made over it, a VLAN
		// or a bridge.
		if l.Own[mac] == "" {
			l.Own[mac] = cmp.Or(names[i], descrs[i])
		}
	}
	for _, p := range portmap.Build(portmap.Input{Switch: walk, ByVLAN: byVLAN}).Ports {
		if len(p.Stations) > 0 {
			l.Index[p.Name] = p.IfIndex
			for _, m := range p.Members {
				i := strconv.Itoa(m)
				l.Members[p.Name] = append(l.Members[p.Name], cmp.Or(names[i], descrs[i]))
			}
		}
		for _, s := range p.Stations {
			if !slices.Contains(l.Ports[p.Name], s.MAC) {
				l.Ports[p.Name] = append(l.Ports[p.Name], s.MAC)
				l.Stations++
			}
		}
	}
	return l
}

// Parts is how many pieces of the map no link joins, of those that have a
// device walked.
func Parts(g Graph) int {
	of := joined(g.Links)
	parts := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Managed {
			parts[of.root(n.ID)] = true
		}
	}
	return len(parts)
}

// Locate finds the port each device is plugged into, as near as the switches
// can tell. list has each device once, and g is the map drawn without this: its
// links say what is at the other end of a port better than the addresses learnt
// on it.
func Locate(list []Learnt, g Graph) map[string]Behind {
	owner := map[string]string{}
	for _, d := range list {
		for mac := range d.Own {
			if o, taken := owner[mac]; taken && o != d.Address {
				owner[mac] = "" // two have it, and it tells neither
			} else {
				owner[mac] = d.Address
			}
		}
	}

	at, names := sides{}, map[[2]string]string{}
	put := func(sw, device, port string) {
		if sw == device || port == "" {
			return
		}
		if at[sw] == nil {
			at[sw] = map[string][]string{}
		}
		key := PortKey(port)
		if !slices.Contains(at[sw][device], key) {
			at[sw][device] = append(at[sw][device], key)
		}
		if names[[2]string{sw, key}] == "" {
			names[[2]string{sw, key}] = port
		}
	}
	type spot struct {
		Behind
		// onwards is a port with a switch or a router at its other end.
		onwards bool
	}
	found := map[string][]spot{}
	learnt := map[string]Learnt{}
	for _, sw := range list {
		learnt[sw.Address] = sw
		for _, port := range slices.Sorted(maps.Keys(sw.Ports)) {
			macs := sw.Ports[port]
			mine := map[string]int{}
			for _, mac := range macs {
				if d := owner[mac]; d != "" && d != sw.Address {
					mine[d]++
				}
			}
			for d, n := range mine {
				put(sw.Address, d, port)
				found[d] = append(found[d], spot{Behind: Behind{Switch: sw.Address, Port: port, Index: sw.Index[port], Others: len(macs) - n}})
			}
		}
	}
	network := map[string]bool{}
	for _, n := range g.Nodes {
		network[n.ID] = n.Kind == "switch" || n.Kind == "router"
	}
	onwards := map[[2]string]bool{}
	for _, l := range g.Links {
		a, b := strings.TrimPrefix(l.A, walkedPrefix), strings.TrimPrefix(l.B, walkedPrefix)
		put(a, b, l.APort)
		put(b, a, l.BPort)
		if network[l.B] {
			onwards[[2]string{a, PortKey(l.APort)}] = true
		}
		if network[l.A] {
			onwards[[2]string{b, PortKey(l.BPort)}] = true
		}
	}

	out := map[string]Behind{}
	for _, d := range list {
		var best *spot
		for i := range found[d.Address] {
			s := &found[d.Address][i]
			key := PortKey(s.Port)
			if at.between(s.Switch, key, d.Address) {
				continue
			}
			s.onwards = onwards[[2]string{s.Switch, key}] || slices.ContainsFunc(learnt[s.Switch].Members[s.Port], func(m string) bool {
				return onwards[[2]string{s.Switch, PortKey(m)}]
			})
			if best == nil || cmp.Or(cmp.Compare(truth(s.onwards), truth(best.onwards)), cmp.Compare(s.Others, best.Others),
				cmp.Compare(s.Switch, best.Switch), cmp.Compare(s.Port, best.Port)) < 0 {
				best = s
			}
		}
		if best == nil {
			continue
		}
		b := best.Behind
		if d.Stations > 0 {
			// A switch has learnt the other one where the cable is.
			if on := at[d.Address][b.Switch]; len(on) == 1 {
				b.On = names[[2]string{d.Address, on[0]}]
			}
		} else {
			for _, mac := range learnt[b.Switch].Ports[b.Port] {
				if name := d.Own[mac]; name != "" && owner[mac] == d.Address && (b.On == "" || name < b.On) {
					b.On = name
				}
			}
		}
		out[d.Address] = b
	}
	return out
}

// sides is the ports each device has each other one on, as portKey writes them.
type sides map[string]map[string][]string

// between says whether another switch is between a port of sw and the device:
// it is on that port too, and has the two on different ports of its own.
func (at sides) between(sw, port, device string) bool {
	for x, on := range at[sw] {
		if x == device || at[x] == nil || !slices.Contains(on, port) {
			continue
		}
		back, there := at[x][sw], at[x][device]
		if len(back) > 0 && len(there) > 0 && !slices.ContainsFunc(there, func(p string) bool { return slices.Contains(back, p) }) {
			return true
		}
	}
	return false
}

func truth(b bool) int {
	if b {
		return 1
	}
	return 0
}

// pieces are the parts of a map its links join: each node's, by way of the
// others.
type pieces map[string]string

func joined(links []Link) pieces {
	p := pieces{}
	for _, l := range links {
		p.join(l.A, l.B)
	}
	return p
}

// root is the node a part is known by. The way to it is made shorter as it is gone
// through: a thousand devices one behind the other were a way of a thousand steps.
func (p pieces) root(id string) string {
	for p[id] != "" {
		if up := p[p[id]]; up != "" {
			p[id] = up
		}
		id = p[id]
	}
	return id
}

func (p pieces) join(a, b string) {
	if a, b = p.root(a), p.root(b); a != b {
		p[a] = b
	}
}

// suppose adds the links the switches' tables tell of, between parts of the
// map that no link joins: where a device is named by a neighbour, that is
// believed instead. nodes is the node each device seen is.
func suppose(g *Graph, seen []Sighting, nodes []string, kinds map[string]string) {
	at := map[string]int{}
	for i, s := range seen {
		at[s.Address] = i
	}
	var told []int
	for i, s := range seen {
		if s.Behind != nil {
			if _, ok := at[s.Behind.Switch]; ok {
				told = append(told, i)
			}
		}
	}
	// The surest first: of a part with several devices, one is enough.
	slices.SortStableFunc(told, func(a, b int) int { return cmp.Compare(seen[a].Behind.Others, seen[b].Behind.Others) })
	parts, heard := joined(g.Links), len(g.Links)
	for _, i := range told {
		b := seen[i].Behind
		sw := at[b.Switch]
		if parts.root(nodes[sw]) == parts.root(nodes[i]) {
			continue
		}
		l := Link{A: nodes[sw], APort: b.Port, AIndex: b.Index, B: nodes[i], BPort: b.On, Supposed: true, Others: b.Others,
			Lost: seen[sw].Silent || seen[i].Silent}
		if n := beyond(g.Links[:heard], nodes[sw], b.Port, kinds); n != "" {
			l.A, l.APort, l.AIndex = n, "", 0
		}
		g.Links = append(g.Links, l)
		parts.join(l.A, l.B)
	}
}

// beyond is what is at the other end of a port and passes on what is behind
// it: a telephone with a computer plugged into it, an access point, a switch
// that was not asked. With two of them on the port, neither can be told.
func beyond(links []Link, node, port string, kinds map[string]string) string {
	found := ""
	for _, l := range links {
		other := ""
		switch {
		case l.A == node && samePort(l.APort, port):
			other = l.B
		case l.B == node && samePort(l.BPort, port):
			other = l.A
		default:
			continue
		}
		switch kinds[other] {
		case "switch", "router", "ap", "phone":
			if found != "" && found != other {
				return ""
			}
			found = other
		}
	}
	return found
}
