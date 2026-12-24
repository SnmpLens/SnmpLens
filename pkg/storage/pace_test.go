package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"SnmpLens/pkg/notify"
)

func held(t *testing.T, st *Storage, id string, pace notify.Pace) {
	t.Helper()
	e := newEvent(id)
	e.ID = id
	if err := st.EnqueueRouted([]RoutedGroup{{Event: e, SinkIDs: []string{"s"}, Subject: id, RouteID: "r", Pace: pace, Group: "g"}}, 0); err != nil {
		t.Fatal(err)
	}
}

func states(t *testing.T, st *Storage) map[string]int {
	t.Helper()
	rows, err := st.db.Query(`SELECT state, COUNT(*) FROM notify_outbox GROUP BY state`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		out[s] = n
	}
	return out
}

func TestARulesPaceIsKept(t *testing.T) {
	st := newTestStorage(t)
	want := notify.Pace{WaitSec: 60, EverySec: 600, By: notify.ByAll, Max: 20, First: true, Ends: true,
		Pairs: []notify.TrapPair{{Start: "1.2.3", End: "1.2.4", Object: "1.2.5"}}}
	r, err := st.SaveRoute(notify.Route{Name: "a", Pace: want})
	if err != nil {
		t.Fatal(err)
	}
	read := func() notify.Pace {
		list, err := st.ListRoutes()
		if err != nil || len(list) != 1 {
			t.Fatalf("%v, %v", list, err)
		}
		return list[0].Pace
	}
	if got := read(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("read back as %+v", got)
	}
	r.Pace = notify.Pace{}
	if _, err := st.SaveRoute(r); err != nil {
		t.Fatal(err)
	}
	if got := read(); !got.IsZero() {
		t.Errorf("taken off, it is still %+v", got)
	}
}

// A database from before alerts could be held: its rules and its deliveries are
// still there, and it can hold.
func TestADatabaseFromBeforeThePaceIsUpgraded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitoring.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE notify_routes (id TEXT PRIMARY KEY, name TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1,
			priority INTEGER NOT NULL DEFAULT 0, stop INTEGER NOT NULL DEFAULT 0, match TEXT NOT NULL, sink_ids TEXT NOT NULL);
		CREATE TABLE notify_outbox (id INTEGER PRIMARY KEY AUTOINCREMENT, event_id TEXT NOT NULL, sink_id TEXT NOT NULL,
			event_json TEXT NOT NULL, subject TEXT NOT NULL, body TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0,
			next_try_at TEXT NOT NULL, last_error TEXT, state TEXT NOT NULL DEFAULT 'pending', created_at TEXT NOT NULL,
			UNIQUE(event_id, sink_id));
		INSERT INTO notify_routes VALUES ('r', 'old', 1, 0, 0, '{}', '["s"]');
		INSERT INTO notify_outbox (event_id, sink_id, event_json, subject, body, next_try_at, created_at)
			VALUES ('old', 's', '{}', 'x', 'y', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	st, err := Init(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if list, err := st.ListRoutes(); err != nil || len(list) != 1 || !list[0].Pace.IsZero() {
		t.Errorf("the rules are %+v, %v", list, err)
	}
	held(t, st, "new", notify.Pace{EverySec: 60})
	if got := states(t, st); got["pending"] != 1 || got["held"] != 1 {
		t.Errorf("the queue holds %v", got)
	}
}

// A storm does not write a row for each of its traps: past the ceiling they are
// counted, and the message still says how many there were.
func TestAStormIsCountedPastTheCeiling(t *testing.T) {
	st := newTestStorage(t)
	pace := notify.Pace{EverySec: 600}
	groups := make([]RoutedGroup, 0, maxHeld+500)
	for i := range maxHeld + 500 {
		e := newEvent("x")
		e.ID = fmt.Sprint("e", i)
		groups = append(groups, RoutedGroup{Event: e, SinkIDs: []string{"s"}, RouteID: "r", Pace: pace, Group: "g"})
	}
	if err := st.EnqueueRouted(groups, 0); err != nil {
		t.Fatal(err)
	}
	w, err := st.DueWindow(time.Now().Add(time.Hour))
	if err != nil || w == nil || len(w.Events) != maxHeld || w.Over != 500 {
		t.Fatalf("the group is %+v, %v", w, err)
	}
	if got := states(t, st); got["held"] != maxHeld {
		t.Errorf("the queue holds %v", got)
	}
}

// What arrives while the message is being written belongs to the next one.
func TestWhatArrivesDuringTheSendingWaitsForTheNext(t *testing.T) {
	st := newTestStorage(t)
	pace := notify.Pace{EverySec: 600}
	held(t, st, "a", pace)
	held(t, st, "b", pace)
	later := time.Now().Add(11 * time.Minute)
	w, err := st.DueWindow(later)
	if err != nil || w == nil {
		t.Fatal(w, err)
	}
	held(t, st, "c", pace)
	e := newEvent("message")
	e.ID = "digest-1"
	if err := st.SendWindow(w, &RoutedGroup{Event: e, Subject: "2 alerts"}, later); err != nil {
		t.Fatal(err)
	}
	if got := states(t, st); got["pending"] != 1 || got["grouped"] != 2 || got["held"] != 1 {
		t.Errorf("the queue holds %v", got)
	}
	if w, err := st.DueWindow(later.Add(9 * time.Minute)); err != nil || w != nil {
		t.Errorf("the next message leaves too soon: %+v, %v", w, err)
	}
	if w, err := st.DueWindow(later.Add(11 * time.Minute)); err != nil || w == nil || len(w.Events) != 1 {
		t.Errorf("the next message is %+v, %v", w, err)
	}
}

// Handed over to the service, what was held is the service's to send.
func TestForgottenAlertsAreNotSent(t *testing.T) {
	st := newTestStorage(t)
	held(t, st, "a", notify.Pace{EverySec: 60})
	if err := st.ForgetHeld(DroppedMoved); err != nil {
		t.Fatal(err)
	}
	if w, err := st.DueWindow(time.Now().Add(time.Hour)); err != nil || w != nil {
		t.Errorf("a group is still due: %+v, %v", w, err)
	}
	if got := states(t, st); got["dropped"] != 1 || len(got) != 1 {
		t.Errorf("the queue holds %v", got)
	}
}
