package native

import (
	"cmp"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// How full the links are, read as a road map is: each way on its own side and
// in the colour of what is left of it, the lights closer and slower as it
// fills. What is worth looking at is in a list, and a link that carries less
// than its port could is given its real speed.

// mapSpeed is the real speed of what is behind a port, out of it and into it, in
// megabits per second; 0 is what the port says.
type mapSpeed struct {
	Out float64 `json:"out,omitempty"`
	In  float64 `json:"in,omitempty"`
}

// maxSpeeds bounds the ports given a speed, and maxMbps what they are given.
const maxSpeeds, maxMbps = 2000, 1e7

// speedKeys are the ports a link's speed is kept under: those at its ends that
// belong to a device that is asked. from says which are at its A.
func (p *topoPage) speedKeys(l topology.Link) (keys []string, from []bool) {
	for _, end := range []struct {
		node, port string
		from       bool
	}{{l.A, l.APort, true}, {l.B, l.BPort, false}} {
		if end.port == "" {
			continue
		}
		for _, address := range p.asked[end.node] {
			keys, from = append(keys, address+"|"+end.port), append(from, end.from)
		}
	}
	return keys, from
}

// realSpeed is the speed a link was given, each way in bits per second.
func (p *topoPage) realSpeed(l topology.Link) (speed [2]float64, ok bool) {
	if len(p.doc.Speeds) == 0 {
		return speed, false
	}
	keys, from := p.speedKeys(l)
	for i, k := range keys {
		if s, ok := p.doc.Speeds[k]; ok {
			if speed = [2]float64{s.Out * 1e6, s.In * 1e6}; !from[i] {
				speed[0], speed[1] = speed[1], speed[0]
			}
			return speed, true
		}
	}
	return speed, false
}

// giveSpeed keeps the speed of a link, in megabits each way, or lets go of it
// when neither is given.
func (p *topoPage) giveSpeed(l topology.Link, there, back float64) {
	keys, from := p.speedKeys(l)
	for _, k := range keys {
		delete(p.doc.Speeds, k)
	}
	if len(keys) > 0 && there+back > 0 && len(p.doc.Speeds) < maxSpeeds {
		if !from[0] {
			there, back = back, there
		}
		if p.doc.Speeds == nil {
			p.doc.Speeds = map[string]mapSpeed{}
		}
		p.doc.Speeds[keys[0]] = mapSpeed{Out: there, In: back}
	}
	p.flow.stale = true
	delete(p.flow.peaks, linkKey(l)) // it was of another speed
	p.touch(nameSettles)
}

// readSpeed is what is written for a speed, in megabits; ok is false for what is
// not one.
func readSpeed(text string) (mbps float64, ok bool) {
	text = strings.ReplaceAll(strings.TrimSpace(text), ",", ".")
	if text == "" {
		return 0, true
	}
	v, err := strconv.ParseFloat(text, 64)
	return v, err == nil && v > 0 && v <= maxMbps
}

// loadColour is how full a way is, in colour: green while there is room, amber
// from half, red when there is next to none, or when packets are lost for want
// of it. negative is a speed nobody knows.
func loadColour(use, drops float64, c kit.Colours) color.NRGBA {
	switch {
	case use >= fullUse || drops >= dropsFrom:
		return c.Bad
	case use >= busyUse:
		return c.Warn
	case use < 0:
		return kit.Mix(c.Accent, c.Muted, 0.55)
	}
	// Greener as it is used, in steps: the lines of one colour are one shape.
	return kit.Mix(c.Good, c.Muted, 0.45+0.275*float64(min(int(use/15), 2)))
}

// laned draws a line as a road is: what goes each way on its own side, in the
// colour of how full it is. What is full is drawn over the rest.
func (u *ui) laned(lines, over *topoLines, line []f32.Point, first, last float32, r linkRate, there float64) {
	p := &u.network.topo
	c := u.th.C
	for way, f := range []traffic.Flow{r.there, r.back} {
		side, a, b := line, first, last
		if way == 1 {
			side, a, b = slices.Clone(line), last, first
			slices.Reverse(side)
		}
		a, b = max(a*0.62, 1.5*p.dp), max(b*0.62, 1.5*p.dp)
		on, use := lines, useOf(f)
		if use >= busyUse || dropsOf(f) >= dropsFrom {
			on = over
		}
		// The room for a light line between the two.
		side = aside(side, (a+b)/4+0.5*p.dp)
		on.narrows(side, a, b, faded(loadColour(use, dropsOf(f), c), math.Round(there*16)/16), 0, 0)
	}
}

// pace is how far apart the lights of a way are and how fast they go, in dp:
// few and quick when it is free, close and slow when it is full.
func pace(use, bits float64) (every, speed float32) {
	k := min(max(use, 0), 100) / 100
	if use < 0 {
		k = min(math.Log10(max(bits, idleBits)/idleBits)/7, 1) * 0.5
	}
	return float32(150 - 124*math.Pow(k, 0.6)), float32(64 - 48*math.Pow(k, 1.3))
}

// runRate has the lights of a line run: each way on its own side, as cars do.
func (u *ui) runRate(lights *topoLines, key string, line []f32.Point, first, last float32, r linkRate, unit float32, there float64) {
	p := &u.network.topo
	if !r.known || there < 0.05 {
		return
	}
	t := &p.flow
	if t.run == nil {
		t.run = map[string]*[2]float32{}
	}
	gone := t.run[key]
	if gone == nil {
		gone = new([2]float32)
		// Not all at once.
		for _, b := range []byte(key) {
			gone[0] = float32(math.Mod(float64(gone[0]*31+float32(b)), 997))
		}
		gone[1] = gone[0] * 1.7
		t.run[key] = gone
	}
	width := max((first+last)/2*0.62, 1.5*p.dp)
	there2, back := r.bits()
	for way, bits := range []float64{there2, back} {
		if bits < idleBits {
			continue
		}
		flow, side := r.there, line
		if way == 1 {
			flow, side = r.back, slices.Clone(line)
			slices.Reverse(side)
		}
		every, speed := pace(useOf(flow), bits)
		light := runner{every: every * p.dp, long: min(14, every*0.55) * p.dp, width: max(width*0.8, 1.6*p.dp),
			col: faded(u.th.C.Text, math.Round(there*8)/8)}
		if unit < 0.45*p.dp {
			light.every *= 1.5 // seen from far, the links are close to each other
		}
		if p.doc.Still {
			gone[way] = light.every / 2
		} else {
			gone[way] = float32(math.Mod(float64(gone[way]+speed*p.dp*t.step), float64(light.every)))
		}
		light.at = gone[way]
		lights.run(aside(side, width/2+0.5*p.dp), light)
	}
}

// loadText is how full a link is as it is written on it: what it carries of its
// speed, and what it loses.
func (u *ui) loadText(r *linkRate) string {
	var parts []string
	if use := r.use(); use >= 0 {
		parts = append(parts, strconv.Itoa(int(use))+" %")
	}
	if drops := r.drops(); drops >= dropsFrom {
		parts = append(parts, u.dropsText(drops))
	}
	return strings.Join(parts, " · ")
}

func (u *ui) dropsText(drops float64) string {
	return u.tr.T("native.map.drops", "count", int(math.Round(drops)))
}

// rateLine is what goes through a link, out and in seen from one of its ends.
func (u *ui) rateLine(r linkRate, reversed bool) layout.Widget {
	th, c := u.th, u.th.C
	if r.tooFast {
		return th.Label(12, c.Muted, u.tr.T("native.map.trafficTooFast")).Wrapped(2).Layout
	}
	out, in, speed := r.there, r.back, r.speed
	if reversed {
		out, in, speed[0], speed[1] = in, out, speed[1], speed[0]
	}
	parts := append(u.wayParts(u.tr.T("native.traffic.out"), out), u.wayParts(u.tr.T("native.traffic.in"), in)...)
	switch {
	case speed[0] > 0 && speed[1] > 0 && speed[0] != speed[1]:
		parts = append(parts, th.Label(12, c.Muted, bitsText(speed[0])+" / "+bitsText(speed[1])).Layout)
	case max(speed[0], speed[1]) > 0:
		parts = append(parts, th.Label(12, c.Muted, bitsText(max(speed[0], speed[1]))).Layout)
	}
	return func(gtx C) D { return kit.Flow(gtx, 10, parts...) }
}

// wayParts is what goes one way: how much, of how much, and what is lost.
func (u *ui) wayParts(word string, f traffic.Flow) []func(C) D {
	th, c := u.th, u.th.C
	if f.Bits == nil {
		return nil
	}
	text, use, drops := bitsText(*f.Bits), useOf(f), dropsOf(f)
	if use >= 0 {
		text += " (" + percent(use) + ")"
	}
	col := c.Text
	if use >= busyUse {
		col = loadColour(use, 0, c)
	}
	said := th.Label(12, col, text).Layout
	parts := []func(C) D{said}
	if word != "" {
		parts[0] = func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(12, c.Muted, word).Layout),
				layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(said))
		}
	}
	if drops >= dropsFrom {
		parts = append(parts, th.Label(12, c.Bad, u.dropsText(drops)).Layout)
	}
	return parts
}

// mapLoads is how many links there are, of how many the traffic is known, and how many
// are busy, nearly full or losing packets.
type mapLoads struct{ cables, known, busy, full, losing int }

func (p *topoPage) loads() (n mapLoads) {
	rates := p.ratesNow()
	for i := range rates {
		r := &rates[i]
		if !p.graph.Links[i].Wired() {
			continue
		}
		n.cables++
		if !r.known {
			continue
		}
		n.known++
		switch use := r.use(); {
		case r.drops() >= dropsFrom:
			n.losing++
		case use >= fullUse:
			n.full++
		case use >= busyUse:
			n.busy++
		}
	}
	return n
}

// trafficLegend says what is read of the links, and what the colours mean, of
// those there are.
func (u *ui) trafficLegend(legend func(mark func(gtx C) D, text string) func(C) D) []func(C) D {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	if !p.shown().Traffic || len(p.graph.Links) == 0 {
		return nil
	}
	n := p.loads()
	mark := func(use float64) func(gtx C) D {
		return func(gtx C) D {
			w, h, k := gtx.Dp(22), gtx.Dp(16), p.dp
			topoLine(gtx, f32.Pt(k, float32(h)/2), f32.Pt(float32(w)-k, float32(h)/2), 3.5*k, loadColour(use, 0, c), 0, 0)
			return D{Size: image.Pt(w, h)}
		}
	}
	var out []func(C) D
	switch {
	case n.known > 0:
		out = append(out, legend(mark(busyUse-1), tr.T("native.map.trafficRead", "count", n.known, "total", n.cables, "time", p.flow.at.Format("15:04:05"))))
	case p.flow.stop != nil || p.reading != nil || !p.flow.next.IsZero() && len(p.flow.rates) > 0 && p.flow.next.Sub(p.flow.at) <= trafficFirst:
		out = append(out, th.Label(13, c.Muted, tr.T("native.map.trafficWaiting")).Layout)
	default:
		out = append(out, th.Label(13, c.Muted, tr.T("native.map.trafficNone")).Layout)
	}
	if n.busy > 0 {
		out = append(out, legend(mark(busyUse), tr.T("native.map.trafficBusy", "count", n.busy)))
	}
	if n.full > 0 {
		out = append(out, legend(mark(fullUse), tr.T("native.map.trafficFull", "count", n.full)))
	}
	if n.losing > 0 {
		out = append(out, legend(mark(fullUse), tr.T("native.map.trafficDrops", "count", n.losing)))
	}
	return out
}

// rateOf is what goes through a link, false when there is nothing to say of it.
func (p *topoPage) rateOf(l topology.Link) (linkRate, bool) {
	i, drawn := p.linkAt[linkKey(l)]
	if rates := p.ratesNow(); drawn && i < len(rates) {
		return rates[i], rates[i].known || rates[i].tooFast
	}
	return linkRate{}, false
}

// drawLoads writes how full a link is, on those that nearly are or that lose
// packets: what matters most is not said by a colour alone.
func (u *ui) drawLoads(gtx C, at func(topoPoint) f32.Point, unit float32, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	rates := p.ratesNow()
	for i := range rates {
		r := &rates[i]
		l := p.graph.Links[i]
		from, to, ok := p.ends(&l, gtx.Now)
		if !r.known || !r.full() || p.threaded[i] || !ok {
			continue
		}
		a, b := beside(from, to, p.lanes[i])
		line := []f32.Point{at(a), at(b)}
		box, all := u.linePill(gtx, line, u.loadText(r), u.th.C.Bad, unit, taken)
		if box.Empty() {
			// Better over a name than not said.
			box, _ = u.linePill(gtx, line, u.loadText(r), u.th.C.Bad, unit, nil)
			all = append(taken, box)
		}
		taken = all
	}
	return taken
}

// hottest are the links that carry the most of their speed, those that lose
// packets first; of says which are looked at.
func (p *topoPage) hottest(most int, of func(topology.Link) bool) []int {
	rates := p.ratesNow()
	var out []int
	for i := range rates {
		if rates[i].known && p.graph.Links[i].Wired() && of(p.graph.Links[i]) {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(i, j int) int {
		losing := func(r *linkRate) float64 {
			if d := r.drops(); d >= dropsFrom {
				return d
			}
			return 0
		}
		a, b := &rates[i], &rates[j]
		return cmp.Or(cmp.Compare(losing(b), losing(a)), cmp.Compare(b.use(), a.use()),
			cmp.Compare(p.flow.peaks[linkKey(p.graph.Links[j])].use, p.flow.peaks[linkKey(p.graph.Links[i])].use))
	})
	return out[:min(len(out), most)]
}

// hotRow is a link in a list: between whom, how full it is and how full it was.
func (u *ui) hotRow(i int) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	l, r := p.graph.Links[i], p.ratesNow()[i]
	key := linkKey(l)
	if p.flow.hotRows == nil {
		p.flow.hotRows = map[string]*widget.Clickable{}
	}
	click := clickOf(p.flow.hotRows, key)
	end := func(id, port string) string { return strings.TrimSpace(p.label(id, &u.anon) + " " + port) }
	there, back := r.bits()
	said := bitsText(max(there, back))
	if peak, ok := p.flow.peaks[key]; ok {
		said += " · " + tr.T("native.map.peak", "use", percent(peak.use), "time", peak.at.Format("15:04"))
	}
	return func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			return u.mapRow(gtx, click, chosen{link: key}, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(th.Label(13, c.Text, end(l.A, l.APort)).Layout),
							layout.Rigid(th.Label(13, c.Text, end(l.B, l.BPort)).Layout),
							layout.Rigid(th.Label(12, c.Muted, said).Wrapped(2).Layout))
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Max.X = gtx.Dp(100)
						return th.Label(13, loadColour(r.use(), r.drops(), c), cmp.Or(u.loadText(&r), "—")).Bold().Wrapped(2).Layout(gtx)
					}))
			})
		})
	}
}

// boardLoadRows is the list of the links that carry the most.
func (u *ui) boardLoadRows() []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{
		u.boardTitle("trending-up", tr.T("native.map.hot")),
		layout.Spacer{Height: 8}.Layout,
		th.Label(12, c.Muted, tr.T("native.map.hotHint")).Wrapped(9).Layout,
	}
	hot := p.hottest(20, func(topology.Link) bool { return true })
	if len(hot) == 0 {
		return append(rows, layout.Spacer{Height: 10}.Layout, th.Label(13, c.Muted, tr.T("native.map.trafficWaiting")).Wrapped(3).Layout)
	}
	if r := p.ratesNow()[hot[0]]; !r.full() && r.use() < busyUse {
		rows = append(rows, layout.Spacer{Height: 8}.Layout, func(gtx C) D { return th.Stated(gtx, kit.StateGood, tr.T("native.map.hotNone"), 13) })
	}
	for _, i := range hot {
		rows = append(rows, layout.Spacer{Height: 4}.Layout, u.hotRow(i))
	}
	return rows
}

// linkNow is the link described, and its place among those drawn.
func (p *topoPage) linkNow() (l topology.Link, i int, ok bool) {
	if p.link == "" || p.graph == nil {
		return l, 0, false
	}
	if i, ok = p.linkAt[p.link]; ok {
		l = p.graph.Links[i]
	}
	return l, i, ok
}

// linkNamed says that the link chosen is still on the map.
func (p *topoPage) linkNamed() bool {
	_, _, ok := p.linkNow()
	return ok
}

// loadUpdate reads the list of the links and what is asked of the one
// described.
func (u *ui) loadUpdate(gtx C) {
	p := &u.network.topo
	t := &p.flow
	if t.hot.Clicked(gtx) {
		p.setTraffic(true) // which it is about
		p.showBoard(boardLoad)
	}
	if !p.shown().Traffic && p.board == boardLoad {
		p.board = boardNone
	}
	for key, click := range t.hotRows {
		if click.Clicked(gtx) {
			if _, ok := p.linkAt[key]; ok {
				p.choose(chosen{link: key})
				p.flyToLink(gtx.Now, key)
			}
		}
	}
	l, _, ok := p.linkNow()
	if !ok {
		t.speedOf = ""
		return
	}
	for i := range t.speeds {
		t.speeds[i].SingleLine = true
	}
	if t.speedOf != p.link {
		t.speedOf = p.link
		s, _ := p.realSpeed(l)
		for i := range t.speeds {
			text := ""
			if s[i] > 0 {
				text = strconv.FormatFloat(s[i]/1e6, 'f', -1, 64)
			}
			t.speeds[i].SetText(text)
		}
	}
	there, okThere := readSpeed(t.speeds[0].Text())
	back, okBack := readSpeed(t.speeds[1].Text())
	if s, _ := p.realSpeed(l); okThere && okBack && (math.Abs(s[0]-there*1e6) > 1 || math.Abs(s[1]-back*1e6) > 1) {
		p.giveSpeed(l, there, back)
	}
	if t.goTo.Clicked(gtx) {
		p.flyToLink(gtx.Now, p.link)
	}
	if t.alone.Clicked(gtx) {
		p.isolate(isolation{kind: aloneLink, id: p.link})
	}
	if t.watch.Clicked(gtx) {
		u.watchLink(l)
	}
}

func (p *topoPage) flyToLink(now time.Time, key string) {
	i, ok := p.linkAt[key]
	if !ok {
		return
	}
	l := p.graph.Links[i]
	p.flyToDevices(now, []string{l.A, l.B})
	p.show(now, chosen{link: key})
}

// watchable is the port a link is watched by, with what it was read as.
func (p *topoPage) watchable(l topology.Link) (device string, port traffic.Port, from, ok bool) {
	i, drawn := p.linkAt[linkKey(l)]
	if !drawn || !p.shown().Traffic {
		return "", port, false, false
	}
	ends, _ := p.portsOf()
	e := ends[i]
	r, ok := p.flow.rates[e.device][e.index]
	return e.device, r.Port, e.from, ok
}

// watchLink asks for a session that goes on watching what a link carries.
func (u *ui) watchLink(l topology.Link) {
	p := &u.network.topo
	device, port, from, ok := p.watchable(l)
	if !ok {
		u.watchUnread(l)
		return
	}
	u.watchPort(l, device, port, from, u.aside.drawing)
}

// offersWatch says that a link can be watched, and is not yet.
func (u *ui) offersWatch(l topology.Link) bool {
	if !u.may(accounts.Operator) || u.portsWatched(l) != [2]*watchedPart{} {
		return false
	}
	_, _, _, known := u.network.topo.watchable(l)
	if !known {
		_, _, _, known = u.linkEnd(l)
	}
	return known
}

// watchPort asks what of the port of a link is to be watched.
func (u *ui) watchPort(l topology.Link, device string, port traffic.Port, from, aside bool) {
	p := &u.network.topo
	t := &u.network.traffic
	t.ensure()
	t.watch = newWatch(device, cmp.Or(p.labels[device], device), []traffic.Port{port})
	t.watch.aside = aside
	if s, given := p.realSpeed(l); given {
		if !from {
			s[0], s[1] = s[1], s[0]
		}
		t.watch.speeds = map[int][2]float64{port.Index: s}
	}
}

// linkDetails is a link: its ends, what goes through it, and its real speed.
func (u *ui) linkDetails(l topology.Link) []layout.Widget {
	if l.Tunnel != nil {
		return u.tunnelDetails(l)
	}
	if l.Session != nil {
		return u.sessionDetails(l)
	}
	p := &u.network.topo
	t := &p.flow
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{th.Label(14, c.Text, tr.T("native.map.link")).Bold().Layout, layout.Spacer{Height: 6}.Layout}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	var far []func(C) D
	for _, end := range [][2]string{{l.A, l.APort}, {l.B, l.BPort}} {
		for _, w := range u.endRows(end[0], end[1]) {
			add(0, w)
		}
		if w := u.farButton(end[0]); w != nil {
			far = append(far, w)
		}
	}
	if len(far) > 0 {
		add(4, func(gtx C) D { return kit.Flow(gtx, 8, far...) })
	}
	switch {
	case l.Lost:
		add(6, th.Label(12, c.Bad, tr.T("native.map.lost")).Layout)
	case l.Supposed:
		add(6, th.Label(12, c.Muted, u.supposedWord(l)).Wrapped(4).Layout)
	case !l.Both:
		add(6, th.Label(12, c.Muted, strings.ToUpper(l.Protocol)+" · "+tr.T("topology.oneSided")).Wrapped(2).Layout)
	default:
		add(6, th.Label(12, c.Muted, strings.ToUpper(l.Protocol)).Layout)
	}
	rows = append(rows, u.cableNoteRows(l)...)
	rows = append(rows, u.cableDetails(l)...)
	rows = append(rows, u.vlanDetails(l)...)
	rows = append(rows, u.treeDetails(l)...)
	watched := u.watchedOfLink(l)
	add(10, func(gtx C) D {
		parts := []func(C) D{
			th.Button(&t.goTo, kit.Tertiary, tr.T("native.map.centre")).WithIcon("target").Smaller().Layout,
			th.Button(&t.alone, kit.Tertiary, tr.T("native.map.isolate")).WithIcon("eye").Smaller().Layout,
		}
		if u.offersWatch(l) {
			parts = append(parts, th.Button(&t.watch, kit.Tertiary, tr.T("native.traffic.watch")).WithIcon("activity").Off(p.watch.asking != "").Smaller().Layout)
		}
		return kit.Flow(gtx, 8, append(parts, u.askChip()...)...)
	})
	rows = append(rows, watched...)
	add(10, func(gtx C) D { return th.Rule(gtx) })
	names := [2]string{p.label(l.A, &u.anon), p.label(l.B, &u.anon)}
	way := func(i int) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = gtx.Dp(118)
					return th.Label(12, c.TextLight, names[i]).Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: 5}.Layout),
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "chevron-right", 12, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 5}.Layout),
				layout.Flexed(1, th.Label(12, c.TextLight, names[1-i]).Layout))
		}
	}
	r, ok := p.rateOf(l)
	switch {
	case !p.shown().Traffic:
		add(8, th.Label(12, c.Muted, tr.T("native.map.linkUnread")).Wrapped(4).Layout)
	case ok && r.tooFast:
		add(8, u.rateLine(r, false))
	case ok:
		for i, f := range []traffic.Flow{r.there, r.back} {
			add(8, way(i))
			if parts := u.wayParts("", f); len(parts) > 0 {
				add(2, func(gtx C) D { return kit.Flow(gtx, 10, parts...) })
			} else {
				add(2, th.Label(12, c.Muted, "—").Layout)
			}
		}
		if peak, ok := t.peaks[p.link]; ok {
			add(8, th.Label(12, c.Muted, tr.T("native.map.peak", "use", percent(peak.use), "time", peak.at.Format("15:04"))).Layout)
		}
	default:
		add(8, th.Label(12, c.Muted, tr.T("native.map.trafficNone")).Wrapped(3).Layout)
	}
	if keys, _ := p.speedKeys(l); len(keys) == 0 {
		return rows
	}
	add(10, func(gtx C) D { return th.Rule(gtx) })
	add(8, th.Label(13, c.Text, tr.T("native.map.realSpeed")).Bold().Layout)
	add(4, th.Label(12, c.Muted, tr.T("native.map.realSpeedHint")).Wrapped(6).Layout)
	for i := range t.speeds {
		add(8, way(i))
		add(4, func(gtx C) D {
			hint := ""
			if ok && !r.given && r.speed[i] > 0 {
				hint = strconv.FormatFloat(r.speed[i]/1e6, 'f', -1, 64)
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Field(&t.speeds[i], hint).Wide(110).Fixed(!u.may(accounts.Operator)).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Label(12, c.Muted, "Mbit/s").Layout))
		})
		if _, fine := readSpeed(t.speeds[i].Text()); !fine {
			add(2, th.Label(12, c.Bad, tr.T("native.map.realSpeedWrong")).Layout)
		}
	}
	return rows
}

// realUseFormula is the share of a speed that was given, one way.
func realUseFormula(port traffic.Port, out bool, speed float64) string {
	return fmt.Sprintf("%s / %s * 100", port.BitsFormula(out), strconv.FormatFloat(speed, 'f', -1, 64))
}
