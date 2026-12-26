package storage

import (
	_ "embed"
	"fmt"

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
