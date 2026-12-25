package native

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// A group can be folded: drawn as one bubble that says how many devices it is
// and how they are, the links that leave them leaving from it. Nothing else
// changes. What the map knows, its paths, its weak points and what is counted
// are of all its devices, and each keeps its place for when the group is opened.

// foldKind is the kind of what a folded group is drawn as, which is no device.
const foldKind = "fold"

// foldPrefix begins its ID, where a device's begins with d: or n:.
const foldPrefix = "g:"

func foldID(key string) string { return foldPrefix + key }
func isFold(id string) bool    { return strings.HasPrefix(id, foldPrefix) }

// foldLeast is how few devices are not worth a bubble.
const foldLeast = 2

// mapFolds is what the page keeps of them.
type mapFolds struct {
	// folds are the groups drawn folded, by the ID of what they are drawn as.
	folds map[string]*mapFold
	// endOf has, for each device whose links are drawn as one line with others,
	// the group that line leaves from.
	endOf map[string]string
	// opening says that a group is opened, and may need room.
	opening bool
	// tapped is the group last clicked, and when: clicked again it is folded, or
	// opened.
	tapped   string
	tappedAt time.Duration

	foldMenu, foldThis, foldHere widget.Clickable
	foldTip                      kit.Tip
}

// mapFold is a group drawn as one.
type mapFold struct {
	key string
	// ids are the devices it stands for, those its switches hold included.
	ids  []string
	node topology.Node
	// room is how far it may be drawn from its middle without being on what is
	// beside it.
	room float64
}

// foldable says whether a group is worth drawing as one.
func (p *topoPage) foldable(key string) bool {
	o := p.groupAt[key]
	return o != nil && len(o.nodes) >= foldLeast
}

func (p *topoPage) isFolded(key string) bool { return slices.Contains(p.shown().Folded, key) }

// foldGroups has what is in a folded group held by what the group is drawn as.
// Seen alone, a part of the map is seen open: it is looked at for what is in it.
// What is behind a device may be most of the map, and stays as it was.
func (p *topoPage) foldGroups(only map[string]bool) {
	p.folds = nil
	m := p.shown()
	if len(m.Folded) == 0 || p.only != nil && p.only.kind != aloneBehind {
		return
	}
	p.folds = map[string]*mapFold{}
	for _, key := range m.Folded {
		if !p.foldable(key) {
			continue
		}
		f := &mapFold{key: key}
		for _, id := range p.groupAt[key].nodes {
			if p.held[id] == "" && (only == nil || only[id]) {
				p.held[id] = foldID(key)
				f.ids = append(f.ids, id)
			}
		}
		if len(f.ids) > 0 {
			p.folds[foldID(key)] = f
		}
	}
	for _, n := range p.all.Nodes {
		if f := p.folds[p.held[p.held[n.ID]]]; f != nil {
			f.ids = append(f.ids, n.ID)
		}
	}
	for id, f := range p.folds {
		if len(f.ids) < foldLeast {
			delete(p.held, f.ids[0])
			delete(p.folds, id)
			continue
		}
		f.node = topology.Node{ID: id, Kind: foldKind, Many: len(f.ids)}
		p.byID[id], p.groupOf[id] = &f.node, f.key
	}
}

// endsOf has the group each link's line leaves from: that of every device when
// the links between groups are joined, else those of the folded ones.
func (p *topoPage) endsOf() map[string]string {
	if m := p.shown(); m.Joined && m.gathered() {
		return p.groupOf
	}
	if len(p.folds) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, f := range p.folds {
		for _, id := range f.ids {
			out[id] = f.key
		}
	}
	return out
}

// standIn is what a device is drawn in: the bubble of its group, or itself.
func (p *topoPage) standIn(id string) string {
	if on := p.held[id]; isFold(on) {
		return on
	}
	return id
}

// laid is what is drawn as it is laid out: the links of a device in a folded
// group are the group's.
func (p *topoPage) laid() topology.Graph {
	g := *p.graph
	if len(p.folds) == 0 {
		return g
	}
	g.Links = slices.Clone(g.Links)
	for i := range g.Links {
		l := &g.Links[i]
		l.A, l.B = p.standIn(l.A), p.standIn(l.B)
	}
	return g
}

// ends are where a link is drawn from and to now.
func (p *topoPage) ends(l *topology.Link, now time.Time) (a, b topoPoint, ok bool) {
	x, y := p.drawnAs(l.A), p.drawnAs(l.B)
	if x == "" || y == "" {
		return a, b, false
	}
	return p.motion.at(x, now), p.motion.at(y, now), true
}

// standing is how many devices are drawn, those of a folded group each being one,
// and those the infrastructure holds being none.
func (p *topoPage) standing(counts func(kind string) bool) int {
	n := 0
	one := func(node *topology.Node) {
		if node != nil && (counts == nil || counts(node.Kind)) {
			n++
		}
	}
	for i := range p.graph.Nodes {
		node := &p.graph.Nodes[i]
		f := p.folds[node.ID]
		if f == nil {
			one(node)
			continue
		}
		for _, id := range f.ids {
			one(p.byID[id])
		}
	}
	return n
}

// countOf is how many of some devices are in each state, one that is shown as
// stopped being silent.
func (p *topoPage) countOf(ids []string) (count [mapStates]int) {
	for _, id := range ids {
		if n := p.byID[id]; n != nil {
			state := p.stateOf(n)
			if p.falls == id || p.cut[id] {
				state = mapSilent
			}
			count[state]++
		}
	}
	return count
}

// sound says that every device of a group answers, and that nothing is wrong
// with any: one that is only named by a neighbour is not known to be well.
func (p *topoPage) sound(key string) bool {
	o := p.groupAt[key]
	if o == nil {
		return false
	}
	// What its switches hold is folded with them.
	ids := slices.Clone(o.nodes)
	for _, id := range o.nodes {
		ids = append(ids, p.holds[id]...)
	}
	return p.countOf(ids)[mapAnswers] == len(ids)
}

// foldWhich are the groups that fold, or open, does something to: those that
// are not so yet, of all or of those with nothing wrong.
func (p *topoPage) foldWhich(on, sound bool) []string {
	var out []string
	for _, o := range p.groups {
		if p.foldable(o.key) && p.isFolded(o.key) != on && (!sound || p.sound(o.key)) {
			out = append(out, o.key)
		}
	}
	return out
}

// fold draws some groups folded, or opens them.
func (p *topoPage) fold(on bool, keys ...string) {
	if len(keys) == 0 {
		return
	}
	p.rest()
	m := p.shown()
	p.sway, p.before = nil, nil
	m.Folded = slices.DeleteFunc(m.Folded, func(key string) bool { return slices.Contains(keys, key) })
	if on {
		m.Folded = append(m.Folded, keys...)
		m.Folded = m.Folded[max(0, len(m.Folded)-maxNetworks):]
	} else {
		p.opening = true
		for _, id := range p.nodesOf(keys[0]) {
			if p.held[id] == foldID(keys[0]) {
				p.makeRoom = id
				break
			}
		}
	}
	p.stale, p.flow.soon = true, true
	p.touch(0)
}

// tap folds a group that is clicked twice, or opens it.
func (p *topoPage) tap(key string, at time.Duration) {
	again := p.tapped == key && at > 0 && at-p.tappedAt < doubleTap
	p.chooseGroup(key)
	if p.tapped, p.tappedAt = key, at; again && p.foldable(key) {
		p.tapped = ""
		p.fold(!p.isFolded(key), key)
	}
}

// doubleTap is how close two clicks are one gesture.
const doubleTap = 350 * time.Millisecond

// middleOf is the middle of the places some devices have, ok when any has one.
func middleOf(ids []string, spots map[string]mapSpot) (mid topoPoint, ok bool) {
	low, high := topoPoint{math.Inf(1), math.Inf(1)}, topoPoint{math.Inf(-1), math.Inf(-1)}
	for _, id := range ids {
		if s, has := spots[id]; has {
			low, high, ok = topoPoint{min(low.X, s.X), min(low.Y, s.Y)}, topoPoint{max(high.X, s.X), max(high.Y, s.Y)}, true
		}
	}
	return topoPoint{(low.X + high.X) / 2, (low.Y + high.Y) / 2}, ok
}

// foldSpots gives what a group is drawn as the place its devices had, when it has
// just been folded, and forgets that of one that is open.
func (p *topoPage) foldSpots(m *netMap) {
	maps.DeleteFunc(m.Spots, func(id string, _ mapSpot) bool {
		key, ok := strings.CutPrefix(id, foldPrefix)
		return ok && !slices.Contains(m.Folded, key)
	})
	for id, f := range p.folds {
		if _, ok := m.Spots[id]; ok {
			continue
		}
		if mid, ok := middleOf(f.ids, m.Spots); ok {
			hand := slices.ContainsFunc(f.ids, func(id string) bool { return m.Spots[id].Hand })
			m.Spots[id] = mapSpot{X: min(max(mid.X, 0), m.W), Y: min(max(mid.Y, 0), m.H), Hand: hand}
		}
	}
}

// followFolds has the devices of a folded group go with it, each where it was
// from the others: opened, it is as it was left, where it is now. Those of one
// that was never drawn open are given places.
func (p *topoPage) followFolds() {
	m := p.shown()
	for id, f := range p.folds {
		at := p.pos[id]
		if at == nil {
			continue
		}
		f.room = math.Inf(1)
		for other, q := range p.pos {
			if other == id {
				continue
			}
			d := math.Hypot(q.X-at.X, q.Y-at.Y)
			if isFold(other) {
				d /= 2
			} else {
				d -= p.radiusOf(other) + nameUnder
			}
			f.room = min(f.room, d)
		}
		in := slices.DeleteFunc(slices.Clone(f.ids), func(n string) bool { return p.held[n] != id })
		mid, ok := middleOf(in, m.Spots)
		if !ok {
			b := block{ids: in}
			b.arrange(topology.Graph{Links: p.all.Links}, nil, true)
			for i, n := range in {
				m.Spots[n] = mapSpot{X: at.X + b.at[i].X, Y: at.Y + b.at[i].Y}
			}
			continue
		}
		dx, dy := at.X-mid.X, at.Y-mid.Y
		if math.Abs(dx)+math.Abs(dy) < 0.01 {
			continue
		}
		for _, n := range in {
			if s, ok := m.Spots[n]; ok {
				s.X, s.Y = s.X+dx, s.Y+dy
				m.Spots[n] = s
			}
		}
	}
}

// roomFor makes the drawing as large as the groups on it need, now that some are
// open.
func (p *topoPage) roomFor(m *netMap, of map[string]string) {
	in := map[string][]string{}
	area, k := 0.0, 1.0
	for _, n := range p.graph.Nodes {
		if of[n.ID] != "" && !isFold(n.ID) {
			in[of[n.ID]] = append(in[of[n.ID]], n.ID)
			continue
		}
		r := spotRoom * 0.45
		if isFold(n.ID) {
			r = foldRadius(n.Many) + foldAround
		}
		area += 4 * r * r
	}
	for _, ids := range in {
		low, high := topoPoint{math.Inf(1), math.Inf(1)}, topoPoint{math.Inf(-1), math.Inf(-1)}
		for _, id := range ids {
			if s, ok := m.Spots[id]; ok {
				low, high = topoPoint{min(low.X, s.X), min(low.Y, s.Y)}, topoPoint{max(high.X, s.X), max(high.Y, s.Y)}
			}
		}
		if low.X <= high.X {
			const pad = 2*blockPad + blockGap
			w, h := high.X-low.X+pad, high.Y-low.Y+pad
			area += w * h
			k = max(k, w/m.W, h/m.H)
		}
	}
	// Bubbles leave room between them that nothing else can have.
	if k = max(k, math.Sqrt(1.3*area/(m.W*m.H))); k > 1 {
		m.grow(k)
		p.touch(0)
	}
}

// foldRadius is how large a group of so many devices is drawn, in units.
func foldRadius(devices int) float64 {
	return min(22+5*math.Log2(float64(max(devices, 1))), 66)
}

// foldAround is the room it keeps, for its name and what is written beside it.
const foldAround = 40

// foldSeen is how small a bubble is drawn, in dp, where it has the room: a map
// seen from far is what groups are folded for.
const foldSeen = 24

func (p *topoPage) foldDrawn(f *mapFold, unit float32) float32 {
	return max(float32(foldRadius(len(f.ids)))*unit, min(foldSeen*p.dp, float32(0.9*f.room)*unit))
}

// share is a state's part of the ring of a bubble, from the top on.
type share struct {
	state    mapState
	from, to float64
}

// sharesOf are the parts of the ring, what is wrong first. One device among a
// hundred is a sliver nobody would see: what is wrong has a part that shows.
func sharesOf(count [mapStates]int) []share {
	const least = 0.05
	whole, parts := 0.0, [mapStates]float64{}
	for state, n := range count {
		parts[state] = float64(n)
		whole += float64(n)
	}
	if whole == 0 {
		return nil
	}
	sum := 0.0
	for state := range parts {
		if parts[state] /= whole; parts[state] > 0 && mapState(state) >= mapAlerted {
			parts[state] = max(parts[state], least)
		}
		sum += parts[state]
	}
	var out []share
	at := 0.0
	for _, state := range []mapState{mapSilent, mapAlerted, mapAnswers, mapUnasked, mapHeard} {
		if k := parts[state] / sum; k > 0 {
			out = append(out, share{state, at, at + k})
			at += k
		}
	}
	return out
}

// sector is the part of a ring from one part of its turn to another, as a line
// around it.
func sector(o topoPoint, in, out, from, to float64) []topoPoint {
	n := max(int(math.Ceil((to-from)*72)), 2)
	line := make([]topoPoint, 0, 2*n+2)
	at := func(r, k float64) {
		s, c := math.Sincos(2*math.Pi*k - math.Pi/2)
		line = append(line, topoPoint{o.X + r*c, o.Y + r*s})
	}
	for i := range n + 1 {
		at(out, from+(to-from)*float64(i)/float64(n))
	}
	for i := range n + 1 {
		at(in, to-(to-from)*float64(i)/float64(n))
	}
	return line
}

// foldRing is how much of a bubble's radius its ring is.
const foldRing = 0.17

// ringParts are the parts of the ring of a bubble of radius r, apart from each
// other by gap.
func ringParts(o topoPoint, r, wide, gap float64, count [mapStates]int, c kit.Colours) (lines [][]topoPoint, cols []color.NRGBA) {
	shares := sharesOf(count)
	apart := gap / (2 * math.Pi * r)
	if len(shares) < 2 {
		apart = 0
	}
	for _, s := range shares {
		col, _ := ringColours(s.state, c)
		lines, cols = append(lines, sector(o, r-wide, r, s.from+apart/2, max(s.to-apart/2, s.from+apart/2))), append(cols, col)
	}
	return lines, cols
}

// drawFold draws a folded group: how its devices are around it, how many there
// are in it, and what is wrong beside it.
func (u *ui) drawFold(gtx C, f *mapFold, o f32.Point, grow float32, k float64, unit float32) {
	p := &u.network.topo
	c := u.th.C
	hue := p.hueOf(f.key, c)
	r := p.foldDrawn(f, unit) * grow
	if p.net == f.key || p.marks.pointed.net == f.key {
		// Blended in linear light: see drawAreas.
		glow := 0.13
		if c.Dark {
			glow = 0.075
		}
		for j := range 4 {
			fillLine(gtx, shapeLine(shapeDisc, o, r+float32(4-j)*2.6*p.dp), faded(kit.Wash(hue, glow), k))
		}
		topoCircle(gtx, o, r+3.5*p.dp, 2*p.dp, faded(hue, k))
	}
	if p.marks.gone.net == f.key {
		for _, w := range p.waves(gtx.Now) {
			topoCircle(gtx, o, r+38*p.dp*float32(w.far), 3*p.dp, waving(c, 0.85*w.k))
		}
	}
	// On the background, so that no line runs through it.
	fillLine(gtx, shapeLine(shapeDisc, o, r+1.5*p.dp), faded(c.Bg, k))
	wide := max(foldRing*r, 3*p.dp)
	fillLine(gtx, shapeLine(shapeDisc, o, r-wide-1*p.dp), faded(kit.Mix(hue, c.Card, 0.22), k))
	count := p.countOf(f.ids)
	lines, cols := ringParts(topoPoint{float64(o.X), float64(o.Y)}, float64(r), float64(wide), float64(1.6*p.dp), count, c)
	for i, line := range lines {
		points := make([]f32.Point, len(line))
		for j, q := range line {
			points[j] = f32.Pt(float32(q.X), float32(q.Y))
		}
		fillLine(gtx, points, faded(cols[i], k))
	}

	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	inside := r - wide
	side := inside * 0.62
	size := inside * 0.72
	if side < 11*p.dp {
		side, size = 0, inside*0.95
	}
	m := op.Record(gtx.Ops)
	dims := u.th.Label(unit2sp(gtx, max(size, 7*p.dp)), faded(c.Text, k), strconv.Itoa(len(f.ids))).Bold().Layout(lgtx)
	call := m.Stop()
	top := o.Y - (side+float32(dims.Size.Y))/2
	if side > 0 {
		by, _ := cutKey(f.key)
		off := op.Offset(image.Pt(int(o.X-side/2), int(top+0.12*side))).Push(gtx.Ops)
		icon.Layout(gtx, gatherIcon(by), unit2dp(gtx, side), faded(c.TextLight, k))
		off.Pop()
	}
	off := op.Offset(image.Pt(int(o.X)-dims.Size.X/2, int(top+side))).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()

	// What is wrong is said by a figure and not by the colour alone.
	at := image.Pt(int(o.X+0.5*r), int(o.Y-r))
	for _, mark := range foldMarks(count) {
		m := op.Record(gtx.Ops)
		dims := u.th.Label(unit2sp(gtx, min(max(10.5*unit, float32(gtx.Sp(10))), float32(gtx.Sp(15)))), faded(c.OnStatus, k), mark.text).Bold().Layout(lgtx)
		call := m.Stop()
		high := dims.Size.Y + gtx.Dp(1)
		box := image.Rect(0, 0, max(high, dims.Size.X+int(0.7*float32(high))), high).Add(at.Sub(image.Pt(0, high/2)))
		col, _ := ringColours(mark.state, c)
		kit.Fill(gtx, faded(c.Bg, k), box.Inset(-gtx.Dp(1)), high/2+gtx.Dp(1))
		kit.Fill(gtx, faded(col, k), box, high/2)
		off := op.Offset(box.Min.Add(image.Pt((box.Dx()-dims.Size.X)/2, (high-dims.Size.Y)/2))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		at.X = box.Max.X + gtx.Dp(3)
	}
}

// svgFold is the same in an SVG file.
func (u *ui) svgFold(b *strings.Builder, f *mapFold, o topoPoint, faint string) {
	p, c := &u.network.topo, u.th.C
	hex := func(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	r, hue, count := p.radiusOf(foldID(f.key)), p.hueOf(f.key, c), p.countOf(f.ids)
	fmt.Fprintf(b, `<g transform="translate(%.2f %.2f)"%s><title>%s</title><circle r="%.2f" fill="%s"/>`,
		o.X, o.Y, faint, html.EscapeString(u.groupTitle(f.key)), r, hex(kit.Mix(hue, c.Card, 0.22)))
	lines, cols := ringParts(topoPoint{}, r, foldRing*r, 1.6, count, c)
	for i, line := range lines {
		var points strings.Builder
		for _, q := range line {
			fmt.Fprintf(&points, "%.2f,%.2f ", q.X, q.Y)
		}
		fmt.Fprintf(b, `<polygon points="%s" fill="%s"/>`, strings.TrimSpace(points.String()), hex(cols[i]))
	}
	fmt.Fprintf(b, `<text y="%.2f" font-size="%.1f" font-weight="bold" text-anchor="middle" fill="%s">%d</text>`, r*0.22, r*0.62, hex(c.Text), len(f.ids))
	x := 0.5 * r
	for _, mark := range foldMarks(count) {
		col, _ := ringColours(mark.state, c)
		w := float64(8 + 7*len(mark.text))
		fmt.Fprintf(b, `<rect x="%.2f" y="%.2f" width="%.0f" height="15" rx="7.5" fill="%s"/><text x="%.2f" y="%.2f" font-size="10" font-weight="bold" text-anchor="middle" fill="%s">%s</text>`,
			x, -r-7.5, w, hex(col), x+w/2, -r+3.5, hex(c.OnStatus), mark.text)
		x += w + 3
	}
	b.WriteString("</g>\n")
}

// foldMark is how many devices of a folded group are wrong in one way.
type foldMark struct {
	state mapState
	text  string
}

func foldMarks(count [mapStates]int) (out []foldMark) {
	if n := count[mapSilent]; n > 0 {
		out = append(out, foldMark{mapSilent, "! " + countUpTo(n)})
	}
	if n := count[mapAlerted]; n > 0 {
		out = append(out, foldMark{mapAlerted, countUpTo(n)})
	}
	return out
}

// foldEntries are what the menus offer to do with all the groups.
func (u *ui) foldEntries(m *mapMenu) {
	p, tr := &u.network.topo, u.tr
	offer := func(glyph, label string, on, sound bool) {
		var do func(gtx C)
		if keys := p.foldWhich(on, sound); len(keys) > 0 {
			do = func(gtx C) { p.fold(on, keys...) }
		}
		m.add(glyph, label, do)
	}
	offer("chevrons-down-up", tr.T("native.map.foldAll"), true, false)
	offer("check", tr.T("native.map.foldSound"), true, true)
	offer("chevrons-up-down", tr.T("native.map.openAll"), false, false)
}

// foldEntry offers to fold a group, or to open it.
func (u *ui) foldEntry(m *mapMenu, key string) {
	p, tr := &u.network.topo, u.tr
	if !p.foldable(key) {
		return
	}
	if p.isFolded(key) {
		m.add("chevrons-up-down", tr.T("native.map.openGroup"), func(gtx C) { p.fold(false, key) })
	} else {
		m.add("chevrons-down-up", tr.T("native.map.foldGroup"), func(gtx C) { p.fold(true, key) })
	}
}

// foldButton is the same beside the map.
func (u *ui) foldButton(key string) layout.Widget {
	p, tr := &u.network.topo, u.tr
	if !p.foldable(key) {
		return nil
	}
	if p.isFolded(key) {
		return u.th.Button(&p.foldThis, kit.Tertiary, tr.T("native.map.openGroup")).WithIcon("chevrons-up-down").Smaller().Layout
	}
	return u.th.Button(&p.foldThis, kit.Tertiary, tr.T("native.map.foldGroup")).WithIcon("chevrons-down-up").Smaller().Layout
}

// foldedIn says, of a device that is not drawn for its group is folded, where it
// is, and offers to open it.
func (u *ui) foldedIn(id string) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	f := p.folds[p.drawnAs(id)]
	if f == nil {
		return nil
	}
	return func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Label(12, th.C.Muted, tr.T("native.map.foldedIn", "group", u.groupTitle(f.key))).Wrapped(2).Layout,
			th.Button(&p.foldHere, kit.Tertiary, tr.T("native.map.openGroup")).WithIcon("chevrons-up-down").Smaller().Layout)
	}
}

// foldUpdate reads the buttons that fold and open.
func (u *ui) foldUpdate(gtx C) {
	p := &u.network.topo
	if p.foldMenu.Clicked(gtx) {
		m := &p.menu
		m.items, m.acts = nil, nil
		u.foldEntries(m)
		m.Open(u.th)
	}
	if p.foldThis.Clicked(gtx) && p.net != "" {
		p.fold(!p.isFolded(p.net), p.net)
	}
	if p.foldHere.Clicked(gtx) {
		if f := p.folds[p.drawnAs(p.selected)]; f != nil {
			p.fold(false, f.key)
		}
	}
}

// mapKeys are what the map answers to on the keyboard: function keys, which are
// nothing that is typed in a field.
var mapKeys = []event.Filter{key.Filter{Name: key.NameF8, Optional: key.ModShift}, key.Filter{Name: key.NameF9, Optional: key.ModShift}, backKey}

// mapKey does what one of them asks for, when the map is what is looked at.
func (u *ui) mapKey(gtx C, e key.Event) bool {
	p := &u.network.topo
	back := e.Name == backKey.Name && e.Modifiers.Contain(backKey.Required)
	if e.Name != key.NameF8 && e.Name != key.NameF9 && !back || tabs[u.tab.Selected].id != tabNetwork || u.network.view.Selected != netTopology || p.graph == nil {
		return false
	}
	if back {
		return p.toParent()
	}
	if e.Name == key.NameF8 {
		step := 1
		if e.Modifiers.Contain(key.ModShift) {
			step = -1
		}
		u.stepProblem(gtx.Now, step)
		return true
	}
	if e.Modifiers.Contain(key.ModShift) {
		// All of them: folded, and open again once they all are.
		if keys := p.foldWhich(true, false); len(keys) > 0 {
			p.fold(true, keys...)
		} else {
			p.fold(false, p.foldWhich(false, false)...)
		}
		return true
	}
	group := p.net
	if group == "" && p.selected != "" {
		group = p.groupOf[p.selected]
	}
	if p.foldable(group) {
		p.chooseGroup(group)
		p.fold(!p.isFolded(group), group)
	}
	return true
}

// groupStates says how the devices of a group are, in the words of the legend.
func (u *ui) groupStates(o *mapGroup) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	count := p.countOf(o.nodes)
	var parts []func(C) D
	for _, s := range []struct {
		state mapState
		key   string
	}{{mapSilent, "native.map.silent"}, {mapAlerted, "native.map.alerted"}, {mapAnswers, "native.map.answers"},
		{mapUnasked, "native.map.unasked"}, {mapHeard, "native.map.heard"}} {
		if n := count[s.state]; n > 0 {
			col, _ := ringColours(s.state, c)
			word := tr.T(s.key, "count", n)
			parts = append(parts, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.Mark(gtx, col, 9) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(12, c.Text, word).Layout))
			})
		}
	}
	return func(gtx C) D { return kit.Flow(gtx, 12, parts...) }
}
