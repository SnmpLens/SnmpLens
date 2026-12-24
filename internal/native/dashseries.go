package native

import (
	"math"
	"slices"
	"time"

	"SnmpLens/pkg/storage"
)

// What a dashboard's curves are made of: the readings the window holds, or,
// when they do not go back as far as what is shown, steps read from the
// database that what was read since continues.

// maxSteps is how many steps a curve is read in at most: more than a card has
// room for is points nobody sees and a query nobody wants to wait for.
const maxSteps = 300

// niceSteps are the steps a curve is read in and its bars are drawn over: each
// divides a day, so a step starts at a round time.
var niceSteps = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second,
	time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 30 * time.Minute,
	time.Hour, 2 * time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// niceStep is the smallest of them that covers span in n steps or fewer and is
// no shorter than atLeast.
func niceStep(span, atLeast time.Duration, n int) time.Duration {
	for _, s := range niceSteps {
		if s >= atLeast && s*time.Duration(n) >= span {
			return s
		}
	}
	return niceSteps[len(niceSteps)-1]
}

// past is what was read of a session's series from the database, a step at a
// time and up to to; byOID and states are nil until one was.
type past struct {
	to    time.Time
	step  time.Duration
	oids  []string
	byOID map[string][]pastStep
	// states are byOID for what is a state (dashstates.go).
	states map[string][]stateStep
	// window is what a zoom asked for.
	window [2]time.Time
	// asked is when, so that a database that refuses is not asked every
	// frame.
	asked           time.Time
	loading, failed bool
}

// pastStep is one step of one series: how many readings gave a figure, and
// their average, lowest and highest, as values and as rates.
type pastStep struct {
	at          time.Time
	n           int
	value, rate [3]*float64
}

// read says whether the database has answered.
func (p *past) read() bool { return p != nil && (p.byOID != nil || p.states != nil) }

// pastRetry is how long after a failure the database is asked again.
const pastRetry = 30 * time.Second

func (p *past) take(bs []storage.Bucket) {
	p.byOID = map[string][]pastStep{}
	for _, b := range bs {
		at, err := time.Parse(time.RFC3339Nano, b.Timestamp)
		if err != nil {
			continue
		}
		p.byOID[b.OID] = append(p.byOID[b.OID], pastStep{at: at, n: max(0, b.Count-b.ErrorCount),
			value: [3]*float64{b.AvgValue, b.MinValue, b.MaxValue}, rate: [3]*float64{b.AvgRate, b.MinRate, b.MaxRate}})
	}
}

// samples are a series' steps, with what was read since added to them: the
// last one was read half way through, and the next readings fall in it.
func (p *past) samples(oid string, rate bool, live []point) []sample {
	steps := p.byOID[oid]
	out := make([]sample, 0, len(steps)+8)
	for _, s := range steps {
		v := s.value
		if rate {
			v = s.rate
		}
		out = append(out, sample{at: s.at, v: v[0], lo: v[1], hi: v[2], n: s.n})
	}
	i, _ := slices.BinarySearchFunc(live, p.to, func(r point, t time.Time) int { return r.at.Compare(t) })
	for _, r := range live[i:] {
		if r.at.After(p.to) {
			out = addTo(out, r.at.Truncate(p.step), figureOf(r, rate))
		}
	}
	for i := range out {
		if out[i].n < 2 {
			out[i].lo, out[i].hi = nil, nil
		}
		out[i].at = out[i].at.Add(p.step / 2)
	}
	return out
}

// addTo adds a figure to the step starting at, the last of ss or a new one.
// The pointers of ss may be another's: they are replaced, never written.
func addTo(ss []sample, at time.Time, v *float64) []sample {
	if n := len(ss); n == 0 || ss[n-1].at.Before(at) {
		one := 0
		if v != nil {
			one = 1
		}
		return append(ss, sample{at: at, v: v, lo: v, hi: v, n: one})
	}
	return addSample(ss, sample{v: v, n: 1})
}

// addSample folds a sample into the last of ss, each weighing as many readings
// as it is made of.
func addSample(ss []sample, s sample) []sample {
	last := &ss[len(ss)-1]
	if s.v == nil {
		return ss
	}
	if last.v == nil {
		s.at = last.at
		*last = s
		return ss
	}
	n, m := float64(max(1, last.n)), float64(max(1, s.n))
	avg := (*last.v*n + *s.v*m) / (n + m)
	lo, hi := math.Min(lowOf(*last), lowOf(s)), math.Max(highOf(*last), highOf(s))
	last.v, last.lo, last.hi, last.n = &avg, &lo, &hi, int(n+m)
	return ss
}

// lowOf and highOf are a sample's own when it is a single reading.
func lowOf(s sample) float64 {
	if s.lo != nil {
		return *s.lo
	}
	return *s.v
}

func highOf(s sample) float64 {
	if s.hi != nil {
		return *s.hi
	}
	return *s.v
}

// figureOf is what is drawn of a reading: nothing for one that failed.
func figureOf(p point, rate bool) *float64 {
	if p.err != "" {
		return nil
	}
	if rate {
		return p.rate
	}
	return p.value
}

// readsBack says whether the readings held go back to from: a step of slack,
// since the oldest one held is rarely at it.
func readsBack(ps []point, from time.Time, slack time.Duration) bool {
	return len(ps) > 0 && !ps[0].at.After(from.Add(slack))
}

// samplesOf is a series since from. The readings themselves when they go back
// that far, or when the database has no more: a dashboard bound this morning
// has nothing of yesterday, and its readings are finer than any step.
func samplesOf(r reading, rate bool, p *past, from time.Time) []sample {
	if p != nil && p.byOID != nil && !readsBack(r.points, from, p.step) {
		if s := p.byOID[r.oid]; len(s) > 0 && (len(r.points) == 0 || s[0].at.Before(r.points[0].at.Add(-p.step))) {
			return p.samples(r.oid, rate, r.points)
		}
	}
	i, _ := slices.BinarySearchFunc(r.points, from, func(r point, t time.Time) int { return r.at.Compare(t) })
	i = max(0, i-1) // one before, so that a curve comes in from the edge
	out := make([]sample, 0, len(r.points)-i)
	for _, p := range r.points[i:] {
		out = append(out, sample{at: p.at, v: figureOf(p, rate), n: 1})
	}
	return out
}

// withGaps breaks a curve where nothing was read: a line drawn straight across
// the night says something of it that nobody measured. A gap is judged by what
// lies between most readings and not by the cadence alone, which a session
// that cannot keep up does not hold.
func withGaps(ss []sample, cadence time.Duration) []sample {
	if len(ss) < 3 {
		return ss
	}
	between := make([]time.Duration, len(ss)-1)
	for i := range between {
		between[i] = ss[i+1].at.Sub(ss[i].at)
	}
	slices.Sort(between)
	most := max(between[len(between)/2], cadence) * 3
	if between[len(between)-1] <= most {
		return ss
	}
	out := make([]sample, 0, len(ss)+4)
	for i, s := range ss {
		if i > 0 && s.at.Sub(ss[i-1].at) > most {
			out = append(out, sample{at: ss[i-1].at.Add(time.Millisecond)})
		}
		out = append(out, s)
	}
	return out
}

// barred gathers samples into bars of step, each in the middle of its own: a
// bar a reading is wide is no bar.
func barred(ss []sample, step time.Duration) []sample {
	var out []sample
	for _, s := range ss {
		at := alignTick(s.at, step)
		if n := len(out); n == 0 || !out[n-1].at.Equal(at) {
			s.at = at
			out = append(out, s)
			continue
		}
		out = addSample(out, s)
	}
	for i := range out {
		out[i].at = out[i].at.Add(step / 2)
	}
	return out
}

// stackedOn puts each line on the ones before it. At any time one of them has
// a figure, the others are read where they are then, between the reading
// before and the one after: two devices are never read at the same instant.
func stackedOn(lines []line) []line {
	var at []time.Time
	for _, l := range lines {
		for _, p := range l.points {
			at = append(at, p.at)
		}
	}
	slices.SortFunc(at, time.Time.Compare)
	at = slices.CompactFunc(at, time.Time.Equal)
	under := make([]float64, len(at))
	out := slices.Clone(lines)
	for i, l := range lines {
		ps := make([]sample, len(at))
		j := 0
		for k, t := range at {
			for j < len(l.points) && l.points[j].at.Before(t) {
				j++
			}
			ps[k] = sample{at: t, base: under[k]}
			if v := between(l.points, j, t); v != nil {
				top := under[k] + *v
				ps[k].v, ps[k].own = &top, v
				under[k] = top
			}
		}
		out[i].points = ps
	}
	return out
}

// between is a line's figure at t, j being its first sample not before t.
func between(ps []sample, j int, t time.Time) *float64 {
	if j < len(ps) && ps[j].at.Equal(t) {
		return ps[j].v
	}
	if j == 0 || j == len(ps) || ps[j-1].v == nil || ps[j].v == nil {
		return nil
	}
	a, b := ps[j-1], ps[j]
	v := *a.v + (*b.v-*a.v)*float64(t.Sub(a.at))/float64(b.at.Sub(a.at))
	return &v
}

// summary is what is said beside a figure: of the readings themselves, or of
// steps, each weighing as many readings as it is made of. A 95th percentile is
// then the steps' averages', which is what a carrier bills.
type summary struct {
	n                int
	avg, lo, hi, p95 float64
}

func summaryOf(ss []sample, from time.Time) summary {
	var out summary
	var sum float64
	var vals []float64
	for _, s := range ss {
		if s.v == nil || s.at.Before(from) {
			continue
		}
		n := max(1, s.n)
		if out.n == 0 {
			out.lo, out.hi = lowOf(s), highOf(s)
		}
		out.lo, out.hi = math.Min(out.lo, lowOf(s)), math.Max(out.hi, highOf(s))
		sum += *s.v * float64(n)
		out.n += n
		vals = append(vals, *s.v)
	}
	if out.n == 0 {
		return out
	}
	out.avg = sum / float64(out.n)
	slices.Sort(vals)
	out.p95 = percentile(vals, 0.95)
	return out
}

// trendOf is how far the latest figure is from those before it, in percent, as
// a tile of the Monitor tab says it.
func trendOf(values []float64) float64 {
	recent := values[max(0, len(values)-sparkPoints):]
	if len(recent) < 4 {
		return 0
	}
	prior := recent[:len(recent)-1]
	sum := 0.0
	for _, v := range prior {
		sum += v
	}
	mean := sum / float64(len(prior))
	if mean == 0 {
		return 0
	}
	return (recent[len(recent)-1] - mean) / math.Abs(mean) * 100
}
