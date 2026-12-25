package native

import (
	"cmp"
	"image"
	"maps"
	"math"
	"slices"
	"strconv"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// What a network stands on is seen before what is plugged into it: the switches
// and the routers have shapes of their own, are as large as what hangs from
// them, and are named from as far as the map is seen. The map can be of them
// alone, each with how many devices it holds.

// mapCore is what the page knows of it.
type mapCore struct {
	// all is every device and link of the map, drawn or not; ties their ranks,
	// and tree who hangs from whom.
	all  *topology.Graph
	ties []linkRank
	tree mapTree
	// core are the devices the others hang from. held has the one that holds
	// each device that is not drawn, and holds those each holds.
	core  map[string]bool
	held  map[string]string
	holds map[string][]string
	// opened are the devices whose own are drawn all the same.
	opened map[string]bool
	// linkAt has the place of each link drawn among those drawn.
	linkAt map[string]int
}

// mapPlaces are the places of the devices in a view that is not shown: the whole
// map and its infrastructure are laid out each on its own, for each thing the
// devices are gathered by.
type mapPlaces struct {
	W     float64            `json:"w,omitempty"`
	H     float64            `json:"h,omitempty"`
	Spots map[string]mapSpot `json:"spots,omitempty"`
	Shape string             `json:"shape,omitempty"`
	From  []string           `json:"from,omitempty"`
}

// viewKey is what the places of a view are kept under: "site", "site core".
func viewKey(core bool, by string) string {
	key := cmp.Or(by, "network")
	if core {
		key += " core"
	}
	return key
}

func isView(key string) bool {
	return slices.ContainsFunc(mapGatherings, func(by string) bool { return key == viewKey(false, by) || key == viewKey(true, by) })
}

// mapTree is the map read as a tree, from the device that is nearest to all the
// others: how many devices are reached through each, itself one of them, and the
// one before it.
type mapTree struct {
	behind map[string]int
	up     map[string]string
	kids   map[string][]string
}

// under is a device and all that is reached through it.
func (t mapTree) under(id string) []string {
	out := []string{id}
	for i := 0; i < len(out); i++ {
		out = append(out, t.kids[out[i]]...)
	}
	return out
}

// coreDevices are the devices a network stands on: what says it is a switch or a
// router, and what says nothing and has several others on it.
func coreDevices(g *topology.Graph) map[string]bool {
	const several = 3
	beside := map[string]map[string]bool{}
	see := func(a, b string) {
		if beside[a] == nil {
			beside[a] = map[string]bool{}
		}
		beside[a][b] = true
	}
	for _, l := range g.Links {
		if l.A != l.B && l.Wired() {
			see(l.A, l.B)
			see(l.B, l.A)
		}
	}
	out := map[string]bool{}
	for _, n := range g.Nodes {
		switch n.Kind {
		case "switch", "router":
			out[n.ID] = true
		case "":
			if len(beside[n.ID]) >= several {
				out[n.ID] = true
			}
		}
	}
	return out
}

// foldOf has, for each device at the end of the network, the switch or the
// router it hangs from: what is between two of those stays, and so does what
// hangs from none.
func foldOf(g *topology.Graph, tree mapTree, core, opened map[string]bool) map[string]string {
	held := map[string]string{}
	stays := make(map[string]bool, len(core))
	for _, n := range g.Nodes {
		// So does what a site has its tunnels or its sessions with, or asks.
		stays[n.ID] = core[n.ID] || n.Kind == topology.KindGateway || n.Kind == topology.KindGateways || n.Kind == topology.KindPeer ||
			n.Kind == topology.KindServer || n.Kind == topology.KindSelf
	}
	for _, n := range g.Nodes {
		if stays[n.ID] {
			continue
		}
		on := tree.up[n.ID]
		for on != "" && !core[on] {
			on = tree.up[on]
		}
		if on == "" || opened[on] || slices.ContainsFunc(tree.under(n.ID), func(id string) bool { return stays[id] }) {
			continue
		}
		held[n.ID] = on
	}
	return held
}

// rank takes what is on the map, and what of it carries the rest.
func (p *topoPage) rank(all *topology.Graph) {
	p.all = all
	p.ties, p.tree = ranksOf(all)
	p.core = coreDevices(all)
	p.byID = make(map[string]*topology.Node, len(all.Nodes))
	for i := range all.Nodes {
		p.byID[all.Nodes[i].ID] = &all.Nodes[i]
	}
}

// sift gives what is drawn of what is on the map.
func (p *topoPage) sift(all *topology.Graph) *topology.Graph {
	p.held, p.holds = map[string]string{}, map[string][]string{}
	if p.shown().Core {
		p.held = foldOf(all, p.tree, p.core, p.opened)
		for _, n := range all.Nodes {
			if on := p.held[n.ID]; on != "" {
				p.holds[on] = append(p.holds[on], n.ID)
			}
		}
	}
	only := p.isolated()
	p.foldGroups(only)
	drawn := func(id string) bool { return p.held[id] == "" && (only == nil || only[id]) }
	g := &topology.Graph{}
	for _, n := range all.Nodes {
		if drawn(n.ID) {
			g.Nodes = append(g.Nodes, n)
		}
	}
	for _, o := range p.groups {
		if f := p.folds[foldID(o.key)]; f != nil {
			g.Nodes = append(g.Nodes, f.node)
		}
	}
	p.ranks, p.linkAt = nil, map[string]int{}
	for i, l := range all.Links {
		a, b := p.standIn(l.A), p.standIn(l.B)
		if a == b && a != l.A {
			continue // within a folded group
		}
		if (drawn(l.A) || isFold(a)) && (drawn(l.B) || isFold(b)) && p.only.has(l) {
			p.linkAt[linkKey(l)] = len(g.Links)
			g.Links, p.ranks = append(g.Links, l), append(p.ranks, p.ties[i])
		}
	}
	return g
}

// drawnAs is what stands for a device on the map: itself, the one that holds
// it, or the bubble of its group when that is folded. It is empty when none is
// drawn.
func (p *topoPage) drawnAs(id string) string {
	for range 3 {
		if p.pos[id] != nil {
			return id
		}
		id = p.held[id]
	}
	return ""
}

// showView goes to the whole map or to its infrastructure, its devices gathered by
// one thing or another, each view as it was left.
func (p *topoPage) showView(core bool, by string) {
	m := p.shown()
	if m.Core == core && m.Group == by {
		return
	}
	p.rest()
	p.sway, p.before, p.only = nil, nil, nil
	if m.Others == nil {
		m.Others = map[string]*mapPlaces{}
	}
	m.Others[viewKey(m.Core, m.Group)] = &mapPlaces{W: m.W, H: m.H, Spots: m.Spots, Shape: m.Shape, From: m.From}
	to := m.Others[viewKey(core, by)]
	delete(m.Others, viewKey(core, by))
	switch {
	case to != nil:
	case by == byNothing && m.Core == core:
		// Their outlines alone go.
		to = &mapPlaces{W: m.W, H: m.H, Spots: maps.Clone(m.Spots), Shape: m.Shape, From: m.From}
	default:
		to = &mapPlaces{Shape: m.Shape}
	}
	if m.Group != by {
		p.net, p.hues = "", nil
	}
	read := m.reads(layers.Vlans)
	m.Core, m.Group = core, by
	m.W, m.H, m.Spots, m.Shape, m.From = to.W, to.H, to.Spots, to.Shape, to.From
	if !read && m.reads(layers.Vlans) {
		p.layers.ensure()
		p.askLayer(layers.Vlans)
	}
	p.shape.Selected, p.by.Selected = max(0, slices.Index(mapShapes, m.Shape)), slices.Index(mapGatherings, by)
	p.opened, p.placedIn, p.stale, p.flow.soon = nil, nil, true, true
	p.opening, p.views.folds = false, foldsAsIs
	p.touch(0)
}

// The radius of a device, in units: one at the end of the network, one nobody
// says anything of, and what a switch or a router grows to.
const (
	endRadius, plainRadius, coreRadius = 15.0, 18.0, 31.0
	// nameUnder is how far under its circle a name is written, and iconPart how
	// much of its radius its icon is wide.
	nameUnder, iconPart = 16.0, 1.05
)

// radiusOf is how large a device is on the drawing.
func (p *topoPage) radiusOf(id string) float64 {
	n := p.byID[id]
	switch {
	case n != nil && n.Kind == foldKind:
		return foldRadius(n.Many)
	case p.core[id]:
		// In steps: each size is another picture.
		return min(20+2*math.Round(0.9*math.Log2(float64(max(p.tree.behind[id], 1)))), coreRadius)
	case n == nil || n.Kind == "":
		return plainRadius
	}
	return endRadius
}

// drawnRadius is how large it is drawn, in pixels: a switch is seen however far
// the map is.
func (p *topoPage) drawnRadius(id string, unit float32) float32 {
	r := float32(p.radiusOf(id)) * unit
	if p.core[id] {
		r = max(r, 6.5*p.dp)
	} else if f := p.folds[id]; f != nil {
		r = p.foldDrawn(f, unit)
	}
	return r
}

// The shapes: a disc, a switch's square and a router's diamond, their corners
// round.
type deviceShape int

const (
	shapeDisc deviceShape = iota
	shapeSquare
	shapeDiamond
)

func shapeOf(kind string) deviceShape {
	switch kind {
	case "switch":
		return shapeSquare
	case "router":
		return shapeDiamond
	}
	return shapeDisc
}

// A square is a little smaller than the disc it stands for, and a diamond is as
// large: they look alike.
const (
	squareSide, squareCorner   = 0.92, 0.34
	diamondSide, diamondCorner = 0.88, 0.26
	// diamondReach is how far its points go.
	diamondReach = (diamondSide-diamondCorner)*math.Sqrt2 + diamondCorner
)

// inShape is how far inside the shape of radius r a point is, from its middle.
func inShape(s deviceShape, p f32.Point, r float32) float32 {
	side, corner := float32(squareSide)*r, float32(squareCorner)*r
	switch s {
	case shapeDisc:
		return r - length(p)
	case shapeDiamond:
		side, corner = diamondSide*r, diamondCorner*r
		p = f32.Pt((p.X+p.Y)*math.Sqrt2/2, (p.Y-p.X)*math.Sqrt2/2)
	}
	x, y := float32(math.Abs(float64(p.X)))-side+corner, float32(math.Abs(float64(p.Y)))-side+corner
	return corner - length(f32.Pt(max(x, 0), max(y, 0))) - min(max(x, y), 0)
}

// shapeLine is the outline of a shape around o, its first point not repeated.
func shapeLine(s deviceShape, o f32.Point, r float32) []f32.Point {
	if s == shapeDisc {
		out := make([]f32.Point, int(min(max(r, 12), 72)))
		for i := range out {
			sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(len(out)))
			out[i] = o.Add(f32.Pt(r*float32(cos), r*float32(sin)))
		}
		return out
	}
	side, corner, turn := squareSide*r, squareCorner*r, 0.0
	if s == shapeDiamond {
		side, corner, turn = diamondSide*r, diamondCorner*r, math.Pi/4
	}
	const each = 7
	out := make([]f32.Point, 0, 4*each)
	ts, tc := math.Sincos(turn)
	for q, at := range []f32.Point{{X: 1, Y: 1}, {X: -1, Y: 1}, {X: -1, Y: -1}, {X: 1, Y: -1}} {
		for i := range each {
			sin, cos := math.Sincos(math.Pi / 2 * (float64(q) + float64(i)/(each-1)))
			x := float64(at.X*(side-corner)) + float64(corner)*cos
			y := float64(at.Y*(side-corner)) + float64(corner)*sin
			out = append(out, o.Add(f32.Pt(float32(x*tc-y*ts), float32(x*ts+y*tc))))
		}
	}
	return out
}

// dashesOf cuts a closed line in dashes, as many as go round it whole.
func dashesOf(line []f32.Point, dash, gap float32) [][]f32.Point {
	line = append(slices.Clone(line), line[0])
	whole := float32(0)
	for i := 1; i < len(line); i++ {
		whole += length(line[i].Sub(line[i-1]))
	}
	n := max(int(whole/(dash+gap)), 1)
	out := make([][]f32.Point, n)
	for i := range out {
		from := whole * float32(i) / float32(n)
		for j := range 4 {
			out[i] = append(out[i], partWay(line, from+dash*float32(j)/3))
		}
	}
	return out
}

// worstOf is the state of what a device holds that needs looking at the most.
func (p *topoPage) worstOf(ids []string) (worst mapState, count int) {
	worst = mapHeard
	for _, id := range ids {
		n := p.byID[id]
		if n == nil {
			continue
		}
		switch state := p.stateOf(n); state {
		case mapSilent, mapAlerted:
			if count++; state > worst {
				worst = state
			}
		}
	}
	return worst, count
}

// heldColour is what a device holds, in the colour of the worst of it.
func (p *topoPage) heldColour(ids []string, c kit.Colours) kit.State {
	switch worst, _ := p.worstOf(ids); worst {
	case mapSilent:
		return kit.StateBad
	case mapAlerted:
		return kit.StateWarn
	}
	return kit.StateUnknown
}

// drawHeld writes, beside each device, how many it holds that are not drawn, in
// the colour of the worst of them.
func (u *ui) drawHeld(gtx C, at func(topoPoint) f32.Point, unit float32, shown func(string) float64, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	size := min(max(10*unit, float32(gtx.Sp(10))), float32(gtx.Sp(15)))
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	for i := range p.graph.Nodes {
		id := p.graph.Nodes[i].ID
		held := p.holds[id]
		if len(held) == 0 || p.pos[id] == nil {
			continue
		}
		k := shown(id)
		o, r := at(p.motion.at(id, gtx.Now)), p.drawnRadius(id, unit)
		edge := c.Kind(p.heldColour(held, c))
		m := op.Record(gtx.Ops)
		dims := u.th.Label(unit2sp(gtx, size), faded(c.Text, k), "+"+strconv.Itoa(len(held))).Bold().Layout(lgtx)
		call := m.Stop()
		high := dims.Size.Y + int(size*0.2)
		wide := max(high, dims.Size.X+int(size*0.7))
		box := image.Rect(0, 0, wide, high).Add(image.Pt(int(o.X+r*0.75), int(o.Y+r*0.8)-high/2))
		kit.Fill(gtx, faded(c.Card, k), box, high/2)
		kit.Outline(gtx, faded(edge, k), box, high/2, max(gtx.Dp(1), 1))
		off := op.Offset(box.Min.Add(image.Pt((wide-dims.Size.X)/2, (high-dims.Size.Y)/2))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		taken = append(taken, box)
	}
	return taken
}

// drawCoreNames writes the names of the switches and the routers on a map seen
// from too far to read the others, the one with the most behind it first; one
// that would be on something else is not written until the map is seen from
// nearer.
func (u *ui) drawCoreNames(gtx C, at func(topoPoint) f32.Point, unit float32, shown func(string) float64, lits map[string]lit, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	var order []string
	for _, n := range p.graph.Nodes {
		if p.core[n.ID] && p.pos[n.ID] != nil {
			order = append(order, n.ID)
			o, r := at(p.motion.at(n.ID, gtx.Now)), p.drawnRadius(n.ID, unit)
			taken = append(taken, image.Rect(int(o.X-r), int(o.Y-r), int(o.X+r), int(o.Y+r)))
		}
	}
	slices.SortStableFunc(order, func(a, b string) int { return p.tree.behind[b] - p.tree.behind[a] })
	seen := image.Rectangle{Max: gtx.Constraints.Max}
	for _, id := range order {
		k := shown(id) * p.motion.there(id, gtx.Now)
		o, r := at(p.motion.at(id, gtx.Now)), p.drawnRadius(id, unit)
		if _, over := lits[id]; !o.Round().In(seen) || k < 0.5 || over {
			continue
		}
		m := op.Record(gtx.Ops)
		dims := u.th.Label(10.5, faded(c.Text, k), p.nameOf(p.byID[id], &u.anon)).Layout(lgtx)
		call := m.Stop()
		pad := gtx.Dp(2)
		box := image.Rectangle{Max: dims.Size.Add(image.Pt(2*pad, 0))}.Add(image.Pt(int(o.X)-dims.Size.X/2-pad, int(o.Y+r)+pad))
		if slices.ContainsFunc(taken, box.Overlaps) {
			continue
		}
		taken = append(taken, box)
		kit.Fill(gtx, faded(kit.Wash(c.Bg, 0.8), k), box, 0)
		off := op.Offset(box.Min.Add(image.Pt(pad, 0))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	}
	return taken
}
