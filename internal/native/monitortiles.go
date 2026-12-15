package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
)

// The statistics a tile can show, in the picker's order, and those it shows
// at first: seriesStats.js's STAT_KEYS and DEFAULT_STATS.
var (
	statKeys     = []string{"last", "avg", "min", "max", "p95", "stddev", "count", "errors"}
	defaultStats = []string{"last", "avg", "min", "max"}
)

// statKeyOf is a statistic's message, written out for keys_test.
var statKeyOf = map[string]string{
	"last": "monitor.stat.last", "avg": "monitor.stat.avg", "min": "monitor.stat.min", "max": "monitor.stat.max",
	"p95": "monitor.stat.p95", "stddev": "monitor.stat.stddev", "count": "monitor.stat.count", "errors": "monitor.stat.errors",
}

// sparkPoints is how many readings a tile's sparkline draws.
const sparkPoints = 40

// seriesStats is computeStats over one series: what was read, and how many
// readings failed.
type seriesStats struct {
	values map[string]*float64
}

// statsOf computes the statistics of ps in a mode, as computeStats does.
func statsOf(ps []point, mode int) seriesStats {
	var vals []float64
	errors := 0
	for _, p := range ps {
		if p.err != "" || p.value == nil {
			errors++
		}
		if v := fieldOf(p, mode); v != nil && !math.IsNaN(*v) && (p.err == "" || mode == modeLatency) {
			vals = append(vals, *v)
		}
	}
	out := seriesStats{values: map[string]*float64{}}
	n, e := float64(len(vals)), float64(errors)
	out.values["count"], out.values["errors"] = &n, &e
	if len(vals) == 0 {
		return out
	}
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	avg := sum / n
	variance := 0.0
	for _, v := range vals {
		variance += (v - avg) * (v - avg)
	}
	sd := math.Sqrt(variance / n)
	p95 := percentile(sorted, 0.95)
	last, lo, hi := vals[len(vals)-1], sorted[0], sorted[len(sorted)-1]
	out.values["last"], out.values["avg"], out.values["min"], out.values["max"] = &last, &avg, &lo, &hi
	out.values["p95"], out.values["stddev"] = &p95, &sd
	return out
}

// percentile interpolates linearly over sorted values.
func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := float64(len(sorted)-1) * p
	lo, hi := int(math.Floor(idx)), int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	return sorted[lo] + (sorted[hi]-sorted[lo])*(idx-float64(lo))
}

// classify is thresholdAlerts.js's: a value below the band's minimum or
// above its maximum, when the band is armed.
func classify(v *float64, th *storage.Thresholds) bool {
	if th == nil || !th.AlertEnabled || v == nil || math.IsNaN(*v) {
		return false
	}
	return (th.Min != nil && *v < *th.Min) || (th.Max != nil && *v > *th.Max)
}

// tileRow is one OID of a target's tile.
type tileRow struct {
	oid       string
	slot      int
	format    func(float64) string
	stats     seriesStats
	spark     []float64
	trend     float64
	failing   bool
	outOfBand bool
}

type tile struct {
	target string
	rows   []tileRow
}

// tilesOf builds MetricTiles' tiles: one per target, one row per OID it
// answered, the series the channels leave and the palette takes.
func (u *ui) tilesOf(s storage.Session, c *sessionCard, byOID map[string][]point, oids []string, stacked bool) []tile {
	mode := c.mode.Selected
	plan := seriesPlan(s, byOID, oids, stacked)
	slotOf := map[string]planned{}
	for _, it := range plan {
		slotOf[it.key()] = it
	}
	var targets []string
	seen := map[string]bool{}
	for _, oid := range oids {
		for _, p := range byOID[oid] {
			if !seen[p.target] {
				seen[p.target] = true
				targets = append(targets, p.target)
			}
		}
	}
	var t0, t1 time.Time
	if !c.scopeAll {
		if v := c.firstLive(); v != nil && v.st.span > 0 {
			t0, t1 = v.st.t0, v.st.t0.Add(v.st.span)
		}
	}
	var out []tile
	for _, target := range targets {
		t := tile{target: target}
		for _, oid := range oids {
			it, ok := slotOf[target+"|"+oid]
			if !ok || it.capped || c.hidden[it.key()] {
				continue
			}
			var series []point
			for _, p := range byOID[oid] {
				if p.target == target {
					series = append(series, p)
				}
			}
			if len(series) == 0 {
				continue
			}
			inScope := series
			if !t0.IsZero() {
				inScope = nil
				for _, p := range series {
					if !p.at.Before(t0) && !p.at.After(t1) {
						inScope = append(inScope, p)
					}
				}
			}
			var values []float64
			for _, p := range series {
				if v := fieldOf(p, mode); v != nil && (p.err == "" || mode == modeLatency) {
					values = append(values, *v)
				}
			}
			recent := values[max(0, len(values)-sparkPoints):]
			row := tileRow{oid: oid, slot: it.slot, stats: statsOf(inScope, mode), spark: recent}
			if len(recent) >= 4 {
				prior := recent[:len(recent)-1]
				sum := 0.0
				for _, v := range prior {
					sum += v
				}
				if mean := sum / float64(len(prior)); mean != 0 {
					row.trend = (recent[len(recent)-1] - mean) / math.Abs(mean) * 100
				}
			}
			last := series[len(series)-1]
			row.failing = last.err != "" || last.value == nil
			if mode == modeRaw && len(values) > 0 {
				latest := values[len(values)-1]
				row.outOfBand = classify(&latest, s.Thresholds[oid])
			}
			obj, _ := u.names.of(oid)
			_, row.format = u.unitFor(obj, last.typ, mode)
			t.rows = append(t.rows, row)
		}
		if len(t.rows) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// firstLive is the first of the card's live charts drawn, whose window the
// tiles summarise.
func (c *sessionCard) firstLive() *chartView {
	for _, k := range c.liveKeys {
		if v := c.views[k]; v != nil {
			return v
		}
	}
	return nil
}

// statText writes a statistic: a count as a whole number, anything else in
// the series' unit.
func statText(key string, v *float64, format func(float64) string) string {
	if v == nil {
		return "—"
	}
	if key == "count" || key == "errors" {
		return strconv.Itoa(int(math.Round(*v)))
	}
	return format(*v)
}

// metricTiles draws the tiles in a grid of columns at least 360 wide, each
// row of tiles as tall as its tallest, as .tiles' auto-fill grid.
func (u *ui) metricTiles(gtx C, c *sessionCard, tiles []tile, multi bool) D {
	if len(tiles) == 0 {
		return D{}
	}
	gap := gtx.Dp(10)
	W := gtx.Constraints.Max.X
	cols := max(1, (W+gap)/(gtx.Dp(360)+gap))
	w := (W - (cols-1)*gap) / cols
	y := 0
	for start := 0; start < len(tiles); start += cols {
		end := min(start+cols, len(tiles))
		calls := make([]op.CallOp, end-start)
		rowH := 0
		for i := start; i < end; i++ {
			macro := op.Record(gtx.Ops)
			g := gtx
			g.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y)}
			d := layout.Inset{Top: 9, Bottom: 8, Left: 12, Right: 12}.Layout(g, func(gtx C) D { return u.tileBody(gtx, c, tiles[i], multi) })
			calls[i-start] = macro.Stop()
			rowH = max(rowH, d.Size.Y)
		}
		for i := start; i < end; i++ {
			x := (i - start) * (w + gap)
			st := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
			rr := clip.UniformRRect(image.Rectangle{Max: image.Pt(w, rowH)}, gtx.Dp(6))
			paint.FillShape(gtx.Ops, u.th.C.Bg, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, u.th.C.Border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			calls[i-start].Add(gtx.Ops)
			st.Pop()
		}
		y += rowH + gap
	}
	return D{Size: image.Pt(W, y-gap)}
}

// tileBody is a tile: the target over a row per OID, its other statistics
// under each.
func (u *ui) tileBody(gtx C, c *sessionCard, t tile, multi bool) D {
	th, tr := u.th, u.tr
	col := th.C
	dark := u.m.dark()
	labels := targetLabels(u.monitor.book)
	hero := "last"
	if len(c.statSel) > 0 {
		hero = c.statSel[0]
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 4}.Layout(gtx, th.Label(12, col.Text, u.anon.shownTarget(labels, t.target)).Bold().Layout)
		}),
	}
	for _, r := range t.rows {
		r := r
		children = append(children, layout.Rigid(func(gtx C) D {
			heroCol := col.Text
			if r.failing || r.outOfBand {
				heroCol = col.Bad
			}
			swatch := seriesColour(r.slot, dark)
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					sz := gtx.Dp(10)
					paint.FillShape(gtx.Ops, swatch, clip.UniformRRect(image.Rect(0, 0, sz, sz), gtx.Dp(2)).Op(gtx.Ops))
					return D{Size: image.Pt(sz, sz)}
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D {
					if !multi {
						return D{}
					}
					return layout.Inset{Right: 8}.Layout(gtx, th.Code(11, col.OID, u.oidShownFor(r.oid).name).Layout)
				}),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(70)
					return th.Label(15, heroCol, statText(hero, r.stats.values[hero], r.format)).Bold().Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx C) D {
					size := image.Pt(max(gtx.Constraints.Max.X, gtx.Dp(40)), gtx.Dp(18))
					u.sparkline(gtx, r.spark, swatch, size)
					return D{Size: size}
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx C) D { return u.tileState(gtx, r) }),
			)
		}))
		if len(c.statSel) > 1 {
			children = append(children, layout.Rigid(func(gtx C) D {
				var pairs []func(C) D
				for _, k := range c.statSel[1:] {
					k := k
					pairs = append(pairs, func(gtx C) D {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(th.Label(11, col.Muted, tr.T(statKeyOf[k])).Layout),
							layout.Rigid(layout.Spacer{Width: 4}.Layout),
							layout.Rigid(th.Label(11, col.TextLight, statText(k, r.stats.values[k], r.format)).Layout),
						)
					})
				}
				return layout.Inset{Left: 18, Bottom: 5, Top: 2}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 12, pairs...) })
			}))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// tileState says how the series is: down, out of its band, rising or
// falling, or stable.
func (u *ui) tileState(gtx C, r tileRow) D {
	th, tr := u.th, u.tr
	c := th.C
	glyph, col, word, weight := "activity", c.Muted, tr.T("monitor.tileStable"), font.Normal
	switch {
	case r.failing:
		glyph, col, word, weight = "x", c.Bad, tr.T("monitor.tileDown"), font.Bold
	case r.outOfBand:
		glyph, col, word, weight = "triangle-alert", c.Bad, tr.T("monitor.tileOutOfRange"), font.Bold
	case math.Abs(r.trend) >= 1:
		glyph, word = "trending-down", strconv.FormatFloat(r.trend, 'f', 0, 64)+" %"
		if r.trend > 0 {
			glyph, word = "trending-up", "+"+word
		}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 11, col) }),
		layout.Rigid(layout.Spacer{Width: 3}.Layout),
		layout.Rigid(func(gtx C) D {
			l := th.Label(11, col, word)
			l.Weight = weight
			return l.Layout(gtx)
		}),
	)
}

// sparkline draws values across size, scaled to their own range.
func (u *ui) sparkline(gtx C, values []float64, col color.NRGBA, size image.Point) {
	if len(values) < 2 {
		return
	}
	lo, hi := slices.Min(values), slices.Max(values)
	span := hi - lo
	if span == 0 {
		span = 1
	}
	step := float32(size.X) / float32(len(values)-1)
	h := float32(size.Y)
	var p clip.Path
	p.Begin(gtx.Ops)
	for i, v := range values {
		pt := f32.Pt(float32(i)*step, h*0.9-float32((v-lo)/span)*h*0.8)
		if i == 0 {
			p.MoveTo(pt)
		} else {
			p.LineTo(pt)
		}
	}
	paint.FillShape(gtx.Ops, alpha(col, 0xd8), clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(1)) * 2}.Op())
}
