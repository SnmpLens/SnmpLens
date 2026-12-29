package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/sysvc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
)

// What a dashboard shows of its devices is theirs alone, the traps their
// address sent among it, and no device is nothing rather than everything.
func TestADashboardShowsItsDevicesEvents(t *testing.T) {
	if info, err := sysvc.Query(); err == nil && info.Installed {
		t.Skip("a SnmpLens service is installed on this machine")
	}
	dir := socketDir(t)
	sec, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{secrets: sec, dataDir: dir}
	a.startLink()
	defer a.stopLink()
	l := &Lifecycle{a: a}
	for i, e := range []events.Event{
		{Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Source: "10.0.0.5:1161"},
		{Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Source: "10.0.0.6"},
		{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Source: "10.0.0.5"},
		{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Source: "10.0.0.6"},
	} {
		e.Ts, e.Severity, e.TitleKey, e.Summary = "2026-12-24T10:00:0"+string(rune('0'+i))+"Z", "major", "k", "s"
		a.host.Journal(e)
	}
	for _, c := range []struct {
		name    string
		targets []string
		filter  events.Filter
		want    int
	}{
		{"a device", []string{"10.0.0.5:1161"}, events.Filter{}, 2},
		{"its traps", []string{"10.0.0.5:1161"}, events.Filter{Categories: []string{events.CategoryTrap}}, 1},
		{"both devices", []string{"10.0.0.5:1161", "10.0.0.6"}, events.Filter{}, 4},
		{"another", []string{"10.0.0.7"}, events.Filter{}, 0},
		{"none", nil, events.Filter{}, 0},
	} {
		page, err := l.DeviceEvents(c.targets, c.filter)
		if err != nil || len(page.Items) != c.want {
			t.Errorf("%s: %d events, want %d (%v)", c.name, len(page.Items), c.want, err)
		}
	}
}

// What is asked for by hand is one session a device and cadence, under the names it was
// given, and is no dashboard.
func TestWhatIsAskedForByHandIsKeptTogether(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	device := d.Target()
	saveSettings(t, l.App, map[string]any{"targets": device})
	const uptime, state = "1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.2.2.1.8."
	more := func(every int, w preset.Widget) storage.Session {
		t.Helper()
		p, calcs := preset.Materialise(preset.Preset{Widgets: []preset.Widget{w}})
		s, err := life.WatchMore(device, engine.Board{Name: "By hand", IntervalMs: every, Widgets: p.Widgets, Calcs: calcs})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	one := more(5000, preset.Widget{Kind: preset.KindValue, Title: "Up for", OIDs: []string{uptime}})
	ports := preset.Widget{Kind: preset.KindGrid, Title: "Ports", OIDs: []string{state + "1", state + "2"}, OIDLabels: map[string]string{state + "1": "lo", state + "2": "eth0"}, Labels: map[string]string{"1": "up", "2": "down"}}
	two := more(5000, ports)
	if two.ID != one.ID || len(two.Series()) != 3 || two.Drawn() || !two.ByHand() || !two.Active {
		t.Errorf("two things at one cadence: %+v", two)
	}
	if other := more(30000, preset.Widget{Kind: preset.KindValue, Title: "Up for", OIDs: []string{uptime}}); other.ID == one.ID {
		t.Error("another cadence is the same session")
	}
	// Asked for again, it is as it was asked for last.
	limit := 1.0
	ports.OIDs, ports.OIDLabels, ports.Threshold = []string{state + "2"}, map[string]string{state + "2": "eth0"}, &preset.Threshold{Max: &limit}
	if again := more(5000, ports); again.ID != one.ID || len(again.Series()) != 3 || len(again.Preset.Widgets) != 3 || again.Thresholds[state+"2"] == nil {
		t.Errorf("asked for again: %+v", again)
	}
}

// A dashboard made in the window, end to end: what the device answers for the
// objects chosen, the session that polls them, a widget taken out of it, and
// the preset another device of the same kind is then given.
func TestADashboardIsMadeInTheApplication(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "linux-server", Name: "srv", Params: map[string]int{"cpus": 4}})
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	device := d.Target()
	saveSettings(t, l.App, map[string]any{"targets": device})

	const load, uptime, descr = "1.3.6.1.2.1.25.3.3.1.2", "1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.1.1.0"
	processors := preset.Widget{Kind: preset.KindGauge, Title: "Processors", OIDs: []string{load + ".{#}", uptime}, Unit: "%",
		Discover: &preset.Discover{Walk: load}, Layout: &preset.Layout{W: 6, H: 1}}
	read, err := life.ReadWidget(context.Background(), device, processors)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Rows) != 4 || read.More {
		t.Fatalf("rows: %+v", read.Rows)
	}
	for _, r := range read.Rows {
		if v := read.Values[load+"."+r.Suffix]; v.Number == nil || v.Type != "Integer" && v.Type != "Integer32" {
			t.Errorf("processor %s: %+v", r.Suffix, v)
		}
	}
	if v := read.Values[uptime]; v.Number == nil {
		t.Errorf("an object that is no column: %+v", v)
	}
	other, err := life.ReadWidget(context.Background(), device, preset.Widget{Kind: preset.KindValue, OIDs: []string{descr, "1.3.6.1.4.1.99999.1.0"}})
	if err != nil || len(other.Values) != 1 || other.Values[descr].Number != nil || other.Values[descr].Text == "" {
		t.Errorf("a text, and what the device does not have: %+v, %v", other, err)
	}

	processors.OIDs = processors.OIDs[:1]
	bound := preset.ExpandWidget(processors, read.Rows)
	b := engine.Board{Name: "My server", IntervalMs: 5000, Widgets: []preset.Widget{bound, {Kind: preset.KindValue, Title: "Uptime", OIDs: []string{uptime}, Layout: &preset.Layout{X: 6, W: 6, H: 1}}}}
	sess, err := life.CreateBoard(device, b)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(sess.OID, ","); len(got) != 5 || sess.Preset == nil || sess.Preset.File != "" || sess.Name != "My server" {
		t.Errorf("session: %+v", sess)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		pts, err := l.App.MonitorLoadSessionData(sess.ID, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) >= 5 && pts[0].Value != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("nothing was read: %+v", pts)
		}
		time.Sleep(50 * time.Millisecond)
	}
	b.Widgets = b.Widgets[:1]
	if sess, err = life.SetBoard(sess.ID, b); err != nil || strings.Contains(sess.OID, uptime) {
		t.Errorf("after a widget was taken out: %s, %v", sess.OID, err)
	}

	file, err := life.AddPreset(b.Preset(true))
	if err != nil {
		t.Fatal(err)
	}
	d2 := simtest.Start(t, simulator.Device{Model: "linux-server", Name: "srv2", Params: map[string]int{"cpus": 2}})
	saveSettings(t, l.App, map[string]any{"targets": device + "," + d2.Target()})
	second, err := life.BindPreset(file, d2.Target())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Split(second.OID, ","); len(got) != 2 {
		t.Errorf("on a server of two processors: %v", got)
	}

	// The same preset as a draft: the device's own rows, and nothing polled.
	before, _ := l.App.MonitorLoadSessions()
	draft, err := life.DraftPreset(file, d2.Target())
	if err != nil {
		t.Fatal(err)
	}
	if draft.Name != "My server" || draft.IntervalMs != 5000 || len(draft.Widgets) != 1 || len(draft.Widgets[0].OIDs) != 2 || draft.Widgets[0].From == nil {
		t.Errorf("the draft: %+v", draft)
	}
	if after, _ := l.App.MonitorLoadSessions(); len(after) != len(before) {
		t.Errorf("a draft made a session: %d, then %d", len(before), len(after))
	}

	if _, err := life.CreateBoard(" ", b); err == nil {
		t.Error("a dashboard of no device was made")
	}
}
