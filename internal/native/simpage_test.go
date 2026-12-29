package native

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/testport"
)

func (f *fakeSimulator) real(id string) (simulator.Device, error) {
	f.simMu.Lock()
	defer f.simMu.Unlock()
	d, ok := f.simReal[id]
	if !ok {
		return d, errors.New("no such device")
	}
	return d, nil
}

func (f *fakeSimulator) SimulatedPage(id string) (simulator.DevicePage, error) {
	d, err := f.real(id)
	if err != nil {
		return simulator.DevicePage{}, err
	}
	return f.simFleet.Page(d)
}

func (f *fakeSimulator) SetSimulatedControl(id, key string, v float64, keep bool) error {
	f.noteSim("set " + id + " " + key + map[bool]string{true: " kept", false: ""}[keep])
	return f.simFleet.SetControl(id, key, v)
}

func (f *fakeSimulator) ReleaseSimulatedControl(id, key string) error {
	f.noteSim("release " + id + " " + key)
	return f.simFleet.Release(id, key)
}

func (f *fakeSimulator) PilotSimulated(id string, p simulator.Pilot) error {
	raw, _ := json.Marshal(p)
	f.noteSim("pilot " + id + " " + string(raw))
	return f.simFleet.SetPilot(id, p)
}

func (f *fakeSimulator) RestoreSimulated(id string) error { return f.simFleet.Restore(id) }

func (f *fakeSimulator) BreakSimulated(id, breakdown string, row int) error {
	return f.simFleet.BreakDown(id, breakdown, row)
}

func (f *fakeSimulator) MendSimulated(id, breakdown string, row int) error {
	return f.simFleet.Mend(id, breakdown, row)
}

func (f *fakeSimulator) TrySimulated(id string, d simulator.BreakdownDraft, row int) error {
	return f.simFleet.Try(id, d, row)
}

func (f *fakeSimulator) KeepSimulatedBreakdown(id string, d simulator.BreakdownDraft, name string) error {
	raw, _ := json.Marshal(d)
	f.noteSim("keep " + id + " in " + name + " " + string(raw))
	// It is what the application writes: a file that cannot hold it refuses it.
	file, ok := simulator.ShippedModel(f.simReal[id].Model)
	if !ok {
		return errors.New("no file")
	}
	_, err := simulator.AddBreakdown(file, d)
	return err
}

func (f *fakeSimulator) DropSimulatedBreakdown(id, breakdown string) error {
	f.noteSim("drop " + id + " " + breakdown)
	return nil
}

// theILO is a window with one simulated iLO running, and its page open.
func theILO(t *testing.T, width int) (*shell, *simPage) {
	t.Helper()
	return simulated(t, width, simulator.Device{ID: "ilo", Name: "srv-ilo-01", Model: "hpe-ilo5"})
}

// simulated is a window with dev running, and its page open.
func simulated(t *testing.T, width int, dev simulator.Device) (*shell, *simPage) {
	t.Helper()
	dev.Address, dev.Port = "127.0.0.1", testport.Free(t, "udp", "127.0.0.1")
	dev.Versions, dev.Community, dev.EngineID = []string{"v2c"}, "public", "8000000b030200000000aa"
	s := newShell(t, width)
	s.app.simFleet, s.app.simReal = simulator.NewFleet(), map[string]simulator.Device{dev.ID: dev}
	if err := s.app.simFleet.Start(dev); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.app.simFleet.StopAll)
	s.app.simModels = simulator.Models()
	s.app.simDevices = []app.SimulatedDevice{{ID: dev.ID, Name: dev.Name, Model: dev.Model, Address: dev.Address, Port: dev.Port, Versions: dev.Versions, Running: true}}
	s.push(&s.u.hdr.simulator)
	s.settle("the devices", func() bool { return s.u.sim.read })
	s.push(&s.u.sim.row(dev.ID).page)
	s.settle("the page", func() bool { return s.u.sim.page != nil && s.u.sim.page.read })
	return s, s.u.sim.page
}

func (p *simPage) control(key string) *simulator.PageControl {
	i := slices.IndexFunc(p.data.Controls, func(c simulator.PageControl) bool { return c.Key == key })
	if i < 0 {
		return &simulator.PageControl{}
	}
	return &p.data.Controls[i]
}

func (p *simPage) computed(name string) string {
	for _, x := range p.data.Computed {
		if x.Name == name && x.State != nil {
			return x.State.Name
		}
	}
	return ""
}

// The page of a running device: what is set is set on the device, what it says of
// itself follows, a breakdown is started and ended, and everything put back.
func TestASimulatedDeviceIsAdjustedFromItsPage(t *testing.T) {
	s, p := theILO(t, 1400)
	if len(p.data.Controls) == 0 || p.computed("Overall state") != "ok" || p.data.Changed {
		t.Fatalf("a device just started: %d controls, %q, changed %v", len(p.data.Controls), p.computed("Overall state"), p.data.Changed)
	}

	// A state chosen in its list.
	fan := p.control("fan.3")
	at := slices.IndexFunc(fan.States, func(x simulator.State) bool { return x.Name == "failed" })
	p.states["fan.3"].Choose(at)
	s.settle("the fan stopped", func() bool { return p.computed("Overall state") == "degraded" })
	if got := p.states["fan.3"].Selected; got != at {
		t.Errorf("the list shows %d, want %d", got, at)
	}
	if !p.data.Changed || len(p.data.Changes) == 0 {
		t.Errorf("changed %v, %d changes said", p.data.Changed, len(p.data.Changes))
	}
	// Back where the model starts it, by the button beside it or all at once.
	s.push(&p.restore)
	s.settle("put back", func() bool { return p.computed("Overall state") == "ok" && !p.data.Changed })

	// A slider sends the last place it was drawn to, and says when it was let go.
	s.u.set(p, "cpu1", 60, false)
	s.u.set(p, "cpu1", 75, false)
	s.u.set(p, "cpu1", 90, true)
	if v := p.at(p.control("cpu1")); v != 90 {
		t.Errorf("drawn to 90, the page shows %v", v)
	}
	s.settle("too hot", func() bool { return p.control("cpu1").Value == 90 && p.computed("Temperatures") == "degraded" })
	calls := s.app.simCalls()
	if n := len(slices.DeleteFunc(calls, func(c string) bool { return !strings.HasPrefix(c, "set ilo cpu1") })); n != 2 {
		t.Errorf("three places drawn through were sent %d times, want the first and the last", n)
	}
	if !slices.Contains(s.app.simCalls(), "set ilo cpu1 kept") {
		t.Error("let go, the slider was not kept")
	}
	s.push(p.modes["cpu1"])
	s.settle("given back to what it follows", func() bool { return !p.control("cpu1").ByHand && p.control("cpu1").Value < 90 })

	// A breakdown about one fan among several.
	p.breaks["fan-stopped"].which.Choose(1)
	s.frame()
	s.push(&p.breaks["fan-stopped"].run)
	s.settle("a fan stops", func() bool { return len(p.data.Runs) == 1 && p.control("fan.2").Value == float64(fan.States[at].Value) })
	if r := p.data.Runs[0]; r.Row != 2 || !r.Next.IsZero() {
		t.Errorf("under way: %+v", r)
	}
	s.push(p.mends[runKey(p.data.Runs[0])])
	s.settle("ended", func() bool { return len(p.data.Runs) == 0 })

	// Escape goes back to the list, then closes the dialog.
	s.u.sim.escape()
	if s.u.sim.page != nil || !s.u.sim.open {
		t.Error("Escape did not go back to the list")
	}
}

// How it answers is set from the same page, at once, and only what was set is sent.
func TestTheFaultsAreSetFromThePage(t *testing.T) {
	s, p := theILO(t, 1400)
	faults := func() (out []simulator.Faults) {
		for _, c := range s.app.simCalls() {
			if raw, ok := strings.CutPrefix(c, "faults ilo "); ok {
				var f simulator.Faults
				if err := json.Unmarshal([]byte(raw), &f); err != nil {
					t.Fatal(err)
				}
				out = append(out, f)
			}
		}
		return out
	}
	p.answers.errKind.Choose(1)
	s.settle("an error", func() bool { return len(faults()) == 1 })
	if f := faults()[0]; f.Error != "genErr" || f.ErrorPercent != 100 {
		t.Errorf("an error chosen: %+v", f)
	}
	if len(p.data.Parts) == 0 {
		t.Fatal("the iLO names no part of itself")
	}
	p.answers.part.Choose(1)
	s.settle("in one part", func() bool { return len(faults()) == 2 })
	if f := faults()[1]; f.Under != p.data.Parts[0].OID || f.Error != "genErr" {
		t.Errorf("limited to a part: %+v", f)
	}
	s.push(&p.answers.clear)
	s.settle("nothing wrong", func() bool { return len(faults()) == 3 })
	if f := faults()[2]; f != (simulator.Faults{CounterSpeed: 1}) && f != (simulator.Faults{}) {
		t.Errorf("cleared: %+v", f)
	}
}

// A breakdown is put together by hand, tried on the running device, and kept.
func TestABreakdownIsMadeInTheWindow(t *testing.T) {
	s, p := theILO(t, 1400)
	s.push(&p.create)
	f := p.form
	if f == nil || len(f.lines) != 1 {
		t.Fatal("the form did not open with a line")
	}
	draft := func() (simulator.BreakdownDraft, int, string) { return f.draft(p.data.Controls, nil) }
	list := breakTargets(p.data.Controls)
	to := func(l *breakLine, key string) {
		t.Helper()
		at := slices.IndexFunc(list, func(x breakTarget) bool { return x.key == key })
		if at < 0 {
			t.Fatalf("no %q to change", key)
		}
		l.what.Choose(at)
		s.frame()
	}

	// The first processor little by little, and a fan chosen when it is started, later.
	to(f.lines[0], "cpu1")
	f.lines[0].value = 74
	f.lines[0].when.Choose(1)
	single(&f.lines[0].delay, "10")
	s.push(&f.add)
	to(f.lines[1], "fan")
	f.lines[1].state.Choose(1)
	s.frame()
	f.lines[1].when.Choose(1)
	single(&f.lines[1].delay, "8")
	s.frame()
	d, rows, wrong := draft()
	if wrong != "" || rows != 6 || d.Choose != "fans" || len(d.Steps) != 2 {
		t.Fatalf("%q, %d rows, %+v", wrong, rows, d)
	}
	if a, b := d.Steps[0], d.Steps[1]; a.Over != 10*time.Minute || a.Set["cpu1"].Number != 74 || b.After != 8*time.Minute || b.Set["fan"].State != "degraded" {
		t.Errorf("the steps: %+v", d.Steps)
	}
	// It comes back every two hours, once it can.
	f.ends.Choose(endAgain)
	single(&f.last, "6")
	s.frame()
	if _, _, wrong := draft(); wrong != "native.simbreak.tooLate" {
		t.Errorf("a change after the end: %q", wrong)
	}
	single(&f.last, "30")
	s.frame()
	if d, _, wrong := draft(); wrong != "" || d.For != 30*time.Minute || d.Every != 2*time.Hour || d.EndOver != 2*time.Minute {
		t.Errorf("%q, %+v", wrong, d)
	}

	// A second kind of part cannot be chosen at the start too, nor one thing twice.
	s.push(&f.add)
	to(f.lines[2], "disk")
	if _, _, wrong := draft(); wrong != "native.simbreak.twoChosen" {
		t.Errorf("two kinds chosen: %q", wrong)
	}
	to(f.lines[2], "cpu1")
	f.lines[2].when.Choose(1)
	single(&f.lines[2].delay, "10")
	s.frame()
	if _, _, wrong := draft(); wrong != "native.simbreak.twice" {
		t.Errorf("the same thing twice: %q", wrong)
	}
	s.push(&f.lines[2].remove)
	if len(f.lines) != 2 {
		t.Fatalf("%d lines left", len(f.lines))
	}

	// Kept, it needs a name; the program's model is not the one written to.
	s.push(&f.keep)
	if slices.ContainsFunc(s.app.simCalls(), func(c string) bool { return strings.HasPrefix(c, "keep") }) {
		t.Error("a breakdown with no name was kept")
	}
	f.name.SetText("Dusty server")
	s.frame()
	s.push(&f.keep)
	s.settle("kept", func() bool { return p.form == nil })
	if !slices.ContainsFunc(s.app.simCalls(), func(c string) bool {
		return strings.HasPrefix(c, "keep ilo in HPE ProLiant DL380 Gen10 (iLO 5) (my model) ")
	}) {
		t.Errorf("kept as %q", s.app.simCalls())
	}

	// Tried, from what the device is set to now.
	s.u.set(p, "inlet", 50, true)
	s.settle("the room is hot", func() bool { return p.control("inlet").To == 50 })
	s.push(&p.create)
	f = p.form
	s.push(&f.asIs)
	if len(f.lines) != 1 || f.lines[0].key != "inlet" || f.lines[0].value != 50 {
		t.Fatalf("what is set now: %d lines", len(f.lines))
	}
	s.push(&f.try)
	s.settle("tried", func() bool { return p.form == nil && len(p.data.Runs) == 1 })
}

// A model that is a file is said in its own words, in the window's language when it
// has them; one coded in the program has a page too, with nothing to set on it.
func TestAModelOfAFileIsSaidInItsWords(t *testing.T) {
	s, p := theILO(t, 700)
	m := s.u.modelOf("hpe-ilo5")
	if got := s.u.modelName(m, m.ID); got != "HPE ProLiant DL380 Gen10 (iLO 5)" {
		t.Errorf("named %q", got)
	}
	s.u.tr = inWords(t, "fr")
	s.frame()
	if got := s.u.simText(m, "Fan {#}", simulator.Spot{Row: 3}); got == "Fan 3" || !strings.HasSuffix(got, "3") {
		t.Errorf("in French, a fan is %q", got)
	}
	if got := s.u.modelDescription(m); got == m.Description || got == "" {
		t.Error("its description is not in French")
	}
	for _, x := range m.Params {
		if got := s.u.paramName(m, x); got == x.Label || got == "" {
			t.Errorf("its number %q is said %q in French", x.Name, got)
		}
	}
	s.frame()
	if p.failed != "" {
		t.Error(p.failed)
	}

	dev := simulator.Device{ID: "sw", Name: "sw-01", Model: "cisco-catalyst-24", Address: "127.0.0.1", Port: 1, Versions: []string{"v2c"}, Community: "public"}
	s.app.simReal["sw"] = dev
	s.app.simDevices = append(s.app.simDevices, app.SimulatedDevice{ID: "sw", Name: "sw-01", Model: dev.Model, Address: "127.0.0.1", Port: 1})
	s.u.sim.page = nil
	s.settle("two devices", func() bool { return len(s.u.sim.devices) == 2 })
	s.push(&s.u.sim.row("sw").page)
	s.settle("its page", func() bool { return s.u.sim.page.read })
	if p := s.u.sim.page; p.failed != "" || len(p.data.Controls) < 50 {
		t.Errorf("the page of another device: %q, %d controls", p.failed, len(p.data.Controls))
	}
}

var codeWord = regexp.MustCompile(`^[a-z]+[A-Z]\w*$`)

// Every sentence of a file that comes with SnmpLens is in the languages the window
// speaks, or a page would be half in English.
func TestTheShippedModelsSpeakEveryLanguage(t *testing.T) {
	entries, err := os.ReadDir("../../frontend/src/i18n")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range simulator.Models() {
		if m.Name == "" {
			continue
		}
		d := simulator.Device{ID: "x", Name: "x", Model: m.ID, Address: "127.0.0.1", Port: 1, Versions: []string{"v2c"}, Community: "public"}
		p, err := simulator.NewFleet().Page(d)
		if err != nil {
			t.Fatal(err)
		}
		said := map[string]bool{m.Description: true}
		for _, c := range p.Controls {
			said[c.Name], said[c.Group] = true, true
			for _, s := range c.States {
				said[s.Name] = true
			}
		}
		for _, c := range p.Computed {
			said[c.Name] = true
			if c.State != nil {
				said[c.State.Name] = true
			}
		}
		for _, b := range p.Breakdowns {
			said[b.Name], said[b.Note] = true, true
		}
		for _, x := range p.Parts {
			said[x.Name] = true
		}
		for _, x := range m.Params {
			said[x.Label] = true
		}
		delete(said, "")
		for _, e := range entries {
			lang, isFile := strings.CutSuffix(e.Name(), ".json")
			if !isFile {
				continue
			}
			for x := range said {
				// English is what the file is written in, but for a state called by one word
				// of code: noPowerInput.
				if lang == "en" && !codeWord.MatchString(x) {
					continue
				}
				if m.Texts[lang][x] == "" {
					t.Errorf("%s says %q in no %s", m.ID, x, lang)
				}
			}
		}
	}
}

// The ports of a switch are a wall of numbered squares, a line for each member, and
// what is set is the one chosen's. A breakdown is started about one of them.
func TestThePortsOfAStackAreAWall(t *testing.T) {
	s, p := simulated(t, 1400, simulator.Device{ID: "ex", Name: "ex-01", Model: "juniper-ex4300"})
	wall := p.walls["Ports/ports"]
	if wall == nil {
		t.Fatalf("no wall of ports: %v", slices.Collect(maps.Keys(p.walls)))
	}
	if p.shows(p.control("port.50")) || !p.shows(p.control("port.1")) {
		t.Error("the settings on the page are not the first port's")
	}
	// The second port of the second member.
	s.push(wall.Option(49))
	s.frame()
	s.frame()
	chosen := p.states["port.50"]
	if chosen == nil || !p.shows(p.control("port.50")) {
		t.Fatal("the port chosen has no setting")
	}
	if which := p.breaks["cable-out"].which.Selected; which != 49 {
		t.Errorf("a breakdown would be about port %d", which+1)
	}
	at := slices.IndexFunc(p.control("port.50").States, func(x simulator.State) bool { return x.Name == "shut" })
	chosen.Choose(at)
	s.settle("the port shut", func() bool { return p.control("port.50").To == float64(p.control("port.50").States[at].Value) })
	m := s.u.modelOf("juniper-ex4300")
	if got := s.u.simNamed(m, p.control("port.50").Name, p.control("port.50").Spot); !strings.Contains(got, "ge-1/0/1") {
		t.Errorf("the second port of the second member is %q", got)
	}
	// What just changed names the port as the switch does.
	s.settle("what changed", func() bool { return len(p.data.Changes) > 0 })
}

// A square says what is wrong with what it is about, whatever else is well with it: an
// access point that is lost, the radio of which is not said to be down.
func TestASquareSaysWhatIsWrong(t *testing.T) {
	s, p := simulated(t, 1400, simulator.Device{ID: "wlc", Name: "wlc-01", Model: "cisco-wlc-5520"})
	tones := func() (bad []int) {
		cells, _ := p.squares("Access points", "aps")
		if len(cells) == 0 {
			t.Fatal("no wall of access points")
		}
		for i, c := range cells {
			if c.Tone != kit.StateGood {
				bad = append(bad, i+1)
			}
		}
		return bad
	}
	if got := tones(); len(got) != 0 {
		t.Fatalf("access points %v are not well at first", got)
	}
	if err := s.app.simFleet.BreakDown("wlc", "ap-lost", 3); err != nil {
		t.Fatal(err)
	}
	s.settle("the third access point is said to be lost", func() bool { return slices.Equal(tones(), []int{3}) })
}
