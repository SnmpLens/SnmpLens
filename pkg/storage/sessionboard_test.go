package storage

import (
	"testing"
	"time"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
)

// A dashboard is replaced whole, with what it polls and computes; what the
// session read stays, that of an object it no longer reads included.
func TestADashboardIsReplacedAndItsReadingsStay(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)
	id, err := st.CreateSession("Server", "1.1,1.2", []string{"10.0.0.1"}, 5000, "v2c", now, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	one := 1.0
	st.QueueDataPoints([]DataPoint{{SessionID: id, Target: "10.0.0.1", OID: "1.1", Timestamp: now, Value: &one}, {SessionID: id, Target: "10.0.0.1", OID: "1.2", Timestamp: now, Value: &one}})
	st.flushBatch()

	formula := "rate(1.3)"
	is := Session{ID: id, Name: "Mine", OID: "1.2,1.3", IntervalMs: 60000,
		Thresholds: map[string]*Thresholds{"1.2": {Max: &one, AlertEnabled: true}},
		Calcs:      []calc.Value{{Key: calc.Key(formula, ""), Name: "In", Formula: formula}},
		Preset:     &SessionPreset{Name: "Mine", Widgets: []preset.Widget{{Kind: preset.KindValue, OIDs: []string{"1.2"}}}}}
	if err := st.UpdateSessionBoard(is); err != nil {
		t.Fatal(err)
	}
	all, err := st.ListSessions()
	if err != nil || len(all) != 1 {
		t.Fatalf("%d sessions, %v", len(all), err)
	}
	got := all[0]
	if got.Name != "Mine" || got.OID != is.OID || got.IntervalMs != 60000 || len(got.Calcs) != 1 || got.Thresholds["1.2"] == nil ||
		got.Preset == nil || len(got.Preset.Widgets) != 1 || len(got.Targets) != 1 {
		t.Errorf("kept: %+v", got)
	}
	stats, err := st.GetSessionStats(id)
	if err != nil || stats.TotalPoints != 2 {
		t.Errorf("%d readings left, %v", stats.TotalPoints, err)
	}

	is.Calcs, is.Thresholds = nil, nil
	if err := st.UpdateSessionBoard(is); err != nil {
		t.Fatal(err)
	}
	if all, _ = st.ListSessions(); len(all[0].Calcs) != 0 || len(all[0].Thresholds) != 0 {
		t.Errorf("what it no longer computes and watches: %+v", all[0])
	}
	is.ID = "gone"
	if err := st.UpdateSessionBoard(is); err == nil {
		t.Error("a session that is not there was written")
	}
}

// The retention takes the readings and the sessions that were nothing else:
// never a dashboard, which is made by hand and is nowhere else.
func TestTheRetentionKeepsADashboard(t *testing.T) {
	st := newTestStorage(t)
	old := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	board, err := st.CreateSession("Mine", "1.1", []string{"10.0.0.1"}, 5000, "v2c", old, nil, nil,
		&SessionPreset{Name: "Mine", Widgets: []preset.Widget{{Kind: preset.KindValue, OIDs: []string{"1.1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	plain, err := st.CreateSession("", "1.1", []string{"10.0.0.1"}, 5000, "v2c", old, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{board, plain} {
		if err := st.UpdateSession(id, false, old); err != nil {
			t.Fatal(err)
		}
	}
	if stats, err := st.GetSessionStats(board); err != nil || stats.TotalPoints != 0 {
		t.Errorf("a dashboard that read nothing yet: %+v, %v", stats, err)
	}
	_, removed, err := st.Cleanup(24 * time.Hour)
	if err != nil || len(removed) != 1 || removed[0] != plain {
		t.Errorf("removed %v, %v: want the session alone", removed, err)
	}
}
