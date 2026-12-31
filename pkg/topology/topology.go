// Package topology draws the network from what its devices say of their
// neighbours: each device walked is a node, each LLDP or CDP neighbour it names is
// a node too, and each neighbour is a link from the port it was heard on to the
// port it named.
//
// Pure, like pkg/portmap, whose neighbour reader it uses: what to walk is Roots,
// and Build reads what was walked. internal/app does the walking, and follows the
// neighbours' management addresses when asked to.
//
// Two problems decide the shape, and both come from each end of a link describing
// it on its own.
//
// The same device must be one node. A neighbour is matched to a device walked by
// its chassis ID first (LLDP's own, lldpLocChassisId), then by its name with the
// domain left off, then by an address the device answers on: the three a
// neighbour entry may carry, in the order they are reliable.
//
// The same link must be one line. A device says its own port as ifName gives it
// ("Gi1/0/1") and its neighbour often says that port's long form
// ("GigabitEthernet1/0/1"); two links between the same two nodes whose ports read
// the same once shortened are one, seen from both ends.
package topology

import (
	"net"
	"net/netip"
	"sort"
	"strings"
	"unicode"

	"SnmpLens/pkg/enterprise"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/portmap"
)

const (
	sysDescr       = "1.3.6.1.2.1.1.1"
	sysObjectID    = "1.3.6.1.2.1.1.2"
	sysName        = "1.3.6.1.2.1.1.5"
	sysLocation    = "1.3.6.1.2.1.1.6"
	sysServices    = "1.3.6.1.2.1.1.7"
	ipForwarding   = "1.3.6.1.2.1.4.1"
	ipAdEntAddr    = "1.3.6.1.2.1.4.20.1.1"
	ipAdEntNetMask = "1.3.6.1.2.1.4.20.1.3"
	// ipAddressPrefix is in the table that replaced the one above, the only one
	// some agents answer, and for IPv6 the only one there is.
	ipAddressPrefix = "1.3.6.1.2.1.4.34.1.5"
	lldpLocChassis  = "1.0.8802.1.1.2.1.3.1" // subtype .1, then the ID .2
	lldpLocCapsOn   = "1.0.8802.1.1.2.1.3.6"
	// What a printer alone and a UPS alone have, one row each: how many times it
	// was configured, and who made it. LLDP has no word for either.
	prtConfigChanges = "1.3.6.1.2.1.43.5.1.1.1"
	upsManufacturer  = "1.3.6.1.2.1.33.1.1.1"
)

// Roots are what to walk on each device: who it is, and whom it hears.
var Roots = []string{
	sysDescr, sysObjectID, sysName, sysLocation, sysServices, prtConfigChanges, upsManufacturer, ipForwarding, ipAdEntAddr, ipAdEntNetMask, ipAddressPrefix,
	"1.0.8802.1.1.2.1.3.1", "1.0.8802.1.1.2.1.3.2", lldpLocCapsOn,
	"1.3.6.1.2.1.31.1.1.1.1", "1.3.6.1.2.1.2.2.1.2", "1.3.6.1.2.1.17.1.4.1.2",
	"1.0.8802.1.1.2.1.3.7.1", "1.0.8802.1.1.2.1.4.1.1", "1.0.8802.1.1.2.1.4.2.1",
	"1.3.6.1.4.1.9.9.23.1.2.1.1",
}

// Device is one device walked, and the address it was walked at.
type Device struct {
	Address string
	Walk    portmap.Walk
}

// Node is a device on the map.
type Node struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Address  string `json:"address,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Descr    string `json:"descr,omitempty"`
	ObjectID string `json:"objectId,omitempty"`
	// Vendor is the organisation the ObjectID's enterprise number is IANA's
	// for (pkg/enterprise).
	Vendor string `json:"vendor,omitempty"`
	// Managed is a device SnmpLens walked; the others are only named by one.
	Managed bool `json:"managed"`
	// Silent is a device that no longer answers, drawn as it was last seen.
	Silent bool `json:"silent,omitempty"`
	// Location is what the device says of where it is.
	Location string `json:"-"`
	// Many is how many a node drawn for several stands for: tunnels.go.
	Many int `json:"-"`
}

// Link is a cable, as the devices at its ends describe it.
type Link struct {
	A        string `json:"a"`
	APort    string `json:"aPort,omitempty"`
	B        string `json:"b"`
	BPort    string `json:"bPort,omitempty"`
	Protocol string `json:"protocol"`
	// Both is a link both ends reported.
	Both bool `json:"both"`
	// Lost is a link that only devices no longer answering reported.
	Lost bool `json:"lost,omitempty"`
	// Supposed is a link nobody reported: A has learnt B's address on APort, or
	// B is behind A on the port of a switch that has, with Others beside it.
	Supposed bool `json:"supposed,omitempty"`
	Others   int  `json:"others,omitempty"`
	// AIndex and BIndex are the ports' ifIndexes, 0 when the device at that end
	// has not said.
	AIndex int `json:"-"`
	BIndex int `json:"-"`
	// Tunnel is what the two devices say of the tunnels between them, for a
	// link that is no cable, and Over says that cables join them too: the
	// tunnel then goes through what is drawn already, and is no other way.
	Tunnel *Tunnel `json:"-"`
	Over   bool    `json:"-"`
	// Cable is what the ports at its ends are, VLANs what they let through and
	// Branch what they are of the spanning tree, when they were asked.
	Cable  *Cable  `json:"-"`
	VLANs  *VLANs  `json:"-"`
	Branch *Branch `json:"-"`
	// Session is that of a link that is a protocol two routers speak.
	Session *Session `json:"-"`
	// Key is what a cable a person drew is known by: its ports are written later,
	// and two devices may have several with none.
	Key string `json:"-"`
}

// Wired says that a link is a cable, or a radio: what is drawn over those is
// something that goes through them.
func (l *Link) Wired() bool { return l.Tunnel == nil && l.Session == nil }

// Graph is the map.
type Graph struct {
	Nodes    []Node   `json:"nodes"`
	Links    []Link   `json:"links"`
	Warnings []string `json:"warnings"`
}

// Sighting is what a device walked said of itself and of its neighbours: all
// that is kept of a walk, so that a device that has stopped answering is still
// drawn, with the links it had.
type Sighting struct {
	Address string `json:"address"`
	// Name is empty when the device gives none, or was never seen.
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Descr    string `json:"descr,omitempty"`
	ObjectID string `json:"objectId,omitempty"`
	// Location is where it says it is.
	Location string `json:"location,omitempty"`
	Chassis  string `json:"chassis,omitempty"`
	// Addresses are those the device answers on, Address not among them.
	Addresses []string `json:"addresses,omitempty"`
	// Networks are its addresses with the length of their network's prefix,
	// "10.0.0.1/24", of those whose mask it gives.
	Networks []string `json:"networks,omitempty"`
	// Routes says that it forwards what is not for it.
	Routes bool `json:"routes,omitempty"`
	// IP is what Address resolved to, when it is a name.
	IP         string  `json:"ip,omitempty"`
	Neighbours []Heard `json:"neighbours,omitempty"`
	// Behind is where a switch has learnt it, and Stations how many addresses
	// it has learnt itself: when the switches' tables were read.
	Behind   *Behind `json:"behind,omitempty"`
	Stations int     `json:"stations,omitempty"`
	// Silent is a device that did not answer the last time it was asked: of
	// this moment, and not kept.
	Silent bool `json:"-"`
}

// HeardAs is what the device's node was called while it was only heard of.
func (s Sighting) HeardAs() []string {
	var out []string
	for _, key := range []string{normChassis(s.Chassis), normName(s.Name), s.Address} {
		if key != "" {
			out = append(out, heardPrefix+key)
		}
	}
	return out
}

// WalkedAs is what the node of a device walked at an address is called.
func WalkedAs(address string) string { return walkedPrefix + address }

// How a node is called: by the address it was walked at, or by what its
// neighbour says of it.
const (
	walkedPrefix = "d:"
	heardPrefix  = "n:"
)

// Heard is a neighbour, and the port it was heard on.
type Heard struct {
	On string `json:"on,omitempty"`
	// Index is its ifIndex.
	Index int `json:"index,omitempty"`
	portmap.Neighbour
}

// See reads a walk.
func See(d Device) Sighting {
	s := Sighting{Address: d.Address}
	var chassisSubtype int
	var chassisRaw any
	var services int
	var caps []byte
	var masks addressMasks
	hostOnly, is := false, ""
	for _, p := range d.Walk {
		name := strings.TrimPrefix(p.Name, ".")
		switch {
		case name == sysName+".0":
			s.Name = str(p.Value)
		case name == sysDescr+".0":
			s.Descr = firstLine(str(p.Value))
		case name == sysObjectID+".0":
			s.ObjectID, _ = p.Value.(string)
		case name == sysLocation+".0":
			s.Location = oneLine(str(p.Value), 255)
		case name == sysServices+".0":
			services = num(p.Value)
		case strings.HasPrefix(name, prtConfigChanges+"."):
			is = "printer"
		case strings.HasPrefix(name, upsManufacturer+"."):
			is = "ups"
		case name == lldpLocChassis+".0":
			chassisSubtype = num(p.Value)
		case name == "1.0.8802.1.1.2.1.3.2.0":
			chassisRaw = p.Value
		case name == lldpLocCapsOn+".0":
			caps, _ = p.Value.([]byte)
		case name == ipForwarding+".0":
			s.Routes, hostOnly = num(p.Value) == 1, num(p.Value) == 2
		case strings.HasPrefix(name, ipAdEntAddr+"."):
			masks.add(str(p.Value), -1)
		case strings.HasPrefix(name, ipAdEntNetMask+"."):
			masks.add(name[len(ipAdEntNetMask)+1:], netaddr.MaskBits(str(p.Value)))
		case strings.HasPrefix(name, ipAddressPrefix+"."):
			masks.addRow(name[len(ipAddressPrefix)+1:], str(p.Value))
		}
	}
	for _, a := range masks {
		if ip := a.addr.String(); ip != d.Address {
			s.Addresses = append(s.Addresses, ip)
		}
		if a.bits > 0 {
			s.Networks = append(s.Networks, netip.PrefixFrom(a.addr, a.bits).String())
		}
	}
	if chassisRaw != nil {
		s.Chassis = chassisString(chassisSubtype, chassisRaw)
	}
	if s.Kind = kindOf(caps, layersOf(services, hostOnly)); is != "" && s.Kind != "router" {
		s.Kind = is
	}
	for _, nb := range portmap.Neighbours(d.Walk) {
		s.Neighbours = append(s.Neighbours, Heard{On: nb.Port, Index: nb.IfIndex, Neighbour: nb.Neighbour})
	}
	return s
}

// oneLine is a text without its line breaks, of so many characters at most.
func oneLine(s string, most int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > most {
		s = string(r[:most])
	}
	return s
}

func (s Sighting) node() Node {
	n := Node{ID: walkedPrefix + s.Address, Name: s.Name, Address: s.Address, Kind: s.Kind, Descr: s.Descr, ObjectID: s.ObjectID, Location: s.Location,
		Vendor: enterprise.Vendor(s.ObjectID), Managed: true, Silent: s.Silent}
	if n.Name == "" {
		n.Name = s.Address
	}
	return n
}

// Build draws the map of the devices walked.
func Build(devices []Device) Graph {
	seen := make([]Sighting, len(devices))
	for i, d := range devices {
		seen[i] = See(d)
	}
	g, _ := Draw(seen)
	return g
}

// Draw draws the map of what was seen, a device that no longer answers as it
// was last seen, and gives the node each sighting is: a device seen at two
// addresses is one.
func Draw(seen []Sighting) (Graph, []string) {
	g := Graph{Nodes: []Node{}, Links: []Link{}, Warnings: []string{}}
	nodes := map[string]*Node{}
	var order []string
	byChassis, byName, byAddress := map[string]string{}, map[string]string{}, map[string]string{}

	add := func(n Node) string {
		if _, ok := nodes[n.ID]; !ok {
			order = append(order, n.ID)
		}
		nn := n
		nodes[n.ID] = &nn
		return n.ID
	}
	index := func(id, chassis, name string, addresses ...string) {
		if c := normChassis(chassis); c != "" {
			byChassis[c] = id
		}
		if nm := normName(name); nm != "" {
			byName[nm] = id
		}
		for _, a := range addresses {
			if a != "" {
				byAddress[a] = id
			}
		}
	}
	find := func(chassis, name, address string) string {
		if id, ok := byChassis[normChassis(chassis)]; ok && normChassis(chassis) != "" {
			return id
		}
		if id, ok := byName[normName(name)]; ok && normName(name) != "" {
			return id
		}
		if id, ok := byAddress[address]; ok && address != "" {
			return id
		}
		return ""
	}

	// The devices walked first, so a neighbour that IS one of them finds it.
	walked := make([]string, len(seen))
	for i, s := range seen {
		id := find(s.Chassis, s.Name, s.Address)
		if id == "" {
			id = add(s.node())
		} else if n := nodes[id]; n.Silent && !s.Silent {
			// The same device at two addresses, one of which still answers.
			n.Silent = false
		}
		walked[i] = id
		index(id, s.Chassis, s.Name, append([]string{s.Address}, s.Addresses...)...)
	}

	for i, s := range seen {
		from := walked[i]
		for _, nb := range s.Neighbours {
			to := find(nb.Chassis, nb.Name, nb.Address)
			if to == "" {
				key := normChassis(nb.Chassis)
				if key == "" {
					key = normName(nb.Name)
				}
				if key == "" {
					key = nb.Address
				}
				if key == "" {
					continue
				}
				name := nb.Name
				if name == "" {
					name = nb.Chassis
				}
				to = add(Node{ID: heardPrefix + key, Name: name, Address: nb.Address, Kind: nb.Kind, Descr: firstLine(nb.Descr)})
				index(to, nb.Chassis, nb.Name, nb.Address)
			} else if n := nodes[to]; !n.Managed {
				// Heard again: fill in what the first sighting lacked.
				if n.Address == "" {
					n.Address = nb.Address
				}
				if n.Kind == "" {
					n.Kind = nb.Kind
				}
				if n.Descr == "" {
					n.Descr = firstLine(nb.Descr)
				}
			}
			if to == from {
				continue // a device hearing itself, through a loop or a stack
			}
			g.Links = mergeLink(g.Links, Link{A: from, APort: nb.On, AIndex: nb.Index, B: to, BPort: nb.Port, Protocol: nb.Protocol, Lost: s.Silent})
		}
	}

	kinds := make(map[string]string, len(order))
	for _, id := range order {
		g.Nodes = append(g.Nodes, *nodes[id])
		kinds[id] = nodes[id].Kind
	}
	suppose(&g, seen, walked, kinds)
	sort.SliceStable(g.Links, func(i, j int) bool {
		if g.Links[i].A != g.Links[j].A {
			return g.Links[i].A < g.Links[j].A
		}
		return g.Links[i].APort < g.Links[j].APort
	})
	return g, walked
}

// mergeLink adds l, unless it is a link already there seen from its other end, or
// the same link heard over LLDP and CDP both.
func mergeLink(links []Link, l Link) []Link {
	for i, o := range links {
		switch {
		case o.A == l.A && o.B == l.B && samePort(o.APort, l.APort):
			links[i].Protocol = mergeProtocols(o.Protocol, l.Protocol)
			links[i].Lost = o.Lost && l.Lost
			if links[i].BPort == "" {
				links[i].BPort = l.BPort
			}
			if o.AIndex == 0 {
				links[i].AIndex = l.AIndex
			}
			return links
		case o.A == l.B && o.B == l.A && (samePort(o.APort, l.BPort) || samePort(o.BPort, l.APort)):
			links[i].Both = true
			links[i].Lost = o.Lost && l.Lost
			links[i].Protocol = mergeProtocols(o.Protocol, l.Protocol)
			if links[i].BPort == "" {
				links[i].BPort = l.APort
			}
			if o.BIndex == 0 {
				links[i].BIndex = l.AIndex
			}
			return links
		}
	}
	return append(links, l)
}

func mergeProtocols(a, b string) string {
	if a == b || strings.Contains(a, b) {
		return a
	}
	return a + "+" + b
}

// samePort compares two names of one port: "Gi1/0/1" and "GigabitEthernet1/0/1",
// "Te1/1/1" and "TenGigabitEthernet1/1/1", the same once each is its first two
// letters and its numbers.
func samePort(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return portKey(a) == portKey(b)
}

func portKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	i := strings.IndexFunc(s, func(r rune) bool { return unicode.IsDigit(r) })
	if i < 0 {
		return s
	}
	prefix := s[:i]
	if len(prefix) > 2 {
		prefix = prefix[:2]
	}
	return prefix + s[i:]
}

// NextHops are the management addresses a device's neighbours give: where to go
// next when the map is followed beyond the devices listed.
func NextHops(w portmap.Walk) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range portmap.Neighbours(w) {
		if n.Address != "" && !seen[n.Address] {
			seen[n.Address] = true
			out = append(out, n.Address)
		}
	}
	return out
}

// kindOf reads what a device says it is: LLDP's capabilities when it answers
// LLDP-MIB, else sysServices (RFC 3418), the layers it serves as a sum of powers
// of two. Read as devices fill it in rather than as the RFC words it: a switch is
// 2 and a layer-3 switch 6, a router 78 (2, 4, 8 and 64 — it serves sessions of
// its own), a server 72.
func kindOf(caps []byte, services int) string {
	bit := func(n int) bool { return n/8 < len(caps) && caps[n/8]&(0x80>>(n%8)) != 0 }
	switch {
	case bit(3):
		return "ap"
	case bit(5): // before the bridge a desk phone also is, for its PC port
		return "phone"
	case bit(2):
		return "switch"
	case bit(4):
		return "router"
	case bit(7):
		return "host"
	case services&4 != 0 && services&8 != 0:
		return "router"
	case services&2 != 0, services&4 != 0:
		return "switch"
	case services&72 != 0:
		return "host"
	}
	return ""
}

// ServesAs is what a device says it is without LLDP: "router", "switch", "host", or ""
// when nothing says it. sysServices does, or how many ports it bridges: many switches say
// nothing of their layers, and some makes give theirs those of a router.
func ServesAs(services, bridged int) string {
	kind := kindOf(nil, services)
	if kind == "" && bridged > 0 || kind == "router" && bridged >= portsOfASwitch {
		return "switch"
	}
	return kind
}

// IsA is ServesAs of a device that was asked whether it forwards: hostOnly says that it does
// not.
func IsA(services, bridged int, hostOnly bool) string {
	return ServesAs(layersOf(services, hostOnly), bridged)
}

// layersOf is sysServices as it is to be read: a machine that offers applications and
// forwards nothing is no router, though many a NAS says the layer 3 as well (76).
func layersOf(services int, hostOnly bool) int {
	if hostOnly && services&64 != 0 {
		services &^= 4
	}
	return services
}

// portsOfASwitch is more ports than a router with a small switch in it bridges.
const portsOfASwitch = 16

func chassisString(subtype int, v any) string {
	b, ok := v.([]byte)
	if !ok {
		return str(v)
	}
	if subtype == 4 && len(b) == 6 {
		return net.HardwareAddr(b).String()
	}
	if s := string(b); isText(s) {
		return s
	}
	return net.HardwareAddr(b).String()
}

func normChassis(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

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

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func isText(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func str(v any) string {
	switch x := v.(type) {
	case []byte:
		return strings.TrimRight(string(x), "\x00")
	case string:
		return x
	}
	return ""
}

func num(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case uint:
		return int(x)
	case uint32:
		return int(x)
	case uint64:
		return int(x)
	}
	return 0
}
