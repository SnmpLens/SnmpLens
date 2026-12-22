package mcpserver

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

// The tools that say where things are: what is plugged into which port, and
// which devices are linked to which.

const (
	portStations = 30 // of a port, unless it is what was looked for
	mapNodes     = 200
	mapLinks     = 300
)

type portMapIn struct {
	Switch  string   `json:"switch" jsonschema:"the switch, by its address or label as the targets tool lists it"`
	Find    string   `json:"find,omitempty" jsonschema:"keep only the ports where this is: a MAC address, an IP address, a host's name, a port's name or alias, a neighbour's name"`
	Used    bool     `json:"used,omitempty" jsonschema:"keep only the ports with something behind them"`
	Routers []string `json:"routers,omitempty" jsonschema:"the granted devices whose ARP caches give the stations' IP addresses: those that route for this switch. The first eight other devices when left out"`
	Names   bool     `json:"names,omitempty" jsonschema:"also look the IP addresses' names up in DNS, which takes longer"`
	Fresh   bool     `json:"fresh,omitempty" jsonschema:"read the switch again instead of answering from a map made in the last two minutes"`
	After   string   `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
}

type portMapOut struct {
	Switch   string    `json:"switch"`
	Read     string    `json:"read" jsonschema:"when the switch was read"`
	Ports    []port    `json:"ports"`
	Total    int       `json:"total" jsonschema:"how many ports are kept, on every page"`
	Stations int       `json:"stations" jsonschema:"how many stations the switch knows"`
	Unplaced []station `json:"unplaced,omitempty" jsonschema:"stations learnt on a port the switch does not name"`
	Warnings []string  `json:"warnings,omitempty" jsonschema:"what could not be read"`
	Note     string    `json:"note,omitempty"`
	page
}

type port struct {
	Name      string     `json:"name"`
	Alias     string     `json:"alias,omitempty"`
	IfIndex   int        `json:"ifIndex"`
	Up        bool       `json:"up"`
	SpeedMbps uint64     `json:"speedMbps,omitempty"`
	VLAN      int        `json:"vlan,omitempty"`
	Uplink    bool       `json:"uplink,omitempty" jsonschema:"it leads to more of the network: a station seen here is plugged in further on"`
	Neighbour *neighbour `json:"neighbour,omitempty" jsonschema:"what the device at the other end says it is, by LLDP or CDP"`
	Stations  []station  `json:"stations,omitempty"`
	More      int        `json:"moreStations,omitempty"`
}

type neighbour struct {
	Name     string `json:"name"`
	Port     string `json:"port,omitempty"`
	Address  string `json:"address,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Descr    string `json:"description,omitempty"`
	Protocol string `json:"protocol,omitempty"`
}

type station struct {
	MAC   string   `json:"mac"`
	VLAN  int      `json:"vlan,omitempty"`
	IPs   []string `json:"ips,omitempty"`
	Names []string `json:"names,omitempty"`
}

type topologyIn struct {
	Targets []string `json:"targets,omitempty" jsonschema:"the devices to read, by address or label; every granted device when left out"`
	Fresh   bool     `json:"fresh,omitempty" jsonschema:"read them again instead of answering from a map made in the last two minutes"`
}

type topologyOut struct {
	Read      string   `json:"read"`
	Devices   []node   `json:"devices"`
	Links     []link   `json:"links"`
	MoreNodes int      `json:"moreDevices,omitempty"`
	MoreLinks int      `json:"moreLinks,omitempty"`
	Warnings  []string `json:"warnings,omitempty" jsonschema:"what could not be read"`
}

type node struct {
	Name    string `json:"name"`
	Address string `json:"address,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Descr   string `json:"description,omitempty"`
	Read    bool   `json:"read" jsonschema:"whether it was read, or is only named by a device that was"`
}

type link struct {
	From     string `json:"from"`
	FromPort string `json:"fromPort,omitempty"`
	To       string `json:"to"`
	ToPort   string `json:"toPort,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Both     bool   `json:"both" jsonschema:"whether both ends say so"`
}

func addPlaces(s *mcp.Server, r *app.AgentReader) {
	t := tools{r}
	add(s, r, tool[portMapIn, portMapOut]{
		name: "port_map", title: "What is plugged in where", device: true,
		description: "What is behind each port of a switch: the MAC addresses learnt on it, their IP addresses, the neighbour LLDP or CDP names. Finds the port a MAC or an IP address is on. A large switch takes a few minutes: ask again when told to.",
		asked:       func(in portMapIn) (string, string) { return in.Switch, in.Find },
		run:         t.portMap,
	})
	add(s, r, tool[topologyIn, topologyOut]{
		name: "topology", title: "How the devices are linked", device: true,
		description: "The network as its devices describe it: each device read, each neighbour it names by LLDP or CDP, and the ports they are linked by.",
		asked: func(in topologyIn) (string, string) {
			if len(in.Targets) == 0 {
				return "", "every device"
			}
			return "", strings.Join(in.Targets, " ")
		},
		run: t.topology,
	})
}

func (t tools) portMap(ctx context.Context, in portMapIn) (portMapOut, error) {
	out := portMapOut{Switch: in.Switch, Ports: []port{}}
	m, at, err := t.r.PortMap(ctx, in.Switch, in.Routers, in.Names, in.Fresh)
	if err != nil {
		return out, err
	}
	out.Read, out.Stations, out.Warnings = stamp(at), m.Stations, warned(m.Warnings)
	var kept []port
	for _, p := range m.Ports {
		if in.Used && p.Neighbour == nil && len(p.Stations) == 0 {
			continue
		}
		if line, ok := portOf(p, in.Find); ok {
			kept = append(kept, line)
		}
	}
	unplaced, _ := stationsOf(m.Unplaced, in.Find)
	out.Unplaced = unplaced[:min(len(unplaced), portStations)]
	out.Total = len(kept)
	if in.Find != "" && len(kept) == 0 && len(unplaced) == 0 {
		out.Note = "Nothing on this switch matches. It forgets a station that has been silent for a few minutes; an IP address is only known through the ARP cache of a router that is granted."
	}
	if after := strings.TrimSpace(in.After); after != "" {
		i := slices.IndexFunc(kept, func(p port) bool { return strconv.Itoa(p.IfIndex) == after })
		if i < 0 {
			return out, errors.New("the port the previous page ended on is gone: start again without after")
		}
		kept = kept[i+1:]
	}
	more, size := false, 0
	for i, p := range kept {
		if size += sizeOf(p); size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Ports = append(out.Ports, p)
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(out.Ports[len(out.Ports)-1].IfIndex) })
	return out, nil
}

// portOf is a port as it is given, and whether it is one of those looked for:
// itself, its neighbour, or a station behind it, which is then the only one
// given.
func portOf(p portmap.Port, find string) (port, bool) {
	out := port{Name: cut(p.Name, 200), Alias: cut(p.Alias, 200), IfIndex: p.IfIndex, Up: p.Up, SpeedMbps: p.SpeedMbps, VLAN: p.VLAN, Uplink: p.Uplink}
	if out.Name == "" {
		out.Name = cut(p.Descr, 200)
	}
	itself := find == "" || holds(find, p.Name, p.Descr, p.Alias)
	if n := p.Neighbour; n != nil {
		out.Neighbour = &neighbour{Name: cut(n.Name, 200), Port: cut(n.Port, 200), Address: n.Address, Kind: n.Kind, Descr: cut(n.Descr, 200), Protocol: n.Protocol}
		itself = itself || holds(find, n.Name, n.Address) || sameMAC(find, n.Chassis)
	}
	stations, found := stationsOf(p.Stations, find)
	if itself {
		stations, _ = stationsOf(p.Stations, "")
	}
	out.Stations = stations[:min(len(stations), portStations)]
	out.More = len(stations) - len(out.Stations)
	return out, itself || found
}

// stationsOf are the stations looked for, and whether there is any.
func stationsOf(all []portmap.Station, find string) ([]station, bool) {
	var out []station
	for _, s := range all {
		if find != "" && !sameMAC(find, s.MAC) && !slices.ContainsFunc(s.IPs, func(ip string) bool { return strings.EqualFold(ip, strings.TrimSpace(find)) }) && !holds(find, s.Names...) {
			continue
		}
		line := station{MAC: s.MAC, VLAN: s.VLAN, IPs: s.IPs}
		for _, n := range s.Names {
			line.Names = append(line.Names, cut(n, 200))
		}
		out = append(out, line)
	}
	return out, len(out) > 0
}

func holds(find string, in ...string) bool {
	find = strings.ToLower(strings.TrimSpace(find))
	return slices.ContainsFunc(in, func(s string) bool { return s != "" && strings.Contains(strings.ToLower(s), find) })
}

// sameMAC compares two MAC addresses however each is written: 00:1b:…, 001b.…,
// 00-1B-….
func sameMAC(a, b string) bool {
	digits := func(s string) string {
		s = strings.NewReplacer(":", "", "-", "", ".", "", " ", "").Replace(strings.ToLower(s))
		if len(s) != 12 || strings.Trim(s, "0123456789abcdef") != "" {
			return ""
		}
		return s
	}
	x := digits(a)
	return x != "" && x == digits(b)
}

func warned(all []string) []string {
	var out []string
	for _, w := range all[:min(len(all), 20)] {
		out = append(out, cut(w, 300))
	}
	return out
}

func (t tools) topology(ctx context.Context, in topologyIn) (topologyOut, error) {
	out := topologyOut{Devices: []node{}, Links: []link{}}
	g, at, err := t.r.Topology(ctx, in.Targets, in.Fresh)
	if err != nil {
		return out, err
	}
	out.Read, out.Warnings = stamp(at.Truncate(time.Second)), warned(g.Warnings)
	names := nodeNames(g.Nodes)
	for i, n := range g.Nodes {
		if i == mapNodes {
			out.MoreNodes = len(g.Nodes) - mapNodes
			break
		}
		out.Devices = append(out.Devices, node{Name: names[n.ID], Address: n.Address, Kind: n.Kind, Vendor: n.Vendor, Descr: cut(n.Descr, 120), Read: n.Managed})
	}
	for i, l := range g.Links {
		if i == mapLinks {
			out.MoreLinks = len(g.Links) - mapLinks
			break
		}
		out.Links = append(out.Links, link{From: names[l.A], FromPort: cut(l.APort, 100), To: names[l.B], ToPort: cut(l.BPort, 100), Protocol: l.Protocol, Both: l.Both})
	}
	return out, nil
}

// nodeNames is what each device is called, by its ID: its name, with its
// address or its ID when another device has the same one.
func nodeNames(nodes []topology.Node) map[string]string {
	count := map[string]int{}
	for _, n := range nodes {
		count[n.Name]++
	}
	out := map[string]string{}
	for _, n := range nodes {
		name := cut(n.Name, 200)
		if n.Name == "" || count[n.Name] > 1 {
			other := n.Address
			if other == "" {
				other = n.ID
			}
			name = strings.TrimSpace(name + " (" + cut(other, 200) + ")")
		}
		out[n.ID] = name
	}
	return out
}
