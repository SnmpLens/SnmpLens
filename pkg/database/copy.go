package database

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Snapshot runs do on a database that had steps (Migrate) as it is at one instant, whatever
// is written meanwhile: what is read of one table agrees with what is read of another.
// Nothing is written in it. Whatever do reads there ends with ctx.
func (d *DB) Snapshot(ctx context.Context, do func(*Tx) error) (err error) {
	if err := d.Answers(); err != nil {
		return err
	}
	o := sql.TxOptions{ReadOnly: true}
	if d.kind == Postgres {
		o.Isolation = sql.LevelRepeatableRead
	}
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = ctx.Err() // and not what became of a question that was cut short
		}
	}()
	tx, err := d.pool.BeginTx(ctx, &o)
	if err != nil {
		return d.told(err)
	}
	t := &Tx{tx: tx, d: d, ended: func() {}} // a reader takes no turn
	defer t.Rollback()
	// Both begin at the first thing that is read.
	var n int
	if err := t.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		return err
	}
	return do(t)
}

// Fill has the tables of a database hold what the same tables of another hold, in the place
// of what they held, and says how many rows that is. The two had the same steps (Migrate),
// and each may be of either kind. The tables that are laid out for one kind alone are named
// in but: whoever made them copies them.
func (t *Tx) Fill(from *Tx, but ...string) (int64, error) {
	theirs, err := from.tables()
	if err != nil {
		return 0, err
	}
	ours, err := t.tables()
	if err != nil {
		return 0, err
	}
	var both []table
	for _, x := range ours {
		if i := slices.IndexFunc(theirs, func(y table) bool { return y.name == x.name }); i >= 0 && x.name != "schema_migrations" && !slices.Contains(but, x.name) {
			both = append(both, x.with(theirs[i]))
		}
	}
	// What a row refers to is there before it, and goes after it.
	both = inOrder(both)
	for _, x := range slices.Backward(both) {
		if _, err := t.Exec(`DELETE FROM ` + x.name); err != nil {
			return 0, err
		}
	}
	var rows int64
	for _, x := range both {
		n, err := t.fill(from, x)
		if err != nil {
			return rows, fmt.Errorf("the table %s cannot be copied: %w", x.name, err)
		}
		rows += n
	}
	return rows, nil
}

// table is a table as its database describes it.
type table struct {
	name    string
	columns []column
	// after are the tables its rows refer to.
	after []string
	// order is the column that says in which order the rows were written, "" for none.
	order string
}

type column struct {
	name, kind string
	// counts says that the database numbers the rows in it.
	counts bool
}

// with is a table with the columns of the one it is filled from, in the order of that one.
func (x table) with(y table) table {
	x.order = y.order
	x.columns = slices.DeleteFunc(slices.Clone(x.columns), func(c column) bool {
		return !slices.ContainsFunc(y.columns, func(d column) bool { return d.name == c.name })
	})
	return x
}

// inOrder puts tables after those they refer to.
func inOrder(tables []table) []table {
	var out []table
	var put func(x table)
	put = func(x table) {
		if slices.ContainsFunc(out, func(y table) bool { return y.name == x.name }) {
			return
		}
		for _, name := range x.after {
			if i := slices.IndexFunc(tables, func(y table) bool { return y.name == name }); i >= 0 && name != x.name {
				put(tables[i])
			}
		}
		out = append(out, x)
	}
	for _, x := range tables {
		put(x)
	}
	return out
}

// tables are those of the database, but for the parts another is cut into.
func (t *Tx) tables() ([]table, error) {
	names, err := t.list(t.Pick(
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite%' ORDER BY name`,
		`SELECT relname::text FROM pg_class WHERE relnamespace = current_schema()::regnamespace AND relkind = 'r' AND NOT relispartition ORDER BY 1`))
	if err != nil {
		return nil, err
	}
	out := make([]table, 0, len(names))
	for _, name := range names {
		x := table{name: name, order: t.Pick("rowid", "")}
		rows, err := t.Query(t.Pick(
			`SELECT c.name, lower(c.type), c.pk = 1 AND lower(c.type) = 'integer' AND m.sql LIKE '%AUTOINCREMENT%'
				FROM sqlite_master m, pragma_table_info(m.name) c WHERE m.type = 'table' AND m.name = ? ORDER BY c.cid`,
			`SELECT attname::text, format_type(atttypid, NULL), attidentity <> ''
				FROM pg_attribute WHERE attrelid = to_regclass(?) AND attnum > 0 AND NOT attisdropped ORDER BY attnum`), name)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var c column
			if err := rows.Scan(&c.name, &c.kind, &c.counts); err != nil {
				rows.Close()
				return nil, err
			}
			if x.columns = append(x.columns, c); c.counts {
				x.order = c.name
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if x.after, err = t.list(t.Pick(
			`SELECT DISTINCT "table" FROM pragma_foreign_key_list(?)`,
			`SELECT DISTINCT confrelid::regclass::text FROM pg_constraint WHERE conrelid = to_regclass(?) AND contype = 'f'`), name); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

// list reads one text a row.
func (t *Tx) list(query string, args ...any) ([]string, error) {
	rows, err := t.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// octetsAtOnce is how much one statement writes, about: a row may hold a walk of megabytes.
const octetsAtOnce = 4 << 20

// fill copies one table.
func (t *Tx) fill(from *Tx, x table) (int64, error) {
	names := make([]string, len(x.columns))
	counts := ""
	for i, c := range x.columns {
		names[i] = c.name
		if c.counts {
			counts = c.name
		}
	}
	order := ""
	if x.order != "" {
		order = " ORDER BY " + x.order // a row that is given a number has it in that order
	}
	columns := strings.Join(names, ", ")
	rows, err := from.Query(`SELECT ` + columns + ` FROM ` + x.name + order)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	one := "(?" + strings.Repeat(", ?", len(names)-1) + ")"
	into := `INSERT INTO ` + x.name + ` (` + columns + `) VALUES ` + one
	var (
		all, waiting int64
		size         int
		values       []any
		read         = make([]any, len(names))
		at           = make([]any, len(names))
	)
	for i := range read {
		at[i] = &read[i]
	}
	write := func() error {
		if waiting == 0 {
			return nil
		}
		_, err := t.Exec(into+strings.Repeat(", "+one, int(waiting)-1), values...)
		all += waiting
		waiting, size, values = 0, 0, values[:0]
		return err
	}
	for rows.Next() {
		if err := rows.Scan(at...); err != nil {
			return all, err
		}
		for i, c := range x.columns {
			v := t.d.kind.as(c.kind, read[i])
			switch v := v.(type) {
			case string:
				size += len(v)
			case []byte:
				size += len(v)
			}
			values = append(values, v)
		}
		if waiting++; waiting == rowsAtOnce || size > octetsAtOnce {
			if err := write(); err != nil {
				return all, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return all, err
	}
	if err := write(); err != nil || counts == "" {
		return all, err
	}
	last, err := from.last(x.name, counts)
	if err != nil {
		return all, err
	}
	return all, t.goOnFrom(x.name, counts, last)
}

// as is a value read from either database as a column of this one takes it.
func (k Kind) as(column string, v any) any {
	if k == SQLite {
		switch v := v.(type) {
		case time.Time:
			return v.UTC().Format(time.RFC3339Nano)
		case []byte:
			if column != "blob" {
				return string(v)
			}
		}
		return v
	}
	switch column {
	case "boolean":
		if n, ok := v.(int64); ok {
			return n != 0
		}
	case "timestamp with time zone":
		if s, ok := v.(string); ok {
			if at, err := time.Parse(time.RFC3339, s); err == nil {
				return at
			}
			return nil // SQLite takes any text for one
		}
	case "jsonb":
		switch v := v.(type) {
		case string:
			return JSON([]byte(v))
		case []byte:
			return JSON(v)
		}
	case "text":
		if raw, ok := v.([]byte); ok {
			return string(raw)
		}
	case "bytea":
		if s, ok := v.(string); ok {
			return []byte(s)
		}
	case "double precision":
		if n, ok := v.(int64); ok {
			return float64(n)
		}
	}
	return v
}

// last is the highest number a table's rows were given so far. The row that had it may be
// gone, and it is never given to another.
func (t *Tx) last(table, column string) (last int64, err error) {
	if t.Kind() == Postgres {
		err = t.QueryRow(`SELECT COALESCE(pg_sequence_last_value(pg_get_serial_sequence(?, ?)::regclass), 0)`, table, column).Scan(&last)
	} else {
		err = t.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM sqlite_sequence WHERE name = ?`, table).Scan(&last)
	}
	return last, err
}

// goOnFrom has the next row of a table numbered after last.
func (t *Tx) goOnFrom(table, column string, last int64) error {
	if t.Kind() == Postgres {
		var set int64
		return t.QueryRow(`SELECT setval(pg_get_serial_sequence(?, ?), GREATEST(?::bigint, 1), ?::bigint > 0)`, table, column, last, last).Scan(&set)
	}
	if _, err := t.Exec(`DELETE FROM sqlite_sequence WHERE name = ?`, table); err != nil {
		return err
	}
	_, err := t.Exec(`INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)`, table, last)
	return err
}
