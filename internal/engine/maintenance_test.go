package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
)

// kept is an engine with one rule, whose devices can be put in maintenance.
type kept struct{ *paced }

func newKept(t *testing.T, match notify.RouteMatch) *kept {
	t.Helper()
	k := &kept{newPaced(t, notify.Pace{}, match)}
	k.again()
	return k
}

// again is another start of SnmpLens: what is in the database is all there is.
func (k *kept) again() {
	k.Helper()
	k.eng.incidents = openIncidents{}
	k.eng.maint = newMaintenances(k.eng)
	if err := k.eng.maint.load(); err != nil {
		k.Fatal(err)
	}
}

func devices(addresses ...string) (out []maintenance.Device) {
	for _, a := range addresses {
		out = append(out, maintenance.Device{Address: a, Name: "sw-" + a[strings.LastIndex(a, ".")+1:], Senders: []string{a}})
	}
	return out
}

func (k *kept) save(w maintenance.Window) maintenance.Window {
	k.Helper()
	w.Reason = cmpOr(w.Reason, "new firmware")
	if w.Start.IsZero() {
		w.Start = time.Now()
	}
	if w.End.IsZero() {
		w.End = w.Start.Add(time.Hour)
	}
	w, err := k.eng.MaintenanceSave(w, "ada")
	if err != nil {
		k.Fatal(err)
	}
	return w
}

func cmpOr(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

func (k *kept) page() maintenance.Page {
	k.Helper()
	page, err := k.eng.MaintenanceQuery(maintenance.Filter{})
	if err != nil {
		k.Fatal(err)
	}
	return page
}

// at has what begins and ends be done as it is after a while.
func (k *kept) at(d time.Duration) {
	k.Helper()
	if err := k.eng.maint.settle(time.Now().Add(d)); err != nil {
		k.Fatal(err)
	}
}

func (k *kept) event(id string) events.Event {
	k.Helper()
	list, err := k.eng.storage.EventsOf([]string{id})
	if err != nil || len(list) != 1 {
		k.Fatal(list, err)
	}
	return list[0]
}

func TestAnAlertOfADeviceInMaintenanceIsNotSent(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	w := k.save(maintenance.Window{Devices: devices("10.0.0.1")})
	in := k.device("10.0.0.1", false, "c1")
	trap := k.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.3", 3)
	k.device("10.0.0.2", false, "c2")
	if log := k.want("", 1); !strings.Contains(log[0].Subject, "10.0.0.2") {
		t.Errorf("%+v", log)
	}
	for _, id := range []string{in.ID, trap.ID} {
		if e := k.event(id); e.Maintenance != w.Number || !e.Withheld {
			t.Errorf("%+v", e)
		}
	}
	page := k.page()
	if len(page.Now) != 1 || page.Now[0].Held != 2 || page.Now[0].By != "ada" || len(page.Windows) != 1 || !page.Windows[0].Next.IsZero() {
		t.Errorf("%+v", page)
	}
}

func TestARuleSendsAllTheSame(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	k.rule.Always = true
	if _, err := k.eng.NotifySaveRoute(k.rule); err != nil {
		t.Fatal(err)
	}
	w := k.save(maintenance.Window{Devices: devices("10.0.0.1")})
	e := k.device("10.0.0.1", false, "c1")
	k.want("", 1)
	if e := k.event(e.ID); e.Maintenance != w.Number || e.Withheld {
		t.Errorf("%+v", e)
	}
	if err := k.eng.MaintenanceEnd(w.Number, ""); err != nil {
		t.Fatal(err)
	}
	k.want("", 1) // whoever was sent it is not told again
}

// Whoever was told that something began is told that it is over, whatever was planned since.
func TestTheEndOfWhatWasSentLeaves(t *testing.T) {
	for _, again := range []bool{false, true} {
		k := newKept(t, notify.RouteMatch{})
		before := time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
		k.record(events.Event{Ts: before, Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen,
			Source: "10.0.0.1", DedupKey: "reach|10.0.0.1", CorrID: "c1", Summary: "10.0.0.1 stopped responding"}, "")
		k.record(events.Event{Ts: before, Category: events.CategoryTrap, Kind: events.KindTrapReceived, Severity: "minor", State: events.StateOneshot,
			Source: "10.0.0.1", OID: "1.3.6.1.6.3.1.1.5.3", DedupKey: "t", Summary: "down", Params: map[string]any{"ifIndex": 3}}, "")
		k.save(maintenance.Window{Devices: devices("10.0.0.1")})
		if again {
			k.again()
		}
		k.device("10.0.0.1", true, "c1")
		k.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.4", 3)
		k.want("", 4)
		// What begins during it, and ends, is of nobody's concern.
		k.device("10.0.0.1", false, "c2")
		k.device("10.0.0.1", true, "c2")
		k.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.3", 4)
		k.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.4", 4)
		k.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.4", 9) // of which nothing is known
		k.want("", 4)
	}
}

func TestNothingIsSaidWhenAllIsWell(t *testing.T) {
	k := newKept(t, notify.RouteMatch{MinSeverity: "major"}) // which the end is not
	w := k.save(maintenance.Window{Devices: devices("10.0.0.1")})
	k.device("10.0.0.1", false, "c1")
	k.device("10.0.0.1", true, "c1")
	if err := k.eng.MaintenanceEnd(w.Number, "bob"); err != nil {
		t.Fatal(err)
	}
	k.want("", 0)
	page := k.page()
	if len(page.Now)+len(page.Windows) != 0 || page.Total != 1 {
		t.Fatalf("%+v", page)
	}
	if r := page.Past[0]; r.Held != 1 || len(r.Left) != 0 || r.MovedBy != "bob" || !r.Moved() || !r.Over {
		t.Errorf("%+v", r)
	}
	k.device("10.0.0.1", false, "c2")
	k.want("", 1)
}

func TestWhatIsNotBackIsSaidOnce(t *testing.T) {
	k := newKept(t, notify.RouteMatch{MinSeverity: "major"})
	k.save(maintenance.Window{Devices: devices("10.0.0.1", "10.0.0.2", "10.0.0.3")})
	k.device("10.0.0.1", false, "c1")
	k.device("10.0.0.2", false, "c2")
	k.device("10.0.0.2", true, "c2")
	k.trap("10.0.0.3", "1.3.6.1.6.3.1.1.5.3", 3) // which the rule does not send
	k.at(30 * time.Minute)
	k.want("", 0)
	page, err := k.eng.MaintenanceQuery(maintenance.Filter{Left: 1})
	if err != nil || len(page.Now) != 1 || len(page.Now[0].Left) != 2 || page.Now[0].Left[1].OID != ".1.3.6.1.6.3.1.1.5.3" {
		t.Errorf("not over so far: %+v %v", page.Now, err)
	}
	k.again()
	k.at(61 * time.Minute)
	k.at(62 * time.Minute)
	log := k.want("pending", 1)
	if !strings.Contains(log[0].Subject, "Maintenance over: sw-1 (10.0.0.1) still does not answer") {
		t.Errorf("%q", log[0].Subject)
	}
	if r := k.page().Past[0]; len(r.Left) != 2 || r.Left[0].Source != "10.0.0.1" || r.Held != 2 || r.Moved() {
		t.Errorf("%+v", r)
	}
}

// Two that touch, or that are at the same time, are one for whoever is not told.
func TestOneMaintenanceGoesOnWithAnother(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	now := time.Now()
	first := k.save(maintenance.Window{Devices: devices("10.0.0.1", "10.0.0.2"), End: now.Add(30 * time.Minute)})
	k.device("10.0.0.1", false, "c1")
	k.device("10.0.0.2", false, "c2")
	k.save(maintenance.Window{Reason: "another", Devices: devices("10.0.0.1"), Start: now.Add(20 * time.Minute), End: now.Add(time.Hour)})
	k.at(31 * time.Minute)
	if log := k.want("", 1); !strings.Contains(log[0].Subject, "sw-2") {
		t.Errorf("%+v", log)
	}
	if e := k.event("ev-1"); e.Maintenance != first.Number {
		t.Errorf("%+v", e)
	}
	k.at(61 * time.Minute)
	if log := k.want("", 2); !strings.Contains(log[1].Subject, "sw-1") {
		t.Errorf("%+v", log)
	}
}

func TestAMaintenanceIsChanged(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	w := k.save(maintenance.Window{Devices: devices("10.0.0.1")})
	later := w
	later.End = w.End.Add(time.Hour)
	if _, err := k.eng.MaintenanceSave(later, ""); !errors.Is(err, maintenance.ErrRunning) {
		t.Errorf("its hours were changed: %v", err)
	}
	w.Devices, w.Reason = devices("10.0.0.2"), "the other one"
	w, err := k.eng.MaintenanceSave(w, "bob")
	if err != nil {
		t.Fatal(err)
	}
	k.device("10.0.0.1", false, "c1")
	k.device("10.0.0.2", false, "c2")
	k.want("", 1)
	if page := k.page(); len(page.Now) != 1 || page.Now[0].Reason != "the other one" || page.Now[0].Devices[0].Address != "10.0.0.2" || page.Now[0].By != "ada" {
		t.Errorf("%+v", page.Now)
	}
	if err := k.eng.MaintenanceDelete(w.Number); !errors.Is(err, maintenance.ErrBegun) {
		t.Errorf("deleted: %v", err)
	}
	until := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	if err := k.eng.MaintenanceExtend(w.Number, until, "bob"); err != nil {
		t.Fatal(err)
	}
	if r := k.page().Now[0]; !r.End.Equal(until) || !r.Moved() || r.MovedBy != "bob" {
		t.Errorf("%+v", r)
	}
	for until, want := range map[time.Time]error{time.Now().Add(-time.Minute): maintenance.ErrEnds, time.Now().Add(40 * 24 * time.Hour): maintenance.ErrTooLong} {
		if err := k.eng.MaintenanceExtend(w.Number, until, ""); !errors.Is(err, want) {
			t.Errorf("%v: %v", until, err)
		}
	}
	k.at(2 * time.Hour)
	if len(k.page().Now) != 1 {
		t.Error("it ended when it was first to")
	}
	if err := k.eng.MaintenanceEnd(w.Number, ""); err != nil {
		t.Fatal(err)
	}
	if err := k.eng.MaintenanceEnd(w.Number, ""); !errors.Is(err, maintenance.ErrNotNow) {
		t.Errorf("ended twice: %v", err)
	}
	if _, err := k.eng.MaintenanceSave(maintenance.Window{Reason: "late", Devices: devices("10.0.0.1"), Start: time.Now().Add(-time.Hour), End: time.Now().Add(time.Hour)}, ""); !errors.Is(err, maintenance.ErrPast) {
		t.Errorf("planned in the past: %v", err)
	}
}

func TestOneThatComesAgain(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	now := time.Now()
	w := k.save(maintenance.Window{Devices: devices("10.0.0.1"), Again: maintenance.Daily, Start: now, End: now.Add(time.Hour)})
	k.device("10.0.0.1", false, "c1")
	k.want("", 0)
	page := k.page()
	if len(page.Now) != 1 || len(page.Windows) != 1 || page.Windows[0].Next.From.Sub(now) < 22*time.Hour {
		t.Fatalf("%+v", page)
	}
	// What is changed of its hours is of its next times.
	w.End = w.End.Add(time.Hour)
	w, err := k.eng.MaintenanceSave(w, "")
	if err != nil {
		t.Fatal(err)
	}
	if page := k.page(); len(page.Now) != 1 || page.Now[0].End.Sub(now) > time.Hour+time.Minute {
		t.Errorf("%+v", page.Now)
	}
	if err := k.eng.MaintenanceEnd(w.Number, ""); err != nil {
		t.Fatal(err)
	}
	k.want("", 1) // it is still down
	w.Off = true
	if w, err = k.eng.MaintenanceSave(w, ""); err != nil {
		t.Fatal(err)
	}
	if page := k.page(); !page.Windows[0].Next.IsZero() {
		t.Errorf("one that is off comes: %+v", page.Windows)
	}
	k.at(25 * time.Hour)
	if len(k.page().Now) != 0 {
		t.Error("one that is off came")
	}
	w.Off = false
	if w, err = k.eng.MaintenanceSave(w, ""); err != nil {
		t.Fatal(err)
	}
	k.at(25 * time.Hour)
	if len(k.page().Now) != 1 {
		t.Error("it did not come")
	}
	k.at(27 * time.Hour)
	if err := k.eng.MaintenanceDelete(w.Number); err != nil {
		t.Fatal(err)
	}
	if page := k.page(); len(page.Windows) != 0 || page.Total != 2 {
		t.Errorf("the times it was went with it: %+v", page)
	}
}

// An alert that comes at the very moment one begins is of it, written yet or not.
func TestAnAlertOfTheFirstSecond(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	w := k.save(maintenance.Window{Devices: devices("10.0.0.1"), Start: time.Now().Add(time.Hour), End: time.Now().Add(2 * time.Hour)})
	e := events.Event{Category: events.CategoryReachability, Source: "10.0.0.1", Ts: w.Start.Format(time.RFC3339)}
	if got := k.eng.maint.during(e); got != w.Number {
		t.Errorf("%d", got)
	}
	e.Ts = w.Start.Add(-time.Second).Format(time.RFC3339)
	if k.eng.maint.during(e) != 0 {
		t.Error("before it began")
	}
	e.Ts, e.Source = w.Start.Format(time.RFC3339), "10.0.0.2"
	if k.eng.maint.during(e) != 0 {
		t.Error("of another device")
	}
	if next := k.eng.maint.nextAfter(time.Now()); !next.Equal(w.Start) {
		t.Errorf("looked at again at %v", next)
	}
}

func TestTheTesterSaysThatAMaintenanceKeepsIt(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	k.save(maintenance.Window{Devices: devices("10.0.0.1")})
	try := func() string {
		out, err := k.eng.NotifyTryRules(RuleTrial{Event: events.Event{Kind: events.KindReachabilityDown, Source: "10.0.0.1", Severity: "major"}})
		if err != nil || len(out.Sends) != 1 {
			t.Fatal(out, err)
		}
		return out.Sends[0].Skip
	}
	if got := try(); got != SkipMaintenance {
		t.Errorf("%q", got)
	}
	k.rule.Always = true
	if _, err := k.eng.NotifySaveRoute(k.rule); err != nil {
		t.Fatal(err)
	}
	if got := try(); got != "" {
		t.Errorf("%q", got)
	}
}

// As it runs: the router reads the rules on a goroutine of its own, and an end waits for it.
// The desktop of whoever has a window open is not told of it either.
func TestANotificationHeardDuringOneSaysSo(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	k.save(maintenance.Window{Devices: devices("10.0.0.1")})
	for source, want := range map[string]bool{"10.0.0.1": true, "10.0.0.2": false} {
		said := map[string]any{"source": source, "timestamp": time.Now().UTC().Format(time.RFC3339)}
		if k.eng.heard(trapHeard, said); (said["maintenance"] == true) != want {
			t.Errorf("%s: %v", source, said)
		}
	}
}

func TestAMaintenanceOfARunningEngine(t *testing.T) {
	eng, _ := routerApp(t)
	eng.maint = newMaintenances(eng)
	if err := eng.maint.load(); err != nil {
		t.Fatal(err)
	}
	said := make(saying, 1000)
	eng.emitter = said
	eng.maint.loop.Start()
	defer eng.maint.loop.Close()
	i, err := eng.IncidentOpen(incidents.Draft{Title: "work", Device: "10.0.0.7"}, "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := eng.MaintenanceSave(maintenance.Window{Reason: "work", Devices: devices("10.0.0.7"), Start: time.Now(), End: time.Now().Add(time.Hour)}, "")
	if err != nil {
		t.Fatal(err)
	}
	for n := range 40 {
		journals(t, eng, portEvent("10.0.0.7", n, false))
	}
	if err := eng.MaintenanceEnd(w.Number, ""); err != nil {
		t.Fatal(err)
	}
	page, err := eng.MaintenanceQuery(maintenance.Filter{Devices: []string{"10.0.0.7"}})
	if err != nil || len(page.Past) != 1 || page.Past[0].Held != 40 || len(page.Past[0].Left) != 40 {
		t.Errorf("%+v %v", page, err)
	}
	if n := waitForDeliveries(t, eng, 1, 30*time.Second); n != 1 {
		t.Errorf("%d messages", n)
	}
	var names []string
	for until := time.After(30 * time.Second); !slices.Contains(names, eventsMarked); {
		select {
		case name := <-said:
			names = append(names, name)
		case <-until:
			t.Fatalf("no window was told that events were marked: %v", slices.Compact(names))
		}
	}
	if !slices.Contains(names, maintenanceChanged) || i.Number == 0 {
		t.Errorf("%v", slices.Compact(names))
	}
	if page, _ := eng.MaintenanceQuery(maintenance.Filter{Devices: []string{"10.0.0.9"}}); page.Total != 0 || len(page.Past) != 0 {
		t.Errorf("another's: %+v", page)
	}
}

// cutOff puts a switch in maintenance, with the access point it cuts off and the core's port
// that leads to it.
func (k *kept) cutOff() maintenance.Window {
	k.Helper()
	list := devices("10.0.0.2", "10.0.0.3")
	list[1].Why = maintenance.Cut
	return k.save(maintenance.Window{Devices: list, Near: []maintenance.Near{{Address: "10.0.0.1", Name: "core", Senders: []string{"10.9.9.1"}, Ports: []int{7}}}})
}

// reading is an alert on one of a device's values.
func (k *kept) reading(source, oid, corr string) events.Event {
	return k.record(events.Event{Category: events.CategoryThreshold, Kind: events.KindThresholdOpened, Severity: "major", State: events.StateOpen,
		Source: source, OID: oid, DedupKey: corr, CorrID: corr, Summary: oid + " on " + source}, "")
}

// What is expected while a switch is worked on is not sent; what has nothing to do with it is.
func TestWhatAMaintenanceCutsOff(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	w := k.cutOff()
	const down, state, traffic, disk = "1.3.6.1.6.3.1.1.5.3", "1.3.6.1.2.1.2.2.1.8.", "1.3.6.1.2.1.31.1.1.1.6.", "1.3.6.1.4.1.2021.9.1.9.1"
	for _, c := range []struct {
		what     string
		e        events.Event
		withheld bool
	}{
		{"the switch does not answer", k.device("10.0.0.2", false, "c1"), true},
		{"a disk of the switch is full", k.reading("10.0.0.2", disk, "c2"), true},
		{"the access point does not answer", k.device("10.0.0.3", false, "c3"), true},
		{"a disk of the access point is full", k.reading("10.0.0.3", disk, "c4"), false},
		{"the access point says something", k.trap("10.0.0.3", "1.3.6.1.4.1.9.9.41.2.0.1", 0), false},
		{"the core's port to the switch", k.trap("10.0.0.1", down, 7), true},
		{"the same, from another of its addresses", k.trap("10.9.9.1", down, 7), true},
		{"its state is watched", k.reading("10.0.0.1", state+"7", "c5"), true},
		{"and its traffic", k.reading("10.0.0.1", traffic+"7", "c6"), true},
		{"another port of the core", k.trap("10.0.0.1", down, 12), false},
		{"one whose number begins as it does", k.reading("10.0.0.1", state+"71", "c7"), false},
		{"another table, at the same place", k.reading("10.0.0.1", "1.3.6.1.2.1.25.3.3.1.2.7", "c8"), false},
		{"the core does not answer", k.device("10.0.0.1", false, "c9"), false},
	} {
		if got := k.event(c.e.ID); got.Withheld != c.withheld || (got.Maintenance == w.Number) != c.withheld {
			t.Errorf("%s: in maintenance %d, withheld %v", c.what, got.Maintenance, got.Withheld)
		}
	}
}

// What stays wrong is said at the end, of those that were cut off and of the ports too, and
// what was sent meanwhile is not said again.
func TestWhatWasCutOffAndDoesNotComeBack(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	w := k.cutOff()
	k.device("10.0.0.2", false, "c1")
	k.device("10.0.0.2", true, "c1")
	k.device("10.0.0.3", false, "c3")
	k.reading("10.0.0.3", "1.3.6.1.4.1.2021.9.1.9.1", "c4")
	k.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.3", 7)
	k.want("", 1)
	if err := k.eng.MaintenanceEnd(w.Number, ""); err != nil {
		t.Fatal(err)
	}
	log := k.want("", 2)
	body := log[0].Body + log[1].Body
	for _, want := range []string{"2 alerts are still open, on 2 devices", "sw-3 (10.0.0.3)", "core (10.0.0.1)", "Nothing to say of: sw-2"} {
		if !strings.Contains(log[0].Subject+log[1].Subject+body, want) {
			t.Errorf("%q is not said:\n%s", want, body)
		}
	}
	past := k.page().Past
	if len(past) != 1 || len(past[0].Near) != 1 || past[0].Devices[1].Why != maintenance.Cut {
		t.Errorf("%+v", past)
	}
}

// A device worked on, then only cut off by a maintenance that goes on: what had begun and is
// no business of the second is said as the first ends, and the rest as the second does.
func TestWhatTheNextOneDoesNotExpectIsSaid(t *testing.T) {
	k := newKept(t, notify.RouteMatch{})
	first := k.save(maintenance.Window{Devices: devices("10.0.0.3")})
	k.cutOff()
	k.device("10.0.0.3", false, "c1")
	k.reading("10.0.0.3", "1.3.6.1.4.1.2021.9.1.9.1", "c2")
	k.want("", 0)
	if err := k.eng.MaintenanceEnd(first.Number, ""); err != nil {
		t.Fatal(err)
	}
	if log := k.want("", 1); !strings.Contains(log[0].Body, "1.3.6.1.4.1.2021.9.1.9.1") || strings.Contains(log[0].Body, "stopped responding") {
		t.Errorf("%s", log[0].Body)
	}
}
