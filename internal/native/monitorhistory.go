package native

import (
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/storage"
)

// historyRange is a card's .history-controls and what they loaded: the
// readings themselves over two hours or less, buckets of them beyond.
type historyRange struct {
	from, to              widget.Editor
	load, tableBtn, clear widget.Clickable
	loading               bool
	points                []point
	oids                  []string
	buckets               []storage.Bucket
	info                  *historyInfo
	showTable             bool
	table                 kit.Table
	version               int
}

type historyInfo struct {
	aggregated bool
	bucketSec  int
	count      int
}

func (h *historyRange) init() {
	h.from.SingleLine, h.to.SingleLine = true, true
}

// Past two hours a range is aggregated in SQL, into about this many buckets:
// shipping every reading would be slow and unreadable.
const (
	rawHistoryLimit = 2 * time.Hour
	targetBuckets   = 500
	// farReadings is how many readings are asked of a server one by one, some tens of
	// megabytes of them, whatever the time they are of.
	farReadings = 100_000
)

// asSteps says whether a session is read in steps over a time, and not reading by
// reading.
func (u *ui) asSteps(s storage.Session, span time.Duration) bool {
	if span > rawHistoryLimit {
		return true
	}
	rounds := span.Milliseconds() / int64(max(s.IntervalMs, 1))
	return u.team.now.Joined && rounds*int64(len(s.Series())*len(s.Targets)) > farReadings
}

// localInput reads a datetime-local value, in the window's time zone.
func localInput(s string) (time.Time, bool) {
	s = strings.Replace(strings.TrimSpace(s), " ", "T", 1)
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// rangeUpdate reads a card's history controls, as loadHistorical,
// toggleHistoryTable and clearHistorical do.
func (u *ui) rangeUpdate(gtx C, s storage.Session, c *sessionCard) {
	h, id := &c.hist, s.ID
	if h.tableBtn.Clicked(gtx) {
		h.showTable = !h.showTable
	}
	if h.clear.Clicked(gtx) {
		h.points, h.oids, h.buckets, h.info = nil, nil, nil, nil
		c.past.live()
	}
	if !h.load.Clicked(gtx) || h.loading {
		return
	}
	if strings.TrimSpace(h.from.Text()) == "" || strings.TrimSpace(h.to.Text()) == "" {
		return
	}
	from, ok1 := localInput(h.from.Text())
	to, ok2 := localInput(h.to.Text())
	if !ok1 || !ok2 || !to.After(from) {
		u.m.tell(message{key: "monitor.invalidRange"}, kit.StateBad)
		return
	}
	h.loading = true
	h.points, h.oids, h.buckets, h.info = nil, nil, nil, nil
	c.past.live()
	fromISO := from.UTC().Format("2006-01-02T15:04:05.000Z")
	toISO := to.UTC().Format("2006-01-02T15:04:05.000Z")
	span := to.Sub(from)
	steps := u.asSteps(s, span)
	go func() {
		defer u.m.post(func() { h.loading = false })
		if steps {
			bucket := max(60, int(math.Round(span.Seconds()/targetBuckets)))
			buckets, err := u.app.MonitorLoadBuckets(id, fromISO, toISO, bucket)
			if err != nil {
				u.m.tell(message{key: "monitor.historyFailed"}, kit.StateBad)
				return
			}
			if len(buckets) == 0 {
				u.m.tell(message{key: "monitor.noHistoricalData"}, kit.StateValue)
				return
			}
			u.m.post(func() {
				h.buckets, h.info = buckets, &historyInfo{aggregated: true, bucketSec: bucket, count: len(buckets)}
			})
			u.m.tell(message{key: "monitor.historicalAggregated", args: []any{"count", len(buckets), "bucket", bucket}}, kit.StateGood)
			return
		}
		stored, err := u.app.MonitorLoadHistoricalData(id, fromISO, toISO)
		if err != nil {
			u.m.tell(message{key: "monitor.historyFailed"}, kit.StateBad)
			return
		}
		if len(stored) == 0 {
			u.m.tell(message{key: "monitor.noHistoricalData"}, kit.StateValue)
			return
		}
		ps := make([]point, len(stored))
		oids := make([]string, len(stored))
		for i, d := range stored {
			ps[i], oids[i] = fromStored(d), d.OID
		}
		u.m.post(func() {
			h.points, h.oids, h.info = ps, oids, &historyInfo{count: len(ps)}
			h.version++
		})
		u.m.tell(message{key: "monitor.historicalLoaded", args: []any{"count", len(ps)}}, kit.StateGood)
	}()
}

// historyControls is .history-controls: from, to and Load.
func (u *ui) historyControls(gtx C, c *sessionCard) D {
	th, tr := u.th, u.tr
	h := &c.hist
	field := func(ed *widget.Editor) layout.Widget {
		return func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(190), gtx.Dp(190)
			return th.Field(ed, time.Now().Format("2006-01-02T15:04")).Code().Layout(gtx)
		}
	}
	label := tr.T("monitor.loadHistory")
	if h.loading {
		label = "..."
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(field(&h.from)),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Label(13, th.C.Muted, "→").Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(field(&h.to)),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&h.load, kit.Secondary, label).Smaller().Off(h.loading).Layout),
	)
}

// historyByOID is the loaded readings by OID, in the order they were stored.
func (h *historyRange) byOID(first string) map[string][]point {
	out := map[string][]point{}
	for i, p := range h.points {
		oid := h.oids[i]
		if oid == "" {
			oid = first
		}
		out[oid] = append(out[oid], p)
	}
	return out
}

// historyLines are an OID's loaded readings as the live chart's lines, or
// its buckets' averages — the value's for raw and delta, as the webview
// reads them — a line per target, the first eight.
func (u *ui) historyLines(s storage.Session, c *sessionCard, oid string, live map[string][]point, mode int) shownChart {
	h := &c.hist
	labels := targetLabels(u.monitor.book)
	dark := u.m.dark()
	ch := shownChart{mode: modeNames[mode]}
	if len(h.buckets) > 0 {
		typ := ""
		if ps := live[oid]; len(ps) > 0 {
			typ = ps[len(ps)-1].typ
		}
		label, format := u.measureOf(s, oid, typ, mode)
		ch.unit = label
		var order []string
		by := map[string][]sample{}
		for _, b := range h.buckets {
			if b.OID != "" && b.OID != oid {
				continue
			}
			if _, seen := by[b.Target]; !seen {
				if len(order) == maxSeries {
					continue
				}
				order = append(order, b.Target)
			}
			at, err := time.Parse(time.RFC3339Nano, b.Timestamp)
			if err != nil {
				continue
			}
			v := b.AvgValue
			switch {
			case mode == modeLatency:
				v = b.AvgLatency
			case mode == modeRate && !calc.IsKey(oid):
				v = b.AvgRate
			}
			by[b.Target] = append(by[b.Target], sample{at: at, v: v})
		}
		for i, t := range order {
			ch.lines = append(ch.lines, line{label: u.anon.shownTarget(labels, t), colour: seriesColour(i, dark), format: format, points: by[t]})
		}
		return ch
	}
	ps := h.byOID(s.Series()[0])[oid]
	typ := ""
	for _, p := range ps {
		if p.typ != "" {
			typ = p.typ
		}
	}
	label, format := u.measureOf(s, oid, typ, mode)
	ch.unit = label
	for _, it := range seriesPlan(s, live, []string{oid}, false) {
		if it.capped {
			ch.capped++
			continue
		}
		l := line{label: u.anon.shownTarget(labels, it.target), colour: seriesColour(it.slot, dark), format: format}
		for _, p := range ps {
			if p.target == it.target {
				l.points = append(l.points, sample{at: p.at, v: chartValue(p, mode)})
			}
		}
		ch.lines = append(ch.lines, l)
	}
	ch.spec.outages = outagesOf(ps)
	if th := s.Thresholds[oid]; th != nil && bandApplies(oid, mode) {
		ch.spec.bands = []plotBand{{th: th}}
	}
	return ch
}

// historyBlock is .historical-block: what was loaded, a chart per OID and,
// when asked, the readings as a table.
func (u *ui) historyBlock(gtx C, s storage.Session, c *sessionCard, live map[string][]point) D {
	h := &c.hist
	if h.info == nil {
		return D{}
	}
	th, tr := u.th, u.tr
	col := th.C
	oids := s.Series()
	title := tr.T("monitor.historicalData")
	if h.info.aggregated {
		title += " — " + tr.T("monitor.aggregatedBy", "bucket", h.info.bucketSec)
	}
	title += " (" + strconv.Itoa(h.info.count) + ")"
	tableLabel := tr.T("monitor.showTable")
	if h.showTable {
		tableLabel = tr.T("monitor.hideTable")
	}
	rows := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Label(13, col.TextLight, title).Bold().Layout),
				layout.Rigid(th.Button(&h.tableBtn, kit.Secondary, tableLabel).Smaller().Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Button(&h.clear, kit.Secondary, tr.T("common.clear")).Smaller().Layout),
			)
		}),
	}
	for i, oid := range oids {
		oid := oid
		if len(oids) > 1 {
			rows = append(rows, layout.Rigid(func(gtx C) D { return u.oidFacet(gtx, s, oid, i > 0) }))
		}
		rows = append(rows, layout.Rigid(func(gtx C) D {
			ch := u.historyLines(s, c, oid, live, c.mode.Selected)
			cv := c.chartOf("hist|"+oid, "hist-"+s.ID)
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D { return u.monitorChart(gtx, c, cv, &c.past, ch) })
		}))
	}
	if h.showTable && len(h.points) > 0 {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
				return u.readingsTable(gtx, s, &h.table, h.version, h.points, h.oids)
			})
		}))
	}
	return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
		return recordCard(gtx, col.Bg, col.Border)(layout.UniformInset(12).Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}))
	})
}

// oidFacet is .oid-facet-label: which OID the chart under it draws.
func (u *ui) oidFacet(gtx C, s storage.Session, oid string, spaced bool) D {
	th := u.th
	c := th.C
	top := unit.Dp(0)
	if spaced {
		top = 12
	}
	shown, under := u.shownIn(s, oid), oid
	if calc.IsKey(oid) {
		under = shown.tip
	}
	return layout.Inset{Top: top, Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "route", 12, c.Muted) }),
			layout.Rigid(layout.Spacer{Width: 5}.Layout),
			layout.Rigid(th.Label(12, c.TextLight, shown.name).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Code(11, c.Muted, under).Layout),
		)
	})
}
