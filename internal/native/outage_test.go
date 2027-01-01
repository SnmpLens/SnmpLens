package native

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/storage"
)

// behind is sw-7 with two devices behind it that are targets, and one that is only heard of.
func behind(addresses []string) (app.Outage, error) {
	o := app.Outage{Mapped: true, At: time.Now()}
	for _, a := range addresses {
		o.Stopped = append(o.Stopped, app.OutageDevice{Addresses: []string{a}, Name: a})
	}
	if slices.Contains(addresses, "10.0.0.7") {
		o.Cut = []app.OutageDevice{
			{Addresses: []string{"10.0.0.8"}, Name: "sw-8", Core: true, Part: 1},
			{Addresses: []string{"10.0.0.9"}, Name: "ap-9", Part: 1},
			{Name: "phone-1", Part: 1},
		}
		o.Near = []maintenance.Near{{Address: "10.0.0.1", Name: "core-1", Ports: []int{3, 4}}}
	}
	return o, nil
}

func outaged(t *testing.T) (*shell, *maintenanceForm) {
	t.Helper()
	s := maintained(t)
	for _, d := range [][2]string{{"10.0.0.9", "ap-9"}, {"10.0.0.1", "core-1"}, {"10.0.0.5", "sw-5"}} {
		s.app.book.List = append(s.app.book.List, app.Target{Address: d[0], Label: d[1], Enabled: true})
	}
	s.u.known.book = nil
	s.app.stops = behind
	showSessions(s, []storage.Session{{ID: "s", Name: "up", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.8", "10.0.0.7"}, IntervalMs: 60000}}, map[string]bool{"s": true}, nil)
	s.u.planMaintenance(false, "10.0.0.7")
	f := s.u.maint.form
	s.settle("what stops", func() bool { return f.cost.now() })
	return s, f
}

// The form says what its devices cut off, puts it in the maintenance for that and no more, and
// those follow the devices that are worked on.
func TestTheFormSaysWhatStops(t *testing.T) {
	s, f := outaged(t)
	s.wants("3 other devices will be out of reach", "1 of them a switch or a router", "One of them is watched", "Add these 2", "What core-1 says of its ports")
	if strings.Contains(s.drawn(), "phone-1") {
		t.Error("their names are there before they are asked for")
	}
	s.push(&f.cost.which)
	s.wants("ap-9, phone-1, sw-8")
	s.push(&f.cost.add)
	s.wants("Cut off with them", "a fault of their own is still sent", "1 other device will be out of reach", "It is not one of your targets")
	if got := f.of.devices(); !slices.Equal(got, []string{"10.0.0.7"}) || !slices.Equal(f.cost.with, []string{"10.0.0.8", "10.0.0.9"}) {
		t.Fatalf("worked on %q, cut off %q", got, f.cost.with)
	}

	// Kept, and opened again: each is there for what it was.
	f.reason.SetText("Replacing the switch")
	s.plans()
	run := s.now()[0]
	if got := maintenance.Worked(run.Devices); !slices.Equal(got, []string{"10.0.0.7"}) || len(run.Devices) != 3 {
		t.Fatalf("in progress: %+v", run.Devices)
	}
	if in := s.u.maint.until; in["10.0.0.7"].cut || !in["10.0.0.8"].cut {
		t.Errorf("the marks: %+v", in)
	}
	s.push(&s.u.maint.toAll)
	s.u.showMaintenance(maintenanceRun(run))
	s.settle("it beside the list", func() bool { return strings.Contains(s.drawn(), "nothing to report") })
	s.u.changeMaintenance(s.u.maint.page.Windows[0].Window)
	f = s.u.maint.form
	s.settle("what stops", func() bool { return f.cost.now() })
	if got := f.of.devices(); !slices.Equal(got, []string{"10.0.0.7"}) || len(f.cost.with) != 2 {
		t.Errorf("opened on %q, with %q", got, f.cost.with)
	}

	// One that is chosen is worked on, and is no longer among those cut off.
	f.of.chosen = append(f.of.chosen, s.u.oneDevice("10.0.0.8"))
	s.frame()
	s.settle("what stops", func() bool { return f.cost.now() })
	if w, _ := f.window(time.Now()); !slices.Equal(maintenance.Worked(w.Devices), []string{"10.0.0.7", "10.0.0.8"}) || len(w.Devices) != 3 {
		t.Errorf("once it is chosen: %+v", w.Devices)
	}
	// Another device in the place of the first: nothing is cut off any more.
	f.of.chosen = []deviceSet{s.u.oneDevice("10.0.0.5")}
	s.frame()
	s.settle("what stops", func() bool { return f.cost.now() })
	if len(f.cost.with) != 0 {
		t.Errorf("still with them: %q", f.cost.with)
	}
	s.wants("Nothing else is cut off")
	f.of.chosen = nil
	s.frame()
	if f.cost.got != nil || f.cost.asked != nil {
		t.Error("something stops with no device")
	}
}

// What is not known is said, and is not taken for nothing.
func TestTheFormSaysWhatItDoesNotKnow(t *testing.T) {
	s, f := outaged(t)
	ask := func(o app.Outage, err error) string {
		s.app.stops = func([]string) (app.Outage, error) { return o, err }
		f.cost.asked, f.cost.got, f.cost.failed = nil, nil, nil
		s.settle("an answer", func() bool { return f.cost.got != nil || f.cost.failed != nil })
		return s.drawn()
	}
	stopped := []app.OutageDevice{{Addresses: []string{"10.0.0.7"}, Name: "sw-7"}}
	lone := []app.OutageDevice{{Addresses: []string{"10.0.0.7"}, Name: "sw-7", Alone: true}}
	sure := "Nothing else is cut off"
	for name, c := range map[string]struct {
		o    app.Outage
		err  error
		want string
		sure bool
	}{
		"all is known":      {o: app.Outage{Mapped: true, Stopped: stopped, At: time.Now()}, want: sure, sure: true},
		"no map":            {want: "the network was never read"},
		"on no map":         {o: app.Outage{Mapped: true, Unknown: []string{"10.0.0.7"}}, want: "1 device"},
		"no link":           {o: app.Outage{Mapped: true, Stopped: lone}, want: "No link of sw-7 is known"},
		"others apart":      {o: app.Outage{Mapped: true, Stopped: stopped, Apart: 4}, want: "No known link joins 4 other devices"},
		"read long ago":     {o: app.Outage{Mapped: true, Stopped: stopped, At: time.Now().AddDate(0, 0, -9)}, want: "was last read on", sure: true},
		"an earlier server": {err: team.Earlier, want: "This server is of an earlier version"},
		"it failed":         {err: errors.New("the disk is full"), want: "could not be worked out"},
		"not all is seen":   {o: app.Outage{Mapped: true, Stopped: stopped, Others: 2}, want: "2 of them are in no group"},
		"two addresses": {o: app.Outage{Mapped: true, Stopped: []app.OutageDevice{{Addresses: []string{"10.0.0.7", "10.0.0.5"}, Name: "sw-7"}}},
			want: "Another target is one of these devices, at another address: sw-5"},
	} {
		if said := ask(c.o, c.err); !strings.Contains(said, c.want) || strings.Contains(said, sure) != c.sure {
			t.Errorf("%s: %s", name, said)
		}
	}
	ask(app.Outage{Mapped: true, Stopped: []app.OutageDevice{{Addresses: []string{"10.0.0.7", "10.0.0.5"}}}}, nil)
	s.push(&f.cost.add)
	if got := f.of.devices(); !slices.Equal(got, []string{"10.0.0.7", "10.0.0.5"}) {
		t.Errorf("its other address: %q", got)
	}
}

// The last answer alone is shown, whichever comes first, and a device that is masked stays so.
func TestTheFormShowsTheLastAnswer(t *testing.T) {
	s, f := outaged(t)
	first, asked := make(chan struct{}), make(chan struct{}, 2)
	s.app.stops = func(addresses []string) (app.Outage, error) {
		asked <- struct{}{}
		if len(addresses) == 1 {
			<-first
		}
		return app.Outage{Mapped: true, Cut: []app.OutageDevice{{Addresses: []string{"10.0.0.9"}, Name: "ap-9"}}, Stopped: make([]app.OutageDevice, len(addresses))}, nil
	}
	f.cost.asked = nil
	s.frame()
	<-asked
	f.of.chosen = append(f.of.chosen, s.u.oneDevice("10.0.0.5"))
	s.settle("the second", func() bool { return f.cost.now() && len(f.cost.got.Stopped) == 2 })
	close(first)
	for range 5 {
		s.frame()
		time.Sleep(10 * time.Millisecond)
	}
	if len(f.cost.got.Stopped) != 2 {
		t.Error("an answer about other devices is shown")
	}
	s.u.anon.on = true
	s.u.planMaintenance(false, "10.0.0.7", "10.0.0.5")
	f = s.u.maint.form
	f.cost.open = true
	s.settle("what stops", func() bool { return f.cost.now() })
	if said := s.drawn(); strings.Contains(said, "ap-9") || strings.Contains(said, "sw-5") {
		t.Errorf("named in Anonymous Mode: %s", said)
	}
}

// On the map, all of them at once: the form waits, and comes back with what was typed.
func TestWhatStopsIsSeenOnTheMap(t *testing.T) {
	s, p := openLarge(t)
	var cores []string
	for _, n := range p.graph.Nodes {
		if n.Name == "core-1" || n.Name == "core-2" {
			cores = append(cores, n.Address)
		}
	}
	if len(cores) != 2 {
		t.Fatalf("the cores: %q", cores)
	}
	s.app.book = &app.TargetBook{List: []app.Target{{Address: cores[0], Label: "core-1", Enabled: true}, {Address: cores[1], Label: "core-2", Enabled: true}},
		Groups: []app.TargetGroup{{ID: "default", Name: "Default"}}}
	s.u.known.book, s.u.network.book = nil, nil
	s.app.stops = func(addresses []string) (app.Outage, error) {
		return app.Outage{Mapped: true, Stopped: make([]app.OutageDevice, len(addresses)), Cut: []app.OutageDevice{{Name: "x"}}}, nil
	}
	s.pressTab(tabMonitor)
	s.u.planMaintenance(true, cores...)
	f := s.u.maint.form
	f.reason.SetText("Both at once")
	s.settle("what stops", func() bool { return f.cost.now() })
	s.push(&f.cost.show)
	s.settle("the map", func() bool { return len(p.falls) == 2 })
	if s.u.maint.form != nil || !s.u.mapShown() {
		t.Error("the form is over the map")
	}
	_, both := p.stops(p.falls...)
	_, one := p.stops(p.falls[0])
	if len(both) == 0 || len(both) == len(one) || len(p.cut) != len(both) {
		t.Errorf("%d cut off by both, %d by one of them, %d shown", len(both), len(one), len(p.cut))
	}
	s.wants("If core-1 and 1 other stop", "Back to the maintenance")
	s.push(&p.barClose)
	s.frame()
	if s.u.maint.form != f || f.reason.Text() != "Both at once" || len(f.of.devices()) != 2 || len(p.falls) != 0 {
		t.Errorf("the form did not come back: %+v", s.u.maint.form)
	}
	// And so it does when one goes elsewhere.
	s.settle("what stops", func() bool { return f.cost.now() })
	s.push(&f.cost.show)
	s.settle("the map", func() bool { return len(p.falls) == 2 })
	s.press(key.NameEscape, 0)
	s.frame()
	if s.u.maint.form != f {
		t.Error("Escape loses the form")
	}
}
