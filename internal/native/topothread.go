package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
)

// The links between two networks can be drawn as one: a line from one to the
// other, beside those in between, with how many there are. A switch and the thirty phones on it are then
// a line, and not thirty across everything in between.

// mapThread is the links drawn as one line.
type mapThread struct {
	// a and b are the networks at its ends, or a device in none.
	a, b  threadEnd
	links []int
	lost  int
	// behind is how many devices are reached through it, on the side of b when
	// down says so.
	behind int
	down   bool
	// style is a link's when they are all alike, else that of a plain one.
	style topology.Link
}

type threadEnd struct{ net, node string }

// threadEndOf is what a device is of: its network, or itself when it is in none.
func threadEndOf(id string, of map[string]string) threadEnd {
	if net := of[id]; net != "" {
		return threadEnd{net: net}
	}
	return threadEnd{node: id}
}

func (e threadEnd) key() string { return e.net + "|" + e.node }

// is says whether a device is at that end.
func (e threadEnd) is(id string, of map[string]string) bool {
	return e.node == id || e.node == "" && of[id] == e.net
}

func (t *mapThread) key() string { return t.a.key() + "|" + t.b.key() }

// threadHit is where a thread is drawn on the canvas, to be clicked.
type threadHit struct {
	key  string
	line []f32.Point
	box  image.Rectangle
}

// threadsOf are the links that leave a network, those that go to the same place
// together. Those within a network, or between devices in none, are in no
// thread, and nor is a tunnel or a session, which is not of the cables it goes through.
func threadsOf(links []topology.Link, of map[string]string) []mapThread {
	at := map[[2]threadEnd]int{}
	var all []mapThread
	for i, l := range links {
		a, b := threadEndOf(l.A, of), threadEndOf(l.B, of)
		if a == b || a.net == "" && b.net == "" || !l.Wired() {
			continue
		}
		if a.key() > b.key() {
			a, b = b, a
		}
		j, ok := at[[2]threadEnd{a, b}]
		if !ok {
			j = len(all)
			at[[2]threadEnd{a, b}] = j
			all = append(all, mapThread{a: a, b: b, style: l})
		}
		t := &all[j]
		t.links = append(t.links, i)
		if l.Lost {
			t.lost++
		}
		if l.Lost != t.style.Lost || l.Supposed != t.style.Supposed || l.Both != t.style.Both {
			t.style = topology.Link{Both: true}
		}
	}
	return all
}

// from says whether a link of the thread leaves from where the thread does.
func (t *mapThread) from(l topology.Link, of map[string]string) bool {
	if t.a.net != "" {
		return of[l.A] == t.a.net
	}
	return l.A == t.a.node
}

// joinLinks works out the threads of the map as it is now: those of the links
// of a folded group are, joined or not.
func (p *topoPage) joinLinks() {
	p.threads, p.threaded = nil, nil
	if p.endOf = p.endsOf(); len(p.endOf) > 0 {
		p.threads, p.threaded = threadsOf(p.graph.Links, p.endOf), map[int]bool{}
		for j := range p.threads {
			t, down := &p.threads[j], 0
			for _, i := range t.links {
				p.threaded[i] = true
				rank := p.ranks[i]
				t.behind += rank.behind
				if rank.down == t.from(p.graph.Links[i], p.endOf) {
					down += rank.behind
				} else {
					down -= rank.behind
				}
			}
			t.down = down >= 0
		}
	}
}

// threadNow is the thread that is described, nil when it is none, or no more.
func (p *topoPage) threadNow() *mapThread {
	for i := range p.threads {
		if p.threads[i].key() == p.thread {
			return &p.threads[i]
		}
	}
	return nil
}

// threadBends are how far aside a thread may go to pass beside the networks it
// is not of, as a part of its length, the least first.
var threadBends = []float64{0, 0.1, -0.1, 0.18, -0.18, 0.27, -0.27, 0.38, -0.38, 0.5, -0.5}

// threadPoints is how many places of a thread that bends are worked out.
const threadPoints = 28

// threadEnds are the middles of what a thread links, on the map now.
func (p *topoPage) threadEnds(t *mapThread, areas map[string]mapArea, now time.Time) (a, b topoPoint, ok bool) {
	middle := func(e threadEnd) (topoPoint, bool) {
		if e.net == "" {
			return p.motion.at(e.node, now), p.pos[e.node] != nil
		}
		area, ok := areas[e.net]
		return area.middle(), ok
	}
	a, okA := middle(t.a)
	b, okB := middle(t.b)
	return a, b, okA && okB
}

// threadLine is a thread that bends, from the edge of what is at one end to the
// edge of what is at the other.
func threadLine(t *mapThread, areas map[string]mapArea, a, b topoPoint, bend float64) []topoPoint {
	aside := topoPoint{(b.Y - a.Y) * 2 * bend, (a.X - b.X) * 2 * bend}
	on := func(k float64) topoPoint {
		side := 2 * k * (1 - k) // of the control point, whose own part is that
		return topoPoint{a.X + (b.X-a.X)*k + aside.X*side, a.Y + (b.Y-a.Y)*k + aside.Y*side}
	}
	from, to := 0.0, 1.0
	if t.a.net != "" {
		from = areas[t.a.net].leaves(func(k float64) topoPoint { return on(k) })
	}
	if t.b.net != "" {
		to = 1 - areas[t.b.net].leaves(func(k float64) topoPoint { return on(1 - k) })
	}
	if from >= to {
		// One over the other: from one middle to the other, or nothing would say
		// that they are linked.
		from, to = 0, 1
	}
	if bend == 0 {
		return []topoPoint{on(from), on(to)}
	}
	points := make([]topoPoint, threadPoints)
	for i := range points {
		points[i] = on(from + (to-from)*float64(i)/(threadPoints-1))
	}
	return points
}

// bendOf is how far a thread bends not to go over the networks it is not of,
// and to stay on the drawing, which is as large as size: a wide way round is
// not worth a corner cut. side is the side it goes on when both are as good.
func bendOf(t *mapThread, areas map[string]mapArea, a, b, size topoPoint, side float64) float64 {
	const room, wide = 10.0, 8.0
	type obstacle struct {
		area mapArea
		mid  topoPoint
		far  float64
	}
	whole := math.Hypot(b.X-a.X, b.Y-a.Y)
	centre := topoPoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
	var others []obstacle
	for net, area := range areas {
		if net == t.a.net || net == t.b.net {
			continue
		}
		mid, far := area.middle(), 0.0
		for _, q := range area.corners {
			far = max(far, math.Hypot(q.X-mid.X, q.Y-mid.Y))
		}
		far += area.pad + room
		if math.Hypot(mid.X-centre.X, mid.Y-centre.Y) < whole*0.75+far {
			others = append(others, obstacle{area: area, mid: mid, far: far})
		}
	}
	best, least := 0.0, math.Inf(1)
	for _, bend := range threadBends {
		cost := wide * math.Abs(bend)
		if cost >= least {
			break
		}
		bend *= side
		line := threadLine(t, areas, a, b, bend)
		// As close together on a straight one, which has its two ends alone.
		for i := range threadPoints {
			q := line[min(i, len(line)-1)]
			if len(line) == 2 {
				k := float64(i) / (threadPoints - 1)
				q = topoPoint{line[0].X + (line[1].X-line[0].X)*k, line[0].Y + (line[1].Y-line[0].Y)*k}
			}
			if q.X < 0 || q.Y < 0 || q.X > size.X || q.Y > size.Y {
				cost += threadPoints
			}
			for _, o := range others {
				if dx, dy := q.X-o.mid.X, q.Y-o.mid.Y; dx*dx+dy*dy < o.far*o.far && within(q, o.area.corners, o.area.pad+room) {
					cost++
				}
			}
		}
		if cost < least {
			best, least = bend, cost
		}
	}
	return best
}

// sideOf has the threads take turns: those of one network are often one after
// the other, and go round what is between them by either side.
func sideOf(i int) float64 { return float64(1 - 2*(i%2)) }

// bent is how far a thread bends now: on its way to what it has to, or it would
// jump from one side of a network to the other while something moves.
func (p *topoPage) bent(gtx C, key string, to float64) float64 {
	if p.bends == nil {
		p.bends = map[string]float64{}
	}
	is, known := p.bends[key]
	if !known || p.doc.Still {
		is = to
	} else if math.Abs(to-is) < 0.004 {
		is = to
	} else {
		is += (to - is) * 0.16
		gtx.Execute(op.InvalidateCmd{})
	}
	p.bends[key] = is
	return is
}

func (a mapArea) middle() topoPoint {
	if len(a.corners) == 0 {
		return topoPoint{}
	}
	low, high := a.corners[0], a.corners[0]
	for _, q := range a.corners {
		low, high = topoPoint{min(low.X, q.X), min(low.Y, q.Y)}, topoPoint{max(high.X, q.X), max(high.Y, q.Y)}
	}
	return topoPoint{(low.X + high.X) / 2, (low.Y + high.Y) / 2}
}

// leaves is how far along a way that begins in the network it is out of it.
func (a mapArea) leaves(on func(float64) topoPoint) float64 {
	in, out := 0.0, 1.0
	if within(on(1), a.corners, a.pad) {
		return 1
	}
	for range 20 {
		if k := (in + out) / 2; within(on(k), a.corners, a.pad) {
			in = k
		} else {
			out = k
		}
	}
	return out
}

// ends are how wide a thread is at its two ends.
func (t *mapThread) ends() (a, b float64) {
	w := rankWidth(t.behind) + 0.4
	if t.down {
		return w * branchFrom, w * branchTo
	}
	return w * branchTo, w * branchFrom
}

// far is the network a thread goes to.
func (t *mapThread) far() string {
	if t.down {
		return t.b.net
	}
	return t.a.net
}

// threadStyle is a thread's colour and dash: a link's when all of its links are
// alike, and a warning when some are lost and not the others.
func threadStyle(t *mapThread, c kit.Colours) (col color.NRGBA, dash, gap float32) {
	if t.lost > 0 && t.lost < len(t.links) {
		return c.Warn, 0, 0
	}
	return linkStyle(t.style, c)
}

// drawThreads draws the threads under the devices, those of what is chosen over
// the others.
func (u *ui) drawThreads(gtx C, areas []mapArea, unit float32, tiny bool, shown func(string) float64, lights *topoLines) {
	p := &u.network.topo
	c := u.th.C
	p.hits = p.hits[:0]
	if len(p.threads) == 0 {
		return
	}
	byNet := make(map[string]mapArea, len(areas))
	for _, a := range areas {
		byNet[a.group.key] = a
	}
	described := p.threadNow()
	if p.selected != "" || p.net != "" {
		described = nil
	}
	rates := p.ratesNow()
	halo, plain, over := p.lines(gtx), p.lines(gtx), p.lines(gtx)
	for i := range p.threads {
		t := &p.threads[i]
		a, b, ok := p.threadEnds(t, byNet, gtx.Now)
		if !ok {
			continue
		}
		hit := threadHit{key: t.key()}
		var line []f32.Point
		for _, q := range threadLine(t, byNet, a, b, p.bent(gtx, hit.key, bendOf(t, byNet, a, b, topoPoint{p.w, p.h}, sideOf(i)))) {
			line = append(line, p.place.on(q))
			hit.line = append(hit.line, p.place.at(q))
		}
		k, there := 0.0, 0.0
		for _, j := range t.links {
			l := p.graph.Links[j]
			k = max(k, min(shown(l.A), shown(l.B), p.linkThere(l)))
			there = max(there, p.motion.there(linkKey(l), gtx.Now))
		}
		k *= there
		col, dash, gap := threadStyle(t, c)
		col = p.tinted(col, t.far(), c)
		lines := &plain
		if t == described || p.net != "" && p.selected == "" && (t.a.net == p.net || t.b.net == p.net) {
			if lines = &over; t.lost == 0 {
				col = c.Accent
			}
		}
		if tiny {
			dash, gap = 0, 0
		}
		first, last := t.ends()
		width, thick := float32(first+last)/2, p.thick(unit)
		p.hits = append(p.hits, hit)
		if own := t == described || hit.key == p.marks.pointed.thread; own || hit.key == p.marks.gone.thread {
			lit := p.marks.beacon(gtx.Now)
			if own {
				lit = 1
			}
			u.glowLine(gtx, &halo, line, float32(first)*thick, float32(last)*thick, thick, lit, hit.key == p.marks.gone.thread)
		} else if lines == &over {
			halo.narrows(line, float32(first+5)*thick, float32(last+5)*thick, faded(c.Accent, 0.28*k), 0, 0)
		}
		if all := p.threadRate(t, rates); all.known {
			u.laned(&plain, &over, line, float32(first)*thick, float32(last)*thick, all, k)
			u.runRate(lights, hit.key, line, float32(first)*thick, float32(last)*thick, all, unit, k)
			continue
		}
		lines.narrows(line, float32(first)*thick, float32(last)*thick, faded(col, math.Round(k*16)/16), dash*width/2*unit, gap*width/2*unit)
	}
	halo.draw(gtx)
	plain.draw(gtx)
	over.draw(gtx)
}

// drawCounts writes how many links each thread is, on it: in its middle, or
// beside when something is written there already.
func (u *ui) drawCounts(gtx C, unit float32, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	c := u.th.C
	rates := p.ratesNow()
	for i := range p.hits {
		h := &p.hits[i]
		j := slices.IndexFunc(p.threads, func(t mapThread) bool { return t.key() == h.key })
		t := &p.threads[j]
		all := p.threadRate(t, rates)
		full := all.known && all.full()
		if len(t.links) < 2 && !full {
			continue
		}
		text := strconv.Itoa(len(t.links))
		if t.lost > 0 {
			text = strconv.Itoa(len(t.links)-t.lost) + "/" + text
		}
		line, _, _ := threadStyle(t, c)
		line = p.tinted(line, t.far(), c)
		if full {
			if line = c.Bad; len(t.links) < 2 {
				text = u.loadText(&all)
			} else {
				text += " · " + u.loadText(&all)
			}
		}
		h.box, taken = u.linePill(gtx, h.line, text, line, unit, taken)
	}
	return taken
}

// linePill writes something on a line, where nothing is written yet: its box,
// empty when there is no room, and what is taken with it.
func (u *ui) linePill(gtx C, line []f32.Point, text string, edge color.NRGBA, unit float32, taken []image.Rectangle) (image.Rectangle, []image.Rectangle) {
	c := u.th.C
	size := min(max(11*unit, float32(gtx.Sp(10))), float32(gtx.Sp(15)))
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	whole := float32(0)
	for k := 1; k < len(line); k++ {
		whole += length(line[k].Sub(line[k-1]))
	}
	m := op.Record(gtx.Ops)
	dims := u.th.Label(unit2sp(gtx, size), c.Text, text).Bold().Layout(lgtx)
	call := m.Stop()
	high := dims.Size.Y + int(size*0.3)
	wide := max(high, dims.Size.X+int(size*0.9))
	if whole < 1.6*float32(wide) {
		return image.Rectangle{}, taken // it would hide the line it is about
	}
	for _, k := range []float32{0.5, 0.36, 0.64, 0.24, 0.76} {
		o := partWay(line, whole*k).Round()
		box := image.Rect(0, 0, wide, high).Add(o.Sub(image.Pt(wide/2, high/2)))
		if !box.Overlaps(image.Rectangle{Max: gtx.Constraints.Max}) || slices.ContainsFunc(taken, box.Overlaps) {
			continue
		}
		kit.Fill(gtx, c.Card, box, high/2)
		kit.Outline(gtx, edge, box, high/2, max(gtx.Dp(1), 1))
		off := op.Offset(box.Min.Add(image.Pt((wide-dims.Size.X)/2, (high-dims.Size.Y)/2))).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
		return box, append(taken, box)
	}
	return image.Rectangle{}, taken
}

// partWay is the place so far along a line.
func partWay(line []f32.Point, far float32) f32.Point {
	for i := 1; i < len(line); i++ {
		d := line[i].Sub(line[i-1])
		if l := length(d); far <= l && l > 0 {
			return line[i-1].Add(d.Mul(far / l))
		} else {
			far -= l
		}
	}
	return line[len(line)-1]
}

// threadUnder is the thread at a point of the canvas: its count, or its line.
func (p *topoPage) threadUnder(pos f32.Point) string {
	best, near := "", 6*float64(p.dp)
	for _, h := range p.hits {
		if pos.Round().In(h.box) {
			return h.key
		}
		if away := awayFrom(pos, h.line); away < near {
			best, near = h.key, away
		}
	}
	return best
}

// awayFrom is how far a point is from a line.
func awayFrom(pos f32.Point, line []f32.Point) float64 {
	near := math.Inf(1)
	for i := 1; i < len(line); i++ {
		a := line[i-1]
		d := line[i].Sub(a)
		t := float32(0)
		if whole := d.X*d.X + d.Y*d.Y; whole > 0 {
			t = min(max(((pos.X-a.X)*d.X+(pos.Y-a.Y)*d.Y)/whole, 0), 1)
		}
		near = min(near, float64(length(pos.Sub(a.Add(d.Mul(t))))))
	}
	return near
}

// chooseThread describes a thread beside the map.
func (p *topoPage) chooseThread(key string) { p.choose(chosen{thread: key}) }

// threadDetails is what a thread is made of: each of its links, those that are
// lost first.
func (u *ui) threadDetails(t *mapThread) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{th.Label(14, c.Text, tr.T("native.map.threadLinks", "count", len(t.links))).Bold().Layout}
	if t.lost > 0 {
		rows = append(rows, layout.Spacer{Height: 4}.Layout,
			th.Label(12, c.Bad, tr.T("native.map.threadLost", "count", t.lost)).Wrapped(2).Layout)
	}
	rows = append(rows, layout.Spacer{Height: 8}.Layout)
	for _, e := range []threadEnd{t.a, t.b} {
		if e.net != "" {
			rows = append(rows, u.mapGroupRow(e.net))
		} else {
			rows = append(rows, u.mapDeviceRow(e.node))
		}
		if all := p.threadRate(t, p.ratesNow()); all.known && e == t.a && len(t.links) > 1 {
			rows = append(rows, u.rateLine(all, false))
		}
	}
	// The maps of the places it leads to, each once.
	var far []func(C) D
	led := map[string]bool{}
	for _, i := range t.links {
		for _, id := range []string{p.graph.Links[i].A, p.graph.Links[i].B} {
			if part, _ := p.farPart(id); part != nil && !led[part.ID] {
				led[part.ID] = true
				far = append(far, u.farButton(id))
			}
		}
	}
	if len(far) > 0 {
		rows = append(rows, layout.Spacer{Height: 6}.Layout, func(gtx C) D { return kit.Flow(gtx, 8, far...) })
	}
	links := slices.Clone(t.links)
	slices.SortStableFunc(links, func(i, j int) int {
		rank := func(i int) int {
			if p.graph.Links[i].Lost {
				return 0
			}
			return 1
		}
		return rank(i) - rank(j)
	})
	for _, i := range links {
		l := p.graph.Links[i]
		// From the first of the two networks to the other, all the same way.
		from, fromPort, to, toPort := l.A, l.APort, l.B, l.BPort
		if !t.from(l, p.endOf) {
			from, fromPort, to, toPort = to, toPort, from, fromPort
		}
		rows = append(rows, layout.Spacer{Height: 6}.Layout, func(gtx C) D { return th.Rule(gtx) }, layout.Spacer{Height: 4}.Layout)
		for j, end := range [][2]string{{from, fromPort}, {to, toPort}} {
			rows = append(rows, u.endRows(end[0], end[1])...)
			if r, ok := p.rateOf(l); ok && j == 0 {
				rows = append(rows, u.rateLine(r, from != l.A))
			}
		}
		if l.Lost {
			rows = append(rows, th.Label(12, c.Bad, tr.T("native.map.lost")).Layout)
		} else if l.Supposed {
			rows = append(rows, th.Label(12, c.Muted, u.supposedWord(l)).Wrapped(4).Layout)
		}
	}
	return rows
}
