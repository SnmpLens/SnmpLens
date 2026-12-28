package simulator

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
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
type liveShape struct {
	m      *liveModel
	counts []int
	seed   uint64
	rates  []*rateReading
	// rest is the device as its model starts it, which is what a value is read
	// from where no agent runs.
	rest *liveState
}

func (m *liveModel) shape(id Identity) *liveShape {
	s := &liveShape{m: m, seed: id.Seed, counts: make([]int, len(m.params))}
	for i, p := range m.params {
		s.counts[i] = id.count(p.Name, p.Default)
	}
	return s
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
			v := c.start(row + 1)
			if k, ok := kept[c.key(row+1)]; ok && c.takes(k) == nil {
				v = k
			}
			out[i][row] = motion{from: v, to: v}
		}
	}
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
	// counted is how many seconds the counters had counted at at, and speed how
	// many more they count in one.
	counted, speed float64
	motions        [][]motion
	// moving is when the last level on its way arrives; at or before, none is.
	moving time.Time
	tracks []track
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
	// A level at its lowest stays there: no traffic is no traffic.
	if v.steady || c.swing == 0 || x <= c.level.Min {
		return x
	}
	s := Swing{Period: c.period, Seed: v.st.of.seed + 1<<24 + uint64(i)<<12 + uint64(row)}
	x += c.swing * s.wave(v.now.Sub(v.st.started).Seconds())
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
	n := &liveState{of: st.of, started: st.started, at: now, counted: st.countedAt(now), speed: speed, motions: motions}
	for _, rows := range motions {
		for _, m := range rows {
			if m.over > 0 && m.end().After(now) && m.end().After(n.moving) {
				n.moving = m.end()
			}
		}
	}
	n.tracks = make([]track, len(st.of.rates))
	for i, r := range st.of.rates {
		base := 0.0
		if i < len(st.tracks) {
			base = st.tracks[i].at(n.counted, r.swing)
		}
		n.tracks[i] = n.track(r, base)
	}
	return n
}

// track is what a counter whose rate is a formula counts from a state on: a
// rate over each of a few stretches of time, so that it is the sum of them and
// never goes back.
type track struct {
	from, sum, rate []float64
}

// trackSteps is how many stretches the time a level takes to arrive is cut in.
const trackSteps = 16

func (st *liveState) track(r *rateReading, base float64) track {
	var t track
	rate := func(at time.Time) float64 { return min(max(r.f.at(st.steady(at), r.row), 0), maxCustomRate) }
	add := func(at time.Time, perSecond float64) {
		from := st.countedAt(at)
		if k := len(t.from) - 1; k >= 0 {
			base = t.sum[k] + t.rate[k]*r.swing.swung(t.from[k], from)
		}
		t.from, t.sum, t.rate = append(t.from, from), append(t.sum, base), append(t.rate, perSecond)
	}
	follows := false
	for i := range r.f.controls {
		for _, m := range st.motions[i] {
			follows = follows || m.over > 0 && m.end().After(st.at)
		}
	}
	if follows {
		slice := st.moving.Sub(st.at) / trackSteps
		for k := range trackSteps {
			at := st.at.Add(time.Duration(k) * slice)
			add(at, rate(at.Add(slice/2)))
		}
		add(st.moving, rate(st.moving))
		return t
	}
	add(st.at, rate(st.at))
	return t
}

// at is what was counted once the counters had run for counted seconds.
func (t track) at(counted float64, s Swing) float64 {
	k := len(t.from) - 1
	for k > 0 && t.from[k] > counted {
		k--
	}
	return t.sum[k] + t.rate[k]*s.swung(t.from[k], max(counted, t.from[k]))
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
	// Name is the notification's, or the breakdown's, and Row what it was about.
	Name string
	Row  int
	// Sent are where a notification went, none when the device has nowhere to
	// send one.
	Sent []string
	// level is a value that follows a level, and last when it was last moved in
	// the same gesture.
	level bool
	last  time.Time
}

// The kinds of a Change.
const (
	ChangeValue        = "value"
	ChangeNotification = "notification"
	ChangeBreakdown    = "breakdown"
	ChangeMended       = "mended"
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
	b       *breakdown
	row     int
	started time.Time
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
	send func(name string, row int) []string

	mu         sync.Mutex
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

	wake, quit, done chan struct{}
}

func newLive(shape *liveShape, objs []Object, kept map[string]float64) *live {
	l := &live{shape: shape, breakdowns: shape.m.breakdowns, base: shape.starts(kept),
		send: func(string, int) []string { return nil }, wake: make(chan struct{}, 1), quit: make(chan struct{})}
	l.state.Store(shape.first(l.effective(), time.Time{}))
	follows := func(f *formula) bool {
		any := false
		for i := range f.controls {
			any = any || shape.m.controls[i].level != nil
			l.restless = l.restless || shape.m.controls[i].swing > 0
		}
		return any
	}
	for _, o := range objs {
		r, ok := o.Value.(*formulaReading)
		switch {
		case !ok || o.NotifyOnly:
		case r.f.measures:
			l.measured = append(l.measured, r)
		default:
			l.watch = append(l.watch, watcher{r: r, f: r.f, row: r.row, follows: follows(r.f)})
		}
	}
	for i := range shape.m.controls {
		if c := &shape.m.controls[i]; len(c.notify) > 0 {
			for row := 1; row <= shape.rows(c.each); row++ {
				l.watch = append(l.watch, watcher{index: i, row: row, notify: c.notify})
			}
		}
	}
	for i := range shape.m.computed {
		if c := &shape.m.computed[i]; len(c.notify) > 0 {
			for row := 1; row <= shape.rows(c.each); row++ {
				l.watch = append(l.watch, watcher{f: c.formula, row: row, notify: c.notify, follows: follows(c.formula)})
			}
		}
	}
	return l
}

// first is the state of a device that started then.
func (s *liveShape) first(motions [][]motion, started time.Time) *liveState {
	st := &liveState{of: s, started: started, at: started, speed: 1}
	return st.next(started, motions, 1)
}

// begin has the settings follow a device that starts now.
func (l *live) begin(now time.Time, speed float64) {
	l.mu.Lock()
	st := l.shape.first(l.effective(), now)
	st.speed = speed
	l.state.Store(st)
	v := st.view(now)
	for i := range l.watch {
		l.watch[i].seen = l.watch[i].read(v)
	}
	l.done = make(chan struct{})
	l.mu.Unlock()
	go l.follow()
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
	for _, r := range l.runs {
		if r.resting {
			sooner(r.started)
			continue
		}
		if r.next < len(r.b.steps) {
			sooner(r.started.Add(r.b.steps[r.next].after))
		}
		if r.b.last > 0 {
			sooner(r.started.Add(r.b.last))
		}
	}
	if l.restless {
		sooner(now.Add(liveTick))
	} else if moving := l.state.Load().moving; moving.After(now) {
		sooner(now.Add(liveTick))
		sooner(moving)
	}
	return next, !next.IsZero()
}

// advance does what is due by now.
func (l *live) advance(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var ended []*run
	for _, r := range l.runs {
		if r.resting {
			if r.started.After(now) {
				continue
			}
			r.resting = false
			l.say(Change{At: now, Kind: ChangeBreakdown, Name: r.b.name, Row: r.shown()})
		}
		for r.next < len(r.b.steps) && !r.started.Add(r.b.steps[r.next].after).After(now) {
			l.step(r, now)
		}
		if r.b.last > 0 && !r.started.Add(r.b.last).After(now) {
			ended = append(ended, r)
		}
	}
	for _, r := range ended {
		l.mend(r, now)
		if r.b.every > 0 {
			// Missed while the computer slept, a time is not made up for.
			for !r.started.After(now) {
				r.started = r.started.Add(r.b.every)
			}
			r.next, r.resting, r.holds = 0, true, map[[2]int]hold{}
			l.runs = append(l.runs, r)
		}
	}
	if len(ended) > 0 {
		l.commit(now)
		return
	}
	l.notice(now, false)
}

// step does the next step of r.
func (l *live) step(r *run, now time.Time) {
	s := &r.b.steps[r.next]
	r.next++
	v := l.state.Load().steady(now)
	for _, set := range s.sets {
		from, to := set.row, set.row
		switch set.row {
		case rowChosen:
			from, to = r.row, r.row
		case rowAll:
			from, to = 1, l.shape.rows(l.shape.m.controls[set.control].each)
		}
		for row := from; row <= min(to, l.shape.rows(l.shape.m.controls[set.control].each)); row++ {
			m := motion{to: set.to, start: now}
			if l.shape.m.controls[set.control].level != nil {
				m.from, m.over = v.control(set.control, row), s.over
			}
			l.seq++
			r.holds[[2]int{set.control, row}] = hold{m: m, seq: l.seq}
		}
	}
	// The next step starts from this one, and what is sent carries it.
	l.commit(now)
	if s.notify != "" {
		l.sent(s.notify, r.row, now)
	}
}

// mend takes r away, giving back what it was set over.
func (l *live) mend(r *run, now time.Time) {
	v := l.state.Load().steady(now)
	l.runs = slices.DeleteFunc(l.runs, func(o *run) bool { return o == r })
	for at := range r.holds {
		if l.holder(at) != nil || l.shape.m.controls[at[0]].level == nil || r.b.endOver == 0 {
			continue
		}
		base := &l.base[at[0]][at[1]-1]
		*base = motion{from: v.control(at[0], at[1]), to: base.to, start: now, over: r.b.endOver}
	}
	if r.resting {
		return
	}
	l.say(Change{At: now, Kind: ChangeMended, Name: r.b.name, Row: r.shown()})
	if r.b.endNotify != "" {
		l.commit(now)
		l.sent(r.b.endNotify, r.row, now)
	}
}

// shown is the row a breakdown is about, 0 for one that is about the device.
func (r *run) shown() int {
	if r.b.choose < 0 {
		return 0
	}
	return r.row
}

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

// effective is where every control is going: where a breakdown puts it, or a
// person.
func (l *live) effective() [][]motion {
	out := make([][]motion, len(l.base))
	for i, rows := range l.base {
		out[i] = slices.Clone(rows)
	}
	seqs := map[[2]int]int{}
	for _, r := range l.runs {
		for at, h := range r.holds {
			if h.seq > seqs[at] {
				seqs[at] = h.seq
				out[at[0]][at[1]-1] = h.m
			}
		}
	}
	return out
}

// commit has the device answer by its settings as they are now.
func (l *live) commit(now time.Time) {
	prev := l.state.Load()
	next := prev.next(now, l.effective(), prev.speed)
	l.state.Store(next)
	was, is := prev.steady(now), next.steady(cmp.Or(next.moving, now))
	lines := 0
	for _, r := range l.measured {
		if !r.f.touched(prev, next) {
			continue
		}
		a, b := r.text(was), r.text(is)
		if a == b || lines == maxChangesAtOnce {
			continue
		}
		lines++
		l.say(Change{At: now, Kind: ChangeValue, OID: r.oid, Object: r.name, From: a, To: b, Over: r.f.takes(prev, next, now), level: true})
	}
	l.notice(now, true)
}

// touched reports whether a control f depends on is not going where it was.
func (f *formula) touched(prev, next *liveState) bool {
	for i := range f.controls {
		if !slices.Equal(prev.motions[i], next.motions[i]) {
			return true
		}
	}
	return false
}

// takes is how long what f says will be on its way, for what was set just now: a
// level a breakdown is moving meanwhile has nothing to do with it.
func (f *formula) takes(prev, next *liveState, now time.Time) (over time.Duration) {
	for i := range f.controls {
		for k, m := range next.motions[i] {
			if m != prev.motions[i][k] {
				over = max(over, m.end().Sub(now))
			}
		}
	}
	return over
}

// notice says what is in another state than it was last seen in, and sends what
// that notifies: all, or only what changes by itself.
func (l *live) notice(now time.Time, all bool) {
	st := l.state.Load()
	v := st.view(now)
	type note struct {
		name string
		row  int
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
				l.say(Change{At: now, Kind: ChangeValue, OID: w.r.oid, Object: w.r.name, From: a, To: b})
			}
		}
		if name := w.notify[int(math.Round(x))]; name != "" {
			notes = append(notes, note{name, w.row})
		}
	}
	for _, n := range notes {
		l.sent(n.name, n.row, now)
	}
}

func (l *live) sent(name string, row int, now time.Time) {
	l.say(Change{At: now, Kind: ChangeNotification, Name: name, Row: row, Sent: l.send(name, row)})
}

func (l *live) say(c Change) {
	// A slider drawn along is one change, from where it was to where it is.
	if c.level && c.Over == 0 {
		c.last = c.At
		for i := len(l.log) - 1; i >= 0; i-- {
			o := &l.log[i]
			if !o.level || o.OID != c.OID {
				continue
			}
			if o.Over > 0 || c.At.Sub(o.last) > sameGesture {
				break
			}
			if o.To, o.last = c.To, c.At; o.From == o.To {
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
	l.base[i][row-1] = motion{from: v, to: v, start: now}
	at := [2]int{i, row}
	for _, r := range slices.Clone(l.runs) {
		if _, ok := r.holds[at]; !ok {
			continue
		}
		delete(r.holds, at)
		if len(r.holds) == 0 && r.next == len(r.b.steps) {
			// Nothing of it is left: it was put right by hand.
			l.mend(r, now)
		}
	}
	l.commit(now)
	l.stir()
	return nil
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
	return l.startLocked(&b, row, now)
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
			l.mend(r, now)
		}
	}
	return l.startLocked(&b, row, now)
}

// tried is the id of a breakdown that is tried.
const tried = "tried-now"

func (l *live) startLocked(b *breakdown, row int, now time.Time) error {
	switch {
	case b.choose < 0:
		row = 1
	case row < 1 || row > l.shape.rows(b.choose):
		return fmt.Errorf("the device has %d of these, and not a number %d", l.shape.rows(b.choose), row)
	}
	if slices.ContainsFunc(l.runs, func(r *run) bool { return r.b.id == b.id && r.row == row }) {
		return nil // under way
	}
	r := &run{b: b, row: row, started: now, holds: map[[2]int]hold{}}
	l.runs = append(l.runs, r)
	l.say(Change{At: now, Kind: ChangeBreakdown, Name: b.name, Row: r.shown()})
	for r.next < len(b.steps) && b.steps[r.next].after == 0 {
		l.step(r, now)
	}
	l.stir()
	return nil
}

// stop ends a breakdown under way.
func (l *live) stop(id string, row int, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range slices.Clone(l.runs) {
		if r.b.id == id && (r.row == row || r.b.choose < 0) {
			l.mend(r, now)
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
	l.base = l.shape.starts(nil)
	for _, r := range slices.Clone(l.runs) {
		l.mend(r, now)
	}
	l.base = l.shape.starts(nil)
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

// kept is what a person set, by key: what differs from the model's start.
func (l *live) kept() map[string]float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string]float64{}
	for i, rows := range l.base {
		c := &l.shape.m.controls[i]
		for row, m := range rows {
			if m.to != c.start(row+1) {
				out[c.key(row+1)] = m.to
			}
		}
	}
	return out
}

// running are the breakdowns under way, less those between two times.
func (l *live) running() []RunningBreakdown {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []RunningBreakdown
	for _, r := range l.runs {
		if !r.resting {
			out = append(out, RunningBreakdown{Name: r.b.name, Row: r.shown()})
		}
	}
	return out
}

// adopt takes the breakdowns of m, the model as it was written again, and
// reports false when anything else of it changed, which takes a restart.
func (l *live) adopt(m *liveModel) bool {
	is := l.shape.m
	if m == nil || !reflect.DeepEqual(is.params, m.params) || !reflect.DeepEqual(is.controls, m.controls) ||
		!reflect.DeepEqual(is.computed, m.computed) {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.breakdowns = m.breakdowns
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
}

// PageControl is one control, or one row of one. The names are the file's, to
// be translated, and hold {#} for Row, which is 0 where there is one of it.
type PageControl struct {
	Key, Name, Group string
	Row              int
	// Each is the parameter there is one of it for each of, empty for one alone,
	// and Most how many of those a device may have.
	Each   string
	Most   int
	Level  *Level
	States []State
	// Value is where it is, To where it is going, and Start where the model
	// starts it.
	Value, To, Start float64
	// Held is the breakdown that sets it, empty for none.
	Held string
}

// PageComputed is a computed value that has a name.
type PageComputed struct {
	Name, Group, Unit string
	Row               int
	Value             float64
	// State is the one it is in, nil for a plain number.
	State *State
}

// PageBreakdown is a breakdown that can be started, about one of Rows when it is
// about one.
type PageBreakdown struct {
	ID, Name, Note string
	Rows           int
	// About is what it is about one of: the parameter, by what the file calls it.
	About string
}

// PageRun is a breakdown under way.
type PageRun struct {
	ID, Name string
	Row      int
	Started  time.Time
	// Moves are the levels it is moving.
	Moves []PageMove
	// Next is when its next step comes, or its end; zero for neither. Resting is
	// one that is over and begins again then.
	Next    time.Time
	Resting bool
}

// PageMove is a level on its way.
type PageMove struct {
	Name     string
	Row      int
	To       float64
	Unit     string
	From, By time.Time
}

func (l *live) page(now time.Time) DevicePage {
	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.shape.m
	st := l.state.Load()
	v := st.view(now)
	p := DevicePage{Parts: m.parts, Changes: slices.Clone(l.log), Changed: len(l.runs) > 0}
	shown := func(each, row int) int {
		if each < 0 {
			return 0
		}
		return row
	}
	for i := range m.controls {
		c := &m.controls[i]
		for row := 1; row <= l.shape.rows(c.each); row++ {
			pc := PageControl{Key: c.key(row), Name: c.name, Group: c.group, Row: shown(c.each, row), Level: c.level, States: c.states,
				Value: st.motions[i][row-1].at(now), To: st.motions[i][row-1].to, Start: c.start(row)}
			if c.each >= 0 {
				pc.Each, pc.Most = m.params[c.each].Name, m.params[c.each].Max
			}
			if r := l.holder([2]int{i, row}); r != nil {
				pc.Held = r.b.name
			}
			p.Changed = p.Changed || pc.To != pc.Start
			p.Controls = append(p.Controls, pc)
		}
	}
	for i := range m.computed {
		c := &m.computed[i]
		if c.name == "" {
			continue
		}
		for row := 1; row <= l.shape.rows(c.each); row++ {
			pc := PageComputed{Name: c.name, Group: c.group, Unit: c.unit, Row: shown(c.each, row), Value: v.computed(i, row)}
			if k := slices.IndexFunc(c.states, func(s State) bool { return float64(s.Value) == pc.Value }); k >= 0 {
				pc.State = &c.states[k]
			}
			p.Computed = append(p.Computed, pc)
		}
	}
	for _, b := range l.breakdowns {
		pb := PageBreakdown{ID: b.id, Name: b.name, Note: b.note}
		if b.choose >= 0 {
			pb.Rows, pb.About = l.shape.rows(b.choose), m.params[b.choose].Label
			if pb.Rows == 0 {
				continue
			}
		}
		p.Breakdowns = append(p.Breakdowns, pb)
	}
	for _, r := range l.runs {
		pr := PageRun{ID: r.b.id, Name: r.b.name, Row: r.shown(), Started: r.started}
		if r.resting {
			pr.Next, pr.Resting = r.started, true
		} else if r.next < len(r.b.steps) {
			pr.Next = r.started.Add(r.b.steps[r.next].after)
		} else if r.b.last > 0 {
			pr.Next = r.started.Add(r.b.last)
		}
		for _, at := range slices.SortedFunc(maps.Keys(r.holds), func(a, b [2]int) int { return slices.Compare(a[:], b[:]) }) {
			h := r.holds[at]
			if c := &m.controls[at[0]]; h.m.over > 0 && h.m.end().After(now) && l.holder(at) == r {
				pr.Moves = append(pr.Moves, PageMove{Name: c.name, Row: shown(c.each, at[1]), To: h.m.to, Unit: c.level.Unit, From: h.m.start, By: h.m.end()})
			}
		}
		p.Runs = append(p.Runs, pr)
	}
	return p
}
