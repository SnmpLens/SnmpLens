package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
	"SnmpLens/pkg/vpn"
)

// The network map: the devices and what joins them, the layers over it, what is
// wrong with any of that, what the network depends on, and the way an address
// takes through it. What the window draws, said.

const (
	mapProblems   = 60 // given with the first page, the others counted
	mapWeak       = 10
	mapCutNames   = 8 // of the devices one of those cuts off
	mapVLANs      = 60
	mapServices   = 30
	mapSwitches   = 20
	pathWays      = 6    // of a hop, the others counted
	busyFrom      = 80.0 // percent of a link's speed
	droppedFrom   = 1.0  // packets a second
	nameLength    = 200
	readingLength = 300
)

type topologyIn struct {
	Targets []string `json:"targets,omitempty" jsonschema:"the devices to read, by address or label; every granted device when left out"`
	Layers  []string `json:"layers,omitempty" jsonschema:"what to read beside the devices and their links, each longer to read: links (speed, medium, aggregates, duplex), vlans, stp (spanning tree), routing (OSPF, BGP and EIGRP sessions, shared gateways), vpn (tunnels), services (who asks whom for DNS, NTP, RADIUS and the like), traffic (how full each link is, over ten seconds)"`
	narrowed
	Cable string `json:"cable,omitempty" jsonschema:"keep only the cable of this ID, or whose ID has it in it, and what it joins"`
	Fresh bool   `json:"fresh,omitempty" jsonschema:"read them again instead of answering from a map made in the last minutes"`
	After string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`

	Stopped     []string `json:"ifStopped,omitempty" jsonschema:"answer instead what is cut off while these devices are stopped together, by address or label"`
	Maintenance int64    `json:"ifMaintenance,omitempty" jsonschema:"the same for the devices of this maintenance, by its number"`
}

type topologyOut struct {
	Read    string `json:"read" jsonschema:"when the devices were read"`
	Devices []node `json:"devices"`
	Links   []link `json:"links" jsonschema:"after the devices: on a large map, on the next pages"`
	Stops   *stops `json:"ifStopped,omitempty" jsonschema:"what was asked with ifStopped or ifMaintenance, alone"`
	// The rest is of the whole map, and given with the first page.
	Total     *mapTotal     `json:"total,omitempty"`
	Problems  []mapProblem  `json:"problems,omitempty" jsonschema:"what is not as it should be, on the whole map: the device or the link, and what"`
	More      int           `json:"moreProblems,omitempty"`
	Weak      []weakPoint   `json:"dependsOn,omitempty" jsonschema:"the devices the network depends on: those that cut others off from the largest part of it when they stop, the worst first, ten at most"`
	VLANs     []vlanUse     `json:"vlans,omitempty"`
	Trees     []spanning    `json:"spanningTrees,omitempty"`
	Gateways  []sharedGate  `json:"sharedGateways,omitempty"`
	Services  []serviceUsed `json:"services,omitempty"`
	Warnings  []string      `json:"warnings,omitempty" jsonschema:"what could not be read"`
	Next      string        `json:"next,omitempty" jsonschema:"what to pass as after for the next page"`
	MorePages bool          `json:"more" jsonschema:"whether there is more to read"`
}

type mapTotal struct {
	Devices int `json:"devices"`
	Links   int `json:"links"`
	// Parts is how many pieces the map is in.
	Parts int `json:"parts" jsonschema:"how many pieces the network is in, as far as what is known goes: 1 when everything is joined"`
}

type node struct {
	Name    string `json:"name"`
	Address string `json:"address,omitempty"`
	Kind    string `json:"kind,omitempty" jsonschema:"what it is; gateway, gateways, clients, peer and server are at the far end of a tunnel, a session or a service, and no device read; self is this computer"`
	Vendor  string `json:"vendor,omitempty"`
	Descr   string `json:"description,omitempty"`
	Read    bool   `json:"read" jsonschema:"whether it was read, or is only named by a device that was"`
	Error   string `json:"error,omitempty" jsonschema:"why it, or a layer of it, could not be read"`
	Network string `json:"network,omitempty" jsonschema:"the network of the address it is known at"`
	place
}

// place is where a device is: what the person wrote of it, or on the map what it
// says itself where they wrote nothing.
type place struct {
	Site     string `json:"site,omitempty"`
	Building string `json:"building,omitempty"`
	Floor    string `json:"floor,omitempty"`
	Room     string `json:"room,omitempty"`
	Rack     string `json:"rack,omitempty"`
	Unit     string `json:"unit,omitempty"`
}

func placeOf(site string, p topology.Place) place {
	return place{Site: cut(site, nameLength), Building: cut(p.Building, nameLength), Floor: cut(p.Floor, nameLength), Room: cut(p.Room, nameLength), Rack: cut(p.Rack, nameLength), Unit: cut(p.Unit, nameLength)}
}

type link struct {
	From     string `json:"from"`
	FromPort string `json:"fromPort,omitempty"`
	To       string `json:"to"`
	ToPort   string `json:"toPort,omitempty"`
	Is       string `json:"is" jsonschema:"cable, tunnel (a VPN) or session (two routers speaking a protocol)"`
	Protocol string `json:"protocol,omitempty"`
	Both     bool   `json:"both" jsonschema:"whether both ends say so"`
	Supposed bool   `json:"supposed,omitempty" jsonschema:"nobody names this neighbour: it is supposed from the MAC addresses the switches have learnt"`
	Lost     bool   `json:"lost,omitempty" jsonschema:"only a device that no longer answers reported it"`

	State     string  `json:"state,omitempty" jsonschema:"of a tunnel or a session"`
	SpeedMbps int     `json:"speedMbps,omitempty"`
	Medium    string  `json:"medium,omitempty"`
	CableType string  `json:"cableType,omitempty" jsonschema:"by what the person wrote of it, as its ID is"`
	CableID   string  `json:"cableId,omitempty"`
	Aggregate *bundle `json:"aggregate,omitempty" jsonschema:"the aggregate it is one of the links of"`
	VLANs     string  `json:"vlans,omitempty" jsonschema:"those that go through it, the one without a tag among them"`
	Trunk     bool    `json:"trunk,omitempty"`
	Blocked   string  `json:"blocked,omitempty" jsonschema:"carries nothing, held by the spanning tree as a second way: all, or the VLANs it does so for. As it should be, and no fault"`
	Out       *way    `json:"traffic,omitempty" jsonschema:"from the first end to the second"`
	In        *way    `json:"trafficBack,omitempty" jsonschema:"from the second end to the first"`
}

type bundle struct {
	Name  string `json:"name,omitempty"`
	Ports int    `json:"ports"`
	Up    int    `json:"up"`
	Mbps  int    `json:"speedMbps,omitempty"`
}

type way struct {
	Mbps    *float64 `json:"mbps,omitempty"`
	Percent *float64 `json:"percent,omitempty" jsonschema:"of the link's speed, when it is known"`
	Dropped *float64 `json:"droppedPerSecond,omitempty"`
}

type mapProblem struct {
	Severity string `json:"severity" jsonschema:"critical, major, minor or warning: what stops people now, what stops some or will, what is not as it should be, what to know"`
	What     string `json:"what"`
	Device   string `json:"device,omitempty"`
	Port     string `json:"port,omitempty"`
	Other    string `json:"other,omitempty" jsonschema:"the device at the other end"`
	// OtherPort is the port there.
	OtherPort string `json:"otherPort,omitempty"`
	Reading   string `json:"reading,omitempty" jsonschema:"what was read that says so"`
	Since     string `json:"since,omitempty" jsonschema:"since when, where it is known"`
	// at is the device's node.
	at string
}

type weakPoint struct {
	Device string `json:"device"`
	// Cut is how many devices stop with it, Core how many of them are switches or
	// routers, and Names the first of them.
	Cut   int      `json:"cutsOff" jsonschema:"how many devices are cut off when it stops"`
	Core  int      `json:"ofWhichSwitchesAndRouters,omitempty"`
	Names []string `json:"some,omitempty" jsonschema:"some of them"`
}

type vlanUse struct {
	ID       int      `json:"id"`
	Names    []string `json:"names,omitempty"`
	Devices  int      `json:"devices"`
	Links    int      `json:"links"`
	Parts    int      `json:"parts,omitempty" jsonschema:"in how many pieces it is, one not reaching the other"`
	Switches []string `json:"on,omitempty" jsonschema:"the switches and routers that have it"`
}

type spanning struct {
	Root     string `json:"root" jsonschema:"the switch that is the root, or its bridge address when it is not on the map"`
	Priority int    `json:"priority"`
	Chosen   bool   `json:"chosen" jsonschema:"whether somebody made it the root, or it came to be by its address"`
	Switches int    `json:"switches"`
	Changed  string `json:"changedLastOn,omitempty"`
}

type sharedGate struct {
	Address  string       `json:"address"`
	Protocol string       `json:"protocol"`
	Group    int          `json:"group"`
	Routers  []gateMember `json:"routers"`
}

type gateMember struct {
	Router   string `json:"router"`
	Role     string `json:"role,omitempty"`
	Priority int    `json:"priority,omitempty"`
}

type serviceUsed struct {
	Service string   `json:"service"`
	Server  string   `json:"server"`
	Address string   `json:"address,omitempty"`
	Clients int      `json:"clients"`
	Failing []string `json:"failing,omitempty" jsonschema:"the devices that ask it and get no answer"`
}

func addMap(s *mcp.Server, rs source) {
	add(s, rs, tool[topologyIn, topologyOut]{
		name: "topology", title: "The network map", device: true,
		description: "The network as its devices describe it: each device with where it is, each neighbour it names by LLDP or CDP, the ports they are linked by, what is wrong with any of it, and which devices the rest depends on. With layers, also what each link is and carries. With ifStopped, what stops with some devices. A large network takes a few minutes: ask again when told to.",
		asked: func(in topologyIn) (string, string) {
			if in.Maintenance != 0 {
				return "", "if the devices of maintenance " + strconv.FormatInt(in.Maintenance, 10) + " stop"
			}
			if len(in.Stopped) > 0 {
				return "", "if these stop: " + cut(strings.Join(in.Stopped, " "), 200)
			}
			what := "every device"
			if len(in.Targets) > 0 {
				what = strings.Join(in.Targets, " ")
			}
			if len(in.Layers) > 0 {
				what += " with " + strings.Join(in.Layers, ", ")
			}
			if in.Cable != "" {
				what += ", the cable " + in.Cable
			}
			around := in.Around
			if in.Around = ""; in.words() != "" {
				what += ", " + in.words()
			}
			return around, what
		},
		run: tools.topology,
	})
	add(s, rs, tool[pathIn, pathOut]{
		name: "network_path", title: "The way to an address", device: true,
		description: "The way an address is reached from a device, followed from one granted device to the next by their routing tables: which device hands it to which, by which route, and where it is lost when it is. A device that shares what it sends between many routes has six of them listed and the others counted.",
		asked:       func(in pathIn) (string, string) { return in.From, "to " + in.To },
		run:         tools.path,
	})
}

// mapWords are the names a map's nodes are given by.
type mapWords struct {
	*app.AgentMap
	names map[string]string
}

func (t tools) topology(ctx context.Context, in topologyIn) (topologyOut, error) {
	out := topologyOut{Devices: []node{}, Links: []link{}}
	if len(in.Stopped) > 0 || in.Maintenance != 0 {
		var err error
		if out.Stops, err = t.ifStopped(ctx, in); err == nil {
			out.Read = outageAt(out.Stops)
		}
		return out, err
	}
	got, err := t.r.Map(ctx, in.Targets, in.Layers, in.Fresh)
	if err != nil {
		return out, err
	}
	m := mapWords{got, nodeNames(got)}
	keep, err := m.scope(in.narrowed)
	if err != nil {
		return out, err
	}
	of := map[int]bool{}
	if in.Cable != "" {
		found, err := m.Labelled(in.Cable)
		if err != nil {
			return out, err
		}
		ends := map[string]bool{}
		for _, i := range found {
			of[i], ends[m.Links[i].A], ends[m.Links[i].B] = true, true, true
		}
		all := keep
		keep = scope{
			node: func(id string) bool { return ends[id] && all.node(id) },
			link: func(a, b string) bool { return ends[a] && ends[b] && all.link(a, b) },
		}
	}
	var nodes, links []int
	for i := range m.Nodes {
		if keep.node(m.Nodes[i].ID) {
			nodes = append(nodes, i)
		}
	}
	for i := range m.Links {
		if keep.link(m.Links[i].A, m.Links[i].B) && (len(of) == 0 || of[i]) {
			links = append(links, i)
		}
	}
	out.Read = stamp(m.Read.Truncate(time.Second))
	from := 0
	if after := strings.TrimSpace(in.After); after == "" {
		m.overview(&out, keep)
	} else if from, err = strconv.Atoi(after); err != nil || from < 1 || from > len(nodes)+len(links) {
		return out, errors.New("after is not a next of this map: start again without it")
	}
	networks := map[string]string{}
	for _, n := range m.Networks {
		for _, id := range n.Nodes {
			networks[id] = n.Prefix
		}
	}
	sites := m.sitesOf()
	size := sizeOf(out)
	for i := from; i < len(nodes)+len(links); i++ {
		var line any
		if i < len(nodes) {
			n := &m.Nodes[nodes[i]]
			said := m.node(n)
			said.Network, said.place = networks[n.ID], placeOf(sites[n.ID], m.Places[n.ID])
			line = said
		} else {
			line = m.link(links[i-len(nodes)])
		}
		if size += sizeOf(line); size > pageBytes && i > from {
			out.MorePages, out.Next = true, strconv.Itoa(i)
			break
		}
		if n, ok := line.(node); ok {
			out.Devices = append(out.Devices, n)
		} else {
			out.Links = append(out.Links, line.(link))
		}
	}
	return out, nil
}

func (m mapWords) node(n *topology.Node) node {
	return node{Name: m.names[n.ID], Address: n.Address, Kind: n.Kind, Vendor: n.Vendor, Descr: cut(n.Descr, 120), Read: n.Managed && !n.Silent && !m.Barred(n.ID), Error: cut(m.Unread[n.ID], readingLength)}
}

func (m mapWords) link(i int) link {
	l := &m.Links[i]
	out := link{From: m.names[l.A], FromPort: cut(l.APort, 100), To: m.names[l.B], ToPort: cut(l.BPort, 100), Is: "cable",
		Protocol: l.Protocol, Both: l.Both, Supposed: l.Supposed, Lost: l.Lost}
	switch {
	case l.Tunnel != nil:
		out.Is, out.State = "tunnel", tunnelState(l.Tunnel)
	case l.Session != nil:
		out.Is, out.Protocol, out.State = "session", l.Session.Protocol, sessionState(l.Session)
	}
	if c := l.Cable; c != nil {
		out.SpeedMbps, out.Medium = c.Mbps, string(c.Medium)
		if b := c.Bundle; b != nil {
			out.Aggregate = &bundle{Name: cut(firstOf(b.AtA, b.AtB), nameLength), Ports: b.Ports, Up: b.Up, Mbps: b.Mbps}
		}
	}
	if n, ok := m.Cables[i]; ok {
		out.CableType, out.CableID = n.Type, n.ID
	}
	if v := l.VLANs; v != nil {
		out.VLANs, out.Trunk = idRanges(v.IDs), v.Trunk
	}
	if b := l.Branch; b != nil && (b.ClosedAtA || b.ClosedAtB) {
		if out.Blocked = "all"; len(b.VLANs) > 0 {
			out.Blocked = "VLANs " + b.VLANs.String()
		}
	}
	if r, ok := m.Rates[i]; ok {
		out.Out, out.In = wayOf(r.Out), wayOf(r.In)
		if m.Reversed[i] {
			out.Out, out.In = out.In, out.Out
		}
	}
	return out
}

func wayOf(f traffic.Flow) *way {
	if f.Bits == nil {
		return nil
	}
	short := func(v *float64, by, to float64) *float64 {
		if v == nil {
			return nil
		}
		r := math.Round(*v/by*to) / to
		return &r
	}
	w := &way{Mbps: short(f.Bits, 1e6, 1000), Percent: short(f.Use, 1, 10)}
	if f.Dropped != nil && *f.Dropped > 0 {
		w.Dropped = short(f.Dropped, 1, 100)
	}
	return w
}

// overview is what is said of the map whole. keep leaves out what is not near the
// device asked about, but for what the network depends on.
func (m mapWords) overview(out *topologyOut, keep scope) {
	out.Total = &mapTotal{Devices: len(m.Nodes), Links: len(m.Links), Parts: topology.Parts(*m.Graph)}
	out.Warnings = warned(m.Warnings)
	out.Problems = m.problems(keep)
	if n := len(out.Problems); n > mapProblems {
		out.Problems, out.More = out.Problems[:mapProblems], n-mapProblems
	}
	kinds := map[string]string{}
	for i := range m.Nodes {
		kinds[m.Nodes[i].ID] = m.Nodes[i].Kind
	}
	for _, w := range m.Weak[:min(len(m.Weak), mapWeak)] {
		p := weakPoint{Device: m.names[w.ID], Cut: w.Cut, Core: w.Core}
		for _, id := range m.Cuts.Without(w.ID) {
			if len(p.Names) < mapCutNames && !topology.FarEnd(kinds[id]) {
				p.Names = append(p.Names, m.names[id])
			}
		}
		out.Weak = append(out.Weak, p)
	}
	for i := range m.VLANs {
		v := &m.VLANs[i]
		if len(out.VLANs) == mapVLANs {
			out.Warnings = append(out.Warnings, fmt.Sprintf("%d more VLANs are not listed", len(m.VLANs)-mapVLANs))
			break
		}
		u := vlanUse{ID: v.ID, Devices: len(v.Nodes), Links: len(v.Links)}
		if v.Parts > 1 {
			u.Parts = v.Parts
		}
		for _, name := range v.Names[:min(len(v.Names), 4)] {
			u.Names = append(u.Names, cut(name, 100))
		}
		for j := range m.Nodes {
			if id := m.Nodes[j].ID; v.Nodes[id] && m.Core[id] && len(u.Switches) < mapSwitches {
				u.Switches = append(u.Switches, m.names[id])
			}
		}
		out.VLANs = append(out.VLANs, u)
	}
	for _, t := range m.Trees[:min(len(m.Trees), mapServices)] {
		out.Trees = append(out.Trees, spanning{Root: firstOf(m.names[t.At], t.Root), Priority: t.Priority, Chosen: t.Chosen, Switches: len(t.Nodes), Changed: m.names[t.Changed]})
	}
	for i := range m.Gateways[:min(len(m.Gateways), mapServices)] {
		g := &m.Gateways[i]
		line := sharedGate{Address: g.Address.String(), Protocol: g.Protocol, Group: g.Group, Routers: []gateMember{}}
		for _, r := range g.Members {
			line.Routers = append(line.Routers, gateMember{Router: m.names[r.Node], Role: roleWord(r.Role), Priority: r.Priority})
		}
		out.Gateways = append(out.Gateways, line)
	}
	for i := range m.Services[:min(len(m.Services), mapServices)] {
		v := &m.Services[i]
		line := serviceUsed{Service: v.Kind, Server: firstOf(m.names[v.Node], cut(v.Name, nameLength), v.Address), Address: v.Address, Clients: len(v.Clients) + v.Others}
		for j := range v.Clients {
			if v.Clients[j].Wrong() && len(line.Failing) < mapSwitches {
				line.Failing = append(line.Failing, m.names[v.Clients[j].Node])
			}
		}
		out.Services = append(out.Services, line)
	}
}

// problems are what is not as it should be, the most severe first.
func (m mapWords) problems(keep scope) []mapProblem {
	const critical, major, minor, warning = "critical", "major", "minor", "warning"
	var out []mapProblem
	for i := range m.Nodes {
		n := &m.Nodes[i]
		if why := m.Unread[n.ID]; why != "" && keep.node(n.ID) && !m.Barred(n.ID) {
			p := mapProblem{Severity: warning, What: "did not answer all it was asked", Device: m.names[n.ID], Reading: cut(why, readingLength), at: n.ID}
			if n.Silent {
				if p.What, p.Severity = "does not answer", major; m.Core[n.ID] {
					p.Severity = critical // what is behind it is cut off, or has lost its second way
				}
			}
			out = append(out, p)
		}
	}
	for i := range m.Links {
		l := &m.Links[i]
		if l.Lost || !keep.link(l.A, l.B) {
			continue
		}
		at := func(severity, what, reading string) mapProblem {
			return mapProblem{Severity: severity, What: what, Device: m.names[l.A], Port: cut(l.APort, 100), Other: m.names[l.B], OtherPort: cut(l.BPort, 100), Reading: reading, at: l.A}
		}
		if t := l.Tunnel; t != nil && (t.Disagree || t.Health == vpn.Partly || t.Health == vpn.Stopped || t.Health == vpn.Unlisted) {
			p := at(major, "the VPN tunnel is "+tunnelState(t), tunnelNames(t))
			p.Since = stamp(tunnelGone(t))
			out = append(out, p)
		}
		if e := l.Session; e != nil && (e.Disagree || e.Is == layers.SessionDown || e.Is == layers.SessionForming) {
			p := at(major, "the "+strings.ToUpper(e.Protocol)+" session is "+sessionState(e), "")
			if e.Is == layers.SessionForming {
				p.Severity = minor // it was only just opened, or never ends opening
			}
			p.Reading, p.Since = sessionSaid(e)
			out = append(out, p)
		}
		if c := l.Cable; c != nil {
			for _, f := range []struct {
				is             topology.Faults
				severity, what string
				reading        string
			}{
				{topology.DuplexDiffers, major, "one end is half duplex and the other full: frames are lost as soon as the link is used", ""},
				{topology.HalfDuplex, minor, "the link is half duplex", ""},
				{topology.Slow, minor, "the link is slower than its two ports: most often a damaged cable", strconv.Itoa(c.Mbps) + " Mbit/s"},
				{topology.BundleShort, major, "the aggregate has lost a link", aggregateWords(c.Bundle)},
				{topology.BundleOneSided, major, "the ports are an aggregate at one end alone", aggregateWords(c.Bundle)},
				{topology.SpeedsDiffer, minor, "the two ports say different speeds: something is between them", ""},
			} {
				if c.Faults&f.is != 0 {
					out = append(out, at(f.severity, f.what, f.reading))
				}
			}
		}
		if v := l.VLANs; v != nil {
			if len(v.Cut) > 0 {
				out = append(out, at(major, "VLANs both devices have are let through by one end alone", "VLANs "+idRanges(v.Cut)))
			}
			if v.NativeDiffers {
				out = append(out, at(minor, "the two ends of the trunk put what has no tag in different VLANs", untagged(v)))
			}
		}
		if l.Branch != nil && l.Branch.Apart {
			out = append(out, at(warning, "the two switches are of different spanning trees: a loop made between them is not stopped", ""))
		}
		if r, ok := m.Rates[i]; ok {
			for _, f := range []traffic.Flow{r.Out, r.In} {
				if f.Use != nil && *f.Use >= busyFrom {
					out = append(out, at(minor, "the link is nearly full", fmt.Sprintf("%.1f %% of its speed", *f.Use)))
				}
				if f.Dropped != nil && *f.Dropped >= droppedFrom {
					out = append(out, at(major, "the port throws packets away for want of room", fmt.Sprintf("%.1f packets a second", *f.Dropped)))
				}
			}
		}
	}
	for i := range m.Gateways {
		g := &m.Gateways[i]
		if len(g.Members) == 0 || !slices.ContainsFunc(g.Members, func(r topology.Member) bool { return keep.node(r.Node) }) {
			continue
		}
		p := mapProblem{Severity: warning, at: g.Members[0].Node, Device: m.names[g.Members[0].Node], Reading: fmt.Sprintf("%s, %s group %d", g.Address, strings.ToUpper(g.Protocol), g.Group)}
		switch n := g.Active(); {
		case n > 1:
			p.What, p.Severity = fmt.Sprintf("%d routers answer for the same shared address", n), major
			out = append(out, p)
		case n == 0:
			p.What = "no router that was read answers for the shared address"
			out = append(out, p)
		case g.Alone():
			p.What = "no router is there to take the shared address if this one stops"
			out = append(out, p)
		}
	}
	for i := range m.Services {
		v := &m.Services[i]
		for j := range v.Clients {
			if k := &v.Clients[j]; k.Wrong() && (keep.node(k.Node) || v.Node != "" && keep.node(v.Node)) {
				out = append(out, mapProblem{Severity: major, at: k.Node, What: "gets no answer from its " + strings.ToUpper(v.Kind) + " server", Device: m.names[k.Node], Other: firstOf(m.names[v.Node], cut(v.Name, nameLength), v.Address), Reading: v.Address})
			}
		}
	}
	for _, t := range m.Trees {
		if !t.Chosen && len(t.Nodes) > 1 && (t.At == "" || keep.node(t.At)) {
			out = append(out, mapProblem{Severity: warning, at: t.At, What: "nobody chose the root of the spanning tree: it is the switch with the lowest address, often the oldest", Device: firstOf(m.names[t.At], t.Root), Reading: fmt.Sprintf("priority %d, %d switches", t.Priority, len(t.Nodes))})
		}
	}
	worstFirst(out, func(p mapProblem) string { return p.Severity })
	return out
}

// worstFirst sorts what is wrong by its severity, and leaves the rest as it was.
func worstFirst[T any](list []T, severity func(T) string) {
	slices.SortStableFunc(list, func(a, b T) int {
		return int(events.ParseSeverity(severity(b)) - events.ParseSeverity(severity(a)))
	})
}

// tunnelNames is what the devices call the tunnels of a link, and tunnelGone since when
// one of them no longer lists them.
func tunnelNames(t *topology.Tunnel) string {
	var names []string
	for _, l := range append(slices.Clone(t.AtA), t.AtB...) {
		if l.Name != "" && !slices.Contains(names, l.Name) {
			names = append(names, l.Name)
		}
	}
	return cut(strings.Join(names, ", "), readingLength)
}

func tunnelGone(t *topology.Tunnel) time.Time {
	for _, l := range append(slices.Clone(t.AtA), t.AtB...) {
		if !l.Gone.IsZero() {
			return l.Gone
		}
	}
	return time.Time{}
}

// sessionSaid is what an end that has the session down says of it, and since when.
func sessionSaid(s *topology.Session) (reading, since string) {
	for _, e := range append(slices.Clone(s.AtA), s.AtB...) {
		if e.Is == layers.SessionUp || e.Is == layers.SessionAside {
			continue
		}
		reading = strings.TrimSpace(e.State + " with " + e.With.String())
		if e.Why != "" {
			reading += ": " + e.Why
		}
		at := e.Since
		if !e.Gone.IsZero() {
			at = e.Gone
		}
		return cut(reading, readingLength), stamp(at)
	}
	return "", ""
}

func aggregateWords(b *topology.Bundle) string {
	if b == nil {
		return ""
	}
	return fmt.Sprintf("%d of %d links work", b.Up, b.Ports)
}

func untagged(v *topology.VLANs) string {
	if v.AtA == nil || v.AtB == nil {
		return ""
	}
	return fmt.Sprintf("VLAN %d and VLAN %d", v.AtA.Untagged, v.AtB.Untagged)
}

func tunnelState(t *topology.Tunnel) string {
	if t.Disagree {
		return "up for one end and not for the other"
	}
	switch t.Health {
	case vpn.Works:
		return "up"
	case vpn.Partly:
		return "partly up"
	case vpn.Stopped:
		return "down"
	case vpn.Unlisted:
		return "no longer listed"
	}
	return "not told"
}

func sessionState(s *topology.Session) string {
	if s.Disagree {
		return "up for one end and not for the other"
	}
	switch s.Is {
	case layers.SessionUp:
		return "up"
	case layers.SessionAside:
		return "between two routers that keep no more than this, as OSPF has it"
	case layers.SessionForming:
		return "still forming"
	case layers.SessionOff:
		return "closed by a person"
	}
	return "down"
}

func roleWord(r layers.Role) string {
	switch r {
	case layers.RoleActive:
		return "active"
	case layers.RoleStandby:
		return "standby"
	case layers.RoleOff:
		return "off"
	}
	return ""
}

// idRanges writes numbers as a switch does: 1,10,20-30.
func idRanges(ids []int) string { return layers.IDSet(slices.Sorted(slices.Values(ids))).String() }

func firstOf(of ...string) string {
	for _, s := range of {
		if s != "" {
			return s
		}
	}
	return ""
}

// nodeNames is what each device is called, by its ID: the label the person gave it,
// or its name, with its address or its ID when another device has the same one.
func nodeNames(m *app.AgentMap) map[string]string {
	called, count := map[string]string{}, map[string]int{}
	for i := range m.Nodes {
		n := &m.Nodes[i]
		name := firstOf(m.Asked[n.ID].Label, n.Name)
		switch n.Kind {
		case topology.KindClients:
			name = fmt.Sprintf("%d VPN clients", n.Many)
		case topology.KindGateways:
			name = fmt.Sprintf("%d other VPN gateways", n.Many)
		case topology.KindSelf:
			name = "SnmpLens (this computer)"
		}
		called[n.ID] = name
		count[name]++
	}
	for i := range m.Nodes {
		n := &m.Nodes[i]
		name := cut(called[n.ID], nameLength)
		if called[n.ID] == "" || count[called[n.ID]] > 1 {
			name = strings.TrimSpace(name + " (" + cut(firstOf(n.Address, n.ID), nameLength) + ")")
		}
		called[n.ID] = name
	}
	return called
}

type pathIn struct {
	From string `json:"from" jsonschema:"the device to start from, by its address or label as the targets tool lists it"`
	To   string `json:"to" jsonschema:"the IP address to reach, or a device of the map by its label or name"`
	VPN  bool   `json:"vpn,omitempty" jsonschema:"also follow the VPN tunnels of the devices, which are read first"`
}

type pathOut struct {
	From    string `json:"from"`
	To      string `json:"to" jsonschema:"the address looked for"`
	Reached string `json:"reached" jsonschema:"yes, no (it is lost), some (one way of several loses it), or unknown (the way goes on where nothing can be asked)"`
	Hops    []hop  `json:"hops" jsonschema:"each device on the way, and where it sends the address"`
}

type hop struct {
	Device  string   `json:"device"`
	Address string   `json:"address,omitempty"`
	Ways    []wayOut `json:"ways" jsonschema:"several when the device shares what it sends between routes, six at most: those that end there first, when there are more"`
	More    int      `json:"moreWays,omitempty" jsonschema:"how many other ways this device has, which are not listed and do count in reached"`
}

type wayOut struct {
	Then   string `json:"then" jsonschema:"what becomes of the address"`
	Next   string `json:"next,omitempty" jsonschema:"the device it goes to"`
	Via    string `json:"via,omitempty" jsonschema:"the address it is handed to"`
	Route  string `json:"route,omitempty" jsonschema:"the route that takes it"`
	Port   string `json:"port,omitempty"`
	Origin string `json:"origin,omitempty" jsonschema:"where the route comes from: local, static or a protocol"`
	Metric *int   `json:"metric,omitempty"`
	Tunnel string `json:"tunnel,omitempty" jsonschema:"the VPN tunnel it goes through"`
	Error  string `json:"error,omitempty"`
}

var endWords = map[routes.End]string{
	routes.Goes:      "goes on to the next device",
	routes.Arrives:   "arrives: the address is this device's or the next one's",
	routes.Delivered: "is delivered on a network this device is on, to a host SnmpLens does not know",
	routes.Leaves:    "goes to an address of no device SnmpLens knows",
	routes.Loops:     "comes back to a device it already went through: it goes round and never arrives",
	routes.Refused:   "is refused by a route that rejects it",
	routes.Dropped:   "is dropped by a route made to",
	routes.NoRoute:   "is lost: the device has no route to it",
	routes.Untold:    "cannot be followed: the device does not give its routing table",
	routes.Unread:    "cannot be followed: the device did not answer",
	routes.Unasked:   "cannot be followed: the device is not one the person granted",
	routes.Cut:       "is not followed further",
}

// waysFirst are the ways of a hop in their own order, unless not all of them are given:
// those that go no further then come first, since reached is decided by them.
func waysFirst(ways []routes.Way) []routes.Way {
	if len(ways) <= pathWays {
		return ways
	}
	rank := func(w routes.Way) int {
		switch {
		case w.End.Lost():
			return 0
		case w.End != routes.Goes:
			return 1
		}
		return 2
	}
	ways = slices.Clone(ways)
	slices.SortStableFunc(ways, func(a, b routes.Way) int { return rank(a) - rank(b) })
	return ways
}

func (t tools) path(ctx context.Context, in pathIn) (pathOut, error) {
	out := pathOut{Hops: []hop{}}
	p, got, err := t.r.Path(ctx, in.From, in.To, in.VPN)
	if err != nil {
		return out, err
	}
	m := mapWords{got, nodeNames(got)}
	out.From, out.To = m.names[p.From], p.To.String()
	out.Hops, out.Reached = m.way(p)
	return out, ctx.Err()
}

// way is a path said: each device on it with where it sends the address, and whether the
// address gets there.
func (m mapWords) way(p routes.Path) (hops []hop, reached string) {
	hops = []hop{}
	addresses := map[string]string{}
	for i := range m.Nodes {
		addresses[m.Nodes[i].ID] = m.Nodes[i].Address
	}
	arrives, lost, unknown := false, false, false
	for _, h := range p.Hops {
		line := hop{Device: m.names[h.Device], Address: addresses[h.Device], Ways: []wayOut{}, More: max(0, len(h.Ways)-pathWays)}
		for _, w := range waysFirst(h.Ways) {
			switch {
			case w.End.Lost():
				lost = true
			case w.End == routes.Arrives || w.End == routes.Delivered:
				arrives = true
			case w.End != routes.Goes:
				unknown = true
			}
			if len(line.Ways) == pathWays {
				continue
			}
			o := wayOut{Then: endWords[w.End], Next: m.names[w.Next], Tunnel: cut(w.Tunnel, nameLength), Error: cut(w.Why, readingLength)}
			if w.Gateway.IsValid() {
				o.Via = w.Gateway.String()
			}
			if r := w.Route; r != nil {
				o.Route, o.Port, o.Origin = r.Dest.String(), cut(r.Port, 100), originWord(r.Proto)
				if r.Metric >= 0 {
					o.Metric = &r.Metric
				}
			}
			line.Ways = append(line.Ways, o)
		}
		hops = append(hops, line)
	}
	switch {
	case lost && arrives:
		reached = "some"
	case lost:
		reached = "no"
	case arrives && !unknown:
		reached = "yes"
	default:
		reached = "unknown"
	}
	return hops, reached
}

func originWord(p routes.Proto) string {
	switch p {
	case routes.ProtoLocal:
		return "local"
	case routes.ProtoStatic:
		return "static"
	case routes.ProtoOther:
		return "other"
	}
	return p.String()
}
