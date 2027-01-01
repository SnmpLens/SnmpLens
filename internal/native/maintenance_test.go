package native

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/topology"
)

// The maintenances of the supervision the journal has, or none.

func (f *fakeIncidents) Maintenances(q maintenance.Filter) (maintenance.Page, error) {
	eng, _, err := f.theirs()
	if eng == nil || err != nil {
		return maintenance.Page{}, err
	}
	return eng.MaintenanceQuery(q)
}

func (f *fakeIncidents) SaveMaintenance(w maintenance.Window) (maintenance.Window, error) {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return w, err
	}
	return eng.MaintenanceSave(w, by)
}

func (f *fakeIncidents) onMaintenances(do func(*engine.Engine, string) error) error {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return err
	}
	return do(eng, by)
}

func (f *fakeIncidents) EndMaintenance(number int64) error {
	return f.onMaintenances(func(eng *engine.Engine, by string) error { return eng.MaintenanceEnd(number, by) })
}

func (f *fakeIncidents) ExtendMaintenance(number int64, until time.Time) error {
	return f.onMaintenances(func(eng *engine.Engine, by string) error { return eng.MaintenanceExtend(number, until, by) })
}

func (f *fakeIncidents) DeleteMaintenance(number int64) error {
	return f.onMaintenances(func(eng *engine.Engine, _ string) error { return eng.MaintenanceDelete(number) })
}

func (f *fakeIncidents) Outage(_ context.Context, addresses []string) (app.Outage, error) {
	if f.stops == nil {
		return app.Outage{}, nil
	}
	return f.stops(addresses)
}

// maintained is a window with a supervision that has a rule for everything, and two switches.
func maintained(t *testing.T) *shell {
	t.Helper()
	s := supervised(t, 1500)
	s.app.book = &app.TargetBook{List: []app.Target{{Address: "10.0.0.7", Label: "sw-7", Enabled: true}, {Address: "10.0.0.8", Label: "sw-8", Enabled: true}},
		Groups: []app.TargetGroup{{ID: "default", Name: "Default"}}}
	s.u.known.book = nil
	eng := s.app.fakeJournal.real
	sink, err := eng.NotifySaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true, Webhook: notify.WebhookConfig{URL: "http://127.0.0.1:9/x"}})
	if err == nil {
		_, err = eng.NotifySaveRoute(notify.Route{Name: "all", Enabled: true, SinkIDs: []string{sink.ID}})
	}
	if err != nil {
		t.Fatal(err)
	}
	s.settle("the maintenances", func() bool { return s.u.maint.known && s.u.incidents.known })
	return s
}

func (s *shell) now() []maintenance.Run { return s.u.maint.page.Now }

// The window is drawn before the application has started, and there is nobody to ask yet.
func TestTheMaintenancesWaitForTheApplication(t *testing.T) {
	s := newShell(t, 1400)
	s.frame()
	s.frame()
	if s.u.maint.asking || s.u.maint.known || s.u.incidents.asking {
		t.Fatal("they are asked for before it has started")
	}
	s.u.m.started = true
	s.frame()
	s.settle("they are read", func() bool { return s.u.maint.known })
}

// plans saves the form as it is, and waits.
func (s *shell) plans() {
	s.t.Helper()
	f := s.u.maint.form
	if f == nil {
		s.t.Fatal("no form")
	}
	rev := s.u.maint.rev
	s.frame()
	s.push(&f.save)
	s.settle("it to be kept", func() bool {
		return (s.u.maint.form == nil || f.problem != "") && !f.busy && s.u.maint.rev > rev && !s.u.maint.stale && !s.u.maint.asking
	})
	if f.problem != "" {
		s.t.Fatal(f.problem)
	}
}

// From the targets to the end of it: two devices are put in maintenance, one of them says
// that something is wrong and nobody is told, and it is ended.
func TestDevicesArePutInMaintenance(t *testing.T) {
	s := maintained(t)
	p := &s.u.maint
	s.wants("Maintenance")
	s.u.planMaintenance(false, "10.0.0.7", "10.0.0.8")
	s.frame()
	s.frame()
	f := p.form
	if s.shows(&f.save) {
		t.Error("it can be planned with no reason")
	}
	s.wants("sw-7", "sw-8", "Now", "Later", "30m", "4h", "No alert of these devices is sent meanwhile")
	f.reason.SetText("Replacing the switch")
	s.plans()
	if now := s.now(); len(now) != 1 || len(now[0].Devices) != 2 || now[0].End.Sub(now[0].Start) != time.Hour || p.until["10.0.0.7"].until.IsZero() {
		t.Fatalf("in progress: %+v", now)
	}
	s.port("10.0.0.7", "3", false, 0)
	s.journalled(1)
	s.settle("it to be known as not sent", func() bool { return s.u.events.items[0].Withheld })
	s.wants("sw-7, sw-8", "in maintenance until", "Replacing the switch", "not sent")
	if len(s.said) != 1 { // what was planned, and nothing of the port
		t.Errorf("said %q", s.said)
	}

	s.push(&p.banner)
	l := p.all
	s.settle("what stands", func() bool {
		return l != nil && len(l.alerts.Items) == 1 && len(s.now()) == 1 && len(s.now()[0].Left) == 1
	})
	s.wants("In progress until", strings.ToUpper("Where the devices stand"), "nothing to report", strings.ToUpper("Alerts not sent · 1"), "ifIndex 3")
	s.push(&l.extend)
	s.push(&p.longer.span.chips[2])
	s.push(&p.longer.yes)
	s.settle("it to last longer", func() bool { return p.longer == nil && s.now()[0].Moved() })
	if r := s.now()[0]; r.End.Sub(r.Start) != 3*time.Hour {
		t.Errorf("extended to %s", r.End)
	}
	s.push(&l.journal)
	s.settle("the journal", func() bool { return p.all == nil && !s.u.events.loading && s.u.events.filter.Maintenance > 0 })
	if len(s.u.events.items) != 1 {
		t.Errorf("those not sent: %+v", s.u.events.items)
	}
	s.wants("Not sent: Replacing the switch")
	s.push(&s.u.events.maintenanceGone)
	if s.u.events.filter.Maintenance != 0 {
		t.Error("the filter stays")
	}

	s.push(&p.end)
	s.settle("the end", func() bool { return len(s.now()) == 0 && len(p.page.Past) == 1 })
	if len(p.until) != 0 {
		t.Errorf("still in one: %v", p.until)
	}
	s.push(&p.toAll)
	s.settle("the list", func() bool { return p.all != nil && !p.asking })
	p.all.table.Update(s.gtx)
	s.u.showMaintenance(maintenanceRun(p.page.Past[0]))
	s.settle("the one that is over", func() bool { return len(p.all.alerts.Items) == 1 })
	s.wants("Over", "Ended before it was planned to", strings.ToUpper("Where the devices stood at the end"), "ifIndex 3")
	s.push(&p.all.change)
	if f := p.form; f == nil || f.was.Number != 0 || f.reason.Text() != "Replacing the switch" || f.when.Selected != 1 || len(f.of.devices()) != 2 {
		t.Errorf("planned again: %+v", p.form)
	}
	p.escape()
	s.push(&p.all.close)
	s.push(&p.all.back)
	if p.all != nil {
		t.Error("the list stays")
	}
}

// One that comes again: planned, changed, switched off and deleted.
func TestAMaintenanceThatComesAgain(t *testing.T) {
	s := maintained(t)
	p := &s.u.maint
	s.push(&p.toAll)
	s.wants("No maintenance yet")
	s.push(&p.all.make)
	f := p.form
	f.reason.SetText("Backup of the NAS")
	f.of.chosen = []deviceSet{s.u.oneDevice("10.0.0.8")}
	next := time.Now().AddDate(0, 0, 3)
	f.from.day.SetText(next.Format("2.1.2006")) // as somebody writes it
	f.from.hour.SetText("23h")
	f.to.hour.SetText("2:00")
	s.frame()
	s.frame()
	if got, want := f.to.day.Text(), next.AddDate(0, 0, 1).Format(dayWritten); got != want {
		t.Errorf("it ends on %s, not %s", got, want)
	}
	f.again.Choose(2)
	s.frame()
	s.frame()
	day := (int(next.Weekday()) + 6) % 7
	if !f.on[day] {
		t.Error("the day it begins is not one of those of the week")
	}
	s.wants("Every week: "+s.u.dayName(day+1), "from 23:00 to 02:00 the next day", "First time: ")
	s.plans()
	w := p.page.Windows[0]
	if w.Again != maintenance.Weekly || !slices.Equal(w.Days, []int{day + 1}) || w.End.Sub(w.Start) != 3*time.Hour || w.Zone != maintenance.LocalZone() ||
		w.Next.From.Local().Format(hourWritten+" "+dayWritten) != "23:00 "+next.Format(dayWritten) {
		t.Fatalf("planned: %+v", w)
	}
	s.wants("Planned", "Backup of the NAS", "Next: ", "sw-8")

	s.push(&p.all.change)
	f = p.form
	if f.on[day] != true || f.from.hour.Text() != "23:00" || f.to.hour.Text() != "02:00" || f.again.Selected != 2 || f.when.Selected != 1 {
		t.Errorf("opened again: %+v", f)
	}
	f.again.Choose(3)
	f.last.Selected = 1
	s.frame()
	s.wants("On the last day of every month")
	s.plans()
	if w := p.page.Windows[0]; w.Again != maintenance.Monthly || !w.Last || w.Days != nil {
		t.Errorf("changed: %+v", w)
	}

	chosen := func(label string) {
		t.Helper()
		s.push(&p.all.dots)
		for _, it := range p.all.items {
			if it.Label == label {
				p.all.menu.Close()
				it.do()
				s.frame()
				return
			}
		}
		t.Fatalf("no %q in the menu", label)
	}
	chosen("Disable")
	s.settle("it to be off", func() bool { return p.page.Windows[0].Off })
	s.wants("Switched off")
	chosen("Duplicate")
	if f := p.form; f.was.Number != 0 || f.was.Off || f.again.Selected != 3 || f.last.Selected != 1 {
		t.Errorf("another like it: %+v", f.was)
	}
	p.escape()
	chosen("Delete…")
	s.wants("will not come any more")
	s.push(&p.remove.yes)
	s.settle("it to go", func() bool { return len(p.page.Windows) == 0 })
	s.wants("no longer in the list")
}

// What is typed and is no date, no hour, or no time to come is said, and is not planned.
func TestWhatIsWrongInAMaintenanceIsSaid(t *testing.T) {
	s := maintained(t)
	s.u.planMaintenance(true, "10.0.0.7")
	f := s.u.maint.form
	f.reason.SetText("x")
	s.frame()
	if !s.shows(&f.save) {
		t.Error("as proposed it cannot be planned")
	}
	for _, c := range []struct {
		do   func()
		want string
	}{
		{func() { f.from.day.SetText("tomorrow") }, "“tomorrow” is not a date"},
		{func() { f.from.day.SetText("01/02/2031"); f.from.hour.SetText("25:00") }, "“25:00” is not a time"},
		{func() { f.from.hour.SetText("10:00"); f.toMoved = true; f.to.day.SetText("31/01/2031") }, "The end must be after the beginning"},
		{func() { f.to.day.SetText("01/05/2031") }, "at most 31 days"},
		{func() { f.again.Choose(2); f.on = [7]bool{} }, "Choose at least one day of the week"},
	} {
		c.do()
		s.frame()
		s.frame()
		if c.want == "Choose at least one day of the week" {
			f.on = [7]bool{}
			s.frame()
		}
		s.wants(c.want)
		if s.shows(&f.save) {
			t.Errorf("%s: it can be planned", c.want)
		}
	}
	f.again.Choose(0)
	f.from.set(time.Now().Add(-2 * time.Hour))
	f.to.set(time.Now().Add(2 * time.Hour))
	s.frame()
	s.push(&f.save)
	s.settle("a no", func() bool { return f.problem != "" })
	s.wants("cannot begin in the past")
}

// One in progress keeps its hours, and is of other devices from now on.
func TestAMaintenanceInProgressIsChanged(t *testing.T) {
	s := maintained(t)
	p := &s.u.maint
	s.u.planMaintenance(false, "10.0.0.7")
	p.form.reason.SetText("one")
	s.plans()
	s.u.changeMaintenance(p.page.Windows[0].Window)
	f := p.form
	s.frame()
	s.wants("It is in progress: its hours stay as they are")
	if strings.Contains(s.drawn(), "Later") {
		t.Error("its hours are offered")
	}
	f.of.chosen = []deviceSet{s.u.oneDevice("10.0.0.8")}
	s.plans()
	if r := s.now()[0]; len(r.Devices) != 1 || r.Devices[0].Address != "10.0.0.8" {
		t.Errorf("%+v", r.Devices)
	}
	n := &topology.Node{Address: "10.0.0.8"}
	if badges := s.u.maintenanceBadge(n); len(badges) != 1 || badges[0].text != "maintenance" {
		t.Errorf("on the map: %+v", badges)
	}
}

// Everybody sees them; planning one and ending it take more.
func TestMaintenancesByWhoeverMay(t *testing.T) {
	s := maintained(t)
	p := &s.u.maint
	s.u.planMaintenance(false, "10.0.0.7")
	p.form.reason.SetText("one")
	s.plans()
	for _, role := range []accounts.Role{accounts.Reader, accounts.Operator, accounts.Admin} {
		s.as(role)
		s.settle("them", func() bool { return len(s.now()) == 1 })
		s.u.allMaintenances()
		s.frame()
		s.u.showMaintenance(maintenanceRun(s.now()[0]))
		s.frame()
		s.wants("one", "In progress")
		l := p.all
		for name, b := range map[string]*widget.Clickable{"plan": &l.make, "extend": &l.extend, "end": &l.end, "the menu": &l.dots} {
			if got := s.shows(b); got != role.Covers(accounts.Operator) {
				t.Errorf("%s: %s offered: %v", role, name, got)
			}
		}
		s.push(&l.back)
		for name, b := range map[string]*widget.Clickable{"extend": &p.extend, "end": &p.end} {
			if got := s.shows(b); got != role.Covers(accounts.Operator) {
				t.Errorf("%s: %s offered over the journal: %v", role, name, got)
			}
		}
	}
}

func TestAServerWithoutMaintenances(t *testing.T) {
	s := supervised(t, 1500)
	s.app.fakeIncidents.fails = team.Earlier
	s.u.maint.again()
	s.settle("the answer", func() bool { return s.u.maint.earlier })
	if s.u.canMaintain() || strings.Contains(s.drawn(), "aintenance") || len(s.said) != 0 {
		t.Errorf("they are offered, said %q", s.said)
	}
}

// A rule may send all the same, unless the server is of a version that would not keep it.
func TestARuleMaySendDuringAMaintenance(t *testing.T) {
	s := openNotify(t)
	f := &s.u.settings.notify
	for _, earlier := range []bool{false, true} {
		s.push(&f.addRoute)
		r := f.route
		s.u.maint.earlier = earlier
		s.size.Y = 2400
		s.frame()
		if shown := strings.Contains(s.drawn(), "Send even during a maintenance"); shown == earlier {
			t.Errorf("a server of an earlier version: %v, offered: %v", earlier, shown)
		}
		r.name.SetText("Collector")
		r.always.Value = !earlier
		s.frame()
		s.push(&r.save)
		s.settle("the rule saved", func() bool { return f.route == nil })
	}
	if !s.app.ntRoute[0].Always || s.app.ntRoute[1].Always {
		t.Errorf("saved %+v", s.app.ntRoute)
	}
}

func TestAMaintenanceNamesNobodyInAnonymousMode(t *testing.T) {
	s := maintained(t)
	s.u.planMaintenance(false, "10.0.0.7")
	s.u.maint.form.reason.SetText("10.0.0.7 moves")
	s.plans()
	s.u.anon.on = true
	s.u.toasts = kit.Toasts{}
	s.u.allMaintenances()
	s.u.showMaintenance(maintenanceRun(s.now()[0]))
	s.frame()
	s.frame()
	if text := s.drawn(); strings.Contains(text, "10.0.0.7") || strings.Contains(text, "sw-7") {
		t.Errorf("it is named:\n%s", text)
	}
}

// One that is over is proposed on the first day its hours are to come.
func TestOnTheNextDay(t *testing.T) {
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, time.Local) }
	for _, c := range []struct{ from, to, now, wantFrom, wantTo time.Time }{
		{at(3, 23), at(4, 2), at(10, 12), at(10, 23), at(11, 2)},
		{at(3, 9), at(3, 10), at(10, 12), at(11, 9), at(11, 10)},
		{at(20, 9), at(20, 10), at(10, 12), at(20, 9), at(20, 10)},
	} {
		if from, to := onTheNext(c.from, c.to, c.now); !from.Equal(c.wantFrom) || !to.Equal(c.wantTo) {
			t.Errorf("%s to %s is proposed %s to %s", c.from, c.to, from, to)
		}
	}
}

// Nobody is told on the desktop either of a device in maintenance.
func TestTheDesktopIsNotToldDuringAMaintenance(t *testing.T) {
	d, out, _, _ := testDesk(t)
	d.setPrefs(deskPrefs{traps: true, events: true})
	d.event(events.Event{Severity: "critical", Maintenance: 3})
	d.offer(&trapItem{source: "10.0.0.7", quiet: true}) // on this goroutine, or it is told
	d.event(events.Event{Severity: "critical", Summary: "another"})
	if got := out.all(); len(got) != 1 {
		t.Errorf("told %q", got)
	}
}
