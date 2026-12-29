package native

import (
	"math"
	"slices"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// A map can be a part of another: what is behind a device, a device and those it
// is linked to, or a group. It is no list of devices: the part is found again on
// the map it comes from each time that is drawn, so what is plugged in there
// since is on it, and nothing is ever on one and not on the other. Its places,
// what it is gathered by, its shape and what is folded are its own.

// childPart is which part of which map.
type childPart struct {
	// Of is the ID of the map it is a part of.
	Of string `json:"of"`
	// Kind is one of partKinds, and ID a device's node or a group's key.
	Kind string `json:"kind"`
	ID   string `json:"id"`
	// Up is what the device hangs from, for what is behind it: the map may
	// come to be read from the other end.
	Up string `json:"up,omitempty"`
	// Called is what the device or the group was called when the map was made: it is
	// not on the map shown, most of the time.
	Called string `json:"called,omitempty"`
}

const (
	partBehind = "behind"
	partLinks  = "links"
	partGroup  = "group"
)

// partKinds are the kinds there are, and what each is when it is seen alone.
var partKinds = map[string]isolated{partBehind: aloneBehind, partLinks: aloneLinks, partGroup: aloneNet}

// maxParts bounds how many maps deep a part of a part is.
const maxParts = 8

// mapChildren is what the page keeps of the map shown, when it is a part of
// another.
type mapChildren struct {
	// part has the devices of it, nil when the map is whole, and partHas what
	// says which links are; partAsks are the addresses to ask.
	part     map[string]bool
	partHas  []*isolation
	partAsks []string
	// onWay has, for each map it is a part of and for itself, the outermost left
	// out, the devices that are on it; entire is all of the outermost, layers
	// included, and everyone its devices, nil when it is the one shown.
	onWay    []map[string]bool
	entire   *topology.Graph
	everyone map[string]*topology.Node
	// drawings counts how often the map was drawn from what its devices said.
	drawings int
	came     []mapCame
	where    mapWhere
	index    mapIndex

	keep, toOwn, back widget.Clickable
	crumbs            map[string]*widget.Clickable
	backTip           kit.Tip
}

// mapByID is a map of the document, nil when there is none.
func (p *mapsState) mapByID(id string) *netMap {
	for _, m := range p.doc.Maps {
		if m.ID == id {
			return m
		}
	}
	return nil
}

// lineage is a map and those it is a part of, the outermost first.
func (p *mapsState) lineage(m *netMap) []*netMap {
	out := []*netMap{m}
	for m.Part != nil && len(out) <= maxParts {
		if m = p.mapByID(m.Part.Of); m == nil {
			break
		}
		out = append(out, m)
	}
	slices.Reverse(out)
	return out
}

// descendants are the maps made from one, and from those.
func (p *mapsState) descendants(m *netMap) []*netMap {
	var out []*netMap
	for _, o := range p.doc.Maps {
		if o != m && slices.Contains(p.lineage(o), m) {
			out = append(out, o)
		}
	}
	return out
}

// readParts leaves out the maps that are a part of nothing: made from a map that
// is not there, of a kind there is not, or from each other.
func readParts(list []*netMap) []*netMap {
	of := map[string]*netMap{}
	for _, m := range list {
		of[m.ID] = m
	}
	return slices.DeleteFunc(slices.Clone(list), func(m *netMap) bool {
		for n := 0; m.Part != nil; n++ {
			q := m.Part
			if _, known := partKinds[q.Kind]; !known || q.ID == "" || len(q.ID) > maxKey || len(q.Up) > maxKey || n >= maxParts || of[q.Of] == nil {
				return true
			}
			if name := cutName(q.Called); name != q.Called {
				q.Called = name
			}
			m = of[q.Of]
		}
		return false
	})
}

// calledNow is the node a device is on the map as it is now: one that was only
// heard of has another once it is asked.
func (p *topoPage) calledNow(id string) string {
	if p.byID[id] != nil {
		return id
	}
	for now, was := range p.was {
		if p.byID[now] != nil && slices.Contains(was, id) {
			return now
		}
	}
	return ""
}

// partOf finds which devices of the map it comes from a map is of, nil when it
// is a whole one. g is all of that map, and stays as it is.
func (p *topoPage) partOf(m *netMap, g topology.Graph, devices, at []string) map[string]bool {
	p.part, p.partHas, p.partAsks, p.onWay = nil, nil, nil, nil
	if m.Part == nil {
		return nil
	}
	g.Links = slices.Clone(g.Links)
	if m.partBy(p, byVLAN) {
		topology.AddVLANs(&g, saidOf(p, devices, at, saidVLANs))
	}
	in := map[string]bool{}
	for _, n := range g.Nodes {
		in[n.ID] = true
	}
	whole := g
	for _, o := range p.lineage(m)[1:] {
		p.rank(&g)
		alone := &isolation{kind: partKinds[o.Part.Kind], id: o.Part.ID}
		if alone.kind == aloneNet {
			by, _ := cutKey(alone.id)
			p.gather(&g, &whole, by)
			alone.of, alone.groups = p.groupOf, p.groupAt
		} else {
			alone.id = p.calledNow(alone.id)
		}
		in = p.within(alone)
		if up := p.calledNow(o.Part.Up); alone.kind == aloneBehind && in[up] {
			in = p.awayFrom(alone.id, up)
		}
		p.partHas = append(p.partHas, alone)
		next := topology.Graph{}
		for _, n := range g.Nodes {
			if in[n.ID] {
				next.Nodes = append(next.Nodes, n)
			}
		}
		for _, l := range g.Links {
			if in[l.A] && in[l.B] && alone.has(l) {
				next.Links = append(next.Links, l)
			}
		}
		g, in = next, map[string]bool{}
		for _, n := range g.Nodes {
			in[n.ID] = true
		}
		p.onWay = append(p.onWay, in)
	}
	return in
}

// awayFrom is what is behind a device on a map that has come to be read from the
// other end: all there is, but on the way to what it hung from, which now hangs
// from it.
func (p *topoPage) awayFrom(id, up string) map[string]bool {
	top := id
	for p.tree.up[top] != "" {
		top = p.tree.up[top]
	}
	out := map[string]bool{}
	for _, o := range p.tree.under(top) {
		out[o] = true
	}
	for up != "" && p.tree.up[up] != id {
		up = p.tree.up[up]
	}
	for _, o := range p.tree.under(up) {
		delete(out, o)
	}
	return out
}

// partBy says that a map is a part of what one of those it comes from is
// gathered by.
func (m *netMap) partBy(p *topoPage, by string) bool {
	for _, o := range p.lineage(m) {
		if o.Part != nil && o.Part.Kind == partGroup {
			if k, _ := cutKey(o.Part.ID); k == by {
				return true
			}
		}
	}
	return false
}

// cutOut leaves on the map what is of its part, with what its layers lead to: the
// other end of a tunnel, whoever a session is with, a server asked.
func (p *topoPage) cutOut(g *topology.Graph) {
	in := p.part
	has := func(l topology.Link) bool {
		return !slices.ContainsFunc(p.partHas, func(o *isolation) bool { return !o.has(l) })
	}
	kept := map[string]bool{}
	for id := range in {
		kept[id] = true
	}
	links := g.Links
	g.Links = nil
	for _, l := range links {
		if l.Wired() && !(in[l.A] && in[l.B]) || !in[l.A] && !in[l.B] || !has(l) {
			continue
		}
		kept[l.A], kept[l.B] = true, true
		g.Links = append(g.Links, l)
	}
	nodes := g.Nodes
	g.Nodes = nil
	for _, n := range nodes {
		if kept[n.ID] {
			g.Nodes = append(g.Nodes, n)
			p.partAsks = append(p.partAsks, p.asked[n.ID]...)
		}
	}
	// So are its networks.
	p.nets = slices.DeleteFunc(p.nets, func(n topology.Network) bool {
		return !slices.ContainsFunc(n.Nodes, func(id string) bool { return kept[id] })
	})
	clear(p.netAt)
	for i := range p.nets {
		n := &p.nets[i]
		n.Nodes = slices.DeleteFunc(n.Nodes, func(id string) bool { return !kept[id] })
		p.netAt[n.Prefix] = n
	}
}

// partNow is what is seen alone as a part a map can be of, nil when it is none:
// a link, or those between two groups.
func (p *topoPage) partNow() *childPart {
	if p.only == nil || p.deep() {
		return nil
	}
	switch p.only.kind {
	case aloneBehind:
		return p.partFor(partBehind, p.only.id)
	case aloneLinks:
		return p.partFor(partLinks, p.only.id)
	case aloneNet:
		return p.partFor(partGroup, p.only.id)
	}
	return nil
}

// deep says that the map shown is a part of too many to have one made of it.
func (p *topoPage) deep() bool { return len(p.lineage(p.shown())) > maxParts }

// partFor is that part of the map shown.
func (p *topoPage) partFor(kind, id string) *childPart {
	part := &childPart{Of: p.shown().ID, Kind: kind, ID: id}
	if kind == partBehind {
		part.Up = p.tree.up[id]
	}
	return part
}

// ownMap is the map there is already of a part, nil when there is none.
func (p *topoPage) ownMap(part *childPart) *netMap {
	for _, m := range p.doc.Maps {
		if q := m.Part; q != nil && q.Of == part.Of && q.Kind == part.Kind && q.ID == part.ID {
			return m
		}
	}
	return nil
}

// openPart goes to the map of a part, which is made as it is seen now when there
// is none.
func (u *ui) openPart(part *childPart) {
	p := &u.network.topo
	if m := p.ownMap(part); m != nil {
		p.showMap(m)
		return
	}
	of := p.shown()
	if p.readMapsCount() >= maxMaps {
		u.m.tell(message{key: "native.map.tooMany", args: []any{"count", maxMaps}}, kit.StateBad)
		return
	}
	p.rest()
	alone := &isolation{kind: partKinds[part.Kind], id: part.ID, of: p.groupOf}
	if part.Kind == partGroup {
		part.Called = cutName(u.groupOwn(part.ID))
	} else if n := p.byID[part.ID]; n != nil {
		part.Called = cutName(p.nameOf(n, &anonymizer{}))
	}
	m := &netMap{ID: p.nextMapID(), Part: part, Group: of.Group, Shape: of.Shape, Joined: of.Joined, Core: of.Core,
		Traffic: of.Traffic, Layers: slices.Clone(of.Layers)}
	if part.Kind != partGroup {
		m.Starts = []string{part.ID} // when it is laid out again
	}
	if by, _ := cutKey(part.ID); part.Kind == partGroup && slices.Contains(byPlaces, by) {
		m.Group = p.finer(by, p.nodesOf(part.ID)) // one outline around everything says nothing
	}
	if m.Group == of.Group {
		m.W, m.H, m.Spots = p.spotsOf(p.within(alone))
	}
	// After the map it is of, and the others made from it.
	at := slices.Index(p.doc.Maps, of)
	for _, o := range p.descendants(of) {
		at = max(at, slices.Index(p.doc.Maps, o))
	}
	p.doc.Maps = slices.Insert(p.doc.Maps, at+1, m)
	p.showMap(m)
}

// spotsOf are the places some devices have on the map shown, on a drawing of
// their own. None is by hand there: it may be laid out again as it is.
func (p *topoPage) spotsOf(in map[string]bool) (w, h float64, spots map[string]mapSpot) {
	was := p.shown().Spots
	var ids []string
	for id := range in {
		ids = append(ids, id)
	}
	mid, ok := middleOf(ids, was)
	if !ok {
		return 0, 0, nil
	}
	spots = map[string]mapSpot{}
	far := topoPoint{}
	for _, id := range ids {
		if s, ok := was[id]; ok {
			far = topoPoint{max(far.X, math.Abs(s.X-mid.X)), max(far.Y, math.Abs(s.Y-mid.Y))}
			spots[id] = mapSpot{X: s.X - mid.X, Y: s.Y - mid.Y, Alone: s.Alone}
		}
	}
	// No less than the canvas is, or a few devices would be drawn as giants.
	dp := float64(max(p.dp, 1))
	w = max(2*(far.X+areaPad+spotRoom), float64(p.canvas.X)/dp, 600)
	h = max(2*(far.Y+areaPad+spotRoom), float64(p.canvas.Y)/dp, 400)
	for id, s := range spots {
		s.X, s.Y = s.X+w/2, s.Y+h/2
		spots[id] = s
	}
	return w, h, spots
}

// asOf gives a map that is a part of others what they were last asked: its devices
// are theirs.
func (p *topoPage) asOf(m *netMap) {
	later := func(of map[string]time.Time, id string) {
		if t := of[id]; t.After(of[m.ID]) {
			of[m.ID] = t
		}
	}
	for _, o := range p.lineage(m) {
		later(p.ended, o.ID)
		later(p.walked, o.ID)
		for _, y := range mapLayerList {
			from, to := layerOf{o.ID, y.id}, layerOf{m.ID, y.id}
			if t := p.layers.read[from]; t.After(p.layers.read[to]) {
				p.layers.read[to] = t
			}
		}
	}
}

// dropMap takes a map away, with those made from it, and shows the one it was a
// part of, or the one before.
func (p *topoPage) dropMap(m *netMap) {
	next := p.doc.Maps[max(0, slices.Index(p.doc.Maps, m)-1)]
	p.plan.forget(m.ID)
	if lineage := p.lineage(m); len(lineage) > 1 {
		next = lineage[len(lineage)-2]
	}
	gone := append(p.descendants(m), m)
	p.doc.Maps = slices.DeleteFunc(p.doc.Maps, func(o *netMap) bool { return slices.Contains(gone, o) })
	if !slices.Contains(p.doc.Maps, next) {
		next = p.doc.Maps[0]
	}
	p.showMap(next)
}

// partName is what a map that is a part of another is called until it is given a
// name: as what it is of is now, when that is on the map shown.
func (u *ui) partName(m *netMap) string {
	p, tr := &u.network.topo, u.tr
	q := m.Part
	name := ""
	if q.Kind == partGroup {
		name = u.partGroupName(q)
	} else {
		if name = p.label(q.ID, &u.anon); name == "" && !u.anon.on {
			name = q.Called
		}
	}
	if name == "" {
		return tr.T("native.map.numbered", "number", slices.Index(p.doc.Maps, m)+1)
	}
	switch q.Kind {
	case partBehind:
		return tr.T("native.map.behindOf", "device", name)
	case partLinks:
		return tr.T("native.map.linksOf", "device", name)
	}
	return name
}

func (u *ui) partGroupName(q *childPart) string {
	p := &u.network.topo
	by, _ := cutKey(q.ID)
	if given := p.doc.Names[q.ID]; given != "" && !u.anon.on {
		return given
	}
	if by == byNetwork || by == byRole || p.groupAt[q.ID] != nil {
		return u.groupTitle(q.ID)
	}
	if u.anon.on {
		return ""
	}
	return q.Called
}

// crumbBar is the way from the map this one comes from, each a way back to it. What
// goes back goes to the map one was on, when a cable, a path or a search led here.
func (u *ui) crumbBar(gtx C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	way := p.lineage(p.shown())
	parts := []func(C) D{}
	if to := p.backTo(); to != nil {
		parts = append(parts, func(gtx C) D {
			return th.Tip(&p.backTip, tr.T("native.map.backHint")).Layout(gtx,
				th.Button(&p.back, kit.Secondary, tr.T("native.map.backTo", "map", u.mapName(to))).WithIcon("chevron-left").Smaller().Layout)
		})
	}
	for i, m := range way {
		name := u.mapName(m)
		parts = append(parts, func(gtx C) D {
			var w layout.Widget = th.Label(13, c.Text, name).Bold().Layout
			if i < len(way)-1 {
				click := clickOf(p.crumbs, m.ID)
				w = func(gtx C) D {
					return click.Layout(gtx, func(gtx C) D {
						col := c.Muted
						if click.Hovered() || gtx.Focused(click) {
							col = c.Accent
						}
						return th.Label(13, col, name).Layout(gtx)
					})
				}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if i == 0 {
						return D{}
					}
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "chevron-right", 14, c.Muted) })
				}),
				layout.Rigid(w))
		})
	}
	return kit.Flow(gtx, 8, parts...)
}

// childUpdate reads what makes a map of a part, and the way back.
func (u *ui) childUpdate(gtx C) {
	p := &u.network.topo
	if p.crumbs == nil {
		p.crumbs = map[string]*widget.Clickable{}
	}
	if part := p.partNow(); p.keep.Clicked(gtx) && part != nil {
		u.openPart(part)
	}
	if p.toOwn.Clicked(gtx) && p.net != "" && p.groupAt[p.net] != nil {
		u.openPart(p.partFor(partGroup, p.net))
	}
	way := p.lineage(p.shown())
	for _, m := range way[:len(way)-1] {
		if clickOf(p.crumbs, m.ID).Clicked(gtx) {
			p.showMap(m)
			return
		}
	}
	if p.back.Clicked(gtx) {
		p.goBack()
	}
}

// backKey is what goes back, as it does in a browser.
var backKey = key.Filter{Name: key.NameLeftArrow, Required: key.ModAlt}

// partEntry offers the map of a part in a menu: to make it, for whoever draws the
// maps, or to go to it.
func (u *ui) partEntry(kind, id string) {
	p := &u.network.topo
	if p.deep() {
		return
	}
	label := u.tr.T("native.map.ownMake")
	if p.ownMap(p.partFor(kind, id)) != nil {
		label = u.tr.T("native.map.ownOpen")
	} else if !u.may(accounts.Operator) {
		return
	}
	p.menu.add("arrow-right-to-line", label, func(gtx C) { u.openPart(p.partFor(kind, id)) })
}

// ownButton is the same beside the map, for a group, nil when it is not offered.
func (u *ui) ownButton(group string) layout.Widget {
	p := &u.network.topo
	label := u.tr.T("native.map.ownMake")
	if p.ownMap(p.partFor(partGroup, group)) != nil {
		label = u.tr.T("native.map.ownOpen")
	} else if !u.may(accounts.Operator) {
		return nil
	}
	return u.th.Button(&p.toOwn, kit.Tertiary, label).WithIcon("arrow-right-to-line").Off(p.deep()).Smaller().Layout
}

func saidVLANs(k *mapSeen) (*layers.VLANs, int) {
	if k.VLANs == nil {
		return nil, 0
	}
	return k.VLANs, len(k.VLANs.Ports)
}
