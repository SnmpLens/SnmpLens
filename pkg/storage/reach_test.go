package storage

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

func always() bool { return true }

func inOrder(list []availability.Stretch) []availability.Stretch {
	slices.SortFunc(list, func(a, b availability.Stretch) int {
		return cmp.Or(cmp.Compare(a.Target, b.Target), cmp.Compare(a.Session, b.Session), cmp.Compare(a.From, b.From))
	})
	return list
}

func TestWhenTheDevicesAnsweredIsKept(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UnixMilli()
	const hour = int64(time.Hour / time.Millisecond)
	at := func(target, session string, up bool, from, to int64, ended string) availability.Stretch {
		return availability.Stretch{Target: target, Session: session, Up: up, From: now + from*hour, To: now + to*hour, Every: 60_000, Ended: ended}
	}
	list := []availability.Stretch{at("a", "s", true, -50, -20, ""), at("a", "s", false, -20, -19, ""), at("a", "s", true, -19, -2, ""), at("b", "s", true, -50, -2, "off")}
	if err := st.SaveReach(list); err != nil {
		t.Fatal(err)
	}
	// What goes on is written over itself, and once when it is given twice.
	longer := list[2]
	longer.To, longer.Ended = now, "stopped"
	if err := st.SaveReach([]availability.Stretch{list[2], longer, list[0]}); err != nil {
		t.Fatal(err)
	}
	got, err := st.ReachSince(now-21*hour, nil)
	if want := []availability.Stretch{list[0], list[1], longer, list[3]}; err != nil || !slices.Equal(inOrder(got), want) {
		t.Errorf("%v\n%+v\n%+v", err, got, want)
	}
	if got, err := st.ReachSince(now-10*hour, []string{"a", "nobody"}); err != nil || !slices.Equal(got, []availability.Stretch{longer}) {
		t.Errorf("of one device since then: %+v, %v", got, err)
	}
	last, first, err := st.ReachBefore("a", now-10*hour)
	if err != nil || first != list[0].From || !slices.Equal(last, list[1:2]) {
		t.Errorf("before then: %+v, first %d, %v", last, first, err)
	}
	if last, first, err = st.ReachBefore("nobody", now); err != nil || first != 0 || last != nil {
		t.Errorf("of one never asked: %+v, %d, %v", last, first, err)
	}

	// The readings are kept for days, this for a year and more.
	old := at("a", "gone", true, -401*24, -401*24+1, "")
	if err := st.SaveReach([]availability.Stretch{old}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Cleanup(time.Hour); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ReachSince(0, nil); err != nil || len(got) != 4 {
		t.Errorf("after a cleanup: %+v, %v", got, err)
	}
	// A session deleted goes with what it found.
	if err := st.DeleteSession("s"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ReachSince(0, nil); err != nil || len(got) != 0 {
		t.Errorf("after its session went: %+v, %v", got, err)
	}
}

func TestThePastIsReadFromTheReadings(t *testing.T) {
	st := newTestStorage(t)
	began := time.Now().UTC().Truncate(time.Second).Add(-50 * time.Hour)
	id, err := st.CreateSession("session", "1.1,1.2", []string{"up", "down", "texts"}, 60_000, "v2c", stamp(began), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	one := 1.0
	var points []DataPoint
	for i := range 50 * 60 {
		at := stamp(began.Add(time.Duration(i) * time.Minute))
		if i >= 1000 && i < 1100 {
			continue // SnmpLens was closed
		}
		down := i >= 2000 && i < 2030
		for _, target := range []string{"up", "down", "texts"} {
			for _, oid := range []string{"1.1", "1.2"} {
				p := DataPoint{SessionID: id, Target: target, OID: oid, Timestamp: at, Value: &one}
				switch {
				case target == "down" && down, target == "up" && down && oid == "1.2":
					p.Value, p.Error = nil, "request timeout"
				case target == "texts":
					p.Value, p.Error = nil, map[bool]string{true: "", false: "noSuchInstance"}[oid == "1.1"]
				}
				points = append(points, p)
			}
			points = append(points, DataPoint{SessionID: id, Target: target, OID: "calc:1", Timestamp: at, Error: "no value"})
		}
	}
	// The credentials could not be read: the device was asked nothing.
	points = append(points, DataPoint{SessionID: id, Target: "up", OID: "1.1", Timestamp: stamp(began.Add(49*time.Hour + 59*time.Minute + 30*time.Second)), Error: "the credentials of this session could not be read"})
	if err := st.writePoints(points); err != nil {
		t.Fatal(err)
	}
	before := began.Add(50 * time.Hour)
	if _, err := st.db.Exec(`INSERT INTO reach_past (session_id, before) VALUES (?, ?)`, id, before.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if ids, err := st.PastReach(); err != nil || !slices.Equal(ids, []string{id}) {
		t.Fatal(ids, err)
	}
	// Stopped half way, it begins again and comes to the same.
	days := 0
	if err := st.FillReach(id, func() bool { days++; return days < 2 }); err != nil {
		t.Fatal(err)
	}
	if ids, _ := st.PastReach(); len(ids) != 1 {
		t.Fatal("it was taken for done")
	}
	if err := st.FillReach(id, always); err != nil {
		t.Fatal(err)
	}
	if ids, err := st.PastReach(); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	got, err := st.ReachSince(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	minute := func(i int) int64 { return began.Add(time.Duration(i) * time.Minute).UnixMilli() }
	part := func(target string, up bool, from, to int) availability.Stretch {
		return availability.Stretch{Target: target, Session: id, Up: up, From: minute(from), To: minute(to), Every: 60_000}
	}
	want := inOrder([]availability.Stretch{
		part("up", true, 0, 999), part("up", true, 1100, 2999),
		part("texts", true, 0, 999), part("texts", true, 1100, 2999),
		part("down", true, 0, 999), part("down", true, 1100, 2000), part("down", false, 2000, 2030), part("down", true, 2030, 2999),
	})
	if !slices.Equal(inOrder(got), want) {
		t.Errorf("the past is\n%+v\nand not\n%+v", got, want)
	}
}

func TestASessionWithNoReadingHasNoPast(t *testing.T) {
	st := newTestStorage(t)
	if _, err := st.db.Exec(`INSERT INTO reach_past (session_id, before) VALUES (?, ?)`, "gone", time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := st.FillReach("gone", always); err != nil {
		t.Fatal(err)
	}
	if ids, err := st.PastReach(); err != nil || len(ids) != 0 {
		t.Error(ids, err)
	}
}

// A database from before this is told whose readings are to be gone through.
func TestThePastIsListedByTheStepThatAddsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitoring.db")
	db, err := database.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	before := Part
	before.Steps = before.Steps[:slices.IndexFunc(Part.Steps, func(s database.Step) bool { return s.Name == "when each device answered" })]
	if err := before.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions (id, oid, targets, interval_ms, snmp_version, started_at) VALUES ('s', '1.1', '["a"]', 5000, 'v2c', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if ids, err := opened(t, path).PastReach(); err != nil || !slices.Equal(ids, []string{"s"}) {
		t.Error(ids, err)
	}
}

func TestWhatSaidThatADeviceStoppedAnswering(t *testing.T) {
	st := newTestStorage(t)
	began := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	said := func(source, state string, after time.Duration) events.Event {
		e, err := st.InsertEvent(events.Event{Ts: stamp(began.Add(after)), Category: events.CategoryReachability, Kind: events.KindReachabilityDown,
			Severity: "critical", TitleKey: "k", Source: source, State: state, CorrID: "reach|s|" + source, Summary: "no answer"}, "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	first := said("a", events.StateOpen, 0)
	said("a", events.StateResolved, time.Minute)
	said("b", events.StateOpen, time.Minute)
	second := said("a", events.StateOpen, 30*time.Minute)
	got, err := st.UnansweredSince("a", began)
	if err != nil || len(got) != 2 || got[0].Event != first.ID || got[1].Event != second.ID || !got[1].At.Equal(began.Add(30*time.Minute)) {
		t.Errorf("%+v, %v", got, err)
	}
	if got, err = st.UnansweredSince("a", began.Add(time.Second)); err != nil || len(got) != 1 {
		t.Errorf("since a second later: %+v, %v", got, err)
	}
	// In an incident, it outlives the journal.
	i := openIncident(t, st, incidents.Draft{}, Joining{Event: second, Subject: incidents.SubjectOf(second, nil, nil)})
	if got, err = st.UnansweredSince("a", began); err != nil || len(got) != 2 || got[0].Incident != 0 || got[1].Incident != i.Number || got[1].Event != second.ID {
		t.Errorf("in an incident: %+v, %v", got, err)
	}
	if err := st.ClearEvents(); err != nil {
		t.Fatal(err)
	}
	if got, err = st.UnansweredSince("a", began); err != nil || len(got) != 1 || got[0].Incident != i.Number || got[0].Event != "" {
		t.Errorf("once the journal is empty: %+v, %v", got, err)
	}
}
