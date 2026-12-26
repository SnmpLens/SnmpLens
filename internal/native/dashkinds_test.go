package native

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

const portState = "1.3.6.1.2.1.2.2.1.8."

var portWords = map[string]string{"1": "up", "2": "down", "7": "testing"}

// boardOf shows one dashboard of the widgets given over the devices given, each
// with what series says it answered.
func boardOf(t *testing.T, ws []preset.Widget, series map[string]map[string][]point) *shell {
	s := openMonitor(t)
	var sessions []storage.Session
	running := map[string]bool{}
	by := map[string]map[string][]point{}
	for i, target := range slices.Sorted(func(yield func(string) bool) {
		for k := range series {
			if !yield(k) {
				return
			}
		}
	}) {
		id := string(rune('a' + i))
		sessions = append(sessions, storage.Session{ID: id, Active: true, Targets: []string{target}, IntervalMs: 10000,
			Preset: &storage.SessionPreset{Name: "Switch", File: "switch.json", Widgets: slices.Clone(ws)}})
		running[id] = true
		by[id] = series[target]
		for _, ps := range series[target] {
			for j := range ps {
				ps[j].target = target
			}
		}
	}
	s.app.fakeDash.bound = slices.Clone(sessions)
	showSessions(s, sessions, running, by)
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	if len(sessions) > 1 {
		s.push(clickOf(s.u.dash.tabs, "group:a"))
		s.frame()
	}
	return s
}

func (s *shell) drawing(i int) drawing {
	f := s.u.snapshot()
	w := f.board.widgets()[i]
	return s.u.drawingOf(f, i, &w, &dashCard{})
}

// readAt are readings ten seconds apart, the last one now.
func readAt(typ string, now time.Time, values ...float64) []point {
	out := make([]point, len(values))
	for i, v := range values {
		out[i] = point{at: now.Add(time.Duration(i-len(values)+1) * 10 * time.Second), value: ptr(v), typ: typ}
	}
	return out
}

func TestAStripSaysWhatAStateWasAndWhatNobodyRead(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	ps := readAt("Integer", now, 1, 1, 2, 2, 2, 1, 1, 1, 1, 1)
	ps[8].value, ps[8].err = nil, "timeout"
	for i := range ps[:5] { // five minutes nobody read
		ps[i].at = ps[i].at.Add(-5 * time.Minute)
	}
	w := preset.Widget{Kind: preset.KindTimeline, OIDs: []string{portState + "1"}, Labels: portWords}
	s := boardOf(t, []preset.Widget{w}, map[string]map[string][]point{"10.0.0.1": {portState + "1": ps}})
	strip := s.u.stripOf(s.drawing(0), s.drawing(0).readings[0])
	var said []string
	for _, x := range strip.stretches {
		said = append(said, fmt.Sprintf("%s %v", x.word, x.to.Sub(x.from)))
	}
	if want := []string{"up 20s", "down 30s", "up 30s", "No answer 10s", "up 10s"}; !slices.Equal(said, want) {
		t.Errorf("said %q, want %q", said, want)
	}
	if gap := strip.stretches[2].from.Sub(strip.stretches[1].to); gap < 4*time.Minute {
		t.Errorf("what nobody read is %v long", gap)
	}
	if share, _ := strip.share(); share != 60 {
		t.Errorf("it was well %v %% of the readings, want 60", share)
	}
}

// What the window does not hold is the database's, a step at a time; what came
// since goes on from it, once.
func TestAStripGoesOnFromTheDatabase(t *testing.T) {
	now := time.Now().Truncate(time.Minute)
	one, two := int64(1), int64(2)
	p := &past{to: now.Add(-time.Minute), step: 5 * time.Minute, oids: []string{"x"}}
	bucket := func(back time.Duration, state *int64, n, errs int) storage.StateBucket {
		return storage.StateBucket{OID: "x", Timestamp: now.Add(-back).UTC().Format(time.RFC3339), State: state, Count: n, Errors: errs}
	}
	p.takeStates([]storage.StateBucket{bucket(30*time.Minute, &one, 20, 0), bucket(30*time.Minute, &two, 10, 0), bucket(25*time.Minute, nil, 30, 30), bucket(5*time.Minute, &one, 24, 0)})
	r := reading{session: &storage.Session{IntervalMs: 10000}, oid: "x", points: readAt("Integer", now, 1, 1, 1, 1, 1, 1, 1, 1, 2)}
	steps := statesOf(r, p, now.Add(-time.Hour))
	n := 0
	for _, st := range steps {
		for _, c := range st.counts {
			n += c.n
		}
	}
	// 84 the database counted, and the six read since.
	if len(steps[0].counts) != 2 || !steps[1].counts[0].failed || n != 84+6 {
		t.Errorf("%d readings in %+v", n, steps)
	}
	if again := statesOf(r, p, now.Add(-time.Hour)); len(again) != len(steps) || again[len(again)-1].counts[0].n != steps[len(steps)-1].counts[0].n {
		t.Error("read again, there are more of them")
	}
}

func TestAShareIsNeverRoundedUpToAllOfIt(t *testing.T) {
	two, none := 2, 0
	for _, c := range []struct {
		share    float64
		decimals *int
		want     string
	}{{100, nil, "100 %"}, {99.996, nil, "99.99 %"}, {99.96, &none, "99 %"}, {100, &two, "100.00 %"}, {98.765, nil, "98.77 %"}, {0, nil, "0.00 %"}} {
		if got := shareText(c.share, c.decimals); got != c.want {
			t.Errorf("%v: %s, want %s", c.share, got, c.want)
		}
	}
}

func TestAnAvailabilityWithoutStatesIsWhetherItAnswered(t *testing.T) {
	now := time.Now()
	ps := readAt("Gauge32", now, 1, 2, 3, 4)
	ps[1].value, ps[1].err = nil, "timeout"
	s := boardOf(t, []preset.Widget{{Kind: preset.KindAvailability, Title: "Answers", OIDs: []string{loadOID}, View: &preset.View{Goal: ptr(80)}}},
		map[string]map[string][]point{"10.0.0.1": {loadOID: ps}})
	s.settle("asked", func() bool { return len(s.app.fakeDash.readings()) > 0 })
	if got := s.app.fakeDash.readings()[0]; !strings.HasSuffix(got, "states false") {
		t.Errorf("asked %q: a state a figure", got)
	}
	if said := s.drawn(); !strings.Contains(said, "75.00 %") || !strings.Contains(said, "Down for 10") {
		t.Errorf("drawn:\n%s", said)
	}
}

func tableOf(ports ...string) preset.Widget {
	w := preset.Widget{Kind: preset.KindTable, Title: "Ports", Columns: []preset.Column{
		{Name: "State", OID: portState + "{#}", Labels: portWords},
		{Name: "Load", OID: "1.3.6.1.4.1.99.1.{#}", Unit: "%", Bar: true, Threshold: &preset.Threshold{WarnMax: ptr(70), Max: ptr(90)}}}}
	for _, p := range ports {
		w.Rows = append(w.Rows, preset.Instance{Suffix: p, Label: "GigabitEthernet0/" + p})
		for _, c := range w.Columns {
			w.OIDs = append(w.OIDs, c.Reading(p))
		}
	}
	return w
}

func TestATableIsALinePerPort(t *testing.T) {
	now := time.Now()
	answers := func(states, loads []float64) map[string][]point {
		out := map[string][]point{}
		for i := range states {
			p := strconv.Itoa(i + 1)
			out[portState+p] = readAt("Integer", now, states[i])
			out["1.3.6.1.4.1.99.1."+p] = readAt("Gauge32", now, loads[i])
		}
		return out
	}
	w := tableOf("1", "2", "3")
	s := boardOf(t, []preset.Widget{w}, map[string]map[string][]point{
		"10.0.0.1": answers([]float64{1, 2, 1}, []float64{20, 0, 95}), "10.0.0.2": answers([]float64{1, 1, 1}, []float64{75, 1, 2})})
	lines := func(v *preset.View) string {
		d := s.drawing(0)
		d.w.View = v
		d.view = d.w.Drawn()
		var out []string
		for _, l := range s.u.tableLinesOf(d).rows {
			out = append(out, l.device+" "+l.name+" "+l.cells[0].word+" "+l.cells[1].word)
		}
		return strings.Join(out, ", ")
	}
	for _, c := range []struct {
		what string
		view *preset.View
		want string
	}{
		{"as the devices give them", nil, "core Gi0/1 up 20 %, core Gi0/2 down 0 %, core Gi0/3 up 95 %, 10.0.0.2 Gi0/1 up 75 %, 10.0.0.2 Gi0/2 up 1 %, 10.0.0.2 Gi0/3 up 2 %"},
		{"the worst, three of them", &preset.View{Sort: "worst", Top: 3}, "core Gi0/2 down 0 %, core Gi0/3 up 95 %, 10.0.0.2 Gi0/1 up 75 %"},
		{"only what is wrong", &preset.View{Problems: true}, "core Gi0/2 down 0 %, core Gi0/3 up 95 %, 10.0.0.2 Gi0/1 up 75 %"},
		{"by name", &preset.View{Sort: "name", Top: 2}, "core Gi0/1 up 20 %, 10.0.0.2 Gi0/1 up 75 %"},
	} {
		if got := lines(c.view); strings.ReplaceAll(got, ".0 %", " %") != c.want {
			t.Errorf("%s: %s, want %s", c.what, got, c.want)
		}
	}
	d := s.drawing(0)
	rows := s.u.tableLinesOf(d).rows
	if a, b := rows[0].cells[1], rows[2].cells[1]; a.part != 0.2 || b.part != 0.95 || b.kind != kit.StateBad || rows[3].cells[1].kind != kit.StateWarn {
		t.Errorf("bars of a hundred: %+v %+v", a, b)
	}
	if said := s.drawn(); !strings.Contains(said, "Gi0/3") || !strings.Contains(said, "Device") {
		t.Errorf("drawn:\n%s", said)
	}
}

// Set for two devices, a table's columns are both's, and its lines each one's.
func TestATablesColumnsAreSet(t *testing.T) {
	a, b := bench("a", "10.0.0.1"), bench("b", "10.0.0.2")
	a.Preset.Widgets = append(a.Preset.Widgets, tableOf("1", "2"))
	b.Preset.Widgets = append(b.Preset.Widgets, tableOf("1", "2", "3"))
	s := openDashboard(t, a, b)
	s.push(clickOf(s.u.dash.tabs, "group:a"))
	s.frame()
	if !s.u.snapshot().board.several() {
		t.Fatal("two switches of other sizes are not drawn together")
	}
	form := s.openOptions(4)
	s.push(form.column.Option(1))
	c := form.columns[1]
	single(&c.name, "Use")
	single(&c.max, "abc")
	s.push(&form.save)
	if len(form.problems) != 1 {
		t.Fatalf("said %q", form.problems)
	}
	single(&c.max, "85")
	c.bar.Value = false
	s.push(&form.save)
	s.settle("saved", func() bool { return s.u.dash.form == nil })
	for id, n := range map[string]int{"a": 2, "b": 3} {
		w := s.app.fakeDash.written(id)[4]
		if len(w.Rows) != n || len(w.OIDs) != 2*n || w.Columns[1].Name != "Use" || w.Columns[1].Bar || *w.Columns[1].Threshold.Max != 85 || w.Columns[0].Name != "State" {
			t.Errorf("%s: %+v", id, w)
		}
	}
}

func TestARankingKeepsTheHighest(t *testing.T) {
	now := time.Now()
	w := preset.Widget{Kind: preset.KindRanking, Title: "Busiest", OIDLabels: map[string]string{}}
	series := map[string][]point{}
	for i := range 12 {
		oid := "1.3.6.1.2.1.31.1.1.1.6." + strconv.Itoa(i+1)
		w.OIDs = append(w.OIDs, oid)
		w.OIDLabels[oid] = "GigabitEthernet0/" + strconv.Itoa(i+1)
		// The first is the busiest now, and the last was on average.
		ps := readAt("Counter64", now, 1, 2, 3)
		for k := range ps {
			ps[k].rate = ptr(float64(100 * (i + 1)))
		}
		ps[2].rate = ptr(float64(100 - i))
		series[oid] = ps
	}
	s := boardOf(t, []preset.Widget{w}, map[string]map[string][]point{"10.0.0.1": series})
	names := func(v *preset.View) (string, int) {
		d := s.drawing(0)
		d.w.View = v
		d.view = d.w.Drawn()
		rows, of, _ := s.u.rankedOf(d)
		var out []string
		for _, r := range rows {
			out = append(out, r.name)
		}
		return strings.Join(out, " "), of
	}
	if got, of := names(&preset.View{Top: 3}); got != "Gi0/1 Gi0/2 Gi0/3" || of != 12 {
		t.Errorf("now: %s of %d", got, of)
	}
	if got, _ := names(&preset.View{Top: 3, By: "avg"}); got != "Gi0/12 Gi0/11 Gi0/10" {
		t.Errorf("on average: %s", got)
	}
	if got, _ := names(&preset.View{Top: 2, Sort: "lowest"}); got != "Gi0/12 Gi0/11" {
		t.Errorf("the lowest: %s", got)
	}
	if said := s.drawn(); !strings.Contains(said, "10 of 12") || strings.Contains(said, "Gi0/11") {
		t.Errorf("drawn:\n%s", said)
	}
}

func TestAGaugeHasEnds(t *testing.T) {
	now := time.Now()
	s := boardOf(t, []preset.Widget{{Kind: preset.KindGauge, OIDs: []string{loadOID}}}, map[string]map[string][]point{"10.0.0.1": {loadOID: readAt("Gauge32", now, 3, 37, 12)}})
	for _, c := range []struct {
		what   string
		w      preset.Widget
		lo, hi float64
	}{
		{"as far as it went", preset.Widget{}, 0, 40},
		{"a percentage", preset.Widget{Unit: "%"}, 0, 100},
		{"what it says", preset.Widget{Unit: "%", View: &preset.View{Min: ptr(10), Max: ptr(20)}}, 10, 20},
		{"up to its limits", preset.Widget{Threshold: &preset.Threshold{WarnMax: ptr(60), Max: ptr(80)}}, 0, 80},
	} {
		c.w.Kind, c.w.OIDs = preset.KindGauge, []string{loadOID}
		f := s.u.snapshot()
		d := s.u.drawingOf(f, 0, &c.w, &dashCard{})
		if lo, hi := s.u.gaugeEnds(d, d.readings[0], 1); lo != c.lo || hi < c.hi || hi > c.hi*1.5 {
			t.Errorf("%s: %v to %v, want %v to %v", c.what, lo, hi, c.lo, c.hi)
		}
	}
}

func TestTheEventsOfADeviceAreFollowed(t *testing.T) {
	now := time.Now()
	s := openMonitor(t)
	s.app.fakeDash.journal = []events.Event{{ID: "1", Ts: now.UTC().Format(time.RFC3339), Severity: "major", Category: "trap", Source: "10.0.0.1", Summary: "linkDown"}}
	sess := storage.Session{ID: "a", Targets: []string{"10.0.0.1"}, IntervalMs: 10000, Preset: &storage.SessionPreset{Name: "x", File: "x.json",
		Widgets: []preset.Widget{{Kind: preset.KindEvents, Title: "Traps", View: &preset.View{Only: "traps", Top: 4}}, {Kind: preset.KindValue, OIDs: []string{loadOID}}}}}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"a": {loadOID: readAt("Gauge32", now, 1)}})
	s.u.tab.Selected = indexOf(tabDashboard)
	s.settle("the journal", func() bool { return strings.Contains(s.drawn(), "linkDown") })
	for range 5 {
		s.frame()
	}
	want := "events of [10.0.0.1] [trap] at most 4"
	if got := s.app.fakeDash.readings(); !slices.Equal(got, []string{want}) {
		t.Errorf("asked %q, want %q once", got, want)
	}
	// Something is journalled: asked again, and not twice in a moment.
	s.u.eventsMoved()
	s.frame()
	if n := len(s.app.fakeDash.readings()); n != 1 {
		t.Errorf("asked again at once, %d times", n)
	}
	for _, e := range s.u.dash.events {
		e.asked = now.Add(-eventsPause)
	}
	s.settle("asked again", func() bool { return len(s.app.fakeDash.readings()) == 2 })
	s.push(clickOf(s.u.dash.card(cardKey(s.u.snapshot().board, 0)).open, "1"))
	s.frame()
	if tabs[s.u.tab.Selected].id != tabEvents || s.u.events.search.Text() != "10.0.0.1" {
		t.Errorf("the tab is %d, on %q", s.u.tab.Selected, s.u.events.search.Text())
	}
}

// A title and nothing under it is a heading, as high as one; with a text, a
// card.
func TestATextIsAHeadingOrACard(t *testing.T) {
	now := time.Now()
	lay := func(y int) *preset.Layout { return &preset.Layout{Y: y, W: 12, H: 1} }
	s := boardOf(t, []preset.Widget{
		{Kind: preset.KindText, Title: "Uplinks", Layout: lay(0)},
		{Kind: preset.KindText, Title: "Who to call", Text: "## At night\n\n- **the person on call**", Layout: lay(1)},
		{Kind: preset.KindValue, OIDs: []string{loadOID}, Layout: lay(2)},
	}, map[string]map[string][]point{"10.0.0.1": {loadOID: readAt("Gauge32", now, 1)}})
	said := strings.ReplaceAll(s.drawn(), "\n", " ") // a paragraph is drawn a word at a time
	for _, want := range []string{"Uplinks", "WHO TO CALL", "At night", "the person on call"} {
		if !strings.Contains(said, want) {
			t.Errorf("%q is not drawn:\n%s", want, said)
		}
	}
	gtx := s.gtx
	gtx.Constraints = layout.Exact(s.size)
	if a, b := s.u.natural(gtx, s.drawing(0), 600), s.u.natural(gtx, s.drawing(1), 600); a != gtx.Dp(headingH) || b <= a {
		t.Errorf("a heading is %d high and a text %d", a, b)
	}
}
