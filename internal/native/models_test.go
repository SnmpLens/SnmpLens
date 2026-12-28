package native

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
)

// fakeModels is a library of models that are read and never changed; what is done to one is
// tested over the application itself (newLive).
type fakeModels struct {
	library map[string]preset.Preset
	faulty  map[string][]preset.Error
	slow    chan struct{} // closed when what a model changes may be said
}

func (f *fakeModels) Models() (list []app.ModelInfo) {
	for file, p := range f.library {
		list = append(list, app.ModelInfo{Info: preset.Info{File: file, Name: p.Name, Sum: preset.Sum(p), Match: p.Match, IntervalSec: p.IntervalSec, Widgets: len(p.Widgets), Problems: len(f.faulty[file])}})
	}
	return list
}

func (f *fakeModels) ReadModel(file string) (app.ModelFile, error) {
	p := f.library[file]
	return app.ModelFile{File: file, Preset: p, Sum: preset.Sum(p), Errors: f.faulty[file]}, nil
}

func (f *fakeModels) ProvidedModel(file string) (preset.Preset, error) { return f.library[file], nil }

func (f *fakeModels) ChangeModel(file, _ string, _ preset.Preset) (app.ModelFile, error) {
	return f.ReadModel(file)
}

func (f *fakeModels) DraftUpdate(_ context.Context, s storage.Session, _ app.Asking) (app.ModelUpdate, error) {
	if f.slow != nil {
		<-f.slow
	}
	return app.ModelUpdate{Session: s.ID, Same: true}, nil
}

func (f *fakeModels) NextModels() map[string]app.NextModel { return nil }

func (f *fakeModels) GiveNext(*app.NextModel, ...string) error { return nil }

func (f *fakeModels) FollowModel(app.ModelUpdate) (storage.Session, error) {
	return storage.Session{}, nil
}

// The page is left while what a model would change is being worked out.
func TestThePageOfTheModelsIsLeft(t *testing.T) {
	s := newShell(t, 1400)
	s.app.library = map[string]preset.Preset{"switch.json": {Name: "Switch", IntervalSec: 60}}
	s.app.slow = make(chan struct{})
	behind := bench("a", "10.0.0.1")
	behind.Preset.File, behind.Preset.Model = "switch.json", &storage.Followed{Sum: "another"}
	showSessions(s, []storage.Session{behind}, nil, nil)
	s.u.tab.Selected = indexOf(tabMonitor)
	s.u.openModels("switch.json")
	p := s.u.watching.library
	s.settle("being worked out", func() bool { return p.working })
	s.u.watching.library = nil
	close(s.app.slow)
	s.settle("worked out", func() bool { return !p.working && p.news != nil })
}

// limitIn is the button of a limit of the model open, by what it is on.
func limitIn(t *testing.T, m *modelPane, title, column string) (button string, h heldPart) {
	t.Helper()
	for i, l := range m.lines {
		for k, h := range l.parts {
			if l.title == title && h.column == column {
				return held(i, k), h
			}
		}
	}
	t.Fatalf("nothing is held under %q, %q", title, column)
	return "", h
}

// The page over the application itself: a limit moved in a model is given to the devices that
// follow it when somebody says so, and what they have of their own stays.
func TestAModelIsChangedThenGivenToItsDevices(t *testing.T) {
	s, targets := newLive(t, 1500, simulator.Device{Name: "sw-1", Model: "cisco-catalyst-24"}, simulator.Device{Name: "sw-2", Model: "cisco-catalyst-24"})
	var bound []storage.Session
	for _, target := range targets {
		d, err := s.u.app.DraftModel(t.Context(), "switch.json", target)
		if err != nil {
			t.Fatal(err)
		}
		d.Board.IntervalMs = 5000 // given to these two, and kept
		is, err := s.u.app.StartModel(d, false)
		if err != nil {
			t.Fatal(err)
		}
		bound = append(bound, is)
	}
	// One port of the first has a limit of its own.
	port := usesOf(bound[0])[0]
	own := 60.0
	if _, err := s.u.app.SetLimits(bound[0].ID, map[string]*storage.Thresholds{port: {Max: &own, ForSeconds: 300, AlertEnabled: true, Own: true}}); err != nil {
		t.Fatal(err)
	}
	s.u.m.reloadSoon(false)
	s.u.tab.Selected = indexOf(tabMonitor)
	p := &s.u.watching
	s.settleIn(time.Minute, "both read", func() bool {
		return len(p.book.devices) == 2 && !slices.ContainsFunc(p.book.devices, func(d *watchedDevice) bool { return d.at.IsZero() })
	})
	s.push(&p.models)
	s.settle("the models", func() bool { return p.library != nil && p.library.read && len(p.library.rows) > 10 })
	s.wants("Models", "Provided with SnmpLens", "Switch")
	if r := p.library.rows[1]; r.info.File != "switch.json" || r.devices != 2 {
		t.Errorf("the first listed is %+v, of %d devices", r.info.File, r.devices)
	}
	s.u.openModel("switch.json")
	m := p.library.pane
	s.settle("the model read", func() bool { return m.ready })
	s.frame()
	ways := 0
	for _, l := range m.lines {
		ways = max(ways, l.ways)
	}
	s.wants("2 devices", "Inbound use", "> 90 % for 5m", fmt.Sprintf("read in %d ways, by the make", ways))
	if ways < 2 {
		t.Errorf("the processor is read in %d ways", ways)
	}

	s.push(clickFor(m.names, "Inbound use"))
	s.wants("ifHCInOctets.{#}")
	s.push(clickFor(m.names, "Inbound use"))

	button, _ := limitIn(t, m, "Inbound use", "")
	s.push(m.limits[button])
	if p.limits == nil || p.limits.max.Text() != "90" {
		t.Fatalf("the limit's form: %+v", p.limits)
	}
	p.limits.max.SetText("0,001")
	s.frame()
	s.push(&p.limits.save)
	s.settle("what it comes to", func() bool { return p.library.news["switch.json"].devices() == 2 })
	n := p.library.news["switch.json"]
	if len(n.changes) != 1 || n.own != 1 || len(n.ask) != 0 {
		t.Errorf("the changes: %+v, %d keep theirs, %d asked", n.changes, n.own, len(n.ask))
	}
	s.settleIn(time.Minute, "what would be in alert", func() bool { return len(p.library.news["switch.json"].more) > 0 })
	s.frame()
	s.wants("2 devices will follow, and their history is kept.", "1 has a limit of its own, and keeps it.", "Apply to 2 devices", "1 change")
	for i := range bound {
		if is := s.sessionOf(t, bound[i].ID); *is.Thresholds[usesOf(is)[1]].Max != 90 {
			t.Error("a device was changed by itself")
		}
	}

	// It is undone, and done again.
	s.push(&m.undo)
	s.settle("undone", func() bool { return !m.busy && p.library.news["switch.json"].devices() == 0 && !m.is.Changed })
	s.push(m.limits[button])
	p.limits.max.SetText("80")
	s.frame()
	s.push(&p.limits.save)
	s.settle("changed again", func() bool { return p.library.news["switch.json"].devices() == 2 })
	s.push(&m.apply)
	s.settleIn(time.Minute, "given to both", func() bool { return p.library.news["switch.json"].devices() == 0 && p.library.asked != 0 })
	for i := range bound {
		is := s.sessionOf(t, bound[i].ID)
		if got := *is.Thresholds[usesOf(is)[1]].Max; got != 80 || !is.Active || is.IntervalMs != 5000 {
			t.Errorf("device %d is held to %g, every %d ms", i, got, is.IntervalMs)
		}
	}
	if is := s.sessionOf(t, bound[0].ID); *is.Thresholds[port].Max != 60 {
		t.Errorf("its own limit is %g", *is.Thresholds[port].Max)
	}
	s.frame()
	s.wants("Back to the one provided")
	if now := s.u.screenText(); !strings.Contains(now, "the model open: Switch (switch.json)") {
		t.Errorf("the agent is told %q", now)
	}

	// Its devices are a press away, and Escape goes back a step at a time.
	s.u.openWatched(targets[0], nil)
	s.frame()
	if p.library != nil || p.pane == nil {
		t.Error("the page of the models is over the device")
	}
	for _, a := range s.u.deviceActions(p.book.of[targets[0]]) {
		if a.Label == "Open the model Switch" {
			a.do()
		}
	}
	s.settle("open again", func() bool { return p.library.read && p.library.pane.ready })
	s.push(&p.library.pane.devices)
	if p.library != nil || p.searched != "switch" {
		t.Errorf("the devices of the model: searched for %q", p.searched)
	}
	s.settle("found", func() bool { return len(p.rows) > 0 })
	s.u.openModels("switch.json")
	s.settle("open once more", func() bool { return p.library.read })
	s.press("⎋", 0)
	if p.library == nil || p.library.pane != nil {
		t.Error("Escape did not close the panel alone")
	}
	s.press("⎋", 0)
	if p.library != nil {
		t.Error("Escape did not go back")
	}
}

// usesOf are the readings of what comes in by each port of a switch.
func usesOf(s storage.Session) []string {
	i := slices.IndexFunc(s.Preset.Widgets, func(w preset.Widget) bool { return w.Title == "Inbound use" })
	return s.Preset.Widgets[i].OIDs
}

func (s *shell) sessionOf(t *testing.T, id string) storage.Session {
	t.Helper()
	s.u.m.mu.Lock()
	all := s.u.m.sessions
	s.u.m.mu.Unlock()
	i := slices.IndexFunc(all, func(o storage.Session) bool { return o.ID == id })
	if i < 0 {
		t.Fatal("no session", id)
	}
	return all[i]
}

// A model is made from another, in the window's words, or from one value; one is added to it,
// one is taken out, and it is deleted without a device being let go.
func TestAModelIsMadeAndDeleted(t *testing.T) {
	s, targets := newLive(t, 1500, simulator.Device{Name: "srv-1", Model: "linux-server"})
	s.u.tab.Selected = indexOf(tabMonitor)
	s.u.openModels("")
	p := s.u.watching.library
	s.settle("the models", func() bool { return p.read })
	s.push(&p.start)
	n := p.naming
	n.name.SetText("Our servers")
	n.from.Selected = 1 + slices.IndexFunc(p.bindable(), func(m app.ModelInfo) bool { return m.File == "server.json" })
	s.frame()
	s.push(&n.ok)
	s.settle("made", func() bool {
		return p.naming == nil && p.open == "our-servers.json" && p.pane.ready && p.info(p.open) != nil
	})
	s.frame()
	s.wants("Yours, and those you imported", "Our servers", "Processor", "no device follows it")
	m := p.pane
	lines := len(m.lines)

	// A device follows it.
	d, err := s.u.app.DraftModel(t.Context(), "our-servers.json", targets[0])
	if err != nil {
		t.Fatal(err)
	}
	is, err := s.u.app.StartModel(d, false)
	if err != nil {
		t.Fatal(err)
	}
	s.u.m.reloadSoon(false)
	s.settle("followed", func() bool {
		return slices.ContainsFunc(p.rows, func(r modelsRow) bool { return r.info != nil && r.info.File == m.file && r.devices == 1 })
	})

	s.push(&m.addValue)
	a := s.u.watching.adding
	if a == nil || a.into == nil || len(a.of.devices()) != 1 {
		t.Fatalf("to add a value: %+v", a)
	}
	s.u.addNamed(a.form.addForm, "tcpCurrEstab.0")
	s.settle("read on its device", func() bool { return len(a.form.made) == 1 })
	a.form.title.SetText("Connections")
	a.form.max.SetText("500")
	s.frame()
	s.push(&a.ok)
	s.settle("added", func() bool { return s.u.watching.adding == nil && len(p.pane.lines) == lines+1 })
	m = p.pane
	s.settle("to be given", func() bool { return p.news[m.file].devices() == 1 })
	s.frame()
	s.wants("Connections is added", "> 500", "1 device will follow, and its history is kept.")
	s.push(&m.apply)
	s.settleIn(time.Minute, "given", func() bool { return slices.Contains(s.sessionOf(t, is.ID).OIDs(), "1.3.6.1.2.1.6.9.0") })

	s.push(m.drops["Connections"])
	s.settle("taken out", func() bool { return len(m.lines) == lines && p.news[m.file].devices() == 1 })
	s.push(&m.edit)
	p.naming.name.SetText("Servers of ours")
	p.naming.every.Selected = slices.Index(p.naming.cadences, 300)
	s.frame()
	s.push(&p.naming.ok)
	s.settle("renamed", func() bool { return m.is.Preset.Name == "Servers of ours" && m.is.Preset.IntervalSec == 300 })

	s.push(&m.remove)
	if p.removing == nil || p.removing.devices != 1 {
		t.Fatalf("to delete it: %+v", p.removing)
	}
	s.push(&p.removing.yes)
	s.settle("deleted", func() bool { return p.pane == nil && p.info("our-servers.json") == nil })
	if got := s.sessionOf(t, is.ID); !got.Active {
		t.Error("its device is watched no more")
	}
}

// A model somebody else wrote with a mistake is shown with what is wrong, and nothing of it
// can be given.
func TestTheWordsOfALimitOfAModel(t *testing.T) {
	limit := func(is ...string) *preset.Threshold { return &preset.Threshold{Is: is, ForSeconds: 60} }
	p := preset.Preset{Name: "Fans", Widgets: []preset.Widget{
		{Kind: preset.KindGrid, Title: "Fans", Variant: "fans", OIDs: []string{"1.1.{#}"}, Labels: map[string]string{"1": "normal", "2": "failed"}, Threshold: limit("2")},
		{Kind: preset.KindGrid, Title: "Fans", Variant: "fans", OIDs: []string{"1.2.{#}"}, Labels: map[string]string{"7": "failed", "8": "normal", "9": "absent"}, Threshold: limit("7")},
	}}
	lines := modelLines(p)
	if len(lines) != 1 || lines[0].ways != 2 || len(lines[0].parts) != 1 {
		t.Fatalf("%+v", lines)
	}
	h := lines[0].parts[0]
	if len(h.states.Labels) != 3 || !slices.Equal(h.limit.Is, []string{"failed"}) || len(h.at) != 2 {
		t.Errorf("%+v", h)
	}
	band := &storage.Thresholds{Is: map[string]string{"failed": "failed", "absent": "absent"}, AlertEnabled: true}
	is := thresholdOf(band, h.limit)
	if a, b := statesByValue(is, p.Widgets[0].Labels), statesByValue(is, p.Widgets[1].Labels); !slices.Equal(a.Is, []string{"2"}) || !slices.Equal(b.Is, []string{"7", "9"}) {
		t.Errorf("by value: %v, %v", a.Is, b.Is)
	}
	only := thresholdOf(&storage.Thresholds{Is: map[string]string{"absent": "absent"}}, nil)
	if a := statesByValue(only, p.Widgets[0].Labels); a != nil {
		t.Errorf("a device with no such state is held to %v", a.Is)
	}

	was := &preset.Threshold{Max: new(float64), WarnMax: new(float64)}
	*was.Max, *was.WarnMax = 90, 75
	eighty, seventy := 80.0, 70.0
	if is := thresholdOf(&storage.Thresholds{Max: &eighty, AlertEnabled: true}, was); is.WarnMax == nil || !is.Alerts() {
		t.Errorf("the first level went: %+v", is)
	}
	if is := thresholdOf(&storage.Thresholds{Max: &seventy}, was); is.WarnMax != nil || is.Alerts() {
		t.Errorf("the first level is past the limit: %+v", is)
	}
	if is := thresholdOf(&storage.Thresholds{AlertEnabled: true}, was); is != nil {
		t.Errorf("no limit is %+v", is)
	}
}

// A switch that was given more ports is asked again when somebody says so, and its new ports
// are watched beside the others.
func TestADeviceIsLookedAtAgain(t *testing.T) {
	small := simtest.Start(t, simulator.Device{Name: "sw-1", Model: "cisco-catalyst-24", Params: map[string]int{"ports": 6}})
	target := small.Target()
	s, _ := newLive(t, 1500)
	d, err := s.u.app.DraftModel(t.Context(), "switch.json", target)
	if err != nil {
		t.Fatal(err)
	}
	d.Board.IntervalMs = 5000
	was, err := s.u.app.StartModel(d, false)
	if err != nil {
		t.Fatal(err)
	}
	s.u.m.reloadSoon(false)
	s.u.tab.Selected = indexOf(tabMonitor)
	device := func() *watchedDevice { return s.u.watching.book.of[target] }
	s.settle("the switch", func() bool { return device() != nil })

	look := func(said string) {
		t.Helper()
		n := len(s.said)
		s.u.watchAgain(device())
		s.settle(said, func() bool { return slices.Contains(s.said[n:], said) })
	}
	look(target + " has nothing new")

	small.Stop()
	larger := small.Device
	larger.Params = map[string]int{"ports": 12}
	larger.EngineBoots++
	simtest.Start(t, larger)
	n := len(s.said)
	s.u.watchAgain(device())
	s.settle("the new ports", func() bool {
		return slices.ContainsFunc(s.said[n:], func(said string) bool { return strings.HasSuffix(said, "more values are watched") })
	})
	is := s.sessionOf(t, was.ID)
	if a, b := len(usesOf(was)), len(usesOf(is)); a >= b {
		t.Errorf("%d ports watched, then %d", a, b)
	}
	if is.Name != was.Name || is.StartedAt != was.StartedAt {
		t.Errorf("another session: %+v", is)
	}
}
