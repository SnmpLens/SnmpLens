package database

import (
	"fmt"
	"strings"
	"time"

	"SnmpLens/pkg/logs"
)

// Step is one change of the tables of a part of the program. A part's steps are numbered
// from 1, in the order they are listed. One that was released never changes, nor does its
// place: whatever comes to be wanted is another one after it.
type Step struct {
	// Name says what it does, in the database's own list and in the log.
	Name string
	// SQL is the change where one text does for both databases, but for the types they
	// name otherwise (typed), SQLite and Postgres where it does not. Each may hold several
	// statements.
	SQL, SQLite, Postgres string
	// Do is what SQL alone does not say, and comes after it.
	Do func(*Tx) error
	// Breaks says that a program which does not know this step can no longer use the
	// tables: something it reads is gone. A step that only adds breaks nothing, and
	// whoever goes back to the version before finds everything.
	Breaks bool
}

// Part is the tables one package keeps, under the name they are known by, with every step
// they went through.
type Part struct {
	Name  string
	Steps []Step
}

// Migrate brings the tables of a part up to date (DB.Migrate).
func (p Part) Migrate(d *DB) error { return d.Migrate(p.Name, p.Steps) }

// Migrate brings the tables of a part up to date: the steps this database has not had are
// applied in order, each whole or not at all, whatever the number of versions that were
// skipped. schema_migrations keeps what was applied, when, and by which version. Two
// programs that start at once do it once between them.
//
// Parts are apart because databases are: an application's own has no accounts, and a
// server's has.
func (d *DB) Migrate(part string, steps []Step) error {
	if err := d.In(func(tx *Tx) error {
		if err := tx.Alone("migrate"); err != nil {
			return err
		}
		_, err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
			part       TEXT NOT NULL,
			version    INTEGER NOT NULL,
			name       TEXT NOT NULL,
			applied_at ` + tx.Pick("TEXT", "TIMESTAMPTZ") + ` NOT NULL,
			app        TEXT NOT NULL,
			breaks     INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (part, version)
		)`)
		return err
	}); err != nil {
		return fmt.Errorf("the database %s cannot be brought up to date: %w", d.at, err)
	}
	for {
		done, err := d.version(part, len(steps))
		if err != nil || done >= len(steps) {
			return err
		}
		if d.Before != nil {
			if err := d.Before(); err != nil {
				return fmt.Errorf("the database %s is left as it is: %w", d.at, err)
			}
		}
		step := steps[done]
		if err := d.In(func(tx *Tx) error { return tx.apply(part, done+1, step, d.App) }); err != nil {
			return fmt.Errorf("the database %s cannot be brought up to date (%s, step %d, %s): %w", d.at, part, done+1, step.Name, err)
		}
	}
}

// Applied is a step a database had.
type Applied struct {
	Part    string
	Version int
	Name    string
	At      time.Time
	// App is the version of the program that applied it.
	App string
	// Breaks says that a program which does not know it cannot use the tables (Step).
	Breaks bool
}

// Applied are the steps a database had, part by part.
func (d *DB) Applied() ([]Applied, error) {
	var any bool
	if err := d.QueryRow(d.Pick(`SELECT COUNT(*) > 0 FROM sqlite_master WHERE name = 'schema_migrations'`,
		`SELECT to_regclass('schema_migrations') IS NOT NULL`)).Scan(&any); err != nil || !any {
		return nil, err
	}
	rows, err := d.Query(`SELECT part, version, name, applied_at, app, breaks > 0 FROM schema_migrations ORDER BY part, version`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Applied
	for rows.Next() {
		var a Applied
		if err := rows.Scan(&a.Part, &a.Version, &a.Name, Time(&a.At), &a.App, &a.Breaks); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AppliedAs has the list of what a database had say when, and by which version, as that of
// the one it is a copy of does.
func (d *DB) AppliedAs(steps []Applied) error {
	return d.In(func(tx *Tx) error {
		for _, a := range steps {
			if _, err := tx.Exec(`UPDATE schema_migrations SET applied_at = ?, app = ? WHERE part = ? AND version = ?`,
				a.At.UTC().Format(time.RFC3339), a.App, a.Part, a.Version); err != nil {
				return err
			}
		}
		return nil
	})
}

// version is how many of a part's steps a database had, refused when one of them is past
// what this program, which knows of known, can work with.
func (d *DB) version(part string, known int) (int, error) {
	var done, least int
	if err := d.QueryRow(`SELECT COALESCE(MAX(version), 0), COALESCE(MAX(version * breaks), 0) FROM schema_migrations WHERE part = ?`, part).
		Scan(&done, &least); err != nil {
		return 0, err
	}
	if least <= known {
		return done, nil
	}
	var app string
	_ = d.QueryRow(`SELECT app FROM schema_migrations WHERE part = ? AND version = ?`, part, least).Scan(&app)
	return 0, &NewerError{Database: d.at, App: app, Own: d.App}
}

// NewerError is a database that a later version changed in a way this one cannot work with.
type NewerError struct {
	Database string
	// App is the version that did, "" when it did not say, and Own is this one.
	App, Own string
}

func (e *NewerError) Error() string {
	by, own := "a later version of SnmpLens", "this one"
	if e.App != "" {
		by = "SnmpLens " + e.App
	}
	if e.Own != "" {
		own = "this one, " + e.Own + ","
	}
	return fmt.Sprintf("the database %s was brought up to date by %s, and %s can no longer use it", e.Database, by, own)
}

// apply makes one step, unless another program did meanwhile.
func (t *Tx) apply(part string, version int, s Step, app string) error {
	if err := t.Alone("migrate"); err != nil {
		return err
	}
	var there int
	if err := t.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE part = ? AND version = ?`, part, version).Scan(&there); err != nil || there > 0 {
		return err
	}
	at := time.Now()
	for _, change := range []string{t.d.kind.typed(s.SQL), t.Pick(s.SQLite, s.Postgres)} {
		if change == "" {
			continue
		}
		if _, err := t.Exec(change); err != nil {
			return err
		}
	}
	if s.Do != nil {
		if err := s.Do(t); err != nil {
			return err
		}
	}
	breaks := 0
	if s.Breaks {
		breaks = 1
	}
	if _, err := t.Exec(`INSERT INTO schema_migrations (part, version, name, applied_at, app, breaks) VALUES (?, ?, ?, ?, ?, ?)`,
		part, version, s.Name, at.UTC().Format(time.RFC3339), app, breaks); err != nil {
		return err
	}
	logs.Infof("database: %s, step %d: %s (%v)", part, version, s.Name, time.Since(at).Round(time.Millisecond))
	return nil
}

// The types a step names for both: a time (Stamp), a document (JSON), octets, and the number
// of a row, which is its key and comes by itself.
var (
	typesOfSQLite   = strings.NewReplacer("<time>", "TEXT", "<json>", "TEXT", "<bytes>", "BLOB", "<number>", "INTEGER PRIMARY KEY AUTOINCREMENT")
	typesOfPostgres = strings.NewReplacer("<time>", "TIMESTAMPTZ", "<json>", "JSONB", "<bytes>", "BYTEA", "<number>", "BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY")
)

func (k Kind) typed(change string) string {
	if k == Postgres {
		return typesOfPostgres.Replace(change)
	}
	return typesOfSQLite.Replace(change)
}

// Alone has every transaction that asks for the same name wait for the end of this one.
// SQLite's all do already.
func (t *Tx) Alone(name string) error {
	if t.d.kind != Postgres {
		return nil
	}
	_, err := t.Exec(`SELECT pg_advisory_xact_lock(hashtext(?), hashtext(current_schema()))`, "snmplens."+name)
	return err
}
