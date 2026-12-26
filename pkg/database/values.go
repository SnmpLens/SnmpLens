package database

import (
	"database/sql"
	"errors"
)

// Values are what there is one of: who a server is, what its trap listener is called.
type Values struct{ in Querier }

// ValuesPart are their tables.
var ValuesPart = Part{"values", []Step{{Name: "the values", SQL: `CREATE TABLE kept_values (name TEXT PRIMARY KEY, value TEXT NOT NULL)`}}}

// Values are those of a database.
func (d *DB) Values() (Values, error) { return d.ItsValues(), ValuesPart.Migrate(d) }

// ItsValues are those of one that has their tables already.
func (d *DB) ItsValues() Values { return Values{d} }

// Values are those of the database of a transaction, which has them already.
func (t *Tx) Values() Values { return Values{t} }

// Get is the value of a name, "" when it has none.
func (v Values) Get(name string) (value string, err error) {
	if err = v.in.QueryRow(`SELECT value FROM kept_values WHERE name = ?`, name).Scan(&value); errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return value, err
}

// Set gives a name its value, and none when that is "".
func (v Values) Set(name, value string) error {
	if value == "" {
		_, err := v.in.Exec(`DELETE FROM kept_values WHERE name = ?`, name)
		return err
	}
	_, err := v.in.Exec(`INSERT INTO kept_values (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

// Once is the value of a name, which is made when it has none: two programs that ask at once
// are given the same.
func (v Values) Once(name string, make func() string) (string, error) {
	value, err := v.Get(name)
	if value != "" || err != nil {
		return value, err
	}
	if _, err := v.in.Exec(`INSERT INTO kept_values (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`, name, make()); err != nil {
		return "", err
	}
	return v.Get(name)
}
