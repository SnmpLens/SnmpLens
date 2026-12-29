package native

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// A plan is a map a person drew of a network that is not there yet
// (design/planned-map.md). It is one of the maps for all that draws them, and nothing
// that asks a device knows of it: its devices are written here, not read from a network.

// plansKey is the document of the plans, a field each. They are not in the maps' own,
// which a version from before them writes again without what it does not know.
const plansKey = "snmplens_native_plans"

const (
	maxPlans       = 64
	maxPlanDevices = 500
	maxPlanCables  = 1500
	// maxPlanID bounds the IDs, which others may have written.
	maxPlanID = 40
)

// The kinds a device can be drawn as: those of the maps, and one no device says it is.
const kindFirewall = "firewall"

var planKinds = []string{"switch", "router", kindFirewall, "ap", "host", "phone", "printer", "ups", ""}

// What a cable is made of, "" for one nobody said.
const mediumRadio = "wireless"

var planMedia = []string{"", string(layers.Copper), string(layers.Fibre), mediumRadio}

type netPlan struct {
	// Made is when it was begun, in milliseconds: the plans are listed in that order.
	Made    int64        `json:"made,omitempty"`
	Devices []planDevice `json:"devices,omitempty"`
	Cables  []planCable  `json:"cables,omitempty"`

	// at is where each is in its list, by its ID, when it still is: they are looked for
	// several times each at every frame.
	at map[string]int
}

// planDevice is a device of a plan. Nothing of how it is asked is in it.
type planDevice struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`
	// Target is the address of the target it is, one that was there or, when it was
	// Created, one that was made from the plan.
	Target  string `json:"target,omitempty"`
	Created bool   `json:"created,omitempty"`
	// There is a device that is in place already and that nothing asks.
	There bool `json:"there,omitempty"`

	Place app.TargetPlace `json:"place,omitzero"`
	// Group is the ID of the group its target is to be in.
	Group   string `json:"group,omitempty"`
	Vendor  string `json:"vendor,omitempty"`
	Model   string `json:"model,omitempty"`
	Address string `json:"address,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
	VLAN    string `json:"vlan,omitempty"`
}

type planCable struct {
	ID    string `json:"id"`
	A     string `json:"a"`
	B     string `json:"b"`
	APort string `json:"aPort,omitempty"`
	BPort string `json:"bPort,omitempty"`
	Media string `json:"media,omitempty"`
	// There is one that is in place already.
	There bool   `json:"there,omitempty"`
	Notes string `json:"notes,omitempty"`
}

// newPlanID is an ID nobody else has given: two people may draw at the same time.
func newPlanID() string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw) // it does not fail
	return "p" + hex.EncodeToString(raw)
}

func (n *netPlan) clone() *netPlan {
	return &netPlan{Made: n.Made, Devices: slices.Clone(n.Devices), Cables: slices.Clone(n.Cables)}
}

// device is one of its devices, nil when it has none by that ID, or is no plan.
func (n *netPlan) device(id string) *planDevice {
	if n == nil || id == "" {
		return nil
	}
	if i, ok := n.at[id]; ok && i < len(n.Devices) && n.Devices[i].ID == id {
		return &n.Devices[i]
	}
	if i := slices.IndexFunc(n.Devices, func(d planDevice) bool { return d.ID == id }); i >= 0 {
		n.keepAt(id, i)
		return &n.Devices[i]
	}
	return nil
}

func (n *netPlan) cable(id string) *planCable {
	if n == nil || id == "" {
		return nil
	}
	if i, ok := n.at[id]; ok && i < len(n.Cables) && n.Cables[i].ID == id {
		return &n.Cables[i]
	}
	if i := slices.IndexFunc(n.Cables, func(c planCable) bool { return c.ID == id }); i >= 0 {
		n.keepAt(id, i)
		return &n.Cables[i]
	}
	return nil
}

func (n *netPlan) keepAt(id string, i int) {
	if n.at == nil {
		n.at = map[string]int{}
	}
	n.at[id] = i
}

// planText is a field of a plan as it is kept: on one line, and no longer than a field
// of a target's place.
func planText(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	return cutRunesTo(s, app.MaxPlaceField)
}

func planNotes(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	return cutRunesTo(s, app.MaxPlaceNotes)
}

func cutRunesTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// tidy is a device as it is kept.
func (d planDevice) tidy() planDevice {
	at := &d.Place
	for _, f := range []*string{&d.Name, &d.Target, &d.Group, &d.Vendor, &d.Model, &d.Address, &d.Subnet, &d.VLAN,
		&at.Site, &at.Building, &at.Floor, &at.Room, &at.Rack, &at.Unit} {
		*f = planText(*f)
	}
	at.Notes = planNotes(at.Notes)
	if !slices.Contains(planKinds, d.Kind) {
		d.Kind = ""
	}
	if d.Target == "" {
		d.Created = false
	}
	return d
}

func (c planCable) tidy() planCable {
	c.APort, c.BPort, c.Notes = planText(c.APort), planText(c.BPort), planNotes(c.Notes)
	if !slices.Contains(planMedia, c.Media) {
		c.Media = ""
	}
	return c
}

// readPlans reads the document of the plans, in the order they were begun. What is out
// of bounds is taken as absent, as in the maps'.
func readPlans(raw string) []*netMap {
	var fields map[string]json.RawMessage
	if raw == "" || json.Unmarshal([]byte(raw), &fields) != nil {
		return nil
	}
	var out []*netMap
	for id, raw := range fields {
		var was netMap
		if len(id) > maxPlanID || !strings.HasPrefix(id, "p") || json.Unmarshal(raw, &was) != nil || was.Plan == nil {
			continue
		}
		// Of a map, what a plan has.
		m := &netMap{ID: id, Name: cutName(was.Name), Group: was.Group, Shape: was.Shape, Picture: was.Picture, Plan: was.Plan.tidy()}
		if !slices.Contains(mapGatherings, m.Group) {
			m.Group = byNetwork
		}
		if !slices.Contains(mapShapes, m.Shape) {
			m.Shape = shapeOrganic
		}
		m.W, m.H, m.Spots = readSpots(was.W, was.H, was.Spots, false)
		maps.DeleteFunc(m.Spots, func(id string, _ mapSpot) bool { return m.Plan.device(id) == nil })
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b *netMap) int { return cmp.Or(cmp.Compare(a.Plan.Made, b.Plan.Made), cmp.Compare(a.ID, b.ID)) })
	return out[:min(len(out), maxPlans)]
}

// tidy is a plan as it was written, less what cannot be of it.
func (n *netPlan) tidy() *netPlan {
	out := &netPlan{Made: max(n.Made, 0)}
	is := map[string]bool{}
	for _, d := range n.Devices {
		if d.ID == "" || len(d.ID) > maxPlanID || is[d.ID] || len(out.Devices) == maxPlanDevices {
			continue
		}
		is[d.ID] = true
		out.Devices = append(out.Devices, d.tidy())
	}
	drawn := map[string]bool{}
	for _, c := range n.Cables {
		// One whose device somebody else has just taken away goes with it.
		if c.ID == "" || len(c.ID) > maxPlanID || drawn[c.ID] || !is[c.A] || !is[c.B] || c.A == c.B || len(out.Cables) == maxPlanCables {
			continue
		}
		drawn[c.ID] = true
		out.Cables = append(out.Cables, c.tidy())
	}
	return out
}

// readAllMaps are the maps, then the plans, and what is written as each of the two
// documents.
func readAllMaps(arranged, plans string) netMaps {
	doc := readNetMaps(arranged)
	doc.Maps = append(doc.Maps, readPlans(plans)...)
	return doc
}

// readFrom takes the documents the maps were read from.
func (p *mapsState) readFrom(doc netMaps, text, plans string) {
	p.text, p.planText = text, plans
	_, p.planWas, _ = doc.texts()
}

// texts are the two documents of the maps.
func (d netMaps) texts() (arranged, plans string, err error) {
	drawn := map[string]*netMap{}
	read := make([]*netMap, 0, len(d.Maps))
	for _, m := range d.Maps {
		if m.Plan != nil {
			drawn[m.ID] = m
		} else {
			read = append(read, m)
		}
	}
	d.Maps = read
	raw, err := json.Marshal(d)
	if err != nil {
		return "", "", err
	}
	if len(drawn) == 0 {
		return string(raw), "", nil
	}
	all, err := json.Marshal(drawn)
	return string(raw), string(all), err
}

// plans says how many of the maps are plans, and readMapsCount how many are not.
func (p *mapsState) plans() int {
	n := 0
	for _, m := range p.doc.Maps {
		if m.Plan != nil {
			n++
		}
	}
	return n
}

func (p *mapsState) readMapsCount() int { return len(p.doc.Maps) - p.plans() }

// planned says that the map shown is a plan.
func (p *mapsState) planned() bool { return p.shown().Plan != nil }

// addMap lists a map after the others, before the plans.
func (p *mapsState) addMap(m *netMap) { p.doc.Maps = slices.Insert(p.doc.Maps, p.readMapsCount(), m) }

// listed says that the target a device of a plan refers to is one still.
func (p *topoPage) listed(d *planDevice) bool {
	if d.Target == "" {
		return false
	}
	_, is := p.book.in[d.Target]
	return is
}

// referTo has the plans follow a target whose address was changed.
func (p *topoPage) referTo(from, to string) {
	for _, m := range p.doc.Maps {
		if m.Plan == nil {
			continue
		}
		for i := range m.Plan.Devices {
			d := &m.Plan.Devices[i]
			if d.Target != from {
				continue
			}
			if d.Target = to; d.Created {
				d.Address = to
			}
			p.plan.forget(m.ID) // a step back would name the address of before
			p.stale = true
			p.touch(0)
		}
	}
}

// planState is how a device of a plan is drawn.
func (p *topoPage) planState(d *planDevice) mapState {
	switch {
	case d.Created && p.listed(d):
		return mapCreated
	case d.There, d.Target != "" && !d.Created:
		return mapExisting
	}
	return mapPlanned
}

// planName is what a device of a plan is called: its target's name when it was there
// before the plan, and what the plan says otherwise.
func (p *topoPage) planName(d *planDevice) string {
	if d.Target != "" && !d.Created {
		return cmp.Or(p.book.labels[d.Target], d.Name, p.sysNameAt(d.Target), d.Target)
	}
	return cmp.Or(d.Name, d.Address)
}

func (p *topoPage) sysNameAt(address string) string {
	if k := p.seen[address]; k != nil {
		return k.Name
	}
	return ""
}

// planAt is where a device of a plan is: where its target is, when it was there
// before, or what the plan says.
func (p *topoPage) planAt(d *planDevice) topology.Place {
	if d.Target != "" && !d.Created && p.listed(d) {
		return p.book.places[d.Target]
	}
	return d.Place.OnMap()
}

func (p *topoPage) planGroup(d *planDevice) string {
	if p.listed(d) {
		return p.book.in[d.Target]
	}
	return d.Group
}

// drawPlan draws a plan: its devices and its cables, as a map has them.
func (p *topoPage) drawPlan(m *netMap) topology.Graph {
	g := topology.Graph{}
	for i := range m.Plan.Devices {
		d := &m.Plan.Devices[i]
		g.Nodes = append(g.Nodes, topology.Node{ID: d.ID, Name: p.planName(d), Address: cmp.Or(d.Target, d.Address), Kind: d.Kind, Managed: true, Vendor: d.Vendor})
	}
	for _, c := range m.Plan.Cables {
		g.Links = append(g.Links, topology.Link{A: c.A, APort: c.APort, B: c.B, BPort: c.BPort, Both: true, Key: c.ID,
			Cable: &topology.Cable{Medium: layers.Medium(c.Media)}})
	}
	return g
}

// planNets sorts the devices of a plan by the subnets that are written: one written on
// a device, or the narrowest one its address is in.
func (p *topoPage) planNets(m *netMap) {
	p.nets, p.onNets = nil, map[string][]string{}
	p.netAt, p.netOf = map[string]*topology.Network{}, map[string]string{}
	var known []netip.Prefix
	for i := range m.Plan.Devices {
		if net, err := netip.ParsePrefix(strings.ReplaceAll(m.Plan.Devices[i].Subnet, " ", "")); err == nil {
			known = append(known, net.Masked())
		}
	}
	slices.SortStableFunc(known, func(a, b netip.Prefix) int { return b.Bits() - a.Bits() })
	at := map[string]int{}
	for i := range m.Plan.Devices {
		d := &m.Plan.Devices[i]
		key := d.Subnet
		if net, err := netip.ParsePrefix(strings.ReplaceAll(key, " ", "")); err == nil {
			key = net.Masked().String()
		} else if ip, err := netip.ParseAddr(cmp.Or(d.Target, d.Address)); key == "" && err == nil {
			if j := slices.IndexFunc(known, func(n netip.Prefix) bool { return n.Contains(ip.Unmap()) }); j >= 0 {
				key = known[j].String()
			}
		}
		if key == "" || strings.HasPrefix(key, "@") { // which another gathering begins with
			continue
		}
		j, ok := at[key]
		if !ok {
			j = len(p.nets)
			at[key] = j
			p.nets = append(p.nets, topology.Network{Prefix: key})
		}
		p.nets[j].Nodes = append(p.nets[j].Nodes, d.ID)
		p.netOf[d.ID], p.onNets[d.ID] = key, []string{key}
	}
	for i := range p.nets {
		p.netAt[p.nets[i].Prefix] = &p.nets[i]
	}
}

// wrote is what a plan says of each of its devices.
func (p *topoPage) wrote(m *netMap, of func(d *planDevice) string) map[string]string {
	out := make(map[string]string, len(m.Plan.Devices))
	for i := range m.Plan.Devices {
		if s := strings.TrimSpace(of(&m.Plan.Devices[i])); s != "" {
			out[m.Plan.Devices[i].ID] = s
		}
	}
	return out
}

// planVLAN is a VLAN as the groups are known by it: its number, or what was written.
func planVLAN(d *planDevice) string {
	if n, err := strconv.Atoi(strings.TrimSpace(d.VLAN)); err == nil && n > 0 {
		return strconv.Itoa(n)
	}
	return strings.ToLower(d.VLAN)
}

// redrawPlan is redraw for a plan. None of what a map keeps of its devices' answers is
// of it.
func (p *topoPage) redrawPlan(m *netMap) {
	g := p.drawPlan(m)
	p.addresses, p.asked, p.was = map[string][]string{}, map[string][]string{}, map[string][]string{}
	p.part, p.everyone, p.partAsks = nil, nil, nil
	p.vlans, p.trees, p.treeSaid, p.routing, p.speak, p.shared, p.served, p.services = nil, nil, nil, nil, nil, nil, nil, nil
	p.plugged.found, p.plugged.on = nil, nil
	p.only, p.opened = nil, nil
	p.planNets(m)
	p.entire, p.drawings = &g, p.drawings+1
	p.rank(&g)
	for _, n := range g.Nodes {
		if n.Kind == kindFirewall {
			p.core[n.ID] = true // others hang from it, as from a router
		}
	}
	p.gather(&g, &g, m.Group)
	p.tintNets()
	p.graph = p.sift(&g)
	p.findSpot()
	p.lanes = lanesOf(p.graph.Links)
	p.spread()
	p.rings = nil
	p.findCuts()
	p.fresh, p.flow.stale = true, true
	p.layTrace()
}
