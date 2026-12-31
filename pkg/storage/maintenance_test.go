package storage

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
)

var tonight = time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)

func planned(t *testing.T, st *Storage, w maintenance.Window) maintenance.Window {
	t.Helper()
	if w.Reason == "" {
		w.Reason = "new firmware"
	}
	if w.Start.IsZero() {
		w.Start = tonight
	}
	if w.End.IsZero() {
		w.End = w.Start.Add(3 * time.Hour)
	}
	if w.Devices == nil {
		w.Devices = []maintenance.Device{{Address: "10.0.0.1", Name: "sw-1", Senders: []string{"10.0.0.1", "10.1.0.1"}}}
	}
	w, err := st.SaveMaintenance(w, w.Start.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func runOf(w maintenance.Window, start time.Time) maintenance.Run {
	end := start.Add(w.End.Sub(w.Start))
	return maintenance.Run{Window: w.Number, Start: start, End: end, Planned: end, Reason: w.Reason, Devices: w.Devices, By: w.By}
}

func TestAMaintenanceIsKept(t *testing.T) {
	st := newTestStorage(t)
	w := planned(t, st, maintenance.Window{Again: maintenance.Weekly, Days: []int{2, 6}, Zone: "Europe/Paris", By: "ada", Off: true})
	if w.Number == 0 || w.Rev != 1 {
		t.Fatalf("%+v", w)
	}
	list, err := st.Maintenances()
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	if got := list[0]; !got.Same(w) || got.Reason != w.Reason || got.By != "ada" || !got.Off || !got.MadeAt.Equal(w.MadeAt) ||
		!slices.Equal(got.Devices[0].Senders, w.Devices[0].Senders) || !got.Seen.Equal(tonight.Add(-time.Second)) {
		t.Errorf("%+v", got)
	}
	other := w
	other.Reason, other.By = "another", "bob"
	if other, err = st.SaveMaintenance(other, tonight); err != nil || other.Rev != 2 {
		t.Fatal(other, err)
	}
	if _, err := st.SaveMaintenance(w, tonight); !errors.Is(err, maintenance.ErrOvertaken) {
		t.Errorf("kept over what it was not opened from: %v", err)
	}
	if list, _ = st.Maintenances(); list[0].Reason != "another" || list[0].By != "ada" {
		t.Errorf("%+v", list[0])
	}
	if err := st.DeleteMaintenance(w.Number); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteMaintenance(w.Number); !errors.Is(err, maintenance.ErrGone) {
		t.Error(err)
	}
	if _, err := st.SaveMaintenance(other, tonight); !errors.Is(err, maintenance.ErrGone) {
		t.Error(err)
	}
	if again := planned(t, st, maintenance.Window{}); again.Number == w.Number {
		t.Error("the number of one that is gone names another")
	}
}

func TestATimeBeginsAndEnds(t *testing.T) {
	st := newTestStorage(t)
	once, daily := planned(t, st, maintenance.Window{}), planned(t, st, maintenance.Window{Again: maintenance.Daily})
	for _, w := range []maintenance.Window{once, daily, once} { // the last says it again
		if err := st.BeginRuns(w.Number, []maintenance.Run{runOf(w, tonight)}, tonight); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.BeginRuns(daily.Number, []maintenance.Run{runOf(daily, tonight.Add(24*time.Hour))}, tonight.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := st.RunsSince(tonight.Add(100 * time.Hour))
	if err != nil || len(list) != 3 || list[0].Window != once.Number || !list[0].End.Equal(tonight.Add(3*time.Hour)) || list[0].Moved() {
		t.Fatalf("%+v %v", list, err)
	}
	r := list[0]
	r.End, r.MovedBy = tonight.Add(time.Hour), "bob"
	if err := st.ChangeRun(r); err != nil {
		t.Fatal(err)
	}
	r.Left, r.More = []events.Event{{ID: "e", Summary: "it does not answer"}}, 2
	said := []RoutedGroup{{Event: events.Event{ID: "over-1"}, SinkIDs: []string{"mail"}, Subject: "s"}}
	for range 2 {
		if err := st.EndRun(r, said); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := st.ListDeliveries("", 10); err != nil || len(out) != 1 {
		t.Errorf("said once: %+v %v", out, err)
	}
	if err := st.ChangeRun(r); !errors.Is(err, maintenance.ErrNotNow) {
		t.Errorf("one that is over is moved: %v", err)
	}
	if list, _ := st.Maintenances(); len(list) != 1 || list[0].Number != daily.Number {
		t.Errorf("one that was once is still to come: %+v", list)
	}
	past, more, total, err := st.PastRuns(maintenance.Filter{})
	if err != nil || len(past) != 1 || more || total != 1 || past[0].MovedBy != "bob" || !past[0].Moved() || past[0].Left[0].Summary != "it does not answer" || past[0].More != 2 || past[0].By != once.By {
		t.Errorf("%+v %v %d %v", past, more, total, err)
	}
	if list, _ := st.RunsSince(tonight.Add(time.Hour)); len(list) != 3 {
		t.Errorf("one that ended a moment ago is not given: %+v", list)
	}
}

func TestThoseThatAreOverComeInPages(t *testing.T) {
	st := newTestStorage(t)
	for i := range 5 {
		w := planned(t, st, maintenance.Window{Start: tonight.Add(time.Duration(i/2) * time.Hour), Devices: []maintenance.Device{{Address: fmt.Sprintf("10.0.0.%d", i%2)}}})
		r := runOf(w, w.Start)
		if err := errors.Join(st.BeginRuns(w.Number, []maintenance.Run{r}, w.Start), st.EndRun(r, nil)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		devices []string
		want    []int64
	}{{nil, []int64{5, 4, 3, 2, 1}}, {[]string{"10.0.0.1"}, []int64{4, 2}}, {[]string{}, nil}} {
		var got []int64
		f := maintenance.Filter{Devices: c.devices, Limit: 2}
		for {
			list, more, total, err := st.PastRuns(f)
			if err != nil || total != len(c.want) {
				t.Fatal(total, err)
			}
			for _, r := range list {
				got = append(got, r.Window)
			}
			if !more {
				break
			}
			f.Before = list[len(list)-1].Key()
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.devices, got, c.want)
		}
	}
}

func TestAnEventIsMarkedOnce(t *testing.T) {
	st := newTestStorage(t)
	w := planned(t, st, maintenance.Window{})
	if err := st.BeginRuns(w.Number, []maintenance.Run{runOf(w, tonight)}, tonight); err != nil {
		t.Fatal(err)
	}
	in := func(id, category, source string) events.Event {
		e, err := st.InsertEvent(events.Event{ID: id, Ts: stamp(tonight.Add(time.Minute)), Category: category, Kind: events.KindTrapReceived, Severity: "major",
			State: events.StateOpen, CorrID: "c-" + id, TitleKey: "k", Source: source, Maintenance: w.Number}, "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	trap, poll, quiet := in("a", events.CategoryTrap, "10.1.0.1"), in("b", events.CategoryReachability, "10.0.0.1"), in("c", events.CategoryTrap, "10.0.0.1")
	key := maintenance.Key{Window: w.Number, Start: tonight}
	groups := []RoutedGroup{{Event: trap, Withheld: key}, {Event: poll, Withheld: key}, {Event: poll, Withheld: key, SinkIDs: []string{"log"}}}
	for range 2 { // as after a crash
		if err := st.EnqueueRouted(groups, poll.Seq); err != nil {
			t.Fatal(err)
		}
	}
	if list, _ := st.RunsSince(tonight); list[0].Held != 2 {
		t.Errorf("%d counted, want 2", list[0].Held)
	}
	page, err := st.QueryEvents(events.Filter{Maintenance: w.Number})
	if err != nil || len(page.Items) != 2 || !page.Items[0].Withheld || page.Items[0].Maintenance != w.Number {
		t.Errorf("%+v %v", page.Items, err)
	}
	if out, _ := st.ListDeliveries("", 10); len(out) != 1 || out[0].SinkID != "log" {
		t.Errorf("%+v", out)
	}
	for _, c := range []struct {
		sources []string
		since   time.Time
		want    int
	}{{[]string{"10.0.0.1"}, tonight, 2}, {[]string{"10.0.0.1", "10.1.0.1"}, tonight, 3}, {[]string{"10.0.0.1"}, tonight.Add(time.Hour), 0}, {nil, tonight, 0}} {
		if list, err := st.EventsSince(c.sources, c.since); err != nil || len(list) != c.want {
			t.Errorf("%v: %+v %v", c.sources, list, err)
		}
	}
	end := quiet
	end.ID, end.Category, end.CorrID, end.State = "d", events.CategoryReachability, "c-b", events.StateResolved
	if end, err = st.InsertEvent(end, ""); err != nil {
		t.Fatal(err)
	}
	if e, ok, err := st.Opened(end); err != nil || !ok || e.ID != "b" {
		t.Errorf("%+v %v %v", e, ok, err)
	}
	if list, err := st.TrapsBefore(quiet, 5); err != nil || len(list) != 0 {
		t.Errorf("%+v %v", list, err)
	}
}

func TestARuleSaysThatItAlwaysSends(t *testing.T) {
	st := newTestStorage(t)
	r, err := st.SaveRoute(notify.Route{Name: "collector", Enabled: true, Always: true})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListRoutes(); err != nil || !list[0].Always {
		t.Errorf("%+v %v", list, err)
	}
	r.Always = false
	if _, err = st.SaveRoute(r); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.ListRoutes(); list[0].Always {
		t.Error("it still does")
	}
}
