package layers

import (
	"cmp"
	"net"
	"net/netip"
	"slices"
	"strconv"

	"SnmpLens/pkg/portmap"
)

// The machines plugged into a network, those that answer nothing included: a
// switch has learnt the hardware address of each on the port it is on, and a
// router knows the IP address of those it sends something to.

const (
	ifPhysAddress = "1.3.6.1.2.1.2.2.1.6"
	dot1dBridge   = "1.3.6.1.2.1.17.1.1"
	arpMedia      = "1.3.6.1.2.1.4.22.1.2"
	arpPhysical   = "1.3.6.1.2.1.4.35.1.4"
)

// PluggedRoots are what to walk for a device's own addresses and, on a switch,
// for those it has learnt; ARPRoots what to walk, MaxHeld rows of each, for the
// IP addresses it knows.
var (
	PluggedRoots = append([]string{ifPhysAddress, dot1dBridge}, portmap.TableRoots...)
	ARPRoots     = []string{arpMedia, arpPhysical}
)

const (
	// MaxHeld is how many addresses are read from an ARP cache.
	MaxHeld = 8000
	// maxLearnt is how many are kept of a port: one that has more leads to the
	// rest of the network, and only how many is kept.
	maxLearnt = 512
)

// Machines is what a device knows of the machines around it.
type Machines struct {
	// Own are its own hardware addresses.
	Own []string `json:"own,omitempty"`
	// Ports are those of a switch that has learnt something on them.
	Ports []MachinePort `json:"ports,omitempty"`
	// Held is the hardware address its ARP cache has for each IP address.
	Held map[netip.Addr]string `json:"held,omitempty"`
}

// MachinePort is a port of a switch, and what it has learnt there.
type MachinePort struct {
	Index int    `json:"index,omitempty"`
	Name  string `json:"name,omitempty"`
	// Members are the interfaces that work as one in it, and As their names.
	Members []int    `json:"members,omitempty"`
	As      []string `json:"as,omitempty"`
	// Learnt are the addresses, Count how many when they are not kept.
	Learnt []Station `json:"learnt,omitempty"`
	Count  int       `json:"count,omitempty"`
}

// Station is a hardware address, and the VLAN it was learnt in.
type Station struct {
	MAC  string `json:"mac"`
	VLAN int    `json:"vlan,omitempty"`
}

// Many is how many machines are on a port.
func (p *MachinePort) Many() int { return max(p.Count, len(p.Learnt)) }

// ReadMachines reads what was walked of a device, byVLAN being the tables a Cisco
// switch keeps for each of its other VLANs.
func ReadMachines(w portmap.Walk, byVLAN map[int]portmap.Walk) *Machines {
	out := &Machines{}
	names, descrs := map[int]string{}, map[int]string{}
	numbered(w, ifName, func(i int, v any) { names[i] = text(v) })
	numbered(w, ifDescr, func(i int, v any) { descrs[i] = text(v) })
	own := func(v any) {
		if mac := hardware(v); mac != "" && !slices.Contains(out.Own, mac) {
			out.Own = append(out.Own, mac)
		}
	}
	numbered(w, ifPhysAddress, func(_ int, v any) { own(v) })
	column(w, dot1dBridge, func(_ string, v any) { own(v) })

	for _, p := range portmap.Build(portmap.Input{Switch: w, ByVLAN: byVLAN}).Ports {
		q := MachinePort{Index: p.IfIndex, Name: p.Name, Members: p.Members}
		for _, i := range p.Members {
			q.As = append(q.As, cmp.Or(names[i], descrs[i], strconv.Itoa(i)))
		}
		once := map[string]bool{} // it may be learnt in several VLANs
		for _, s := range p.Stations {
			if !once[s.MAC] && !slices.Contains(out.Own, s.MAC) {
				once[s.MAC] = true
				q.Learnt = append(q.Learnt, Station{MAC: s.MAC, VLAN: s.VLAN})
			}
		}
		if len(q.Learnt) > maxLearnt {
			q.Count, q.Learnt = len(q.Learnt), nil
		}
		if q.Many() > 0 {
			out.Ports = append(out.Ports, q)
		}
	}
	held := func(a netip.Addr, v any) {
		mac := hardware(v)
		if !a.IsValid() || mac == "" || a.IsLoopback() || a.IsMulticast() || a.IsLinkLocalUnicast() || a.IsUnspecified() {
			return
		}
		if out.Held == nil {
			out.Held = map[netip.Addr]string{}
		}
		out.Held[a] = mac
	}
	column(w, arpMedia, func(instance string, v any) { // ifIndex.a.b.c.d
		_, rest := arcs(instance, 1)
		held(addressOf(rest), v)
	})
	column(w, arpPhysical, func(instance string, v any) { // ifIndex.type.length.address
		_, rest := arcs(instance, 1)
		held(typedAddress(rest), v)
	})
	return out
}

// hardware is an address a card may have, "" for what is none: a group's, zeros,
// or one of another length.
func hardware(v any) string {
	b, _ := v.([]byte)
	if len(b) != 6 || b[0]&1 != 0 || !slices.ContainsFunc(b, func(o byte) bool { return o != 0 }) {
		return ""
	}
	return net.HardwareAddr(b).String()
}
