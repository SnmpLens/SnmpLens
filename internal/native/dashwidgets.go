package native

import (
	"bytes"
	"image"
	"image/color"
	_ "image/gif"  // the formats pkg/imagegate lets in
	_ "image/jpeg" // as above
	_ "image/png"  // as above
	"math"
	"slices"
	"sort"
	"strconv"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

// levelOf is what a figure is to the limits it is watched by: out of the band
// that raises an incident, past the first level, or neither.
func levelOf(v *float64, band *storage.Thresholds, set *preset.Threshold) kit.State {
	switch {
	case classify(v, band):
		return kit.StateBad
	case v == nil || set == nil:
	case set.WarnMin != nil && *v < *set.WarnMin, set.WarnMax != nil && *v > *set.WarnMax:
		return kit.StateWarn
	}
	return kit.StateValue
}

// bandOf is the band a reading is judged by: the widget's own while it is being
// set, and the session's, which another widget may have given it.
func (d drawing) bandOf(r reading) *storage.Thresholds {
	if own := r.session.Thresholds[r.oid]; own != nil && own.Own && !d.trial {
		return own
	}
	if t := d.w.Threshold; t != nil && t.Bounded() {
		return &storage.Thresholds{Min: t.Min, Max: t.Max, ForSeconds: t.ForSeconds, AlertEnabled: t.Alerts()}
	}
	if d.trial {
		return nil // what the session is watched by is what is being changed
	}
	return r.session.Thresholds[r.oid]
}

// isRate says whether a reading is drawn as its rate: what a rate tile is for,
// and what a counter means wherever a figure is compared to others.
func (d drawing) isRate(r reading) bool {
	switch d.w.Kind {
	case preset.KindRate:
		return true
	case preset.KindChart, preset.KindGauge, preset.KindRanking, preset.KindTable:
		return isCounter(r.typ())
	}
	return false
}

func (r reading) typ() string {
	if n := len(r.points); n > 0 {
		return r.points[n-1].typ
	}
	return ""
}

func (r reading) latest() *point {
	if n := len(r.points); n > 0 {
		return &r.points[n-1]
	}
	return nil
}

func (u *ui) formatOf(d drawing, r reading) func(float64) string {
	obj, _ := u.names.of(r.oid)
	return formatter(obj, r.typ(), d.w.Unit, d.isRate(r), d.view.Decimals)
}

// deviceOf is what a reading's device is called.
func (u *ui) deviceOf(r reading) string {
	return u.anon.shownTarget(targetLabels(u.known.book), r.target)
}

// nameOf is what a reading is called: its own name, after its device's when
// there are several.
func (u *ui) nameOf(d drawing, r reading) string {
	name := u.names.label(*r.widget, r.oid)
	if !d.several {
		return name
	}
	if len(r.widget.OIDs) == 1 && d.w.Kind != preset.KindGrid {
		return u.deviceOf(r) // the widget's title says the rest
	}
	return u.deviceOf(r) + " · " + name
}

// samples are a reading's over what the widget shows.
func (d drawing) samples(r reading) []sample {
	return samplesOf(r, d.isRate(r), d.past(r.session.ID), d.from())
}

// ---- value and rate ----

// figure is how large a tile's figure and rows are.
type figure struct {
	value, row  unit.Sp
	line, spark unit.Dp
}

var figures = map[string]figure{
	preset.SizeSmall:  {value: 19, row: 12, line: 19, spark: 24},
	preset.SizeNormal: {value: 26, row: 13, line: 22, spark: 32},
	preset.SizeLarge:  {value: 42, row: 19, line: 30, spark: 52},
}

const (
	refH  = unit.Dp(18) // what names a figure
	noteH = unit.Dp(18) // a line of small print
)

// valuesHeight is what values needs.
func (u *ui) valuesHeight(gtx C, d drawing, width int) int {
	f := figures[d.view.Size]
	stats := 0
	if len(*d.view.Stats) > 0 {
		// As they will be written: how many fit on a line is the figures'.
		m := op.Record(gtx.Ops)
		for _, r := range d.readings {
			stats += u.statsLine(gtx, 0, width, d, u.figureOf(d, r))
		}
		m.Stop()
	}
	if len(d.readings) == 1 {
		h := gtx.Dp(unit.Dp(f.value)*13/10) + gtx.Dp(refHeight(d.readings[0])) + stats
		if d.view.Spark {
			h += gtx.Dp(f.spark) + gtx.Dp(6)
		}
		return h
	}
	return len(d.readings)*gtx.Dp(f.line) + stats
}

// refHeight is the line under a figure alone that says which reading it is:
// none when that is the card's title over again, as for a computed value the
// preset gave no name.
func refHeight(r reading) unit.Dp {
	if discovered(*r.widget, r.oid) == r.widget.Title {
		return 0
	}
	return refH
}

// figureShown is a tile's figure: the latest reading, how it stands to its
// limits, and what came before when the widget says anything of it.
type figureShown struct {
	text   string
	colour color.NRGBA
	recent []float64
	sum    summary
	format func(float64) string
}

func (u *ui) figureOf(d drawing, r reading) figureShown {
	c := u.th.C
	out := figureShown{text: "—", colour: c.Muted, format: u.formatOf(d, r)}
	if d.looksBack() {
		ss := d.samples(r)
		out.sum = summaryOf(ss, d.from())
		for _, s := range ss {
			if s.v != nil {
				out.recent = append(out.recent, *s.v)
			}
		}
	}
	p := r.latest()
	switch {
	case p == nil || p.absent():
		return out
	case p.err != "":
		out.text, out.colour = p.why(), c.Bad
		return out
	}
	v := figureOf(*p, d.isRate(r))
	if v == nil {
		return out
	}
	out.text, out.colour = out.format(*v), c.Text
	if !d.isRate(r) {
		if level := levelOf(v, d.bandOf(r), d.w.Threshold); level != kit.StateValue {
			out.colour = c.Kind(level)
		}
	}
	return out
}

func (u *ui) values(gtx C, d drawing) {
	width := gtx.Constraints.Max.X
	f := figures[d.view.Size]
	c := u.th.C
	accent := seriesColour(0, u.m.dark())
	if len(d.readings) == 1 {
		r := d.readings[0]
		shown := u.figureOf(d, r)
		dims := u.labelAt(gtx, 0, 0, width, f.value, shown.colour, shown.text, font.Bold, text.Start)
		y := gtx.Dp(unit.Dp(f.value) * 13 / 10)
		if d.view.Trend {
			st := op.Offset(image.Pt(dims.Size.X+gtx.Dp(10), y/2-gtx.Dp(6))).Push(gtx.Ops)
			u.trend(gtx, shown.recent, c.Muted)
			st.Pop()
		}
		if h := refHeight(r); h > 0 {
			u.reference(gtx, 0, y, width, 11, *r.widget, r.oid)
			y += gtx.Dp(h)
		}
		if len(*d.view.Stats) > 0 {
			y += u.statsLine(gtx, y, width, d, shown)
		}
		if h := gtx.Constraints.Max.Y - y - gtx.Dp(4); d.view.Spark && h > gtx.Dp(8) {
			defer op.Offset(image.Pt(0, y+gtx.Dp(4))).Push(gtx.Ops).Pop()
			u.sparkline(gtx, shown.recent, accent, image.Pt(width, min(h, gtx.Dp(f.spark*3/2))))
		}
		return
	}
	// A line each: its name, its curve, how it moves, and the figure. The
	// figure is what is read, so it takes the room it needs and the others
	// share what is left.
	type row struct {
		shown figureShown
		call  op.CallOp
		width int
	}
	rows, widest := make([]row, len(d.readings)), 0
	for i, r := range d.readings {
		g := gtx
		g.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Dp(100))}
		shown := u.figureOf(d, r)
		m := op.Record(gtx.Ops)
		dims := u.label(g, f.row, shown.colour, shown.text, font.Bold, text.Start)
		rows[i] = row{shown, m.Stop(), dims.Size.X}
		widest = max(widest, dims.Size.X)
	}
	y := 0
	for i, r := range d.readings {
		shown := rows[i].shown
		mid := func(sp unit.Sp) int { return y + (gtx.Dp(f.line)-gtx.Sp(sp)*13/10)/2 }
		st := op.Offset(image.Pt(width-rows[i].width, mid(f.row))).Push(gtx.Ops)
		rows[i].call.Add(gtx.Ops)
		st.Pop()
		right := width - widest
		if d.view.Trend {
			m := op.Record(gtx.Ops)
			dims := u.trend(gtx, shown.recent, c.Muted)
			call := m.Stop()
			right -= dims.Size.X + gtx.Dp(8)
			st := op.Offset(image.Pt(right, y+(gtx.Dp(f.line)-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			st.Pop()
		}
		if w := width * 22 / 100; d.view.Spark && right > 2*w {
			h := gtx.Dp(f.line) * 7 / 10
			right -= w + gtx.Dp(8)
			st := op.Offset(image.Pt(right, y+(gtx.Dp(f.line)-h)/2)).Push(gtx.Ops)
			u.sparkline(gtx, shown.recent, accent, image.Pt(w, h))
			st.Pop()
		}
		nameW := max(0, right-gtx.Dp(8))
		if d.several {
			u.labelAt(gtx, 0, mid(12), nameW, 12, c.TextLight, u.nameOf(d, r), font.Normal, text.Start)
		} else {
			u.reference(gtx, 0, mid(11), nameW, 11, *r.widget, r.oid)
		}
		y += gtx.Dp(f.line)
		if len(*d.view.Stats) > 0 {
			y += u.statsLine(gtx, y, width, d, shown)
		}
	}
}

// trend says how far the latest figure is from those before it.
func (u *ui) trend(gtx C, recent []float64, col color.NRGBA) D {
	t := trendOf(recent)
	glyph, word := "activity", ""
	if math.Abs(t) >= 1 {
		glyph, word = "trending-down", strconv.FormatFloat(t, 'f', 0, 64)+" %"
		if t > 0 {
			glyph, word = "trending-up", "+"+word
		}
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(90), gtx.Dp(20))}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 12, col) }),
		layout.Rigid(layout.Spacer{Width: 3}.Layout),
		layout.Rigid(u.th.Label(11, col, word).Layout),
	)
}

// statNames are the statistics a tile can show, written out for keys_test.
var statNames = map[string]string{
	preset.StatAvg: "monitor.stat.avg", preset.StatMin: "monitor.stat.min", preset.StatMax: "monitor.stat.max", preset.StatP95: "monitor.stat.p95",
}

// statsLine writes the statistics asked for at y, and over how long they are:
// an average of nothing said is of nothing known.
func (u *ui) statsLine(gtx C, y, width int, d drawing, shown figureShown) int {
	c := u.th.C
	var parts []func(C) D
	for _, k := range *d.view.Stats {
		v := "—"
		if s := shown.sum; s.n > 0 {
			v = shown.format(map[string]float64{preset.StatAvg: s.avg, preset.StatMin: s.lo, preset.StatMax: s.hi, preset.StatP95: s.p95}[k])
		}
		parts = append(parts, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(u.th.Label(11, c.Muted, u.tr.T(statNames[k])).Layout),
				layout.Rigid(layout.Spacer{Width: 4}.Layout),
				layout.Rigid(u.th.Label(11, c.TextLight, v).Medium().Layout),
			)
		})
	}
	parts = append(parts, u.th.Label(11, c.Dimmed, u.periodText(d.period)).Layout)
	defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Constraints.Max.Y)}
	for i, w := range parts {
		parts[i] = func(gtx C) D { return layout.Inset{Right: 12, Bottom: 3}.Layout(gtx, w) }
	}
	dims := kit.Flow(gtx, 0, parts...)
	return max(dims.Size.Y, gtx.Dp(noteH))
}

// ---- status and grid ----

// cellSize is how large a cell and what it says are.
type cellSize struct {
	w, h       unit.Dp
	name, word unit.Sp
}

var (
	gridSizes = map[string]cellSize{
		preset.SizeSmall: {54, 32, 9, 10}, preset.SizeNormal: {66, 40, 10, 12}, preset.SizeLarge: {112, 58, 12, 18}}
	statusSizes = map[string]cellSize{
		preset.SizeSmall: {0, 40, 10, 14}, preset.SizeNormal: {0, 52, 10, 18}, preset.SizeLarge: {0, 78, 12, 30}}
)

// cellShown is one cell: what it is about, what it says and how it is.
type cellShown struct {
	name, word string
	kind       kit.State
	value      *float64
}

// cellBlock is a device's cells. One device has one block with no name on it:
// an address over a single wall is a label for something with no alternative.
type cellBlock struct {
	device string
	cells  []cellShown
}

// well says whether a cell has nothing to say to whoever looks for problems.
func (c cellShown) well() bool {
	return c.kind != kit.StateBad && c.kind != kit.StateFailed && c.kind != kit.StateWarn
}

// blocks are the cells of a widget, by device, in the order it asks for.
func (u *ui) blocks(d drawing) []cellBlock {
	var out []cellBlock
	var of *storage.Session
	for _, r := range d.readings {
		if r.session != of {
			of = r.session
			b := cellBlock{}
			if d.several {
				b.device = u.deviceOf(r)
			}
			out = append(out, b)
		}
		c := cellShown{}
		c.word, c.kind = cellOf(r.latest(), d.w, d.bandOf(r), d.view.Decimals)
		if d.w.Kind == preset.KindGrid {
			c.name = cmpOr(shortPort(r.widget.OIDLabels[r.oid]), instanceOf(r.oid))
		} else {
			c.name = u.names.label(*r.widget, r.oid)
		}
		if p := r.latest(); p != nil && p.err == "" {
			c.value = p.value
		}
		b := &out[len(out)-1]
		b.cells = append(b.cells, c)
	}
	for i := range out {
		if d.view.Problems {
			out[i].cells = slices.DeleteFunc(out[i].cells, cellShown.well)
		}
		sortCells(out[i].cells, d.view.Sort)
	}
	return out
}

// badness orders the states from the worst: what is down, what does not
// answer, what is getting there, then the rest.
var badness = map[kit.State]int{kit.StateBad: 0, kit.StateFailed: 1, kit.StateWarn: 2, kit.StateValue: 3, kit.StateGood: 4, kit.StateUnknown: 5}

func sortCells(cells []cellShown, by string) {
	switch by {
	case preset.SortName:
		sort.SliceStable(cells, func(i, j int) bool { return kit.NaturalCompare(cells[i].name, cells[j].name) < 0 })
	case preset.SortWorst:
		sort.SliceStable(cells, func(i, j int) bool { return badness[cells[i].kind] < badness[cells[j].kind] })
	case preset.SortHighest:
		sort.SliceStable(cells, func(i, j int) bool {
			a, b := cells[i].value, cells[j].value
			return a != nil && (b == nil || *a > *b)
		})
	}
}

// cellOf is what a cell says: a state's word, or a measurement, which is
// written in the widget's unit and coloured by its limits. A state with a
// colour of its own keeps it: a word somebody chose one for says more than a
// band.
func cellOf(p *point, w preset.Widget, band *storage.Thresholds, decimals *int) (string, kit.State) {
	word, kind := stateOf(p, w)
	if kind != kit.StateValue {
		return word, kind
	}
	key := strconv.FormatInt(int64(math.Round(*p.value)), 10)
	if _, chosen := w.States[key]; chosen {
		return word, kind
	}
	if w.Labels[key] == "" && (w.Unit != "" || p.typ == calc.Type || decimals != nil) {
		word = inUnitTo(w.Unit, decimals)(*p.value)
	}
	return word, levelOf(p.value, band, w.Threshold)
}

// cellGrid is how a widget's cells are laid out at a width: how many to a line,
// and how large each.
func (u *ui) cellGrid(gtx C, d drawing, width int) (per, w, h int, size cellSize) {
	size = gridSizes[d.view.Size]
	gap := gtx.Dp(cellGap)
	per = max(1, (width+gap)/(gtx.Dp(size.w)+gap))
	if d.w.Kind == preset.KindStatus {
		size, per = statusSizes[d.view.Size], 1
	}
	return per, (width - (per-1)*gap) / per, gtx.Dp(size.h), size
}

func (u *ui) cellsHeight(gtx C, d drawing, width int) int {
	per, _, h, _ := u.cellGrid(gtx, d, width)
	gap := gtx.Dp(cellGap)
	total := 0
	for _, b := range u.blocks(d) {
		if b.device != "" {
			total += gtx.Dp(noteH)
		}
		if n := (len(b.cells) + per - 1) / per; n > 0 {
			total += n*(h+gap) - gap
		} else {
			total += gtx.Dp(noteH) // that there is nothing
		}
		total += gtx.Dp(cellGap)
	}
	return max(0, total-gtx.Dp(cellGap))
}

func (u *ui) stateCells(gtx C, d drawing) {
	c := u.th.C
	width := gtx.Constraints.Max.X
	per, w, h, size := u.cellGrid(gtx, d, width)
	gap := gtx.Dp(cellGap)
	y := 0
	for _, b := range u.blocks(d) {
		if b.device != "" {
			u.labelAt(gtx, 0, y, width, 11, c.TextLight, b.device, font.Medium, text.Start)
			y += gtx.Dp(noteH)
		}
		if len(b.cells) == 0 {
			u.labelAt(gtx, 0, y, width, 12, c.Good, u.tr.T("native.dash.allWell"), font.Normal, text.Start)
			y += gtx.Dp(noteH) + gap
			continue
		}
		for i, cell := range b.cells {
			x, top := i%per*(w+gap), y+i/per*(h+gap)
			u.stateCell(gtx, image.Rect(x, top, x+w, top+h), cell, size)
		}
		y += (len(b.cells) + per - 1) / per * (h + gap)
	}
}

// stateCell is StatusTile's cell: a fill for what is wrong only, "a wall of
// forty-eight filled cells is a wall of colour, and the one that is down has
// to be the thing you see".
func (u *ui) stateCell(gtx C, r image.Rectangle, cell cellShown, size cellSize) {
	c := u.th.C
	rr := clip.UniformRRect(r, gtx.Dp(3))
	bg, col := c.Cell, c.Text
	switch cell.kind {
	case kit.StateBad:
		bg = kit.Mix(c.Bad, c.Cell, 0.16)
	case kit.StateWarn:
		bg = kit.Mix(c.Warn, c.Cell, 0.10)
	case kit.StateFailed:
		col = c.Bad
	}
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	pad := gtx.Dp(7)
	w := r.Dx() - 2*pad
	u.labelAt(gtx, r.Min.X+pad, r.Min.Y+gtx.Dp(3), w, size.name, c.Muted, cell.name, font.Normal, text.Start)
	// The state's mark beside its word, as a port's LED is beside its number.
	y := r.Max.Y - gtx.Dp(4) - gtx.Sp(size.word) - gtx.Dp(3)
	side := gtx.Dp(7)
	st := op.Offset(image.Pt(r.Min.X+pad, y+(gtx.Sp(size.word)+gtx.Dp(4)-side)/2)).Push(gtx.Ops)
	u.mark(gtx, c.Kind(cell.kind), 7)
	st.Pop()
	u.labelAt(gtx, r.Min.X+pad+side+gtx.Dp(5), y, w-side-gtx.Dp(5), size.word, col, cell.word, font.Medium, text.Start)
}

// ---- chart ----

var chartHeights = map[string]unit.Dp{preset.SizeSmall: 130, preset.SizeNormal: 200, preset.SizeLarge: 340}

// dashChart is what a chart widget draws: a counter as its rate, anything else
// as its value, over the widget's period or the window zoomed into, with the
// limits its readings are watched by.
func (u *ui) dashChart(gtx C, d drawing) shownChart {
	ch := shownChart{mode: modeRaw, unit: d.w.Unit, spec: plotSpec{
		window: d.period, scope: &d.card.scope, style: d.view.Style, stacked: d.view.Stacked,
		log: d.view.Log, zero: *d.view.FromZero || d.view.Stacked, legend: *d.view.Legend}}
	dark := u.m.dark()
	spacing := time.Second
	for i, r := range d.readings {
		if i == maxSeries {
			ch.capped = len(d.readings) - maxSeries
			break
		}
		place := i
		if i < len(d.view.Colours) && d.view.Colours[i] > 0 && !d.several {
			place = d.view.Colours[i] - 1
		}
		step := r.cadence()
		if p := d.past(r.session.ID); p != nil && p.byOID != nil && !readsBack(r.points, d.from(), p.step) {
			step = max(step, p.step)
		}
		spacing = max(spacing, step)
		if d.isRate(r) {
			ch.mode = modeRate
		}
		ch.lines = append(ch.lines, line{label: u.nameOf(d, r), colour: seriesColour(place, dark),
			format: u.formatOf(d, r), points: withGaps(d.samples(r), step)})
		if !d.isRate(r) {
			ch.spec.limits(d.bandOf(r), d.w.Threshold)
		}
	}
	if d.view.Style == preset.StyleBars {
		t0, t1 := timeSpan(ch.lines, ch.spec, gtx.Now)
		room := max(6, gtx.Constraints.Max.X/gtx.Dp(18))
		ch.spec.bar = niceStep(t1.Sub(t0), spacing, room)
		for i := range ch.lines {
			ch.lines[i].points = barred(ch.lines[i].points, ch.spec.bar)
		}
	}
	if d.view.Stacked {
		ch.lines = stackedOn(ch.lines)
	}
	return ch
}

// limits adds a reading's to the plot, each once: the ports of a switch are
// watched by the same one.
func (s *plotSpec) limits(band *storage.Thresholds, set *preset.Threshold) {
	add := func(b plotBand) {
		same := func(x, y *float64) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
		if b.th == nil || b.th.Min == nil && b.th.Max == nil || slices.ContainsFunc(s.bands, func(o plotBand) bool {
			return o.warn == b.warn && same(o.th.Min, b.th.Min) && same(o.th.Max, b.th.Max)
		}) {
			return
		}
		s.bands = append(s.bands, b)
	}
	if set != nil {
		add(plotBand{th: &storage.Thresholds{Min: set.WarnMin, Max: set.WarnMax}, warn: true})
	}
	add(plotBand{th: band})
}

// ---- map ----

// mapPicture is a map's background: read and decoded once, off the window's
// goroutine.
type mapPicture struct {
	src     widget.Image
	ready   bool
	missing bool
	sum     string // pictureSum's, when it was read
}

// picture is the background a map names, nil until it is read.
func (u *ui) picture(name string) *mapPicture {
	if name == "" {
		return nil
	}
	if u.dash.pictures == nil {
		u.dash.pictures = map[string]*mapPicture{}
	}
	p := u.dash.pictures[name]
	if p == nil {
		p = &mapPicture{sum: u.pictureSum(name)}
		u.dash.pictures[name] = p
		src := u.app
		go func() {
			var img image.Image
			data, err := src.MapPicture(name)
			if err == nil {
				img, _, err = image.Decode(bytes.NewReader(data))
			}
			u.m.post(func() {
				if p.missing = err != nil; !p.missing {
					p.src, p.ready = widget.Image{Src: paint.NewImageOp(img), Fit: widget.Contain, Position: layout.Center}, true
				}
			})
		}()
	}
	return p
}

// missingPicture says whether a map is drawn without the background it names.
func (u *ui) missingPicture(w preset.Widget) bool {
	if w.Map == nil {
		return false
	}
	p := u.picture(w.Map.Background)
	return p != nil && p.missing
}

// drawMap draws a map widget's shapes, placed in percentages of a box of the
// drawing's own aspect, coloured as the cells are. Of several devices it shows
// the first and says so: a drawing is of one rack, and two switches' readings
// on one set of shapes would colour each by whichever answered last.
func (u *ui) drawMap(gtx C, d drawing) {
	if d.w.Map == nil {
		return
	}
	c := u.th.C
	width := gtx.Constraints.Max.X
	note := ""
	switch {
	case u.missingPicture(d.w):
		note = u.tr.T("dashboard.mapBackgroundMissing", "name", d.w.Map.Background)
	case d.several && len(d.readings) > 0:
		note = u.tr.T("dashboard.mapFirstEquipment", "target", u.deviceOf(d.readings[0]))
	}
	room := gtx.Constraints.Max.Y
	if note != "" {
		room -= gtx.Dp(noteH)
		u.labelAt(gtx, 0, room+gtx.Dp(3), width, 11, c.Muted, note, font.Normal, text.Start)
	}
	height := min(int(float64(width)/d.w.Map.AspectOr()), room)
	px := func(xp, yp float64) image.Point {
		return image.Pt(int(xp/100*float64(width)), int(yp/100*float64(height)))
	}
	box := clip.UniformRRect(image.Rect(0, 0, width, height), gtx.Dp(4))
	paint.FillShape(gtx.Ops, c.Cell, box.Op(gtx.Ops))
	if p := u.picture(d.w.Map.Background); p != nil && p.ready {
		cut := box.Push(gtx.Ops)
		dim := paint.PushOpacity(gtx.Ops, 0.9)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(width, height))
		p.src.Layout(g)
		dim.Pop()
		cut.Pop()
	}
	at := map[string]reading{}
	for _, r := range d.readings {
		if r.session == d.readings[0].session {
			at[r.oid] = r
		}
	}
	for _, sh := range d.w.Map.Shapes {
		var kind kit.State = -1
		if r, ok := at[sh.OID]; ok {
			_, kind = cellOf(r.latest(), d.w, d.bandOf(r), nil)
		}
		col := c.Muted
		if kind >= 0 {
			col = c.Kind(kind)
		}
		switch sh.Type {
		case preset.ShapeRect:
			r := image.Rectangle{Min: px(sh.X, sh.Y), Max: px(sh.X+sh.W, sh.Y+sh.H)}
			rr := clip.UniformRRect(r, gtx.Dp(2))
			fill, border := c.Cell, c.Border
			if kind >= 0 {
				fill, border = alpha(col, 0x70), col
			}
			paint.FillShape(gtx.Ops, fill, rr.Op(gtx.Ops))
			paint.FillShape(gtx.Ops, border, clip.Stroke{Path: rr.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			if sh.Text != "" {
				u.labelAt(gtx, r.Min.X, r.Min.Y+(r.Dy()-gtx.Sp(10))/2-gtx.Dp(2), r.Dx(), 10, c.Text, sh.Text, font.Medium, text.Middle)
			}
		case preset.ShapeLine:
			var p clip.Path
			p.Begin(gtx.Ops)
			p.MoveTo(layoutPt(px(sh.X, sh.Y)))
			p.LineTo(layoutPt(px(sh.X2, sh.Y2)))
			paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: float32(gtx.Dp(2))}.Op())
		case preset.ShapeDot:
			at, r := px(sh.X, sh.Y), gtx.Dp(6)
			paint.FillShape(gtx.Ops, col, clip.Ellipse{Min: at.Sub(image.Pt(r, r)), Max: at.Add(image.Pt(r, r))}.Op(gtx.Ops))
		case preset.ShapeLabel:
			at, bw := px(sh.X, sh.Y), gtx.Dp(260)
			u.labelAt(gtx, at.X-bw/2, at.Y-gtx.Sp(11)/2-gtx.Dp(2), bw, 11, c.Muted, sh.Text, font.Normal, text.Middle)
		}
	}
}
