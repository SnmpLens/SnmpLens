package storage

import (
	_ "embed"
	"fmt"
	"time"

	"SnmpLens/pkg/database"
)

var (
	//go:embed schema/1_sqlite.sql
	firstSQLite string
	//go:embed schema/1_postgres.sql
	firstPostgres string
)

// Part is what the monitoring database went through, in order (pkg/database, Migrate).
//
// A change to the tables is a step added at the end, with its text for each database, and
// never a change to one that was released: that one was already applied somewhere.
var Part = database.Part{Name: "monitoring", Steps: []database.Step{
	{Name: "the tables", SQLite: firstSQLite, Postgres: firstPostgres, Do: func(tx *database.Tx) error {
		if tx.Kind() != database.SQLite {
			return nil
		}
		return fillSQLite(tx)
	}},
	{Name: "the incidents", SQL: `
		ALTER TABLE events ADD COLUMN incident BIGINT;
		CREATE INDEX idx_ev_incident ON events(incident) WHERE incident IS NOT NULL;
		CREATE TABLE incidents (
			number     <number>,
			title      TEXT NOT NULL,
			device     TEXT NOT NULL DEFAULT '',
			severity   INTEGER NOT NULL,
			status     TEXT NOT NULL,
			assignee   TEXT NOT NULL DEFAULT '',
			follows    BOOLEAN NOT NULL DEFAULT FALSE,
			opened_at  <time> NOT NULL,
			opened_by  TEXT NOT NULL DEFAULT '',
			first_at   <time>,
			last_at    <time>,
			events     BIGINT NOT NULL DEFAULT 0,
			touched_at <time> NOT NULL,
			ended_at   <time>,
			resolution TEXT NOT NULL DEFAULT '',
			previous   BIGINT
		);
		CREATE INDEX idx_inc_status ON incidents(status, number);
		CREATE INDEX idx_inc_previous ON incidents(previous) WHERE previous IS NOT NULL;
		-- What each came with: the journal forgets, and this does not.
		CREATE TABLE incident_events (
			event_id  TEXT PRIMARY KEY,
			incident  BIGINT NOT NULL REFERENCES incidents(number) ON DELETE CASCADE,
			seq       BIGINT NOT NULL,
			at        <time> NOT NULL,
			subject   TEXT NOT NULL,
			phase     TEXT NOT NULL DEFAULT '',
			by_itself BOOLEAN NOT NULL DEFAULT FALSE,
			added_by  TEXT NOT NULL DEFAULT '',
			event     <json> NOT NULL
		);
		CREATE INDEX idx_ie_incident ON incident_events(incident, seq);
		-- What each is about, which is what the next events are looked for by, and whether
		-- that is over, by the last event that says it.
		CREATE TABLE incident_subjects (
			incident  BIGINT NOT NULL REFERENCES incidents(number) ON DELETE CASCADE,
			subject   TEXT NOT NULL,
			category  TEXT NOT NULL,
			source    TEXT NOT NULL,
			phase     TEXT NOT NULL DEFAULT '',
			phase_seq BIGINT NOT NULL DEFAULT 0,
			phase_at  <time>,
			PRIMARY KEY (incident, subject)
		);
		CREATE INDEX idx_is_subject ON incident_subjects(subject, incident);
		CREATE TABLE incident_entries (
			id       <number>,
			incident BIGINT NOT NULL REFERENCES incidents(number) ON DELETE CASCADE,
			at       <time> NOT NULL,
			by_whom  TEXT NOT NULL DEFAULT '',
			did      TEXT NOT NULL,
			was      TEXT NOT NULL DEFAULT '',
			became   TEXT NOT NULL DEFAULT '',
			said     TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX idx_in_incident ON incident_entries(incident, id);`},
	{Name: "the maintenances", SQL: `
		-- The maintenance an event came during, and whether a rule would have sent it.
		ALTER TABLE events ADD COLUMN maintenance BIGINT;
		ALTER TABLE events ADD COLUMN withheld BOOLEAN NOT NULL DEFAULT FALSE;
		CREATE INDEX idx_ev_maintenance ON events(maintenance, seq) WHERE maintenance IS NOT NULL;
		ALTER TABLE notify_routes ADD COLUMN always INTEGER NOT NULL DEFAULT 0;
		-- Those that are to come, or that come again.
		CREATE TABLE maintenances (
			number    <number>,
			reason    TEXT NOT NULL,
			devices   <json> NOT NULL,
			starts_at <time> NOT NULL,
			ends_at   <time> NOT NULL,
			again     TEXT NOT NULL DEFAULT '',
			days      TEXT NOT NULL DEFAULT '',
			last_day  BOOLEAN NOT NULL DEFAULT FALSE,
			zone      TEXT NOT NULL DEFAULT '',
			off       BOOLEAN NOT NULL DEFAULT FALSE,
			made_by   TEXT NOT NULL DEFAULT '',
			made_at   <time> NOT NULL,
			rev       BIGINT NOT NULL DEFAULT 1,
			-- Its times that begin after this have not begun yet.
			seen_at   <time> NOT NULL
		);
		-- Each time one was, with what it was then: it outlives what it is a time of.
		CREATE TABLE maintenance_runs (
			maintenance BIGINT NOT NULL,
			starts_at   <time> NOT NULL,
			ends_at     <time> NOT NULL,
			planned_at  <time> NOT NULL,
			is_over     BOOLEAN NOT NULL DEFAULT FALSE,
			reason      TEXT NOT NULL,
			devices     <json> NOT NULL,
			made_by     TEXT NOT NULL DEFAULT '',
			moved_by    TEXT NOT NULL DEFAULT '',
			held        BIGINT NOT NULL DEFAULT 0,
			-- What had begun during it and was not over at its end.
			remained    <json> NOT NULL,
			more        BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (maintenance, starts_at)
		);
		CREATE INDEX idx_mr_starts ON maintenance_runs(starts_at, maintenance);`},
	{Name: "what is beside a maintenance", SQL: `
		ALTER TABLE maintenances ADD COLUMN near <json> NOT NULL DEFAULT '[]';
		ALTER TABLE maintenance_runs ADD COLUMN near <json> NOT NULL DEFAULT '[]';`},
	{Name: "when each device answered", SQL: `
		-- What a session found of a device, and from when to when, in milliseconds since 1970
		-- (pkg/availability). It outlives the readings.
		CREATE TABLE reach (
			target     TEXT NOT NULL,
			session_id TEXT NOT NULL,
			starts_at  BIGINT NOT NULL,
			ends_at    BIGINT NOT NULL,
			up         BOOLEAN NOT NULL,
			every      BIGINT NOT NULL,
			ended      TEXT NOT NULL DEFAULT '',
			PRIMARY KEY (target, session_id, starts_at)
		);
		CREATE INDEX idx_reach_ends ON reach(ends_at);
		-- The sessions whose readings from before a moment are still to be gone through.
		CREATE TABLE reach_past (
			session_id TEXT PRIMARY KEY,
			before     BIGINT NOT NULL
		);`, Do: func(tx *database.Tx) error {
		_, err := tx.Exec(`INSERT INTO reach_past (session_id, before) SELECT id, CAST(? AS BIGINT) FROM sessions`, time.Now().UnixMilli())
		return err
	}},
}}

// fillSQLite gives a database from before there were steps the columns its tables lack, and
// then the indexes on them.
func fillSQLite(tx *database.Tx) error {
	lacks := func(table, column string) (bool, error) {
		var n int
		err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n)
		return n == 0, err
	}
	for _, c := range []struct{ table, column string }{
		{"data_points", "snmp_type"},
		{"sessions", "name"}, {"sessions", "conn"}, {"sessions", "preset"}, {"sessions", "calcs"},
		{"query_history", "head"},
		{"notify_routes", "pace"},
		{"notify_outbox", "incident"}, {"notify_outbox", "grp"}, {"notify_outbox", "pace"}, {"notify_outbox", "output"},
		{"events", "acked_by"}, {"events", "acked_at"}, {"events", "taken_by"}, {"events", "taken_at"},
	} {
		if missing, err := lacks(c.table, c.column); err != nil {
			return fmt.Errorf("look at %s: %w", c.table, err)
		} else if !missing {
			continue
		}
		if _, err := tx.Exec(`ALTER TABLE ` + c.table + ` ADD COLUMN ` + c.column + ` TEXT`); err != nil {
			return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
		}
	}
	missing, err := lacks("data_points", "oid")
	if err == nil && missing {
		// SQLite adds no column of that name to a table that is there, oid being another
		// name of a row's number: the readings go into one made with it. Up to 1.16 they
		// stayed where they were, and none was written any more.
		const columns = `id, session_id, target, timestamp, value, delta, rate, response_time_ms, error, snmp_type`
		_, err = tx.Exec(`ALTER TABLE data_points RENAME TO data_points_before; DROP INDEX idx_dp_session_ts;` + firstSQLite + `
			INSERT INTO data_points (` + columns + `) SELECT ` + columns + ` FROM data_points_before;
			DROP TABLE data_points_before;`)
	}
	if err != nil {
		return fmt.Errorf("say what each reading is of: %w", err)
	}
	_, err = tx.Exec(`
		CREATE INDEX IF NOT EXISTS idx_ob_incident ON notify_outbox(incident, sink_id, id) WHERE incident IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_ob_waiting ON notify_outbox(next_try_at) WHERE state = 'waiting';
		CREATE INDEX IF NOT EXISTS idx_ob_held ON notify_outbox(grp, id) WHERE state = 'held';
		CREATE INDEX IF NOT EXISTS idx_ob_grouped ON notify_outbox(id) WHERE state = 'grouped';
		CREATE INDEX IF NOT EXISTS idx_ob_dropped ON notify_outbox(id) WHERE state = 'dropped';`)
	return err
}
