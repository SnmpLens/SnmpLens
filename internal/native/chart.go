package native

import (
	"image"
	"image/color"
	"math"
	"sort"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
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

// chartWindow is how much time a chart shows.
const chartWindow = 5 * time.Minute

// chartState is what a chart remembers between frames: where the pointer is.
type chartState struct {
	hover   bool
	pointer f32.Point
}

func layoutPt(p image.Point) f32.Point { return f32.Pt(float32(p.X), float32(p.Y)) }

type sample struct {
	at time.Time
	v  *float64
}

type line struct {
	label  string
	colour color.NRGBA
	format func(float64) string
	points []sample
}

// chart draws a widget's OIDs as lines over the last chartWindow: a counter as
// its rate, anything else as its value, the bands the session holds as dashed
// lines, and what the pointer is over in a tooltip.
func (u *ui) chart(gtx C, st *chartState, w preset.Widget, s storage.Session, series map[string][]point) {
	var lines []line
	for i, oid := range w.OIDs {
		ps := series[oid]
		asRate := len(ps) > 0 && isCounter(ps[len(ps)-1].typ)
		obj, _ := u.names.of(oid)
		typ := ""
		if len(ps) > 0 {
			typ = ps[len(ps)-1].typ
		}
		l := line{label: u.names.label(w, oid), colour: palette[i%len(palette)], format: formatter(obj, typ, w.Unit, asRate)}
		for _, p := range ps {
			v := p.value
			if asRate {
				v = p.rate
			}
			if p.err != "" {
				v = nil
			}
			l.points = append(l.points, sample{p.at, v})
		}
		lines = append(lines, l)
	}
	var bands []*storage.Thresholds
	for _, oid := range w.OIDs {
		if th := s.Thresholds[oid]; th != nil {
			bands = append(bands, th)
		}
	}
	u.plot(gtx, st, lines, bands, chartWindow)
}

// plot draws lines over at most window, ending at the newest reading: a
// missing reading breaks a line, the bands are dashed, and what the pointer
// is over is listed in a tooltip.
func (u *ui) plot(gtx C, st *chartState, lines []line, bands []*storage.Thresholds, window time.Duration) {
	size := gtx.Constraints.Max

	// Pointer first, so this frame draws where it is now.
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: st, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			switch e.Kind {
			case pointer.Enter, pointer.Move:
				st.hover, st.pointer = true, e.Position
			case pointer.Leave, pointer.Cancel:
				st.hover = false
			}
		}
	}

	var newest time.Time
	for _, l := range lines {
		if n := len(l.points); n > 0 && l.points[n-1].at.After(newest) {
			newest = l.points[n-1].at
		}
	}
	if newest.IsZero() {
		newest = time.Now()
	}
	// The window is the readings' span, from a minute to chartWindow: a
	// fixed five minutes drew the first seconds as a sliver at the right.
	oldest := newest
	for _, l := range lines {
		if len(l.points) > 0 && l.points[0].at.Before(oldest) {
			oldest = l.points[0].at
		}
	}
	span := min(max(newest.Sub(oldest), time.Minute), window)
	t1 := newest
	t0 := t1.Add(-span)

	// The legend on top, wrapped onto more lines when it does not fit. Each
	// label is laid out once into a macro, measured, then placed.
	lineH := gtx.Dp(18)
	x, y := 0, 0
	for _, l := range lines {
		sw := gtx.Dp(10)
		macro := op.Record(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(260), lineH)}
		d := u.label(g, 11, u.th.C.Text, l.label, font.Normal, text.Start)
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
	legendH := y + lineH

	plot := image.Rect(gtx.Dp(64), legendH+gtx.Dp(6), size.X-gtx.Dp(6), size.Y-gtx.Dp(18))
	if plot.Dx() < 10 || plot.Dy() < 10 {
		return
	}

	// The vertical range: every visible value and every band.
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, l := range lines {
		for _, p := range l.points {
			if p.v != nil && !p.at.Before(t0) {
				lo, hi = math.Min(lo, *p.v), math.Max(hi, *p.v)
			}
		}
	}
	for _, th := range bands {
		for _, b := range []*float64{th.Min, th.Max} {
			if b != nil {
				lo, hi = math.Min(lo, *b), math.Max(hi, *b)
			}
		}
	}
	if math.IsInf(lo, 0) {
		lo, hi = 0, 1
	}
	if lo > 0 {
		lo = 0
	}
	ymin, ymax, step := niceRange(lo, hi, 4)
	format := func(v float64) string { return trim(v) }
	if len(lines) > 0 {
		format = lines[0].format
	}

	xOf := func(t time.Time) float32 {
		return float32(plot.Min.X) + float32(t.Sub(t0))/float32(span)*float32(plot.Dx())
	}
	yOf := func(v float64) float32 {
		return float32(plot.Max.Y) - float32((v-ymin)/(ymax-ymin))*float32(plot.Dy())
	}

	// Horizontal grid and its labels.
	for v := ymin; v <= ymax+step/2; v += step {
		y := int(yOf(v))
		paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Min: image.Pt(plot.Min.X, y), Max: image.Pt(plot.Max.X, y+1)}.Op())
		u.labelAt(gtx, 0, y-gtx.Sp(10)/2-gtx.Dp(2), plot.Min.X-gtx.Dp(6), 10, u.th.C.Muted, format(v), font.Normal, text.End)
	}
	// The time along the bottom.
	tick, layoutFmt := time.Minute, "15:04"
	if span < 3*time.Minute {
		tick, layoutFmt = 15*time.Second, "15:04:05"
	}
	for t := t0.Truncate(tick).Add(tick); t.Before(t1); t = t.Add(tick) {
		xx := int(xOf(t))
		paint.FillShape(gtx.Ops, kit.Mix(u.th.C.Border, u.th.C.Card, 0.6), clip.Rect{Min: image.Pt(xx, plot.Min.Y), Max: image.Pt(xx+1, plot.Max.Y)}.Op())
		bw := gtx.Dp(50)
		u.labelAt(gtx, xx-bw/2, plot.Max.Y+gtx.Dp(3), bw, 10, u.th.C.Muted, t.Local().Format(layoutFmt), font.Normal, text.Middle)
	}

	// The lines, clipped to the plot; a missing reading breaks the line.
	clipStack := clip.Rect(plot).Push(gtx.Ops)
	for _, l := range lines {
		// Runs of consecutive readings; a missing one breaks the line.
		var runs [][]f32.Point
		var run []f32.Point
		for _, p := range l.points {
			if p.at.Before(t0.Add(-time.Minute)) {
				continue
			}
			if p.v == nil {
				if len(run) > 0 {
					runs = append(runs, run)
				}
				run = nil
				continue
			}
			run = append(run, f32.Pt(xOf(p.at), yOf(*p.v)))
		}
		if len(run) > 0 {
			runs = append(runs, run)
		}
		// Two paths cannot be recorded at once on one op list: the fill
		// first, then the line over it.
		var area clip.Path
		area.Begin(gtx.Ops)
		bottom := float32(plot.Max.Y)
		for _, r := range runs {
			area.MoveTo(f32.Pt(r[0].X, bottom))
			for _, pt := range r {
				area.LineTo(pt)
			}
			area.LineTo(f32.Pt(r[len(r)-1].X, bottom))
			area.Close()
		}
		paint.FillShape(gtx.Ops, alpha(l.colour, 0x22), clip.Outline{Path: area.End()}.Op())
		var path clip.Path
		path.Begin(gtx.Ops)
		for _, r := range runs {
			path.MoveTo(r[0])
			for _, pt := range r[1:] {
				path.LineTo(pt)
			}
		}
		paint.FillShape(gtx.Ops, l.colour, clip.Stroke{Path: path.End(), Width: float32(gtx.Dp(1)) * 1.6}.Op())
	}
	// The bands, dashed in the warning colour.
	for _, th := range bands {
		for _, b := range []*float64{th.Min, th.Max} {
			if b == nil {
				continue
			}
			y := yOf(*b)
			dash, gap := float32(gtx.Dp(6)), float32(gtx.Dp(4))
			var p clip.Path
			p.Begin(gtx.Ops)
			for xx := float32(plot.Min.X); xx < float32(plot.Max.X); xx += dash + gap {
				p.MoveTo(f32.Pt(xx, y))
				p.LineTo(f32.Pt(min(xx+dash, float32(plot.Max.X)), y))
			}
			paint.FillShape(gtx.Ops, alpha(u.th.C.Warn, 0xc0), clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(1))}.Op())
		}
	}
	clipStack.Pop()

	// The pointer's area is the plot.
	area := clip.Rect(plot).Push(gtx.Ops)
	event.Op(gtx.Ops, st)
	area.Pop()

	if st.hover && len(lines) > 0 {
		// Deferred: drawn after everything else, so a card drawn later does
		// not cover a tooltip that runs past this one's edge.
		macro := op.Record(gtx.Ops)
		u.tooltip(gtx, plot, lines, t0, span, xOf, yOf, st.pointer)
		op.Defer(gtx.Ops, macro.Stop())
	}
}

// tooltip marks the samples nearest the pointer's time and lists them.
func (u *ui) tooltip(gtx C, plot image.Rectangle, lines []line, t0 time.Time, span time.Duration,
	xOf func(time.Time) float32, yOf func(float64) float32, at f32.Point) {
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
		if r.s.v == nil {
			continue
		}
		c := image.Pt(int(x), int(yOf(*r.s.v)))
		d := gtx.Dp(4)
		paint.FillShape(gtx.Ops, r.l.colour, clip.Ellipse{Min: c.Sub(image.Pt(d, d)), Max: c.Add(image.Pt(d, d))}.Op(gtx.Ops))
	}

	lineH := gtx.Dp(17)
	boxW := gtx.Dp(230)
	boxH := gtx.Dp(10) + lineH*(len(rows)+1)
	bx := int(at.X) + gtx.Dp(14)
	if bx+boxW > plot.Max.X {
		bx = int(at.X) - gtx.Dp(14) - boxW
	}
	by := plot.Min.Y + gtx.Dp(4)
	box := image.Rect(bx, by, bx+boxW, by+boxH)
	rr := clip.UniformRRect(box, gtx.Dp(4))
	paint.FillShape(gtx.Ops, alpha(u.th.C.Bg, 0xf0), rr.Op(gtx.Ops))
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
	pad := gtx.Dp(8)
	u.labelAt(gtx, bx+pad, by+gtx.Dp(5), boxW-2*pad, 11, u.th.C.Muted, when.Local().Format("15:04:05"), font.Normal, text.Start)
	for i, r := range rows {
		y := by + gtx.Dp(5) + lineH*(i+1)
		sw := gtx.Dp(8)
		paint.FillShape(gtx.Ops, r.l.colour, clip.Rect{Min: image.Pt(bx+pad, y+gtx.Dp(4)), Max: image.Pt(bx+pad+sw, y+gtx.Dp(4)+sw)}.Op())
		u.labelAt(gtx, bx+pad+sw+gtx.Dp(6), y, boxW*55/100, 11, u.th.C.Text, r.l.label, font.Normal, text.Start)
		v := "—"
		if r.s.v != nil {
			v = r.l.format(*r.s.v)
		}
		u.labelAt(gtx, bx+boxW*45/100, y, boxW*55/100-pad, 11, u.th.C.Text, v, font.Bold, text.End)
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
