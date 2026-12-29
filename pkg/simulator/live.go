package simulator

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// What a device made of a model file is set to while it runs.
//
// It is one immutable state, replaced whole by whatever changes it, so that a
// request reads one from its first varbind to its last. A value is worked out
// from the state and the time: nothing ticks, but for a device whose states may
// change by themselves, a level being on its way or swinging across a limit.

// motion is where a control is and where it is going.
type motion struct {
	from, to float64
	start    time.Time
	over     time.Duration
}

func (m motion) end() time.Time { return m.start.Add(m.over) }

func (m motion) at(t time.Time) float64 {
	if m.over <= 0 || !t.Before(m.end()) {
		return m.to
	}
	if !t.After(m.start) {
		return m.from
	}
	return m.from + (m.to-m.from)*float64(t.Sub(m.start))/float64(m.over)
}

// liveShape is what of a device does not change while it runs: how many rows
// each parameter gives it, and the counters whose rate is a formula.
//
// It is made again with the device's tables, when a port of it goes up or down
// or a cable is plugged in.
type liveShape struct {
	m *liveModel
	// counts are the rows of each parameter, and group how many of them there are
	// for each of what it goes by.
	counts, group []int
	seed          uint64
	name          string
	// address is the one it has on its network, and macs those of its interfaces, by
	// ifIndex, once they are made.
	address string
	macs    map[string][]byte
	// provider is the other end of its line to the Internet, when it has one, and line
	// its own.
	provider, line netip.Addr
	rates          []*rateReading
	// moved are the controls that start elsewhere than the model says, by control
	// and row: a port that has a cable in it starts up.
	moved map[[2]int]float64
	// rest is the device as it starts, which is what a value is read from where no
	// agent runs.
	rest *liveState
	// latest is the last state made for the shape: what a counter of it reads for
	// a request that met the device as its tables were being made again.
	latest atomic.Pointer[liveState]
}

func (m *liveModel) shape(id Identity) *liveShape {
	was := &liveShape{m: m, seed: id.Seed, name: id.Name, counts: make([]int, len(m.params)), group: make([]int, len(m.params))}
	for i, p := range m.params {
		was.counts[i] = id.count(p.Name, p.Default)
		if per := m.rows[i].per; per >= 0 {
			was.group[i] = was.counts[i]
			was.counts[i] *= was.counts[per]
		}
	}
	if m.box != nil {
		was.provider, was.line = m.box.network.providerOf(id), m.box.network.wan(id).Addr()
	}
	return was.again(id.Wiring)
}

// again is a shape for the same device's tables made anew, cabled as w says.
func (s *liveShape) again(w *Wiring) *liveShape {
	out := &liveShape{m: s.m, seed: s.seed, name: s.name, counts: s.counts, group: s.group, provider: s.provider, line: s.line}
	if w != nil && s.m.box != nil {
		out.plug(s.m.box, w)
	}
	// What follows others starts where they have it.
	if rows := out.followers(nil); len(rows) > 0 {
		starts := out.starts(nil)
		if out.moved == nil {
			out.moved = map[[2]int]float64{}
		}
		for _, f := range rows {
			out.moved[f.at] = starts[f.at[0]][f.at[1]-1].to
		}
	}
	return out
}

// spot is which row of each a row is.
func (s *liveShape) spot(each, row int) Spot {
	if each < 0 {
		return Spot{}
	}
	return s.m.spot(each, row, s.group[each])
}

// called is the same with how the device numbers it.
func (s *liveShape) called(each, row int) Spot {
	at := s.spot(each, row)
	at.Number = NumberAt(s.m.called[each], at)
	return at
}

// meant are the rows of each that go with a row of choose, for a setting that says
// none: that very row when both are the same; the member of the port that is chosen,
// or every port of the member; what is of the same member; and all of them when the
// two have nothing to do with each other.
func (s *liveShape) meant(each, choose, row int) (from, to int) {
	if each < 0 {
		return 1, 1
	}
	if each == choose {
		return row, row
	}
	if choose >= 0 {
		of := row
		if s.group[choose] > 0 {
			of = (row-1)/s.group[choose] + 1
		}
		switch per, by := s.m.rows[each].per, s.m.rows[choose].per; {
		case by == each:
			return of, of
		case per == choose || per >= 0 && per == by:
			return (of-1)*s.group[each] + 1, of * s.group[each]
		}
	}
	return 1, s.rows(each)
}

// start is where a control's row starts.
func (s *liveShape) start(control, row int) float64 {
	if v, ok := s.moved[[2]int{control, row}]; ok {
		return v
	}
	return s.m.controls[control].start(row)
}

func (s *liveShape) rows(each int) int {
	if each < 0 {
		return 1
	}
	return s.counts[each]
}

// starts are the controls as the model starts them, but for what kept says a
// person set, by key.
func (s *liveShape) starts(kept map[string]float64) [][]motion {
	out := make([][]motion, len(s.m.controls))
	for i := range s.m.controls {
		c := &s.m.controls[i]
		out[i] = make([]motion, s.rows(c.each))
		for row := range out[i] {
			v := s.start(i, row+1)
			if k, ok := kept[c.key(row+1)]; ok && c.takes(k) == nil {
				v = k
			}
			out[i][row] = motion{from: v, to: v}
		}
	}
	s.settled(out, s.followers(kept))
	return out
}

// key is what names a control's row: "cpu1", or "fan.3".
func (c *control) key(row int) string {
	if c.each < 0 {
		return c.id
	}
	return c.id + "." + strconv.Itoa(row)
}

// takes reports what keeps c from being set to v.
func (c *control) takes(v float64) error {
	if c.level != nil {
		if !(v >= c.level.Min && v <= c.level.Max) {
			return fmt.Errorf("%s goes from %v to %v, not to %v", c.id, c.level.Min, c.level.Max, v)
		}
		return nil
	}
	if !slices.ContainsFunc(c.states, func(s State) bool { return float64(s.Value) == v }) {
		return fmt.Errorf("%v is no state of %s", v, c.id)
	}
	return nil
}

// liveState is what a device is set to from at on.
type liveState struct {
	of          *liveShape
	started, at time.Time
	// own is the device's own time at at, which goes pace times faster than ours,
	// and born what it was when the device started.
	own, born time.Time
	pace      float64
	// latched are the limits that were gone past and not yet come back from, and
	// trembles how far rows tremble whose shape says so.
	latched  map[[2]int]bool
	trembles map[[2]int]float64
	// counted is how many seconds the counters had counted at at, and speed how
	// many more they count in one.
	counted, speed float64
	motions        [][]motion
	// moving is when the last level on its way arrives; at or before, none is.
	moving time.Time
	tracks []track
}

// ownAt is the device's own time at t.
func (st *liveState) ownAt(t time.Time) time.Time {
	return st.own.Add(t.Sub(st.at) * time.Duration(st.pace))
}

// oursAt is when the device's own time is t, or has just been: never before, or what is
// due at t would be looked at again and again.
func (st *liveState) oursAt(t time.Time) time.Time {
	by := t.Sub(st.own)
	if by > 0 {
		by += time.Duration(st.pace) - 1
	}
	return st.at.Add(by / time.Duration(st.pace))
}

func (st *liveState) countedAt(t time.Time) float64 {
	return st.counted + max(t.Sub(st.at).Seconds(), 0)*st.speed
}

// view is what formulas read at t.
func (st *liveState) view(t time.Time) *liveView { return &liveView{st: st, now: t} }

func (st *liveState) steady(t time.Time) *liveView { return &liveView{st: st, now: t, steady: true} }

func (v *liveView) control(i, row int) float64 {
	c := &v.st.of.m.controls[i]
	x := v.st.motions[i][row-1].at(v.now)
	swing := c.swing
	if by, ok := v.st.trembles[[2]int{i, row}]; ok {
		swing = by
	}
	// A level at its lowest stays there: no traffic is no traffic.
	if v.steady || swing == 0 || x <= c.level.Min {
		return x
	}
	s := Swing{Period: c.period, Seed: v.st.of.seed + 1<<24 + uint64(i)<<12 + uint64(row)}
	x += swing * s.wave(v.st.ownAt(v.now).Sub(v.st.born).Seconds())
	return min(max(x, c.level.Min), c.level.Max)
}

func (v *liveView) computed(i, row int) float64 {
	key := [2]int{i, row}
	if x, ok := v.memo[key]; ok {
		return x
	}
	x := v.st.of.m.computed[i].formula.at(v, row)
	if v.memo == nil {
		v.memo = map[[2]int]float64{}
	}
	v.memo[key] = x
	return x
}

// next is st from now on, set to motions and counting at speed. The counters
// carry on from where they are.
func (st *liveState) next(now time.Time, motions [][]motion, speed float64) *liveState {
	if now.Before(st.at) {
		now = st.at
	}
	n := &liveState{of: st.of, started: st.started, at: now, counted: st.countedAt(now), speed: speed, motions: motions,
		own: st.ownAt(now), born: st.born, pace: st.pace, latched: st.latched, trembles: st.trembles}
	changed := make([]bool, len(motions))
	ends := make([]time.Time, len(motions))
	for i, rows := range motions {
		changed[i] = !slices.Equal(rows, st.motions[i])
		for _, m := range rows {
			if m.over > 0 && m.end().After(now) && m.end().After(ends[i]) {
				ends[i] = m.end()
			}
		}
		if ends[i].After(n.moving) {
			n.moving = ends[i]
		}
	}
	t := tracker{st: n, ends: ends}
	n.tracks = make([]track, len(st.of.rates))
	for i, r := range st.of.rates {
		switch {
		case i >= len(st.tracks):
			n.tracks[i] = t.track(r, 0)
		case speed == st.speed && !r.follows(changed):
			n.tracks[i] = st.tracks[i]
		default:
			n.tracks[i] = t.track(r, st.tracks[i].at(n.counted, r.swing))
		}
	}
	if len(st.of.m.latches) > 0 {
		n.latched = n.latches(now)
	}
	st.of.latest.Store(n)
	return n
}

// over is st for the tables of another shape of the device.
func (st *liveState) over(s *liveShape, now time.Time) *liveState {
	n := *st
	n.of, n.tracks = s, nil
	return n.next(now, st.motions, st.speed)
}

// track is what a counter whose rate is a formula counts from a state on: a
// rate over each of a few stretches of time, so that it is the sum of them and
// never goes back.
type track []counted

type counted struct{ from, sum, rate float64 }

// trackSteps is how many stretches the time a level takes to arrive is cut in, unless
// it is no longer than a tick of what goes by itself.
const trackSteps = 16

// tracker works out what the counters of a state count.
type tracker struct {
	st *liveState
	// ends are when the last row of each control arrives, zero when none is on its way.
	ends []time.Time
	// views are the moments they are worked out at, the same for many, and room is
	// where what they come to is written: a switch has a thousand of them.
	views map[time.Time]*liveView
	room  []counted
}

func (t *tracker) rate(r *rateReading, at time.Time) float64 {
	v := t.views[at]
	if v == nil {
		if v = t.st.steady(at); t.views == nil {
			t.views = map[time.Time]*liveView{}
		}
		t.views[at] = v
	}
	return r.rate(v)
}

func (t *tracker) track(r *rateReading, base float64) track {
	st := t.st
	first := len(t.room)
	add := func(at time.Time, perSecond float64) {
		from := st.countedAt(at)
		if k := len(t.room) - 1; k >= first {
			base = t.room[k].sum + t.room[k].rate*r.swing.swung(t.room[k].from, from)
		}
		if t.room == nil {
			t.room = make([]counted, 0, 2*len(st.of.rates))
		}
		t.room = append(t.room, counted{from, base, perSecond})
	}
	if end := r.arrives(t.ends); !end.IsZero() {
		steps := trackSteps
		if end.Sub(st.at) <= pilotTick {
			steps = 1
		}
		slice := end.Sub(st.at) / time.Duration(steps)
		for k := range steps {
			at := st.at.Add(time.Duration(k) * slice)
			add(at, t.rate(r, at.Add(slice/2)))
		}
		add(end, t.rate(r, end))
	} else {
		add(st.at, t.rate(r, st.at))
	}
	return track(t.room[first:len(t.room):len(t.room)])
}

// at is what was counted once the counters had run for counted seconds.
func (t track) at(counted float64, s Swing) float64 {
	k := len(t) - 1
	for k > 0 && t[k].from > counted {
		k--
	}
	return t[k].sum + t[k].rate*s.swung(t[k].from, max(counted, t[k].from))
}

// Change is one line of what a device did, as a manager would read it.
type Change struct {
	At   time.Time
	Kind string
	// OID is what changed, for a value, Object what the model file calls it,
	// and From and To what it was and is.
	OID, Object, From, To string
	// Over is how long it takes to get there.
	Over time.Duration
	// Name is the notification's, or the breakdown's, and Spot what it was about.
	Name string
	Spot
	// Why is what it comes from, nil when nothing says.
	Why *Cause
	// Sent are where a notification went, none when the device has nowhere to
	// send one.
	Sent []string
	// Others is how many more changed the same way at once: the ports of a switch
	// that lost its power.
	Others int
	// level is a value that follows a level, and last when it was last moved in
	// the same gesture, by our time.
	level bool
	last  time.Time
}

// The kinds of a Change.
const (
	ChangeValue        = "value"
	ChangeNotification = "notification"
	ChangeBreakdown    = "breakdown"
	ChangeMended       = "mended"
	// ChangeGone and ChangeBack are rows that are no longer there, or there again:
	// Object is the first of what is, and From or To what it says.
	ChangeGone = "gone"
	ChangeBack = "back"
	// ChangeRefused is something the device could not be put in: Name says why.
	ChangeRefused = "refused"
	// ChangeStarted is a device that was switched on with the autopilot.
	ChangeStarted = "started"
)

const (
	// maxChanges is how many lines a device keeps, and maxChangesAtOnce how
	// many one change writes.
	maxChanges       = 200
	maxChangesAtOnce = 40
	// liveTick is how often a device whose states may change by themselves is
	// looked at.
	liveTick = time.Second
	// sameGesture is how close two changes of a level are to be one: a slider
	// being drawn along.
	sameGesture = 3 * time.Second
)

// hold is what a breakdown sets a control's row to, over what a person did.
type hold struct {
	m   motion
	seq int
}

type run struct {
	b   *breakdown
	row int
	// started is by the device's own time, and last how long it goes on, 0 until it is
	// stopped.
	started time.Time
	last    time.Duration
	// brought is one that a condition started.
	brought bool
	next    int // of its steps
	holds   map[[2]int]hold
	// resting is one that is over and comes back, at started.
	resting bool
}

// watcher is something whose state is said when it changes: a value a manager
// reads, or a control or a computed value that notifies.
type watcher struct {
	r      *formulaReading // nil for one that only notifies
	f      *formula        // nil for a control
	index  int             // the control
	row    int
	notify map[int]string
	// follows is one that depends on a level, and may change by itself.
	follows bool
	seen    float64
}

func (w *watcher) read(v *liveView) float64 {
	if w.f != nil {
		return w.f.at(v, w.row)
	}
	return v.control(w.index, w.row)
}

// live is a device's settings while it runs.
type live struct {
	shape *liveShape
	state atomic.Pointer[liveState]
	// send has the device send a notification about a row, and says where to.
	send func(name string, row Spot) []string
	// agent is what runs the device, nil where nothing does, make how its tables
	// are made, and onLinks is told when a port of it went up or down.
	agent   *Agent
	make    tables
	onLinks func()

	mu sync.Mutex
	// wiring is how the device is cabled, and links the state of the interfaces
	// its file says the state of, as its tables were last made.
	wiring *Wiring
	links  []byte
	// there is which of the rows that come and go were there.
	there      []bool
	breakdowns []breakdown
	base       [][]motion
	runs       []*run
	seq        int
	log        []Change
	watch      []watcher
	// measured are the values that are a level's, said once when it is moved.
	measured []*formulaReading
	// restless says that a level some watcher depends on swings.
	restless bool
	// written are the rows a manager put where they are, by a SET.
	written map[[2]int]bool

	// pilot is how the device lives by itself, led the rows that do, in their order,
	// until when they were worked out, and still that they stay there.
	pilot Pilot
	// asleep is a device that does not run, whose settings are changed for its next
	// start.
	asleep bool
	led    []*led
	until  time.Time
	still  bool
	// quick is how soon the first of what follows is there, in seconds.
	quick float64
	rand  *rand.Rand
	// seen is when somebody last looked at the device's page.
	seen time.Time
	// brought are the breakdowns that a condition brings, unseen says that what they
	// read may have changed since they were looked at, at looked.
	brings  bool
	brought map[breakRow]brought
	unseen  bool
	looked  time.Time
	// before is the device as it was when it was last looked at for what changed.
	before *liveView
	// mishap is when the device next breaks down by itself, by its own time.
	mishap time.Time
	traces map[[2]int]*trace

	wake, quit, done chan struct{}
}

func newLive(shape *liveShape, objs []Object, kept map[string]float64, p Pilot) *live {
	l := &live{shape: shape, breakdowns: shape.m.breakdowns, base: shape.starts(kept), pilot: p.clone(), brought: map[breakRow]brought{},
		written: map[[2]int]bool{}, traces: map[[2]int]*trace{}, rand: rand.New(rand.NewPCG(shape.seed, uint64(time.Now().UnixNano()))),
		send: func(string, Spot) []string { return nil }, wake: make(chan struct{}, 1), quit: make(chan struct{})}
	l.led = l.leads(nil)
	l.bringing()
	for _, d := range l.led {
		c := &shape.m.controls[d.at[0]]
		_, d.held = kept[c.key(d.at[1])]
		d.held = d.held && (d.always || p.On)
	}
	st := shape.first(l.effective(), time.Time{})
	l.state.Store(st)
	l.links, l.there = shape.m.box.links(st.view(time.Time{})), shape.m.there(st.view(time.Time{}))
	l.watches(objs, st.view(time.Time{}))
	return l
}

// watched is what a watcher looks at, whichever tables the device answers from.
type watched struct {
	oid        string
	f          *formula
	index, row int
}

func (w *watcher) at() watched {
	if w.r != nil {
		return watched{oid: w.r.oid}
	}
	return watched{f: w.f, index: w.index, row: w.row}
}

// watches has what is in objs watched, from where it was last seen or, for what
// was not there, from where it is in v.
func (l *live) watches(objs []Object, v *liveView) {
	seen := map[watched]float64{}
	for i := range l.watch {
		seen[l.watch[i].at()] = l.watch[i].seen
	}
	m := l.shape.m
	l.watch, l.measured, l.restless = nil, nil, false
	add := func(w watcher) {
		if w.f != nil {
			w.follows = l.follows(w.f)
		} else {
			c := &m.controls[w.index]
			w.follows = c.follows != nil || c.turns != nil
		}
		was, ok := seen[w.at()]
		if w.seen = was; !ok {
			w.seen = w.read(v)
		}
		l.watch = append(l.watch, w)
	}
	for _, o := range objs {
		r, ok := o.Value.(*formulaReading)
		switch {
		case !ok || o.NotifyOnly:
		case r.f.measures:
			l.measured = append(l.measured, r)
		default:
			add(watcher{r: r, f: r.f, row: r.row})
		}
	}
	for i := range m.controls {
		if c := &m.controls[i]; len(c.notify) > 0 {
			for row := 1; row <= l.shape.rows(c.each); row++ {
				add(watcher{index: i, row: row, notify: c.notify})
			}
		}
	}
	for i := range m.computed {
		if c := &m.computed[i]; len(c.notify) > 0 {
			for row := 1; row <= l.shape.rows(c.each); row++ {
				add(watcher{f: c.formula, row: row, notify: c.notify})
			}
		}
	}
	for i := range m.box.ifs {
		for _, f := range []*formula{m.box.ifs[i].up, m.box.ifs[i].adminDown} {
			if f != nil {
				l.follows(f)
			}
		}
	}
	for _, f := range m.present {
		l.follows(f)
	}
}

// follows says that f may change by itself, reading a level or the time, and that the
// device is to be looked at all the while when it reads the time or one that swings.
func (l *live) follows(f *formula) bool {
	any := f.ticks
	l.restless = l.restless || f.ticks
	for i := range f.controls {
		c := &l.shape.m.controls[i]
		any = any || c.level != nil || c.follows != nil || c.turns != nil
		l.restless = l.restless || l.shape.m.controls[i].swing > 0
	}
	return any
}

// first is the state of a device that started then.
func (s *liveShape) first(motions [][]motion, started time.Time) *liveState {
	st := &liveState{of: s, started: started, at: started, own: started, born: started, pace: 1, speed: 1, motions: motions}
	return st.next(started, motions, 1)
}

// begin has the settings follow a device that starts now.
func (l *live) begin(now time.Time, speed float64) {
	l.beginAt(now, speed)
	l.done = make(chan struct{})
	go l.follow()
}

func (l *live) beginAt(now time.Time, speed float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.boot(now)
	st := l.shape.first(l.effective(), now)
	st.speed, st.pace, st.trembles = speed, l.pilot.speed(), l.trembles()
	l.state.Store(st)
	l.scheduleMishap(now)
	l.unseen = true
	if l.pilot.On && len(l.led) > 0 {
		l.say(Change{At: now, Kind: ChangeStarted})
	}
	v := st.view(now)
	for i := range l.watch {
		l.watch[i].seen = l.watch[i].read(v)
	}
}

func (l *live) end() {
	close(l.quit)
	<-l.done
}

// follow does what is due when it is: a breakdown's steps, its end, and the
// states that change by themselves.
func (l *live) follow() {
	defer close(l.done)
	for {
		var due <-chan time.Time
		if next, ok := l.due(time.Now()); ok {
			due = time.After(time.Until(next))
		}
		select {
		case <-l.quit:
			return
		case <-l.wake:
		case <-due:
			l.advance(time.Now())
		}
	}
}

func (l *live) stir() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// due is when something is next to be done, and false when nothing is.
func (l *live) due(now time.Time) (time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var next time.Time
	sooner := func(t time.Time) {
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	st := l.state.Load()
	own := func(t time.Time) { sooner(st.oursAt(t)) }
	for _, r := range l.runs {
		if r.resting {
			own(r.started)
			continue
		}
		if r.next < len(r.b.steps) {
			own(r.started.Add(r.b.steps[r.next].after))
		}
		if r.last > 0 {
			own(r.started.Add(r.last))
		}
	}
	l.awaited(own)
	if !l.mishap.IsZero() {
		own(l.mishap)
	}
	if l.unseen && l.brings {
		sooner(l.looked.Add(liveTick / 10))
	}
	if len(l.led) > 0 && !l.still {
		sooner(l.until)
	}
	if _, _, moves := l.laid(); l.restless {
		sooner(now.Add(liveTick))
	} else if moves.After(now) {
		sooner(now.Add(liveTick))
		sooner(moves)
	}
	if next.IsZero() {
		return next, false
	}
	if next.Before(now) {
		next = now
	}
	return next, true
}

// advance does what is due by now.
func (l *live) advance(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var ended []*run
	own := l.state.Load().ownAt(now)
	for _, r := range l.runs {
		if r.resting {
			if r.started.After(own) {
				continue
			}
			r.resting = false
			l.say(Change{At: now, Kind: ChangeBreakdown, Name: r.b.name, Spot: l.about(r), Why: &Cause{Kind: CauseTime}})
		}
		for r.next < len(r.b.steps) && !r.started.Add(r.b.steps[r.next].after).After(own) {
			l.step(r, now)
		}
		if r.last > 0 && !r.started.Add(r.last).After(own) {
			ended = append(ended, r)
		}
	}
	for _, r := range ended {
		l.mend(r, &Cause{Kind: CauseTime}, now)
		if r.b.every > 0 {
			// Missed while the computer slept, a time is not made up for.
			for !r.started.After(own) {
				r.started = r.started.Add(r.b.every)
			}
			r.next, r.resting, r.holds = 0, true, map[[2]int]hold{}
			l.runs = append(l.runs, r)
		}
	}
	if !l.mishap.IsZero() && !l.mishap.After(own) {
		l.happen(now)
		l.scheduleMishap(own)
	}
	if len(ended) > 0 {
		l.commit(now)
		return
	}
	if len(l.led) > 0 && !l.still && !l.until.After(now) {
		l.forward(now)
	}
	if l.brings {
		l.conditions(now)
	}
	l.relatch(now)
	l.relink(now)
	l.notice(now, false)
}

// forward has what goes by itself go on until the next look at it.
func (l *live) forward(now time.Time) {
	l.drive(now)
	prev := l.state.Load()
	l.state.Store(prev.next(now, l.effective(), prev.speed))
	l.trace(now)
	l.unseen = true
}

// relatch keeps which limits have been gone past since they were looked at.
func (l *live) relatch(now time.Time) {
	st := l.state.Load()
	if len(l.shape.m.latches) == 0 {
		return
	}
	if latched := st.latches(now); !maps.Equal(latched, st.latched) {
		n := *st
		n.latched = latched
		l.state.Store(&n)
	}
}

// step does the next step of r.
func (l *live) step(r *run, now time.Time) {
	s := &r.b.steps[r.next]
	r.next++
	v := l.state.Load().steady(now)
	for _, set := range s.sets {
		each := l.shape.m.controls[set.control].each
		from, to := set.row, set.row
		if set.row == 0 {
			from, to = l.shape.meant(each, r.b.choose, r.row)
		}
		for row := from; row <= min(to, l.shape.rows(each)); row++ {
			m := motion{to: set.to, start: now}
			if l.shape.m.controls[set.control].level != nil {
				m.from, m.over = v.control(set.control, row), time.Duration(float64(s.over)/v.st.pace)
			}
			l.seq++
			r.holds[[2]int{set.control, row}] = hold{m: m, seq: l.seq}
		}
	}
	// The next step starts from this one, and what is sent carries it.
	l.commit(now)
	if s.notify != "" {
		l.sent(s.notify, l.about(r), &Cause{Kind: CauseBreakdown, Name: r.b.name, Spot: l.about(r)}, now)
	}
}

// mend takes r away, giving back what it was set over.
func (l *live) mend(r *run, why *Cause, now time.Time) {
	v := l.state.Load().steady(now)
	l.runs = slices.DeleteFunc(l.runs, func(o *run) bool { return o == r })
	for at := range r.holds {
		if l.holder(at) != nil || l.shape.m.controls[at[0]].level == nil || r.b.endOver == 0 {
			continue
		}
		if d := l.ledAt(at); d != nil && !d.held {
			d.glide = r.b.endOver.Seconds()
			continue
		}
		l.rebase(at, motion{from: v.control(at[0], at[1]), to: l.base[at[0]][at[1]-1].to, start: now, over: time.Duration(float64(r.b.endOver) / v.st.pace)})
	}
	if r.resting {
		return
	}
	l.say(Change{At: now, Kind: ChangeMended, Name: r.b.name, Spot: l.about(r), Why: why})
	if r.b.endNotify != "" {
		l.commit(now)
		l.sent(r.b.endNotify, l.about(r), &Cause{Kind: CauseBreakdown, Name: r.b.name, Spot: l.about(r)}, now)
	}
}

// about is what a breakdown is about, nothing for one that is about the device.
func (l *live) about(r *run) Spot { return l.shape.called(r.b.choose, r.row) }

// holder is the breakdown that sets a control's row, the last one to have.
func (l *live) holder(at [2]int) *run {
	var best *run
	seq := 0
	for _, r := range l.runs {
		if h, ok := r.holds[at]; ok && h.seq > seq {
			best, seq = r, h.seq
		}
	}
	return best
}

// effective is where every control is going: where a breakdown puts it, what goes by
// itself, or a person.
func (l *live) effective() [][]motion {
	out, _, _ := l.laid()
	return out
}

// commit has the device answer by its settings as they are now.
func (l *live) commit(now time.Time) {
	prev := l.state.Load()
	l.drive(now)
	from := prev
	if trembles := l.trembles(); !maps.Equal(trembles, prev.trembles) {
		n := *prev
		n.trembles, from = trembles, &n
	}
	next := from.next(now, l.effective(), prev.speed)
	l.state.Store(next)
	l.unseen = true
	l.trace(now)
	was, is := prev.steady(now), next.steady(cmp.Or(next.moving, now))
	lines := 0
	for _, r := range l.measured {
		at, over, ok := l.touched(r.f, prev, next, now)
		if !ok {
			continue
		}
		a, b := r.text(was), r.text(is)
		if a == b || lines == maxChangesAtOnce {
			continue
		}
		lines++
		l.say(Change{At: now, Kind: ChangeValue, OID: r.oid, Object: r.name, From: a, To: b, Over: over, level: true, Why: l.mover(at)})
	}
	l.relink(now)
	l.notice(now, true)
}

// touched is a row f depends on that a person or a breakdown has just sent somewhere
// else, and for how long it is on its way by the device's own time: what goes by
// itself does so all the while, and is not said.
func (l *live) touched(f *formula, prev, next *liveState, now time.Time) (at [2]int, over time.Duration, ok bool) {
	for i := range f.controls {
		for k, m := range next.motions[i] {
			here := [2]int{i, k + 1}
			if m == prev.motions[i][k] {
				continue
			}
			if d := l.ledAt(here); d != nil && !d.held && l.holder(here) == nil {
				continue
			}
			if on := time.Duration(float64(m.end().Sub(now)) * next.pace); !ok || on > over {
				at, over, ok = here, max(on, 0), true
			}
		}
	}
	return at, over, ok
}

// mover is who has a row where it is.
func (l *live) mover(at [2]int) *Cause {
	if r := l.holder(at); r != nil {
		return &Cause{Kind: CauseBreakdown, Name: r.b.name, Spot: l.about(r)}
	}
	if d := l.ledAt(at); d != nil && !d.held {
		return cmp.Or(d.why, &Cause{Kind: CausePilot})
	}
	if l.written[at] {
		return &Cause{Kind: CauseWritten}
	}
	return &Cause{Kind: CauseHand}
}

// why is what the value a watcher looks at comes from, for one that was as before says.
func (l *live) why(w *watcher, before, v *liveView) *Cause {
	at, ok := [2]int{w.index, w.row}, w.f == nil
	if !ok {
		at, ok = w.f.setting(w.row)
	}
	if ok {
		return l.mover(at)
	}
	return asked{was: before, is: v}.because(w.f.root, w.row)
}

// notice says what is in another state than it was last seen in, and sends what
// that notifies: all, or only what changes by itself.
func (l *live) notice(now time.Time, all bool) {
	st := l.state.Load()
	v := st.view(now)
	before := l.before
	was := *st
	was.tracks = nil // a switch has a thousand
	l.before = &liveView{st: &was, now: now}
	type note struct {
		name string
		at   Spot
		why  *Cause
	}
	var notes []note
	lines := 0
	for i := range l.watch {
		w := &l.watch[i]
		if !all && !w.follows {
			continue
		}
		x := w.read(v)
		if x == w.seen {
			continue
		}
		was := w.seen
		w.seen = x
		if w.r != nil {
			if a, b := w.r.written(was), w.r.written(x); a != b && lines < maxChangesAtOnce {
				lines++
				l.say(Change{At: now, Kind: ChangeValue, OID: w.r.oid, Object: w.r.name, From: a, To: b, Why: l.why(w, before, v)})
			}
		}
		if name := w.notify[int(math.Round(x))]; name != "" {
			notes = append(notes, note{name, l.shape.spot(l.each(w), w.row), l.why(w, before, v)})
		}
	}
	for _, n := range notes {
		l.sent(n.name, n.at, n.why, now)
	}
}

// each is what w is a row of, or -1.
func (l *live) each(w *watcher) int {
	if w.f != nil {
		return w.f.each
	}
	return l.shape.m.controls[w.index].each
}

func (l *live) sent(name string, at Spot, why *Cause, now time.Time) {
	l.say(Change{At: now, Kind: ChangeNotification, Name: name, Spot: at, Sent: l.send(name, at), Why: why})
}

// say keeps a line of what the device did, at its own time.
func (l *live) say(c Change) {
	c.last, c.At = c.At, l.state.Load().ownAt(c.At)
	// A slider drawn along is one change, from where it was to where it is.
	if c.level && c.Over == 0 {
		for i := len(l.log) - 1; i >= 0; i-- {
			o := &l.log[i]
			if !o.level || o.OID != c.OID {
				continue
			}
			if o.Over > 0 || c.last.Sub(o.last) > sameGesture {
				break
			}
			if o.To, o.last = c.To, c.last; o.From == o.To {
				l.log = slices.Delete(l.log, i, i+1)
			}
			return
		}
	}
	l.log = append(l.log, c)
	if n := len(l.log) - maxChanges; n > 0 {
		l.log = slices.Delete(l.log, 0, n)
	}
}

// set puts a control's row at v, whatever a breakdown was doing with it.
func (l *live) set(key string, v float64, now time.Time) error {
	i, row, err := l.shape.find(key)
	if err != nil {
		return err
	}
	if err := l.shape.m.controls[i].takes(v); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.written, [2]int{i, row})
	l.setLocked([2]int{i, row}, v, now)
	return nil
}

func (l *live) setLocked(at [2]int, v float64, now time.Time) {
	was := l.base[at[0]][at[1]-1]
	if d := l.ledAt(at); d != nil && !d.held {
		// It is held there from now on, and was elsewhere by itself.
		d.held, was = true, l.state.Load().motions[at[0]][at[1]-1]
		if l.shape.m.controls[at[0]].level != nil || was.to != v {
			was = motion{from: v, to: v, start: now}
		}
		l.rebase(at, was)
	} else if was.to != v || was.end().After(now) {
		l.rebase(at, motion{from: v, to: v, start: now}) // it has been there since then
	}
	for _, r := range slices.Clone(l.runs) {
		if _, ok := r.holds[at]; !ok {
			continue
		}
		delete(r.holds, at)
		if len(r.holds) == 0 && r.next == len(r.b.steps) {
			// Nothing of it is left: it was put right by hand.
			l.mend(r, l.byHand(at), now)
		}
	}
	l.commit(now)
	l.stir()
}

// byHand is who has just set a row.
func (l *live) byHand(at [2]int) *Cause {
	if l.written[at] {
		return &Cause{Kind: CauseWritten}
	}
	return &Cause{Kind: CauseHand}
}

// find is the control and the row a key names.
func (s *liveShape) find(key string) (index, row int, err error) {
	id, at, fixed := strings.Cut(key, ".")
	sym, ok := s.m.symbols[id]
	if ok && sym.kind == symControl {
		if !fixed && sym.each < 0 {
			return sym.index, 1, nil
		}
		if n, err := strconv.Atoi(at); fixed && sym.each >= 0 && err == nil && n >= 1 && n <= s.rows(sym.each) {
			return sym.index, n, nil
		}
	}
	return 0, 0, fmt.Errorf("the device has no %q to set", key)
}

var errNoBreakdown = errors.New("the device's model has no such breakdown")

// start starts a breakdown, about a row when it is about one.
func (l *live) start(id string, row int, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.IndexFunc(l.breakdowns, func(b breakdown) bool { return b.id == id })
	if i < 0 {
		return errNoBreakdown
	}
	b := l.breakdowns[i]
	_, err := l.startLocked(&b, row, &Cause{Kind: CauseHand}, now)
	return err
}

// try starts a breakdown the model does not have, in the place of the last one
// that was tried.
func (l *live) try(d BreakdownDraft, row int, now time.Time) error {
	c := d.file("")
	c.ID = tried
	b, err := l.shape.m.compileBreakdown(c)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range slices.Clone(l.runs) {
		if r.b.id == tried {
			l.mend(r, &Cause{Kind: CauseHand}, now)
		}
	}
	_, err = l.startLocked(&b, row, &Cause{Kind: CauseHand}, now)
	return err
}

// tried is the id of a breakdown that is tried.
const tried = "tried-now"

// startLocked starts b, and returns it under way: nil when it already was.
func (l *live) startLocked(b *breakdown, row int, why *Cause, now time.Time) (*run, error) {
	switch {
	case b.choose < 0:
		row = 1
	case row < 1 || row > l.shape.rows(b.choose):
		return nil, fmt.Errorf("the device has %d of these, and not a number %d", l.shape.rows(b.choose), row)
	}
	if slices.ContainsFunc(l.runs, func(r *run) bool { return r.b.id == b.id && r.row == row }) {
		return nil, nil // under way
	}
	r := &run{b: b, row: row, started: l.state.Load().ownAt(now), last: b.last, holds: map[[2]int]hold{},
		brought: why.Kind != CauseHand && why.Kind != CauseChance}
	l.runs = append(l.runs, r)
	l.say(Change{At: now, Kind: ChangeBreakdown, Name: b.name, Spot: l.about(r), Why: why})
	for r.next < len(b.steps) && b.steps[r.next].after == 0 {
		l.step(r, now)
	}
	l.stir()
	return r, nil
}

// stop ends a breakdown under way.
func (l *live) stop(id string, row int, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range slices.Clone(l.runs) {
		if r.b.id == id && (r.row == row || r.b.choose < 0) {
			l.mend(r, &Cause{Kind: CauseHand}, now)
		}
	}
	l.commit(now)
	l.stir()
	return nil
}

// restore puts everything back as the model starts it.
func (l *live) restore(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range slices.Clone(l.runs) {
		l.mend(r, &Cause{Kind: CauseHand}, now)
	}
	l.base = l.shape.starts(nil)
	clear(l.written)
	clear(l.brought)
	for _, d := range l.led {
		d.held, d.since = false, time.Time{}
		if !l.pilot.On {
			// As the model starts it, at once.
			m := l.base[d.at[0]][d.at[1]-1]
			d.m, d.jump = motion{from: m.to, to: m.to, start: now}, true
		}
	}
	l.commit(now)
	l.stir()
}

// setSpeed has the counters count that many times faster from now on.
func (l *live) setSpeed(speed float64, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st := l.state.Load()
	l.state.Store(st.next(now, st.motions, speed))
}

// kept is what a person set, by key: what differs from the model's start, and what
// they hold of what goes by itself.
func (l *live) kept() map[string]float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.differs(l.base)
	for _, d := range l.led {
		// What goes by itself is set by a person only while they hold it.
		if key := l.shape.m.controls[d.at[0]].key(d.at[1]); d.held {
			out[key] = l.base[d.at[0]][d.at[1]-1].to
		} else if l.goes(d) {
			delete(out, key)
		}
	}
	return out
}

// now is what the device is set to, by key: by a person or by a breakdown.
func (l *live) now() map[string]float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.differs(l.effective())
}

func (l *live) differs(from [][]motion) map[string]float64 {
	out := map[string]float64{}
	for i, rows := range from {
		c := &l.shape.m.controls[i]
		for row, m := range rows {
			if m.to != l.shape.start(i, row+1) {
				out[c.key(row+1)] = m.to
			}
		}
	}
	return out
}

// bringing says whether a condition may bring a breakdown.
func (l *live) bringing() {
	l.brings = slices.ContainsFunc(l.breakdowns, func(b breakdown) bool { return b.when != nil })
}

// running are the breakdowns under way, less those between two times.
func (l *live) running() []RunningBreakdown {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []RunningBreakdown
	for _, r := range l.runs {
		if !r.resting {
			out = append(out, RunningBreakdown{Name: r.b.name, Spot: l.about(r)})
		}
	}
	return out
}

// adopt takes the breakdowns of m, the model as it was written again, and
// reports false when anything else of it changed, which takes a restart.
func (l *live) adopt(m *liveModel) bool {
	is := l.shape.m
	if m == nil || !reflect.DeepEqual(is.params, m.params) || !reflect.DeepEqual(is.controls, m.controls) ||
		!reflect.DeepEqual(is.computed, m.computed) || !reflect.DeepEqual(is.box, m.box) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.breakdowns = m.breakdowns
	l.bringing()
	clear(l.brought)
	return true
}

// DevicePage is what a device can be adjusted by, and where it is.
type DevicePage struct {
	Controls   []PageControl
	Computed   []PageComputed
	Breakdowns []PageBreakdown
	Runs       []PageRun
	Parts      []Part
	Changes    []Change
	// Changed says that something is not as the model starts it.
	Changed bool
	// Pilot is how it lives by itself, Clock its own time, and Links what brings what.
	Pilot Pilot
	Clock time.Time
	Links []PageLink
}

// PageLink is something that comes from something else: To follows From, or breaks
// down because of it, when Breaks, within some time.
type PageLink struct {
	From   []string
	To     string
	Breaks bool
	Within time.Duration
	// Slowly says that it goes on for as long as what it comes from is so, with no end to give.
	Slowly bool
	// Now says that it is happening: what it comes from is out of its limits.
	Now bool
}

// PageControl is one control, or one row of one. The names are the file's, to
// be translated, and say where the row goes (NameAt), which is 0 where there is one of it.
type PageControl struct {
	Key, Name, Group string
	Spot
	// Each is the parameter there is one of it for each of, empty for one alone,
	// Rows how many of those the device has, and Most how many one may have.
	Each   string
	Rows   int
	Most   int
	Level  *Level
	States []State
	// Value is where it is, To where it is going, and Start where the model
	// starts it.
	Value, To, Start float64
	// Held is the breakdown that sets it, empty for none.
	Held string
	// Goes is how it goes by itself: GoesAfter what it follows, After, or GoesAlone, by a
	// shape or by turns, while the autopilot is on; empty for one that stays where it is
	// put. ByHand is one a person holds there meanwhile.
	Goes   string
	After  []string
	ByHand bool
	// Leads is one that something else follows, or breaks down because of.
	Leads bool
	// Shape is the one it takes, Own when a person gave it that, and nil for what the
	// model has follow or go by turns.
	Shape *Auto
	Own   bool
	// Noise is how far it trembles, by the shape it takes or by its model.
	Noise float64
	// Trace is where it was over the last hundred minutes, oldest first.
	Trace []float64
}

// How a control goes by itself.
const (
	GoesAfter = "after"
	GoesAlone = "alone"
)

// PageComputed is a computed value that has a name.
type PageComputed struct {
	Name, Group, Unit string
	Spot
	// Each and Rows are as those of a PageControl.
	Each  string
	Rows  int
	Value float64
	// State is the one it is in, nil for a plain number.
	State *State
}

// PageBreakdown is a breakdown that can be started, about one of Rows when it is
// about one.
type PageBreakdown struct {
	ID, Name, Note string
	Rows           int
	// Group is how many of those there are for each of what they go by, 0 when
	// they go by nothing.
	Group int
	// Each is the parameter it is about one of, as a PageControl's.
	Each string
	// Called is the name of what it is about, whose numbers are the device's.
	Called string
}

// Spot is which of what it is about its row is.
func (b PageBreakdown) Spot(row int) Spot {
	at := spotIn(row, b.Group)
	at.Number = NumberAt(b.Called, at)
	return at
}

// PageRun is a breakdown under way.
type PageRun struct {
	ID, Name string
	Spot
	Started time.Time
	// Moves are the levels it is moving.
	Moves []PageMove
	// Next is when its next step comes, or its end when Ends; zero for neither. Resting
	// is one that is over and begins again then, and Brought one that lasts for as long
	// as what brought it.
	Next                   time.Time
	Ends, Resting, Brought bool
}

// PageMove is a level on its way.
type PageMove struct {
	Name string
	Spot
	To       float64
	Unit     string
	From, By time.Time
}

func (l *live) page(now time.Time) DevicePage {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.shape.m
	if l.done != nil {
		if now.Sub(l.seen) > pilotTick {
			l.stir() // it is looked at closer from now on
		}
		l.seen = now
	}
	st := l.state.Load()
	v := st.view(now)
	p := DevicePage{Parts: m.parts, Changes: slices.Clone(l.log), Changed: len(l.runs) > 0, Pilot: l.pilot.clone(), Links: l.linksOf(v)}
	if !l.asleep {
		p.Clock = st.ownAt(now)
	}
	leads := l.leading()
	for i := range m.controls {
		c := &m.controls[i]
		for row := 1; row <= l.shape.rows(c.each); row++ {
			pc := PageControl{Key: c.key(row), Name: c.name, Group: c.group, Leads: leads[i], Noise: c.swing, Spot: l.shape.called(c.each, row), Level: c.level, States: c.states,
				Value: st.motions[i][row-1].at(now), To: st.motions[i][row-1].to, Start: l.shape.start(i, row)}
			if c.each >= 0 {
				pc.Each, pc.Rows, pc.Most = m.params[c.each].Name, l.shape.rows(c.each), m.rows[c.each].most
			}
			at := [2]int{i, row}
			if r := l.holder(at); r != nil {
				pc.Held = r.b.name
			}
			if k, ok := slices.BinarySearchFunc(l.led, at, func(d *led, at [2]int) int { return slices.Compare(d.at[:], at[:]) }); ok {
				l.led[k].say(&pc, l)
			}
			if t := l.traces[at]; t != nil {
				pc.Trace = t.over(p.Clock, pc.Value)
			}
			p.Changed = p.Changed || pc.ByHand || pc.Goes == "" && pc.To != pc.Start
			p.Controls = append(p.Controls, pc)
		}
	}
	for i := range m.computed {
		c := &m.computed[i]
		if c.name == "" {
			continue
		}
		for row := 1; row <= l.shape.rows(c.each); row++ {
			pc := PageComputed{Name: c.name, Group: c.group, Unit: c.unit, Spot: l.shape.called(c.each, row), Value: v.computed(i, row)}
			if k := slices.IndexFunc(c.states, func(s State) bool { return float64(s.Value) == pc.Value }); k >= 0 {
				pc.State = &c.states[k]
			}
			if c.each >= 0 {
				pc.Each, pc.Rows = m.params[c.each].Name, l.shape.rows(c.each)
			}
			p.Computed = append(p.Computed, pc)
		}
	}
	for _, b := range l.breakdowns {
		pb := PageBreakdown{ID: b.id, Name: b.name, Note: b.note}
		if b.choose >= 0 {
			pb.Rows, pb.Group, pb.Each, pb.Called = l.shape.rows(b.choose), l.shape.group[b.choose], m.params[b.choose].Name, m.called[b.choose]
			if pb.Rows == 0 {
				continue
			}
		}
		p.Breakdowns = append(p.Breakdowns, pb)
	}
	for _, r := range l.runs {
		pr := PageRun{ID: r.b.id, Name: r.b.name, Spot: l.about(r), Started: r.started}
		if r.resting {
			pr.Next, pr.Resting = r.started, true
		} else if r.next < len(r.b.steps) {
			pr.Next = r.started.Add(r.b.steps[r.next].after)
		} else if r.last > 0 {
			pr.Next, pr.Ends = r.started.Add(r.last), true
		} else {
			pr.Brought = r.brought
		}
		for _, at := range slices.SortedFunc(maps.Keys(r.holds), func(a, b [2]int) int { return slices.Compare(a[:], b[:]) }) {
			h := r.holds[at]
			if c := &m.controls[at[0]]; h.m.over > 0 && h.m.end().After(now) && l.holder(at) == r {
				pr.Moves = append(pr.Moves, PageMove{Name: c.name, Spot: l.shape.called(c.each, at[1]), To: h.m.to, Unit: c.level.Unit, From: st.ownAt(h.m.start), By: st.ownAt(h.m.end())})
			}
		}
		p.Runs = append(p.Runs, pr)
	}
	return p
}
