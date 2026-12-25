package native

import (
	"context"
	"slices"
	"time"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/traffic"
)

// What goes through the links of the map: the counters of the ports at their
// ends, read while it is asked for. topoload.go shows it.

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
	// dropsFrom is the packets lost a second from which a link is too full: a
	// few are lost whenever two devices find out how fast they can go.
	dropsFrom = 1.0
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
	soon  bool      // other links are drawn than those that were read
	// peaks are the most each link carried, by its key, since the map is shown.
	peaks map[string]linkPeak

	hot     widget.Clickable
	hotRows map[string]*widget.Clickable
	hotTip  kit.Tip
	// The link described: its real speed as it is written, and what is asked
	// of it.
	speedOf            string
	speeds             [2]widget.Editor
	goTo, alone, watch widget.Clickable
}

// linkPeak is the most a link carried, as a share of its speed, and when.
type linkPeak struct {
	use float64
	at  time.Time
}

// linkRate is what goes through a link, from A to B and back.
type linkRate struct {
	known       bool
	there, back traffic.Flow
	// speed is each way's; given says that somebody wrote it, for a link that
	// carries less than its port could.
	speed   [2]float64
	given   bool
	tooFast bool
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

// drops are the packets lost a second on the way that loses the most.
func (r *linkRate) drops() float64 { return max(dropsOf(r.there), dropsOf(r.back)) }

func dropsOf(f traffic.Flow) float64 {
	if f.Dropped == nil {
		return 0
	}
	return *f.Dropped
}

func useOf(f traffic.Flow) float64 {
	if f.Use == nil {
		return -1
	}
	return *f.Use
}

// full says that a link has no room left, or loses what it has none for.
func (r *linkRate) full() bool { return r.use() >= fullUse || r.drops() >= dropsFrom }

// portEnd is an end of a link that can be asked: a device, and its port.
type portEnd struct {
	device string
	index  int
	// from says it is the link's A.
	from bool
}

// portsOf is the end of each link to ask for what goes through it, none when
// neither can be: one is enough, as what comes in at one end went out of the
// other. The device with the most links, so that fewer are asked. What the other
// end throws away it alone knows: also has it where it is asked in any case.
func (p *topoPage) portsOf() (ends, also []portEnd) {
	count := map[string]int{}
	for _, l := range p.graph.Links {
		count[l.A]++
		count[l.B]++
	}
	ends, also = make([]portEnd, len(p.graph.Links)), make([]portEnd, len(p.graph.Links))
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
			if end.index <= 0 {
				continue
			}
			for _, address := range p.asked[end.node] {
				if why, asked := p.answers[address]; asked && why == "" && !p.flow.mute[address][end.index] {
					e := portEnd{address, end.index, end.from}
					if count[end.node] > best {
						e, ends[i], best = ends[i], e, count[end.node]
					}
					also[i] = e
					break
				}
			}
		}
	}
	read := map[string]bool{}
	for _, e := range ends {
		read[e.device] = true
	}
	for i, e := range also {
		if !read[e.device] {
			also[i] = portEnd{}
		}
	}
	return ends, also
}

// forget leaves what was read: another map's, or too long ago to say anything.
func (t *mapTraffic) forget() {
	if t.stop != nil {
		t.stop()
		t.stop = nil
	}
	t.round++
	t.readings, t.rates, t.links, t.run, t.peaks, t.next, t.at, t.stale = nil, nil, nil, nil, nil, time.Time{}, time.Time{}, true
}

// setTraffic has what goes through the links of the map shown read, or not.
func (p *topoPage) setTraffic(on bool) {
	if m := p.shown(); m.Traffic != on {
		m.Traffic = on
		p.touch(0)
		p.flow.forget()
		p.flow.mute, p.flow.tried = nil, nil
	}
}

// trafficRounds reads the ports when it is time to, for as long as the map is
// drawn.
func (u *ui) trafficRounds(gtx C) {
	p := &u.network.topo
	t, m := &p.flow, p.shown()
	if t.toggle.Clicked(gtx) {
		p.setTraffic(!m.Traffic)
	}
	if !m.Traffic || p.graph == nil {
		return
	}
	if !t.drawn.IsZero() && gtx.Now.Sub(t.drawn) > trafficOld {
		t.forget() // the average of an hour is not what goes through now
		p.layers.forgetCounts()
	}
	t.drawn = gtx.Now
	if t.stop != nil {
		return
	}
	// Links that were not drawn are not waited for, unless they were read
	// already.
	if t.soon && !p.stale && p.reading == nil {
		t.soon = false
		if p.unread() {
			t.next = time.Time{}
		}
	}
	if gtx.Now.Before(t.next) {
		gtx.Execute(op.InvalidateCmd{At: t.next})
		return
	}
	ports := map[string][]int{}
	ends, also := p.portsOf()
	for _, e := range slices.Concat(ends, also) {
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

// unread says that a link drawn has a port to ask that never was.
func (p *topoPage) unread() bool {
	ends, _ := p.portsOf()
	return len(p.flow.readings) > 0 && slices.ContainsFunc(ends, func(e portEnd) bool {
		r := p.flow.readings[e.device]
		return e.device != "" && (r == nil || !slices.ContainsFunc(r.Ports, func(o traffic.Port) bool { return o.Index == e.index }))
	})
}

// took is a reading of the ports.
func (t *mapTraffic) took(before, got map[string]*traffic.Reading, now time.Time) {
	rates := map[string]map[int]traffic.Rate{}
	if t.mute == nil {
		t.mute = map[string]map[int]bool{}
	}
	for device, r := range got {
		rates[device] = map[int]traffic.Rate{}
		for _, rate := range traffic.Between(before[device], r) {
			if rate.Counted() {
				rates[device][rate.Index] = rate
				if rate.In.Bits == nil && rate.Out.Bits == nil && !rate.TooFast {
					t.next = now.Add(trafficFirst) // read for the first time
				}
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
	ends, also := p.portsOf()
	for i, e := range ends {
		if l := &p.graph.Links[i]; l.Tunnel != nil {
			t.links[i] = p.tunnelRate(l)
			continue
		} else if l.Session != nil {
			continue
		}
		r, ok := t.rates[e.device][e.index]
		if !ok {
			continue
		}
		l := linkRate{known: r.In.Bits != nil || r.Out.Bits != nil, there: r.Out, back: r.In, speed: [2]float64{r.Speed, r.Speed}, tooFast: r.TooFast}
		if o, ok := t.rates[also[i].device][also[i].index]; ok {
			// What comes in there went out of here.
			l.there.Dropped, l.back.Dropped = plus(l.there.Dropped, o.In.Dropped), plus(l.back.Dropped, o.Out.Dropped)
		}
		if !e.from {
			l.there, l.back = l.back, l.there
		}
		if s, ok := p.realSpeed(p.graph.Links[i]); ok {
			l.speed, l.given = s, true
			l.there, l.back = useAt(l.there, s[0]), useAt(l.back, s[1])
		}
		t.links[i] = l
		if use, key := l.use(), linkKey(p.graph.Links[i]); use >= 0 && use >= t.peaks[key].use {
			if t.peaks == nil {
				t.peaks = map[string]linkPeak{}
			}
			t.peaks[key] = linkPeak{use, t.at}
		}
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
		if !t.from(p.graph.Links[i], p.endOf) {
			r.there, r.back = r.back, r.there
		}
		a, b := r.bits()
		there, back = there+a, back+b
		if use := r.use(); use > fullest {
			fullest, all.there.Use, all.back.Use = use, r.there.Use, r.back.Use
		}
		all.there.Dropped, all.back.Dropped = plus(all.there.Dropped, r.there.Dropped), plus(all.back.Dropped, r.back.Dropped)
		all.known = true
	}
	all.there.Bits, all.back.Bits = &there, &back
	return all
}

// plus adds what is known.
func plus(a, b *float64) *float64 {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	sum := *a + *b
	return &sum
}

// useAt is a flow and the share it is of a speed, unknown when that is 0.
func useAt(f traffic.Flow, speed float64) traffic.Flow {
	f.Use = nil
	if f.Bits != nil && speed > 0 {
		use := *f.Bits / speed * 100
		f.Use = &use
	}
	return f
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
