package native

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

const (
	loadOID = "1.3.6.1.4.1.2021.10.1.5.1"
	inOID   = "1.3.6.1.2.1.31.1.1.1.6.1"
)

// bench is a dashboard of a figure, a chart of a gauge and one of a counter,
// bound to a device.
func bench(id, target string, more ...string) storage.Session {
	ports := append([]string{"1.3.6.1.2.1.2.2.1.8.1"}, more...)
	return storage.Session{ID: id, Active: true, Targets: []string{target}, IntervalMs: 10000, OID: loadOID, Preset: &storage.SessionPreset{
		Name: "Server", File: "server.json", Widgets: []preset.Widget{
			{Kind: preset.KindValue, Title: "Load", OIDs: []string{loadOID}},
			{Kind: preset.KindChart, Title: "Load over time", OIDs: []string{loadOID}},
			{Kind: preset.KindChart, Title: "Traffic", OIDs: []string{inOID}},
			{Kind: preset.KindGrid, Title: "Ports", OIDs: ports, Labels: map[string]string{"1": "up", "2": "down"}},
		}}}
}

// openDashboard shows the sessions' dashboards, each with a minute of
// readings.
func openDashboard(t *testing.T, sessions ...storage.Session) *shell {
	s := openMonitor(t)
	s.u.tab.Selected = indexOf(tabDashboard) // the Monitoring page draws curves of its own
	s.frame()
	s.app.fakeDash.bound = slices.Clone(sessions)
	series := map[string]map[string][]point{}
	running := map[string]bool{}
	now := time.Now()
	for _, sess := range sessions {
		running[sess.ID] = true
		by := map[string][]point{}
		for i := range 7 {
			at := now.Add(time.Duration(i-6) * 10 * time.Second)
			by[loadOID] = append(by[loadOID], point{at: at, target: sess.Targets[0], value: ptr(float64(40 + i)), typ: "Gauge32"})
			by[inOID] = append(by[inOID], point{at: at, target: sess.Targets[0], value: ptr(float64(1000 * i)), rate: ptr(100), typ: "Counter64"})
		}
		for i, oid := range sess.Preset.Widgets[3].OIDs {
			by[oid] = []point{{at: now, target: sess.Targets[0], value: ptr(float64(1 + i%2)), typ: "Integer"}}
		}
		series[sess.ID] = by
	}
	showSessions(s, sessions, running, series)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	return s
}

func (s *shell) openOptions(i int) *widgetForm {
	s.t.Helper()
	s.push(&s.u.dash.card(cardKey(s.u.snapshot().board, i)).set)
	if s.u.dash.form == nil {
		s.t.Fatalf("widget %d has no options", i)
	}
	s.frame()
	return s.u.dash.form
}

// A form opened and saved writes the widget it was opened on: what it does not
// show is kept, and what is as usual is left unsaid.
func TestAWidgetNobodyTouchedIsWrittenAsItWas(t *testing.T) {
	dir := os.DirFS("../../presets")
	files, err := fs.Glob(dir, "*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no presets: %v", err)
	}
	said := func(w preset.Widget) string { b, _ := json.Marshal(w); return string(b) }
	check := func(name string, w preset.Widget) {
		form := &widgetForm{base: w}
		form.show(w)
		got, wrong := form.widget()
		if len(wrong) > 0 || said(got) != said(w) {
			t.Errorf("%s: %q becomes\n%s\nfrom\n%s", name, w.Title, said(got), said(w))
		}
	}
	for _, f := range files {
		raw, _ := fs.ReadFile(dir, f)
		var p preset.Preset
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		// As a session holds them: found on a device, and with what they
		// compute among their readings.
		found := map[int][]preset.Instance{}
		for i, w := range p.Widgets {
			if w.Discover != nil {
				found[i] = []preset.Instance{{Suffix: "1", Label: "eth0"}, {Suffix: "2", Label: "eth1"}}
			}
		}
		bound, _ := preset.Materialise(preset.Expand(p, found))
		for _, w := range bound.Widgets {
			check(f, w)
		}
	}
	two, no, none := 2, false, []string{}
	check("every option", preset.Widget{Kind: preset.KindChart, Title: "T", OIDs: []string{"1.3", "1.4"}, Unit: "%",
		Threshold: &preset.Threshold{WarnMax: ptr(70.5), Max: ptr(90), ForSeconds: 60, AlertEnabled: &no},
		View:      &preset.View{Size: "large", PeriodSec: 7200, Style: "bars", Stacked: true, FromZero: &no, Legend: &no, Colours: []int{0, 4}, Decimals: &two}})
	check("a rate with nothing beside it", preset.Widget{Kind: preset.KindRate, OIDs: []string{"1.3"}, View: &preset.View{Stats: &none, Spark: true}})
	check("a wall", preset.Widget{Kind: preset.KindGrid, OIDs: []string{"1.3"}, Labels: map[string]string{"1": "up", "10": "dormant", "2": "down"},
		States: map[string]string{"10": "warn"}, View: &preset.View{Sort: "worst", Problems: true}})
	check("a gauge", preset.Widget{Kind: preset.KindGauge, OIDs: []string{"1.3"}, Threshold: &preset.Threshold{WarnMin: ptr(5)},
		View: &preset.View{Shape: "bar", Min: ptr(-20), Max: ptr(60.5), Decimals: &two}})
	check("a ranking", preset.Widget{Kind: preset.KindRanking, OIDs: []string{"1.3"}, View: &preset.View{By: "p95", Sort: "lowest", Top: 7, PeriodSec: 900}})
	check("a table", preset.Widget{Kind: preset.KindTable, Rows: []preset.Instance{{Suffix: "1"}}, OIDs: []string{"1.3.1", "1.4.1"}, View: &preset.View{Top: 12, Sort: "name", Problems: true},
		Columns: []preset.Column{{Name: "State", OID: "1.3.{#}", Labels: map[string]string{"1": "up"}, States: map[string]string{"3": "bad"}},
			{Name: "Load", OID: "1.4.{#}", Unit: "%", Decimals: &two, Bar: true, Threshold: &preset.Threshold{Max: ptr(9), ForSeconds: 5, AlertEnabled: &no}}}})
	check("an availability", preset.Widget{Kind: preset.KindAvailability, OIDs: []string{"1.3"}, View: &preset.View{Goal: ptr(99.95), Sort: "worst"}})
	check("the events", preset.Widget{Kind: preset.KindEvents, View: &preset.View{Only: "incidents", Top: 3}})
	check("a text", preset.Widget{Kind: preset.KindText, Text: "# Title\n\n- one\n- two"})
}

func TestAWidgetIsSetFromItsCard(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	form := s.openOptions(1)
	s.push(form.style.Option(2))
	s.push(form.size.Option(2))
	form.stacked.Value = true
	single(&form.title, "Load, in bars")
	single(&form.warnMax, "45,5")
	single(&form.max, "60")
	s.frame()
	if !strings.Contains(s.drawn(), "LOAD, IN BARS") {
		t.Error("the widget is not shown as it would be")
	}
	s.push(&form.save)
	s.settle("saved", func() bool { return s.u.dash.form == nil })
	ws := s.app.fakeDash.written("a")
	if len(ws) != 4 {
		t.Fatalf("%d widgets written", len(ws))
	}
	w := ws[1]
	if w.Title != "Load, in bars" || w.View == nil || w.View.Style != "bars" || w.View.Size != "large" || !w.View.Stacked {
		t.Errorf("written: %+v %+v", w, w.View)
	}
	if w.Threshold == nil || *w.Threshold.WarnMax != 45.5 || *w.Threshold.Max != 60 || !w.Threshold.Alerts() {
		t.Errorf("limits: %+v", w.Threshold)
	}
	if ws[0].View != nil || ws[2].View != nil {
		t.Error("the other widgets changed")
	}
	s.frame()
	if !strings.Contains(s.drawn(), "LOAD, IN BARS") {
		t.Error("the dashboard is drawn as it was")
	}
}

// What a file may not say is said over the fields, and nothing is written.
func TestOptionsThatCannotBeAreSaid(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	form := s.openOptions(1)
	single(&form.max, "abc")
	s.push(&form.save)
	if len(form.problems) != 1 || form.problems[0] != "A field that takes a number holds something else." {
		t.Errorf("said: %q", form.problems)
	}
	single(&form.max, "10")
	single(&form.warnMax, "20")
	s.push(&form.save)
	if len(form.problems) != 1 || !strings.Contains(form.problems[0], "would never show") {
		t.Errorf("said: %q", form.problems)
	}
	if s.app.fakeDash.written("a") != nil {
		t.Error("written all the same")
	}
	// Escape is Cancel.
	s.press(key.NameEscape, 0)
	if s.u.dash.form != nil {
		t.Error("Escape leaves the options open")
	}
}

// The devices of one preset are one dashboard, whose options are every
// device's, each keeping its own ports.
func TestADashboardOfSeveralDevicesIsSetAsOne(t *testing.T) {
	a, b := bench("a", "10.0.0.1"), bench("b", "10.0.0.2", "1.3.6.1.2.1.2.2.1.8.2")
	s := openDashboard(t, a, b)
	f := s.u.snapshot()
	if len(f.boards) != 3 || f.boards[0].key != "group:a" || len(f.board.sessions) != 1 && f.board.key != "group:a" {
		t.Fatalf("boards: %+v", f.boards)
	}
	s.push(clickOf(s.u.dash.tabs, "group:a"))
	s.frame()
	f = s.u.snapshot()
	if !f.board.several() {
		t.Fatal("the devices are not drawn together")
	}
	if got := len(f.board.readings(3, f.series)); got != 3 {
		t.Errorf("the ports of both are %d cells", got)
	}
	form := s.openOptions(3)
	form.wrong.Value = true
	s.push(&form.save)
	s.settle("saved", func() bool { return s.u.dash.form == nil })
	for id, n := range map[string]int{"a": 1, "b": 2} {
		w := s.app.fakeDash.written(id)[3]
		if len(w.OIDs) != n || w.View == nil || !w.View.Problems {
			t.Errorf("%s: %+v", id, w)
		}
	}
	s.frame()
	if f = s.u.snapshot(); !f.board.several() {
		t.Error("set together, the devices are no longer drawn together")
	}

	// A device that refuses keeps the dialog, and says why.
	s.app.fakeDash.refuses = "b"
	form = s.openOptions(3)
	form.wrong.Value = false
	s.push(&form.save)
	s.settle("refused", func() bool { return len(form.problems) == 1 && !form.saving })
	if !strings.Contains(form.problems[0], "locked") || s.u.dash.form != form {
		t.Errorf("refused: %q", form.problems)
	}
	if w := s.app.fakeDash.written("a")[3]; w.View == nil || !w.View.Problems {
		t.Errorf("the first device keeps what the second refused: %+v", w.View)
	}
}

// The board shown is followed when it is no longer there.
func TestABoardGoneLeavesAnother(t *testing.T) {
	boards := boardsOf([]storage.Session{bench("a", "1"), bench("b", "2")}, groupKey)
	for key, want := range map[string]int{"group:a": 0, "a": 1, "b": 2, "gone": 0} {
		if got := boardAt(boards, key); got != want {
			t.Errorf("%s is at %d, want %d", key, got, want)
		}
	}
	other := bench("b", "2")
	other.Preset.Widgets[0].Title = "Something else"
	boards = boardsOf([]storage.Session{bench("a", "1"), other}, groupKey)
	if len(boards) != 2 || boards[boardAt(boards, "group:a")].key != "a" {
		t.Errorf("two dashboards set apart are %+v", boards)
	}
}

// The database is asked once for every curve of a period, and only for what
// the window does not hold.
func TestTheHistoryIsAskedOnceAPeriod(t *testing.T) {
	sess := bench("a", "10.0.0.1")
	sess.Preset.Widgets[0].View = &preset.View{PeriodSec: 3600, Spark: true}
	sess.Preset.Widgets[1].View = &preset.View{PeriodSec: 3600}
	sess.Preset.Widgets[2].View = &preset.View{PeriodSec: 3600}
	s := openDashboard(t, sess)
	fake := &s.app.fakeDash
	s.settle("asked", func() bool { return len(fake.readings()) > 0 })
	s.settle("read", func() bool {
		p := s.u.dash.past[pastKey{"a", time.Hour, pastFigures}]
		return p != nil && p.byOID != nil
	})
	for range 5 {
		s.frame()
	}
	want := fmt.Sprintf("a [%s %s] 15s", inOID, loadOID)
	if got := fake.readings(); !slices.Equal(got, []string{want}) {
		t.Errorf("asked %q, want %q", got, want)
	}
	// The page looked at over a day: every curve again, once.
	s.u.dash.period.Selected = 1 + slices.Index(periods, 86400)
	s.frame()
	s.settle("a day read", func() bool {
		p := s.u.dash.past[pastKey{"a", 24 * time.Hour, pastFigures}]
		return p != nil && p.byOID != nil
	})
	s.frame()
	if got := fake.readings(); len(got) != 2 || !strings.HasSuffix(got[1], " 300s") {
		t.Errorf("asked %q", got)
	}
}

// A database that refuses is not asked at every frame, and says so once.
func TestADatabaseThatRefusesIsAskedAgainLater(t *testing.T) {
	sess := bench("a", "10.0.0.1")
	s := openMonitor(t)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	s.app.fakeDash.readErr = fs.ErrPermission
	now := time.Now()
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"a": {loadOID: {{at: now, value: ptr(1), typ: "Gauge32"}}}})
	key := pastKey{"a", 10 * time.Minute, pastFigures}
	s.settle("refused", func() bool { p := s.u.dash.past[key]; return p != nil && p.failed })
	for range 5 {
		s.frame()
	}
	if n := len(s.app.fakeDash.readings()); n != 1 {
		t.Errorf("asked %d times", n)
	}
	s.u.dash.past[key].asked = now.Add(-time.Hour)
	s.frame()
	s.settle("asked again", func() bool { return len(s.app.fakeDash.readings()) == 2 })
}

func TestCellsAreColouredSortedAndKept(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1", "1.3.6.1.2.1.2.2.1.8.2", "1.3.6.1.2.1.2.2.1.8.10"))
	f := s.u.snapshot()
	kinds := func(w preset.Widget) string {
		var out []string
		for _, b := range s.u.blocks(s.u.drawingOf(f, 3, &w, s.u.dash.card("x"))) {
			for _, c := range b.cells {
				out = append(out, fmt.Sprintf("%s=%s/%d", c.name, c.word, c.kind))
			}
		}
		return strings.Join(out, " ")
	}
	w := f.board.widgets()[3]
	good, bad, warn, none := int(kit.StateGood), int(kit.StateBad), int(kit.StateWarn), int(kit.StateValue)
	if got, want := kinds(w), fmt.Sprintf("1=up/%d 2=down/%d 10=up/%d", good, bad, good); got != want {
		t.Errorf("as the device gives them: %s, want %s", got, want)
	}
	w.View = &preset.View{Sort: preset.SortWorst}
	if got := kinds(w); !strings.HasPrefix(got, "2=down") {
		t.Errorf("the worst first: %s", got)
	}
	w.View = &preset.View{Sort: preset.SortHighest}
	if got := kinds(w); !strings.HasPrefix(got, "2=down") {
		t.Errorf("the highest first: %s", got)
	}
	w.View = &preset.View{Problems: true}
	if got := kinds(w); got != fmt.Sprintf("2=down/%d", bad) {
		t.Errorf("only the problems: %s", got)
	}
	// A colour given to a state wins over its word, and over a limit.
	w.View, w.States = nil, map[string]string{"2": preset.StateNone, "1": preset.StateWarn}
	w.Threshold = &preset.Threshold{Max: ptr(1)}
	if got, want := kinds(w), fmt.Sprintf("1=up/%d 2=down/%d 10=up/%d", warn, none, warn); got != want {
		t.Errorf("with colours of its own: %s, want %s", got, want)
	}
	// Figures: a first level, then the band.
	w.Labels, w.States = nil, nil
	w.Threshold = &preset.Threshold{WarnMax: ptr(0.5), Max: ptr(1.5)}
	two := 2
	w.View = &preset.View{Decimals: &two}
	if got, want := kinds(w), fmt.Sprintf("1=1.00/%d 2=2.00/%d 10=1.00/%d", warn, bad, warn); got != want {
		t.Errorf("figures: %s, want %s", got, want)
	}
}

func TestAFigureHasTheDecimalsAsked(t *testing.T) {
	for _, c := range []struct {
		object, typ, unit string
		rate              bool
		digits            int
		v                 float64
		want              string
	}{
		{"x", "Gauge32", "%", false, 0, 12.6, "13 %"},
		{"x", "Gauge32", "%", false, 3, 12.6, "12.600 %"},
		{"x", "Gauge32", "V", false, 1, 230, "230.0 V"},
		{"ifHCInOctets", "Counter64", "", true, 3, 125e6, "1.000 Gbit/s"},
		{"x", "Gauge32", "", false, 0, 1534, "2 k"},
		{"x", "TimeTicks", "", false, 3, 100, duration(100)}, // a time is not a number of decimals
	} {
		if got := formatter(countedBy{name: c.object}, c.typ, c.unit, c.rate, &c.digits)(c.v); got != c.want {
			t.Errorf("%v %s in %q with %d is %q, want %q", c.v, c.object, c.unit, c.digits, got, c.want)
		}
	}
}

// What a figure counts is what its MIB says; a name is read only where it says nothing.
func TestAFigureIsDrawnInTheUnitOfItsMib(t *testing.T) {
	in := func(name, units, hint string) countedBy {
		return countedBy{name, mib.Writing{Units: units, Hint: hint}.Measure()}
	}
	for _, c := range []struct {
		o         countedBy
		typ, unit string
		rate      bool
		v         float64
		want      string
	}{
		{in("ifHCInOctets", "", ""), "Counter64", "", true, 125e6, "1.0 Gbit/s"},
		{in("ifHCInOctets", "", ""), "Counter64", "", false, 2048, "2.0 KiB"},
		{in("xReceived", "octets", ""), "Counter64", "", true, 125e6, "1.0 Gbit/s"},
		{in("xBytesSent", "kilobits per second", ""), "Gauge32", "", false, 1200, "1200 kbit/s"},
		{in("laLoadInt", "", ""), "Integer", "", false, 35, "35"}, // a load is no percentage by its name
		{in("xUsage", "packets", ""), "Gauge32", "", false, 1534, "1.5 k packets"},
		{in("xUsage", "percent", ""), "Gauge32", "", false, 42, "42.0 %"},
		{in("xSignal", "0.1 dBm", ""), "Integer", "", false, -235, "-235 × 0.1 dBm"},
		{in("xVolts", "volts", "d-2"), "Integer", "", false, 23000, "23000 × 0.01 V"},
		{in("xRatio", "", "d-1"), "Integer", "", false, 7, "7 × 0.1"},
		{in("xPeriod", "500ms", ""), "Integer", "", false, 4, "4 (500ms)"},
		{in("xTemp", "degrees Celsius", ""), "Integer", "", false, 21, "21 °C"},
		{in("xTemp", "degrees Celsius", ""), "Integer", "K", false, 21, "21 K"}, // what the preset says wins
		{in("xPackets", "packets", ""), "Counter32", "", true, 1534, "1.53 kpkt/s"},
		{in("xErrors", "errors", ""), "Counter32", "", true, 2, "2 /s"},
		{in("xUpTime", "hundredths of a second", ""), "TimeTicks", "", false, 6000, "1m 0s"},
	} {
		if got := formatter(c.o, c.typ, c.unit, c.rate, nil)(c.v); got != c.want {
			t.Errorf("%v of %+v, rate %v in %q: %q, want %q", c.v, c.o, c.rate, c.unit, got, c.want)
		}
	}
}

func TestAMapSaysWhatItIsMissing(t *testing.T) {
	sess := bench("a", "10.0.0.1")
	drawing := func(background string) preset.Widget {
		return preset.Widget{Kind: preset.KindMap, Title: "Rack", OIDs: []string{loadOID},
			Map: &preset.Map{Background: background, Shapes: []preset.Shape{{Type: preset.ShapeDot, X: 50, Y: 50, OID: loadOID}}}}
	}
	sess.Preset.Widgets = append(sess.Preset.Widgets, drawing("rack.png"), drawing("gone.png"))
	s := openMonitor(t)
	s.app.fakeDash.picture = "rack.png"
	s.size.Y = 2400
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"a": {}})
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	s.settle("both read", func() bool {
		a, b := s.u.dash.pictures["rack.png"], s.u.dash.pictures["gone.png"]
		return a != nil && a.ready && b != nil && b.missing
	})
	s.frame()
	if text := s.drawn(); !strings.Contains(text, "The background gone.png is not in your") || strings.Contains(text, "rack.png is not") {
		t.Errorf("drawn: %s", text)
	}
}

// A chart alone over the page: by its button, back by the same or by Escape.
func TestAChartIsShownAlone(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	card := s.u.dash.card("a/1")
	s.push(&card.enlarge)
	s.frame()
	if text := s.drawn(); !strings.Contains(text, "Drag to zoom in") || strings.Contains(text, "TRAFFIC") {
		t.Errorf("drawn: %s", text)
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if !strings.Contains(s.drawn(), "TRAFFIC") {
		t.Error("Escape does not bring the dashboard back")
	}
}
