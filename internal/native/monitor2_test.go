package native

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/storage"
)

// The colours are planned as chartPalette.js's seriesPlan plans them: by
// position within an OID when the charts are separate, across the OIDs when
// they are stacked, the targets in the order they first answered and the
// ninth series left out.
func TestTheSeriesAreColouredAsTheWebviewPlansThem(t *testing.T) {
	s := storage.Session{Targets: []string{"a", "b", "c"}}
	at := time.Now()
	byOID := map[string][]point{
		"1.1": {{at: at, target: "b"}, {at: at, target: "a"}},
		"1.2": {{at: at, target: "a"}},
	}
	plan := seriesPlan(s, byOID, []string{"1.1", "1.2"}, false)
	keys := func(p []planned) []string {
		var out []string
		for _, it := range p {
			out = append(out, it.key()+"="+string(rune('0'+it.slot)))
		}
		return out
	}
	if got := keys(plan); !slices.Equal(got, []string{"b|1.1=0", "a|1.1=1", "a|1.2=0"}) {
		t.Errorf("separate: %v", got)
	}
	if got := keys(seriesPlan(s, byOID, []string{"1.1", "1.2"}, true)); !slices.Equal(got, []string{"b|1.1=0", "a|1.1=1", "a|1.2=2"}) {
		t.Errorf("stacked: %v", got)
	}
	// An OID nothing answered yet takes the session's targets.
	if got := keys(seriesPlan(s, map[string][]point{}, []string{"1.3"}, false)); !slices.Equal(got, []string{"a|1.3=0", "b|1.3=1", "c|1.3=2"}) {
		t.Errorf("before the first reading: %v", got)
	}
	many := storage.Session{}
	var ps []point
	for i := range 10 {
		ps = append(ps, point{at: at, target: string(rune('a' + i))})
	}
	capped := seriesPlan(many, map[string][]point{"1.1": ps}, []string{"1.1"}, false)
	if len(capped) != 10 || capped[7].capped || !capped[8].capped || !capped[9].capped {
		t.Errorf("the ninth series is drawn: %+v", capped)
	}
	if seriesColour(0, true) != palette[0] || seriesColour(0, false) == seriesColour(0, true) {
		t.Errorf("the light palette is the dark one")
	}
}

// The statistics are seriesStats.js's: the population's deviation, a p95
// interpolated between two readings, and the failures counted apart.
func TestTheTilesComputeTheWebviewsStatistics(t *testing.T) {
	var ps []point
	at := time.Now()
	for i, v := range []float64{4, 1, 3, 2} {
		ps = append(ps, point{at: at.Add(time.Duration(i) * time.Second), value: ptr(v), latency: 10 * (i + 1)})
	}
	ps = append(ps, point{at: at.Add(5 * time.Second), err: "timeout", latency: 2000})
	st := statsOf(ps, modeRaw).values
	want := map[string]float64{"last": 2, "avg": 2.5, "min": 1, "max": 4, "p95": 3.85, "stddev": math.Sqrt(1.25), "count": 4, "errors": 1}
	for k, v := range want {
		if st[k] == nil || math.Abs(*st[k]-v) > 1e-9 {
			t.Errorf("%s: %v, want %v", k, st[k], v)
		}
	}
	// A failed reading's response time is a measurement all the same.
	if lat := statsOf(ps, modeLatency).values; *lat["count"] != 5 || *lat["max"] != 2000 {
		t.Errorf("latency count %v max %v", *lat["count"], *lat["max"])
	}
	if got := statText("count", ptr(4), trim); got != "4" {
		t.Errorf("a count is written %q", got)
	}
	if got := statText("avg", nil, trim); got != "—" {
		t.Errorf("nothing is written %q", got)
	}
}

// A tile per target, a row per OID it answered, the series the channels hid
// left out; its state is the webview's: no response, out of the band, a
// trend, or stable.
func TestTheTilesSayHowEachSeriesIs(t *testing.T) {
	s := openMonitor(t)
	now := time.Now()
	high := 10.0
	sess := storage.Session{ID: "t", OID: "1.3.6.1.2.1.1.3.0,1.3.6.1.2.1.1.7.0", Targets: []string{"10.0.0.1", "10.0.0.2"}, IntervalMs: 5000,
		Thresholds: map[string]*storage.Thresholds{"1.3.6.1.2.1.1.3.0": {Max: &high, AlertEnabled: true}}}
	var uptime, services []point
	for i := range 5 {
		at := now.Add(time.Duration(i-5) * time.Second)
		uptime = append(uptime,
			point{at: at, target: "10.0.0.1", value: ptr(float64(5 + 2*i))},
			point{at: at, target: "10.0.0.2", value: ptr(5)})
		services = append(services, point{at: at, target: "10.0.0.1", value: ptr(72)})
	}
	services = append(services, point{at: now, target: "10.0.0.1", err: "timeout"})
	byOID := map[string][]point{"1.3.6.1.2.1.1.3.0": uptime, "1.3.6.1.2.1.1.7.0": services}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"t": byOID})
	c := s.u.monitor.cards["t"]
	c.mode.Selected = modeRaw
	tiles := s.u.tilesOf(sess, c, byOID, sess.Series(), false)
	if len(tiles) != 2 || tiles[0].target != "10.0.0.1" || len(tiles[0].rows) != 2 || len(tiles[1].rows) != 1 {
		t.Fatalf("tiles %+v", tiles)
	}
	if r := tiles[0].rows[0]; !r.outOfBand || r.failing {
		t.Errorf("13 above a maximum of 10 is not out of range: %+v", r)
	}
	if r := tiles[0].rows[1]; !r.failing {
		t.Errorf("a timeout last is not a missing response: %+v", r)
	}
	if r := tiles[1].rows[0]; r.trend != 0 || r.outOfBand || r.failing {
		t.Errorf("a flat series is not stable: %+v", r)
	}
	c.hidden["10.0.0.1|1.3.6.1.2.1.1.7.0"] = true
	if tiles = s.u.tilesOf(sess, c, byOID, sess.Series(), false); len(tiles[0].rows) != 1 {
		t.Errorf("a hidden series keeps its row: %+v", tiles[0].rows)
	}
	s.frame()
}

// The channels dialog switches a series off, keeps one alone, shows them all
// again, and adds a statistic at the end of the tile's list.
func TestTheChannelsChooseWhatIsPlotted(t *testing.T) {
	s := openMonitor(t)
	now := time.Now()
	sess := storage.Session{ID: "c", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1", "10.0.0.2"}, IntervalMs: 5000}
	byOID := map[string][]point{"1.3.6.1.2.1.1.3.0": {
		{at: now, target: "10.0.0.1", value: ptr(1)}, {at: now, target: "10.0.0.2", value: ptr(2)}}}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"c": byOID})
	p := &s.u.monitor
	c := p.cards["c"]
	s.push(&c.channels)
	if p.channels == nil {
		t.Fatal("the dialog did not open")
	}
	d := p.channels
	s.push(clickOf(d.toggles, "10.0.0.2|1.3.6.1.2.1.1.3.0"))
	if !c.hidden["10.0.0.2|1.3.6.1.2.1.1.3.0"] {
		t.Errorf("the series is still drawn")
	}
	if lines := s.u.separateChart(sess, c, byOID, "1.3.6.1.2.1.1.3.0", modeRaw, true).lines; len(lines) != 1 || lines[0].colour != seriesColour(0, s.u.m.dark()) {
		t.Errorf("hiding one repainted the other: %+v", lines)
	}
	s.push(&d.showAll)
	s.push(clickOf(d.only, "10.0.0.1|1.3.6.1.2.1.1.3.0"))
	if c.hidden["10.0.0.1|1.3.6.1.2.1.1.3.0"] || !c.hidden["10.0.0.2|1.3.6.1.2.1.1.3.0"] {
		t.Errorf("only: %v", c.hidden)
	}
	s.push(clickOf(d.stats, "p95"))
	s.push(clickOf(d.stats, "last"))
	if !slices.Equal(c.statSel, []string{"avg", "min", "max", "p95"}) {
		t.Errorf("the statistics: %v", c.statSel)
	}
	s.press(key.NameEscape, 0)
	if p.channels != nil {
		t.Errorf("Escape did not close the dialog")
	}
}

// The view is kept in the webview's document, in its words: what the webview
// wrote is read back into the cards and the form, what this window does not
// draw is kept, and a session removed is forgotten.
func TestTheMonitorViewIsKeptInTheWebviewsDocument(t *testing.T) {
	s := openMonitor(t)
	written := `{"form":{"pollName":"WAN","pollOids":["1.3.6.1.2.1.1.3.0"],"pollThresholds":[{"min":"","max":90,"forSeconds":30,"enabled":true}],` +
		`"pollInterval":10000,"pollVersion":"v1","excludedTargets":["10.0.0.2"]},` +
		`"view":{"viewModes":{"w":"latency"},"displayModes":{"w":"graph"},"layoutModes":{"w":"stacked"},"hiddenSeries":{"w":["10.0.0.2|1.3.6.1.2.1.1.3.0"]},` +
		`"showLatency":{"w":true},"collapsed":{"w":false},"chartOpts":{"w":{"windowMs":60000,"yScaleType":"logarithmic","zeroBased":true,"height":400},` +
		`"hist-w":{"windowMs":0,"yScaleType":"linear","zeroBased":false,"height":200},"gone":{"windowMs":1,"yScaleType":"linear","zeroBased":false,"height":160}},` +
		`"statsSel":{"w":["max","bogus","last"]},"statsScope":{"w":"all"},"autoModeApplied":{"w":true}},"later":{"kept":true}}`
	p := &s.u.monitor
	p.adopt(readMonitorDoc(written))
	if p.name.Text() != "WAN" || p.oids[0].max.Text() != "90" || p.oids[0].min.Text() != "" || p.oids[0].forSeconds.Text() != "30" ||
		pollIntervals[p.interval.Selected] != 10000 || pollVersions[p.version.Selected] != "v1" || !p.excluded["10.0.0.2"] {
		t.Errorf("the form: name %q, max %q, interval %d", p.name.Text(), p.oids[0].max.Text(), p.interval.Selected)
	}
	sess := storage.Session{ID: "w", OID: "1.3.6.1.2.1.1.3.0,1.3.6.1.2.1.1.7.0", Targets: []string{"10.0.0.1", "10.0.0.2"}, IntervalMs: 5000}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{})
	c := p.cards["w"]
	if c.mode.Selected != modeLatency || c.layout.Selected != 1 || !c.showLatency || !c.hidden["10.0.0.2|1.3.6.1.2.1.1.3.0"] ||
		c.live.window != time.Minute || !slices.Equal(c.statSel, []string{"max", "last"}) || !c.scopeAll {
		t.Errorf("the card: mode %d layout %d window %v stats %v", c.mode.Selected, c.layout.Selected, c.live.window, c.statSel)
	}
	if o := c.optsOf("w"); o.YScaleType != "logarithmic" || !o.ZeroBased || o.Height != 400 {
		t.Errorf("the chart's options: %+v", o)
	}

	// Changed here, written back in the same words, the rest kept.
	c.collapsed = true
	c.hidden = map[string]bool{}
	p.name.SetText("Core")
	s.gtx.Now = time.Now().Add(time.Second)
	s.frame()
	var doc map[string]json.RawMessage
	s.settle("the document written", func() bool {
		text := s.app.stateOf(monitorViewKey)
		return text != "" && json.Unmarshal([]byte(text), &doc) == nil && strings.Contains(text, `"Core"`)
	})
	if string(doc["later"]) != `{"kept":true}` {
		t.Errorf("what this window does not read was lost: %s", doc["later"])
	}
	var form monitorForm
	var view monitorView
	_ = json.Unmarshal(doc["form"], &form)
	_ = json.Unmarshal(doc["view"], &view)
	if form.PollThresholds[0].Max != 90.0 || form.PollThresholds[0].Min != "" || form.PollVersion != "v1" {
		t.Errorf("the form written: %+v", form.PollThresholds[0])
	}
	if !view.Collapsed["w"] || len(view.HiddenSeries["w"]) != 0 || view.ViewModes["w"] != "latency" || view.LayoutModes["w"] != "stacked" ||
		view.ChartOpts["w"].Height != 400 || view.ChartOpts["gone"] == nil || view.StatsScope["w"] != "all" {
		t.Errorf("the view written: %+v", view)
	}
	view.drop("w")
	if view.ChartOpts["w"] != nil || view.ChartOpts["hist-w"] != nil || view.ChartOpts["gone"] == nil || view.ViewModes["w"] != "" {
		t.Errorf("dropping the session: %+v", view.ChartOpts)
	}
}

// A chart follows the newest readings until it is zoomed: the wheel narrows
// it around the pointer, never below five seconds, and LIVE follows again.
func TestAChartIsZoomedAndFollowsAgain(t *testing.T) {
	sc := scope{follow: true, window: 5 * time.Minute}
	now := time.Now()
	l := []line{{points: []sample{{at: now.Add(-10 * time.Minute), v: ptr(1)}, {at: now, v: ptr(2)}}}}
	from, to := timeSpan(l, plotSpec{scope: &sc}, now)
	if to.Sub(from) != 5*time.Minute || !to.Equal(now) {
		t.Errorf("following: %v to %v", from, to)
	}
	sc.window = 0
	if from, _ = timeSpan(l, plotSpec{scope: &sc}, now); !from.Equal(now.Add(-10 * time.Minute)) {
		t.Errorf("All starts at %v", from)
	}
	sc.zoomTo(now.Add(-time.Second), now)
	if sc.follow || sc.to.Sub(sc.from) != minZoom {
		t.Errorf("zoomed to %v", sc.to.Sub(sc.from))
	}
	sc.live()
	if !sc.follow {
		t.Errorf("LIVE does not follow")
	}

	s := openMonitor(t)
	var ps []point
	for i := range 60 {
		ps = append(ps, point{at: time.Now().Add(time.Duration(i-60) * time.Second), target: "10.0.0.1", value: ptr(float64(i))})
	}
	sess := storage.Session{ID: "z", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 1000}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"z": {"1.3.6.1.2.1.1.3.0": ps}})
	c := s.u.monitor.cards["z"]
	cv := c.views["z|1.3.6.1.2.1.1.3.0"]
	if cv == nil || cv.st.area.Empty() {
		t.Fatalf("the chart was not drawn: %v", c.views)
	}
	// Put full screen, the chart covers the middle of the window: where it
	// is in a card is the list's to know.
	s.push(&cv.full)
	s.frame()
	s.frame()
	if s.u.monitor.full != cv {
		t.Fatal("the chart was not put full screen")
	}
	at := f32.Pt(float32(s.size.X/2), float32(s.size.Y/2))
	s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at},
		pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, -30)})
	s.frame()
	if c.live.follow || c.live.to.Sub(c.live.from) >= 5*time.Minute {
		t.Errorf("the wheel did not zoom: follow %v, %v", c.live.follow, c.live.to.Sub(c.live.from))
	}
	s.push(&cv.liveBtn)
	if !c.live.follow {
		t.Errorf("LIVE did not follow again")
	}
	s.press(key.NameEscape, 0)
	if s.u.monitor.full != nil {
		t.Errorf("Escape did not bring the chart back")
	}
}

// What a chart shows is exported as exportVisibleCsv writes it, inside the
// window alone.
func TestTheVisibleWindowIsExported(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	l := []line{{label: "core", points: []sample{{at: at, v: ptr(1.5)}, {at: at.Add(time.Minute)}, {at: at.Add(time.Hour), v: ptr(3)}}}}
	got := visibleCSV(l, at, at.Add(time.Minute), "rate", "bit/s")
	want := "timestamp,target,rate,unit\n2026-12-15T09:00:00.000Z,core,1.5,bit/s\n2026-12-15T09:01:00.000Z,core,,bit/s"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	s := openMonitor(t)
	dir := t.TempDir()
	s.u.files = &fakeDialogs{path: filepath.Join(dir, "out.csv")}
	now := time.Now()
	sess := storage.Session{ID: "x", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 1000}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"x": {"1.3.6.1.2.1.1.3.0": {
		{at: now.Add(-time.Second), target: "10.0.0.1", value: ptr(7), typ: "TimeTicks"}}}})
	c := s.u.monitor.cards["x"]
	c.mode.Selected = modeRaw
	s.frame()
	s.push(&c.views["x|1.3.6.1.2.1.1.3.0"].csv)
	s.settle("the export", func() bool { return slices.Contains(s.said, "Visible window exported as CSV.") })
	b, _ := os.ReadFile(filepath.Join(dir, "out.csv"))
	if lines := strings.Split(string(b), "\n"); len(lines) != 2 || !strings.HasSuffix(lines[1], ",core,7,duration") {
		t.Errorf("exported %q", b)
	}
}

// A range of two hours or less is read whole, a longer one in about five
// hundred buckets of a minute or more; an end before the start is refused.
func TestAPastRangeIsLoaded(t *testing.T) {
	s := openMonitor(t)
	fake := &s.app.fakeMonitor
	sess := storage.Session{ID: "h", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 5000}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{})
	c := s.u.monitor.cards["h"]
	c.mode.Selected = modeRaw

	c.hist.from.SetText("2026-12-15T10:00")
	c.hist.to.SetText("2026-12-15T09:00")
	s.push(&c.hist.load)
	s.settle("the refusal", func() bool { return slices.Contains(s.said, "The end date must be after the start date.") })

	c.hist.to.SetText("2026-12-15T11:00")
	s.push(&c.hist.load)
	s.settle("the readings", func() bool { return c.hist.info != nil })
	if c.hist.info.aggregated || len(c.hist.points) != 2 || c.hist.oids[1] != "1.3.6.1.2.1.1.3.0" {
		t.Errorf("an hour came back as %+v", c.hist.info)
	}
	from := time.Date(2026, 12, 15, 10, 0, 0, 0, time.Local).UTC().Format("2006-01-02T15:04:05.000Z")
	if got := fake.asked(&fake.ranges); len(got) != 1 || !strings.HasPrefix(got[0], "h "+from+" ") {
		t.Errorf("asked %v", got)
	}
	s.frame()
	if c.views["hist|1.3.6.1.2.1.1.3.0"] == nil {
		t.Errorf("the loaded readings were not charted")
	}
	s.push(&c.hist.tableBtn)
	if !c.hist.showTable {
		t.Errorf("the table is not shown")
	}

	c.hist.from.SetText("2026-12-14T11:00")
	s.push(&c.hist.load)
	s.settle("the buckets", func() bool { return c.hist.info != nil && c.hist.info.aggregated })
	if got := fake.asked(&fake.ranges); !strings.HasSuffix(got[1], " 173") {
		t.Errorf("a day is read in buckets of %q, not 173 s", got[1])
	}
	if ch := s.u.historyLines(sess, c, "1.3.6.1.2.1.1.3.0", nil, modeRaw); len(ch.lines) != 1 || len(ch.lines[0].points) != 3 {
		t.Errorf("the buckets' line: %+v", ch.lines)
	}
	s.push(&c.hist.clear)
	if c.hist.info != nil || c.hist.buckets != nil {
		t.Errorf("Clear kept what was loaded")
	}
}

// A server gives a large session in steps where a window of its own reads it reading by
// reading: two hours of eight switches would be a hundred megabytes over the network.
func TestALargeSessionIsReadInStepsFromAServer(t *testing.T) {
	s := newShell(t, 1280)
	small := storage.Session{OID: loadOID, Targets: []string{"10.0.0.1"}, IntervalMs: 1000}
	large := small
	for i := range 40 {
		large.Targets = append(large.Targets, fmt.Sprintf("10.0.1.%d", i))
	}
	for _, c := range []struct {
		what   string
		of     storage.Session
		span   time.Duration
		joined bool
		steps  bool
	}{
		{"its own", large, rawHistoryLimit, false, false},
		{"a server's", large, rawHistoryLimit, true, true},
		{"ten minutes of it", large, 10 * time.Minute, true, false},
		{"a small one", small, rawHistoryLimit, true, false},
		{"a longer time", small, rawHistoryLimit + time.Second, false, true},
	} {
		s.u.team.now.Joined = c.joined
		if got := s.u.asSteps(c.of, c.span); got != c.steps {
			t.Errorf("%s: in steps %t", c.what, got)
		}
	}
}

// A session's alerts are the journal's threshold and reachability events for
// it, the newest first, what is journalled afterwards added as it comes.
func TestASessionsAlertsAreListed(t *testing.T) {
	s := openMonitor(t)
	for _, e := range []events.Event{
		{ID: "a", SessionID: "al", Category: "threshold", State: "open", Ts: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)},
		{ID: "b", SessionID: "other", Category: "threshold", State: "open"},
		{ID: "c", SessionID: "al", Category: "trap"},
		{ID: "d", SessionID: "al", Category: "reachability", State: "resolved"},
	} {
		s.app.add(e)
	}
	sess := storage.Session{ID: "al", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 5000}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{})
	c := s.u.monitor.cards["al"]
	s.settle("the alerts", func() bool { return len(c.alerts.items) == 2 })
	if c.alerts.items[0].ID != "d" || c.alerts.items[1].ID != "a" {
		t.Errorf("alerts %+v", c.alerts.items)
	}
	s.u.m.onEvent("event:new", events.Event{ID: "e", SessionID: "al", Category: "threshold", State: "open"})
	s.u.m.onEvent("event:new", events.Event{ID: "f", SessionID: "al", Category: "system"})
	s.frame()
	s.frame()
	if len(c.alerts.items) != 3 || c.alerts.items[0].ID != "e" {
		t.Errorf("after event:new %+v", c.alerts.items)
	}
}

// A card is laid out a chart at a time: a session a preset bound polls tens of
// readings, and drawn whole, every chart of it was drawn on every frame — 190
// MB for the first frame of the tab. The list draws the charts on screen.
func TestACardIsLaidOutAChartAtATime(t *testing.T) {
	s := openMonitor(t)
	p := &s.u.monitor
	now := time.Now()
	var oids []string
	series := map[string][]point{}
	for i := range 40 {
		oid := fmt.Sprintf("1.3.6.1.2.1.2.2.1.8.%d", i+1)
		oids = append(oids, oid)
		series[oid] = []point{{at: now, target: "10.0.0.1", value: ptr(1), typ: "INTEGER"}}
	}
	wall := storage.Session{ID: "wall", OID: strings.Join(oids, ","), Targets: []string{"10.0.0.1"}, IntervalMs: 5000, SnmpVersion: "v2c"}
	showSessions(s, []storage.Session{wall}, map[string]bool{"wall": true}, map[string]map[string][]point{"wall": series})

	if got := len(s.u.sessionCardPieces(s.u.snapshot(), wall)); got != len(oids)+2 {
		t.Fatalf("%d pieces, want the head, a chart each and the foot", got)
	}
	card := p.cards["wall"]
	drawn := len(card.views)
	if drawn == 0 || drawn >= len(oids)/2 {
		t.Errorf("%d charts of %d drawn on one screen", drawn, len(oids))
	}
	p.list.Position.First = len(oids)
	s.frame()
	if card.views["wall|"+oids[len(oids)-1]] == nil {
		t.Errorf("scrolled to the end, the last chart is not drawn: %d views", len(card.views))
	}
}

// A page of many sessions costs a frame what the few in sight do: a chart nobody sees is
// not worked out, nor its readings gone through.
func TestOnlyTheChartsInSightAreWorkedOut(t *testing.T) {
	s := openMonitor(t)
	begin := time.Now().Add(-time.Hour)
	frameOf := func(n int) uint64 {
		var sessions []storage.Session
		series := map[string]map[string][]point{}
		for i := range n {
			id := fmt.Sprint("s", i)
			sessions = append(sessions, storage.Session{ID: id, OID: "1.3.6.1.2.1.1.3.0,1.3.6.1.2.1.2.1.0", Targets: []string{"10.0.0.1"}, IntervalMs: 5000})
			series[id] = map[string][]point{}
			for _, oid := range sessions[i].OIDs() {
				for k := range keepPoints {
					series[id][oid] = append(series[id][oid], point{at: begin.Add(time.Duration(k) * time.Second), target: "10.0.0.1", value: ptr(float64(k)), typ: "Gauge32"})
				}
			}
		}
		showSessions(s, sessions, nil, series)
		s.frame()
		var was, is runtime.MemStats
		runtime.ReadMemStats(&was)
		for range 10 {
			s.frame()
		}
		runtime.ReadMemStats(&is)
		return (is.TotalAlloc - was.TotalAlloc) / 10
	}
	few, many := frameOf(4), frameOf(60)
	t.Logf("a frame allocates %d kB with four sessions and %d kB with sixty", few>>10, many>>10)
	if many > 3*few {
		t.Errorf("a frame allocates %d kB with sixty sessions and %d kB with four", many>>10, few>>10)
	}
}

// An outage is when nobody answered, from the first such round to the last before
// somebody did, in whatever order the readings of several OIDs come.
func TestAnOutageIsWhenNobodyAnswered(t *testing.T) {
	at := func(s int) time.Time { return time.Unix(1_700_000_000+int64(s), 0).UTC() }
	good := func(s int, target string) point { return point{at: at(s), target: target, value: ptr(1)} }
	bad := func(s int, target string) point { return point{at: at(s), target: target, err: "request timeout"} }
	for _, c := range []struct {
		name string
		ps   []point
		want [][2]time.Time
	}{
		{"nothing read", nil, nil},
		{"one of two is down", []point{good(0, "a"), bad(0, "b"), good(1, "a"), bad(1, "b")}, nil},
		{"both are, for two rounds", []point{good(0, "a"), good(0, "b"), bad(1, "a"), bad(1, "b"), bad(2, "a"), bad(2, "b"), good(3, "a"), bad(3, "b")},
			[][2]time.Time{{at(1), at(2)}}},
		{"it is still going on", []point{good(0, "a"), bad(1, "a"), bad(2, "a")}, [][2]time.Time{{at(1), at(2)}}},
		{"an OID after the other", []point{good(0, "a"), bad(1, "a"), good(2, "a"), good(0, "a"), bad(1, "a"), good(2, "a")},
			[][2]time.Time{{at(1), at(1)}}},
		{"an OID answered in that round", []point{bad(1, "a"), good(0, "a"), good(1, "a")}, nil},
	} {
		if got := outagesOf(c.ps); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
