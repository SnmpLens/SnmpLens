package native

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

// The usual columns are those there is something to say in: what a target is once one was
// asked, when it was added once that was written down.
func TestTheUsualColumnsOfTheTargets(t *testing.T) {
	s, d := openedTargets(t, 1500)
	if slices.Contains(d.cols, colKind) || slices.Contains(d.cols, colAdded) {
		t.Fatalf("columns with nothing in them: %v", d.cols)
	}
	s.u.adoptTargetsSaid("")
	s.app.who = devicesheet.Who{Name: "sw-core", Kind: "switch", Vendor: "ciscoSystems", Model: "C9300-24T", Up: 50 * time.Hour}
	s.u.testTargets("10.0.0.1")
	s.settle("the test", func() bool { return s.u.tests.total == 0 && slices.Contains(d.cols, colKind) })
	if text := s.drawn(); !strings.Contains(text, "ciscoSystems · C9300-24T") {
		t.Errorf("the panel says %q", text)
	}
	s.settle("what it said, written", func() bool { return strings.Contains(s.app.stateOf(app.TargetsSaidKey), `"C9300-24T"`) })

	if err := s.u.changeTargets(func(b *app.TargetBook) error { return b.Add("10.0.0.77", "", "", "") }); err != nil {
		t.Fatal(err)
	}
	s.frame()
	s.frame()
	if !slices.Contains(d.cols, colAdded) || s.u.targetText(app.Target{Address: "10.0.0.77"}, colAdded) == "" {
		t.Errorf("a target was added today: %v", d.cols)
	}
	// Those of nobody knows when are last, whichever way the column is sorted.
	for _, last := range []bool{false, true} {
		d.sortBy, d.sortEnd, d.stale = colAdded, last, true
		s.frame()
		s.frame()
		if first := d.rows[d.table.Rows()[0]].Address; first != "10.0.0.77" {
			t.Errorf("sorted by when they were added (%v), %s is the first", last, first)
		}
	}
}

// A column ticked in the panel is shown with those that were there, kept for the next
// session, and gone with one press.
func TestColumnsAreChosen(t *testing.T) {
	s, d := openedTargets(t, 1500)
	usual := slices.Clone(d.cols)
	s.push(&d.columns.open)
	if !d.columns.pop.IsOpen() || d.columns.on[colVendor].Value || !d.columns.on[colState].Value {
		t.Fatalf("the panel: open %v, %v", d.columns.pop.IsOpen(), d.columns.kept())
	}
	s.tick(&d.columns.on[colVendor])
	s.tick(&d.columns.on[colChanged])
	s.tick(&d.columns.on[colState])
	s.frame()
	want := append(slices.DeleteFunc(slices.Clone(usual), func(c int) bool { return c == colState }), colVendor, colChanged)
	slices.Sort(want)
	if !slices.Equal(d.cols, want) {
		t.Fatalf("columns %v, want %v", d.cols, want)
	}
	s.press(key.NameEscape, 0)
	if d.columns.pop.IsOpen() || !d.open {
		t.Errorf("Escape: the panel open %v, the window %v", d.columns.pop.IsOpen(), d.open)
	}

	// The window closed and opened again, then another session.
	s.u.closeTargets()
	s.u.openTargets(true)
	s.frame()
	s.frame()
	if !slices.Equal(d.cols, want) {
		t.Errorf("opened again: %v", d.cols)
	}
	var again columnPick
	again.adopt(readNativeLayout(`{"targetsShown":["address","` + strings.Join(d.columns.kept()[1:], `","`) + `","nothing"]}`).TargetsShown)
	if !again.chosen || !slices.Equal(again.kept(), d.columns.kept()) {
		t.Errorf("kept %v, read %v", d.columns.kept(), again.kept())
	}

	// Every one of them, in a window too narrow for them: they scroll across.
	for c := range d.columns.on {
		d.columns.on[c].Value = true
	}
	d.stale = true
	s.size.X = 900
	s.frame()
	s.frame()
	if len(d.cols) != columnsThere {
		t.Errorf("all of them: %v", d.cols)
	}
	s.push(&d.columns.open)
	s.push(&d.columns.usual)
	s.size.X = 1500
	s.frame()
	s.frame()
	if d.columns.chosen || d.columns.kept() != nil || !slices.Equal(d.cols, usual) {
		t.Errorf("back to the usual ones: %v, want %v", d.cols, usual)
	}
}

// What is known of a target is the newest of what a test, the map and the supervision read
// of it; its origin says that it is simulated, however it came.
func TestWhatIsKnownOfATarget(t *testing.T) {
	s, _ := openedTargets(t, 1500)
	u := s.u
	at := time.Now().Add(-time.Hour).Truncate(time.Second)
	u.told.said = map[string]app.TargetSaid{"10.0.0.1": {At: at, Took: 12, Kind: "host", Model: "X"}}
	u.network.topo.seen = map[string]*mapSeen{
		"10.0.0.1": {Sighting: topology.Sighting{Kind: "router", ObjectID: "1.3.6.1.4.1.9.1.1"}, At: at.Add(time.Minute)},
		"10.0.0.2": {Sighting: topology.Sighting{Kind: "switch"}, At: at},
	}
	if got := u.saidOf("10.0.0.1"); !got.At.Equal(at.Add(time.Minute)) || got.Kind != "router" || got.Vendor != "ciscoSystems" || got.Model != "X" || got.Took != 12 {
		t.Errorf("both: %+v", got)
	}
	if got := u.saidOf("10.0.0.2"); got.Kind != "switch" {
		t.Errorf("the map alone: %+v", got)
	}
	u.told.simulated = map[string]bool{"10.0.0.2": true}
	if got := u.fromText("10.0.0.2"); got != "Simulated" {
		t.Errorf("a simulated device came by %q", got)
	}
	u.told.alerts = map[string]storage.SourceAlerts{"10.0.0.1": {Total: 3}}
	if got := u.factText(app.Target{Address: "10.0.0.1"}, colAlerts); got != "3" {
		t.Errorf("%q alerts", got)
	}

	// Another address is another device.
	u.forgetSaid("10.0.0.1")
	if _, ok := u.told.said["10.0.0.1"]; ok {
		t.Error("what it said is kept")
	}

	// In Anonymous Mode the maker and the model are masked, in the list written out too.
	u.network.topo.seen = nil
	u.told.said["10.0.0.1"] = app.TargetSaid{At: at, Vendor: "Acme", Model: "ZX-81"}
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "targets.csv")}
	u.files = fd
	for _, on := range []bool{false, true} {
		u.anon.on = on
		_ = os.Remove(fd.path)
		s.frame()
		u.saveTargets()
		var text string
		s.settle("the file", func() bool {
			raw, err := os.ReadFile(fd.path)
			text = string(raw)
			return err == nil && text != ""
		})
		if strings.Contains(text, "ZX-81") == on || !strings.Contains(text, at.UTC().Format(time.RFC3339)) {
			t.Errorf("masked %v: %s", on, text)
		}
	}
}

func TestWhenText(t *testing.T) {
	now := time.Date(2026, 12, 31, 18, 0, 0, 0, time.Local)
	for want, at := range map[string]time.Time{"": {}, "09:05": time.Date(2026, 12, 31, 9, 5, 0, 0, time.Local),
		"2026-12-30": time.Date(2026, 12, 30, 23, 0, 0, 0, time.Local), "2025-12-31": time.Date(2025, 12, 31, 18, 0, 0, 0, time.Local)} {
		if got := whenText(at, now); got != want {
			t.Errorf("%v: %q, want %q", at, got, want)
		}
	}
}
