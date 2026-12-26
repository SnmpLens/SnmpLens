package storage

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/database/dbtest"
)

// weeksKept are the tables of the readings, by the Monday each begins.
func weeksKept(t *testing.T, st *Storage) []string {
	t.Helper()
	rows, err := st.db.Query(`SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = to_regclass('points') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, strings.TrimPrefix(name, weekPrefix))
	}
	return out
}

func readingAt(session, target, oid string, at time.Time, v float64) DataPoint {
	return DataPoint{SessionID: session, Target: target, OID: oid, SnmpType: "Gauge32",
		Timestamp: at.UTC().Format(time.RFC3339Nano), Value: &v, ResponseTimeMs: 3}
}

func TestAWeekBeginsOnMonday(t *testing.T) {
	for at, want := range map[string]string{
		"2026-12-21T00:00:00Z":      "20261221",
		"2026-12-27T23:59:59Z":      "20261221",
		"2026-12-28T00:00:00Z":      "20261228",
		"2027-01-01T12:00:00+14:00": "20261228",
		"2026-12-28T00:30:00+02:00": "20261221",
	} {
		when, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		if got := weekOf(when).Format(weekDay); got != want {
			t.Errorf("%s is in the week of %s, not %s", at, got, want)
		}
	}
}

// The readings of a week are in a table made for it, this week's and the next one's before
// anything needs them, and go with it once they are past what is kept.
func TestReadingsGoWithTheirWeek(t *testing.T) {
	st := opened(t, dbtest.Postgres(t))
	now := time.Now().UTC()
	if kept := weeksKept(t, st); !slices.Contains(kept, weekOf(now).Format(weekDay)) || !slices.Contains(kept, weekOf(now.Add(weekAhead)).Format(weekDay)) {
		t.Errorf("opened, it has the weeks %v", kept)
	}
	id := aSession(t, st)
	var points []DataPoint
	for day := range 40 {
		points = append(points, readingAt(id, "10.0.0.1", "1.1", now.AddDate(0, 0, -day), float64(day)))
	}
	if err := st.writePoints(points); err != nil {
		t.Fatal(err)
	}
	before := weeksKept(t, st)
	if len(before) < 6 {
		t.Errorf("forty days are in the weeks %v", before)
	}
	if got, err := st.QueryDataPoints(id, "", "", 0); err != nil || len(got) != 40 || *got[0].Value != 39 {
		t.Fatalf("%d readings, %v", len(got), err)
	}

	n, _, err := st.Cleanup(10*24*time.Hour + time.Hour)
	if err != nil || n != 29 {
		t.Errorf("%d readings gone and not 29, %v", n, err)
	}
	got, err := st.QueryDataPoints(id, "", "", 0)
	if err != nil || len(got) != 11 || *got[0].Value != 10 {
		t.Errorf("%d readings left, %v", len(got), err)
	}
	if after := weeksKept(t, st); len(after) >= len(before)-2 {
		t.Errorf("the weeks past what is kept are still there: %v", after)
	}
	// One that comes late still has a place.
	if err := st.writePoints(points[30:31]); err != nil {
		t.Error(err)
	}
}

// What a reading is of is written once. Another type of the same object is another series:
// a counter that became a gauge is not one curve.
func TestASeriesIsMadeOnce(t *testing.T) {
	at := dbtest.Postgres(t)
	st := opened(t, at)
	id, now := aSession(t, st), time.Now()
	count := func() int { return countIn(t, st, `SELECT COUNT(*) FROM series`) }
	write := func(st *Storage, points ...DataPoint) {
		t.Helper()
		if err := st.writePoints(points); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		write(st, readingAt(id, "a", "1.1", now, float64(i)), readingAt(id, "a", "1.2", now, 1), readingAt(id, "b", "1.1", now, 1))
	}
	if n := count(); n != 3 {
		t.Errorf("%d series for three", n)
	}
	other := readingAt(id, "a", "1.1", now, 9)
	other.SnmpType = "Counter32"
	write(st, other)
	bare := DataPoint{SessionID: id, Target: "a", Timestamp: now.UTC().Format(time.RFC3339)}
	write(st, bare)
	if n := count(); n != 5 {
		t.Errorf("%d series for five", n)
	}
	got, err := st.QueryDataPoints(id, "", "", 0)
	if err != nil || len(got) != 11 {
		t.Fatalf("%d readings, %v", len(got), err)
	}
	if i := slices.IndexFunc(got, func(p DataPoint) bool { return p.OID == "" }); i < 0 || got[i].SnmpType != "" || got[i].Value != nil {
		t.Errorf("one that says little came back as %+v", got)
	}

	// Another program on the same database knows none of them, and finds them.
	write(opened(t, at), readingAt(id, "a", "1.1", now, 3))
	if n := count(); n != 5 {
		t.Errorf("found again, there are %d", n)
	}
}

// The readings of a session are no longer seen once it is deleted, are taken out behind it,
// and those that arrive after it cost the others nothing.
func TestADeletedSessionsReadingsAreTakenOut(t *testing.T) {
	st := opened(t, dbtest.Postgres(t))
	gone, stays, now := aSession(t, st), aSession(t, st), time.Now()
	both := []DataPoint{readingAt(gone, "a", "1.1", now, 1), readingAt(stays, "a", "1.1", now, 2)}
	if err := st.writePoints(both); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteSession(gone); err != nil {
		t.Fatal(err)
	}
	if n := countIn(t, st, `SELECT COUNT(*) FROM data_points WHERE session_id IS NOT NULL`); n != 1 {
		t.Errorf("%d readings are seen", n)
	}
	st.QueueDataPoints(both)
	st.flushBatch()
	if got, err := st.QueryDataPoints(stays, "", "", 0); err != nil || len(got) != 2 {
		t.Errorf("the other session has %d readings, %v", len(got), err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for countIn(t, st, `SELECT COUNT(*) FROM points`) != 2 || countIn(t, st, `SELECT COUNT(*) FROM series`) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("its readings are still there")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The newest readings are asked of a session however many it has: they are looked for at the
// end of each of its series, not among all of them.
func TestTheNewestReadingsAreThoseOfEverySeries(t *testing.T) {
	st := newTestStorage(t)
	id, now := aSession(t, st), time.Now().Truncate(time.Second)
	var points []DataPoint
	for i := range 30 {
		for _, oid := range []string{"1.1", "1.2", "1.3"} {
			if oid == "1.3" && i >= 10 {
				continue // it stopped being read
			}
			points = append(points, readingAt(id, "a", oid, now.Add(time.Duration(i)*time.Second), float64(i)))
		}
	}
	if err := st.writePoints(points); err != nil {
		t.Fatal(err)
	}
	got, err := st.QueryDataPoints(id, "", "", 8)
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, p := range got {
		said = append(said, fmt.Sprintf("%s=%v", p.OID, *p.Value))
	}
	slices.Sort(said)
	if want := []string{"1.1=26", "1.1=27", "1.1=28", "1.1=29", "1.2=26", "1.2=27", "1.2=28", "1.2=29"}; !slices.Equal(said, want) {
		t.Errorf("the newest eight are %v", said)
	}
	if got[0].Timestamp > got[7].Timestamp {
		t.Error("they are not the oldest first")
	}
	late := now.Add(5 * time.Second).UTC().Format(time.RFC3339)
	if got, err = st.QueryDataPoints(id, "", late, 3); err != nil || len(got) != 3 || *got[2].Value != 5 {
		t.Errorf("the newest three before a time: %+v, %v", got, err)
	}
}
