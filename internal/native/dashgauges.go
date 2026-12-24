package native

import (
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/preset"
)

// Figures beside others: a gauge, which stands one between two ends, and a
// ranking, which stands many against one another.

// ---- gauge ----

// gaugeEnds are what a gauge goes from and to, in the unit it is written in:
// what the widget says, 0 to 100 for a percentage, else from zero to a round
// figure over everything it has been and the limits it is watched by.
func (u *ui) gaugeEnds(d drawing, r reading, by float64) (float64, float64) {
	lo, hi := 0.0, 0.0
	see := func(v *float64) {
		if v != nil {
			lo, hi = min(lo, *v*by), max(hi, *v*by)
		}
	}
	for _, p := range r.points {
		see(figureOf(p, d.isRate(r)))
	}
	if !d.isRate(r) {
		if t := d.w.Threshold; t != nil {
			see(t.WarnMin)
			see(t.WarnMax)
		}
		if b := d.bandOf(r); b != nil {
			see(b.Min)
			see(b.Max)
		}
	}
	if u.isPercent(d, r) && lo >= 0 && hi <= 100 {
		lo, hi = 0, 100
	} else {
		lo, hi, _ = niceRange(lo, hi, 4)
	}
	if d.view.Min != nil {
		lo = *d.view.Min
	}
	if d.view.Max != nil {
		hi = *d.view.Max
	}
	if hi <= lo {
		hi = lo + 1
	}
	return lo, hi
}

// isPercent says whether a figure is written as a percentage.
func (u *ui) isPercent(d drawing, r reading) bool {
	if d.isRate(r) {
		return false
	}
	obj, _ := u.names.of(r.oid)
	return d.w.Unit == "%" || d.w.Unit == "" && percentRE.MatchString(obj) && !octetRE.MatchString(obj)
}

// writtenBy is what a figure is multiplied by where it is written: octets per
// second are read in bits.
func (u *ui) writtenBy(d drawing, r reading) float64 {
	if obj, _ := u.names.of(r.oid); d.isRate(r) && octetRE.MatchString(obj) {
		return 8
	}
	return 1
}

// gaugeSizes are how large a gauge is: across an arc, or down a bar's line.
var gaugeSizes = map[string]struct {
	arc, line, bar unit.Dp
	figure, name   unit.Sp
}{
	preset.SizeSmall: {104, 34, 7, 16, 10}, preset.SizeNormal: {150, 42, 10, 23, 11}, preset.SizeLarge: {230, 60, 16, 36, 13}}

// arcRest is what an arc leaves open at the bottom, arcTall how high the rest
// is to its width, with the thickness of its ends, and endsH the line under it
// where its scale is written.
const (
	arcRest = math.Pi * 2 / 3
	arcTall = 0.8
	endsH   = unit.Dp(13)
)

func (u *ui) gaugesPer(gtx C, d drawing, width int) (per, w int) {
	gap := gtx.Dp(gridGap)
	w = gtx.Dp(gaugeSizes[d.view.Size].arc)
	// A little smaller when that puts one more on the line.
	per = min(max(1, (width+gap)/(w*4/5+gap)), max(1, len(d.readings)))
	return per, min(w, (width-(per-1)*gap)/per)
}

func (u *ui) gaugesHeight(gtx C, d drawing, width int) int {
	size := gaugeSizes[d.view.Size]
	if d.view.Shape == preset.GaugeBar {
		return len(d.readings) * gtx.Dp(size.line)
	}
	per, w := u.gaugesPer(gtx, d, width)
	rows := (len(d.readings) + per - 1) / per
	return rows * u.arcHeight(gtx, w)
}

func (u *ui) gauges(gtx C, d drawing) {
	width := gtx.Constraints.Max.X
	size := gaugeSizes[d.view.Size]
	if d.view.Shape == preset.GaugeBar {
		for i, r := range d.readings {
			u.gaugeBar(gtx, d, r, image.Rect(0, i*gtx.Dp(size.line), width, (i+1)*gtx.Dp(size.line)))
		}
		return
	}
	per, w := u.gaugesPer(gtx, d, width)
	h := u.arcHeight(gtx, w)
	for i, r := range d.readings {
		// Spread over the width, the last row as the others are.
		cell := width / per
		x := i%per*cell + (cell-w)/2
		u.gaugeArc(gtx, d, r, image.Pt(x, i/per*h), w)
	}
}

// arcHeight is an arc's with its scale and its name under it.
func (u *ui) arcHeight(gtx C, w int) int { return int(float64(w)*arcTall) + gtx.Dp(endsH+refH) }

// zone is a part of a gauge past a limit.
type zone struct {
	from, to float64
	colour   color.NRGBA
}

// zones are where a figure is past the first level and out of the band.
func (u *ui) zones(d drawing, r reading, lo, hi float64) []zone {
	if d.isRate(r) {
		return nil // the limits are the counter's, and the figure its rate
	}
	c := u.th.C
	var warnMin, warnMax, minimum, maximum *float64
	if t := d.w.Threshold; t != nil {
		warnMin, warnMax = t.WarnMin, t.WarnMax
	}
	if b := d.bandOf(r); b != nil {
		minimum, maximum = b.Min, b.Max
	}
	var out []zone
	add := func(from, to float64, col color.NRGBA) {
		if from, to = max(from, lo), min(to, hi); to > from {
			out = append(out, zone{from, to, col})
		}
	}
	if warnMin != nil {
		from := lo
		if minimum != nil {
			from = *minimum
		}
		add(from, *warnMin, c.Warn)
	}
	if minimum != nil {
		add(lo, *minimum, c.Bad)
	}
	if warnMax != nil {
		to := hi
		if maximum != nil {
			to = *maximum
		}
		add(*warnMax, to, c.Warn)
	}
	if maximum != nil {
		add(*maximum, hi, c.Bad)
	}
	return out
}

// gaugeFigure is a gauge's figure: how far along it is, in what colour, and
// how it is written.
func (u *ui) gaugeFigure(d drawing, r reading, lo, hi, by float64) (part float64, fill color.NRGBA, shown figureShown) {
	shown = u.figureOf(d, r)
	fill = u.th.C.Accent
	p := r.latest()
	if p == nil {
		return 0, fill, shown
	}
	v := figureOf(*p, d.isRate(r))
	if v == nil {
		return 0, fill, shown
	}
	if shown.colour != u.th.C.Text {
		fill = shown.colour
	}
	return min(1, max(0, (*v*by-lo)/(hi-lo))), fill, shown
}

func (u *ui) gaugeArc(gtx C, d drawing, r reading, at image.Point, w int) {
	defer op.Offset(at).Push(gtx.Ops).Pop()
	c := u.th.C
	size := gaugeSizes[d.view.Size]
	by := u.writtenBy(d, r)
	lo, hi := u.gaugeEnds(d, r, by)
	part, fill, shown := u.gaugeFigure(d, r, lo, hi, by)

	thick := float32(w) / 10
	centre := f32.Pt(float32(w)/2, float32(w)/2)
	angle := func(part float64) float64 { return math.Pi/2 + arcRest/2 + part*(2*math.Pi-arcRest) }
	arc := func(from, to float64, radius, thick float32, col color.NRGBA) {
		if to <= from {
			return
		}
		var p clip.Path
		p.Begin(gtx.Ops)
		steps := max(2, int(math.Ceil((to-from)*72)))
		for i := range steps + 1 {
			a := angle(from + (to-from)*float64(i)/float64(steps))
			pt := centre.Add(f32.Pt(radius*float32(math.Cos(a)), radius*float32(math.Sin(a))))
			if i == 0 {
				p.MoveTo(pt)
			} else {
				p.LineTo(pt)
			}
		}
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: thick}.Op())
	}
	zones := u.zones(d, r, lo, hi)
	rim := float32(gtx.Dp(3))
	radius := float32(w)/2 - thick/2
	if len(zones) > 0 {
		for _, z := range zones {
			arc((z.from-lo)/(hi-lo), (z.to-lo)/(hi-lo), float32(w)/2-rim/2, rim, z.colour)
		}
		radius -= rim + float32(gtx.Dp(2))
	}
	arc(0, 1, radius, thick, c.Cell)
	arc(0, part, radius, thick, fill)

	inner := int(2*radius - thick - float32(gtx.Dp(8)))
	u.fitted(gtx, image.Pt(w/2-inner/2, w/2-gtx.Sp(size.figure)*8/10), inner, size.figure, shown.colour, shown.text)
	// The ends, under the arc's own.
	foot := int(float64(w) * arcTall)
	u.labelAt(gtx, 0, foot, w*38/100, 9, c.Dimmed, u.endText(shown, lo, by), font.Normal, text.Middle)
	u.labelAt(gtx, w-w*38/100, foot, w*38/100, 9, c.Dimmed, u.endText(shown, hi, by), font.Normal, text.Middle)
	if name := u.gaugeName(d, r); name != "" {
		u.labelAt(gtx, 0, foot+gtx.Dp(endsH), w, size.name, c.TextLight, name, font.Normal, text.Middle)
	}
}

// endText is an end as the figure is written.
func (u *ui) endText(shown figureShown, v, by float64) string { return shown.format(v / by) }

// gaugeName is what a gauge is of, unless the card's title says it.
func (u *ui) gaugeName(d drawing, r reading) string {
	if !d.several && len(d.readings) == 1 && refHeight(r) == 0 {
		return ""
	}
	return u.nameOf(d, r)
}

// fitted draws a figure in the middle of width, smaller when it does not fit:
// one cut short is another figure.
func (u *ui) fitted(gtx C, at image.Point, width int, size unit.Sp, col color.NRGBA, s string) {
	for ; size > 9; size-- {
		m := op.Record(gtx.Ops)
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(1<<15, gtx.Dp(400))}
		w := u.label(g, size, col, s, font.Bold, text.Start).Size.X
		m.Stop()
		if w <= width {
			break
		}
		at.Y += gtx.Sp(1) * 6 / 10
	}
	u.labelAt(gtx, at.X, at.Y, width, size, col, s, font.Bold, text.Middle)
}

func (u *ui) gaugeBar(gtx C, d drawing, r reading, box image.Rectangle) {
	c := u.th.C
	size := gaugeSizes[d.view.Size]
	by := u.writtenBy(d, r)
	lo, hi := u.gaugeEnds(d, r, by)
	part, fill, shown := u.gaugeFigure(d, r, lo, hi, by)
	width := box.Dx()
	row := size.figure * 7 / 10
	dims := u.labelAt(gtx, width/2, box.Min.Y, width-width/2, row, shown.colour, shown.text, font.Bold, text.End)
	name := u.gaugeName(d, r)
	if name == "" {
		name = u.endText(shown, lo, by) + " – " + u.endText(shown, hi, by)
	}
	base := box.Min.Y + dims.Size.Y - gtx.Sp(size.name)*14/10
	u.labelAt(gtx, 0, base, width/2-gtx.Dp(6), size.name, c.TextLight, name, font.Normal, text.Start)
	y := box.Min.Y + dims.Size.Y + gtx.Dp(3)
	bar := image.Rect(0, y, width, y+gtx.Dp(size.bar))
	u.bar(gtx, bar, part, fill)
	for _, z := range u.zones(d, r, lo, hi) {
		at := func(v float64) int { return int(math.Round((v - lo) / (hi - lo) * float64(width))) }
		kit.Fill(gtx, z.colour, image.Rect(at(z.from), bar.Max.Y+gtx.Dp(2), at(z.to), bar.Max.Y+gtx.Dp(4)), 0)
	}
}

// bar draws how much of a line something fills.
func (u *ui) bar(gtx C, r image.Rectangle, part float64, col color.NRGBA) {
	round := min(r.Dy()/2, gtx.Dp(3))
	kit.Fill(gtx, u.th.C.Cell, r, round)
	if w := int(math.Round(part * float64(r.Dx()))); w > 0 {
		kit.Fill(gtx, col, image.Rect(r.Min.X, r.Min.Y, r.Min.X+max(w, 2*round), r.Max.Y), round)
	}
}

// ---- ranking ----

// ranked is one line of a ranking.
type ranked struct {
	name   string
	v      float64
	text   string
	colour color.NRGBA
}

// rankSizes are how high a ranking's line is.
var rankSizes = map[string]struct {
	line, bar unit.Dp
	text      unit.Sp
}{preset.SizeSmall: {18, 6, 11}, preset.SizeNormal: {24, 8, 12}, preset.SizeLarge: {34, 14, 15}}

// byNames say what a ranking is made by, written out for keys_test.
var byNames = map[string]string{
	preset.ByLast: "native.dash.byLast", preset.StatAvg: "native.dash.byAvg", preset.StatMax: "native.dash.byMax", preset.StatP95: "native.dash.byP95",
}

// rankedOf are a ranking's lines, the first Top of them, out of how many that
// have a figure, and what the longest bar stands for.
func (u *ui) rankedOf(d drawing) (rows []ranked, of int, full float64) {
	percent := len(d.readings) > 0
	for _, r := range d.readings {
		var v *float64
		if d.view.By == preset.ByLast {
			if p := r.latest(); p != nil {
				v = figureOf(*p, d.isRate(r))
			}
		} else if s := summaryOf(d.samples(r), d.from()); s.n > 0 {
			switch d.view.By {
			case preset.StatMax:
				v = &s.hi
			case preset.StatP95:
				v = &s.p95
			default:
				v = &s.avg
			}
		}
		if v == nil {
			continue
		}
		row := ranked{name: u.lineName(d, r), v: *v, text: u.formatOf(d, r)(*v), colour: u.th.C.Accent}
		if !d.isRate(r) {
			if level := levelOf(v, d.bandOf(r), d.w.Threshold); level != kit.StateValue {
				row.colour = u.th.C.Kind(level)
			}
		}
		percent = percent && u.isPercent(d, r) && *v <= 100
		full = max(full, math.Abs(*v))
		rows = append(rows, row)
	}
	if percent {
		full = 100
	}
	sort.SliceStable(rows, func(i, j int) bool {
		switch {
		case rows[i].v == rows[j].v:
			return kit.NaturalCompare(rows[i].name, rows[j].name) < 0
		case d.view.Sort == preset.SortLowest:
			return rows[i].v < rows[j].v
		}
		return rows[i].v > rows[j].v
	})
	of = len(rows)
	return rows[:min(d.view.Top, len(rows))], of, full
}

// lineName is what a line of its own is called: the port, short, after its
// device when there are several.
func (u *ui) lineName(d drawing, r reading) string {
	name := discovered(*r.widget, r.oid)
	switch {
	case d.several && len(r.widget.OIDs) == 1:
		return u.deviceOf(r) // the widget's title says the rest
	case name == "":
		name = u.names.label(*r.widget, r.oid)
	default:
		name = shortPort(name)
	}
	if d.several {
		return u.deviceOf(r) + " · " + name
	}
	return name
}

func (u *ui) rankingHeight(gtx C, d drawing) int {
	return max(1, min(d.view.Top, len(d.readings)))*gtx.Dp(rankSizes[d.view.Size].line) + gtx.Dp(noteH)
}

func (u *ui) ranking(gtx C, d drawing) {
	c := u.th.C
	width := gtx.Constraints.Max.X
	size := rankSizes[d.view.Size]
	rows, of, full := u.rankedOf(d)
	if len(rows) == 0 {
		u.labelAt(gtx, 0, 0, width, 12, c.Muted, "—", font.Normal, text.Start)
		return
	}
	// The names and the figures take the room they need, the bars the rest.
	names, figures := 0, 0
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(width*45/100, gtx.Dp(100))}
	for _, r := range rows {
		names = max(names, u.label(g, size.text, c.Text, r.name, font.Normal, text.Start).Size.X)
		figures = max(figures, u.label(g, size.text, c.Text, r.text, font.Bold, text.Start).Size.X)
	}
	m.Stop()
	line, bar := gtx.Dp(size.line), gtx.Dp(size.bar)
	left, right := names+gtx.Dp(12), width-figures-gtx.Dp(12)
	for i, r := range rows {
		y := i * line
		top := y + (line-gtx.Sp(size.text)*13/10)/2
		u.labelAt(gtx, 0, top, names, size.text, c.TextLight, r.name, font.Normal, text.Start)
		col := c.Text
		if r.colour != c.Accent {
			col = r.colour
		}
		u.labelAt(gtx, right, top, width-right, size.text, col, r.text, font.Bold, text.End)
		if right-left > gtx.Dp(20) && full > 0 {
			u.bar(gtx, image.Rect(left, y+(line-bar)/2, right, y+(line-bar)/2+bar), min(1, math.Abs(r.v)/full), r.colour)
		}
	}
	note := []string{u.tr.T(byNames[d.view.By])}
	if d.view.By != preset.ByLast {
		note = append(note, u.periodText(d.period))
	}
	if of > len(rows) {
		note = slices.Insert(note, 0, u.tr.T("native.dash.rankOf", "shown", len(rows), "count", of))
	}
	u.labelAt(gtx, 0, len(rows)*line+gtx.Dp(3), width, 11, c.Dimmed, strings.Join(note, " · "), font.Normal, text.Start)
}
