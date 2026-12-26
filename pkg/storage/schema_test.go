package storage

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
)

// shape is the tables of a database, each with its columns, and its indexes.
func shape(t *testing.T, db *database.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(db.Pick(
		`SELECT m.type || ' ' || m.name, COALESCE((SELECT group_concat(name, ' ') FROM (SELECT name FROM pragma_table_info(m.name) ORDER BY name)), '')
		 FROM sqlite_master m WHERE m.name NOT LIKE 'sqlite_%'`,
		`SELECT 'table ' || table_name, string_agg(column_name, ' ' ORDER BY column_name) FROM information_schema.columns
		 WHERE table_schema = current_schema() GROUP BY table_name`))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, columns string
		if err := rows.Scan(&name, &columns); err != nil {
			t.Fatal(err)
		}
		out[name] = columns
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// Whoever updates from any version published so far finds what they had, in the tables a new
// database has. testdata/released holds the tables of each version that changed them, as the
// version made them; those of a later one have steps, and need no copy here.
func TestADatabaseOfAnyReleasedVersionIsBroughtUpToDate(t *testing.T) {
	fresh := shape(t, inAFile(t).db)
	released, err := filepath.Glob("testdata/released/*.sql")
	if err != nil || len(released) == 0 {
		t.Fatalf("no released database: %v", err)
	}
	for _, file := range released {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".sql"), func(t *testing.T) {
			tables, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "monitoring.db")
			old, err := database.Open(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			has := func(table string) bool { return strings.Contains(string(tables), "CREATE TABLE "+table+" ") }
			rows := `INSERT INTO sessions (id, oid, targets, interval_ms, snmp_version, started_at, thresholds, active)
					VALUES ('s', '1.1,1.2', '["10.0.0.1"]', 5000, 'v2c', '2025-01-01T00:00:00Z', '{"max":90,"alertEnabled":true}', 1);
				INSERT INTO data_points (session_id, target, timestamp, value) VALUES ('s', '10.0.0.1', '2025-01-01T00:00:05Z', 42);`
			if has("query_history") {
				rows += `INSERT INTO query_history (id, timestamp, operation, success, data)
					VALUES ('q', '2025-01-01T00:00:00Z', 'WALK', 1, '{"id":"q","operation":"WALK"}');`
			}
			if has("events") {
				rows += `INSERT INTO events (id, ts, category, kind, severity, title_key, summary, payload_size)
						VALUES ('e', '2025-01-01T00:00:00Z', 'trap', 'trap.received', 3, 'k', 'before', 4);
					INSERT INTO event_payloads VALUES ('e', 'body');
					INSERT INTO notify_sinks (id, name, kind, config) VALUES ('d', 'mail', 'email', '{"email":{"host":"h"}}');
					INSERT INTO notify_routes (id, name, sink_ids) VALUES ('r', 'all', '["d"]');
					INSERT INTO notify_outbox (event_id, sink_id, event_json, subject, next_try_at, created_at)
						VALUES ('e', 'd', '{}', 'before', '2025-01-01T00:00:00Z', '2025-01-01T00:00:00Z');`
			}
			if _, err := old.Exec(string(tables) + rows); err != nil {
				t.Fatal(err)
			}
			old.Close()

			st := opened(t, path)
			if got := shape(t, st.db); !maps.Equal(got, fresh) {
				t.Errorf("its tables are\n%v\nand not\n%v", got, fresh)
			}
			sessions, err := st.ListSessions()
			if err != nil || len(sessions) != 1 || !sessions[0].Active || sessions[0].Preset != nil ||
				sessions[0].Thresholds["1.1"] == nil || *sessions[0].Thresholds["1.1"].Max != 90 {
				t.Errorf("its session is %+v, %v", sessions, err)
			}
			if got, err := st.QueryDataPoints("s", "", "", 0); err != nil || len(got) != 1 || *got[0].Value != 42 {
				t.Errorf("its readings are %+v, %v", got, err)
			}
			if has("query_history") {
				if got, err := st.RecentHistory(-1); err != nil || len(got) != 1 || got[0]["operation"] != "WALK" {
					t.Errorf("its history is %v, %v", got, err)
				}
			}
			if has("events") {
				page, err := st.QueryEvents(events.Filter{})
				if err != nil || page.Total != 1 || page.Items[0].Summary != "before" {
					t.Errorf("its journal is %+v, %v", page, err)
				}
				if routes, err := st.ListRoutes(); err != nil || len(routes) != 1 || !routes[0].Pace.IsZero() || !slices.Equal(routes[0].SinkIDs, []string{"d"}) {
					t.Errorf("its rules are %+v, %v", routes, err)
				}
				if due, err := st.DueDeliveries("d", 0); err != nil || len(due) != 1 || due[0].Subject != "before" {
					t.Errorf("what it owed is %+v, %v", due, err)
				}
			}

			// And it takes everything a new one does.
			id, err := st.AddSession(calcSession())
			if err != nil {
				t.Error(err)
			}
			if err := st.writePoints([]DataPoint{{SessionID: id, Target: "10.0.0.1", Timestamp: "2026-12-26T00:00:00Z", Value: f64(1), OID: "1.1"}}); err != nil {
				t.Error(err)
			}
			if got, err := st.QueryDataPoints(id, "", "", 0); err != nil || len(got) != 1 || got[0].OID != "1.1" {
				t.Errorf("a new reading is %+v, %v", got, err)
			}
			e, err := st.InsertEvent(newEvent("after"), "")
			if err != nil {
				t.Error(err)
			}
			if n, err := st.TakeEvents(events.Filter{IDs: []string{e.ID}}, "alice"); err != nil || n != 1 {
				t.Errorf("%d taken, %v", n, err)
			}
			held(t, st, "new", notify.Pace{EverySec: 60})
			if got := states(t, st); got["held"] != 1 {
				t.Errorf("the queue holds %v", got)
			}
		})
	}
}

// What is asked of one database is asked of the other in the same words, so they have the
// same tables, but for two.
func TestBothDatabasesHaveTheSameTables(t *testing.T) {
	server := opened(t, dbtest.Postgres(t))
	file, there := shape(t, inAFile(t).db), shape(t, server.db)
	for name, columns := range file {
		if !strings.HasPrefix(name, "table ") {
			continue
		}
		got := there[name]
		switch name {
		case "table data_points": // a view of the weeks there, whose rows have no number
			columns = strings.Replace(columns, " id ", " ", 1)
		case "table query_history": // SQLite numbers them by itself
			got = strings.Replace(got, " seq", "", 1)
		}
		if got != columns {
			t.Errorf("%s has %q in PostgreSQL, %q in SQLite", name, got, columns)
		}
	}
}
