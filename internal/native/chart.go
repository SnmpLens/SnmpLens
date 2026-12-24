package native

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// chartState is what a chart remembers between frames: where the pointer is,
// where the plot was drawn and the time it spanned — which a gesture reads
// before this frame's are known — and a drag under way.
type chartState struct {
	hover   bool
	pointer f32.Point

	area image.Rectangle
	// size is the whole chart's, axes and legend with the plot.
	size image.Point
	t0   time.Time
	span time.Duration

	pressed bool
	// pans is a drag with Shift held, which moves the window; without it a
	// drag selects the time to zoom into.
	pans     bool
	from, at float32
	start    [2]time.Time
}

// scope is the time a session's charts show together, as chartSync keeps a
// group of charts on one window: the newest readings over a timebase while it
// follows them, or the window the person zoomed or panned to.
type scope struct {
	follow   bool
	window   time.Duration // the timebase; zero shows every reading
	from, to time.Time     // the window, while not following
}

// minZoom is the zoom plugin's minRange: the narrowest window a chart shows.
const minZoom = 5 * time.Second

func layoutPt(p image.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

// sample is one point of a line: a reading, or a step of several.
type sample struct {
	at time.Time
	v  *float64
	// lo and hi are the lowest and the highest of the n readings a step is
	// made of, nil for a reading itself.
	lo, hi *float64
	n      int
	// own is the line's figure when it is drawn on top of others, and base
	// what it stands on.
	own  *float64
	base float64
}

// said is what a sample says of its line, wherever it is drawn.
func (s sample) said() *float64 {
	if s.own != nil {
		return s.own
	}
	return s.v
}

type line struct {
	label  string
	colour color.NRGBA
	format func(float64) string
	points []sample
	// axis is the one of plotSpec.axes the line is read against.
	axis int
}

// plotSpec is how a chart is drawn beyond its lines.
type plotSpec struct {
	// window is a Dashboard chart's: the most it shows while it follows the
	// newest readings, whose span grows from a minute up to it. Its bands are
	// then within the range, and the wheel is left to the page.
	window time.Duration
	// scope is the window shown, which the gestures move.
	scope *scope
	// style is preset.StyleArea, the absent one, StyleLine or StyleBars, a bar
	// being bar wide. stacked lines stand on one another (stackedOn).
	style   string
	bar     time.Duration
	stacked bool
	// zero starts the vertical axis at zero; log reads it in powers of ten.
	zero, log bool
	legend    bool
	// axes are one per OID of a stacked chart, alternately left and right,
	// tinted like their curves; none is one axis in the lines' own format.
	axes  []plotAxis
	bands []plotBand
	// outages are the stretches where every target failed, shaded.
	outages [][2]time.Time
	// still is a chart drawn for a picture: no pointer, no tooltip.
	still bool
}

type plotAxis struct {
	colour color.NRGBA
	format func(float64) string
}

// plotBand is an alert band, on the axis of the OID it watches, labelled with
// that OID when several share the plot. warn is a first level, which colours
// and does not alert.
type plotBand struct {
	th    *storage.Thresholds
	axis  int
	label string
	warn  bool
}

// plotWith draws lines as spec says: a missing reading breaks a line, the
// bands are red rules with the side out of range tinted, and what the pointer
// is over is listed in a tooltip. With a scope, the wheel and a drag zoom and
// Shift and a drag pans, as the webview's chart does.
func (u *ui) plotWith(gtx C, st *chartState, lines []line, spec plotSpec) {
	size := gtx.Constraints.Max
	c := u.th.C
	if !spec.still {
		st.size = size
	}

	// Pointer first, so this frame draws where it is now.
	if !spec.still {
		u.chartGestures(gtx, st, spec.scope, spec.window == 0)
	}

	t0, t1 := timeSpan(lines, spec, gtx.Now)
	span := t1.Sub(t0)

	// The legend on top, wrapped onto more lines when it does not fit. Each
	// label is laid out once into a macro, measured, then placed.
	legendH := 0
	if spec.legend && len(lines) > 0 {
		lineH := gtx.Dp(18)
		x, y := 0, 0
		for _, l := range lines {
			sw := gtx.Dp(10)
			macro := op.Record(gtx.Ops)
			g := gtx
			g.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(260), lineH)}
			d := u.label(g, 11, c.Text, l.label, font.Normal, text.Start)
			call := macro.Stop()
			item := sw + gtx.Dp(5) + d.Size.X
			if x > 0 && x+item > size.X {
				x, y = 0, y+lineH
			}
			paint.FillShape(gtx.Ops, l.colour, clip.UniformRRect(image.Rect(x, y+gtx.Dp(4), x+sw, y+gtx.Dp(4)+sw), gtx.Dp(2)).Op(gtx.Ops))
			st := op.Offset(image.Pt(x+sw+gtx.Dp(5), y)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			st.Pop()
			x += item + gtx.Dp(14)
		}
		legendH = y + lineH + gtx.Dp(6)
	}

	// One axis, or one per stacked OID: even ones on the left, odd ones on
	// the right.
	axes := spec.axes
	if len(axes) == 0 {
		format := trim
		if len(lines) > 0 {
			format = lines[0].format
		}
		axes = []plotAxis{{colour: c.Muted, format: format}}
	}
	axisW := gtx.Dp(64)
	left, right := (len(axes)+1)/2, len(axes)/2
	plot := image.Rect(left*axisW, legendH, size.X-max(gtx.Dp(6), right*axisW), size.Y-gtx.Dp(18))
	if plot.Dx() < 10 || plot.Dy() < 10 {
		return
	}
	st.area, st.t0, st.span = plot, t0, span

	ranges := make([]yRange, len(axes))
	for a := range axes {
		ranges[a] = u.yRangeOf(lines, a, spec, t0, t1)
	}
	xOf := func(t time.Time) float32 {
		return float32(plot.Min.X) + float32(t.Sub(t0))/float32(span)*float32(plot.Dx())
	}
	yOf := func(a int, v float64) float32 {
		return float32(plot.Max.Y) - float32(ranges[a].frac(v))*float32(plot.Dy())
	}

	// The side of a band that is out of range, tinted under everything else.
	for _, b := range spec.bands {
		if b.axis >= len(axes) {
			continue
		}
		tint := kit.Mix(b.colour(c), c.Card, 0.10)
		if b.th.Max != nil {
			if y := int(yOf(b.axis, *b.th.Max)); y > plot.Min.Y {
				paint.FillShape(gtx.Ops, tint, clip.Rect{Min: plot.Min, Max: image.Pt(plot.Max.X, min(y, plot.Max.Y))}.Op())
			}
		}
		if b.th.Min != nil {
			if y := int(yOf(b.axis, *b.th.Min)); y < plot.Max.Y {
				paint.FillShape(gtx.Ops, tint, clip.Rect{Min: image.Pt(plot.Min.X, max(y, plot.Min.Y)), Max: plot.Max}.Op())
			}
		}
	}
	// The outages, shaded.
	for _, o := range spec.outages {
		a, b := int(xOf(o[0])), int(xOf(o[1]))
		a, b = max(a, plot.Min.X), min(b, plot.Max.X)
		if b > a || (b == a && a > plot.Min.X && a < plot.Max.X) {
			paint.FillShape(gtx.Ops, kit.Mix(c.Muted, c.Card, 0.2), clip.Rect{Min: image.Pt(a, plot.Min.Y), Max: image.Pt(max(b, a+2), plot.Max.Y)}.Op())
		}
	}

	// Horizontal grid from the first axis, and every axis's labels on its side.
	for a, ax := range axes {
		col := ax.colour
		if len(spec.axes) == 0 {
			col = c.Muted
		}
		for _, v := range ranges[a].ticks() {
			y := int(yOf(a, v))
			if a == 0 {
				paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(plot.Min.X, y), Max: image.Pt(plot.Max.X, y+1)}.Op())
			}
			ly := y - gtx.Sp(10)/2 - gtx.Dp(2)
			if a%2 == 0 {
				x := plot.Min.X - (a/2+1)*axisW
				u.labelAt(gtx, x, ly, axisW-gtx.Dp(6), 10, col, ax.format(v), font.Normal, text.End)
			} else {
				x := plot.Max.X + (a/2)*axisW + gtx.Dp(6)
				u.labelAt(gtx, x, ly, axisW-gtx.Dp(6), 10, col, ax.format(v), font.Normal, text.Start)
			}
		}
	}
	// The time along the bottom.
	tick, layoutFmt := timeTicks(span, plot.Dx()/gtx.Dp(70))
	for t := alignTick(t0, tick); t.Before(t1); t = t.Add(tick) {
		if t.Before(t0) {
			continue
		}
		xx := int(xOf(t))
		paint.FillShape(gtx.Ops, kit.Mix(c.Border, c.Card, 0.6), clip.Rect{Min: image.Pt(xx, plot.Min.Y), Max: image.Pt(xx+1, plot.Max.Y)}.Op())
		bw := gtx.Dp(70)
		u.labelAt(gtx, xx-bw/2, plot.Max.Y+gtx.Dp(3), bw, 10, c.Muted, t.Local().Format(layoutFmt), font.Normal, text.Middle)
	}

	// The lines, clipped to the plot.
	clipStack := clip.Rect(plot).Push(gtx.Ops)
	if spec.style == preset.StyleBars {
		drawBars(gtx, plot, lines, spec, t0, t1, xOf, yOf)
	} else {
		for _, l := range lines {
			if l.axis < len(axes) {
				drawLine(gtx, plot, l, spec, t0, t1, xOf, yOf)
			}
		}
	}
	// The bands' bounds, dashed rules with what they are.
	for _, b := range spec.bands {
		if b.axis >= len(axes) {
			continue
		}
		for i, bound := range []*float64{b.th.Max, b.th.Min} {
			if bound == nil {
				continue
			}
			y := yOf(b.axis, *bound)
			if y < float32(plot.Min.Y) || y > float32(plot.Max.Y) {
				continue
			}
			dash, gap := float32(gtx.Dp(6)), float32(gtx.Dp(4))
			var p clip.Path
			p.Begin(gtx.Ops)
			for xx := float32(plot.Min.X); xx < float32(plot.Max.X); xx += dash + gap {
				p.MoveTo(f32.Pt(xx, y))
				p.LineTo(f32.Pt(min(xx+dash, float32(plot.Max.X)), y))
			}
			paint.FillShape(gtx.Ops, b.colour(c), clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(1)) * 1.5}.Op())
			word := "max "
			ly := int(y) - gtx.Sp(10) - gtx.Dp(4)
			if i == 1 {
				word, ly = "min ", int(y)+gtx.Dp(2)
			}
			txt := word + axes[b.axis].format(*bound)
			if b.th.ForSeconds > 0 {
				txt += fmt.Sprintf(" · %ds", b.th.ForSeconds)
			}
			if b.label != "" {
				txt = b.label + " " + txt
			}
			u.labelAt(gtx, plot.Min.X+gtx.Dp(4), ly, plot.Dx()-gtx.Dp(8), 10, b.colour(c), txt, font.Normal, text.Start)
		}
	}
	// The time a drag selects.
	if st.pressed && !st.pans && spec.scope != nil {
		a, b := int(min(st.from, st.at)), int(max(st.from, st.at))
		paint.FillShape(gtx.Ops, alpha(c.Muted, 0x30), clip.Rect{Min: image.Pt(max(a, plot.Min.X), plot.Min.Y), Max: image.Pt(min(b, plot.Max.X), plot.Max.Y)}.Op())
	}
	clipStack.Pop()

	if spec.still {
		return
	}
	// The pointer's area is the plot.
	area := clip.Rect(plot).Push(gtx.Ops)
	if spec.scope != nil {
		pointer.CursorCrosshair.Add(gtx.Ops)
	}
	event.Op(gtx.Ops, st)
	area.Pop()

	if st.hover && !st.pressed && len(lines) > 0 {
		// Deferred: drawn after everything else, so a card drawn later does
		// not cover a tooltip that runs past this one's edge.
		macro := op.Record(gtx.Ops)
		u.tooltip(gtx, plot, lines, t0, span, xOf, func(l line, v float64) float32 { return yOf(l.axis, v) }, st.pointer, spec.style == preset.StyleBars)
		op.Defer(gtx.Ops, macro.Stop())
	}
}

// chartGestures reads the pointer: where it is, and with a scope, the wheel
// zooming around it, a drag selecting the time to zoom into, and Shift with a
// drag panning. Without wheel, the page keeps it to scroll. A gesture hands the window to the person: the scope stops
// following the newest readings until LIVE is pressed.
func (u *ui) chartGestures(gtx C, st *chartState, sc *scope, wheel bool) {
	f := pointer.Filter{Target: st, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel}
	if sc != nil {
		f.Kinds |= pointer.Press | pointer.Drag | pointer.Release
	}
	if sc != nil && wheel {
		f.Kinds |= pointer.Scroll
		f.ScrollY = pointer.ScrollRange{Min: -1 << 20, Max: 1 << 20}
	}
	timeAt := func(x float32) time.Time {
		return st.t0.Add(time.Duration(float64(x-float32(st.area.Min.X)) / float64(st.area.Dx()) * float64(st.span)))
	}
	for {
		ev, ok := gtx.Event(f)
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Enter, pointer.Move:
			st.hover, st.pointer = true, e.Position
		case pointer.Leave:
			st.hover = false
		case pointer.Cancel:
			st.hover, st.pressed = false, false
		case pointer.Scroll:
			if st.span <= 0 || st.area.Dx() <= 0 || e.Scroll.Y == 0 {
				break
			}
			// A notch is about ten units; each zooms by a tenth, as the
			// plugin's wheel does, and scrolling up zooms in.
			steps := math.Max(-3, math.Min(3, float64(e.Scroll.Y)/10))
			k := math.Pow(1.1, steps)
			at := timeAt(e.Position.X)
			from := at.Add(-time.Duration(float64(at.Sub(st.t0)) * k))
			to := at.Add(time.Duration(float64(st.t0.Add(st.span).Sub(at)) * k))
			sc.zoomTo(from, to)
		case pointer.Press:
			if e.Buttons != pointer.ButtonPrimary {
				break
			}
			st.pressed, st.pans = true, e.Modifiers.Contain(key.ModShift)
			st.from, st.at = e.Position.X, e.Position.X
			st.start = [2]time.Time{st.t0, st.t0.Add(st.span)}
		case pointer.Drag:
			if !st.pressed {
				break
			}
			st.at, st.pointer = e.Position.X, e.Position
			if st.pans && st.area.Dx() > 0 {
				d := time.Duration(float64(st.at-st.from) / float64(st.area.Dx()) * float64(st.span))
				sc.zoomTo(st.start[0].Add(-d), st.start[1].Add(-d))
			}
		case pointer.Release:
			if !st.pressed {
				break
			}
			st.pressed = false
			if !st.pans && math.Abs(float64(st.at-st.from)) > float64(gtx.Dp(4)) {
				a, b := timeAt(min(st.from, st.at)), timeAt(max(st.from, st.at))
				sc.zoomTo(a, b)
			}
		}
	}
}

// zoomTo shows from..to, no narrower than minZoom, and stops following.
func (sc *scope) zoomTo(from, to time.Time) {
	if to.Sub(from) < minZoom {
		mid := from.Add(to.Sub(from) / 2)
		from, to = mid.Add(-minZoom/2), mid.Add(minZoom/2)
	}
	sc.follow, sc.from, sc.to = false, from, to
}

// live hands the window back to the newest readings.
func (sc *scope) live() { sc.follow, sc.from, sc.to = true, time.Time{}, time.Time{} }

// timeSpan is the time a chart shows: the window chosen, or what follows the
// newest reading. On the Dashboard, the readings' span from a minute up to the
// window — a fixed five minutes drew the first seconds as a sliver at the
// right; in the Monitor tab, the timebase, or every reading.
func timeSpan(lines []line, spec plotSpec, now time.Time) (time.Time, time.Time) {
	var newest, oldest time.Time
	for _, l := range lines {
		if n := len(l.points); n > 0 {
			if l.points[n-1].at.After(newest) {
				newest = l.points[n-1].at
			}
			if oldest.IsZero() || l.points[0].at.Before(oldest) {
				oldest = l.points[0].at
			}
		}
	}
	if newest.IsZero() {
		newest, oldest = now, now
	}
	sc := spec.scope
	switch {
	case sc != nil && !sc.follow && sc.to.After(sc.from):
		return sc.from, sc.to
	case sc == nil || spec.window > 0:
		span := min(max(newest.Sub(oldest), time.Minute), spec.window)
		return newest.Add(-span), newest
	case sc.window > 0:
		return newest.Add(-sc.window), newest
	}
	if newest.Sub(oldest) < minZoom {
		oldest = newest.Add(-minZoom)
	}
	return oldest, newest
}

// visible is the points between t0 and t1 and one on either side, so that a
// line enters and leaves the plot at its edges.
func visible(ps []sample, t0, t1 time.Time) (int, int) {
	lo := sort.Search(len(ps), func(i int) bool { return !ps[i].at.Before(t0) })
	hi := sort.Search(len(ps), func(i int) bool { return ps[i].at.After(t1) })
	return max(0, lo-1), min(len(ps), hi+1)
}

// timeTicks is the step between the times written along the bottom, the
// smallest that leaves room for each, and how a time is written at it.
func timeTicks(span time.Duration, room int) (time.Duration, string) {
	steps := []time.Duration{time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute,
		5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour,
		12 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}
	tick := steps[len(steps)-1]
	for _, s := range steps {
		if span/s <= time.Duration(max(room, 1)) {
			tick = s
			break
		}
	}
	switch {
	case tick >= 24*time.Hour:
		return tick, "02/01"
	case span > 24*time.Hour:
		return tick, "02/01 15:04"
	case tick < time.Minute:
		return tick, "15:04:05"
	}
	return tick, "15:04"
}

// alignTick is the first time at or before t on the tick's grid: an hour and
// more are counted from local midnight, so they read as round times.
func alignTick(t time.Time, tick time.Duration) time.Time {
	if tick < time.Hour {
		return t.Truncate(tick)
	}
	lt := t.Local()
	base := time.Date(lt.Year(), lt.Month(), lt.Day(), 0, 0, 0, 0, time.Local)
	if tick > 24*time.Hour {
		return base
	}
	return base.Add(lt.Sub(base) / tick * tick)
}

// yRange is an axis's range: linear, or in powers of ten.
type yRange struct {
	lo, hi, step float64
	log          bool
}

func (r yRange) frac(v float64) float64 {
	if r.log {
		if v <= 0 {
			return -1
		}
		return (math.Log10(v) - math.Log10(r.lo)) / (math.Log10(r.hi) - math.Log10(r.lo))
	}
	return (v - r.lo) / (r.hi - r.lo)
}

// ticks are the values an axis is labelled at: every step, or each power of
// ten — and two and five times it when the range spans a single decade.
func (r yRange) ticks() []float64 {
	var out []float64
	if r.log {
		decades := math.Log10(r.hi) - math.Log10(r.lo)
		for d := r.lo; d <= r.hi*1.0001; d *= 10 {
			out = append(out, d)
			if decades <= 1 {
				for _, m := range []float64{2, 5} {
					if d*m < r.hi {
						out = append(out, d*m)
					}
				}
			}
		}
		sort.Float64s(out)
		return out
	}
	for v := r.lo; v <= r.hi+r.step/2; v += r.step {
		out = append(out, v)
	}
	return out
}

// yRangeOf is the range of axis a: the values its lines show in the window,
// from zero when asked, and, on the Dashboard until it is zoomed, every band.
func (u *ui) yRangeOf(lines []line, a int, spec plotSpec, t0, t1 time.Time) yRange {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, l := range lines {
		if l.axis != a {
			continue
		}
		for _, p := range l.points {
			if p.v == nil || p.at.Before(t0) || p.at.After(t1) || (spec.log && *p.v <= 0) {
				continue
			}
			lo, hi = math.Min(lo, *p.v), math.Max(hi, *p.v)
			if spec.spread() && p.lo != nil && p.hi != nil && (!spec.log || *p.lo > 0) {
				lo, hi = math.Min(lo, *p.lo), math.Max(hi, *p.hi)
			}
		}
	}
	if spec.window > 0 && (spec.scope == nil || spec.scope.follow) {
		for _, b := range spec.bands {
			for _, v := range []*float64{b.th.Min, b.th.Max} {
				if b.axis == a && v != nil && (!spec.log || *v > 0) {
					// With room past it, or the line is the plot's edge.
					room := math.Abs(*v) * 0.05
					lo, hi = math.Min(lo, *v-room), math.Max(hi, *v+room)
				}
			}
		}
	}
	if spec.log {
		if math.IsInf(lo, 0) {
			lo, hi = 1, 10
		}
		r := yRange{lo: math.Pow(10, math.Floor(math.Log10(lo))), hi: math.Pow(10, math.Ceil(math.Log10(hi))), log: true}
		if r.hi <= r.lo {
			r.hi = r.lo * 10
		}
		return r
	}
	if math.IsInf(lo, 0) {
		lo, hi = 0, 1
	}
	if spec.zero {
		lo, hi = math.Min(lo, 0), math.Max(hi, 0)
	}
	if hi == lo {
		// A flat line sits in the middle, as Chart.js puts it.
		d := math.Abs(lo) * 0.05
		if d == 0 {
			d = 1
		}
		lo, hi = lo-d, hi+d
	}
	ymin, ymax, step := niceRange(lo, hi, 4)
	return yRange{lo: ymin, hi: ymax, step: step}
}

// tooltip marks the samples nearest the pointer's time and lists them.
func (u *ui) tooltip(gtx C, plot image.Rectangle, lines []line, t0 time.Time, span time.Duration,
	xOf func(time.Time) float32, yOf func(line, float64) float32, at f32.Point, bars bool) {
	t := t0.Add(time.Duration(float64(at.X-float32(plot.Min.X)) / float64(plot.Dx()) * float64(span)))
	type row struct {
		l line
		s sample
	}
	var rows []row
	var when time.Time
	for _, l := range lines {
		i := sort.Search(len(l.points), func(i int) bool { return !l.points[i].at.Before(t) })
		best := -1
		for _, j := range []int{i - 1, i} {
			if j >= 0 && j < len(l.points) && (best < 0 || absDur(l.points[j].at.Sub(t)) < absDur(l.points[best].at.Sub(t))) {
				best = j
			}
		}
		if best >= 0 {
			rows = append(rows, row{l, l.points[best]})
			if when.IsZero() {
				when = l.points[best].at
			}
		}
	}
	if len(rows) == 0 {
		return
	}
	x := xOf(when)
	paint.FillShape(gtx.Ops, alpha(u.th.C.Text, 0x50), clip.Rect{Min: image.Pt(int(x), plot.Min.Y), Max: image.Pt(int(x)+1, plot.Max.Y)}.Op())
	for _, r := range rows {
		if r.s.v == nil || bars {
			continue
		}
		c := image.Pt(int(x), int(yOf(r.l, *r.s.v)))
		d := gtx.Dp(4)
		paint.FillShape(gtx.Ops, r.l.colour, clip.Ellipse{Min: c.Sub(image.Pt(d, d)), Max: c.Add(image.Pt(d, d))}.Op(gtx.Ops))
	}

	said := make([]tipRow, len(rows))
	for i, r := range rows {
		said[i] = tipRow{r.l.colour, r.l.label, "—"}
		if f := r.s.said(); f != nil {
			said[i].value = r.l.format(*f)
		}
	}
	u.tipBox(gtx, int(at.X), plot.Min.Y+gtx.Dp(4), plot.Max.X, when.Local().Format(timeIn(span)), said)
}

// tipRow is one line of a tooltip: a colour, what it is and its value.
type tipRow struct {
	colour      color.NRGBA
	name, value string
}

// tipBox draws a tooltip beside x, on its left when right leaves no room.
func (u *ui) tipBox(gtx C, x, y, right int, title string, rows []tipRow) {
	lineH := gtx.Dp(17)
	boxW := gtx.Dp(230)
	bx := x + gtx.Dp(14)
	if bx+boxW > right {
		bx = x - gtx.Dp(14) - boxW
	}
	rr := clip.UniformRRect(image.Rect(bx, y, bx+boxW, y+gtx.Dp(10)+lineH*(len(rows)+1)), gtx.Dp(4))
	paint.FillShape(gtx.Ops, alpha(u.th.C.Bg, 0xf0), rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	pad, sw := gtx.Dp(8), gtx.Dp(8)
	u.labelAt(gtx, bx+pad, y+gtx.Dp(5), boxW-2*pad, 11, u.th.C.Muted, title, font.Normal, text.Start)
	for i, r := range rows {
		y := y + gtx.Dp(5) + lineH*(i+1)
		paint.FillShape(gtx.Ops, r.colour, clip.Rect{Min: image.Pt(bx+pad, y+gtx.Dp(4)), Max: image.Pt(bx+pad+sw, y+gtx.Dp(4)+sw)}.Op())
		u.labelAt(gtx, bx+pad+sw+gtx.Dp(6), y, boxW*55/100, 11, u.th.C.Text, r.name, font.Normal, text.Start)
		u.labelAt(gtx, bx+boxW*45/100, y, boxW*55/100-pad, 11, u.th.C.Text, r.value, font.Bold, text.End)
	}
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// niceRange widens [lo, hi] to steps of 1, 2 or 5 times a power of ten.
func niceRange(lo, hi float64, ticks int) (float64, float64, float64) {
	if hi <= lo {
		hi = lo + 1
	}
	raw := (hi - lo) / float64(ticks)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	step := mag
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*mag >= raw {
			step = m * mag
			break
		}
	}
	return math.Floor(lo/step) * step, math.Ceil(hi/step) * step, step
}

// timeIn is how a time is written within a span: its day once there are
// several.
func timeIn(span time.Duration) string {
	if span > 24*time.Hour {
		return "02/01 15:04"
	}
	return "15:04:05"
}

// colour is a band's: red for the one that alerts, orange for the first level.
func (b plotBand) colour(c kit.Colours) color.NRGBA {
	if b.warn {
		return c.Warn
	}
	return c.Bad
}

// spread says whether the lowest and the highest of a step are drawn: they say
// nothing of a curve that stands on another, and a bar has no room for them.
func (s plotSpec) spread() bool { return !s.stacked && s.style != preset.StyleBars }

// drawLine draws one line, broken where a reading is missing: what is under
// it, filled down to its base, the lowest and highest of its steps, then the
// line. A reading alone between two breaks is a dot, or it would not be drawn.
func drawLine(gtx C, plot image.Rectangle, l line, spec plotSpec, t0, t1 time.Time, xOf func(time.Time) float32, yOf func(int, float64) float32) {
	type at struct {
		x, y, lo, hi, base float32
		spread             bool
	}
	var runs [][]at
	var run []at
	lo, hi := visible(l.points, t0, t1)
	for _, p := range l.points[lo:hi] {
		if p.v == nil || (spec.log && *p.v <= 0) {
			if len(run) > 0 {
				runs = append(runs, run)
			}
			run = nil
			continue
		}
		a := at{x: xOf(p.at), y: yOf(l.axis, *p.v), base: float32(plot.Max.Y)}
		if spec.stacked {
			a.base = yOf(l.axis, p.base)
		}
		a.lo, a.hi = a.y, a.y
		if spec.spread() && p.lo != nil && p.hi != nil && (!spec.log || *p.lo > 0) {
			a.lo, a.hi, a.spread = yOf(l.axis, *p.lo), yOf(l.axis, *p.hi), true
		}
		run = append(run, a)
	}
	if len(run) > 0 {
		runs = append(runs, run)
	}
	// A shape between two edges, each a height of the points. Two paths cannot
	// be recorded at once on one op list, so they come one after the other.
	between := func(col color.NRGBA, upper, lower func(at) float32) {
		var area clip.Path
		area.Begin(gtx.Ops)
		for _, r := range runs {
			area.MoveTo(f32.Pt(r[0].x, lower(r[0])))
			for _, pt := range r {
				area.LineTo(f32.Pt(pt.x, upper(pt)))
			}
			for i := len(r) - 1; i >= 0; i-- {
				area.LineTo(f32.Pt(r[i].x, lower(r[i])))
			}
			area.Close()
		}
		paint.FillShape(gtx.Ops, col, clip.Outline{Path: area.End()}.Op())
	}
	spread := false
	for _, r := range runs {
		for _, pt := range r {
			spread = spread || pt.spread
		}
	}
	if spec.style != preset.StyleLine {
		wash := uint8(0x22)
		if spec.stacked {
			wash = 0x66
		}
		between(alpha(l.colour, wash), func(p at) float32 { return p.y }, func(p at) float32 { return p.base })
	}
	if spread {
		between(alpha(l.colour, 0x33), func(p at) float32 { return p.hi }, func(p at) float32 { return p.lo })
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	for _, r := range runs {
		path.MoveTo(f32.Pt(r[0].x, r[0].y))
		for _, pt := range r[1:] {
			path.LineTo(f32.Pt(pt.x, pt.y))
		}
	}
	paint.FillShape(gtx.Ops, l.colour, clip.Stroke{Path: path.End(), Width: float32(gtx.Dp(1)) * 1.6}.Op())
	for _, r := range runs {
		if len(r) == 1 {
			d := gtx.Dp(2)
			c := image.Pt(int(r[0].x), int(r[0].y))
			paint.FillShape(gtx.Ops, l.colour, clip.Ellipse{Min: c.Sub(image.Pt(d, d)), Max: c.Add(image.Pt(d, d))}.Op(gtx.Ops))
		}
	}
}

// drawBars draws the lines as bars of spec.bar, side by side, or on one
// another when they are stacked.
func drawBars(gtx C, plot image.Rectangle, lines []line, spec plotSpec, t0, t1 time.Time, xOf func(time.Time) float32, yOf func(int, float64) float32) {
	if len(lines) == 0 || spec.bar <= 0 {
		return
	}
	width := xOf(t0.Add(spec.bar)) - xOf(t0)
	gap := min(width/5, float32(gtx.Dp(6)))
	each := width - gap
	if !spec.stacked {
		each /= float32(len(lines))
	}
	for i, l := range lines {
		lo, hi := visible(l.points, t0, t1)
		var p clip.Path
		p.Begin(gtx.Ops)
		for _, s := range l.points[lo:hi] {
			if s.v == nil || (spec.log && *s.v <= 0) {
				continue
			}
			left := xOf(s.at) - width/2 + gap/2
			if !spec.stacked {
				left += float32(i) * each
			}
			// A bar is a pixel wide at least, or a month of hours is nothing.
			right := left + max(each, 1)
			top, bottom := yOf(l.axis, *s.v), min(yOf(l.axis, s.base), float32(plot.Max.Y))
			if spec.log {
				bottom = float32(plot.Max.Y)
			}
			if bottom-top < 1 && bottom >= top {
				top = bottom - 1 // zero is a reading
			}
			p.MoveTo(f32.Pt(left, bottom))
			p.LineTo(f32.Pt(left, top))
			p.LineTo(f32.Pt(right, top))
			p.LineTo(f32.Pt(right, bottom))
			p.Close()
		}
		paint.FillShape(gtx.Ops, alpha(l.colour, 0xd8), clip.Outline{Path: p.End()}.Op())
	}
}
