package database_test

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/database/dbtest"
)

var copied = []database.Step{{Name: "the tables", SQL: `
	CREATE TABLE b_owners (name TEXT PRIMARY KEY, since <time>, fields <json> NOT NULL);
	CREATE TABLE a_things (
		number  <number>,
		owner   TEXT REFERENCES b_owners(name),
		sealed  <bytes>,
		on_it   BOOLEAN NOT NULL,
		weight  DOUBLE PRECISION
	);
	CREATE TABLE left_out (n INTEGER);`}}

// What one database holds another is given whole, whichever each is: the rows with their
// numbers, the number the next one is to have, and what they refer to before them.
func TestADatabaseIsFilledFromAnother(t *testing.T) {
	kinds := map[string]func(t *testing.T) *database.DB{
		"SQLite":     func(t *testing.T) *database.DB { return opened(t, filepath.Join(t.TempDir(), "a.db")) },
		"PostgreSQL": func(t *testing.T) *database.DB { return opened(t, dbtest.Postgres(t)) },
	}
	for name, source := range kinds {
		for other, target := range kinds {
			t.Run(name+" to "+other, func(t *testing.T) {
				from, to := source(t), target(t)
				must(t, from.Migrate("test", copied))
				must(t, to.Migrate("test", copied))
				must(t, from.In(func(tx *database.Tx) error {
					for i := range 450 {
						owner := fmt.Sprintf("o%03d", i)
						if _, err := tx.Exec(`INSERT INTO b_owners (name, since, fields) VALUES (?, ?, ?)`, owner, "2026-12-26T09:30:00.123456Z", `{"é": [1, "\\u0041"]}`); err != nil {
							return err
						}
						if _, err := tx.Exec(`INSERT INTO a_things (owner, sealed, on_it, weight) VALUES (?, ?, ?, ?)`, owner, []byte{0, 0xff, byte(i)}, i%2 == 0, float64(i)/3); err != nil {
							return err
						}
					}
					_, err := tx.Exec(`INSERT INTO a_things (on_it) VALUES (?)`, true)
					return err
				}))
				// Numbers that nobody has any more, the last among them.
				_, err := from.Exec(`DELETE FROM a_things WHERE number IN (3, 451)`)
				must(t, err)
				_, err = from.Exec(`INSERT INTO left_out (n) VALUES (1)`)
				must(t, err)
				// What it held is not there after.
				_, err = to.Exec(`INSERT INTO b_owners (name, fields) VALUES ('o001', '{}')`)
				must(t, err)

				var rows int64
				must(t, from.Snapshot(t.Context(), func(r *database.Tx) error {
					// A browser's database has one connection, and nothing is written beside it.
					if runtime.GOOS != "js" {
						if _, err := from.Exec(`INSERT INTO b_owners (name, fields) VALUES ('later', '{}')`); err != nil {
							return err
						}
					}
					return to.In(func(tx *database.Tx) (err error) {
						rows, err = tx.Fill(r, "left_out")
						return err
					})
				}))
				if rows != 450+449 {
					t.Errorf("%d rows were copied", rows)
				}
				if n := count(t, to, `SELECT COUNT(*) FROM left_out`); n != 0 {
					t.Error("what was to be left out was copied")
				}
				_, err = from.Exec(`DELETE FROM b_owners WHERE name = 'later'`)
				must(t, err)
				const all = `SELECT number, owner, since, fields, sealed, on_it, weight FROM a_things JOIN b_owners ON name = owner ORDER BY number`
				if was, is := readAll(t, from, all), readAll(t, to, all); len(is) != 449 || !reflect.DeepEqual(was, is) {
					t.Errorf("%d rows: %v\nare %d: %v", len(was), was[0], len(is), is[0])
				}
				_, err = to.Exec(`INSERT INTO a_things (on_it) VALUES (?)`, true)
				must(t, err)
				if n := count(t, to, `SELECT MAX(number) FROM a_things`); n != 452 {
					t.Errorf("the next row is number %d", n)
				}
			})
		}
	}
}

// readAll reads rows as texts, a document as this package writes one.
func readAll(t *testing.T, db *database.DB, query string) (out [][]string) {
	t.Helper()
	rows, err := db.Query(query)
	must(t, err)
	defer rows.Close()
	for rows.Next() {
		var number, owner, since, fields, weight string
		var sealed []byte
		var on bool
		must(t, rows.Scan(&number, &owner, &since, &fields, &sealed, &on, &weight))
		out = append(out, []string{number, owner, since, strings.NewReplacer(" ", "", `\u0041`, "A").Replace(fields), fmt.Sprintf("%x", sealed), fmt.Sprint(on), weight})
	}
	must(t, rows.Err())
	return out
}

func opened(t *testing.T, address string) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), address)
	must(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestADatabaseSaysWhatItIs(t *testing.T) {
	dbtest.Each(t, func(t *testing.T, db *database.DB) {
		if had, err := db.Applied(); len(had) != 0 || err != nil {
			t.Errorf("one with nothing in it had %v, %v", had, err)
		}
		db.App = "v2.0.0"
		must(t, db.Migrate("test", copied))
		had, err := db.Applied()
		must(t, err)
		if len(had) != 1 || had[0].Part != "test" || had[0].Version != 1 || had[0].App != "v2.0.0" || had[0].At.IsZero() {
			t.Errorf("it had %+v", had)
		}
		a, err := db.About()
		must(t, err)
		if a.Kind != db.Kind() || a.Version == "" || a.Size == 0 {
			t.Errorf("it is %+v", a)
		}
	})
}
