package native

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"unicode"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// Where the two ends of a cable are, and the map of the place the far one is in:
// whoever goes and looks at it needs the site, the room and the rack beside the
// port, whatever the map is gathered by.

// mapWhere is the place of every device of the network, worked out when one is
// asked for and kept until the network or the target list changes.
type mapWhere struct {
	of     *topology.Graph
	list   *app.TargetBook
	book   mapBook
	sites  map[string]string // the name of the site, where one is said
	places map[string]topology.Place
	// far are the ways to the map a device is on, by the device.
	far map[string]*widget.Clickable
}

// whereIs is where a device is, "Paris · Floor 2 · Room B2 · Rack 3 · U12", "" when
// nothing says it. Whoever is not to know the devices is not told either.
func (u *ui) whereIs(id string) string {
	p := &u.network.topo
	w := &p.where
	if u.anon.on || p.entire == nil {
		return ""
	}
	if list := u.network.book; w.of != p.entire || w.list != list {
		now := p.book
		if list != nil {
			now = bookOf(list)
		}
		if w.of != p.entire || !maps.Equal(now.sites, w.book.sites) || !maps.Equal(now.places, w.book.places) {
			was := p.book
			p.book = now
			found, _, places := p.placesOf(p.entire, topology.ByRack)
			p.book = was
			w.sites, w.places = map[string]string{}, places
			for _, o := range found {
				for _, id := range o.Nodes {
					if o.Around == "" {
						w.sites[id] = o.Name
					}
				}
			}
		}
		w.of, w.list, w.book = p.entire, list, now
	}
	at := w.places[id]
	parts := append([]string{w.sites[id]}, u.placeWords(at)...)
	if at.Rack != "" && at.Unit != "" {
		unit := at.Unit
		if unicode.IsDigit(rune(unit[0])) {
			unit = "U" + unit
		}
		parts = append(parts, unit)
	}
	return joinWords(parts)
}

// placeWritten says that a person wrote where a device is, on its target.
func (p *topoPage) placeWritten(id string) bool {
	b := &p.where.book
	return slices.ContainsFunc(p.asked[id], func(address string) bool {
		_, placed := b.places[address]
		return placed || b.sites[address] != ""
	})
}

// placeWords are the building, the floor, the room and the rack of a place, as they
// are said: "Floor 2", "Server room", "" for what is not.
func (u *ui) placeWords(at topology.Place) []string {
	tr := u.tr
	word := func(value, numbered string) string {
		if topology.Numbered(value) {
			return numbered
		}
		return value
	}
	return []string{word(at.Building, tr.T("native.map.place.building", "name", at.Building)),
		word(at.Floor, tr.T("native.map.place.floor", "name", at.Floor)),
		word(at.Room, tr.T("native.map.place.room", "name", at.Room)),
		word(at.Rack, tr.T("native.map.place.rack", "name", at.Rack))}
}

func joinWords(parts []string) string {
	var out []string
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return strings.Join(out, " · ")
}

// whereLine says where a device is, nil when nothing does.
func (u *ui) whereLine(id string) layout.Widget {
	at := u.whereIs(id)
	if at == "" {
		return nil
	}
	th := u.th
	return func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 1}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "map-pin", 12, th.C.Muted) })
			}),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Flexed(1, th.Label(12, th.C.Muted, at).Wrapped(2).Layout))
	}
}

// endRows is one end of a link: the device, its port and where it is.
func (u *ui) endRows(id, port string) []layout.Widget {
	th := u.th
	row := u.mapDeviceRow(id)
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, row),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Code(12, th.C.Text, cmp.Or(port, "?")).Layout))
	}}
	if line := u.whereLine(id); line != nil {
		rows = append(rows, func(gtx C) D { return layout.Inset{Left: 16, Bottom: 4}.Layout(gtx, line) })
	}
	return rows
}

// farPart is the part of the network a device is in when that is not the one the
// map shown is of: the other end of a cable that leaves it. It is nil for a device
// of the map, and on a map that is no group's.
func (p *topoPage) farPart(id string) (*childPart, *mapGroup) {
	way := p.lineage(p.shown())
	if p.byID[id] == nil || len(p.partHas) != len(way)-1 {
		return nil, nil
	}
	for i, alone := range p.partHas { // the outermost first: a floor of another site is on that site's map
		if alone.kind != aloneNet {
			continue
		}
		if key := alone.of[id]; key != "" && key != alone.id {
			return &childPart{Of: way[i].ID, Kind: partGroup, ID: key}, alone.groups[key]
		}
	}
	return nil, nil
}

// farName is what the map of such a part is called, "" when that is not to be said.
func (u *ui) farPartName(part *childPart, o *mapGroup) string {
	p := &u.network.topo
	if m := p.ownMap(part); m != nil && m.Name != "" {
		return m.Name
	}
	if u.anon.on {
		if by, _ := cutKey(part.ID); by != byNetwork && by != byRole {
			return ""
		}
	} else if given := p.doc.Names[part.ID]; given != "" {
		return given
	}
	return u.groupSaid(part.ID, o)
}

func (u *ui) farWord(part *childPart, o *mapGroup) string {
	if name := u.farPartName(part, o); name != "" {
		return u.tr.T("native.map.openNamed", "map", name)
	}
	return u.tr.T("native.map.ownOpen")
}

// farButton goes to the map of the place a device is in, nil when it is on the one
// shown.
func (u *ui) farButton(id string) layout.Widget {
	p := &u.network.topo
	part, o := p.farPart(id)
	if part == nil {
		return nil
	}
	if p.where.far == nil {
		p.where.far = map[string]*widget.Clickable{}
	}
	return u.th.Button(clickOf(p.where.far, id), kit.Tertiary, u.farWord(part, o)).WithIcon("arrow-right-to-line").Smaller().Layout
}

func (u *ui) farUpdate(gtx C) {
	for id, click := range u.network.topo.where.far {
		if click.Clicked(gtx) {
			u.goFar(id)
			return
		}
	}
}

// goFar goes to the map of the place a device is in, and to the device there.
func (u *ui) goFar(id string) {
	p := &u.network.topo
	part, _ := p.farPart(id)
	if part == nil {
		return
	}
	if m := p.ownMap(part); m != nil {
		u.jump(m, id)
		return
	}
	of := p.mapByID(part.Of)
	from, was := p.shown(), p.chosenNow()
	// There is none yet: it is made on the map it is a part of.
	came := p.came
	p.showMap(of)
	p.redraw()
	u.openPart(part)
	p.came = came
	p.cameFrom(from, was)
	p.views.goTo = id
}

// mapCame is a map gone to from another one, by a cable, a path or a search: what
// takes back goes there, and not to the map it is a part of.
type mapCame struct {
	at, from string
	was      chosen // what was chosen where one comes from
}

// maxCame bounds how far back one goes.
const maxCame = 32

func (p *topoPage) chosenNow() chosen {
	return chosen{node: p.selected, net: p.net, thread: p.thread, link: p.link}
}

// jump goes to another map and to a device on it, if one is given, with the way back
// to the map shown.
func (u *ui) jump(m *netMap, id string) {
	p := &u.network.topo
	from := p.shown()
	if m != from {
		if c := p.cameHere(); c != nil && c.from == m.ID {
			p.goBack() // there and back again is one step, not three
			p.views.again = chosen{}
		} else {
			was, came := p.chosenNow(), p.came
			p.showMap(m)
			p.came = came
			p.cameFrom(from, was)
		}
	}
	p.views.goTo = id
}

func (p *topoPage) cameFrom(from *netMap, was chosen) {
	if p.shown() == from {
		return
	}
	p.came = append(p.came, mapCame{at: p.shown().ID, from: from.ID, was: was})
	if over := len(p.came) - maxCame; over > 0 {
		p.came = p.came[over:]
	}
}

// cameHere is how one came to the map shown, nil when it was the ordinary way.
func (p *topoPage) cameHere() *mapCame {
	if len(p.came) == 0 {
		return nil
	}
	c := &p.came[len(p.came)-1]
	if c.at != p.doc.Shown || p.mapByID(c.from) == nil {
		return nil
	}
	return c
}

// forgetCame lets go of the ways back that lead to a map no longer gone through: a
// part of the map one came to still leads to it.
func (p *topoPage) forgetCame() {
	way := p.lineage(p.shown())
	for n := len(p.came) - 1; n >= 0; n-- {
		for _, m := range way {
			if m.ID == p.came[n].at {
				return
			}
		}
		p.came = p.came[:n]
	}
}

// backTo is the map that going back leads to, nil when there is none.
func (p *topoPage) backTo() *netMap {
	if c := p.cameHere(); c != nil {
		return p.mapByID(c.from)
	}
	if way := p.lineage(p.shown()); len(way) > 1 {
		return way[len(way)-2]
	}
	return nil
}

// goBack goes there, to what was chosen on it if one had left it for this one.
func (p *topoPage) goBack() bool {
	to := p.backTo()
	if to == nil {
		return false
	}
	var was chosen
	if c := p.cameHere(); c != nil {
		was = c.was
		p.came = p.came[:len(p.came)-1]
	}
	p.showMap(to)
	p.views.again = was
	return true
}

// nearestWith is the map with all of these devices that is nearest to the one shown,
// among those it comes from.
func (p *topoPage) nearestWith(ids ...string) *netMap {
	way := p.lineage(p.shown())
	for i := min(len(way)-1, len(p.onWay)); i > 0; i-- {
		all := true
		for _, id := range ids {
			all = all && p.onWay[i-1][id]
		}
		if all {
			return way[i]
		}
	}
	return way[0]
}

// node is a device of the network, whether the map shown has it or not.
func (p *topoPage) node(id string) *topology.Node {
	if n := p.byID[id]; n != nil {
		return n
	}
	return p.everyone[id]
}
