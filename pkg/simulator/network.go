package simulator

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
)

// A generated network (design/simulated-network.md): as many devices as asked,
// on as many sites, already cabled to each other. It is what a map, a target
// list or a storm of alerts is tried on, where devices made one by one are a
// bench. What it makes are ordinary devices and ordinary cables: each can be
// opened, changed, stopped or unplugged like one made by hand.

// The bounds of a generated network.
const (
	MinNetworkDevices = 10
	MaxNetworkDevices = 500
	MaxNetworkSites   = 12
	// minSiteDevices is the smallest site: its router, its core switch and
	// three devices. maxSiteDevices is what a site's subnets have addresses for.
	minSiteDevices = 5
	maxSiteDevices = 200
	// perSwitch is how many devices an access switch is given.
	perSwitch = 16
)

// NetworkSpec is the network to make.
type NetworkSpec struct {
	Name    string
	Devices int
	Sites   int
	// Quiet leaves some of the devices without LLDP and CDP, as many are:
	// printers, UPSes, sensors, storage.
	Quiet bool
	// Outages has one device in ten stop answering now and then, and something
	// wrong with a few of the cables: one in half duplex, one at 100 Mbit/s, and a
	// VLAN that does not go through. One of its switches asks the time of a server
	// that is no more.
	Outages bool
	// VPN joins some of the sites to the head office by an IPsec tunnel: some of
	// them by nothing else, others beside their cable.
	VPN bool
	// Free are the sites of the bench nobody is at, and Taken the names of the
	// devices there are: no site is named as one of theirs.
	Free  []int
	Taken []string
	// Seed draws the rest: the same one draws the same network.
	Seed uint64
}

// NetworkSite is one site of a network: a city, and its place on the bench.
type NetworkSite struct {
	Name string
	Site int
}

// Network is what was made. Its devices have an ID and an engine, and are yet
// to be given an address, a community and what they send.
type Network struct {
	Devices []Device
	Links   []Link
	Sites   []NetworkSite
}

// cities name the sites, the first being the head office's.
var cities = []string{
	"Paris", "Berlin", "Madrid", "London", "Rome", "Vienna", "Oslo", "Lisbon", "Dublin", "Prague", "Zurich", "Warsaw",
	"Lyon", "Hamburg", "Seville", "Leeds", "Milan", "Graz", "Bergen", "Porto", "Cork", "Brno", "Geneva", "Gdansk",
	"Nantes", "Munich", "Valencia", "Bristol", "Turin", "Linz", "Malmo", "Braga", "Galway", "Ostrava", "Basel", "Krakow",
	"Lille", "Cologne", "Bilbao", "Glasgow", "Naples", "Salzburg", "Aarhus", "Faro", "Limerick", "Pilsen", "Bern", "Poznan",
}

// NetworkSites is how many sites a network of that many devices has when asked
// for sites: enough that each has addresses for its devices, and no more than
// they can fill.
func NetworkSites(devices, sites int) int {
	least := (devices + maxSiteDevices - 1) / maxSiteDevices
	return max(least, 1, min(sites, MaxNetworkSites, devices/minSiteDevices))
}

// What stands at a desk, in a ceiling or in a cupboard, in the order it is
// handed out: about a third telephones, an access point in six.
var edgeDevices = []string{
	"ip-phone", "unifi-u6-pro", "hp-laserjet", "ip-phone", "linux-server", "ip-phone", "apc-smart-ups", "unifi-u6-pro",
	"ip-phone", "environment-probe", "windows-server", "ip-phone", "hp-laserjet", "unifi-u6-pro", "ip-phone", "synology-nas",
	"ip-phone", "environment-probe",
}

// What stands beside a site's core switch.
var roomDevices = []string{
	"linux-server", "apc-smart-ups", "windows-server", "synology-nas", "dell-idrac9", "apc-rack-pdu", "linux-server",
	"environment-probe", "windows-server", "linux-server",
}

// networkNames are what a device of each model is called, after its site's name.
var networkNames = map[string]string{
	"fortigate-60f": "fw", "cisco-isr-4331": "rtr", "cisco-catalyst-9300": "core", "cisco-catalyst-24": "sw", "aruba-2930f-24": "sw",
	"ip-phone": "phone", "unifi-u6-pro": "ap", "hp-laserjet": "printer", "linux-server": "srv", "windows-server": "win",
	"apc-smart-ups": "ups", "apc-rack-pdu": "pdu", "environment-probe": "probe", "synology-nas": "nas", "dell-idrac9": "idrac",
}

// quietModels are the devices that say nothing to their neighbours, where a
// network has such.
var quietModels = []string{"hp-laserjet", "apc-smart-ups", "apc-rack-pdu", "environment-probe", "synology-nas", "dell-idrac9"}

// networkPorts is where the cable goes into a device whose port is not "eth0".
var networkPorts = map[string]string{"windows-server": "ethernet_32768", "hp-laserjet": "HP ETHERNET MULTI-ENVIRONMENT"}

// GenerateNetwork makes the devices of a network and the cables between them.
//
// Each site has a router and a core switch, the head office's a firewall, and a
// large one has a second router for when the first one falls. The
// other sites' routers are cabled to the head office's core, beside their port to
// the Internet, or joined to its firewall through it. A small site has
// its devices on the core; a larger one has access switches, some of them behind
// another, one of them on two cables that work as one, and a second way to one
// more that the spanning tree keeps closed.
func GenerateNetwork(spec NetworkSpec) (Network, error) {
	if spec.Devices < MinNetworkDevices || spec.Devices > MaxNetworkDevices {
		return Network{}, fmt.Errorf("a network has %d to %d devices", MinNetworkDevices, MaxNetworkDevices)
	}
	sites := NetworkSites(spec.Devices, spec.Sites)
	if len(spec.Free) < sites {
		return Network{}, errors.New("there is no site left on the bench: delete a network first")
	}
	g := &generator{spec: spec, rand: rand.New(rand.NewPCG(spec.Seed, 0x5e7)), used: map[LinkEnd]bool{}}
	names := slices.DeleteFunc(slices.Clone(cities), func(c string) bool {
		return slices.ContainsFunc(spec.Taken, func(name string) bool { return strings.HasPrefix(name, Slug(c, "")+"-") })
	})
	for i := len(names); i < sites; i++ {
		names = append(names, fmt.Sprintf("Site %d", spec.Free[i]))
	}
	var office string // the head office's core switch
	for i, n := range g.sizes(sites) {
		s := NetworkSite{Name: names[i], Site: spec.Free[i]}
		g.out.Sites = append(g.out.Sites, s)
		g.at, g.counts = s, map[string]int{}
		if i == 0 {
			office = g.site("fortigate-60f", n, sites-1)
			continue
		}
		g.site("cisco-isr-4331", n, 0)
		router := &g.out.Devices[len(g.out.Devices)-n]
		if spec.VPN && i%3 != 0 {
			g.out.Devices[0].VPN, router.VPN = VPNHub, VPNSite
			if i%3 == 1 {
				continue // by the tunnel alone
			}
			// Beside a cable, one that is down is seen by nobody.
			if spec.Outages && i == 2 {
				router.VPN = VPNDown
			}
		}
		// The last of several does not agree with the others on how long a packet
		// may be.
		l := g.cable(LinkEnd{router.ID, "Gi0/0/2"}, g.corePort(office))
		if spec.Outages && router.VPN == "" && i == sites-1 && sites > 2 {
			l.Fault = CableMTU
		}
	}
	if g.err != nil {
		return Network{}, g.err
	}
	if spec.Outages {
		g.outages()
	}
	return g.out, nil
}

type generator struct {
	spec NetworkSpec
	rand *rand.Rand
	out  Network
	used map[LinkEnd]bool
	err  error
	// at is the site being made, and counts how many of each it has.
	at     NetworkSite
	counts map[string]int
}

// sizes shares the devices out: the head office has more than the others, which
// are not all alike.
func (g *generator) sizes(sites int) []int {
	weights, sum := make([]float64, sites), 0.0
	for i := range weights {
		weights[i] = 0.6 + 0.8*g.rand.Float64()
		if i == 0 {
			weights[i] = 2.4
		}
		sum += weights[i]
	}
	out, left := make([]int, sites), g.spec.Devices
	for i := range out {
		out[i] = min(max(int(weights[i]/sum*float64(g.spec.Devices)), minSiteDevices), maxSiteDevices)
		left -= out[i]
	}
	// What the rounding left over, or took too much of.
	for i := 0; left != 0; i = (i + 1) % sites {
		switch {
		case left > 0 && out[i] < maxSiteDevices:
			out[i]++
			left--
		case left < 0 && out[i] > minSiteDevices:
			out[i]--
			left++
		}
	}
	return out
}

// device makes one, and returns its ID.
func (g *generator) device(model, where string) string {
	d := Device{ID: NewDeviceID(), Model: model, Network: g.spec.Name, Site: g.at.Site, Location: g.at.Name + ", " + where}
	kind := networkNames[model]
	g.counts[kind]++
	d.Name = Slug(g.at.Name, "site") + "-" + kind
	if kind != "core" && kind != "rtr" && kind != "fw" || g.counts[kind] > 1 {
		d.Name += fmt.Sprintf("-%d", g.counts[kind])
	}
	d.Quiet = g.spec.Quiet && slices.Contains(quietModels, model)
	engine, err := NewEngineID(model, d.ID)
	g.err = cmp.Or(g.err, err)
	d.EngineID = engine
	g.out.Devices = append(g.out.Devices, d)
	return d.ID
}

func (g *generator) cable(a, b LinkEnd) *Link {
	for _, end := range []LinkEnd{a, b} {
		if end.Port == "" || g.used[end] {
			g.err = cmp.Or(g.err, fmt.Errorf("the network does not fit: no port left for %s", end.Port))
			return &Link{}
		}
	}
	g.used[a], g.used[b] = true, true
	g.out.Links = append(g.out.Links, Link{ID: NewLinkID(), A: a, B: b})
	return &g.out.Links[len(g.out.Links)-1]
}

// free is the first port of a device nothing is in, of those named.
func (g *generator) free(device string, ports ...string) LinkEnd {
	for _, p := range ports {
		if end := (LinkEnd{device, p}); !g.used[end] {
			return end
		}
	}
	return LinkEnd{Device: device}
}

// numbered are the ports named by a prefix and the numbers from..to.
func numbered(prefix string, from, to int) []string {
	var out []string
	for i := from; i <= to; i++ {
		out = append(out, fmt.Sprintf("%s%d", prefix, i))
	}
	return out
}

// corePort is a port left on a core switch: the front ones the servers do not
// have, then an uplink.
func (g *generator) corePort(core string) LinkEnd {
	return g.free(core, slices.Concat(numbered("Gi1/0/", 5, 24), numbered("Te1/1/", 2, 4), numbered("Gi1/0/", 1, 4))...)
}

// portOf is where the cable goes into a device at the end of the line.
func portOf(model string) string { return cmp.Or(networkPorts[model], "eth0") }

// twoRouters is how many devices a site has for its router to have another beside
// it.
const twoRouters = 30

// site makes one of n devices, keeping ports of its core for routers, and
// returns its core switch.
func (g *generator) site(edge string, n, routers int) string {
	// What carries the site is in one rack, and what stands beside it in another.
	router := g.device(edge, "network room, rack 1, U42")
	core := g.device("cisco-catalyst-9300", "network room, rack 1, U40")
	lan := "Gi0/0/1"
	if edge == "fortigate-60f" {
		lan = "internal"
	}
	g.cable(LinkEnd{router, lan}, LinkEnd{core, "Te1/1/1"})
	left := n - 2
	if edge == "cisco-isr-4331" && n >= twoRouters {
		// Beside the first one, on a port of the network's own VLAN.
		g.cable(LinkEnd{g.device(edge, "network room, rack 1, U38"), lan}, LinkEnd{core, "Te1/1/2"})
		left, routers = left-1, routers+1
	}

	room := min(max(left/9, 1), len(roomDevices))
	for i := range room {
		id := g.device(roomDevices[i], fmt.Sprintf("network room, rack 2, U%d", 40-3*i))
		at := g.free(core, numbered("Gi1/0/", 1, 4)...)
		if at.Port == "" {
			at = g.corePort(core)
		}
		g.cable(LinkEnd{id, portOf(roomDevices[i])}, at)
	}
	left -= room

	next := g.rand.IntN(len(edgeDevices))
	place := func(where string, at func(model string) LinkEnd) (string, *Link) {
		model := edgeDevices[next%len(edgeDevices)]
		next++
		id := g.device(model, where)
		return model, g.cable(LinkEnd{id, portOf(model)}, at(model))
	}
	const onCore = 12
	if left <= onCore {
		for range left {
			place("office", func(string) LinkEnd { return g.corePort(core) })
		}
		return core
	}

	// Access switches: on the core while it has ports, and one in four behind
	// the one before it.
	switches := (left + perSwitch) / (perSwitch + 1)
	spare := 24 + 3 - max(room, 4) - routers
	left -= switches
	// What is left once each has its cable to the core is for a second one.
	second := spare - (switches - switches/4)
	toCore := func() LinkEnd {
		return g.free(core, slices.Concat(numbered("Te1/1/", 2, 4), numbered("Gi1/0/", 5, 24))...)
	}
	type access struct{ id, model string }
	var made []access
	for i := range switches {
		model := "cisco-catalyst-24"
		if i%3 == 1 {
			model = "aruba-2930f-24"
		}
		id := g.device(model, fmt.Sprintf("floor %d, network cupboard", i+1))
		up := LinkEnd{id, uplinkOf(model)}
		if behind := i % 4; behind == 3 || spare == 0 {
			// The first switch with nothing behind it.
			for _, a := range made {
				if at := (LinkEnd{a.id, downlinkOf(a.model)}); !g.used[at] {
					g.cable(up, at)
					break
				}
			}
		} else {
			l := g.cable(up, toCore())
			spare--
			switch {
			case i == 1 && second > 0:
				l.Bundle = true
				g.cable(LinkEnd{id, "27"}, toCore()).Bundle = true
				spare, second = spare-1, second-1
			case i == 0 && g.spec.Outages && switches > 1:
				l.Fault = CableCut
			case i == 2 && g.spec.Outages:
				l.Fault = CableSlow
			}
		}
		made = append(made, access{id, model})
	}
	switch {
	case switches > 3 && second > 0:
		g.cable(LinkEnd{made[3].id, downlinkOf(made[3].model)}, toCore())
	case switches == 2 || switches == 3:
		g.cable(LinkEnd{made[0].id, downlinkOf(made[0].model)}, LinkEnd{made[1].id, downlinkOf(made[1].model)})
	}
	worn := !g.spec.Outages
	for i := range left {
		on := made[i%len(made)]
		model, l := place(fmt.Sprintf("floor %d", i%len(made)+1), func(model string) LinkEnd { return g.accessPort(on.id, on.model, model) })
		if !worn && (model == "linux-server" || model == "windows-server") {
			l.Fault, worn = CableHalf, true
		}
	}
	return core
}

func uplinkOf(model string) string {
	if model == "aruba-2930f-24" {
		return "25"
	}
	return "Gi0/1"
}

func downlinkOf(model string) string {
	if model == "aruba-2930f-24" {
		return "26"
	}
	return "Gi0/2"
}

// accessPort is the port of an access switch a device goes into: a telephone on
// the voice ports where there are some, a printer on those of its VLAN.
func (g *generator) accessPort(id, on, model string) LinkEnd {
	if on == "aruba-2930f-24" {
		users, voice := numbered("", 1, arubaVoice-1), numbered("", arubaVoice, 24)
		if model == "ip-phone" {
			return g.free(id, slices.Concat(voice, users)...)
		}
		return g.free(id, slices.Concat(users, voice)...)
	}
	users, printers := numbered("Fa0/", 1, 22), numbered("Fa0/", 23, 24)
	if model == "hp-laserjet" {
		return g.free(id, slices.Concat(printers, users)...)
	}
	return g.free(id, slices.Concat(users, printers)...)
}

// outages has one device in ten stop answering now and then: never a router
// or a core switch, which would take their site with them.
func (g *generator) outages() {
	for i := len(g.out.Devices) - 1; i > 0; i-- {
		if g.out.Devices[i].Model == "cisco-catalyst-24" {
			g.out.Devices[i].Old = true
			break
		}
	}
	for i := range g.out.Devices {
		d := &g.out.Devices[i]
		if d.Model == "cisco-catalyst-9300" || d.Model == "cisco-isr-4331" || d.Model == "fortigate-60f" {
			continue
		}
		if i%10 == 7 {
			d.Faults.OutageSec, d.Faults.OutageEverySec = 90+30*g.rand.IntN(4), 60*(15+g.rand.IntN(31))
		}
	}
}
