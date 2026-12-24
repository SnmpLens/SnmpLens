package storage

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/calc"
)

func calcSession() Session {
	return Session{Name: "uplink", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 5000, SnmpVersion: "v2c",
		StartedAt: "2026-12-24T12:00:00Z", Thresholds: map[string]*Thresholds{"calc:ab": {AlertEnabled: true}},
		Calcs: []calc.Value{{Key: "calc:ab", Name: "In", Formula: "rate(1.3.6.1.2.1.2.2.1.10.3) * 8", Unit: "bit/s"}}}
}

func TestASessionKeepsItsComputedValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitoring.db")
	st, err := Init(path)
	if err != nil {
		t.Fatal(err)
	}
	want := calcSession()
	id, err := st.AddSession(want)
	if err != nil {
		t.Fatal(err)
	}
	// As it comes back from a restored backup, too: stopped, under its own ID.
	restored := want
	restored.ID, restored.StoppedAt, restored.StartedAt = "restored", "2026-12-24T13:00:00Z", "2026-12-24T11:00:00Z"
	if err := st.InsertSession(restored); err != nil {
		t.Fatal(err)
	}
	st.Close()

	if st, err = Init(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	got, err := st.ListSessions()
	if err != nil || len(got) != 2 {
		t.Fatalf("%d sessions, %v", len(got), err)
	}
	want.ID, want.Active = id, true
	if !reflect.DeepEqual(got[0], want) || !reflect.DeepEqual(got[1], restored) {
		t.Errorf("sessions came back as\n%+v\n%+v", got[0], got[1])
	}
	if s := got[0].Series(); !slices.Equal(s, []string{"1.3.6.1.2.1.1.3.0", "calc:ab"}) {
		t.Errorf("series %v", s)
	}
	if c, ok := got[0].Calc("calc:ab"); !ok || c.Name != "In" {
		t.Errorf("the value of its key: %+v, %v", c, ok)
	}
	if _, ok := got[0].Calc("1.3.6.1.2.1.1.3.0"); ok {
		t.Error("an OID has a computed value")
	}
}

// A failed ALTER must cost no session: those without a computed value are
// created and listed as before, and one with is refused rather than kept
// without what it was made for.
func TestWithoutTheCalcsColumnSessionsStillWork(t *testing.T) {
	st := newTestStorage(t)
	st.sessionsHaveCalcs = false
	plain := calcSession()
	plain.Calcs = nil
	if _, err := st.AddSession(plain); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddSession(calcSession()); err == nil || !strings.Contains(err.Error(), "computed values") {
		t.Errorf("a session lost its formulas: %v", err)
	}
	if got, err := st.ListSessions(); err != nil || len(got) != 1 {
		t.Errorf("%d sessions, %v", len(got), err)
	}
}

func TestAnUnreadableFormulaListDoesNotHideTheSession(t *testing.T) {
	st := newTestStorage(t)
	id, err := st.AddSession(calcSession())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE sessions SET calcs = '{not json' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ListSessions(); err != nil || len(got) != 1 || got[0].Calcs != nil || got[0].OID == "" {
		t.Errorf("listed %+v, %v", got, err)
	}
}
