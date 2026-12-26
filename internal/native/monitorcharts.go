package native

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/storage"
)

// The series colours of chartPalette.js, light and dark: eight, never cycled.
var (
	lightSeries = []color.NRGBA{rgb(0x2a78d6), rgb(0xeb6834), rgb(0x1baf7a), rgb(0xeda100),
		rgb(0xe87ba4), rgb(0x008300), rgb(0x4a3aa7), rgb(0xe34948)}
	maxSeries = len(palette)
)

// seriesColour is seriesColor: slot i of the theme's palette, the last for
// anything past it.
func seriesColour(i int, dark bool) color.NRGBA {
	p := palette
	if !dark {
		p = lightSeries
	}
	return p[min(i, len(p)-1)]
}

// planned is one series of a session: an OID on a target, with the colour
// slot its place gives it.
type planned struct {
	oid, target string
	slot        int
	capped      bool
}

func (s planned) key() string { return s.target + "|" + s.oid }

// seriesPlan is chartPalette's: for each OID, its targets in the order they
// first answered, or the session's own before any has; coloured by place —
// within the OID when the charts are separate, across every OID when they are
// stacked — and past the eighth, capped. The tiles, the channels and the
// charts all read it, so a swatch is the colour of its line.
func seriesPlan(s storage.Session, byOID map[string][]point, oids []string, stacked bool) []planned {
	var out []planned
	running := 0
	seen := map[string]bool{}
	for _, oid := range oids {
		if seen[oid] {
			continue
		}
		seen[oid] = true
		var targets []string
		got := map[string]bool{}
		for _, p := range byOID[oid] {
			if !got[p.target] {
				got[p.target] = true
				targets = append(targets, p.target)
			}
		}
		if len(targets) == 0 {
			for _, t := range s.Targets {
				if !got[t] {
					got[t] = true
					targets = append(targets, t)
				}
			}
		}
		for i, t := range targets {
			slot := i
			if stacked {
				slot = running
			}
			out = append(out, planned{oid: oid, target: t, slot: slot, capped: slot >= maxSeries})
			running++
		}
	}
	return out
}

// The modes' names in the document, by the index of the card's choice.
var (
	modeNames    = []string{"raw", "delta", "rate", "latency"}
	displayNames = []string{"graph", "table"}
	layoutNames  = []string{"separate", "stacked"}
)

// unitFor is inferUnit: how a reading of an object of type typ is labelled
// and written in a mode.
func (u *ui) unitFor(object, typ string, mode int) (string, func(float64) string) {
	switch {
	case mode == modeLatency:
		return "ms", func(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) + " ms" }
	case mode == modeRaw && strings.EqualFold(typ, "TimeTicks"):
		return u.tr.T("monitor.unit.duration"), duration
	case octetRE.MatchString(object) && mode == modeRate:
		return "bit/s", func(v float64) string { return scale(v*8, 1000, []string{"", "k", "M", "G", "T"}, "bit/s", 1) }
	case octetRE.MatchString(object):
		return "octets", func(v float64) string { return scale(v, 1024, []string{"B", "KiB", "MiB", "GiB", "TiB"}, "", 1) }
	case percentRE.MatchString(object) && mode == modeRaw:
		return "%", func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + " %" }
	case mode == modeRate:
		return "/s", func(v float64) string { return scale(v, 1000, []string{"", "k", "M", "G", "T"}, "/s", 2) }
	}
	return "", func(v float64) string { return scale(v, 1000, []string{"", "k", "M", "G", "T"}, "", 1) }
}

// fieldOf is a reading's figure in a mode: FIELD's value, delta, rate or
// response time. An error has none but its response time.
func fieldOf(p point, mode int) *float64 {
	switch {
	case mode == modeLatency:
		lat := float64(p.latency)
		return &lat
	case p.typ == calc.Type:
		return p.value // the figure it is, in every mode
	case mode == modeDelta:
		return p.delta
	case mode == modeRate:
		return p.rate
	}
	return p.value
}

// chartValue is what a chart draws of a reading: nothing for a failed one,
// whose response time alone was measured.
func chartValue(p point, mode int) *float64 {
	if p.err != "" && mode != modeLatency {
		return nil
	}
	return fieldOf(p, mode)
}

// timebases are the chart's: a minute to an hour, then every reading.
var timebases = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 0}

// Bounds of a chart's height, as the webview's handle has them.
const (
	minChartH     = 160
	maxChartH     = 900
	defaultChartH = 260
)

// chartView is one of a card's charts: its options, its toolbar and the
// handle under it.
type chartView struct {
	st chartState
	// optsKey is the document's key for its options; charts sharing one
	// share them, as a session's historical charts do.
	optsKey                              string
	liveBtn, reset, zero, png, csv, full widget.Clickable
	timebase, scale                      kit.Choice
	resize                               gesture.Drag
	grab                                 float32
	drawnH                               int
	liveTip, zeroTip, csvTip             kit.Tip
	pngTip, fullTip                      kit.Tip
}

// chartOf is the card's chart by key, made when first drawn.
func (c *sessionCard) chartOf(key, optsKey string) *chartView {
	v := c.views[key]
	if v == nil {
		v = &chartView{optsKey: optsKey}
		c.views[key] = v
	}
	return v
}

// optsOf is the options under a key, the webview's defaults when none were
// kept.
func (c *sessionCard) optsOf(key string) *chartOpts {
	o := c.opts[key]
	if o == nil {
		o = &chartOpts{WindowMs: 300000, YScaleType: "linear", Height: defaultChartH}
		c.opts[key] = o
	}
	if o.Height == 0 {
		o.Height = defaultChartH
	}
	if o.YScaleType == "" {
		o.YScaleType = "linear"
	}
	return o
}

// shownChart is what a chart draws: its lines and how.
type shownChart struct {
	lines []line
	spec  plotSpec
	// unit is the CSV's unit column; mode names the file.
	unit, mode string
	// live says the chart follows the newest readings: LIVE and the
	// timebases are offered.
	live bool
	// capped is how many series the palette could not take.
	capped int
}

// monitorChart draws a chart with MonitorChart's toolbar over it, its
// footnote under it and the handle that sets its height.
func (u *ui) monitorChart(gtx C, card *sessionCard, cv *chartView, sc *scope, ch shownChart) D {
	th, tr := u.th, u.tr
	c := th.C
	o := card.optsOf(cv.optsKey)
	u.chartUpdate(gtx, card, cv, sc, o, ch)
	ch.spec.scope = sc
	ch.spec.log, ch.spec.zero = o.YScaleType == "logarithmic", o.ZeroBased
	ch.spec.legend = len(ch.lines) > 1
	if cv.png.Clicked(gtx) {
		// The picture is the chart as it is drawn: its window and options.
		u.chartPicture(gtx, &cv.st, ch)
	}

	if sc.follow {
		cv.timebase.Selected = len(timebases) - 1
		for i, tb := range timebases {
			if tb == sc.window {
				cv.timebase.Selected = i
			}
		}
	} else {
		cv.timebase.Selected = -1
	}
	cv.scale.Selected = 0
	if ch.spec.log {
		cv.scale.Selected = 1
	}
	full := u.monitor.full == cv
	height := o.Height
	if full {
		height = 0
	}

	toolbar := func(gtx C) D {
		var left []func(C) D
		if ch.live {
			left = append(left,
				func(gtx C) D {
					return th.Tip(&cv.liveTip, tr.T("monitor.liveHint")).Layout(gtx, func(gtx C) D {
						return u.liveButton(gtx, &cv.liveBtn, sc.follow)
					})
				},
				th.Segmented(&cv.timebase, "1 min", "5 min", "15 min", "1 h", tr.T("monitor.timebaseAll")).Layout,
			)
		}
		left = append(left,
			th.Button(&cv.reset, kit.Tertiary, tr.T("monitor.resetZoom")).WithIcon("refresh-cw").Smaller().Layout,
			th.Segmented(&cv.scale, tr.T("monitor.scaleLinear"), tr.T("monitor.scaleLog")).Layout,
			func(gtx C) D {
				return th.Tip(&cv.zeroTip, tr.T("monitor.zeroBasedHint")).Layout(gtx,
					th.Button(&cv.zero, kit.Secondary, tr.T("monitor.zeroBased")).Smaller().On(o.ZeroBased).Layout)
			},
		)
		fullIcon := "maximize"
		if full {
			fullIcon = "minimize"
		}
		right := []func(C) D{
			func(gtx C) D {
				return th.Tip(&cv.pngTip, "PNG").Layout(gtx, th.Button(&cv.png, kit.Tertiary, "PNG").WithIcon("download").Smaller().Layout)
			},
			func(gtx C) D {
				return th.Tip(&cv.csvTip, tr.T("monitor.csvVisible")).Layout(gtx, th.Button(&cv.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout)
			},
			func(gtx C) D {
				return th.Tip(&cv.fullTip, tr.T("monitor.fullscreen")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &cv.full, fullIcon, c.Muted) })
			},
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				d := kit.Flow(gtx, 6, left...)
				d.Size.X = gtx.Constraints.Max.X
				return d
			}),
			layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, right...) }),
		)
	}
	plot := func(gtx C) D {
		h := gtx.Dp(unit.Dp(height))
		if full {
			h = gtx.Constraints.Max.Y
		}
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, max(h, gtx.Dp(minChartH))))
		u.plotWith(gtx, &cv.st, ch.lines, ch.spec)
		return D{Size: gtx.Constraints.Max}
	}
	foot := func(gtx C) D {
		var parts []func(C) D
		if !sc.follow && ch.live {
			parts = append(parts, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "search", 11, c.Accent) }),
					layout.Rigid(layout.Spacer{Width: 4}.Layout),
					layout.Rigid(th.Label(11, c.Accent, tr.T("monitor.browsing")).Layout),
				)
			})
		}
		parts = append(parts, th.Label(11, c.Muted, tr.T("monitor.zoomHint")).Layout)
		if ch.capped > 0 {
			parts = append(parts, th.Label(11, c.Warn, tr.T("monitor.seriesCapped", "count", ch.capped, "max", maxSeries)).Layout)
		}
		return kit.Flow(gtx, 12, parts...)
	}
	children := []layout.FlexChild{
		layout.Rigid(toolbar),
		layout.Rigid(layout.Spacer{Height: 6}.Layout),
	}
	if full {
		children = append(children, layout.Flexed(1, plot))
	} else {
		children = append(children, layout.Rigid(plot))
	}
	children = append(children, layout.Rigid(layout.Spacer{Height: 4}.Layout), layout.Rigid(foot))
	if !full {
		children = append(children, layout.Rigid(func(gtx C) D { return u.chartHandle(gtx, cv, o) }))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// chartUpdate reads the toolbar and the handle before they are drawn.
func (u *ui) chartUpdate(gtx C, card *sessionCard, cv *chartView, sc *scope, o *chartOpts, ch shownChart) {
	if cv.liveBtn.Clicked(gtx) {
		sc.live()
	}
	if cv.timebase.Update(gtx) && cv.timebase.Selected >= 0 {
		// A timebase re-arms following, as a scope's does.
		sc.window = timebases[cv.timebase.Selected]
		sc.live()
	}
	if cv.reset.Clicked(gtx) {
		sc.live()
	}
	if cv.scale.Update(gtx) {
		o.YScaleType = []string{"linear", "logarithmic"}[cv.scale.Selected]
	}
	if cv.zero.Clicked(gtx) {
		o.ZeroBased = !o.ZeroBased
	}
	if cv.full.Clicked(gtx) {
		// From the next frame: this one is already drawing the page, the
		// chart in its card or alone.
		u.m.post(func() {
			if u.monitor.full == cv {
				u.monitor.full = nil
			} else {
				u.monitor.full, u.monitor.fullID = cv, card.id
			}
		})
	}
	if cv.csv.Clicked(gtx) {
		u.saveExport(export{name: "snmp-monitor-" + ch.mode + ".csv", filter: csvFilter,
			data:  []byte(visibleCSV(ch.lines, cv.st.t0, cv.st.t0.Add(cv.st.span), ch.mode, ch.unit)),
			saved: message{key: "monitor.csvExported"}})
	}
	// The handle: dragged, or moved by the arrows once it has the focus.
	set := func(h int) { o.Height = max(minChartH, min(maxChartH, h)) }
	for {
		ev, ok := cv.resize.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			cv.grab = ev.Position.Y
			gtx.Execute(key.FocusCmd{Tag: &cv.resize})
		case pointer.Drag:
			// The handle moves with the chart's bottom: the pointer is read
			// against where it was drawn.
			set(int(float32(cv.drawnH)/gtx.Metric.PxPerDp + (ev.Position.Y-cv.grab)/gtx.Metric.PxPerDp))
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: &cv.resize},
			key.Filter{Focus: &cv.resize, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: &cv.resize, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: &cv.resize, Name: key.NameHome},
			key.Filter{Focus: &cv.resize, Name: key.NameEnd},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		step := 10
		if e.Modifiers.Contain(key.ModShift) {
			step = 40
		}
		switch e.Name {
		case key.NameUpArrow:
			set(o.Height - step)
		case key.NameDownArrow:
			set(o.Height + step)
		case key.NameHome:
			set(minChartH)
		case key.NameEnd:
			set(maxChartH)
		}
	}
}

// chartHandle is .resize-handle under a chart: a bar the pointer drags.
func (u *ui) chartHandle(gtx C, cv *chartView, o *chartOpts) D {
	c := u.th.C
	cv.drawnH = gtx.Dp(unit.Dp(o.Height))
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(10))
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	pointer.CursorRowResize.Add(gtx.Ops)
	cv.resize.Add(gtx.Ops)
	event.Op(gtx.Ops, &cv.resize)
	col := c.Border
	if gtx.Focused(&cv.resize) || cv.resize.Dragging() {
		col = c.Accent
	}
	w := gtx.Dp(40)
	bar := image.Rect((size.X-w)/2, size.Y/2-gtx.Dp(1), (size.X+w)/2, size.Y/2+gtx.Dp(2))
	paint.FillShape(gtx.Ops, col, clip.UniformRRect(bar, gtx.Dp(2)).Op(gtx.Ops))
	return D{Size: size}
}

// liveButton is .ctl.live, lit while the chart follows the newest readings.
func (u *ui) liveButton(gtx C, click *widget.Clickable, on bool) D {
	return u.th.Button(click, kit.Secondary, "● "+u.tr.T("monitor.live")).Smaller().On(on).Layout(gtx)
}

// visibleCSV is exportVisibleCsv: every point of every line inside the
// window shown.
func visibleCSV(lines []line, from, to time.Time, mode, unitLabel string) string {
	rows := []string{"timestamp,target," + mode + ",unit"}
	for _, l := range lines {
		for _, p := range l.points {
			if p.at.Before(from) || p.at.After(to) {
				continue
			}
			v := ""
			if p.v != nil {
				v = strconv.FormatFloat(*p.v, 'f', -1, 64)
			}
			rows = append(rows, csvRow(p.at.UTC().Format("2006-01-02T15:04:05.000Z"), l.label, v, unitLabel))
		}
	}
	return strings.Join(rows, "\n")
}

// outagesOf are the stretches where every target failed, from the first such
// round to the last before one answered, as outageRanges reads them.
func outagesOf(ps []point) [][2]time.Time {
	type reading struct {
		at     time.Time
		failed bool
	}
	rs := make([]reading, len(ps))
	for i, p := range ps {
		rs[i] = reading{p.at, p.failed()}
	}
	// In order already, but for those of several OIDs. A frame does this for every
	// chart it draws, so nothing is looked up by time.
	byTime := func(a, b reading) int { return a.at.Compare(b.at) }
	if !slices.IsSortedFunc(rs, byTime) {
		slices.SortFunc(rs, byTime)
	}
	var out [][2]time.Time
	var start, prev time.Time
	for i := 0; i < len(rs); {
		t, down := rs[i].at, true
		for ; i < len(rs) && rs[i].at.Equal(t); i++ {
			down = down && rs[i].failed
		}
		if down && start.IsZero() {
			start = t
		}
		if !down && !start.IsZero() {
			end := prev
			if end.IsZero() {
				end = t
			}
			out = append(out, [2]time.Time{start, end})
			start = time.Time{}
		}
		prev = t
	}
	if !start.IsZero() {
		out = append(out, [2]time.Time{start, prev})
	}
	return out
}
