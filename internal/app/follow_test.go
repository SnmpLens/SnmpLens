package app

import (
	"errors"
	"slices"
	"testing"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
)

// followers is a simulated switch and what the model of the switches has watched on it.
func followers(t *testing.T) (life *Lifecycle, s storage.Session, d *simtest.Device) {
	t.Helper()
	d = simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	l := newLiveApp(t)
	l.App.presets = presets
	l.App.ensureBundledPresets()
	life = &Lifecycle{a: l.App}
	saveSettings(t, l.App, map[string]any{"targets": d.Target()})
	draft, err := life.DraftModel(t.Context(), "switch.json", d.Target())
	if err == nil {
		s, err = life.StartModel(draft, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	return life, s, d
}

// limitOn holds what a model calls so to a limit, in each of the ways it may be read.
func limitOn(t *testing.T, p *preset.Preset, title string, limit float64, seconds int) {
	t.Helper()
	n := 0
	for i := range p.Widgets {
		if w := &p.Widgets[i]; w.Title == title {
			w.Threshold, n = &preset.Threshold{Max: &limit, ForSeconds: seconds}, n+1
		}
	}
	if n == 0 {
		t.Fatalf("no widget is called %q", title)
	}
}

func (l *Lifecycle) session(t *testing.T, id string) storage.Session {
	t.Helper()
	all, err := l.a.host.MonitorLoadSessions()
	i := slices.IndexFunc(all, func(s storage.Session) bool { return s.ID == id })
	if err != nil || i < 0 {
		t.Fatal("no session", id, err)
	}
	return all[i]
}

// A model that is changed changes nothing by itself. Asked for, its devices take its limits
// without being asked anything, keep those that are their own, their cadence, and their history,
// which goes with the session.
func TestADeviceIsBroughtUpToItsModel(t *testing.T) {
	life, s, d := followers(t)
	if u, err := life.DraftUpdate(t.Context(), s, AskNothing); err != nil || !u.Same {
		t.Fatalf("a device just given its model: %v, %+v", err, u.Same)
	}
	m, err := life.ReadModel("switch.json")
	if err != nil || !m.Provided || m.Changed || m.Sum != s.Preset.Model.Sum {
		t.Fatalf("%v: %+v", err, m)
	}
	limitOn(t, &m.Preset, "Processor", 42, 60)
	is, err := life.ChangeModel("switch.json", m.Read, m.Preset)
	if err != nil || !is.Changed || is.Sum == m.Sum {
		t.Fatalf("%v: %+v", err, is)
	}
	if _, err := life.ChangeModel("switch.json", m.Read, m.Preset); !errors.Is(err, engine.ErrOvertaken) {
		t.Errorf("written over what somebody else wrote: %v", err)
	}
	if was := life.session(t, s.ID); !alikeJSON(was.Thresholds, s.Thresholds) {
		t.Error("the device changed by itself")
	}

	// One port has a limit of its own, and the device is read less often than the model says.
	port := ""
	for reading, l := range s.Thresholds {
		if l.Max != nil && *l.Max == 90 && (port == "" || reading < port) {
			port = reading
		}
	}
	own := 55.0
	if s, err = life.SetLimits(s.ID, map[string]*storage.Thresholds{port: {Max: &own, AlertEnabled: true, Own: true}}); err != nil {
		t.Fatal(err)
	}
	d.Stop() // nothing of this is asked of it
	u, err := life.DraftUpdate(t.Context(), s, AskNothing)
	if err != nil || u.Same || u.Session != s.ID || u.Target != d.Target() {
		t.Fatalf("%v: %+v", err, u)
	}
	got, err := life.FollowModel(u)
	if err != nil {
		t.Fatal(err)
	}
	moved := 0
	for reading, l := range got.Thresholds {
		if l.Max != nil && *l.Max == 42 {
			moved++
			if l.ForSeconds != 60 || l.Own {
				t.Errorf("%s: %+v", reading, l)
			}
		}
	}
	if moved != 1 || *got.Thresholds[port].Max != 55 || !got.Thresholds[port].Own || len(got.Thresholds) != len(s.Thresholds) {
		t.Errorf("%d limits moved, its own is %+v, %d of %d", moved, got.Thresholds[port], len(got.Thresholds), len(s.Thresholds))
	}
	if got.ID != s.ID || got.Preset.Model.Sum != is.Sum || got.Preset.Arranged() || got.OID != s.OID {
		t.Errorf("the session: %+v", got.Preset.Model)
	}
	if u, err := life.DraftUpdate(t.Context(), got, AskNothing); err != nil || !u.Same {
		t.Errorf("up to date, it would change again: %v", err)
	}
	// Made from the session as it was, an update is refused: it is no longer so.
	if _, err := life.FollowModel(u); !errors.Is(err, engine.ErrOvertaken) {
		t.Errorf("an update applied twice: %v", err)
	}
	if was, err := life.ProvidedModel("switch.json"); err != nil || preset.Sum(was) != m.Sum {
		t.Error("as it came: ", err)
	}
	for _, info := range life.Models() {
		if !info.Provided || info.Changed != (info.File == "switch.json") || info.File == "switch.json" && info.Sum != is.Sum {
			t.Errorf("listed: %s, provided %v, changed %v", info.File, info.Provided, info.Changed)
		}
	}
}

// What a model reads that a device was never asked for is asked for, and only when somebody
// says so.
func TestADeviceIsAskedForWhatIsNew(t *testing.T) {
	life, s, _ := followers(t)
	m, err := life.ReadModel("switch.json")
	if err != nil {
		t.Fatal(err)
	}
	m.Preset.Widgets = append(m.Preset.Widgets, preset.Widget{Kind: preset.KindGrid, Title: "Duplex",
		OIDs: []string{"1.3.6.1.2.1.10.7.2.1.19.{#}"}, Discover: &preset.Discover{Walk: "1.3.6.1.2.1.10.7.2.1.19"}, Labels: map[string]string{"2": "half", "3": "full"}})
	if _, err := life.ChangeModel("switch.json", m.Read, m.Preset); err != nil {
		t.Fatal(err)
	}
	if _, err := life.DraftUpdate(t.Context(), s, AskNothing); !errors.Is(err, ErrNotAsked) {
		t.Fatalf("nothing had to be asked: %v", err)
	}
	u, err := life.DraftUpdate(t.Context(), s, AskIfNeeded)
	if err != nil || u.Same {
		t.Fatalf("%v, the same %v", err, u.Same)
	}
	got, err := life.FollowModel(u)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(got.OIDs()) - len(s.OIDs()); n < 24 {
		t.Errorf("%d more objects are read", n)
	}
	if u, err = life.DraftUpdate(t.Context(), got, AskAgain); err != nil || !u.Same {
		t.Errorf("asked again, a device that has not changed would: %v", err)
	}
}

// A limit changed on the dashboard of a device is the device's own from then on, and what
// somebody took out of it does not come back; a session of before the models takes the limits
// and nothing else.
func TestAnArrangedDeviceFollowsItsModel(t *testing.T) {
	life, s, _ := followers(t)
	board := engine.Board{Name: s.Name, IntervalMs: s.IntervalMs, Calcs: s.Calcs, Rev: s.Preset.Rev}
	limit := 77.0
	for _, w := range s.Preset.Widgets {
		if w.Title == "Inbound errors" {
			continue
		}
		if w.Title == "Processor" {
			w.Threshold = &preset.Threshold{Max: &limit}
		}
		board.Widgets = append(board.Widgets, w)
	}
	if len(board.Widgets) == len(s.Preset.Widgets) {
		t.Fatal("no errors to take out")
	}
	s, err := life.SetBoard(s.ID, board)
	if err != nil {
		t.Fatal(err)
	}
	owned := 0
	for _, l := range s.Thresholds {
		if l.Own {
			owned++
		}
	}
	if owned != 1 || !s.Preset.Arranged() {
		t.Fatalf("%d limits are its own, arranged %v", owned, s.Preset.Arranged())
	}

	m, err := life.ReadModel("switch.json")
	if err != nil {
		t.Fatal(err)
	}
	limitOn(t, &m.Preset, "Processor", 40, 0)
	limitOn(t, &m.Preset, "Memory", 40, 0)
	m.Preset.Widgets = append(m.Preset.Widgets, preset.Widget{Kind: preset.KindValue, Title: "Uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}})
	if _, err := life.ChangeModel("switch.json", m.Read, m.Preset); err != nil {
		t.Fatal(err)
	}
	u, err := life.DraftUpdate(t.Context(), s, AskIfNeeded)
	if err != nil {
		t.Fatal(err)
	}
	got, err := life.FollowModel(u)
	if err != nil {
		t.Fatal(err)
	}
	limits := map[string]float64{}
	for _, w := range got.Preset.Widgets {
		if limits[w.Title] = 0; w.Threshold != nil && w.Threshold.Max != nil {
			limits[w.Title] = *w.Threshold.Max
		}
	}
	_, errored := limits["Inbound errors"]
	_, new := limits["Uptime"]
	if limits["Processor"] != 77 || limits["Memory"] != 40 || errored || !new || !got.Preset.Arranged() || len(got.Preset.Widgets) != len(s.Preset.Widgets)+1 {
		t.Errorf("the dashboard: %v, arranged %v", limits, got.Preset.Arranged())
	}
}
