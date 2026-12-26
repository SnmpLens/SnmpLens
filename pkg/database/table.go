package database

import (
	"slices"
	"strings"
)

// Table is one whose rows are written many at a time: the columns a row is known by, and the
// others.
type Table struct {
	Name          string
	Keys, Columns []string
}

// rowsAtOnce is how many rows one statement is of: SQLite takes 32 766 parameters, and a
// condition a thousand deep.
const rowsAtOnce = 200

// Put writes rows, each a value a column with the keys first. One takes the place of the one
// that is known by the same keys, of which no two may be given.
func (t Table) Put(tx *Tx, rows [][]any) error {
	columns := slices.Concat(t.Keys, t.Columns)
	row := "(?" + strings.Repeat(", ?", len(columns)-1) + ")"
	set := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		set[i] = c + " = excluded." + c
	}
	into := "INSERT INTO " + t.Name + " (" + strings.Join(columns, ", ") + ") VALUES " + row
	then := " ON CONFLICT (" + strings.Join(t.Keys, ", ") + ") DO UPDATE SET " + strings.Join(set, ", ")
	for some := range slices.Chunk(rows, rowsAtOnce) {
		if _, err := tx.Exec(into+strings.Repeat(", "+row, len(some)-1)+then, slices.Concat(some...)...); err != nil {
			return err
		}
	}
	return nil
}

// Take takes away the rows known by these keys.
func (t Table) Take(tx *Tx, keys [][]any) error {
	one := "(" + strings.Join(t.Keys, " = ? AND ") + " = ?)"
	for some := range slices.Chunk(keys, rowsAtOnce) {
		if _, err := tx.Exec("DELETE FROM "+t.Name+" WHERE "+one+strings.Repeat(" OR "+one, len(some)-1), slices.Concat(some...)...); err != nil {
			return err
		}
	}
	return nil
}
