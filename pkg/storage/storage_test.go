package storage

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/database/dbtest"
)

// newTestStorage is a storage of the test's own, in a file or in PostgreSQL (dbtest).
func newTestStorage(t *testing.T) *Storage { return opened(t, dbtest.Address(t)) }

func opened(t *testing.T, address string) *Storage {
	t.Helper()
	st, err := Init(address)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// inAFile is one in a file whatever the others are in.
func inAFile(t *testing.T) *Storage { return opened(t, filepath.Join(t.TempDir(), "monitoring.db")) }

func f64(v float64) *float64 { return &v }

// The visible consequence of the pragma fix: deleting a session must take its
// data points with it instead of leaving orphans behind.
func TestDeleteSessionCascadesDataPoints(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)

	id, err := st.CreateSession("", "1.3.6.1.2.1.1.3.0", []string{"10.0.0.1"}, 5000, "v2c", now, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	st.QueueDataPoints([]DataPoint{
		{SessionID: id, Target: "10.0.0.1", Timestamp: now, Value: f64(1), SnmpType: "Counter32", OID: "1.3.6.1.2.1.1.3.0"},
		{SessionID: id, Target: "10.0.0.1", Timestamp: now, Value: f64(2), SnmpType: "Counter32", OID: "1.3.6.1.2.1.1.3.0"},
	})
	st.flushBatch()

	if points, err := st.QueryDataPoints(id, "", "", 0); err != nil {
		t.Fatalf("QueryDataPoints: %v", err)
	} else if len(points) != 2 {
		t.Fatalf("before delete: got %d points, want 2", len(points))
	}

	if err := st.DeleteSession(id); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}

	points, err := st.QueryDataPoints(id, "", "", 0)
	if err != nil {
		t.Fatalf("QueryDataPoints after delete: %v", err)
	}
	if len(points) != 0 {
		t.Errorf("cascade did not fire: %d orphaned data points remain", len(points))
	}
}

// Thresholds are keyed by OID. Sessions written before that change stored a
// single object; they must still load, attached to the session's first OID.
func TestLegacyThresholdsMigrateToFirstOID(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)

	id, err := st.CreateSession("legacy", "1.3.6.1.2.1.1.3.0,1.3.6.1.2.1.2.2.1.10.1",
		[]string{"10.0.0.1"}, 5000, "v2c", now, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := st.db.Exec(`UPDATE sessions SET thresholds = ? WHERE id = ?`,
		`{"min":5,"max":42,"alertEnabled":true}`, id); err != nil {
		t.Fatalf("seed legacy thresholds: %v", err)
	}

	sessions, err := st.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	var got *Session
	for i := range sessions {
		if sessions[i].ID == id {
			got = &sessions[i]
		}
	}
	if got == nil {
		t.Fatal("session not returned")
	}
	th, ok := got.Thresholds["1.3.6.1.2.1.1.3.0"]
	if !ok {
		t.Fatalf("legacy band not attached to the first OID, got keys %v", got.Thresholds)
	}
	if th.Min == nil || *th.Min != 5 || th.Max == nil || *th.Max != 42 {
		t.Errorf("legacy bounds lost: %+v", th)
	}
}

// Buckets are what make a long time range renderable; they must group by OID as
// well as by time, or two metrics would be averaged together.
func TestQueryBucketsAggregatesPerOIDAndWindow(t *testing.T) {
	st := newTestStorage(t)
	base := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

	id, err := st.CreateSession("", "a,b", []string{"10.0.0.1"}, 5000, "v2c",
		base.Format(time.RFC3339), nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	var points []DataPoint
	for i := 0; i < 20; i++ { // 10 minutes at 30s
		ts := base.Add(time.Duration(i) * 30 * time.Second).Format(time.RFC3339)
		points = append(points,
			DataPoint{SessionID: id, Target: "10.0.0.1", Timestamp: ts, Value: f64(float64(100 + i)), OID: "a"},
			DataPoint{SessionID: id, Target: "10.0.0.1", Timestamp: ts, Value: f64(float64(i)), OID: "b"},
		)
	}
	st.QueueDataPoints(points)
	st.flushBatch()

	buckets, err := st.QueryBuckets(id, "", "", 300) // 5-minute windows
	if err != nil {
		t.Fatalf("QueryBuckets: %v", err)
	}
	if len(buckets) != 4 { // 2 windows x 2 OIDs
		t.Fatalf("got %d buckets, want 4", len(buckets))
	}
	for _, b := range buckets {
		if b.Count != 10 {
			t.Errorf("bucket %s/%s: count = %d, want 10", b.OID, b.Timestamp, b.Count)
		}
		if b.AvgValue == nil || b.MinValue == nil || b.MaxValue == nil {
			t.Fatalf("bucket %s/%s: missing aggregates", b.OID, b.Timestamp)
		}
	}
	// First window of OID "a" holds 100..109.
	for _, b := range buckets {
		if b.OID == "a" && b.Timestamp == "2026-09-01T10:00:00Z" {
			if *b.AvgValue != 104.5 || *b.MinValue != 100 || *b.MaxValue != 109 {
				t.Errorf("avg/min/max = %v/%v/%v, want 104.5/100/109", *b.AvgValue, *b.MinValue, *b.MaxValue)
			}
		}
	}
}

// Query history rows carry the whole entry as JSON; the extracted columns are
// only there for ordering and filtering.
func TestHistoryRoundTripAndDelete(t *testing.T) {
	st := newTestStorage(t)

	entry := map[string]interface{}{
		"id":        "abc-1",
		"timestamp": "2026-09-01T10:00:00Z",
		"operation": "WALK",
		"success":   true,
		"oid":       "1.3.6.1.2.1.2.2",
		"targets":   []string{"10.0.0.1"},
	}
	if err := st.SaveHistory(entry); err != nil {
		t.Fatalf("SaveHistory: %v", err)
	}

	entries, err := st.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	if entries[0]["operation"] != "WALK" || entries[0]["oid"] != "1.3.6.1.2.1.2.2" {
		t.Errorf("entry did not round-trip: %+v", entries[0])
	}

	if err := st.DeleteHistoryEntry("abc-1"); err != nil {
		t.Fatalf("DeleteHistoryEntry: %v", err)
	}
	if n, err := st.CountHistory(); err != nil {
		t.Fatalf("CountHistory: %v", err)
	} else if n != 0 {
		t.Errorf("history count = %d, want 0", n)
	}
}

// The recent history is the newest entries alone, newest first, and all of
// them when there are fewer.
func TestTheRecentHistoryIsTheNewestEntries(t *testing.T) {
	st := newTestStorage(t)
	for i := range 7 {
		if err := st.SaveHistory(map[string]interface{}{"id": fmt.Sprintf("e-%d", i), "operation": "GET"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.RecentHistory(5)
	if err != nil || len(got) != 5 || got[0]["id"] != "e-6" || got[4]["id"] != "e-2" {
		t.Fatalf("recent %v, %v", got, err)
	}
	if all, _ := st.LoadHistory(); len(all) != 7 {
		t.Errorf("all of it: %d entries", len(all))
	}
	if got, _ := st.RecentHistory(50); len(got) != 7 {
		t.Errorf("fewer than asked: %d entries", len(got))
	}
	if got, _ := st.RecentHistory(-1); len(got) != 7 {
		t.Errorf("all of them listed: %d entries", len(got))
	}
}

// A walk is listed without what it found, and read whole when it is asked for.
func TestALongEntryIsListedWithoutItsResults(t *testing.T) {
	st := newTestStorage(t)
	results := []any{map[string]any{"target": "10.0.0.1", "result": map[string]any{"value": strings.Repeat("x", 2*historyWhole)}}}
	for _, e := range []map[string]any{
		{"id": "walk", "operation": "WALK", "totalResults": 812, "results": results, "success": true},
		{"id": "get", "operation": "GET", "results": results}, // it says how many by its results alone
		{"id": "small", "operation": "WALK", "totalResults": 1, "results": []any{map[string]any{"target": "10.0.0.2"}}},
	} {
		if err := st.SaveHistory(e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.RecentHistory(-1)
	if err != nil || len(got) != 3 {
		t.Fatalf("%d entries, %v", len(got), err)
	}
	small, get, walk := got[0], got[1], got[2]
	if walk["results"] != nil || walk[HistoryCut] != true || walk["totalResults"] != 812.0 || walk["success"] != true {
		t.Errorf("a long walk is listed as %v", walk)
	}
	if get["results"] == nil || small["results"] == nil || get[HistoryCut] != nil || small[HistoryCut] != nil {
		t.Errorf("listed without their results: %v, %v", get, small)
	}
	whole, err := st.HistoryEntry("walk")
	if err != nil || !reflect.DeepEqual(whole["results"], any(results)) || whole[HistoryCut] != nil {
		t.Errorf("read whole: %v, %v", whole[HistoryCut], err)
	}
	if e, err := st.HistoryEntry("none"); e != nil || err != nil {
		t.Errorf("one there is not: %v, %v", e, err)
	}
}

// The oldest entries go once there are too many, or once they weigh too much together: what
// a team walks may not fill the disk. The last one asked stays, whatever it weighs.
func TestTheHistoryIsBounded(t *testing.T) {
	st := newTestStorage(t)
	save := func(id string, size int) {
		t.Helper()
		if err := st.SaveHistory(map[string]any{"id": id, "results": strings.Repeat("x", size)}); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(want ...string) {
		t.Helper()
		var got []string
		all, err := st.LoadHistory()
		for _, e := range all {
			got = append(got, e["id"].(string))
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%v are kept, not %v (%v)", got, want, err)
		}
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		save(id, 1000)
	}
	st.trimHistory(10, 1<<20)
	kept("d", "c", "b", "a")
	st.trimHistory(3, 1<<20)
	kept("d", "c", "b")
	st.trimHistory(3, 2500)
	kept("d", "c")
	save("large", 5000)
	st.trimHistory(3, 2500)
	kept("large")
}

// The poll clock runs in Go, so the connection must survive a restart. What
// must NOT survive here is any credential: those belong to pkg/secrets, and a
// copied monitoring.db must not be enough to reach the devices.
func TestSessionConnRoundTripsWithoutCredentials(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)

	conn := &SessionConn{
		Port: 1161, TimeoutSec: 3, Retries: 2,
		V3User: "snmplens", V3AuthProto: "SHA", V3PrivProto: "AES", V3SecLevel: "authPriv",
	}
	id, err := st.CreateSession("wan", "1.3.6.1.2.1.1.3.0", []string{"10.0.0.1"}, 5000, "v3", now, nil, conn, nil)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	sessions, err := st.ListSessions()
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].Conn == nil {
		t.Fatalf("connection profile did not round-trip: %+v", sessions)
	}
	got := *sessions[0].Conn
	if got != *conn {
		t.Errorf("got %+v, want %+v", got, *conn)
	}

	var raw sql.NullString
	if err := st.db.QueryRow(`SELECT conn FROM sessions WHERE id = ?`, id).Scan(&raw); err != nil {
		t.Fatalf("read back the stored profile: %v", err)
	}
	for _, forbidden := range []string{"community", "authPass", "privPass", "password"} {
		if strings.Contains(strings.ToLower(raw.String), forbidden) {
			t.Errorf("the connection profile carries %q into the database: %s", forbidden, raw.String)
		}
	}
}

// A session created before the profile existed must not be resumed headlessly
// rather than resumed with no credentials at all.
func TestSessionWithoutConnIsDistinguishable(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.CreateSession("", "1.1", []string{"10.0.0.1"}, 5000, "v2c", now, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	sessions, _ := st.ListSessions()
	if len(sessions) != 1 || sessions[0].Conn != nil {
		t.Errorf("a session with no profile must report Conn == nil, got %+v", sessions[0].Conn)
	}
}

func TestUpdateSessionConn(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)
	id, _ := st.CreateSession("", "1.1", []string{"10.0.0.1"}, 5000, "v2c", now, nil, nil, nil)

	if err := st.UpdateSessionConn(id, "", &SessionConn{Port: 1161, TimeoutSec: 9}); err != nil {
		t.Fatalf("UpdateSessionConn: %v", err)
	}
	sessions, _ := st.ListSessions()
	if sessions[0].Conn == nil || sessions[0].Conn.Port != 1161 || sessions[0].Conn.TimeoutSec != 9 {
		t.Errorf("profile not updated: %+v", sessions[0].Conn)
	}
}

// One data point whose session no longer exists must not stop every other
// session being recorded.
//
// data_points.session_id REFERENCES sessions(id), the pragma is on, and a batch
// is written as ONE transaction — all three deliberate. Together they had a
// hole: the orphan makes the transaction fail, the put-back returns the WHOLE
// batch to the buffer, and the next flush fails on the same row. Nothing is
// persisted again, for any session, until the process restarts, while the
// charts keep drawing from memory and look healthy. Seen in the wild as
// "234 data points could not be written (FOREIGN KEY constraint failed (787))".
//
// The put-back itself is right and stays: a SQLITE_BUSY is ordinary here and
// losing a batch to one is what it was written for. What this pins is the
// difference between the two — decided on the result CODE, never on the text.
func TestAnOrphanedPointDoesNotPoisonTheBatch(t *testing.T) {
	st := newTestStorage(t)
	now := time.Now().UTC().Format(time.RFC3339)

	id, err := st.CreateSession("", "1.3.6.1.2.1.1.3.0", []string{"10.0.0.1"}, 5000, "v2c", now, nil, nil, nil)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// The orphan sits in the MIDDLE: a batch that fails on its first or last row
	// would pass a fix that simply gave up at the first refusal.
	st.QueueDataPoints([]DataPoint{
		{SessionID: id, Target: "10.0.0.1", Timestamp: now, Value: f64(1), OID: "1.3.6.1.2.1.1.3.0"},
		{SessionID: "a-session-that-was-deleted", Target: "10.0.0.9", Timestamp: now, Value: f64(99), OID: "1.3.6.1.2.1.1.3.0"},
		{SessionID: id, Target: "10.0.0.1", Timestamp: now, Value: f64(2), OID: "1.3.6.1.2.1.1.3.0"},
	})
	st.flushBatch()

	points, err := st.QueryDataPoints(id, "", "", 0)
	if err != nil {
		t.Fatalf("QueryDataPoints: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("the good points were lost with the orphan: got %d, want 2", len(points))
	}

	// And the buffer is drained, or the next flush fails on the same row again.
	st.mu.Lock()
	buffered := len(st.batch)
	st.mu.Unlock()
	if buffered != 0 {
		t.Errorf("%d points kept for a retry that can never succeed", buffered)
	}

	// A second round must still record, which is the failure this is about:
	// after the poisoning, nothing was ever written again.
	st.QueueDataPoints([]DataPoint{
		{SessionID: id, Target: "10.0.0.1", Timestamp: now, Value: f64(3), OID: "1.3.6.1.2.1.1.3.0"},
	})
	st.flushBatch()
	if points, err := st.QueryDataPoints(id, "", "", 0); err != nil {
		t.Fatalf("QueryDataPoints: %v", err)
	} else if len(points) != 3 {
		t.Errorf("recording stopped after the orphan: got %d points, want 3", len(points))
	}
}
