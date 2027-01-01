package storage

import (
	"testing"
	"time"

	"SnmpLens/pkg/events"
)

// What the Diagnostic counts: the traps of the last hour, and the alerts that have not left.
func TestWhatTheDiagnosticCounts(t *testing.T) {
	st := newTestStorage(t)
	if p, h, err := st.Owed(); p != 0 || h != 0 || err != nil {
		t.Errorf("with nothing to send: %d and %d, %v", p, h, err)
	}
	now := time.Now().UTC()
	trap := func(ago time.Duration, category string) events.Event {
		t.Helper()
		e, err := st.InsertEvent(events.Event{Ts: now.Add(-ago).Format(time.RFC3339), Category: category, Kind: "k", Severity: "warning", TitleKey: "k", Summary: "s", State: events.StateOpen}, "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	trap(3*time.Hour, events.CategoryTrap)
	trap(61*time.Minute, events.CategoryTrap)
	e := trap(50*time.Minute, events.CategoryTrap)
	trap(time.Minute, events.CategorySystem)
	trap(time.Second, events.CategoryTrap)
	if n, err := st.CountSince(events.CategoryTrap, now.Add(-time.Hour), 100); n != 2 || err != nil {
		t.Errorf("%d traps in the last hour, %v", n, err)
	}
	if n, _ := st.CountSince(events.CategoryTrap, now.Add(-24*time.Hour), 3); n != 3 {
		t.Errorf("%d traps are counted, past the most", n)
	}
	for i, state := range []string{"pending", "pending", "waiting", "held", "sent", "dead", "grouped", "dropped"} {
		if _, err := st.db.Exec(`INSERT INTO notify_outbox (event_id, sink_id, event_json, subject, body, state, attempts, next_try_at, created_at) VALUES (?, ?, '{}', '', '', ?, 0, ?, ?)`,
			e.ID, string(rune('a'+i)), state, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	if p, h, err := st.Owed(); p != 2 || h != 2 || err != nil {
		t.Errorf("%d are to be sent and %d held, %v", p, h, err)
	}
}
