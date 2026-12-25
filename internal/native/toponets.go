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
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/ipscan"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/topology"
)

// The networks on a map: found from the devices' addresses, drawn around them,
// given a name; and finding a device among the others.

// mapNets is what the page keeps of them.
type mapNets struct {
	// nets are the networks of the map shown, netOf the one each device is in,
	// and onNets every one it has an address in.
	nets   []topology.Network
	netAt  map[string]*topology.Network
	netOf  map[string]string
	onNets map[string][]string
	// placedIn is netOf when the devices were given their places.
	placedIn map[string]string
	// hues are the colours given, by network: one keeps its own as others come,
	// until the map is laid out again.
	hues map[string]int
	// net is the network chosen, by its prefix, and netName its name as it is
	// written; tags are where the names were drawn.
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

// netTag is the name of a network, where it is on the canvas.
type netTag struct {
	prefix string
	box    image.Rectangle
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

// colourNetworks gives every network that has no colour yet the one that is
// farthest from it on the map.
func (p *topoPage) colourNetworks() {
	if p.hues == nil {
		p.hues = map[string]int{}
	}
	mid := func(n *topology.Network) (m topoPoint, ok bool) {
		k := 0.0
		for _, id := range n.Nodes {
			if q := p.pos[id]; q != nil {
				m.X, m.Y, k = m.X+q.X, m.Y+q.Y, k+1
			}
		}
		return topoPoint{m.X / max(k, 1), m.Y / max(k, 1)}, k > 0
	}
	for i := range p.nets {
		n := &p.nets[i]
		at, ok := mid(n)
		if _, has := p.hues[n.Prefix]; has || !ok {
			continue
		}
		near := make([]float64, len(darkNets))
		for h := range near {
			near[h] = math.Inf(1)
		}
		for j := range p.nets {
			if h, has := p.hues[p.nets[j].Prefix]; has {
				if q, ok := mid(&p.nets[j]); ok {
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
		p.hues[n.Prefix] = best
	}
}

// anew says whether the map is to be laid out whole: nothing on it has settled,
// or its networks are not those its places were given by, and nobody has put a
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
	if !m.ByNetwork {
		return true
	}
	for id, net := range of {
		// One is no more once a device has said how wide it really is.
		if was := p.placedIn[id]; was != "" && was != net && p.netAt[was] == nil {
			return true
		}
	}
	return false
}

// The colours of the networks, none of them one a device's state is said in.
var (
	darkNets  = []color.NRGBA{rgb(0x5aa2f0), rgb(0xa78bfa), rgb(0x2dc5c5), rgb(0xe88ac0), rgb(0x9fb0c4)}
	lightNets = []color.NRGBA{rgb(0x2a6fc4), rgb(0x6d4fd0), rgb(0x0b8a8a), rgb(0xb8408a), rgb(0x5b6a7d)}
)

func (p *topoPage) hueOf(prefix string, c kit.Colours) color.NRGBA {
	list := lightNets
	if c.Dark {
		list = darkNets
	}
	return list[p.hues[prefix]%len(list)]
}

// networkName is the name given to a network, or none; in Anonymous Mode none
// is said.
func (p *topoPage) networkName(prefix string, a *anonymizer) string {
	if a.on {
		return ""
	}
	return p.doc.Names[prefix]
}

func (a *anonymizer) shownNetwork(prefix string) string {
	if a.on {
		return a.cidr(prefix)
	}
	return prefix
}

// mapArea is a network's outline on the drawing, as far as it has appeared.
type mapArea struct {
	net     *topology.Network
	corners []topoPoint
	pad     float64
	there   float64
}

// areas are the networks to draw: around their devices where those are now,
// one that is coming or going drawing the line out from the others.
func (p *topoPage) areas(now time.Time) []mapArea {
	if p.shown().HideNetworks {
		return nil
	}
	out := make([]mapArea, 0, len(p.nets))
	for i := range p.nets {
		n := &p.nets[i]
		var at []topoPoint
		var there []float64
		var mid topoPoint
		weight := 0.0
		add := func(q topoPoint, k float64) {
			at, there = append(at, q), append(there, k)
			mid.X, mid.Y, weight = mid.X+q.X*k, mid.Y+q.Y*k, weight+k
		}
		for _, id := range n.Nodes {
			if q := p.pos[id]; q != nil {
				add(p.motion.at(id, now), max(p.motion.there(id, now), 0.001))
			}
		}
		if left := p.motion.fading(now); left > 0 {
			for i := range p.motion.gone {
				if g := &p.motion.gone[i]; g.net == n.Prefix {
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
		k := p.motion.there(netKey(n.Prefix), now)
		out = append(out, mapArea{net: n, corners: p.soften(n.Prefix, outline(at)), pad: areaPad * (0.5 + 0.5*k), there: k})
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

// drawAreas draws the networks under the links and the devices.
func (u *ui) drawAreas(gtx C, areas []mapArea, at func(topoPoint) f32.Point, unit float32) {
	p := &u.network.topo
	c := u.th.C
	k := float32(gtx.Dp(1))
	for _, a := range areas {
		hue := p.hueOf(a.net.Prefix, c)
		line := rounded(a.corners, a.pad)
		points := make([]f32.Point, len(line))
		for i, q := range line {
			points[i] = at(q)
		}
		var path clip.Path
		path.Begin(gtx.Ops)
		for i, q := range points {
			if i == 0 {
				path.MoveTo(q)
			} else {
				path.LineTo(q)
			}
		}
		path.Close()
		// Blended in linear light, where a tenth of a light colour is a third
		// of it to the eye over the dark background.
		wash := 0.13
		if c.Dark {
			wash = 0.03
		}
		if p.net == a.net.Prefix || p.marks.pointed.net == a.net.Prefix {
			wash *= 2
		}
		paint.FillShape(gtx.Ops, kit.Wash(hue, wash*a.there), clip.Outline{Path: path.End()}.Op())
		width := max(1.2*unit, 0.8*k)
		if p.net == a.net.Prefix {
			width = max(2.4*unit, 1.6*k)
		}
		// Dashed when nobody has said how wide the network is.
		on, off := float32(0), float32(0)
		if a.net.Assumed {
			on, off = max(7*unit, 4*k), max(5*unit, 3*k)
		}
		col := kit.Mix(hue, c.Bg, 0.7)
		if p.net == a.net.Prefix {
			strokeLoop(gtx, points, max(11*unit, 6*k), faded(hue, 0.22*a.there), 0, 0)
			col = hue
		}
		strokeLoop(gtx, points, width, faded(col, a.there), on, off)
		if p.marks.gone.net == a.net.Prefix {
			for _, w := range p.waves(gtx.Now) {
				strokeLoop(gtx, points, (3+30*float32(w.far))*k, waving(c, 0.5*w.k), 0, 0)
			}
		}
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

// drawTags writes the networks' names on their outlines, readable from as far
// as the map is seen, with how many of their devices need looking at. Names that
// would meet are written shorter, or under their network, or — the smallest
// networks' first — not at all until the map is seen from nearer.
func (u *ui) drawTags(gtx C, areas []mapArea, at func(topoPoint) f32.Point, unit float32) {
	p := &u.network.topo
	th := u.th
	c := th.C
	p.tags = p.tags[:0]
	size := min(max(12.5*unit, float32(gtx.Sp(11))), float32(gtx.Sp(18)))
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	order := slices.Clone(areas)
	rank := func(a mapArea) int {
		silent, alerted := p.troubles(a.net)
		switch {
		case p.net == a.net.Prefix:
			return 2
		case silent+alerted > 0:
			return 1
		}
		return 0
	}
	slices.SortStableFunc(order, func(a, b mapArea) int {
		return cmp.Or(rank(b)-rank(a), len(b.net.Nodes)-len(a.net.Nodes))
	})
	for _, a := range order {
		x, y := a.top()
		o, first := at(topoPoint{x, y}), at(topoPoint{x, y + a.pad - areaDrop})
		hue := p.hueOf(a.net.Prefix, c)
		name, prefix := p.networkName(a.net.Prefix, &u.anon), u.anon.shownNetwork(a.net.Prefix)
		silent, alerted := p.troubles(a.net)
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
		if name != "" {
			write(name, c.Text, none, true, size)
			write(prefix, c.Muted, none, false, size*0.88)
		} else {
			write(prefix, c.Text, none, false, size)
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
			for _, q := range []image.Point{{int(o.X), over}, {int(under.X), int(under.Y) - h/2}} {
				if box = boxAt(q.X, q.Y); free(box) {
					found = true
					break
				}
			}
			if found || name == "" || len(pieces) < 2 {
				break
			}
			pieces = slices.Delete(pieces, 1, 2) // the name without its addresses
			name = ""
		}
		if !found {
			continue
		}
		kit.Fill(gtx, faded(kit.Mix(hue, c.Card, 0.16), a.there), box, h/2)
		edge := kit.Mix(hue, c.Bg, 0.7)
		if p.net == a.net.Prefix {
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
		p.tags = append(p.tags, netTag{a.net.Prefix, box})
	}
}

// troubles counts the devices of a network that do not answer, and those with
// an alert.
func (p *topoPage) troubles(n *topology.Network) (silent, alerted int) {
	for _, id := range n.Nodes {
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

// tagAt is the network whose name is at a point of the canvas.
func (p *topoPage) tagAt(pos f32.Point) string {
	for i := len(p.tags) - 1; i >= 0; i-- {
		if pos.Round().In(p.tags[i].box) {
			return p.tags[i].prefix
		}
	}
	return ""
}

// netUnder is the network drawn at a place of the drawing, the smallest when
// there are several.
func (p *topoPage) netUnder(at topoPoint, now time.Time) string {
	best, corners := "", 0
	for _, a := range p.areas(now) {
		if within(at, a.corners, a.pad) && (best == "" || len(a.net.Nodes) < corners) {
			best, corners = a.net.Prefix, len(a.net.Nodes)
		}
	}
	return best
}

// fills says whether a network is all there is to see: there is nothing beside
// it to move the map by.
func (p *topoPage) fills(prefix string, now time.Time) bool {
	size := layout.FPt(p.canvas)
	for _, a := range p.areas(now) {
		if a.net.Prefix != prefix {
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

// chooseNetwork describes a network beside the map.
func (p *topoPage) chooseNetwork(prefix string) {
	p.choose(chosen{net: prefix})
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
			u.network.view.Selected = netIPScan
		}
		if p.goTo.Clicked(gtx) {
			p.flyToNetwork(gtx.Now, p.net)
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
			p.chooseNetwork(prefix)
			p.flyToNetwork(gtx.Now, prefix)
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
	if m := p.shown(); p.follow.Clicked(gtx) && p.reading == nil && m.Depth < everyHop {
		m.Depth++
		p.depth.Selected = m.Depth
		p.touch(0)
		u.readMap(m, p.devicesOf(m), true, true)
	}
}

// zoomAbout zooms about the middle of the canvas.
func (p *topoPage) zoomAbout(now time.Time, by float64) {
	from := p.view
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
		p.show(now, chosen{node: id})
		p.flyTo(now, q.X-spotRoom, q.Y-spotRoom, q.X+spotRoom, q.Y+spotRoom, max(p.view.scale, 1.2*p.readable()))
	}
}

func (p *topoPage) flyToNetwork(now time.Time, prefix string) {
	n := p.netAt[prefix]
	if n == nil {
		return
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, id := range n.Nodes {
		if q := p.pos[id]; q != nil {
			minX, minY, maxX, maxY = min(minX, q.X), min(minY, q.Y), max(maxX, q.X), max(maxY, q.Y)
		}
	}
	if minX <= maxX {
		const room = 1.6 * areaPad
		p.show(now, chosen{net: prefix})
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
	if m.Depth >= everyHop || p.walked[m.ID].IsZero() {
		return 0
	}
	for i := range p.all.Nodes {
		if o := &p.all.Nodes[i]; !o.Managed && !farEnd(o.Kind) && o.Address != "" && p.unanswered[m.ID][o.Address] == "" {
			n++
		}
	}
	return n
}

// matches says whether a device is one looked for: by its names, its
// addresses, its network, its vendor or what it says it is.
func (u *ui) matches(n *topology.Node, text string) bool {
	p := &u.network.topo
	has := func(s string) bool { return s != "" && strings.Contains(strings.ToLower(s), text) }
	if has(p.nameOf(n, &u.anon)) || has(u.anon.shownAddr(n.Address)) {
		return true
	}
	if u.anon.on {
		return false
	}
	net := p.netOf[n.ID]
	return has(n.Name) || has(n.Vendor) || has(n.Descr) || slices.ContainsFunc(p.addresses[n.ID], has) || has(net) || has(p.doc.Names[net])
}

// lookedFor is what is typed to find, and the devices it finds in the order of
// the map.
func (u *ui) lookedFor() (string, []string) {
	p := &u.network.topo
	text := strings.ToLower(strings.TrimSpace(p.find.Text()))
	if text == "" || p.graph == nil {
		return "", nil
	}
	found := []string{}
	for i := range p.all.Nodes {
		// What a switch holds is found on it.
		if n := &p.all.Nodes[i]; p.drawnAs(n.ID) != "" && u.matches(n, text) {
			found = append(found, n.ID)
		}
	}
	return text, found
}

// mapFindUpdate goes from one device found to the next with Return, and lets go
// of what is looked for with Escape.
func (u *ui) mapFindUpdate(gtx C) {
	p := &u.network.topo
	p.find.SingleLine, p.find.Submit = true, true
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
	if _, found := u.lookedFor(); len(found) > 0 {
		p.found = found[(slices.Index(found, p.found)+1)%len(found)]
		p.choose(chosen{node: p.found})
		p.flyToDevice(gtx.Now, p.drawnAs(p.found))
	}
}

// netDetails is the network chosen: its name, which is given here, its
// devices, who routes it, and what looks for more of them.
func (u *ui) netDetails(prefix string) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	n := p.netAt[prefix]
	title := cmp.Or(p.networkName(prefix, &u.anon), u.anon.shownNetwork(prefix))
	hue := c.Muted
	if n != nil {
		hue = p.hueOf(prefix, c)
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				s := gtx.Dp(30)
				kit.Fill(gtx, kit.Mix(hue, c.Card, 0.16), image.Rectangle{Max: image.Pt(s, s)}, s/2)
				kit.Outline(gtx, hue, image.Rectangle{Max: image.Pt(s, s)}, s/2, gtx.Dp(1))
				off := op.Offset(image.Pt((s-gtx.Dp(16))/2, (s-gtx.Dp(16))/2)).Push(gtx.Ops)
				icon.Layout(gtx, "globe", 16, c.Text)
				off.Pop()
				return D{Size: image.Pt(s, s)}
			}),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(14, c.Text, title).Bold().Wrapped(2).Layout),
					layout.Rigid(th.Code(12, c.Muted, u.anon.shownNetwork(prefix)).Layout),
				)
			}),
		)
	}}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	if !u.anon.on {
		add(10, th.Field(&p.netName, tr.T("native.map.netName")).WithIcon("tag").Layout)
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
			if can {
				parts = append(parts, th.Button(&p.search, kit.Tertiary, tr.T("network.discovery")).WithIcon("search").Smaller().Layout,
					th.Button(&p.scan, kit.Tertiary, tr.T("network.ipScanner")).WithIcon("search").Smaller().Layout)
			}
			return kit.Flow(gtx, 8, parts...)
		})
	}
	if n == nil {
		return rows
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

// mapNetworkRow is a network a device is on, which goes to it.
func (u *ui) mapNetworkRow(prefix string) layout.Widget {
	p := &u.network.topo
	th := u.th
	c := th.C
	if p.toNets == nil {
		p.toNets = map[string]*widget.Clickable{}
	}
	click := clickOf(p.toNets, prefix)
	name := p.networkName(prefix, &u.anon)
	hue := c.Muted
	if p.netAt[prefix] != nil {
		hue = p.hueOf(prefix, c)
	}
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{net: prefix}, func(gtx C) D {
				children := []layout.FlexChild{
					layout.Rigid(func(gtx C) D { return th.Mark(gtx, hue, 8) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
				}
				if name != "" {
					children = append(children, layout.Flexed(1, th.Label(13, c.Text, name).Layout), layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(th.Code(11, c.Muted, prefix).Layout))
				} else {
					children = append(children, layout.Flexed(1, th.Code(12, c.Text, u.anon.shownNetwork(prefix)).Layout))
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
