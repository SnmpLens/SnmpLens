package native

import (
	"cmp"
	"image"
	"image/color"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/theme"
	"SnmpLens/pkg/topology"
)

// The groups on a map: its networks, found from the devices' addresses, or what
// else they are gathered by, drawn around them and given a name; and finding a
// device among the others.

// mapNets is what the page keeps of them.
type mapNets struct {
	// nets are the networks of the map shown, netOf the one each device is in,
	// and onNets every one it has an address in.
	nets   []topology.Network
	netAt  map[string]*topology.Network
	netOf  map[string]string
	onNets map[string][]string
	// groups are what the outlines are drawn around, the networks or not, and
	// groupOf the one each device is in.
	groups  []mapGroup
	groupAt map[string]*mapGroup
	groupOf map[string]string
	// book is what the target list says of the devices, and sites how the site of
	// each is known, when they are gathered by one.
	book  mapBook
	sites map[string]topology.SiteOf
	// places is where in its site each device is, on a map gathered by that.
	places map[string]topology.Place
	// siteWrite writes a site on its targets.
	siteWrite widget.Clickable
	siteTip   kit.Tip
	// placedIn is groupOf when the devices were given their places.
	placedIn map[string]string
	// hues are the colours given, by group: one keeps its own as others come,
	// until the map is laid out again. tints are the networks' on their layer.
	hues, tints map[string]int
	// net is the group or the network chosen, by its key, and netName its name as
	// it is written; tags are where the names were drawn.
	net, naming  string
	netName      widget.Editor
	tags         []netTag
	rows, toNets map[string]*widget.Clickable
	scan, search widget.Clickable
	goTo         widget.Clickable

	// find is what is looked for among the devices, and found where the last
	// Return went.
	find  widget.Editor
	found string

	follow, addTarget, zoomIn, zoomOut, whole widget.Clickable
	followTip, wholeTip, mutedTip             kit.Tip
}

// netTag is the name of a group, where it is on the canvas.
type netTag struct {
	key string
	box image.Rectangle
}

// sortNetworks sorts the devices drawn into their networks.
func (p *topoPage) sortNetworks(g topology.Graph, seen []topology.Sighting, at []string) {
	p.nets, p.onNets = topology.Networks(g, seen, at)
	p.netAt, p.netOf = map[string]*topology.Network{}, map[string]string{}
	for i := range p.nets {
		n := &p.nets[i]
		p.netAt[n.Prefix] = n
		for _, id := range n.Nodes {
			p.netOf[id] = n.Prefix
		}
	}
}

// colourGroups gives every group that has no colour yet the one that is farthest
// from it on the map.
func (p *topoPage) colourGroups() {
	if p.hues == nil {
		p.hues = map[string]int{}
	}
	mid := func(o *mapGroup) (m topoPoint, ok bool) {
		if q := p.pos[foldID(o.key)]; q != nil {
			return *q, true
		}
		k := 0.0
		for _, id := range o.nodes {
			if q := p.pos[id]; q != nil {
				m.X, m.Y, k = m.X+q.X, m.Y+q.Y, k+1
			}
		}
		return topoPoint{m.X / max(k, 1), m.Y / max(k, 1)}, k > 0
	}
	for i := range p.groups {
		o := &p.groups[i]
		at, ok := mid(o)
		if _, has := p.hues[o.key]; has || !ok {
			continue
		}
		near := make([]float64, len(darkNets))
		for h := range near {
			near[h] = math.Inf(1)
		}
		for j := range p.groups {
			if h, has := p.hues[p.groups[j].key]; has {
				if q, ok := mid(&p.groups[j]); ok {
					near[h] = min(near[h], math.Hypot(q.X-at.X, q.Y-at.Y))
				}
			}
		}
		best := 0
		for h, d := range near {
			if d > near[best] {
				best = h
			}
		}
		p.hues[o.key] = best
	}
}

// anew says whether the map is to be laid out whole: nothing on it has settled,
// or its groups are not those its places were given by, and nobody has put a
// device where it is.
func (p *topoPage) anew(m *netMap, of map[string]string) bool {
	if m.W == 0 {
		return true
	}
	if p.only != nil {
		return false // the others keep their places
	}
	if unsettled(*p.graph, m.Spots) {
		return true
	}
	if of == nil {
		return false
	}
	for _, n := range p.graph.Nodes {
		if m.Spots[n.ID].Hand {
			return false
		}
	}
	if m.Group != byNetwork {
		// What they are gathered by was read after they were given their places, as
		// the VLANs are, or many are elsewhere now.
		return 4*len(p.strays(m, of)) > len(of)
	}
	for id, net := range of {
		// One is no more once a device has said how wide its network really is.
		if was := p.placedIn[id]; was != "" && was != net && p.groupAt[was] == nil {
			return true
		}
	}
	return false
}

// strays are the devices that are in another group than when they were given their
// places, and that nobody has put where they are: a site written on a target takes
// it out of the outline of the one it was in.
func (p *topoPage) strays(m *netMap, of map[string]string) []string {
	if p.placedIn == nil || p.only != nil || m.Group == byNetwork {
		return nil
	}
	var out []string
	for _, n := range p.all.Nodes { // those of a folded group too: it may be opened
		if s, placed := m.Spots[n.ID]; placed && !s.Hand && p.placedIn[n.ID] != of[n.ID] {
			out = append(out, n.ID)
		}
	}
	return out
}

// The colours of the networks, none of them one a device's state is said in.
var (
	darkNets  = []color.NRGBA{rgb(0x5aa2f0), rgb(0xa78bfa), rgb(0x2dc5c5), rgb(0xe88ac0), rgb(0x9fb0c4)}
	lightNets = []color.NRGBA{rgb(0x2a6fc4), rgb(0x6d4fd0), rgb(0x0b8a8a), rgb(0xb8408a), rgb(0x5b6a7d)}
)

func (p *topoPage) hueOf(key string, c kit.Colours) color.NRGBA {
	list := lightNets
	if c.Dark {
		list = darkNets
	}
	return c.Reads(list[p.hues[key]%len(list)], theme.GraphicRatio)
}

func (a *anonymizer) shownNetwork(prefix string) string {
	if a.on {
		return a.cidr(prefix)
	}
	return prefix
}

// mapArea is a group's outline on the drawing, as far as it has appeared.
type mapArea struct {
	group   *mapGroup
	corners []topoPoint
	pad     float64
	there   float64
	// fold is the group as it is drawn folded, nil when it is open.
	fold *mapFold
}

// areas are the outlines to draw: around their devices where those are now,
// one that is coming or going drawing the line out from the others.
func (p *topoPage) areas(now time.Time) []mapArea {
	out := make([]mapArea, 0, len(p.groups))
	for i := range p.groups {
		o := &p.groups[i]
		if id := foldID(o.key); p.folds[id] != nil && p.pos[id] != nil {
			unit := float64(p.fit) * p.view.scale
			pad := p.radiusOf(id)
			if unit > 0 {
				pad = float64(p.drawnRadius(id, float32(unit))) / unit
			}
			out = append(out, mapArea{group: o, corners: []topoPoint{p.motion.at(id, now)}, pad: pad, there: p.motion.there(id, now), fold: p.folds[id]})
			continue
		}
		var at []topoPoint
		var there []float64
		var mid topoPoint
		weight := 0.0
		add := func(q topoPoint, k float64) {
			at, there = append(at, q), append(there, k)
			mid.X, mid.Y, weight = mid.X+q.X*k, mid.Y+q.Y*k, weight+k
		}
		for _, id := range o.nodes {
			if q := p.pos[id]; q != nil {
				add(p.motion.at(id, now), max(p.motion.there(id, now), 0.001))
			}
		}
		if left := p.motion.fading(now); left > 0 {
			for i := range p.motion.gone {
				if g := &p.motion.gone[i]; g.net == o.key {
					add(p.motion.leaving(g, now), left)
				}
			}
		}
		if weight == 0 {
			continue
		}
		mid.X, mid.Y = mid.X/weight, mid.Y/weight
		for j, q := range at {
			at[j] = topoPoint{mid.X + (q.X-mid.X)*there[j], mid.Y + (q.Y-mid.Y)*there[j] + areaDrop}
		}
		k := p.motion.there(netKey(o.key), now)
		out = append(out, mapArea{group: o, corners: p.soften(o.key, outline(at)), pad: areaPad * (0.5 + 0.5*k), there: k})
	}
	return out
}

// top is the highest place of the outline, or the middle of it when it is flat.
func (a mapArea) top() (x, y float64) {
	y = math.Inf(1)
	for _, q := range a.corners {
		y = min(y, q.Y)
	}
	n := 0.0
	for _, q := range a.corners {
		if q.Y < y+1 {
			x, n = x+q.X, n+1
		}
	}
	return x / n, y - a.pad
}

// bottom is the lowest, as top is the highest.
func (a mapArea) bottom() (x, y float64) {
	y = math.Inf(-1)
	for _, q := range a.corners {
		y = max(y, q.Y)
	}
	n := 0.0
	for _, q := range a.corners {
		if q.Y > y-1 {
			x, n = x+q.X, n+1
		}
	}
	return x / n, y + a.pad
}

// drawAreas draws the outlines under the links and the devices.
func (u *ui) drawAreas(gtx C, areas []mapArea, unit float32) {
	p := &u.network.topo
	c := u.th.C
	k := float32(gtx.Dp(1))
	for _, a := range areas {
		if a.fold != nil {
			continue // drawn over the links, as a device is
		}
		hue := p.hueOf(a.group.key, c)
		line := rounded(a.corners, a.pad)
		points := make([]f32.Point, len(line))
		for i, q := range line {
			points[i] = p.place.on(q)
		}
		// Blended in linear light, where a tenth of a light colour is a third
		// of it to the eye over the dark background.
		wash := 0.13
		if c.Dark {
			wash = 0.03
		}
		if p.net == a.group.key || p.marks.pointed.net == a.group.key {
			wash *= 2
		}
		p.tiles.fill(points, kit.Wash(hue, wash*a.there))
		edge := p.lines(gtx)
		width := max(1.2*unit, 0.8*k)
		if p.net == a.group.key {
			width = max(2.4*unit, 1.6*k)
		}
		// Dashed when nobody has said how wide the network is, or what site it is.
		on, off := float32(0), float32(0)
		if a.group.guessed {
			on, off = max(7*unit, 4*k), max(5*unit, 3*k)
		}
		col := kit.Mix(hue, c.Bg, 0.7)
		if p.net == a.group.key {
			edge.loop(points, max(11*unit, 6*k), faded(hue, 0.22*a.there), 0, 0)
			col = hue
		}
		edge.loop(points, width, faded(col, a.there), on, off)
		if p.marks.gone.net == a.group.key {
			waves := p.glowing(gtx)
			for _, w := range p.waves(gtx.Now) {
				waves.loop(points, (3+30*float32(w.far))*k, waving(c, 0.5*w.k), 0, 0)
			}
			waves.draw(gtx)
		}
		edge.draw(gtx)
	}
}

// strokeLoop draws a closed line, dashed when on is not zero.
func strokeLoop(gtx C, points []f32.Point, width float32, col color.NRGBA, on, off float32) {
	l := topoLines{seen: layout.FPt(gtx.Constraints.Max)}
	l.loop(points, width, col, on, off)
	l.draw(gtx)
}

// faded is a colour as much there as k says.
func faded(c color.NRGBA, k float64) color.NRGBA {
	c.A = uint8(float64(c.A)*min(max(k, 0), 1) + 0.5)
	return c
}

// drawTags writes the groups' names on their outlines, readable from as far
// as the map is seen, with how many of their devices need looking at. Names that
// would meet are written shorter, or under their outline, or — the smallest
// groups' first — not at all until the map is seen from nearer.
func (u *ui) drawTags(gtx C, areas []mapArea, at func(topoPoint) f32.Point, unit float32) {
	p := &u.network.topo
	th := u.th
	c := th.C
	p.tags = p.tags[:0]
	size := min(max(12.5*unit, float32(gtx.Sp(11))), float32(gtx.Sp(18)))
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	type tagged struct {
		mapArea
		silent, alerted, rank int
	}
	order := make([]tagged, len(areas))
	for i, a := range areas {
		t := tagged{mapArea: a}
		t.silent, t.alerted = p.troubles(a.group)
		switch {
		case p.net == a.group.key:
			t.rank = 2
		case t.silent+t.alerted > 0:
			t.rank = 1
		}
		order[i] = t
	}
	slices.SortStableFunc(order, func(a, b tagged) int {
		return cmp.Or(b.rank-a.rank, len(b.group.nodes)-len(a.group.nodes))
	})
	for _, a := range order {
		x, y := a.top()
		o, first := at(topoPoint{x, y}), at(topoPoint{x, y + a.pad - areaDrop})
		hue := p.hueOf(a.group.key, c)
		name, own := u.groupWords(a.group.key)
		silent, alerted := a.silent, a.alerted
		if a.fold != nil {
			silent, alerted = 0, 0 // said on it
		}
		gap := int(size * 0.5)
		type piece struct {
			call op.CallOp
			dims D
			fill color.NRGBA
		}
		var pieces []piece
		write := func(text string, col, fill color.NRGBA, bold bool, sp float32) {
			l := th.Label(unit2sp(gtx, sp), faded(col, a.there), text)
			if bold {
				l = l.Bold()
			}
			m := op.Record(gtx.Ops)
			dims := l.Layout(lgtx)
			pieces = append(pieces, piece{m.Stop(), dims, fill})
		}
		none := color.NRGBA{}
		// A prefix nobody named is no name.
		write(name, c.Text, none, own != "" || p.shown().Group != byNetwork, size)
		if is, chosen := p.starts(a.group.key); is && (chosen || p.shown().Shape != shapeOrganic) {
			mark := c.Muted
			if chosen {
				mark = c.Accent
			}
			write(u.tr.T("native.map.start"), mark, none, true, size*0.85)
		}
		ownAt := len(pieces)
		if own != "" {
			write(own, c.Muted, none, false, size*0.88)
		}
		if silent > 0 {
			write("! "+countUpTo(silent), c.OnStatus, c.Bad, true, size*0.85)
		}
		if alerted > 0 {
			write(countUpTo(alerted), c.OnStatus, c.Warn, true, size*0.85)
		}
		h := 0
		pill := int(size * 0.35)
		for _, d := range pieces {
			h = max(h, d.dims.Size.Y)
		}
		h += int(size * 0.35)
		// Seen from far it is higher than the room it has: over the devices,
		// and not on them.
		over := min(int(o.Y)-h/2, int(first.Y-20*unit)-h)
		bx, by := a.bottom()
		under := at(topoPoint{bx, by})
		places := []image.Point{{int(o.X), over}, {int(under.X), int(under.Y) - h/2}}
		if a.fold != nil {
			away := gtx.Dp(5)
			places = []image.Point{{int(under.X), int(under.Y) + away}, {int(o.X), int(o.Y) - h - 3*away}}
		}
		boxAt := func(x, y int) image.Rectangle {
			w := gap
			for _, d := range pieces {
				w += d.dims.Size.X + gap
				if d.fill.A > 0 {
					w += 2 * pill
				}
			}
			return image.Rect(0, 0, w, h).Add(image.Pt(x-w/2, y))
		}
		free := func(box image.Rectangle) bool {
			return !slices.ContainsFunc(p.tags, func(t netTag) bool { return t.box.Overlaps(box) })
		}
		var box image.Rectangle
		found := false
		for range 2 {
			for _, q := range places {
				if box = boxAt(q.X, q.Y); free(box) {
					found = true
					break
				}
			}
			if found || own == "" {
				break
			}
			pieces = slices.Delete(pieces, ownAt, ownAt+1) // the name without its addresses
			own = ""
		}
		if !found {
			continue
		}
		kit.Fill(gtx, faded(kit.Mix(hue, c.Card, 0.16), a.there), box, h/2)
		edge := kit.Mix(hue, c.Bg, 0.7)
		if p.net == a.group.key {
			edge = hue
		}
		kit.Outline(gtx, faded(edge, a.there), box, h/2, max(gtx.Dp(1), 1))
		left := box.Min.X + gap
		for _, d := range pieces {
			y := box.Min.Y + (h-d.dims.Size.Y)/2
			if d.fill.A > 0 {
				ph := d.dims.Size.Y
				kit.Fill(gtx, faded(d.fill, a.there), image.Rect(left, y, left+d.dims.Size.X+2*pill, y+ph), ph/2)
				left += pill
			}
			off := op.Offset(image.Pt(left, y)).Push(gtx.Ops)
			d.call.Add(gtx.Ops)
			off.Pop()
			left += d.dims.Size.X + gap
			if d.fill.A > 0 {
				left += pill
			}
		}
		p.tags = append(p.tags, netTag{a.group.key, box})
	}
}

// troubles counts the devices of a network that do not answer, and those with
// an alert.
func (p *topoPage) troubles(o *mapGroup) (silent, alerted int) {
	for _, id := range o.nodes {
		if node := p.byID[id]; node != nil {
			switch p.stateOf(node) {
			case mapSilent:
				silent++
			case mapAlerted:
				alerted++
			}
		}
	}
	return silent, alerted
}

// tagAt is the group whose name is at a point of the canvas.
func (p *topoPage) tagAt(pos f32.Point) string {
	for i := len(p.tags) - 1; i >= 0; i-- {
		if pos.Round().In(p.tags[i].box) {
			return p.tags[i].key
		}
	}
	return ""
}

// netUnder is the group drawn at a place of the drawing, the smallest when
// there are several.
func (p *topoPage) netUnder(at topoPoint, now time.Time) string {
	best, corners := "", 0
	for _, a := range p.areas(now) {
		if within(at, a.corners, a.pad) && (best == "" || len(a.group.nodes) < corners) {
			best, corners = a.group.key, len(a.group.nodes)
		}
	}
	return best
}

// fills says whether a group is all there is to see: there is nothing beside
// it to move the map by.
func (p *topoPage) fills(key string, now time.Time) bool {
	size := layout.FPt(p.canvas)
	for _, a := range p.areas(now) {
		if a.group.key != key {
			continue
		}
		for _, q := range []f32.Point{{}, {X: size.X}, {Y: size.Y}, size} {
			if !within(p.placeAt(p.unitAt(q)), a.corners, a.pad) {
				return false
			}
		}
		return true
	}
	return false
}

// chooseGroup describes a group beside the map.
func (p *topoPage) chooseGroup(key string) {
	p.choose(chosen{net: key})
}

// scannable says whether every address of a network can be asked: an IPv6 one
// has more than there is time for.
func scannable(prefix string) bool {
	n, err := netip.ParsePrefix(prefix)
	if err != nil {
		return false
	}
	bits := n.Addr().BitLen() - n.Bits()
	return bits < 31 && 1<<bits <= min(ipscan.MaxHosts, snmp.MaxDiscoveryHosts)
}

// mapNetworkUpdate reads what the network chosen is given for a name and what
// is asked of it, and the canvas's own buttons.
func (u *ui) mapNetworkUpdate(gtx C) {
	p := &u.network.topo
	if p.net != "" && p.naming != p.net {
		p.naming = p.net
		p.netName.SetText(p.doc.Names[p.net])
	}
	if p.net == "" {
		p.naming = ""
	}
	if p.naming != "" && !u.anon.on {
		if name := cutName(p.netName.Text()); name != p.doc.Names[p.naming] && (name == "" || len(p.doc.Names) < maxNetworks) {
			if p.doc.Names == nil {
				p.doc.Names = map[string]string{}
			}
			if name == "" {
				delete(p.doc.Names, p.naming)
			} else {
				p.doc.Names[p.naming] = name
			}
			p.touch(nameSettles)
		}
	}
	if p.net != "" {
		if p.siteWrite.Clicked(gtx) {
			if by, _ := cutKey(p.net); by == bySite {
				u.writeSite(p.net)
			} else {
				u.placeOnTargets(p.net)
			}
		}
		if p.search.Clicked(gtx) {
			u.discoverIn(p.net)
		}
		if p.toName {
			p.toName = false
			gtx.Execute(key.FocusCmd{Tag: &p.netName})
		}
		if p.scan.Clicked(gtx) {
			u.ipScanEnsure()
			u.network.ips.addresses.SetText(p.net)
			u.network.view = netIPScan
		}
		if p.goTo.Clicked(gtx) {
			p.flyToGroup(gtx.Now, p.net)
		}
	}
	for id, click := range p.rows {
		if click.Clicked(gtx) && p.byID[id] != nil {
			p.choose(chosen{node: id})
			p.flyToDevice(gtx.Now, p.drawnAs(id))
		}
	}
	for prefix, click := range p.toNets {
		if click.Clicked(gtx) {
			p.chooseGroup(prefix)
			p.flyToGroup(gtx.Now, prefix)
		}
	}
	if p.zoomIn.Clicked(gtx) {
		p.zoomAbout(gtx.Now, 1.5)
	}
	if p.zoomOut.Clicked(gtx) {
		p.zoomAbout(gtx.Now, 1/1.5)
	}
	if p.whole.Clicked(gtx) {
		p.fitWhole(gtx.Now)
	}
	if m := p.shown(); p.follow.Clicked(gtx) && (p.reading == nil || !p.byHand) && m.Depth < everyHop {
		p.giveUp()
		m.Depth++
		p.depth.Selected = m.Depth
		p.touch(0)
		u.readMap(m, p.devicesOf(m), true, true)
	}
}

// zoomAbout zooms about the middle of the canvas.
func (p *topoPage) zoomAbout(now time.Time, by float64) {
	from := p.view
	p.views.refit = false
	if f := p.motion.flight; f != nil {
		from = f.to
	}
	scale := min(max(from.scale*by, mapZoomOut), mapZoomIn)
	x, y := p.w/2, p.h/2
	p.motion.flight = &mapFlight{from: p.view, began: now,
		to: topoView{x - (x-from.x)*scale/from.scale, y - (y-from.y)*scale/from.scale, scale}}
}

func (p *topoPage) flyToDevice(now time.Time, id string) {
	if q := p.pos[id]; q != nil {
		c := chosen{node: id}
		if f := p.folds[id]; f != nil {
			c = chosen{net: f.key}
		}
		p.show(now, c)
		p.flyTo(now, q.X-spotRoom, q.Y-spotRoom, q.X+spotRoom, q.Y+spotRoom, max(p.view.scale, 1.2*p.readable()))
	}
}

func (p *topoPage) flyToGroup(now time.Time, key string) {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, id := range p.nodesOf(key) {
		if q := p.pos[p.drawnAs(id)]; q != nil {
			minX, minY, maxX, maxY = min(minX, q.X), min(minY, q.Y), max(maxX, q.X), max(maxY, q.Y)
		}
	}
	if minX <= maxX {
		const room = 1.6 * areaPad
		p.show(now, chosen{net: key})
		p.flyTo(now, minX-room, minY-room, maxX+room, maxY+room, 1.6*p.readable())
	}
}

// readable is the zoom a unit of the drawing is a dp at.
func (p *topoPage) readable() float64 {
	if p.fit <= 0 || p.dp <= 0 {
		return 1
	}
	return float64(p.dp / p.fit)
}

// toFollow counts the neighbours that gave an address, and were neither
// followed nor silent when they were.
func (p *topoPage) toFollow() int {
	m, n := p.shown(), 0
	if m.Part != nil || m.Depth >= everyHop || p.walked[m.ID].IsZero() {
		return 0
	}
	for i := range p.all.Nodes {
		if o := &p.all.Nodes[i]; !o.Managed && !topology.FarEnd(o.Kind) && o.Address != "" && p.unanswered[m.ID][o.Address] == "" {
			n++
		}
	}
	return n
}

// assetOf is what a device is called in the register of assets of whoever looks after it:
// what the target list says of it, or a plan of one that is not there yet.
func (u *ui) assetOf(p *topoPage, id string) string {
	at := p.asked[id]
	if pl := p.shown().Plan; pl != nil {
		d := pl.device(id)
		if d == nil || !p.listed(d) {
			if d != nil {
				return d.Asset
			}
			return ""
		}
		at = []string{d.Target}
	}
	if b := u.network.book; b != nil {
		for _, address := range at {
			if s := b.Asset(address); s != "" {
				return s
			}
		}
	}
	return ""
}

// matches says whether a device is one looked for: by its names, its
// addresses, its asset ID, where it is, its network, its vendor or what it says
// it is.
func (u *ui) matches(n *topology.Node, text string) bool {
	return u.matchesOn(&u.network.topo, n, text)
}

func (u *ui) matchesOn(p *topoPage, n *topology.Node, text string) bool {
	has := func(s string) bool { return s != "" && strings.Contains(strings.ToLower(s), text) }
	if has(p.nameOf(n, &u.anon)) || has(u.anon.shownAddr(n.Address)) {
		return true
	}
	if u.anon.on {
		return false
	}
	net, in := p.netOf[n.ID], p.groupOf[n.ID]
	return has(n.Name) || has(n.Vendor) || has(n.Descr) || slices.ContainsFunc(p.addresses[n.ID], has) || has(net) || has(p.doc.Names[net]) ||
		has(n.Location) || has(u.assetOf(p, n.ID)) || in != net && in != "" && has(u.groupTitle(in))
}

// lookedFor is what is typed to find, and the devices it finds in the order of
// the map.
func (u *ui) lookedFor() (string, []string) {
	p := &u.network.topo
	text := p.findText()
	if text == "" || p.graph == nil {
		return "", nil
	}
	found := []string{}
	for i := range p.all.Nodes {
		// What a switch holds is found on it.
		if n := &p.all.Nodes[i]; p.drawnAs(n.ID) != "" && (u.matches(n, text) || u.holdsMachine(n.ID, text)) {
			found = append(found, n.ID)
		}
	}
	return text, found
}

// mapFindUpdate goes from one device found to the next with Return, and lets go
// of what is looked for with Escape. What the map shown has not is gone to on
// another.
func (u *ui) mapFindUpdate(gtx C) {
	p := &u.network.topo
	p.find.SingleLine, p.find.Submit = true, true
	u.awayUpdate(gtx)
	next := false
	for {
		e, ok := p.find.Update(gtx)
		if !ok {
			break
		}
		if _, ok := e.(widget.SubmitEvent); ok {
			next = true
		}
	}
	if gtx.Focused(&p.find) && p.find.Text() != "" {
		for {
			e, ok := gtx.Event(key.Filter{Focus: &p.find, Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := e.(key.Event); ok && e.State == key.Press {
				p.find.SetText("")
			}
		}
	}
	if !next {
		return
	}
	_, found := u.lookedFor()
	if len(found) == 0 {
		if cables := u.cablesFound(); len(cables) > 0 {
			i := slices.IndexFunc(cables, func(l *topology.Link) bool { return linkKey(*l) == p.link })
			p.goToCable(gtx.Now, linkKey(*cables[(i+1)%len(cables)]))
			return
		}
		if away := u.foundAway(gtx); len(away) > 0 {
			var m *netMap
			if len(away[0].maps) > 0 {
				m = away[0].maps[0]
			}
			u.goAway(away[0], m)
		}
		return
	}
	p.found = found[(slices.Index(found, p.found)+1)%len(found)]
	p.choose(chosen{node: p.found})
	p.flyToDevice(gtx.Now, p.drawnAs(p.found))
}

// groupTitleRow is the head of what describes a group: what is put in its circle,
// and its name.
func (u *ui) groupTitleRow(key, glyph string) layout.Widget {
	th := u.th
	c := th.C
	hue := u.network.topo.keyHue(key, c)
	title, own := u.groupWords(key)
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				s := gtx.Dp(30)
				kit.Fill(gtx, kit.Mix(hue, c.Card, 0.16), image.Rectangle{Max: image.Pt(s, s)}, s/2)
				kit.Outline(gtx, hue, image.Rectangle{Max: image.Pt(s, s)}, s/2, gtx.Dp(1))
				off := op.Offset(image.Pt((s-gtx.Dp(16))/2, (s-gtx.Dp(16))/2)).Push(gtx.Ops)
				icon.Layout(gtx, glyph, 16, c.Text)
				off.Pop()
				return D{Size: image.Pt(s, s)}
			}),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, func(gtx C) D {
				lines := []layout.FlexChild{layout.Rigid(th.Label(14, c.Text, title).Bold().Wrapped(2).Layout)}
				if own != "" {
					lines = append(lines, layout.Rigid(th.Code(12, c.Muted, own).Layout))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
			}),
		)
	}
}

// netDetails is the network chosen: its name, which is given here, its
// devices, who routes it, and what looks for more of them.
func (u *ui) netDetails(prefix string) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	n := p.netAt[prefix]
	rows := []layout.Widget{u.groupTitleRow(prefix, "globe")}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	if !u.anon.on {
		add(10, th.Field(&p.netName, tr.T("native.map.netName")).WithIcon("tag").Fixed(!u.may(accounts.Operator)).Layout)
	}
	if n != nil && n.Assumed {
		bits := prefix[strings.LastIndexByte(prefix, '/')+1:]
		add(8, th.Label(12, c.Muted, tr.T("native.map.assumed", "bits", bits)).Wrapped(3).Layout)
	}
	if n == nil {
		add(8, th.Label(12, c.Muted, tr.T("native.map.netEmpty")).Wrapped(3).Layout)
	}
	if can := scannable(prefix); can || n != nil {
		add(10, func(gtx C) D {
			var parts []func(C) D
			if n != nil {
				parts = append(parts, th.Button(&p.goTo, kit.Tertiary, tr.T("native.map.showIt")).WithIcon("maximize").Smaller().Layout)
			}
			if w := u.foldButton(prefix); w != nil {
				parts = append(parts, w)
			}
			if p.groupAt[prefix] != nil {
				if w := u.ownButton(prefix); w != nil {
					parts = append(parts, w)
				}
			}
			if can && u.may(accounts.Admin) {
				parts = append(parts, th.Button(&p.search, kit.Tertiary, tr.T("network.discovery")).WithIcon("search").Smaller().Layout)
			}
			if can {
				parts = append(parts, th.Button(&p.scan, kit.Tertiary, tr.T("network.ipScanner")).WithIcon("search").Smaller().Layout)
			}
			return kit.Flow(gtx, 8, parts...)
		})
	}
	if n == nil {
		return rows
	}
	if o := p.groupAt[prefix]; o != nil {
		add(10, u.groupStates(o))
		if w := u.startRow(prefix); w != nil {
			add(8, w)
		}
	}
	rule := func() {
		add(10, func(gtx C) D { return th.Rule(gtx) })
		rows = append(rows, layout.Spacer{Height: 4}.Layout)
	}
	if len(n.Routers) > 0 {
		rule()
		add(2, th.Label(12, c.Muted, tr.T("native.map.routedBy")).Layout)
		for _, id := range n.Routers {
			add(2, u.mapDeviceRow(id))
		}
	}
	rule()
	add(2, th.Label(12, c.Muted, tr.T("native.map.netDevices", "count", len(n.Nodes))).Layout)
	for _, id := range n.Nodes {
		add(2, u.mapDeviceRow(id))
	}
	return rows
}

// mapDeviceRow is a device in a list: its state, and its name, which goes to
// it.
func (u *ui) mapDeviceRow(id string) layout.Widget {
	p := &u.network.topo
	th := u.th
	c := th.C
	n := p.byID[id]
	if n == nil {
		return func(C) D { return D{} }
	}
	if p.rows == nil {
		p.rows = map[string]*widget.Clickable{}
	}
	click := clickOf(p.rows, id)
	ring, _ := ringColours(p.stateOf(n), c)
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{node: id}, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.Mark(gtx, ring, 8) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, th.Label(13, c.Text, p.nameOf(n, &u.anon)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Code(11, c.Muted, u.anon.shownAddr(n.Address)).Layout),
				)
			})
		})
	}
}

// mapGroupRow is a network or another group in a list, which goes to it.
func (u *ui) mapGroupRow(key string) layout.Widget {
	p := &u.network.topo
	th := u.th
	c := th.C
	if p.toNets == nil {
		p.toNets = map[string]*widget.Clickable{}
	}
	click := clickOf(p.toNets, key)
	name, own := u.groupWords(key)
	by, _ := cutKey(key)
	mark := func(gtx C) D { return th.Mark(gtx, p.keyHue(key, c), 8) }
	if by == byNetwork && p.shown().Group != byNetwork && !p.netsDrawn() {
		mark = func(gtx C) D { return icon.Layout(gtx, "globe", 12, c.Muted) } // it has no colour on the map
	}
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{net: key}, func(gtx C) D {
				children := []layout.FlexChild{
					layout.Rigid(mark),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
				}
				switch {
				case own != "":
					children = append(children, layout.Flexed(1, th.Label(13, c.Text, name).Layout), layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Code(11, c.Muted, own).Layout))
				case by == byNetwork:
					children = append(children, layout.Flexed(1, th.Code(12, c.Text, name).Layout))
				default:
					children = append(children, layout.Flexed(1, th.Label(13, c.Text, name).Layout))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
		})
	}
}

// mapRow is a line that is clicked, washed under the pointer.
func (u *ui) mapRow(gtx C, click *widget.Clickable, about chosen, w layout.Widget) D {
	if click.Hovered() {
		u.network.topo.marks.pointing = about
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 3, Bottom: 3, Left: 4, Right: 4}.Layout(gtx, w)
	call := m.Stop()
	if click.Hovered() || gtx.Focused(click) {
		kit.Fill(gtx, u.th.C.Hover(), image.Rectangle{Max: dims.Size}, gtx.Dp(4))
	}
	call.Add(gtx.Ops)
	return dims
}

// lanesOf puts the links between two devices beside each other: how far each
// is from the line between them, in lanes. A session is on an arc instead.
func lanesOf(links []topology.Link) []float64 {
	type pair struct{ a, b string }
	of := func(l topology.Link) pair {
		if l.A < l.B {
			return pair{l.A, l.B}
		}
		return pair{l.B, l.A}
	}
	count, at := map[pair]int{}, map[pair]int{}
	for _, l := range links {
		if l.Session == nil {
			count[of(l)]++
		}
	}
	out := make([]float64, len(links))
	bends(links, out)
	for i, l := range links {
		if l.Session != nil {
			continue
		}
		k := of(l)
		lane := float64(at[k]) - float64(count[k]-1)/2
		if l.A > l.B {
			lane = -lane // the same side, whichever end it is read from
		}
		out[i] = lane
		at[k]++
	}
	return out
}

// laneApart is how far one link is from the next, in units.
const laneApart = 5.0

// beside is a link's two ends moved to its lane.
func beside(a, b topoPoint, lane float64) (topoPoint, topoPoint) {
	d := math.Hypot(b.X-a.X, b.Y-a.Y)
	if lane == 0 || d == 0 {
		return a, b
	}
	x, y := -(b.Y-a.Y)/d*lane*laneApart, (b.X-a.X)/d*lane*laneApart
	return topoPoint{a.X + x, a.Y + y}, topoPoint{b.X + x, b.Y + y}
}

// countUpTo is a count on a mark.
func countUpTo(n int) string {
	if n > 99 {
		return "99+"
	}
	return strconv.Itoa(n)
}
