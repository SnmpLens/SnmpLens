package native

import (
	"image"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// What a state was over time: a timeline, and how much of the time something
// was available. Both are strips, a stretch a state.

// stateCount is how many readings of a step were in one state; state is nil
// for those that held none, failed saying whether they are errors.
type stateCount struct {
	state  *int64
	failed bool
	n      int
}

// stateStep is what a series was during one step of the database's, or from
// one reading to the next.
type stateStep struct {
	at, to time.Time
	counts []stateCount
}

func (s *stateStep) add(c stateCount) {
	for i, have := range s.counts {
		if have.failed == c.failed && (have.state == nil) == (c.state == nil) && (c.state == nil || *have.state == *c.state) {
			s.counts[i].n += c.n
			return
		}
	}
	s.counts = append(s.counts, c)
}

func (p *past) takeStates(bs []storage.StateBucket) {
	p.states = map[string][]stateStep{}
	for _, b := range bs {
		at, err := time.Parse(time.RFC3339Nano, b.Timestamp)
		if err != nil {
			continue
		}
		steps := p.states[b.OID]
		if n := len(steps); n == 0 || !steps[n-1].at.Equal(at) {
			steps = append(steps, stateStep{at: at})
		}
		last := &steps[len(steps)-1]
		if b.Errors > 0 {
			last.add(stateCount{failed: true, n: b.Errors})
		}
		if n := b.Count - b.Errors; n > 0 {
			last.add(stateCount{state: b.State, n: n})
		}
		p.states[b.OID] = steps
	}
}

// readAs is one reading as a state.
func readAs(p point) (stateCount, bool) {
	switch {
	case p.absent():
		return stateCount{}, false // it has no such value, and that is no state
	case p.err != "":
		return stateCount{failed: true, n: 1}, true
	case p.value == nil:
		return stateCount{n: 1}, true
	}
	v := int64(math.Round(*p.value))
	return stateCount{state: &v, n: 1}, true
}

// statesOf is a series since from: samplesOf's rule, the readings themselves
// when they go back that far or the database has no more.
func statesOf(r reading, p *past, from time.Time) []stateStep {
	every := r.cadence()
	var out []stateStep
	live := r.points
	if p != nil && p.states != nil && !readsBack(r.points, from, p.step) {
		if s := p.states[r.oid]; len(s) > 0 && (len(live) == 0 || s[0].at.Before(live[0].at.Add(-p.step))) {
			every = p.step
			out = make([]stateStep, len(s), len(s)+8)
			for i := range s {
				// The last one goes on below, and what was read stays as read.
				out[i] = stateStep{at: s[i].at, counts: slices.Clone(s[i].counts)}
			}
			i, _ := slices.BinarySearchFunc(live, p.to, func(r point, t time.Time) int { return r.at.Compare(t) })
			for _, q := range live[i:] {
				c, ok := readAs(q)
				if !ok || !q.at.After(p.to) {
					continue
				}
				if at := q.at.Truncate(p.step); out[len(out)-1].at.Before(at) {
					out = append(out, stateStep{at: at})
				}
				out[len(out)-1].add(c)
			}
			return closed(out, every)
		}
	}
	i, _ := slices.BinarySearchFunc(live, from, func(r point, t time.Time) int { return r.at.Compare(t) })
	for _, q := range live[i:] {
		if c, ok := readAs(q); ok {
			out = append(out, stateStep{at: q.at, counts: []stateCount{c}})
		}
	}
	return closed(out, every)
}

// closed ends each step where the next one starts, unless nothing was read for
// longer than a late reading explains: then nobody knows what it was.
func closed(ss []stateStep, every time.Duration) []stateStep {
	for i := range ss {
		ss[i].to = ss[i].at.Add(every)
		if i+1 < len(ss) && ss[i+1].at.Sub(ss[i].at) <= 3*every {
			ss[i].to = ss[i+1].at
		}
	}
	return ss
}

// stateSaid is a state as a widget says it.
type stateSaid struct {
	word string
	kind kit.State
	n    int
}

// stretch is a time a series was in one state, or, of a step that had several,
// in the worst of them.
type stretch struct {
	from, to time.Time
	stateSaid
}

// strip is a series drawn over time.
type strip struct {
	r         reading
	name      string
	steps     []stateStep
	stretches []stretch
	// said is what a state is called, each worked out once.
	said func(stateCount) stateSaid
	// bad and read are how many readings were, out of how many.
	bad, read int
}

// down says whether a state is one of something that does not work.
func (s stateSaid) down() bool { return s.kind == kit.StateBad || s.kind == kit.StateFailed }

// stripOf reads a series over what the widget shows.
func (u *ui) stripOf(d drawing, r reading) strip {
	s := strip{r: r, name: u.lineName(d, r), steps: statesOf(r, d.past(r.session.ID), d.from())}
	answers := d.asks() == pastAnswers
	band := d.bandOf(r)
	known := map[int64]stateSaid{}
	s.said = func(c stateCount) stateSaid {
		switch {
		case c.failed:
			return stateSaid{u.tr.T("native.dash.noAnswer"), kit.StateFailed, c.n}
		case answers:
			return stateSaid{u.tr.T("native.dash.answered"), kit.StateGood, c.n}
		case c.state == nil:
			return stateSaid{"—", kit.StateUnknown, c.n}
		}
		said, ok := known[*c.state]
		if !ok {
			v := float64(*c.state)
			said.word, said.kind = cellOf(&point{value: &v}, d.w, band, nil)
			known[*c.state] = said
		}
		said.n = c.n
		return said
	}
	part := d.w.Kind == preset.KindAvailability
	for _, step := range s.steps {
		worst, bad, read := stateSaid{}, 0, 0
		for i, c := range step.counts {
			said := s.said(c)
			if i == 0 || badness[said.kind] < badness[worst.kind] {
				worst = said
			}
			read += c.n
			if said.down() {
				bad += c.n
			}
		}
		s.bad, s.read = s.bad+bad, s.read+read
		if part {
			// How much of the step, and not what it was.
			switch {
			case bad == 0:
				worst = stateSaid{kind: kit.StateGood}
			case bad < read:
				worst = stateSaid{kind: kit.StateWarn}
			default:
				worst = stateSaid{kind: kit.StateBad}
			}
		}
		if n := len(s.stretches); n > 0 && s.stretches[n-1].kind == worst.kind && s.stretches[n-1].word == worst.word && !s.stretches[n-1].to.Before(step.at) {
			s.stretches[n-1].to = step.to
			continue
		}
		s.stretches = append(s.stretches, stretch{step.at, step.to, worst})
	}
	return s
}

// share is how much of the readings were good, in percent, false when there
// were none.
func (s strip) share() (float64, bool) {
	if s.read == 0 {
		return 0, false
	}
	return 100 * float64(s.read-s.bad) / float64(s.read), true
}

// worst is the worst state it was in.
func (s strip) worst() int {
	out := badness[kit.StateUnknown]
	for _, x := range s.stretches {
		out = min(out, badness[x.kind])
	}
	return out
}

// strips are a widget's, in the order it asks for.
func (u *ui) strips(d drawing) []strip {
	out := make([]strip, 0, len(d.readings))
	for _, r := range d.readings {
		s := u.stripOf(d, r)
		if d.view.Problems && s.worst() > badness[kit.StateWarn] {
			continue
		}
		out = append(out, s)
	}
	switch d.view.Sort {
	case preset.SortName:
		sort.SliceStable(out, func(i, j int) bool { return kit.NaturalCompare(out[i].name, out[j].name) < 0 })
	case preset.SortWorst:
		if d.w.Kind == preset.KindAvailability {
			sort.SliceStable(out, func(i, j int) bool {
				a, readA := out[i].share()
				b, readB := out[j].share()
				return readA && (!readB || a < b)
			})
			break
		}
		sort.SliceStable(out, func(i, j int) bool { return out[i].worst() < out[j].worst() })
	}
	return out
}

// stripSpan is the time strips are drawn over: what the widget shows, less
// what is before the first thing read of any.
func stripSpan(d drawing, strips []strip) (time.Time, time.Time) {
	from, to := d.from(), d.until
	first := to
	for _, s := range strips {
		if len(s.steps) > 0 && s.steps[0].at.Before(first) {
			first = s.steps[0].at
		}
	}
	first = first.Truncate(time.Second)
	if to.Sub(first) < time.Minute {
		first = to.Add(-time.Minute)
	}
	if first.After(from) {
		from = first
	}
	return from, to
}

// drawStrip draws a strip in r. What nobody read stays empty: a machine that
// slept is no outage.
func (u *ui) drawStrip(gtx C, r image.Rectangle, s strip, from, to time.Time, words bool) {
	c := u.th.C
	rr := clip.UniformRRect(r, gtx.Dp(2))
	paint.FillShape(gtx.Ops, c.Cell, rr.Op(gtx.Ops))
	defer rr.Push(gtx.Ops).Pop()
	span := to.Sub(from)
	x := func(t time.Time) int {
		return r.Min.X + int(math.Round(math.Min(1, math.Max(0, float64(t.Sub(from))/float64(span)))*float64(r.Dx())))
	}
	for i, st := range s.stretches {
		a, b := x(st.from), x(st.to)
		if i == len(s.stretches)-1 && st.to.After(to.Add(-s.r.cadence())) {
			b = r.Max.X // still what it is
		}
		if st.to.Before(from) || b < a {
			continue
		}
		// One reading of a month is less than a pixel, and it is what is
		// looked for.
		if b-a < gtx.Dp(2) && badness[st.kind] <= badness[kit.StateWarn] {
			b = min(a+gtx.Dp(2), r.Max.X)
			a = b - gtx.Dp(2)
		}
		col := kit.Mix(c.Kind(st.kind), c.Card, 0.85)
		switch st.kind {
		case kit.StateFailed:
			col = kit.Mix(c.Bad, c.Card, 0.45)
		case kit.StateValue:
			col = kit.Mix(c.Accent, c.Card, 0.45)
		case kit.StateUnknown:
			col = kit.Mix(c.Muted, c.Card, 0.35)
		}
		paint.FillShape(gtx.Ops, col, clip.Rect{Min: image.Pt(a, r.Min.Y), Max: image.Pt(b, r.Max.Y)}.Op())
		if words && st.kind == kit.StateValue && b-a > gtx.Dp(28) {
			u.labelAt(gtx, a+gtx.Dp(5), r.Min.Y+(r.Dy()-gtx.Sp(10)*13/10)/2, b-a-gtx.Dp(8), 10, c.Text, st.word, font.Medium, text.Start)
		}
	}
}

// stripTip says what a strip was under the pointer: over which step, and how
// much of it each state had.
func (u *ui) stripTip(gtx C, d drawing, s strip, r image.Rectangle, from, to time.Time) {
	st := &d.card.st
	at := from.Add(time.Duration(float64(st.pointer.X-float32(r.Min.X)) / float64(max(1, r.Dx())) * float64(to.Sub(from))))
	i, _ := slices.BinarySearchFunc(s.steps, at, func(s stateStep, t time.Time) int { return s.at.Compare(t) })
	if i == len(s.steps) || i > 0 && s.steps[i].at.After(at) {
		i--
	}
	title, rows := at.Local().Format(timeIn(to.Sub(from))), []tipRow{}
	if i >= 0 && !s.steps[i].at.After(at) && (s.steps[i].to.After(at) || i == len(s.steps)-1) {
		step := s.steps[i]
		title = step.at.Local().Format(timeIn(to.Sub(from)))
		n := 0
		for _, c := range step.counts {
			n += c.n
		}
		if n > 1 {
			title += " – " + step.to.Local().Format("15:04:05")
		}
		for _, c := range step.counts {
			said := s.said(c)
			row := tipRow{colour: u.th.C.Kind(said.kind), name: said.word}
			if len(step.counts) > 1 {
				row.value = strconv.FormatFloat(100*float64(c.n)/float64(n), 'f', 0, 64) + " %"
			}
			rows = append(rows, row)
		}
	} else {
		rows = append(rows, tipRow{u.th.C.Muted, u.tr.T("native.dash.notRead"), ""})
	}
	m := op.Record(gtx.Ops)
	u.tipBox(gtx, int(st.pointer.X), r.Max.Y+gtx.Dp(4), gtx.Constraints.Max.X, s.name+" · "+title, rows)
	op.Defer(gtx.Ops, m.Stop())
}

// ---- timeline ----

// stripSizes are how high a strip and its line are.
var stripSizes = map[string]struct {
	line, bar unit.Dp
	text      unit.Sp
}{preset.SizeSmall: {15, 10, 10}, preset.SizeNormal: {22, 16, 12}, preset.SizeLarge: {34, 26, 13}}

const axisH = unit.Dp(18)

func (u *ui) timelineHeight(gtx C, d drawing) int {
	n := len(d.readings)
	if d.view.Problems {
		n = len(u.strips(d))
	}
	return max(1, n)*gtx.Dp(stripSizes[d.view.Size].line) + gtx.Dp(axisH)
}

func (u *ui) timeline(gtx C, d drawing) {
	c := u.th.C
	width := gtx.Constraints.Max.X
	size := stripSizes[d.view.Size]
	strips := u.strips(d)
	if len(strips) == 0 {
		word, col := u.tr.T("native.dash.allWell"), c.Good
		if len(d.readings) == 0 {
			word, col = "—", c.Muted
		}
		u.labelAt(gtx, 0, 0, width, 12, col, word, font.Normal, text.Start)
		return
	}
	u.chartGestures(gtx, &d.card.st, nil, false)
	from, to := stripSpan(d, strips)
	nameW := u.widestName(gtx, strips, size.text, width*30/100)
	left := nameW + gtx.Dp(10)
	line, bar := gtx.Dp(size.line), gtx.Dp(size.bar)
	for i, s := range strips {
		y := i * line
		u.labelAt(gtx, 0, y+(line-gtx.Sp(size.text)*13/10)/2, nameW, size.text, c.TextLight, s.name, font.Normal, text.Start)
		u.drawStrip(gtx, image.Rect(left, y+(line-bar)/2, width, y+(line-bar)/2+bar), s, from, to, d.view.Size != preset.SizeSmall)
	}
	u.stripAxis(gtx, image.Rect(left, len(strips)*line, width, len(strips)*line+gtx.Dp(axisH)), from, to)
	u.stripPointer(gtx, d, image.Rect(left, 0, width, len(strips)*line), strips, line, from, to)
}

// stripPointer reads the pointer over strips a line each, and says what is
// under it.
func (u *ui) stripPointer(gtx C, d drawing, r image.Rectangle, strips []strip, line int, from, to time.Time) {
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, &d.card.st)
	area.Pop()
	if st := &d.card.st; st.hover {
		if i := (int(st.pointer.Y) - r.Min.Y) / max(1, line); i >= 0 && i < len(strips) {
			x := int(st.pointer.X)
			paint.FillShape(gtx.Ops, alpha(u.th.C.Text, 0x50), clip.Rect{Min: image.Pt(x, r.Min.Y), Max: image.Pt(x+1, r.Max.Y)}.Op())
			u.stripTip(gtx, d, strips[i], image.Rect(r.Min.X, r.Min.Y+i*line, r.Max.X, r.Min.Y+(i+1)*line), from, to)
		}
	}
}

// widestName is the room the names take, most at the most.
func (u *ui) widestName(gtx C, strips []strip, size unit.Sp, most int) int {
	w := 0
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(most, gtx.Dp(100))}
	for _, s := range strips {
		w = max(w, u.label(g, size, u.th.C.Text, s.name, font.Normal, text.Start).Size.X)
	}
	m.Stop()
	return min(w, most)
}

// stripAxis writes the time under strips.
func (u *ui) stripAxis(gtx C, r image.Rectangle, from, to time.Time) {
	span := to.Sub(from)
	tick, written := timeTicks(span, r.Dx()/gtx.Dp(70))
	bw := gtx.Dp(70)
	for t := alignTick(from, tick); !t.After(to); t = t.Add(tick) {
		if t.Before(from) {
			continue
		}
		x := r.Min.X + int(float64(t.Sub(from))/float64(span)*float64(r.Dx()))
		paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Min: image.Pt(x, r.Min.Y), Max: image.Pt(x+1, r.Min.Y+gtx.Dp(3))}.Op())
		// Whole, at either end.
		u.labelAt(gtx, min(max(x-bw/2, r.Min.X-bw/3), r.Max.X-bw*3/4), r.Min.Y+gtx.Dp(3), bw, 10, u.th.C.Muted, t.Local().Format(written), font.Normal, text.Middle)
	}
}

// ---- availability ----

// shareText writes a share that rounds to all of it as less than all of it:
// 99.996 % is not "100 %" to who has to explain the difference.
func shareText(share float64, decimals *int) string {
	n := 2
	if decimals != nil {
		n = *decimals
	}
	if share < 100 {
		p := math.Pow(10, float64(n))
		if math.Round(share*p)/p >= 100 {
			share = 100 - 1/p
		}
	} else if decimals == nil {
		n = 0
	}
	return strconv.FormatFloat(share, 'f', n, 64) + " %"
}

// downText is how long that was, from how many readings found it so.
func (u *ui) downText(s strip) string {
	if s.read == 0 {
		return u.tr.T("native.dash.notRead")
	}
	if s.bad == 0 {
		return u.tr.T("native.dash.neverDown")
	}
	return u.tr.T("native.dash.downFor", "time", duration(float64(time.Duration(s.bad)*s.r.cadence()/(10*time.Millisecond))))
}

func (u *ui) availabilityHeight(gtx C, d drawing) int {
	f, size := figures[d.view.Size], stripSizes[d.view.Size]
	if len(d.readings) == 1 {
		return gtx.Dp(unit.Dp(f.value)*13/10) + gtx.Dp(refH) + gtx.Dp(size.bar) + gtx.Dp(6)
	}
	return len(d.readings)*gtx.Dp(size.line+4) + gtx.Dp(noteH)
}

func (u *ui) availability(gtx C, d drawing) {
	c := u.th.C
	width := gtx.Constraints.Max.X
	f, size := figures[d.view.Size], stripSizes[d.view.Size]
	strips := u.strips(d)
	if len(strips) == 0 {
		return
	}
	u.chartGestures(gtx, &d.card.st, nil, false)
	from, to := stripSpan(d, strips)
	figureOf := func(s strip) (string, kit.State) {
		share, ok := s.share()
		switch {
		case !ok:
			return "—", kit.StateUnknown
		case d.view.Goal == nil:
			return shareText(share, d.view.Decimals), kit.StateValue
		case share < *d.view.Goal:
			return shareText(share, d.view.Decimals), kit.StateBad
		}
		return shareText(share, d.view.Decimals), kit.StateGood
	}
	note := u.periodText(d.period)
	if d.view.Goal != nil {
		note += " · " + u.tr.T("native.dash.goalOf", "goal", trimAll(*d.view.Goal)+" %")
	}
	if len(strips) == 1 {
		s := strips[0]
		word, kind := figureOf(s)
		col := c.Text
		if kind != kit.StateValue {
			col = c.Kind(kind)
		}
		u.labelAt(gtx, 0, 0, width, f.value, col, word, font.Bold, text.Start)
		y := gtx.Dp(unit.Dp(f.value) * 13 / 10)
		u.labelAt(gtx, 0, y, width, 11, c.Muted, u.downText(s)+" · "+note, font.Normal, text.Start)
		y += gtx.Dp(refH)
		bar := gtx.Dp(size.bar)
		u.drawStrip(gtx, image.Rect(0, y, width, y+bar), s, from, to, false)
		u.stripPointer(gtx, d, image.Rect(0, y, width, y+bar), strips, bar, from, to)
		return
	}
	line, bar := gtx.Dp(size.line+4), gtx.Dp(size.bar)
	nameW := u.widestName(gtx, strips, size.text, width*30/100)
	left, right := nameW+gtx.Dp(10), width-gtx.Dp(unit.Dp(size.text)*6)
	for i, s := range strips {
		y := i * line
		top := y + (line-gtx.Sp(size.text)*13/10)/2
		word, kind := figureOf(s)
		col := c.Text
		if kind != kit.StateValue {
			col = c.Kind(kind)
		}
		u.labelAt(gtx, 0, top, nameW, size.text, c.TextLight, s.name, font.Normal, text.Start)
		u.labelAt(gtx, right, top, width-right, size.text, col, word, font.Bold, text.End)
		u.drawStrip(gtx, image.Rect(left, y+(line-bar)/2, right-gtx.Dp(4), y+(line-bar)/2+bar), s, from, to, false)
	}
	u.labelAt(gtx, 0, len(strips)*line+gtx.Dp(3), width, 11, c.Dimmed, note, font.Normal, text.Start)
	u.stripPointer(gtx, d, image.Rect(left, 0, right-gtx.Dp(4), len(strips)*line), strips, line, from, to)
}

// trimAll writes a number with the decimals it has.
func trimAll(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
