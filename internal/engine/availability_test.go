package engine

import (
	"math"
	"testing"
	"time"

	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
)

func since(d time.Duration, more ...string) availability.Query {
	now := time.Now()
	q := availability.Query{Edges: []int64{now.Add(-d).UnixMilli(), now.Add(time.Hour).UnixMilli()}, Listed: true}
	if more != nil {
		q.Targets = more
	}
	return q
}

func theDevice(t *testing.T, eng *Engine, q availability.Query) availability.Device {
	t.Helper()
	a, err := eng.MonitorAvailability(q)
	if err != nil || len(a.Devices) != 1 {
		t.Fatalf("%+v, %v", a, err)
	}
	return a.Devices[0]
}

// A device that is read, goes silent and comes back: what is said of it is what happened, and
// is said still by another start.
func TestHowAvailableADeviceWas(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Name: "sw", Versions: []string{"v2c"}, Community: "secret"})
	dir := t.TempDir()
	eng := New(Options{DataDir: dir})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer func() { eng.Close() }()
	id, err := eng.MonitorCreate(SessionDraft{Name: "texts", OIDs: []string{"1.3.6.1.2.1.1.1.0"}, Targets: []string{d.Target()}, IntervalMs: 250,
		SnmpVersion: "v2c", Conn: MonitorConnection{Community: "secret", TimeoutSec: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := eng.MonitorAvailability(since(time.Hour)); err != nil || len(a.Devices) != 0 {
		t.Errorf("before anything was read: %+v, %v", a, err)
	}
	if got := theDevice(t, eng, since(time.Hour, d.Target())); got.Unknown == 0 || got.Up+got.Down != 0 || got.Listed[0].Why != availability.First {
		t.Errorf("of a device that is named: %+v", got)
	}
	if err := eng.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	until := func(what string, ok func(availability.Device) bool) availability.Device {
		t.Helper()
		for tries := 0; ; tries++ {
			a, err := eng.MonitorAvailability(since(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if len(a.Devices) == 1 && ok(a.Devices[0]) {
				return a.Devices[0]
			}
			if tries > 3000 {
				t.Fatalf("%s: %+v", what, a.Devices)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// It is asked for a text alone, and answers.
	until("it answers", func(v availability.Device) bool { return v.Up > 500 && v.Down == 0 })
	d.Stop()
	until("it is silent", func(v availability.Device) bool { return v.Down > 500 && v.Listed[0].Goes && v.Listed[0].Event != "" })
	d.Restart()
	until("it is back", func(v availability.Device) bool {
		return v.Outages == 1 && v.Listed[0].Kind == availability.Down && !v.Listed[0].Goes
	})
	if err := eng.MonitorStop(id); err != nil {
		t.Fatal(err)
	}
	was := theDevice(t, eng, since(time.Hour))
	eng.Close()

	eng = New(Options{DataDir: dir})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	is := theDevice(t, eng, since(time.Hour))
	if is.Up != was.Up || is.Down != was.Down || is.Outages != 1 || is.Longest != was.Longest {
		t.Errorf("after another start it is\n%+v\nand was\n%+v", is, was)
	}
	if is.Listed[0].Kind != availability.Unknown || is.Listed[0].Why != availability.Stopped || !is.Listed[0].Goes {
		t.Errorf("since it was stopped: %+v", is.Listed)
	}
	if err := eng.MonitorDeleteSession(id); err != nil {
		t.Fatal(err)
	}
	if a, err := eng.MonitorAvailability(since(time.Hour)); err != nil || len(a.Devices) != 0 {
		t.Errorf("once its session is deleted: %+v, %v", a, err)
	}
}

// What is said of an outage: the event, the incident it is in, and not the one that only
// overlaps it. A maintenance is taken out.
func TestWhatIsListedOfADevice(t *testing.T) {
	eng := newTestApp(t)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(min int) time.Time { return now.Add(time.Duration(min-300) * time.Minute) }
	minute := time.Minute.Milliseconds()
	for m := range 301 {
		down := m >= 60 && m < 90 || m >= 120 && m < 130 || m >= 200 && m < 220
		if m < 150 || m > 170 {
			eng.reach.Round("s", at(m).UnixMilli(), minute, map[string]bool{"10.0.0.1": !down, "10.0.0.2": true})
		}
	}
	event := func(min int, source string) events.Event {
		e, err := eng.storage.InsertEvent(events.Event{Ts: at(min).Format(time.RFC3339), Category: events.CategoryReachability, Kind: events.KindReachabilityDown,
			Severity: "critical", TitleKey: "k", Source: source, State: events.StateOpen, CorrID: at(min).String(), Summary: "no answer"}, "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	first, second := event(60, "10.0.0.1"), event(120, "10.0.0.1")
	event(61, "10.0.0.2")
	i, err := eng.storage.OpenIncident(incidents.Draft{Title: "silent", Events: []string{second.ID}},
		[]storage.Joining{{Event: second, Subject: incidents.SubjectOf(second, nil, nil)}}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	w, err := eng.storage.SaveMaintenance(maintenance.Window{Reason: "Firmware", Start: at(195), End: at(215), Devices: devices("10.0.0.1")}, at(194))
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.storage.BeginRuns(w.Number, []maintenance.Run{{Window: w.Number, Start: at(195), End: at(215), Planned: at(215), Reason: w.Reason, Devices: w.Devices}}, at(195)); err != nil {
		t.Fatal(err)
	}
	q := availability.Query{Edges: []int64{at(0).UnixMilli(), at(150).UnixMilli(), at(300).UnixMilli()}, Targets: []string{"10.0.0.1"}, Listed: true}
	d := theDevice(t, eng, q)
	if d.Down != 45*minute || d.Outages != 3 || d.Longest != 30*minute || d.Maintenance != 20*minute || d.Unknown != 22*minute || d.Up != 213*minute {
		t.Errorf("%+v", d.Sums)
	}
	if len(d.Parts) != 2 || d.Parts[0].Down != 40*minute || d.Parts[1].Down != 5*minute || d.Parts[1].Outages != 1 {
		t.Errorf("by part: %+v", d.Parts)
	}
	kinds := ""
	for _, l := range d.Listed {
		kinds += l.Kind + " "
	}
	if kinds != "down maintenance unknown down down " {
		t.Fatalf("listed: %s", kinds)
	}
	if l := d.Listed[3]; l.Event != second.ID || l.Incident != i.Number {
		t.Errorf("the second outage: %+v", l)
	}
	if l := d.Listed[4]; l.Event != first.ID || l.Incident != 0 {
		t.Errorf("the first outage: %+v", l)
	}
	if l := d.Listed[1]; l.Number != w.Number || l.Reason != "Firmware" || l.Counts != 20*minute {
		t.Errorf("the maintenance: %+v", l)
	}
	// Written, it is the same.
	eng.keepReach()
	if again := theDevice(t, eng, q); again.Sums != d.Sums {
		t.Errorf("once it is written: %+v", again.Sums)
	}
	if _, err := eng.MonitorAvailability(availability.Query{}); err == nil {
		t.Error("a question of no time is answered")
	}
}

// What is asked of so many devices over so long is answered at once.
func TestManyDevicesOverAQuarter(t *testing.T) {
	eng := newTestApp(t)
	now, day := time.Now().UnixMilli(), (24 * time.Hour).Milliseconds()
	var all []availability.Stretch
	for d := range 200 {
		target := "10.0.0." + time.Duration(d).String()
		for i := range int64(200) {
			all = append(all, availability.Stretch{Target: target, Session: "s", Up: i%2 == 0, From: now - (200-i)*day/2, To: now - (199-i)*day/2, Every: 60_000})
		}
	}
	if err := eng.storage.SaveReach(all); err != nil {
		t.Fatal(err)
	}
	var q availability.Query
	for i := range int64(91) {
		q.Edges = append(q.Edges, now-(90-i)*day)
	}
	began := time.Now()
	a, err := eng.MonitorAvailability(q)
	t.Logf("%d devices in %v", len(a.Devices), time.Since(began))
	if err != nil || len(a.Devices) != 200 || a.Devices[7].Down < 44*day || a.Devices[7].Down > 46*day {
		t.Errorf("%d devices, %v", len(a.Devices), err)
	}
}

// The dashboard counts readings and this measures time: of the same readings, the two are the
// same to within a round.
func TestTheDashboardSaysTheSame(t *testing.T) {
	eng := newTestApp(t)
	const rounds = 1440
	now := time.Now().UTC().Truncate(time.Second)
	id, err := eng.storage.AddSession(storage.Session{Name: "sw", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 60_000, SnmpVersion: "v2c",
		StartedAt: now.Add(-rounds * time.Minute).Format(time.RFC3339)})
	if err != nil {
		t.Fatal(err)
	}
	var points []storage.DataPoint
	for i := range rounds {
		at, down := now.Add(time.Duration(i-rounds)*time.Minute), i >= 300 && i < 317 || i >= 900 && i < 920
		one := 1.0
		p := storage.DataPoint{SessionID: id, Target: "10.0.0.1", OID: "1.3.6.1.2.1.1.3.0", Timestamp: at.Format(time.RFC3339Nano), Value: &one}
		if down {
			p.Value, p.Error = nil, "request timeout"
		}
		points = append(points, p)
		eng.reach.Round(id, at.UnixMilli(), time.Minute.Milliseconds(), map[string]bool{"10.0.0.1": !down})
	}
	eng.storage.QueueDataPoints(points)
	from := now.Add(-rounds * time.Minute)
	read, silent := 0, 0
	for tries := 0; read < rounds && tries < 300; tries++ {
		got, err := eng.MonitorLoadStates(id, []string{"1.3.6.1.2.1.1.3.0"}, from.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), 600, false)
		if err != nil {
			t.Fatal(err)
		}
		read, silent = 0, 0
		for _, b := range got {
			read += b.Count
			silent += b.Errors
		}
		if read < rounds {
			time.Sleep(100 * time.Millisecond) // they are written a batch at a time
		}
	}
	d := theDevice(t, eng, availability.Query{Edges: []int64{from.UnixMilli(), now.UnixMilli()}})
	share, known := d.Share()
	if counted := 100 * float64(read-silent) / float64(read); !known || silent != 37 || math.Abs(share-counted) > 100.0/rounds {
		t.Errorf("%.4f %% here, and %.4f %% on the dashboard, %d readings of which %d failed", share, counted, read, silent)
	}
}
