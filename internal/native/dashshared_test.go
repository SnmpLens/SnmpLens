package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

const portsOID = "1.3.6.1.2.1.2.2.1.8.1"

// site are two devices of one dashboard: the load of the first, the ports of
// the second, then both loads in one chart.
func site() []storage.Session {
	at := func(part, y int, w preset.Widget) preset.Widget {
		w.Part, w.Layout = part, &preset.Layout{X: 0, Y: y, W: 6, H: 1}
		return w
	}
	part := func(id, target string, ws ...preset.Widget) storage.Session {
		return storage.Session{ID: id, Name: "Site", Active: true, Targets: []string{target}, IntervalMs: 10000, OID: loadOID,
			Preset: &storage.SessionPreset{Name: "Site", Board: "paris", Widgets: ws}}
	}
	both := preset.Widget{Kind: preset.KindChart, Title: "Loads", OIDs: []string{loadOID}}
	return []storage.Session{
		part("a", "10.0.0.1", at(4, 2, both), at(1, 0, preset.Widget{Kind: preset.KindValue, Title: "Load", OIDs: []string{loadOID}})),
		part("b", "10.0.0.2", at(7, 1, preset.Widget{Kind: preset.KindGrid, Title: "Ports", OIDs: []string{portsOID}}), at(4, 2, both)),
	}
}

func openSite(t *testing.T) *shell {
	s := openMonitor(t)
	sessions := site()
	s.app.fakeDash.bound = slices.Clone(sessions)
	showSessions(s, sessions, map[string]bool{"a": true, "b": true}, map[string]map[string][]point{})
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	return s
}

// What each device's session holds is a part of one page, in the page's order,
// and no page by itself.
func TestTheDevicesPartsAreOnePage(t *testing.T) {
	s := openSite(t)
	f := s.u.snapshot()
	if len(f.boards) != 1 || f.board.key != "shared:paris" || len(f.board.sessions) != 2 {
		t.Fatalf("%d dashboards, %q of %d devices", len(f.boards), f.board.key, len(f.board.sessions))
	}
	var titles []string
	for _, w := range f.board.widgets() {
		if titles = append(titles, w.Title); w.Absent {
			t.Errorf("%s is no device's", w.Title)
		}
	}
	if !slices.Equal(titles, []string{"Load", "Ports", "Loads"}) {
		t.Errorf("the page: %v", titles)
	}
	for i, want := range []struct {
		device  string
		several bool
		of      int
	}{{"10.0.0.1", false, 1}, {"10.0.0.2", false, 1}, {"", true, 2}} {
		if d := s.drawing(i); d.device != want.device || d.several != want.several || len(d.sessions) != want.of || len(d.readings) != want.of {
			t.Errorf("%s: of %q, several %v, %d devices, %d readings", d.w.Title, d.device, d.several, len(d.sessions), len(d.readings))
		}
	}
	if said := s.drawn(); !strings.Contains(said, "core") || !strings.Contains(said, "2 devices") {
		t.Errorf("whose they are is not said: %s", said)
	}

	// One bound from a preset beside it is its own.
	if got := boardsOf(append(site(), bench("c", "10.0.0.3")), groupKey); len(got) != 2 || got[1].key != "c" {
		t.Errorf("beside another: %+v", got)
	}
	// Its first session was deleted from the Monitor tab: the rest stays.
	if got := boardsOf(site()[1:], groupKey); len(got) != 1 || got[0].key != "shared:paris" {
		t.Errorf("one left: %+v", got)
	}
}

// An option goes to the devices the widget is of, and to no other.
func TestAnOptionIsWrittenWhereTheWidgetIs(t *testing.T) {
	s := openSite(t)
	e := s.openOptions(1)
	e.title.SetText("Every port")
	s.push(&e.save)
	s.settle("written", func() bool { return s.u.dash.form == nil })
	if got := s.app.fakeDash.board("b"); got.Shared != "paris" || len(got.Widgets) != 2 || got.Widgets[0].Title != "Every port" || got.Widgets[0].Part != 7 {
		t.Errorf("the ports' device: %+v", got)
	}
	if got := s.app.fakeDash.written("a"); got != nil {
		t.Errorf("the other: %+v", got)
	}
	e = s.openOptions(2)
	e.title.SetText("Both")
	s.push(&e.save)
	s.settle("written", func() bool { return s.u.dash.form == nil })
	if a, b := s.app.fakeDash.written("a"), s.app.fakeDash.written("b"); len(a) != 2 || len(b) != 2 || a[1].Title != "Both" || b[1].Title != "Both" {
		t.Errorf("of both: %+v, %+v", a, b)
	}
}

// A widget says which devices it is of, and one that was not on the dashboard
// joins it: its own session is made when it is saved.
func TestADeviceJoinsWithAWidget(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	s.app.fakeDash.rowsOf = 3
	d := s.arrange()
	a := s.adding(-1)
	_, others := a.offered(d)
	if !slices.Equal(a.of, []string{"10.0.0.1"}) || !slices.Contains(others, "10.0.0.2") {
		t.Fatalf("of %v, others %v", a.of, others)
	}
	s.choose(a, "ifOperStatus", "ifOperStatus")
	asked := len(s.app.fakeDash.asks)
	a.another.Selected = 1 + slices.Index(others, "10.0.0.2")
	s.frame()
	s.settle("both read", func() bool { return len(a.made) == 2 })
	if n := len(s.app.fakeDash.asks); n != asked+1 {
		t.Errorf("%d more questions: the first device had answered", n-asked)
	}
	s.push(clickOf(a.devices, "10.0.0.1"))
	if !slices.Equal(a.of, []string{"10.0.0.2"}) || len(a.made) != 1 {
		t.Fatalf("of %v, %d made: %s", a.of, len(a.made), a.problem)
	}
	s.push(clickOf(a.devices, "10.0.0.2"))
	if len(a.made) != 0 || a.problem == "" {
		t.Error("a widget of no device can be added")
	}
	s.push(clickOf(a.devices, "10.0.0.2"))
	s.settle("read", func() bool { return len(a.made) == 1 })
	s.push(&a.ok)
	if dr := s.drawing(4); dr.device != "10.0.0.2" || dr.several || len(dr.readings) != 3 || len(dr.readings[0].points) != 1 {
		t.Errorf("on the page: of %q, %+v", dr.device, dr.readings)
	}
	if got := d.staying(); !slices.Equal(got, []int{0, 1}) {
		t.Errorf("devices %v", got)
	}
	s.push(&d.undo.click)
	if got := d.staying(); !slices.Equal(got, []int{0}) || len(s.u.snapshot().board.widgets()) != 4 {
		t.Errorf("undone: %v", got)
	}
	s.push(&d.redo.click)

	// The next widget is of the same; a text is of none and goes with each.
	a = s.adding(-1)
	if !slices.Equal(a.of, []string{"10.0.0.2"}) {
		t.Errorf("the next is of %v", a.of)
	}
	s.push(clickOf(a.kinds, preset.KindText))
	a.body.SetText("The site")
	s.frame()
	s.push(&a.ok)

	s.push(&d.save)
	s.settle("saved", func() bool { return s.u.dash.draft == nil })
	fake := &s.app.fakeDash
	was := fake.board("a")
	if len(fake.created) != 1 || fake.of[0] != "10.0.0.2" {
		t.Fatalf("created on %v", fake.of)
	}
	made := fake.created[0]
	if was.Shared == "" || made.Shared != was.Shared || s.u.dash.sel != "shared:"+was.Shared {
		t.Errorf("shared: %q and %q, shown %q", was.Shared, made.Shared, s.u.dash.sel)
	}
	parts := func(ws []preset.Widget) (out []int) {
		for _, w := range ws {
			out = append(out, w.Part)
		}
		return out
	}
	if !slices.Equal(parts(was.Widgets), []int{1, 2, 3, 4, 6}) || !slices.Equal(parts(made.Widgets), []int{5, 6}) {
		t.Errorf("parts %v and %v", parts(was.Widgets), parts(made.Widgets))
	}
	if made.Name != "Server" || made.IntervalMs != 10000 || made.Widgets[1].Text != "The site" {
		t.Errorf("made: %+v", made)
	}
}

// What one device refuses is written nowhere.
func TestADashboardIsSavedForAllOrNone(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"))
	fake := &s.app.fakeDash
	fake.rowsOf = 2
	d := s.arrange()
	for _, target := range []string{"10.0.0.2", "10.0.0.3"} {
		a := s.adding(-1)
		a.of = []string{target}
		s.choose(a, "ifOperStatus", "ifOperStatus")
		s.push(&a.ok)
	}
	fake.down = map[string]bool{"10.0.0.3": true}
	s.push(&d.save)
	s.settle("refused", func() bool { return !d.saving })
	if s.u.dash.draft == nil || d.problem == "" {
		t.Fatal("a failure is not said")
	}
	if got := fake.board("a"); got.Shared != "" || len(got.Widgets) != 4 {
		t.Errorf("the first device: %+v", got)
	}
	if got := s.app.fakeMonitor.deleted; !slices.Equal(got, []string{"made"}) {
		t.Errorf("what was made is left: deleted %v", got)
	}
}

// A device with no widget left is no longer on the dashboard, and keeps what it
// read: its session stays by itself, stopped.
func TestADeviceLeavesWithItsLastWidget(t *testing.T) {
	s := openSite(t)
	d := s.arrange()
	if !slices.Equal(d.step().ids, []int{1, 7, 4}) || !d.open {
		t.Fatalf("the widgets keep their numbers: %v", d.step().ids)
	}
	a := s.adding(2)
	if !slices.Equal(a.of, []string{"10.0.0.1", "10.0.0.2"}) {
		t.Fatalf("the chart is of %v", a.of)
	}
	s.settle("read", func() bool { return len(a.made) == 2 })
	s.push(clickOf(a.devices, "10.0.0.2"))
	s.push(&a.ok)
	if got := d.staying(); len(got) != 2 {
		t.Errorf("the ports are its own still: %v", got)
	}
	d.remove(7)
	s.frame()
	s.push(&d.save)
	s.settle("saved", func() bool { return s.u.dash.draft == nil })
	fake := &s.app.fakeDash
	if got := fake.board("a"); got.Shared != "" || len(got.Widgets) != 2 || got.Widgets[0].Part != 0 {
		t.Errorf("the one that stays: %+v", got)
	}
	if got := fake.board("b"); got.Shared != "" || len(got.Widgets) != 2 || got.Widgets[0].Title != "Ports" || got.Widgets[0].Part != 0 {
		t.Errorf("the one that leaves: %+v", got)
	}
	if got := s.app.fakeMonitor.stopped; !slices.Equal(got, []string{"b"}) || len(s.app.fakeMonitor.deleted) != 0 {
		t.Errorf("stopped %v, deleted %v", got, s.app.fakeMonitor.deleted)
	}
	if s.u.dash.sel != "a" {
		t.Errorf("shown: %q", s.u.dash.sel)
	}
}

// The devices of one preset are the same page for each: no other joins them.
func TestAGroupTakesNoOtherDevice(t *testing.T) {
	s := openDashboard(t, bench("a", "10.0.0.1"), bench("b", "10.0.0.2"))
	s.app.fakeDash.rowsOf = 2
	s.arrange()
	a := s.adding(-1)
	if a.choice || !slices.Equal(a.of, []string{"10.0.0.1", "10.0.0.2"}) {
		t.Errorf("of %v, to choose %v", a.of, a.choice)
	}
}
