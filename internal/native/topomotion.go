package native

import (
	"cmp"
	"math"
	"time"

	"gioui.org/op"

	"SnmpLens/pkg/topology"
)

// What changes on a map is seen changing: a device goes to its place, one that
// is new appears and one that is gone fades, and what was just read is marked.
// Short, and nothing is drawn again once it is over.

const (
	mapMoves   = 550 * time.Millisecond
	mapAppears = 420 * time.Millisecond
	mapFades   = 350 * time.Millisecond
	mapPulses  = 900 * time.Millisecond
	mapFlies   = 450 * time.Millisecond
	// mapTurns is over how long the devices of a map just opened appear, one
	// after the other.
	mapTurns = 500 * time.Millisecond
)

// mapMotion is what is moving, and the map as it was before it changed.
type mapMotion struct {
	shown   string // the map's ID
	graph   *topology.Graph
	pos     map[string]*topoPoint
	groupOf map[string]string
	held    map[string]string
	folds   map[string]*mapFold

	// from is where each device that moves was, and began when it left.
	from  map[string]topoPoint
	began time.Time
	// born is when each device, link and network that is new appears.
	born map[string]time.Time
	// gone are the devices and the links that are no more, and since when.
	gone      []goneDevice
	goneLinks []goneLink
	left      time.Time
	pulses    map[string]time.Time
	// answered are the addresses that began or stopped to answer, whose
	// devices are marked at the next frame.
	answered []string
	until    time.Time

	// flight takes the view from one place to another.
	flight *mapFlight
}

type goneDevice struct {
	n   topology.Node
	at  topoPoint
	net string
	// into is the device that holds it now, where it goes.
	into string
	fold *mapFold // the group it was, folded
}

type goneLink struct {
	l    topology.Link
	a, b topoPoint
}

type mapFlight struct {
	from, to topoView
	began    time.Time
	lasts    time.Duration // mapFlies when it is not said
	wheel    bool          // the wheel's, which goes on from where it goes
	ahead    bool          // where it goes is being painted
}

func linkKey(l topology.Link) string {
	if l.Tunnel != nil {
		return "v:" + l.A + "|" + l.B
	}
	if l.Session != nil {
		return "s:" + l.Session.Protocol + "|" + l.A + "|" + l.B
	}
	if l.Key != "" {
		return "k:" + l.Key
	}
	return "l:" + l.A + "|" + l.APort + "|" + l.B + "|" + l.BPort
}

// netKey is a network's among what is born: a device's ID starts with d: or n:.
func netKey(prefix string) string { return "a:" + prefix }

// eased starts fast and ends slowly.
func eased(t float64) float64 {
	t = min(max(t, 0), 1)
	return 1 - (1-t)*(1-t)*(1-t)
}

func part(now, since time.Time, whole time.Duration) float64 {
	return float64(now.Sub(since)) / float64(whole)
}

func (m *mapMotion) lasts(to time.Time) {
	if to.After(m.until) {
		m.until = to
	}
}

// arrive takes the map as it is now, from what it was: was says where a place
// of the drawing before is on this one, whose size may be another.
func (m *mapMotion) arrive(p *topoPage, now time.Time, was func(topoPoint) topoPoint) {
	defer func() {
		m.shown, m.graph, m.pos, m.groupOf, m.held, m.folds = p.shown().ID, p.graph, p.pos, p.groupOf, p.held, p.folds
	}()
	if p.doc.Still {
		*m = mapMotion{flight: m.flight}
		return
	}
	first := m.graph == nil || m.shown != p.shown().ID
	from, born := map[string]topoPoint{}, map[string]time.Time{}
	keep := func(key string) {
		if at, ok := m.born[key]; ok && now.Sub(at) < mapAppears {
			born[key] = at
		}
	}
	if first {
		turn := min(mapTurns/time.Duration(max(len(p.graph.Nodes), 1)), 40*time.Millisecond)
		for i, n := range p.graph.Nodes {
			born[n.ID] = now.Add(time.Duration(i) * turn)
		}
		for _, l := range p.graph.Links {
			born[linkKey(l)] = later(born[l.A], born[l.B])
		}
		for _, n := range p.groups {
			born[netKey(n.key)] = now
		}
		*m = mapMotion{from: from, born: born, pulses: map[string]time.Time{}, answered: m.answered, flight: m.flight}
		m.lasts(now.Add(mapTurns + mapAppears))
		return
	}

	stayed := map[string]bool{}
	for _, n := range p.graph.Nodes {
		id := n.ID
		if m.pos[id] == nil {
			// Walked now, and only heard of before.
			for _, other := range p.was[id] {
				if m.pos[other] != nil && p.byID[other] == nil {
					id = other
					break
				}
			}
		}
		if m.pos[id] == nil {
			born[n.ID] = now
			if on := m.held[n.ID]; m.pos[on] != nil {
				from[n.ID] = was(m.at(on, now)) // it comes out of what held it
			}
			continue
		}
		stayed[id] = true
		keep(n.ID)
		at := was(m.at(id, now))
		if q := p.pos[n.ID]; q != nil && math.Hypot(at.X-q.X, at.Y-q.Y) > 0.5 {
			from[n.ID] = at
		}
	}
	gone, goneLinks := []goneDevice(nil), []goneLink(nil)
	for _, n := range m.graph.Nodes {
		if !stayed[n.ID] && m.pos[n.ID] != nil {
			gone = append(gone, goneDevice{n: n, at: was(m.at(n.ID, now)), net: m.groupOf[n.ID], into: p.held[n.ID], fold: m.folds[n.ID]})
		}
	}
	links := map[string]bool{}
	for _, l := range m.graph.Links {
		links[linkKey(l)] = true
	}
	for _, l := range p.graph.Links {
		if key := linkKey(l); links[key] {
			delete(links, key)
			keep(key)
		} else {
			born[key] = now
		}
	}
	for _, l := range m.graph.Links {
		if a, b := m.pos[l.A], m.pos[l.B]; links[linkKey(l)] && a != nil && b != nil {
			goneLinks = append(goneLinks, goneLink{l, was(m.at(l.A, now)), was(m.at(l.B, now))})
		}
	}
	nets := map[string]bool{}
	for _, group := range m.groupOf {
		nets[group] = true
	}
	for _, n := range p.groups {
		if key := netKey(n.key); nets[n.key] {
			keep(key)
		} else {
			born[key] = now
		}
	}
	m.from, m.born = from, born
	if len(from) > 0 {
		m.began = now
		m.lasts(now.Add(mapMoves))
	}
	if len(born) > 0 {
		m.lasts(now.Add(mapAppears))
	}
	if len(gone)+len(goneLinks) > 0 {
		m.gone, m.goneLinks, m.left = gone, goneLinks, now
		m.lasts(now.Add(mapFades))
	}
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// at is where a device is on its way to its place.
func (m *mapMotion) at(id string, now time.Time) topoPoint {
	q := m.pos[id]
	if q == nil {
		return topoPoint{}
	}
	if from, ok := m.from[id]; ok {
		if t := part(now, m.began, mapMoves); t < 1 {
			k := eased(t)
			return topoPoint{from.X + (q.X-from.X)*k, from.Y + (q.Y-from.Y)*k}
		}
	}
	return *q
}

// there is how much of what is new is there already: 1 once it is, and for
// all that is not new.
func (m *mapMotion) there(key string, now time.Time) float64 {
	at, ok := m.born[key]
	if !ok {
		return 1
	}
	return eased(part(now, at, mapAppears))
}

// fading is what is left of what is gone.
func (m *mapMotion) fading(now time.Time) float64 {
	if m.left.IsZero() {
		return 0
	}
	return 1 - eased(part(now, m.left, mapFades))
}

// leaving is where what is gone is: it goes into what holds it, if anything
// does.
func (m *mapMotion) leaving(g *goneDevice, now time.Time) topoPoint {
	if m.pos[g.into] == nil {
		return g.at
	}
	to, k := m.at(g.into, now), 1-m.fading(now)
	return topoPoint{g.at.X + (to.X-g.at.X)*k, g.at.Y + (to.Y-g.at.Y)*k}
}

// changed has the device at an address marked: it stopped or began to answer.
func (m *mapMotion) changed(address string) { m.answered = append(m.answered, address) }

// pulseAll marks every device that was asked, once the person asked for it.
func (m *mapMotion) pulseAll(p *topoPage, now time.Time) {
	for address := range p.answers {
		m.changed(address)
	}
}

// pulse is how far the mark of a device just read has got, or 1 when it has
// none.
func (m *mapMotion) pulse(id string, now time.Time) float64 {
	at, ok := m.pulses[id]
	if !ok {
		return 1
	}
	return min(part(now, at, mapPulses), 1)
}

// step has the frames go on while something moves, and brings the view where
// it is flying to.
func (m *mapMotion) step(gtx C, p *topoPage) {
	now := gtx.Now
	if len(m.answered) > 0 && !p.stale && !p.doc.Still {
		if m.pulses == nil {
			m.pulses = map[string]time.Time{}
		}
		is := map[string]bool{}
		for _, a := range m.answered {
			is[a] = true
		}
		for id, asked := range p.asked {
			for _, a := range asked {
				if is[a] {
					m.pulses[id] = now
				}
			}
		}
		m.lasts(now.Add(mapPulses))
	}
	m.answered = nil
	if f := m.flight; f != nil {
		t := part(now, f.began, cmp.Or(f.lasts, mapFlies))
		if t >= 1 || p.doc.Still {
			p.view, m.flight = f.to, nil
		} else {
			k := eased(t)
			mix := func(a, b float64) float64 { return a + (b-a)*k }
			p.view = topoView{mix(f.from.x, f.to.x), mix(f.from.y, f.to.y), mix(f.from.scale, f.to.scale)}
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if now.Before(m.until) {
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if len(m.gone)+len(m.goneLinks)+len(m.pulses) > 0 {
		m.gone, m.goneLinks, m.pulses = nil, nil, nil
	}
}

// flyTo brings a rectangle of the drawing to the middle of the canvas, or of
// what is left of it beside the details, no closer than scale.
func (p *topoPage) flyTo(now time.Time, minX, minY, maxX, maxY, scale float64) {
	if p.fit <= 0 {
		return
	}
	fit, w, h := float64(p.fit), p.freeWidth(), float64(p.canvas.Y)
	top := 0.0
	if p.planned() && h > 400*float64(p.dp) {
		// Between what says that it is a plan and the tools.
		top = 44 * float64(p.dp)
		h -= top + 76*float64(p.dp)
	}
	k := min(w/fit/max(maxX-minX, 1), h/fit/max(maxY-minY, 1), scale)
	k = min(max(k, mapZoomOut), mapZoomIn)
	p.motion.flight = &mapFlight{from: p.view, began: now, to: topoView{
		x: (w/2-float64(p.origin.X))/fit - k*(minX+maxX)/2, y: (top+h/2-float64(p.origin.Y))/fit - k*(minY+maxY)/2, scale: k}}
}

// wheelLasts is how long a notch of the wheel takes to zoom the map.
const wheelLasts = 160 * time.Millisecond

// zoomBy zooms the map, what is at a point of the canvas staying there.
func (p *topoPage) zoomBy(gtx C, at topoPoint, by float64) {
	from := p.view
	if f := p.motion.flight; f != nil && f.wheel {
		from = f.to
	}
	scale := math.Min(mapZoomIn, math.Max(mapZoomOut, from.scale*by))
	to := topoView{
		x:     at.X - (at.X-from.x)*scale/from.scale,
		y:     at.Y - (at.Y-from.y)*scale/from.scale,
		scale: scale,
	}
	p.views.refit = false
	if p.doc.Still {
		p.view, p.motion.flight = to, nil
		return
	}
	p.motion.flight = &mapFlight{from: p.view, to: to, began: gtx.Now, lasts: wheelLasts, wheel: true}
	gtx.Execute(op.InvalidateCmd{})
}

// described says that something is told beside the map: the device or the
// network chosen, else the path.
func (p *topoPage) described() bool {
	return p.net != "" || p.byID[p.selected] != nil || p.trace.path != nil || p.threadNow() != nil || p.linkNamed() || p.board != boardNone
}

// freeWidth is the pixels of the canvas the details leave.
func (p *topoPage) freeWidth() float64 {
	w := float64(p.canvas.X)
	if side := float64(p.dp) * (mapDetails + 2*mapInset); p.described() && w > 2*side {
		w -= side
	}
	return w
}

// uncover moves the map when a device just chosen is under the details.
func (p *topoPage) uncover(now time.Time, id string) {
	q := p.pos[id]
	if q == nil || p.fit <= 0 {
		return
	}
	x := float64(p.origin.X) + float64(p.fit)*(p.view.x+q.X*p.view.scale)
	if over := x + 70*float64(p.fit)*p.view.scale - p.freeWidth(); over > 0 {
		to := p.view
		to.x -= over / float64(p.fit)
		p.motion.flight = &mapFlight{from: p.view, began: now, to: to}
	}
}

// mapZoomOut and mapZoomIn are how far the drawing is zoomed out of and into.
const mapZoomOut, mapZoomIn = 0.3, 8.0
