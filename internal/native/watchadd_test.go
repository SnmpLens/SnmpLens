package native

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/storage"
)

// fakeWatch is what "Watch…" asks: what the devices say they are, what a model finds on
// them, and what was started.
type fakeWatch struct {
	watchMu sync.Mutex
	said    map[string]app.Recognised
	holds   map[string]app.ModelDraft // by file
	unkept  map[string]bool           // the devices nothing can be started on
	began   []app.ModelDraft
	quietly bool
	more    map[string][]engine.Board // by device
}

func (f *fakeWatch) Recognise(ctx context.Context, targets []string, each func(app.Recognised)) {
	for _, t := range targets {
		f.watchMu.Lock()
		r, ok := f.said[t]
		f.watchMu.Unlock()
		if r.Target = t; !ok {
			r.Err = errors.New("no answer")
		}
		if ctx.Err() == nil {
			each(r)
		}
	}
}

func (f *fakeWatch) DraftModel(_ context.Context, file, target string) (app.ModelDraft, error) {
	f.watchMu.Lock()
	defer f.watchMu.Unlock()
	d, ok := f.holds[file]
	if !ok {
		return d, errors.New("nothing of this model is there")
	}
	d.Target, d.File = target, file
	return d, nil
}

func (f *fakeWatch) StartModel(d app.ModelDraft, quiet bool) (storage.Session, error) {
	f.watchMu.Lock()
	defer f.watchMu.Unlock()
	if f.unkept[d.Target] {
		return storage.Session{}, errors.New("the database is locked")
	}
	f.began, f.quietly = append(f.began, d), quiet
	return storage.Session{ID: d.Target + d.File}, nil
}

func (f *fakeWatch) WatchMore(target string, b engine.Board) (storage.Session, error) {
	f.watchMu.Lock()
	defer f.watchMu.Unlock()
	if f.unkept[target] {
		return storage.Session{}, errors.New("the database is locked")
	}
	if f.more == nil {
		f.more = map[string][]engine.Board{}
	}
	f.more[target] = append(slices.Clone(f.more[target]), b)
	return storage.Session{ID: target}, nil
}

// toWatch is a window with three devices to watch, and what each says it is.
func toWatch(t *testing.T) (*shell, *watchAdd) {
	s := newShell(t, 1400)
	s.size.Y = 900
	s.app.book = &app.TargetBook{List: []app.Target{
		{Address: "10.0.0.1", Label: "sw-core", Enabled: true}, {Address: "10.0.0.2", Label: "sw-hall", Enabled: true},
		{Address: "10.0.0.3", Label: "srv-web", Enabled: true}, {Address: "10.0.0.9", Label: "printer", Enabled: true}}}
	s.app.presets = []preset.Info{{File: "switch.json", Name: "Switch", Match: preset.Match{Kinds: []string{preset.DeviceSwitch}}},
		{File: "linux-server.json", Name: "Linux server", Match: preset.Match{Answers: []string{loadOID}}},
		{File: app.AvailabilityModel, Name: "Availability"}, {File: "disks.json", Name: "Disk health", Match: preset.Match{Answers: []string{inOID}, Addition: true}},
		{File: "broken.json", Name: "Broken", Problems: 2}}
	s.app.said = map[string]app.Recognised{
		"10.0.0.1": {Vendor: "Cisco", Models: []app.ModelFor{{File: "switch.json"}}},
		"10.0.0.2": {Vendor: "Aruba", Models: []app.ModelFor{{File: "switch.json"}}},
		"10.0.0.3": {Vendor: "net-snmp", Models: []app.ModelFor{{File: "linux-server.json"}, {File: "disks.json", Addition: true}}},
	}
	holds := func(oids ...string) app.ModelDraft {
		return app.ModelDraft{Requests: 2, Board: engine.Board{IntervalMs: 60000, Widgets: []preset.Widget{{Kind: preset.KindChart, OIDs: oids}}}}
	}
	s.app.holds = map[string]app.ModelDraft{"switch.json": holds(loadOID, inOID), "linux-server.json": holds(loadOID), "disks.json": holds(inOID)}
	s.u.tab.Selected = indexOf(tabMonitor)
	s.frame()
	s.push(&s.u.watching.start)
	a := s.u.watching.adding
	if a == nil {
		t.Fatal("the button opens nothing")
	}
	return s, a
}

func rowsOf(a *watchAdd, f frame) string {
	var out []string
	rows, _, silent, followed := a.modelRows(followsNow(f.monitor))
	for _, r := range rows {
		mark := "-"
		if a.tick(r).Value {
			mark = "+"
		}
		out = append(out, mark+r.File+" "+strings.Join(r.devices, ","))
	}
	return strings.Join(append(out, fmt.Sprintf("silent %v, followed %d", silent, followed)), "; ")
}

// The devices are chosen by a chip; each says what it is, and the models proposed say how
// many values that makes before anything is started. What does not answer is left out by name.
func TestDevicesAreWatchedWithTheModelsProposed(t *testing.T) {
	s, a := toWatch(t)
	s.push(clickFor(a.of.clicks, "+ "+allDevices))
	if got := a.of.devices(); len(got) != 4 {
		t.Fatalf("every device is %q", got)
	}
	s.settle("each said what it is, and what is there", func() bool {
		n := 0
		for _, d := range a.drafts {
			if d.done {
				n++
			}
		}
		return len(a.known) == 4 && n == 3
	})
	if got, want := rowsOf(a, s.u.snapshot()), "+switch.json 10.0.0.1,10.0.0.2; +linux-server.json 10.0.0.3; -disks.json 10.0.0.3; silent [10.0.0.9], followed 0"; got != want {
		t.Fatalf("proposed %s\nwant %s", got, want)
	}
	s.wants("3 of 4 answered", "printer", "Aruba, Cisco", "5 values, about 6 requests a minute", "Watch 3 devices")

	// What goes beside is for whoever ticks it, and a cadence is every model's.
	s.tick(a.ticks["disks.json"])
	a.every.Selected = 3
	s.settle("the disks", func() bool { d := a.drafts[modelOn{"disks.json", "10.0.0.3"}]; return d != nil && d.done })
	s.frame()
	s.wants("6 values, about 2 requests a minute")
	a.alerts.Selected = 1
	s.push(&a.ok)
	s.settle("started", func() bool { return s.u.watching.adding == nil })
	var began []string
	for _, d := range s.app.began {
		began = append(began, fmt.Sprintf("%s %s %d", d.Target, d.File, d.Board.IntervalMs))
	}
	slices.Sort(began)
	if want := []string{"10.0.0.1 switch.json 300000", "10.0.0.2 switch.json 300000", "10.0.0.3 disks.json 300000", "10.0.0.3 linux-server.json 300000"}; !slices.Equal(began, want) || !s.app.quietly {
		t.Errorf("started %q, without alerts %v", began, s.app.quietly)
	}
}

// A device that follows a model is proposed no other of its own; one nobody recognises is
// watched for whether it answers, unless a person chooses a model for it.
func TestTheModelsProposedFollowWhatIsWatched(t *testing.T) {
	s, a := toWatch(t)
	s.app.watchMu.Lock()
	s.app.said["10.0.0.9"] = app.Recognised{Vendor: "Nobody"}
	s.app.watchMu.Unlock()
	showSessions(s, []storage.Session{{ID: "a", Targets: []string{"10.0.0.1"}, IntervalMs: 60000, Preset: &storage.SessionPreset{File: "switch.json", Name: "Switch"}}}, map[string]bool{"a": true}, nil)
	a.of.chosen = []deviceSet{{key: allDevices, name: "All", devices: []string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.0.0.9"}}}
	s.settle("known", func() bool { return a.listed && len(a.known) == 4 })
	if got, want := rowsOf(a, s.u.snapshot()), "+linux-server.json 10.0.0.3; +switch.json 10.0.0.2; +availability.json 10.0.0.9; -disks.json 10.0.0.3; silent [], followed 1"; got != want {
		t.Fatalf("proposed %s\nwant %s", got, want)
	}
	s.wants("1 device is recognised by no model", "1 device follows a model already")
	a.given["10.0.0.9"] = "linux-server.json"
	s.frame()
	if got := rowsOf(a, s.u.snapshot()); !strings.HasPrefix(got, "+linux-server.json 10.0.0.3,10.0.0.9; ") || strings.Contains(got, app.AvailabilityModel) {
		t.Errorf("once a model is chosen for it: %s", got)
	}
}

// What cannot be started is said by the device's name, and the dialog stays with it.
func TestADeviceThatCannotBeWatchedIsSaid(t *testing.T) {
	s, a := toWatch(t)
	s.app.unkept = map[string]bool{"10.0.0.2": true}
	a.of.chosen = []deviceSet{s.u.oneDevice("10.0.0.1"), s.u.oneDevice("10.0.0.2")}
	s.settle("ready", func() bool {
		d, e := a.drafts[modelOn{"switch.json", "10.0.0.1"}], a.drafts[modelOn{"switch.json", "10.0.0.2"}]
		return d != nil && e != nil && d.done && e.done
	})
	s.push(&a.ok)
	s.settle("tried", func() bool { return a.starting == 0 && a.started == 2 })
	s.frame()
	if s.u.watching.adding != a || len(a.failed) != 1 {
		t.Fatalf("the dialog is gone, or said %q", a.failed)
	}
	s.wants("sw-hall : the database is locked")
	s.press(key.NameEscape, 0)
	if s.u.watching.adding != nil {
		t.Error("Escape leaves it open")
	}
}

// One object is watched on several devices at once, held to the states or to the figure a
// person writes; with no device or a limit that is none, there is nothing to start.
func TestOneObjectIsWatchedOnSeveralDevices(t *testing.T) {
	s, a := toWatch(t)
	s.push(&a.ways[1])
	s.push(clickFor(a.of.clicks, "+ device 10.0.0.1"))
	a.of.chosen = append(a.of.chosen, s.u.oneDevice("10.0.0.2"))
	s.frame()
	f := a.form
	s.u.addNamed(f.addForm, "tcpCurrEstab.0")
	s.settle("read on both", func() bool { return len(f.made) == 2 })
	f.max.SetText("abc")
	s.frame()
	if !f.badly {
		t.Error("a limit that is no figure is taken")
	}
	f.max.SetText("2k")
	f.mins.SetText("10")
	s.frame()
	s.push(&a.ok)
	s.settle("watched", func() bool { return s.u.watching.adding == nil })
	for _, d := range []string{"10.0.0.1", "10.0.0.2"} {
		b := s.app.more[d]
		if len(b) != 1 || len(b[0].Widgets) != 1 || b[0].IntervalMs != 60000 {
			t.Fatalf("%s: %+v", d, b)
		}
		w := b[0].Widgets[0]
		if !slices.Equal(w.OIDs, []string{"1.3.6.1.2.1.6.9.0"}) || w.Threshold == nil || *w.Threshold.Max != 2000 || w.Threshold.ForSeconds != 600 {
			t.Errorf("%s: %+v, %+v", d, w, w.Threshold)
		}
	}
}

// The dialog over the application itself and two simulated devices: recognised, watched,
// and listed with what was read of them.
func TestDevicesAreWatchedFromEndToEnd(t *testing.T) {
	s, targets := newLive(t, 1400, simulator.Device{Name: "sw-1", Model: "cisco-catalyst-24"}, simulator.Device{Name: "srv-1", Model: "linux-server"})
	s.u.tab.Selected = indexOf(tabMonitor)
	s.frame()
	a := s.u.openWatch(targets...)
	ready := 0
	s.settleIn(time.Minute, "recognised, and read", func() bool {
		ready = 0
		for _, d := range a.drafts {
			if d.done && d.problem == "" {
				ready++
			}
		}
		return len(a.known) == 2 && ready >= 2
	})
	for i, want := range []string{"switch.json", "server.json"} {
		if r := a.known[targets[i]]; r.Own() != want {
			t.Errorf("%s is recognised as %q", targets[i], r.Own())
		}
	}
	s.push(&a.ok)
	p := &s.u.watching
	s.settleIn(time.Minute, "watched", func() bool { return p.adding == nil })
	s.settleIn(time.Minute, "listed with what was read", func() bool {
		return len(p.book.devices) == 2 && !slices.ContainsFunc(p.book.devices, func(d *watchedDevice) bool { return d.at.IsZero() || len(d.parts) < 5 })
	})
	s.u.openWatched(targets[0], nil)
	s.frame()
	s.wants("sw-1", "26 ports", "Follows the model Switch")
}
