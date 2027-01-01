package native

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// What is chosen is lit: a glow under it, a ring of its own around the one that
// says its state, and its name in full. What the map has just gone to is shown
// for a moment, as somebody pointing at it would, and what a list's row is
// about while the pointer is on the row.

const (
	beaconRises = 150 * time.Millisecond
	beaconHolds = 1500 * time.Millisecond
	beaconLasts = 2100 * time.Millisecond
	// beaconWave is how long a ring takes to leave what is shown.
	beaconWave = 550 * time.Millisecond
)

// mapMarks are what is shown besides what is chosen.
type mapMarks struct {
	// gone is what the map went to last, and when.
	gone  chosen
	since time.Time
	// pointed is what the row under the pointer is about, and pointing what the
	// rows of this frame say of it.
	pointed, pointing chosen
}

// show has something of the map seen for a moment.
func (p *topoPage) show(now time.Time, c chosen) { p.marks.gone, p.marks.since = c, now }

// beacon is how much what the map went to is lit, 0 once it is over.
func (m *mapMarks) beacon(now time.Time) float64 {
	t := now.Sub(m.since)
	switch {
	case m.gone == chosen{} || t < 0 || t >= beaconLasts:
		return 0
	case t < beaconRises:
		return float64(t) / float64(beaconRises)
	case t < beaconHolds:
		return 1
	}
	return 1 - eased(float64(t-beaconHolds)/float64(beaconLasts-beaconHolds))
}

// marksUpdate has the frames go on while something is shown, and forgets it
// once it is over.
func (p *topoPage) marksUpdate(gtx C) {
	m := &p.marks
	if m.gone == (chosen{}) {
		return
	}
	end := m.since.Add(beaconLasts)
	switch {
	case !gtx.Now.Before(end):
		m.gone = chosen{}
	case p.doc.Still:
		gtx.Execute(op.InvalidateCmd{At: end})
	default:
		gtx.Execute(op.InvalidateCmd{})
	}
}

// pointedAt takes what the rows of the frame said is under the pointer. The map
// is drawn before them, so it is drawn again when that changed.
func (p *topoPage) pointedAt(gtx C) {
	m := &p.marks
	if m.pointing != m.pointed {
		m.pointed = m.pointing
		gtx.Execute(op.InvalidateCmd{})
	}
	m.pointing = chosen{}
}

// lit is how much each device is lit, those a link that is lit joins included,
// and whether for itself.
type lit struct {
	k   float64
	own bool
}

// litNow are the devices to light.
func (p *topoPage) litNow(now time.Time) map[string]lit {
	out := map[string]lit{}
	add := func(id string, k float64, own bool) {
		if id = p.drawnAs(id); id == "" || k <= 0 {
			return
		}
		was := out[id]
		out[id] = lit{max(was.k, k), was.own || own}
	}
	of := func(c chosen, k float64) {
		if c.node != "" {
			add(c.node, k, true)
		}
		if i, ok := p.linkAt[c.link]; ok && c.link != "" {
			add(p.graph.Links[i].A, k, false)
			add(p.graph.Links[i].B, k, false)
		}
	}
	of(chosen{node: p.selected, link: p.link}, 1)
	for _, id := range p.falls {
		of(chosen{node: id}, 1)
	}
	of(p.marks.pointed, 1)
	of(p.marks.gone, p.marks.beacon(now))
	return out
}

// linkLit is how much a link is lit for itself, and whether it is one of the
// device chosen.
func (p *topoPage) linkLit(l topology.Link, now time.Time) (k float64, ofChosen bool) {
	key := linkKey(l)
	if key == p.link || key == p.marks.pointed.link {
		k = 1
	}
	if key == p.marks.gone.link {
		k = max(k, p.marks.beacon(now))
	}
	return k, p.selected != "" && (l.A == p.selected || l.B == p.selected)
}

// standsBack is how much the others are there while something is shown.
func (p *topoPage) standsBack(now time.Time) func(id string) float64 {
	c := p.marks.gone
	k := p.marks.beacon(now)
	if k == 0 || c.node == "" && c.link == "" {
		return func(string) float64 { return 1 }
	}
	on := map[string]bool{p.drawnAs(c.node): true, p.drawnAs(p.selected): true}
	if i, ok := p.linkAt[c.link]; ok {
		on[p.graph.Links[i].A], on[p.graph.Links[i].B] = true, true
	}
	return func(id string) float64 {
		if on[id] {
			return 1
		}
		return 1 - 0.6*k
	}
}

// wave is a ring that leaves what is shown: how far it is, and how much of it
// is left.
type wave struct{ far, k float64 }

// waves are those on their way, none when nothing moves on the map.
func (p *topoPage) waves(now time.Time) []wave {
	t := now.Sub(p.marks.since) - mapFlies*2/3
	if p.doc.Still || p.marks.gone == (chosen{}) || t < 0 {
		return nil
	}
	var out []wave
	for i := range 3 {
		// Each leaves before the one before it is gone.
		if w := part(now, p.marks.since.Add(mapFlies*2/3+time.Duration(i)*beaconWave*4/5), beaconWave); w >= 0 && w < 1 {
			out = append(out, wave{eased(w), 1 - w})
		}
	}
	return out
}

// waving is a wave's colour when k of it is left. Blended in linear light, a
// dark colour is lost over a light background long before a light one is over a
// dark one.
func waving(c kit.Colours, k float64) color.NRGBA {
	if !c.Dark {
		k = math.Sqrt(k)
	}
	return faded(c.Accent, k)
}

// around is how far from a device its ring is.
func (p *topoPage) around(unit float32) float32 { return max(4.5*unit, 3*p.dp) }

// drawLit draws, under the devices, the glow and the ring of those that are lit.
func (u *ui) drawLit(gtx C, lits map[string]lit, at func(topoPoint) f32.Point, unit float32) {
	p := &u.network.topo
	c := u.th.C
	// Blended in linear light: see drawAreas.
	glow := 0.13
	if c.Dark {
		glow = 0.075
	}
	for i := range p.graph.Nodes {
		n := &p.graph.Nodes[i]
		l, ok := lits[n.ID]
		if !ok || p.pos[n.ID] == nil {
			continue
		}
		o, r, shape := at(p.motion.at(n.ID, gtx.Now)), p.drawnRadius(n.ID, unit), shapeOf(n.Kind)
		gap := p.around(unit)
		width, col := max(2.6*unit, 2*p.dp), faded(c.Accent, l.k)
		if l.own {
			for j := range 4 {
				fillLine(gtx, shapeLine(shape, o, r+gap*float32(5-j)*0.85), faded(kit.Wash(c.Accent, glow), l.k))
			}
		} else {
			width, col = max(1.6*unit, 1.2*p.dp), faded(c.Accent, 0.8*l.k)
		}
		strokeLoop(gtx, shapeLine(shape, o, r+gap), width, col, 0, 0)
	}
}

// drawBeacon draws, over everything, the rings that show what the map went to:
// one that closes on it while the map is on its way, then those that leave it.
func (u *ui) drawBeacon(gtx C, at func(topoPoint) f32.Point, unit float32) {
	p := &u.network.topo
	c := u.th.C
	gone := p.marks.gone
	if p.doc.Still || gone == (chosen{}) {
		return
	}
	rings := func(id string, most float32) {
		n := p.byID[id]
		if n == nil || p.pos[id] == nil {
			return
		}
		o, r, shape := at(p.motion.at(id, gtx.Now)), p.drawnRadius(id, unit)+p.around(unit), shapeOf(n.Kind)
		if t := part(gtx.Now, p.marks.since, mapFlies); t < 1 {
			strokeLoop(gtx, shapeLine(shape, o, r+2.4*most*float32(1-eased(t))), 2.5*p.dp, waving(c, 0.9*t), 0, 0)
		}
		for _, w := range p.waves(gtx.Now) {
			strokeLoop(gtx, shapeLine(shape, o, r+most*float32(w.far)), 3*p.dp, waving(c, 0.85*w.k), 0, 0)
		}
	}
	rings(p.drawnAs(gone.node), 38*p.dp)
	if i, ok := p.linkAt[gone.link]; ok {
		rings(p.graph.Links[i].A, 16*p.dp)
		rings(p.graph.Links[i].B, 16*p.dp)
	}
}

// glowLine draws the glow of a line that is lit, as much as k says, and the
// waves that leave it when it is what the map went to.
func (u *ui) glowLine(gtx C, halo *topoLines, line []f32.Point, first, last, thick float32, k float64, gone bool) {
	p := &u.network.topo
	c := u.th.C
	halo.narrows(line, first+18*thick, last+18*thick, faded(c.Accent, 0.12*k), 0, 0)
	halo.narrows(line, first+8*thick, last+8*thick, faded(c.Accent, 0.34*k), 0, 0)
	if gone {
		for _, w := range p.waves(gtx.Now) {
			wide := 34 * p.dp * float32(w.far)
			halo.narrows(line, first+wide, last+wide, faded(c.Accent, 0.3*w.k), 0, 0)
		}
	}
}

// drawLitNames writes the names of what is lit, however far the map is seen,
// over everything else: filled for what is lit for itself, and outlined for the
// two ends of a link.
func (u *ui) drawLitNames(gtx C, lits map[string]lit, at func(topoPoint) f32.Point, unit float32, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	size := min(max(12.5*unit, float32(gtx.Sp(12))), float32(gtx.Sp(24)))
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	for i := range p.graph.Nodes {
		n := &p.graph.Nodes[i]
		l, ok := lits[n.ID]
		if !ok || p.pos[n.ID] == nil || isFold(n.ID) { // whose name is on it already
			continue
		}
		fill, col := c.Fill, c.OnFill
		if !l.own {
			fill, col = c.Card, c.Text
		}
		o, r := at(p.motion.at(n.ID, gtx.Now)), p.drawnRadius(n.ID, unit)
		m := op.Record(gtx.Ops)
		dims := u.th.Label(unit2sp(gtx, size), faded(col, l.k), p.nameOf(n, &u.anon)).Bold().Layout(lgtx)
		call := m.Stop()
		if unit > 0 {
			p.labelW[n.ID] = float64(float32(dims.Size.X) / 2 / unit)
		}
		padX, padY := int(size*0.5), int(size*0.12)
		box := image.Rectangle{Max: dims.Size.Add(image.Pt(2*padX, 2*padY))}.
			Add(image.Pt(int(o.X)-dims.Size.X/2-padX, int(o.Y+r+2*p.around(unit))))
		kit.Fill(gtx, faded(fill, l.k), box, box.Dy()/2)
		if !l.own {
			kit.Outline(gtx, faded(c.Accent, l.k), box, box.Dy()/2, max(gtx.Dp(1), 1))
		}
		off := op.Offset(box.Min.Add(image.Pt(padX, padY))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		taken = append(taken, box)
	}
	return taken
}

// fillLine fills a closed line.
func fillLine(gtx C, line []f32.Point, col color.NRGBA) {
	var path clip.Path
	path.Begin(gtx.Ops)
	for i, q := range line {
		if i == 0 {
			path.MoveTo(q)
		} else {
			path.LineTo(q)
		}
	}
	path.Close()
	paint.FillShape(gtx.Ops, col, clip.Outline{Path: path.End()}.Op())
}

// mapHeard is the map for whoever does not see it: its name, and what is chosen on it.
func (u *ui) mapHeard() string {
	p := &u.network.topo
	if !u.th.Hears() {
		return ""
	}
	said := u.mapName(p.shown())
	if n := p.byID[p.selected]; n != nil {
		said += ", " + p.nameOf(n, &u.anon)
	}
	return said
}
