package native

import (
	"context"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/traffic"
)

// What goes through the links of the map: the counters of the ports at their
// ends, read while it is asked for, and lights that run along each link as fast
// as it carries, both ways apart. Where nothing was read, nothing runs.

const (
	// trafficEvery is how often the ports are read: many devices bring their
	// counters up to date every ten seconds.
	trafficEvery = 15 * time.Second
	// trafficFirst is the wait for the second reading, which the first rates
	// come with.
	trafficFirst = 5 * time.Second
	// trafficOld is how long a rate is still said to be what goes through.
	trafficOld = 3 * trafficEvery
	// A link carries much from half its speed, and is nearly full from 80 %.
	busyUse, fullUse = 50.0, 80.0
	// idleBits is what the devices say to each other on a link nobody uses.
	idleBits = 1000.0
)

// mapTraffic is what is known of it.
type mapTraffic struct {
	toggle widget.Clickable
	tip    kit.Tip

	stop  context.CancelFunc
	round int
	next  time.Time
	// tried are the maps whose links were read again for their ports' numbers,
	// which a map kept from before does not have.
	tried map[string]bool
	// The last reading of each device, and what it said of each port; mute are
	// those whose octets it does not count, by the device and the ifIndex.
	readings map[string]*traffic.Reading
	rates    map[string]map[int]traffic.Rate
	mute     map[string]map[int]bool
	at       time.Time
	// links are the rates of the map's, in their order, worked out again when
	// stale; run is how far the lights of each line have gone, both ways.
	links []linkRate
	stale bool
	step  float32 // the seconds since the last frame
	run   map[string]*[2]float32
	drawn time.Time
	last  time.Time // the last frame
}

// linkRate is what goes through a link, from A to B and back.
type linkRate struct {
	known       bool
	there, back traffic.Flow
	speed       float64
	tooFast     bool
}

// bits are what goes each way, 0 when it is not known.
func (r *linkRate) bits() (there, back float64) {
	if r.there.Bits != nil {
		there = *r.there.Bits
	}
	if r.back.Bits != nil {
		back = *r.back.Bits
	}
	return there, back
}

// use is the busier way's share of the speed, negative when it is not known.
func (r *linkRate) use() float64 {
	use := -1.0
	for _, f := range []traffic.Flow{r.there, r.back} {
		if f.Use != nil {
			use = max(use, *f.Use)
		}
	}
	return use
}

// portEnd is an end of a link that can be asked: a device, and its port.
type portEnd struct {
	device string
	index  int
	// from says it is the link's A.
	from bool
}

// portOf is the end of each link to ask for what goes through it, false when
// neither can be: one is enough, as what comes in at one end went out of the
// other. The device with the most links, so that fewer are asked.
func (p *topoPage) portsOf() []portEnd {
	count := map[string]int{}
	for _, l := range p.graph.Links {
		count[l.A]++
		count[l.B]++
	}
	out := make([]portEnd, len(p.graph.Links))
	for i, l := range p.graph.Links {
		if l.Lost {
			continue
		}
		best := -1
		for _, end := range []struct {
			node  string
			index int
			from  bool
		}{{l.A, l.AIndex, true}, {l.B, l.BIndex, false}} {
			if end.index <= 0 || count[end.node] <= best {
				continue
			}
			for _, address := range p.asked[end.node] {
				if why, asked := p.answers[address]; asked && why == "" && !p.flow.mute[address][end.index] {
					out[i], best = portEnd{address, end.index, end.from}, count[end.node]
					break
				}
			}
		}
	}
	return out
}

// forget leaves what was read: another map's, or too long ago to say anything.
func (t *mapTraffic) forget() {
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	t.round++
	t.readings, t.rates, t.links, t.run, t.next, t.at, t.stale = nil, nil, nil, nil, time.Time{}, time.Time{}, true
}

// trafficRounds reads the ports when it is time to, for as long as the map is
// drawn.
func (u *ui) trafficRounds(gtx C) {
	p := &u.network.topo
	t, m := &p.flow, p.shown()
	if t.toggle.Clicked(gtx) {
		m.Traffic = !m.Traffic
		p.touch(0)
		t.forget()
		t.mute, t.tried = nil, nil
	}
	if !m.Traffic || p.graph == nil {
		return
	}
	if !t.drawn.IsZero() && gtx.Now.Sub(t.drawn) > trafficOld {
		t.forget() // the average of an hour is not what goes through now
	}
	t.drawn = gtx.Now
	if t.stop != nil {
		return
	}
	if gtx.Now.Before(t.next) {
		gtx.Execute(op.InvalidateCmd{At: t.next})
		return
	}
	ports := map[string][]int{}
	for _, e := range p.portsOf() {
		if e.device != "" && !slices.Contains(ports[e.device], e.index) {
			ports[e.device] = append(ports[e.device], e.index)
		}
	}
	if len(ports) == 0 {
		if len(p.graph.Links) > 0 && p.reading == nil && p.adopted && !t.tried[m.ID] {
			if t.tried == nil {
				t.tried = map[string]bool{}
			}
			t.tried[m.ID], p.askNow = true, m.ID
			gtx.Execute(op.InvalidateCmd{})
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.stop = cancel
	t.round++
	round, before, src := t.round, t.readings, u.app
	go func() {
		got, err := src.ReadPorts(ctx, ports, before)
		cancel()
		u.m.post(func() {
			if t.round != round {
				return
			}
			t.stop = nil
			now := time.Now()
			if t.next = now.Add(trafficEvery); err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
				return
			}
			t.took(before, got, now)
		})
	}()
}

// took is a reading of the ports.
func (t *mapTraffic) took(before, got map[string]*traffic.Reading, now time.Time) {
	rates := map[string]map[int]traffic.Rate{}
	if t.mute == nil {
		t.mute = map[string]map[int]bool{}
	}
	for device, r := range got {
		if before[device] == nil {
			t.next = now.Add(trafficFirst)
		}
		rates[device] = map[int]traffic.Rate{}
		for _, rate := range traffic.Between(before[device], r) {
			if rate.Counted() {
				rates[device][rate.Index] = rate
				continue
			}
			if t.mute[device] == nil {
				t.mute[device] = map[int]bool{}
			}
			t.mute[device][rate.Index] = true
		}
	}
	t.readings, t.rates, t.at, t.stale = got, rates, now, true
}

// ratesNow are what goes through each link of the map, nil when it is not
// looked at.
func (p *topoPage) ratesNow() []linkRate {
	t := &p.flow
	if !p.shown().Traffic || p.graph == nil {
		return nil
	}
	if !t.stale && len(t.links) == len(p.graph.Links) {
		return t.links
	}
	t.stale, t.links = false, make([]linkRate, len(p.graph.Links))
	for i, e := range p.portsOf() {
		r, ok := t.rates[e.device][e.index]
		if !ok {
			continue
		}
		l := linkRate{known: r.In.Bits != nil || r.Out.Bits != nil, there: r.Out, back: r.In, speed: r.Speed, tooFast: r.TooFast}
		if !e.from {
			l.there, l.back = l.back, l.there
		}
		t.links[i] = l
	}
	// The lights of what is no longer drawn.
	if len(t.run) > 2*(len(p.graph.Links)+len(p.threads)) {
		t.run = nil
	}
	return t.links
}

// threadRate is what goes through all the links of a thread, from its a to its
// b, the fullest of them saying how full it is.
func (p *topoPage) threadRate(t *mapThread, rates []linkRate) (all linkRate) {
	var there, back float64
	fullest := -1.0
	for _, i := range t.links {
		if i >= len(rates) || !rates[i].known {
			continue
		}
		r := rates[i]
		if !t.from(p.graph.Links[i], p.netOf) {
			r.there, r.back = r.back, r.there
		}
		a, b := r.bits()
		there, back = there+a, back+b
		if use := r.use(); use > fullest {
			fullest, all.there.Use, all.back.Use = use, r.there.Use, r.back.Use
		}
		all.known = true
	}
	all.there.Bits, all.back.Bits = &there, &back
	return all
}

// loadColour is how full something is, in colour.
func loadColour(use float64, c kit.Colours) color.NRGBA {
	switch {
	case use >= fullUse:
		return c.Kind(kit.StateBad)
	case use >= busyUse:
		return c.Kind(kit.StateWarn)
	}
	return kit.Mix(c.Text, c.Accent, 0.5)
}

// runRate has the lights of a line run: each way on its own side, as cars do.
func (u *ui) runRate(gtx C, lights *topoLines, key string, line []f32.Point, r linkRate, unit float32, there float64) {
	p := &u.network.topo
	if !r.known || there < 0.05 {
		return
	}
	t, c := &p.flow, u.th.C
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
	width := max(3.4*unit, 2.4*p.dp)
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
		use := -1.0
		if flow.Use != nil {
			use = *flow.Use
		}
		every := 96 * p.dp
		if unit < 0.45*p.dp {
			every *= 1.7 // seen from far, the links are close to each other
		}
		light := runner{every: every, long: 22 * p.dp, width: width, col: faded(loadColour(use, c), math.Round(there*8)/8)}
		if p.doc.Still {
			gone[way] = light.every / 2
		} else {
			// Ten times as much goes a step faster, from a kilobit to ten gigabits.
			speed := 14 + 20*float32(min(math.Log10(bits/idleBits), 7))
			gone[way] = float32(math.Mod(float64(gone[way]+speed*p.dp*t.step), float64(light.every)))
		}
		light.at = gone[way]
		lights.run(aside(side, width*0.75), light)
	}
}

// aside is a line so far to its right.
func aside(line []f32.Point, by float32) []f32.Point {
	out := make([]f32.Point, len(line))
	for i := range line {
		d := line[min(i+1, len(line)-1)].Sub(line[max(i-1, 0)])
		if l := length(d); l > 0 {
			out[i] = line[i].Add(f32.Pt(-d.Y, d.X).Mul(by / l))
		} else {
			out[i] = line[i]
		}
	}
	return out
}

// bitsText is so many bits per second.
func bitsText(v float64) string { return scale(v, 1000, []string{"", "k", "M", "G", "T"}, "bit/s", 1) }

// rateLine is what goes through a link, out and in seen from one of its ends.
func (u *ui) rateLine(r linkRate, reversed bool) layout.Widget {
	th, c := u.th, u.th.C
	if r.tooFast {
		return th.Label(12, c.Muted, u.tr.T("native.map.trafficTooFast")).Wrapped(2).Layout
	}
	out, in := r.there, r.back
	if reversed {
		out, in = in, out
	}
	way := func(word string, f traffic.Flow) []func(C) D {
		if f.Bits == nil {
			return nil
		}
		text, use := bitsText(*f.Bits), -1.0
		if f.Use != nil {
			use = *f.Use
			text += " (" + percent(use) + ")"
		}
		col := c.Text
		if use >= busyUse {
			col = loadColour(use, c)
		}
		return []func(C) D{func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Label(12, c.Muted, word).Layout),
				layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(th.Label(12, col, text).Layout))
		}}
	}
	parts := append(way(u.tr.T("native.traffic.out"), out), way(u.tr.T("native.traffic.in"), in)...)
	if r.speed > 0 {
		parts = append(parts, th.Label(12, c.Muted, bitsText(r.speed)).Layout)
	}
	return func(gtx C) D { return kit.Flow(gtx, 10, parts...) }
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
	rates := p.ratesNow()
	known, busy, full := 0, 0, 0
	for _, r := range rates {
		if !r.known {
			continue
		}
		known++
		if use := r.use(); use >= fullUse {
			full++
		} else if use >= busyUse {
			busy++
		}
	}
	mark := func(use float64) func(gtx C) D {
		return func(gtx C) D {
			w, h, k := gtx.Dp(26), gtx.Dp(16), p.dp
			lights := topoLines{seen: f32.Pt(float32(w), float32(h))}
			lights.run([]f32.Point{f32.Pt(0, float32(h)/2), f32.Pt(float32(w)-3*k, float32(h)/2)},
				runner{every: 100 * k, long: 20 * k, width: 4 * k, at: 22 * k, col: loadColour(use, c)})
			lights.draw(gtx)
			return D{Size: f32.Pt(float32(w), float32(h)).Round()}
		}
	}
	var out []func(C) D
	switch {
	case known > 0:
		out = append(out, legend(mark(0), tr.T("native.map.trafficRead", "count", known, "total", len(rates), "time", p.flow.at.Format("15:04:05"))))
	case p.flow.stop != nil || p.reading != nil || !p.flow.next.IsZero() && len(p.flow.rates) > 0 && p.flow.next.Sub(p.flow.at) <= trafficFirst:
		out = append(out, th.Label(13, c.Muted, tr.T("native.map.trafficWaiting")).Layout)
	default:
		out = append(out, th.Label(13, c.Muted, tr.T("native.map.trafficNone")).Layout)
	}
	if busy > 0 {
		out = append(out, legend(mark(busyUse), tr.T("native.map.trafficBusy", "count", busy)))
	}
	if full > 0 {
		out = append(out, legend(mark(fullUse), tr.T("native.map.trafficFull", "count", full)))
	}
	return out
}

// rateOf is what goes through a link of the map, false when there is nothing to
// say of it.
func (p *topoPage) rateOf(i int) (linkRate, bool) {
	if rates := p.ratesNow(); i < len(rates) {
		return rates[i], rates[i].known || rates[i].tooFast
	}
	return linkRate{}, false
}

// fullText is how full a link is, as it is written on it.
func fullText(use float64) string { return strconv.Itoa(int(use)) + " %" }

// drawLoads writes how full a link is, on those that nearly are: what matters
// most is not said by a colour alone.
func (u *ui) drawLoads(gtx C, at func(topoPoint) f32.Point, unit float32, taken []image.Rectangle) []image.Rectangle {
	p := &u.network.topo
	for i, r := range p.ratesNow() {
		use := r.use()
		l := p.graph.Links[i]
		if !r.known || use < fullUse || p.threaded[i] || p.pos[l.A] == nil || p.pos[l.B] == nil {
			continue
		}
		a, b := beside(p.motion.at(l.A, gtx.Now), p.motion.at(l.B, gtx.Now), p.lanes[i])
		_, taken = u.linePill(gtx, []f32.Point{at(a), at(b)}, fullText(use), loadColour(use, u.th.C), unit, taken)
	}
	return taken
}
