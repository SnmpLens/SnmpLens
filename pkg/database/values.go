package database

import (
	"database/sql"
	"errors"
)

// Values are what there is one of: who a server is, what its trap listener is called.
type Values struct{ db *DB }

// Values are those of a database.
func (d *DB) Values() (Values, error) {
	return Values{d}, d.Migrate("values", []Step{{Name: "the values", SQL: `CREATE TABLE kept_values (name TEXT PRIMARY KEY, value TEXT NOT NULL)`}})
}

// Get is the value of a name, "" when it has none.
func (v Values) Get(name string) (value string, err error) {
	if err = v.db.QueryRow(`SELECT value FROM kept_values WHERE name = ?`, name).Scan(&value); errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return value, err
}

// Set gives a name its value.
func (v Values) Set(name, value string) error {
	_, err := v.db.Exec(`INSERT INTO kept_values (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}

// Once is the value of a name, which is made when it has none: two programs that ask at once
// are given the same.
func (v Values) Once(name string, make func() string) (string, error) {
	value, err := v.Get(name)
	if value != "" || err != nil {
		return value, err
	}
	if _, err := v.db.Exec(`INSERT INTO kept_values (name, value) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`, name, make()); err != nil {
		return "", err
	}
	return v.Get(name)
}
