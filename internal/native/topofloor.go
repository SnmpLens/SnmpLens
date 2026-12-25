package native

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"gioui.org/layout"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// Where in its site a device is: three more things a map is gathered by, each finer
// than the one before. A rack is drawn as one, its devices from the top down.
const (
	byFloor = "floor"
	byRoom  = "room"
	byRack  = "rack"
)

// byPlaces are the ways to gather a map by where things are, the finest last.
var byPlaces = []string{bySite, byFloor, byRoom, byRack}

var placeLevels = map[string]topology.PlaceLevel{byFloor: topology.ByFloor, byRoom: topology.ByRoom, byRack: topology.ByRack}

// ofBook says that a map is gathered by what the target list says.
func ofBook(by string) bool { return by == byTargets || slices.Contains(byPlaces, by) }

func writtenPlace(at app.TargetPlace) topology.Place {
	return topology.Place{Site: at.Site, Building: at.Building, Floor: at.Floor, Room: at.Room, Rack: at.Rack, Unit: at.Unit}
}

// placesOf sorts the devices of a map by where they are.
func (p *topoPage) placesOf(g *topology.Graph, level topology.PlaceLevel) ([]topology.PlaceGroup, map[string]topology.SiteOf, map[string]topology.Place) {
	written := map[string]topology.Place{}
	for i := range g.Nodes {
		id := g.Nodes[i].ID
		for _, address := range p.asked[id] {
			if at, ok := p.book.places[address]; ok {
				written[id] = at
				break
			}
		}
	}
	return topology.Places(g, written, level)
}

// gatherPlaces makes the groups of the places that have a device on g, the floors
// of a site one after the other and those nobody says the floor of after them.
func (p *topoPage) gatherPlaces(g, whole *topology.Graph, by string) {
	var found []topology.PlaceGroup
	found, p.sites, p.places = p.placesOf(whole, placeLevels[by])
	on := map[string]bool{}
	for i := range g.Nodes {
		on[g.Nodes[i].ID] = true
	}
	for i := range found {
		o := &found[i]
		if o.Nodes = slices.DeleteFunc(o.Nodes, func(id string) bool { return !on[id] }); len(o.Nodes) == 0 {
			continue
		}
		if by == byRack && !o.Unsaid {
			slices.SortStableFunc(o.Nodes, func(a, b string) int {
				return cmp.Or(p.places[b].TopUnit()-p.places[a].TopUnit(), naturalCompare(p.byID[a].Name, p.byID[b].Name))
			})
		}
		p.groups = append(p.groups, mapGroup{key: mapKey(by, o.Key), guessed: o.Unsaid, nodes: o.Nodes, place: o})
	}
	slices.SortStableFunc(p.groups, func(a, b mapGroup) int {
		for i, key := range a.place.Keys {
			other := b.place.Keys[i]
			if key == other {
				continue
			}
			if key == "" || other == "" {
				return cmp.Compare(len(other), len(key))
			}
			return naturalCompare(key, other)
		}
		return 0
	})
	if len(p.groups) < 2 {
		return
	}
	// What is the same everywhere is not said on each.
	for i := range len(p.groups[0].place.Keys) - 1 {
		same := !slices.ContainsFunc(p.groups, func(o mapGroup) bool { return o.place.Keys[i] != p.groups[0].place.Keys[i] })
		for j := range p.groups {
			p.groups[j].same = append(p.groups[j].same, same)
		}
	}
}

// placeTitle is a place as it is called on the map: "Paris · Floor 2 · Room B2".
func (u *ui) placeTitle(o *mapGroup) string {
	p, tr := &u.network.topo, u.tr
	at := o.place
	site := at.Name
	if at.Around != "" {
		site = tr.T("native.map.around", "name", p.label(at.Around, &u.anon))
	}
	word := func(value, numbered string) string {
		if topology.Numbered(value) {
			return numbered
		}
		return value
	}
	by, _ := cutKey(o.key)
	parts := []string{site, word(at.Place.Building, tr.T("native.map.place.building", "name", at.Place.Building)),
		word(at.Place.Floor, tr.T("native.map.place.floor", "name", at.Place.Floor)),
		word(at.Place.Room, tr.T("native.map.place.room", "name", at.Place.Room)),
		word(at.Place.Rack, tr.T("native.map.place.rack", "name", at.Place.Rack))}[:len(at.Keys)]
	if at.Unsaid {
		parts[len(parts)-1] = map[string]string{byFloor: tr.T("native.map.place.noFloor"), byRoom: tr.T("native.map.place.noRoom"),
			byRack: tr.T("native.map.place.noRack")}[by]
	}
	var out []string
	for i, part := range parts {
		if part != "" && (i >= len(o.same) || !o.same[i]) {
			out = append(out, part)
		}
	}
	return strings.Join(out, " · ")
}

// nothingSaid says that nothing tells the devices of a map from each other by what
// they are gathered by.
func (p *topoPage) nothingSaid() bool {
	return !slices.ContainsFunc(p.groups, func(o mapGroup) bool { return o.place == nil || !o.place.Unsaid })
}

// finer is what the devices of a place are gathered by on a map of their own: the
// next thing that tells some of them from the others, or their networks.
func (p *topoPage) finer(by string, nodes []string) string {
	if by == byRack {
		return by // it is drawn as one
	}
	for _, next := range byPlaces[slices.Index(byPlaces, by)+1:] {
		found, _, _ := p.placesOf(p.all, placeLevels[next])
		groups, said := 0, false
		for _, o := range found {
			if slices.ContainsFunc(o.Nodes, func(id string) bool { return slices.Contains(nodes, id) }) {
				groups, said = groups+1, said || !o.Unsaid
			}
		}
		if said && groups > 1 {
			return next
		}
	}
	return byNetwork
}

// racked has the place of each device in its rack, from the top, on a map gathered
// by rack.
func (p *topoPage) racked() map[string]int {
	if p.shown().Group != byRack {
		return nil
	}
	out := map[string]int{}
	for i := range p.groups {
		if o := &p.groups[i]; o.place != nil && !o.place.Unsaid {
			for n, id := range o.nodes {
				out[id] = n + 1
			}
		}
	}
	return out
}

// rackHigh is how many devices of a rack are in one column: a full one would be
// higher than all the rest of the map.
const rackHigh = 8

// stack puts the devices of a rack under each other, in as many columns as they
// need, and has them stay so.
func (b *block) stack() {
	n := len(b.ids)
	columns := (n + rackHigh - 1) / rackHigh
	high := (n + columns - 1) / columns
	b.at, b.stacked = make([]topoPoint, n), true
	for i := range b.ids {
		b.at[i] = topoPoint{(float64(i/high) - float64(columns-1)/2) * rowStep, (float64(i%high) - float64(high-1)/2) * rowHeight}
		b.r = max(b.r, math.Hypot(b.at[i].X, b.at[i].Y))
	}
	b.r += blockPad
}

// unplaced are the targets of a group nobody says the floor, the room or the rack
// of.
func (p *topoPage) unplaced(o *mapGroup) []string {
	var out []string
	for _, id := range o.nodes {
		for _, address := range p.asked[id] {
			if slices.Contains(p.known, address) {
				out = append(out, address)
				break
			}
		}
	}
	return out
}

// placeNotes say how the devices of a place are known to be there, or that nobody
// says it and where it is written.
func (u *ui) placeNotes(o *mapGroup) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	if !o.place.Unsaid {
		return []layout.Widget{th.Label(12, th.C.Muted, u.knownBy(o)).Wrapped(4).Layout}
	}
	rows := []layout.Widget{th.Label(12, th.C.Muted, tr.T("native.map.place.unsaid")).Wrapped(5).Layout}
	if targets := p.unplaced(o); len(targets) > 0 && !u.anon.on {
		rows = append(rows, func(gtx C) D {
			return th.Tip(&p.siteTip, tr.T("native.map.place.writeHint")).Layout(gtx,
				th.Button(&p.siteWrite, kit.Tertiary, tr.T("native.map.place.write", "count", len(targets))).WithIcon("map-pin").Smaller().Layout)
		})
	}
	return rows
}

// placeOnTargets opens the targets of a group, where their place is written.
func (u *ui) placeOnTargets(key string) {
	o := u.network.topo.groupAt[key]
	if o == nil {
		return
	}
	at := u.network.topo.unplaced(o)
	if len(at) == 0 {
		return
	}
	u.openTargets(true)
	u.openTarget(at[0])
	u.targets.showing = true
	if len(at) > 1 {
		keys := make([]any, len(at))
		for i, a := range at {
			keys[i] = a
		}
		u.targets.table.Tick(keys...)
	}
}
