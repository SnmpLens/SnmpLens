package simulator

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// What goes by itself in a device: a value that follows others, always, and the
// ones the autopilot has live while it is on.
//
// It is worked out a stretch at a time, a little ahead, and laid down as motions:
// what a request reads is still a function of the settings and the time, and a
// counter still adds up what its rate was. A device where nothing moves works
// nothing out.

// Pilot is how a device has its values live by themselves.
type Pilot struct {
	On bool `json:"on,omitempty"`
	// Rhythm is RhythmOffice, RhythmAlways or RhythmQuiet.
	Rhythm string `json:"rhythm,omitempty"`
	// Speed is how many times faster its values live, 0 for 1: its uptime and its
	// counters go on at theirs.
	Speed int `json:"speed,omitempty"`
	// Every is about how often it breaks down by itself, "24h", empty for never.
	Every string `json:"every,omitempty"`
	// Shapes are the ones a person gave some of its values, by key, or by control
	// for all of its rows.
	Shapes map[string]Auto `json:"shapes,omitempty"`
}

// PilotSpeeds are the speeds a device may live at.
var PilotSpeeds = []int{1, 60, 600}

func (p Pilot) speed() float64 { return float64(max(p.Speed, 1)) }

func (p Pilot) every() time.Duration {
	d, err := readSpan(p.Every)
	if p.Every == "" || err != nil {
		return 0
	}
	return max(d, time.Minute)
}

// Check says what of it cannot be.
func (p Pilot) Check() error {
	if p.Rhythm != RhythmOffice && p.Rhythm != RhythmAlways && p.Rhythm != RhythmQuiet {
		return fmt.Errorf("%q is no rhythm", p.Rhythm)
	}
	if p.Speed != 0 && !slices.Contains(PilotSpeeds, p.Speed) {
		return fmt.Errorf("a device lives at 1, 60 or 600 times its speed, not %d", p.Speed)
	}
	if p.Every != "" {
		if _, err := readSpan(p.Every); err != nil {
			return err
		}
	}
	if len(p.Shapes) > maxControlRows {
		return errors.New("a device has fewer values than it is given shapes")
	}
	return nil
}

// clone shares nothing with p that is changed.
func (p Pilot) clone() Pilot {
	if p.Shapes != nil {
		shapes := make(map[string]Auto, len(p.Shapes))
		for k, a := range p.Shapes {
			shapes[k] = a
		}
		p.Shapes = shapes
	}
	return p
}

type customFollows struct {
	Value string        `json:"value"`
	Rate  string        `json:"rate"`
	Per   string        `json:"per"`
	Rise  string        `json:"rise"`
	Fall  string        `json:"fall"`
	Boot  textOrNumber  `json:"boot"`
	Steps []customStage `json:"steps"`
}

type customStage struct {
	State string `json:"state"`
	For   string `json:"for"`
	Until string `json:"until"`
	Then  string `json:"then"`
}

type customStages struct {
	Steps []customStage `json:"steps"`
}

// textOrNumber is a formula, which may be only a number.
type textOrNumber string

func (t *textOrNumber) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) != nil {
		var x float64
		if err := json.Unmarshal(b, &x); err != nil {
			return errors.New("a formula, or a number")
		}
		s = string(bytes.TrimSpace(b))
	}
	*t = textOrNumber(s)
	return nil
}

// law is what something follows.
type law struct {
	// value is where a level goes, reached to a fiftieth after rise or fall
	// seconds, or rate how much of it goes by in so many seconds.
	value, rate     *formula
	rise, fall, per float64
	// boot is where a level starts from while the autopilot is on, and begin the
	// step something that goes by steps does.
	boot   *formula
	begin  int
	stages []stage
}

// stage is a state something stays in for a time, drawn between two, or until a
// formula is no longer 0.
type stage struct {
	state       float64
	least, most time.Duration
	until       *formula
	then        int
}

const maxStages = 16

// compileLaws reads what the controls follow and how they go by themselves, which
// may name anything of the file.
func (m *liveModel) compileLaws(in []customControl) error {
	for i, c := range in {
		if c.Follows == nil && len(c.Auto) == 0 {
			continue
		}
		out := &m.controls[i]
		at := fmt.Sprintf("controls[%d] (%s)", i, c.ID)
		if c.Follows != nil {
			f, err := m.compileFollows(out, *c.Follows)
			if err != nil {
				return fmt.Errorf("%s: \"follows\": %w", at, err)
			}
			out.follows = f
		}
		if len(c.Auto) == 0 {
			continue
		}
		if out.level == nil {
			var s customStages
			dec := json.NewDecoder(bytes.NewReader(c.Auto))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&s); err != nil {
				return fmt.Errorf("%s: \"auto\": something that has states goes by \"steps\"", at)
			}
			f := &law{}
			if err := m.compileStages(f, out, s.Steps); err != nil {
				return fmt.Errorf("%s: \"auto\": %w", at, err)
			}
			out.turns = f
			continue
		}
		var a Auto
		if err := json.Unmarshal(c.Auto, &a); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		if err := a.check(out.level); err != nil {
			return fmt.Errorf("%s: \"auto\": %w", at, err)
		}
		if a.Shape == ShapeFollow {
			return fmt.Errorf("%s: what always follows another is under \"follows\", and not \"auto\"", at)
		}
		out.auto = &a
	}
	return nil
}

func (m *liveModel) compileFollows(c *control, in customFollows) (*law, error) {
	f := &law{}
	if c.level == nil {
		if in.Value != "" || in.Rate != "" || in.Rise != "" || in.Fall != "" || in.Per != "" {
			return nil, errors.New("something that has states goes by \"steps\"")
		}
		if err := m.compileStages(f, c, in.Steps); err != nil {
			return nil, err
		}
		if in.Boot != "" {
			f.begin = slices.IndexFunc(f.stages, func(s stage) bool { return c.stateName(s.state) == string(in.Boot) })
			if f.begin < 0 {
				return nil, fmt.Errorf("\"boot\" is the state of one of its steps, not %q", in.Boot)
			}
		}
		return f, nil
	}
	if len(in.Steps) > 0 {
		return nil, errors.New("\"steps\" are for something that has states")
	}
	if (in.Value == "") == (in.Rate == "") {
		return nil, errors.New("a level goes to a \"value\" or changes at a \"rate\"")
	}
	var err error
	own := formulaParser{each: c.each, of: c}
	if in.Value != "" {
		if in.Per != "" {
			return nil, errors.New("\"per\" is for a \"rate\"")
		}
		if f.value, err = m.readFormula(in.Value, own); err != nil {
			return nil, fmt.Errorf("\"value\": %w", err)
		}
		rise, err := readSpan(cmp.Or(in.Rise, "0s"))
		if err != nil {
			return nil, fmt.Errorf("\"rise\": %w", err)
		}
		fall, err := readSpan(cmp.Or(in.Fall, in.Rise, "0s"))
		if err != nil {
			return nil, fmt.Errorf("\"fall\": %w", err)
		}
		f.rise, f.fall = rise.Seconds(), fall.Seconds()
	} else {
		if in.Rise != "" || in.Fall != "" {
			return nil, errors.New("\"rise\" and \"fall\" are for a \"value\"")
		}
		if f.rate, err = m.readFormula(in.Rate, own); err != nil {
			return nil, fmt.Errorf("\"rate\": %w", err)
		}
		per, err := readSpan(cmp.Or(in.Per, "1h"))
		if err != nil || per < minSpan {
			return nil, fmt.Errorf("\"per\" is a length of time, as \"1h\", not %q", in.Per)
		}
		f.per = per.Seconds()
	}
	if in.Boot != "" {
		if f.boot, err = m.readFormula(string(in.Boot), own); err != nil {
			return nil, fmt.Errorf("\"boot\": %w", err)
		}
	}
	return f, nil
}

func (m *liveModel) compileStages(f *law, c *control, in []customStage) error {
	if len(in) < 2 || len(in) > maxStages {
		return fmt.Errorf("\"steps\" are 2 to %d states, one after another", maxStages)
	}
	number := func(name string) (float64, error) {
		k := slices.IndexFunc(c.states, func(s State) bool { return s.Name == name })
		if k < 0 {
			return 0, fmt.Errorf("%q is none of its states", name)
		}
		return float64(c.states[k].Value), nil
	}
	for i, s := range in {
		at := fmt.Sprintf("steps[%d]", i)
		out := stage{then: (i + 1) % len(in)}
		var err error
		if out.state, err = number(s.State); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		if s.For != "" {
			least, most, both := strings.Cut(s.For, "-")
			if out.least, err = readSpan(least); err == nil {
				if out.most = out.least; both {
					out.most, err = readSpan(most)
				}
			}
			if err != nil || out.least < minSpan || out.most < out.least {
				return fmt.Errorf("%s: \"for\" is how long it lasts, \"12m\", or between what, \"10m-40m\", not %q", at, s.For)
			}
		}
		if s.Until != "" {
			if out.until, err = m.parseFormula(s.Until, c.each); err != nil {
				return fmt.Errorf("%s: \"until\": %w", at, err)
			}
		}
		if s.Then != "" {
			if out.then = slices.IndexFunc(in, func(o customStage) bool { return o.State == s.Then }); out.then < 0 {
				return fmt.Errorf("%s: \"then\" is the state of one of the steps, not %q", at, s.Then)
			}
		}
		f.stages = append(f.stages, out)
	}
	return nil
}

// following is a row and where it goes.
type following struct {
	at    [2]int
	value *formula
}

// followers are the rows of the device its model has follow a value, but for those
// kept names.
func (s *liveShape) followers(kept map[string]float64) (out []following) {
	for i := range s.m.controls {
		c := &s.m.controls[i]
		if c.follows == nil || c.follows.value == nil {
			continue
		}
		for row := 1; row <= s.rows(c.each); row++ {
			if _, ok := kept[c.key(row)]; !ok {
				out = append(out, following{[2]int{i, row}, c.follows.value})
			}
		}
	}
	return out
}

// settled puts rows where they would be after a long time, the others being where
// motions say. What it changes is motions' own.
func (s *liveShape) settled(motions [][]motion, rows []following) {
	if len(rows) == 0 {
		return
	}
	v := (&liveState{of: s, motions: motions, pace: 1}).steady(time.Time{})
	for range 300 {
		far := false
		clear(v.memo)
		for _, f := range rows {
			at := f.at
			c := &s.m.controls[at[0]]
			m := &motions[at[0]][at[1]-1]
			// Part of the way each time: two that follow each other settle.
			step := 0.35 * (c.level.within(f.value.at(v, at[1])) - m.to)
			far = far || math.Abs(step) > 1e-7*(c.level.Max-c.level.Min)
			x := m.to + step
			*m = motion{from: x, to: x}
		}
		if !far {
			break
		}
	}
	// Written as a person would: 42.31, and not 42.30999.
	for _, f := range rows {
		at := f.at
		l := s.m.controls[at[0]].level
		grain := math.Pow(10, math.Floor(math.Log10(l.Max-l.Min))-5)
		x := l.within(math.Round(motions[at[0]][at[1]-1].to/grain) * grain)
		motions[at[0]][at[1]-1] = motion{from: x, to: x}
	}
}

func (l *Level) within(x float64) float64 { return min(max(x, l.Min), l.Max) }

// led is a row that goes by itself: by what it follows, or while the autopilot is
// on by its curve or its turns.
type led struct {
	at    [2]int
	law   *law
	curve *curve
	// always is one that does so whether the autopilot is on or not, and own one that
	// goes as a person said and not the model.
	always, own bool
	// held is one a person holds where they put it.
	held bool
	// stage is where it is of its steps, since when by the device's own time, and
	// how long it stays there, 0 for as long as it takes.
	stage int
	since time.Time
	lasts time.Duration
	why   *Cause
	// glide is how long it takes to be back on its curve, once it was let go of.
	glide float64
	m     motion
	// jump says that it is where m says, and not where it was.
	jump bool
}

// say says on the page how it goes.
func (d *led) say(pc *PageControl, l *live) {
	switch {
	case d.always:
		pc.Goes = GoesAfter
	case l.pilot.On:
		pc.Goes = GoesAlone
	default:
		return
	}
	if pc.Own, pc.ByHand = d.own, d.held; d.curve != nil {
		pc.Shape = &d.curve.a
	} else if d.own {
		if a, ok := l.pilot.shapeOf(&l.shape.m.controls[d.at[0]], d.at[1]); ok {
			pc.Shape = &a
		}
	}
	if d.law != nil {
		pc.After = l.shape.names(d.law.reads(), d.at[0])
	}
	if pc.ByHand || pc.Held != "" {
		return
	}
	pc.To = pc.Value
}

// reads are the formulas a law is made of.
func (f *law) reads() []*formula {
	out := []*formula{f.value, f.rate}
	for _, s := range f.stages {
		out = append(out, s.until)
	}
	return slices.DeleteFunc(out, func(f *formula) bool { return f == nil })
}

// names are what formulas are made of, as a person knows it, but for the control numbered
// self, which goes by where it was.
func (s *liveShape) names(of []*formula, self int) []string {
	var out []string
	for _, f := range of {
		for _, x := range f.said {
			n := ""
			if x.computed {
				n = s.m.computed[x.index].name
			} else if x.index != self {
				n = s.m.controls[x.index].name
			}
			if n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// leading are the controls something else goes by.
func (l *live) leading() map[int]bool {
	out := map[int]bool{}
	of := func(from int, fs ...*formula) {
		for _, f := range fs {
			for i := range f.controls {
				if i != from {
					out[i] = true
				}
			}
		}
	}
	for _, d := range l.led {
		if d.law != nil {
			of(d.at[0], d.law.reads()...)
		}
	}
	for i := range l.breakdowns {
		if b := &l.breakdowns[i]; b.when != nil {
			of(-1, b.when)
		}
	}
	return out
}

// linksOf are what brings what in the device, as it is in v.
func (l *live) linksOf(v *liveView) (out []PageLink) {
	m := l.shape.m
	bad := func(states []State, x float64) bool {
		return slices.ContainsFunc(states, func(s State) bool { return float64(s.Value) == x && s.Tone == ToneBad })
	}
	// off says that something they are made of, but for the control self, is out of its
	// limits or in a bad state.
	off := func(of []*formula, self int) bool {
		for _, f := range of {
			for _, x := range f.said {
				if x.computed {
					c := &m.computed[x.index]
					for row := 1; row <= l.shape.rows(c.each); row++ {
						if bad(c.states, v.computed(x.index, row)) {
							return true
						}
					}
					continue
				}
				c := &m.controls[x.index]
				for row := 1; row <= l.shape.rows(c.each) && x.index != self; row++ {
					at := v.control(x.index, row)
					if c.level != nil && (c.level.High != nil && at > *c.level.High || c.level.Low != nil && at < *c.level.Low) || bad(c.states, at) {
						return true
					}
				}
			}
		}
		return false
	}
	last := -1
	for _, d := range l.led {
		if d.at[0] == last || !d.always {
			continue
		}
		last = d.at[0]
		if of := d.law.reads(); len(of) > 0 {
			out = append(out, PageLink{From: l.shape.names(of, d.at[0]), To: m.controls[d.at[0]].name, Within: seconds(d.law.rise), Slowly: d.law.rate != nil, Now: off(of, d.at[0])})
		}
	}
	for i := range l.breakdowns {
		if b := &l.breakdowns[i]; b.when != nil && l.shape.rows(b.choose) > 0 {
			of := []*formula{b.when}
			on := false
			for row := 1; row <= l.shape.rows(b.choose); row++ {
				on = on || b.when.at(v, row) != 0
			}
			out = append(out, PageLink{From: l.shape.names(of, -1), To: b.name, Breaks: true, Within: b.lasting, Now: on})
		}
	}
	return out
}

// trace is where a level was, a point a minute at most, by the device's own time.
type trace struct {
	at []int32 // seconds since the first
	v  []float32
	t0 time.Time
}

const (
	traceSpan   = 100 * time.Minute
	tracePoints = 100
	// traceRows is how many rows of a control are traced: those of a switch's ports are
	// not looked at one by one.
	traceRows = 8
)

// trace keeps where the levels are.
func (l *live) trace(now time.Time) {
	st := l.state.Load()
	own := st.ownAt(now)
	for i := range l.shape.m.controls {
		c := &l.shape.m.controls[i]
		if c.level == nil || l.shape.rows(c.each) > traceRows {
			continue
		}
		for row, m := range st.motions[i] {
			at := [2]int{i, row + 1}
			t := l.traces[at]
			if t == nil {
				t = &trace{t0: own}
				l.traces[at] = t
			}
			t.keep(own, m.at(now))
		}
	}
}

func (t *trace) keep(own time.Time, v float64) {
	x, sec := float32(v), int32(min(own.Sub(t.t0).Seconds(), math.MaxInt32))
	n := len(t.at)
	if n > 0 {
		gone := sec - t.at[n-1]
		if gone < 60 || x == t.v[n-1] {
			return
		}
		if gone > 120 { // it stayed there until just now
			t.at, t.v = append(t.at, sec-60), append(t.v, t.v[n-1])
		}
	}
	t.at, t.v = append(t.at, sec), append(t.v, x)
	if over := len(t.at) - tracePoints - 20; over > 0 {
		t.at, t.v = slices.Delete(t.at, 0, over), slices.Delete(t.v, 0, over)
	}
}

// over is the trace over the last hundred minutes, up to now where it is at v; it
// begins where it was first known.
func (t *trace) over(own time.Time, v float64) []float64 {
	if len(t.at) == 0 {
		return nil
	}
	end := own.Sub(t.t0).Seconds()
	from := max(end-traceSpan.Seconds(), float64(t.at[0]))
	n := int(math.Ceil((end - from) / traceSpan.Seconds() * tracePoints))
	if n < 1 {
		return nil
	}
	out := make([]float64, 0, n+1)
	k := 0
	for i := range n {
		at := from + (end-from)*float64(i)/float64(n)
		for k+1 < len(t.at) && float64(t.at[k+1]) <= at {
			k++
		}
		x := float64(t.v[k])
		if k+1 < len(t.at) && float64(t.at[k]) < at {
			share := (at - float64(t.at[k])) / float64(t.at[k+1]-t.at[k])
			x += (float64(t.v[k+1]) - x) * share
		}
		out = append(out, x)
	}
	return append(out, v)
}

const (
	pilotTick = 5 * time.Second
	// maxStretches is how many a tick is cut in, for what follows and is quick.
	maxStretches = 48
	// letGo is how many seconds what was let go of takes to be back on its curve.
	letGo = 40
)

// leads are the rows of the device that go by themselves; those of was that still
// do keep where they are.
func (l *live) leads(was []*led) []*led {
	kept := make(map[[2]int]*led, len(was))
	for _, d := range was {
		kept[d.at] = d
	}
	var out []*led
	l.quick = 240
	for i := range l.shape.m.controls {
		c := &l.shape.m.controls[i]
		for row := 1; row <= l.shape.rows(c.each); row++ {
			d := &led{at: [2]int{i, row}, law: c.follows, always: c.follows != nil}
			seed := l.shape.seed + 1<<32 + uint64(i)<<12 + uint64(row)
			if a, ok := l.pilot.shapeOf(c, row); ok && c.level != nil && a.check(c.level) == nil {
				if a.Shape != ShapeFollow {
					d.law, d.always, d.own, d.curve = nil, false, true, newCurve(a, seed)
				} else if f := l.shape.follow(a, c); f != nil {
					d.law, d.always, d.own = f, true, true
				}
			}
			if d.law == nil && d.curve == nil {
				switch {
				case c.auto != nil:
					d.curve = newCurve(*c.auto, seed)
				case c.turns != nil:
					d.law = c.turns
				default:
					continue
				}
			}
			if d.m = l.base[i][row-1]; kept[d.at] != nil {
				k := kept[d.at]
				d.held, d.stage, d.since, d.lasts, d.m, d.glide = k.held, k.stage, k.since, k.lasts, k.m, k.glide
				if d.law != nil && d.stage >= len(d.law.stages) {
					d.stage = 0
				}
			}
			if d.law != nil && d.law.value != nil {
				for _, s := range []float64{d.law.rise, d.law.fall} {
					if s > 0 {
						l.quick = min(l.quick, s)
					}
				}
			}
			out = append(out, d)
		}
	}
	return out
}

// shapeOf is the shape a person gave a control's row.
func (p Pilot) shapeOf(c *control, row int) (Auto, bool) {
	a, ok := p.Shapes[c.key(row)]
	if !ok {
		a, ok = p.Shapes[c.id]
	}
	return a, ok
}

// follow is the law of ShapeFollow: where the followed one is between its least and
// its most, added to a base. It is nil when the device has no such value.
func (s *liveShape) follow(a Auto, c *control) *law {
	i, row, err := s.find(a.Of)
	if err != nil || s.m.controls[i].level == nil || &s.m.controls[i] == c {
		return nil
	}
	of := s.m.controls[i]
	ref := refNode{sym: symbol{kind: symControl, index: i, each: of.each}, at: row}
	share := signNode{'/', signNode{'-', ref, numberNode(of.level.Min)}, numberNode(of.level.Max - of.level.Min)}
	root := signNode{'+', numberNode(a.Set["base"]), signNode{'*', numberNode(a.Set["adds"]), share}}
	return &law{rise: a.Set["rise"], fall: a.Set["fall"],
		value: &formula{root: root, each: c.each, controls: map[int]bool{i: true}, measures: true}}
}

// goes says that d is where its law or its curve puts it, and not a person.
func (l *live) goes(d *led) bool { return !d.held && (d.always || l.pilot.On) }

// ledAt is the row at is, when it goes by itself; nil otherwise.
func (l *live) ledAt(at [2]int) *led {
	i, ok := slices.BinarySearchFunc(l.led, at, func(d *led, at [2]int) int { return slices.Compare(d.at[:], at[:]) })
	if !ok || !l.led[i].always && !l.pilot.On {
		return nil
	}
	return l.led[i]
}

// laid is where a person, what goes by itself and the breakdowns, one over the other,
// put every control; which rows a breakdown has; and until when one of them, or what a
// person set, is on its way.
func (l *live) laid() (out [][]motion, broken map[[2]int]bool, moves time.Time) {
	out = slices.Clone(l.base)
	mine := make([]bool, len(out))
	put := func(at [2]int, m motion) {
		if !mine[at[0]] {
			out[at[0]], mine[at[0]] = slices.Clone(out[at[0]]), true
		}
		out[at[0]][at[1]-1] = m
	}
	moving := func(m motion) {
		if m.over > 0 && m.end().After(moves) {
			moves = m.end()
		}
	}
	for _, rows := range l.base {
		for _, m := range rows {
			moving(m)
		}
	}
	for _, d := range l.led {
		if l.goes(d) {
			put(d.at, d.m)
		}
	}
	seqs := map[[2]int]int{}
	for _, r := range l.runs {
		for at, h := range r.holds {
			if h.seq > seqs[at] {
				if seqs[at] = h.seq; broken == nil {
					broken = map[[2]int]bool{}
				}
				broken[at] = true
				put(at, h.m)
				moving(h.m)
			}
		}
	}
	return out, broken, moves
}

// drive works out where what goes by itself is until the next look at it. l.mu is
// held.
func (l *live) drive(now time.Time) {
	if len(l.led) == 0 {
		return
	}
	prev := l.state.Load()
	motions, broken, moves := l.laid()
	st := *prev
	st.motions = motions
	var on []*led
	mine := map[int]bool{}
	from := now
	if !l.still && !l.until.IsZero() && l.until.Before(now) {
		from = l.until
	}
	for _, d := range l.led {
		if !l.goes(d) || broken[d.at] {
			continue
		}
		on = append(on, d)
		if !mine[d.at[0]] {
			mine[d.at[0]], motions[d.at[0]] = true, slices.Clone(motions[d.at[0]])
		}
		was := prev.motions[d.at[0]][d.at[1]-1]
		if d.jump {
			d.jump, was = false, d.m
		}
		motions[d.at[0]][d.at[1]-1] = motion{from: was.at(from), to: was.at(from), start: was.start}
	}
	if len(on) == 0 {
		l.still, l.until = true, now
		return
	}
	if from.Before(now) {
		l.run(&st, on, from, now)
	}
	at := make([]float64, len(on))
	for i, d := range on {
		at[i] = motions[d.at[0]][d.at[1]-1].to
	}
	ahead := l.tick(now)
	l.still = l.run(&st, on, now, now.Add(ahead)) && !moves.After(now)
	l.until = now.Add(ahead)
	for i, d := range on {
		m := motions[d.at[0]][d.at[1]-1]
		if l.shape.m.controls[d.at[0]].level == nil {
			d.m = m
			continue
		}
		if was := prev.motions[d.at[0]][d.at[1]-1]; m.to == at[i] && was.to == m.to && !was.end().After(now) {
			d.m = was
			continue
		}
		d.m = motion{from: at[i], to: m.to, start: now, over: ahead}
	}
}

// tick is how far ahead what goes by itself is worked out: less when somebody is
// looking, or when it lives fast.
func (l *live) tick(now time.Time) time.Duration {
	if l.state.Load().pace > 1 || now.Sub(l.seen) < 2*pilotTick {
		return liveTick
	}
	return pilotTick
}

// run has on go from one time to another over st, and says whether they are where
// they stay.
func (l *live) run(st *liveState, on []*led, from, to time.Time) (still bool) {
	whole := to.Sub(from)
	own := whole.Seconds() * st.pace
	n := min(max(int(math.Ceil(own*8/l.quick)), 1), maxStretches)
	after := own / float64(n)
	v := st.steady(from)
	when := func(t time.Time) moment {
		clock := st.ownAt(t)
		return moment{ran: clock.Sub(st.born).Seconds(), clock: clock, rhythm: l.pilot.Rhythm}
	}
	// off is how far each is from its curve, having been let go of.
	off := make([]float64, len(on))
	first := when(from)
	for i, d := range on {
		if d.curve != nil {
			if off[i] = st.motions[d.at[0]][d.at[1]-1].to - d.curve.at(first); math.Abs(off[i]) < 1e-9 {
				off[i] = 0
			}
		}
	}
	for k := 1; k <= n; k++ {
		still = true
		t := from.Add(whole * time.Duration(k) / time.Duration(n))
		v.now = t
		clear(v.memo)
		at := when(t)
		for i, d := range on {
			c := &l.shape.m.controls[d.at[0]]
			m := &st.motions[d.at[0]][d.at[1]-1]
			if c.level == nil {
				still = l.turn(d, c, v, at.clock, m) && still
				continue
			}
			x := m.to
			grain := 1e-5 * (c.level.Max - c.level.Min)
			switch {
			case d.curve != nil:
				if off[i] != 0 {
					if off[i] = lagging(off[i], 0, after, cmp.Or(d.glide, letGo), cmp.Or(d.glide, letGo)); math.Abs(off[i]) < 50*grain {
						off[i], d.glide = 0, 0
					}
				}
				still = still && off[i] == 0 && d.curve.still()
				x = d.curve.at(at) + off[i]
			case d.law.value != nil:
				aim := c.level.within(d.law.value.at(v, d.at[1]))
				if x = lagging(x, aim, after, d.law.rise, d.law.fall); math.Abs(aim-x) < grain {
					x = aim
				}
				still = still && x == aim && !d.law.value.ticks
			case d.law.rate != nil:
				by := d.law.rate.at(v, d.at[1]) * after / d.law.per
				still = still && (c.level.within(x+by) == x)
				x += by
			}
			x = c.level.within(x)
			*m = motion{from: x, to: x, start: m.start}
		}
	}
	return still
}

// turn has d go on with its steps, and says whether it stays in the one it is in for
// as long as nothing else changes.
func (l *live) turn(d *led, c *control, v *liveView, own time.Time, m *motion) bool {
	stages := d.law.stages
	if stages[d.stage].state != m.to {
		// It was put elsewhere: it goes on from there.
		d.stage = max(slices.IndexFunc(stages, func(s stage) bool { return s.state == m.to }), 0)
		l.come(d, own)
	} else if d.since.IsZero() {
		l.come(d, own)
	}
	s := &stages[d.stage]
	var why *Cause
	switch {
	case s.until != nil && s.until.at(v, d.at[1]) != 0:
		why = asked{is: v, so: true}.because(s.until.root, d.at[1])
	case d.lasts > 0 && !own.Before(d.since.Add(d.lasts)):
		why = &Cause{Kind: CauseTime}
	default:
		*m = motion{from: s.state, to: s.state, start: m.start}
		return d.lasts == 0 && (s.until == nil || !s.until.ticks)
	}
	d.stage = s.then
	l.come(d, own)
	d.why = why
	x := stages[d.stage].state
	*m = motion{from: x, to: x, start: v.now}
	return false
}

// come has d in the step it is at from own on.
func (l *live) come(d *led, own time.Time) {
	s := &d.law.stages[d.stage]
	d.since, d.why = own, nil
	d.lasts = s.least + time.Duration(l.rand.Float64()*float64(s.most-s.least))
}

// boot puts what goes by itself where a device that was just switched on has it.
func (l *live) boot(now time.Time) {
	motions, _, _ := l.laid()
	st := &liveState{of: l.shape, started: now, born: now, at: now, own: now, pace: 1, motions: motions}
	at := moment{clock: now, rhythm: l.pilot.Rhythm}
	put := func(d *led, x float64) {
		if c := l.shape.m.controls[d.at[0]].level; c != nil {
			x = c.within(x)
		}
		d.m = motion{from: x, to: x, start: now}
		motions[d.at[0]] = slices.Clone(motions[d.at[0]])
		motions[d.at[0]][d.at[1]-1] = d.m
	}
	var follow []following
	for _, d := range l.led {
		if d.since = (time.Time{}); !l.goes(d) {
			continue
		}
		switch {
		case d.law != nil && d.law.value != nil:
			follow = append(follow, following{d.at, d.law.value})
		case d.curve != nil:
			put(d, d.curve.at(at))
		case d.law.stages != nil && l.pilot.On:
			d.stage = d.law.begin
			put(d, d.law.stages[d.stage].state)
		}
	}
	for i := range motions {
		motions[i] = slices.Clone(motions[i])
	}
	l.shape.settled(motions, follow)
	if l.pilot.On {
		// What starts from somewhere does, and the rest from where that has it.
		v := st.steady(now)
		var from []*led
		for _, d := range l.led {
			if l.goes(d) && d.law != nil && d.law.boot != nil {
				put(d, d.law.boot.at(v, d.at[1]))
				from = append(from, d)
				follow = slices.DeleteFunc(follow, func(f following) bool { return f.at == d.at })
			}
		}
		if len(from) > 0 {
			l.shape.settled(motions, follow)
		}
	}
	for _, d := range l.led {
		if l.goes(d) && d.law != nil && d.law.stages == nil {
			x := motions[d.at[0]][d.at[1]-1].to
			d.m = motion{from: x, to: x, start: now}
		}
	}
	l.still, l.until = false, now
}

// trembles are the rows that tremble otherwise than their model says.
func (l *live) trembles() map[[2]int]float64 {
	var out map[[2]int]float64
	for _, d := range l.led {
		if d.curve == nil || !l.pilot.On || d.curve.a.Noise == nil {
			continue
		}
		if out == nil {
			out = map[[2]int]float64{}
		}
		out[d.at] = *d.curve.a.Noise
	}
	return out
}

// setPilot has the device live as p says from now on. Switched on, it takes
// everything it can have live, whoever put it where it is; switched off, it leaves it
// where it is.
func (l *live) setPilot(p Pilot, now time.Time) error {
	if err := p.Check(); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, a := range p.Shapes {
		if err := l.shape.fits(key, a); err != nil {
			return err
		}
	}
	was := l.pilot
	v := l.state.Load().steady(now)
	p = p.clone()
	if was.On && !p.On && !l.asleep {
		for _, d := range l.led {
			if !d.always && !d.held {
				x := v.control(d.at[0], d.at[1])
				l.rebase(d.at, motion{from: x, to: x, start: v.st.motions[d.at[0]][d.at[1]-1].start})
			}
			if !d.always {
				d.held = false
			}
		}
	}
	l.pilot = p
	l.led = l.leads(l.led)
	if p.On && !was.On {
		for _, d := range l.led {
			d.held, d.since = false, time.Time{}
		}
	}
	if p.Every != was.Every || p.On != was.On {
		l.scheduleMishap(l.state.Load().ownAt(now))
	}
	l.repace(p.speed(), now)
	l.commit(now)
	l.stir()
	return nil
}

// fits reports what keeps a from being the shape of what key names: a control's row, or
// a control for all of them.
func (s *liveShape) fits(key string, a Auto) error {
	i := slices.IndexFunc(s.m.controls, func(c control) bool { return c.id == key })
	if i < 0 {
		var err error
		if i, _, err = s.find(key); err != nil {
			return err
		}
	}
	c := &s.m.controls[i]
	if c.level == nil {
		return fmt.Errorf("%s has states, and takes no shape", key)
	}
	if err := a.check(c.level); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	if a.Shape == ShapeFollow && s.follow(a, c) == nil {
		return fmt.Errorf("%s: there is no other value %q to follow", key, a.Of)
	}
	return nil
}

// rebase puts a control's row where a person has it.
func (l *live) rebase(at [2]int, m motion) {
	l.base[at[0]] = slices.Clone(l.base[at[0]])
	l.base[at[0]][at[1]-1] = m
}

// repace has the device live that many times faster from now on: what is on its way
// arrives sooner, or later.
func (l *live) repace(pace float64, now time.Time) {
	st := l.state.Load()
	if st.pace == pace {
		return
	}
	turned := func(m motion) motion {
		if m.over <= 0 || !m.end().After(now) {
			return m
		}
		return motion{from: m.at(now), to: m.to, start: now, over: time.Duration(float64(m.end().Sub(now)) * st.pace / pace)}
	}
	for i := range l.base {
		for k, m := range l.base[i] {
			if t := turned(m); t != m {
				l.rebase([2]int{i, k + 1}, t)
			}
		}
	}
	for _, r := range l.runs {
		for at, h := range r.holds {
			h.m = turned(h.m)
			r.holds[at] = h
		}
	}
	n := *st
	n.own, n.at, n.counted, n.pace = st.ownAt(now), now, st.countedAt(now), pace
	l.state.Store(&n)
}

// release gives a row a person holds back to what it follows.
func (l *live) release(key string, now time.Time) error {
	i, row, err := l.shape.find(key)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if d := l.ledAt([2]int{i, row}); d != nil && d.held {
		d.held, d.since = false, time.Time{}
		l.commit(now)
		l.stir()
	}
	return nil
}

// brought is a breakdown that a condition brings, and how long it has been so.
type brought struct {
	// since is when the condition came to be so, and done when it was no longer,
	// once the breakdown came; zero while it is not, by the device's own time.
	since, done time.Time
	came        bool
}

type breakRow struct {
	id  string
	row int
}

// conditions starts the breakdowns whose condition has been so for long enough, and
// ends those it brought once it has not been for as long.
func (l *live) conditions(now time.Time) {
	l.unseen, l.looked = false, now
	st := l.state.Load()
	own := st.ownAt(now)
	v := st.steady(now)
	for i := range l.breakdowns {
		b := &l.breakdowns[i]
		if b.when == nil {
			continue
		}
		for row := 1; row <= l.shape.rows(b.choose); row++ {
			at := breakRow{b.id, row}
			c := l.brought[at]
			if b.when.at(v, row) != 0 {
				if c.done = (time.Time{}); c.since.IsZero() {
					c.since = own
				}
				if !c.came && !own.Before(c.since.Add(b.lasting)) {
					c.came = true
					l.brought[at] = c
					why := cmp.Or(asked{is: v, so: true}.because(b.when.root, row), &Cause{Kind: CauseTime})
					if _, err := l.startLocked(b, row, why, now); err == nil {
						v = l.state.Load().steady(now)
					}
				}
			} else if c.since = (time.Time{}); c.came {
				if c.done.IsZero() {
					c.done = own
				}
				if !own.Before(c.done.Add(b.lasting)) {
					c = brought{}
					l.brought[at] = c
					for _, r := range slices.Clone(l.runs) {
						if r.b.id == b.id && r.row == row && r.brought && r.last == 0 {
							l.mend(r, asked{is: v}.because(b.when.root, row), now)
							l.commit(now)
							v = l.state.Load().steady(now)
						}
					}
				}
			}
			l.brought[at] = c
		}
	}
}

// awaited is when a condition that is so, or no longer so, has been for long enough.
func (l *live) awaited(sooner func(own time.Time)) {
	for i := range l.breakdowns {
		b := &l.breakdowns[i]
		if b.when == nil {
			continue
		}
		for row := 1; row <= l.shape.rows(b.choose); row++ {
			switch c := l.brought[breakRow{b.id, row}]; {
			case !c.came && !c.since.IsZero():
				sooner(c.since.Add(b.lasting))
			case !c.done.IsZero():
				sooner(c.done.Add(b.lasting))
			}
		}
	}
}

// scheduleMishap says when the device next breaks down by itself: at no set time, so
// often on average.
func (l *live) scheduleMishap(own time.Time) {
	l.mishap = time.Time{}
	if every := l.pilot.every(); l.pilot.On && every > 0 {
		l.mishap = own.Add(time.Duration(min(max(l.rand.ExpFloat64(), 0.03), 4) * float64(every)))
	}
}

// repaired is how long what broke by itself stays so, about, when nothing says.
const repaired = 30 * time.Minute

// happen breaks the device down one of the ways it may by itself, the likeliest
// more often.
func (l *live) happen(now time.Time) {
	type one struct {
		b      *breakdown
		row    int
		weight float64
	}
	var all []one
	sum := 0.0
	for i := range l.breakdowns {
		b := &l.breakdowns[i]
		if b.never || b.when != nil && b.chance == 0 {
			continue
		}
		rows := l.shape.rows(b.choose)
		if rows == 0 {
			continue
		}
		row := 1 + l.rand.IntN(rows)
		if slices.ContainsFunc(l.runs, func(r *run) bool { return r.b.id == b.id }) {
			continue
		}
		w := 1 / cmp.Or(b.chance, 90*day).Hours()
		sum += w
		all = append(all, one{b, row, w})
	}
	pick := l.rand.Float64() * sum
	for _, o := range all {
		if pick -= o.weight; pick > 0 {
			continue
		}
		if r, err := l.startLocked(o.b, o.row, &Cause{Kind: CauseChance}, now); err == nil && r != nil && r.last == 0 {
			r.last = time.Duration((0.5 + l.rand.Float64()) * float64(cmp.Or(o.b.repair, repaired)))
			if n := len(o.b.steps); r.last <= o.b.steps[n-1].after {
				r.last += o.b.steps[n-1].after
			}
		}
		return
	}
}
