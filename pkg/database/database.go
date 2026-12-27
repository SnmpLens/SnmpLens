// Package database is where SnmpLens keeps its records: SQLite, in one file, for an
// application alone on its computer and for a server with nothing to install beside it;
// PostgreSQL for a server that has one. What is kept, and how it is asked, is written once
// for both, in the SQL they share.
//
// Three things differ enough to be settled here rather than by whoever asks. The
// parameters are written "?", and numbered for PostgreSQL. SQLite lets one transaction
// write at a time, so its writers wait in turn. And PostgreSQL takes no text that is not
// UTF-8, nor one with a NUL in it, which devices send.
package database

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"time"
)

// Kind is which database it is.
type Kind string

const (
	SQLite   Kind = "SQLite"
	Postgres Kind = "PostgreSQL"
)

// DB is a database. Its methods are those of sql.DB without a context: what asks waits.
type DB struct {
	// App is the version of the program, written beside each step it applies to the
	// tables (Migrate).
	App string
	// Before is called before a step is applied to the tables, with what went before it
	// still as it was: whoever must be able to go back keeps a copy then.
	Before func() error

	kind   Kind
	at     string
	pool   *sql.DB
	turn   turn
	outage outage
}

func opened(kind Kind, at string, pool *sql.DB) *DB {
	return &DB{kind: kind, at: at, pool: pool, outage: outage{over: make(chan struct{})}}
}

// Open opens the database at address: a PostgreSQL server's when it begins with
// postgres://, else a file SQLite reads, made when it is not there. A server that does not
// answer yet is waited for until ctx ends.
func Open(ctx context.Context, address string) (*DB, error) {
	if IsServer(address) {
		return openPostgres(ctx, address)
	}
	return openSQLite(address)
}

// IsServer says whether address is a database server's, and not a file.
func IsServer(address string) bool {
	return strings.HasPrefix(address, "postgres://") || strings.HasPrefix(address, "postgresql://")
}

// Where is what the database at address is called, without the password to it.
func Where(address string) (string, error) {
	if IsServer(address) {
		return postgresIs(address)
	}
	return address, nil
}

// Kind is which database this is.
func (d *DB) Kind() Kind { return d.kind }

// String says where it is, without the password to it.
func (d *DB) String() string { return d.at }

// Pick is the text of the two that this database understands, where it cannot be one.
func (d *DB) Pick(sqlite, postgres string) string { return d.kind.pick(sqlite, postgres) }

func (k Kind) pick(sqlite, postgres string) string {
	if k == Postgres {
		return postgres
	}
	return sqlite
}

// said is a statement and its parameters as this database takes them.
func (k Kind) said(query string, args []any) (string, []any) {
	if k == Postgres {
		return numbered(query), clean(args)
	}
	return query, args
}

// Exec runs a statement that writes.
func (d *DB) Exec(query string, args ...any) (sql.Result, error) {
	query, args = d.kind.said(query, args)
	if d.kind == SQLite {
		d.turn.take()
		defer d.turn.give()
	}
	if err := d.Answers(); err != nil {
		return nil, err
	}
	done, err := d.pool.Exec(query, args...)
	return done, d.told(err)
}

// Query reads. A statement that writes and gives rows back is run in a transaction.
func (d *DB) Query(query string, args ...any) (*sql.Rows, error) {
	if err := d.Answers(); err != nil {
		return nil, err
	}
	query, args = d.kind.said(query, args)
	rows, err := d.pool.Query(query, args...)
	return rows, d.told(err)
}

// QueryRow reads one row.
func (d *DB) QueryRow(query string, args ...any) *Row {
	if err := d.Answers(); err != nil {
		return &Row{err: err}
	}
	query, args = d.kind.said(query, args)
	return &Row{row: d.pool.QueryRow(query, args...), d: d}
}

// Begin opens a transaction that writes. On SQLite the turn is its own until it ends, so
// whoever has one asks nothing that writes outside of it before the end.
func (d *DB) Begin() (*Tx, error) {
	if err := d.Answers(); err != nil {
		return nil, err
	}
	if d.kind == SQLite {
		d.turn.take()
	}
	tx, err := d.pool.Begin()
	if err != nil {
		if d.kind == SQLite {
			d.turn.give()
		}
		return nil, d.told(err)
	}
	t := &Tx{tx: tx, d: d, ended: func() {}}
	if d.kind == SQLite {
		t.ended = sync.OnceFunc(d.turn.give)
	}
	return t, nil
}

// In runs do in a transaction, which is kept when do gives no error.
func (d *DB) In(do func(*Tx) error) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// CopyTo writes a consistent copy of a file database into another, which must not be there
// yet. Writes go on meanwhile. When ctx ends it, what there is of the copy is left.
func (d *DB) CopyTo(ctx context.Context, path string) error {
	if d.kind != SQLite {
		return errNoFile
	}
	// One read transaction, however long it takes: it asks for no turn.
	_, err := d.pool.ExecContext(ctx, "VACUUM INTO ?", path)
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	return err
}

// Waits is how long callers have waited so far, for a connection or for their turn to
// write, and how many times. Nothing says so otherwise: they only take longer.
func (d *DB) Waits() (count int64, waited time.Duration) {
	st := d.pool.Stats()
	return st.WaitCount + d.turn.waits.Load(), st.WaitDuration + time.Duration(d.turn.waited.Load())
}

// About is what a database says of itself.
type About struct {
	Kind    Kind
	Version string
	// Size is how much its tables take, in octets.
	Size int64
	// TLS is the version its server is spoken to in, "" where nothing is encrypted.
	TLS string
}

// What is the program it is, and how it is spoken to.
func (a About) What() string {
	switch {
	case a.Kind == SQLite:
		return "SQLite " + a.Version
	case a.TLS == "":
		return "PostgreSQL " + a.Version + ", in the clear"
	}
	return "PostgreSQL " + a.Version + ", in " + a.TLS
}

func (d *DB) About() (a About, err error) {
	a.Kind = d.kind
	if d.kind == SQLite {
		err = d.QueryRow(`SELECT sqlite_version(), (SELECT page_count FROM pragma_page_count) * (SELECT page_size FROM pragma_page_size)`).Scan(&a.Version, &a.Size)
		return a, err
	}
	err = d.QueryRow(`SELECT current_setting('server_version'),
		(SELECT COALESCE(SUM(pg_total_relation_size(oid)), 0)::bigint FROM pg_class WHERE relnamespace = current_schema()::regnamespace AND relkind = 'r'),
		COALESCE((SELECT version FROM pg_stat_ssl WHERE pid = pg_backend_pid()), '')`).Scan(&a.Version, &a.Size, &a.TLS)
	return a, err
}

// Like is column holding ? wherever it is, whatever the case of its letters.
func (d *DB) Like(column string) string {
	// PostgreSQL's own LIKE minds the case, and takes a backslash for its escape, which a
	// pattern that ends with one is refused for.
	return column + d.Pick(" LIKE ?", " ILIKE ? ESCAPE ''")
}

// Conn is one connection of the pool, taken from the others until it is closed.
func (d *DB) Conn(ctx context.Context) (*sql.Conn, error) { return d.pool.Conn(ctx) }

// Close closes the database.
func (d *DB) Close() error {
	d.outage.close.Do(func() { close(d.outage.over) })
	return d.pool.Close()
}

// Querier is what reads and writes: a database, or a transaction in it.
type Querier interface {
	Exec(query string, args ...any) (sql.Result, error)
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *Row
	Pick(sqlite, postgres string) string
}

var _, _ Querier = (*DB)(nil), (*Tx)(nil)

// Tx is a transaction that writes. After a statement PostgreSQL refused, it takes no other:
// what may be refused is looked at first.
type Tx struct {
	tx    *sql.Tx
	d     *DB
	ended func()
}

func (t *Tx) Kind() Kind { return t.d.kind }

func (t *Tx) Pick(sqlite, postgres string) string { return t.d.Pick(sqlite, postgres) }

func (t *Tx) Exec(query string, args ...any) (sql.Result, error) {
	query, args = t.d.kind.said(query, args)
	done, err := t.tx.Exec(query, args...)
	return done, t.d.told(err)
}

func (t *Tx) Query(query string, args ...any) (*sql.Rows, error) {
	query, args = t.d.kind.said(query, args)
	rows, err := t.tx.Query(query, args...)
	return rows, t.d.told(err)
}

func (t *Tx) QueryRow(query string, args ...any) *Row {
	query, args = t.d.kind.said(query, args)
	return &Row{row: t.tx.QueryRow(query, args...), d: t.d}
}

// Prepare is a statement run many times in the transaction, which closes it.
func (t *Tx) Prepare(query string) (*Stmt, error) {
	if t.d.kind == Postgres {
		// Its driver prepares each statement the first time, and keeps it for the next.
		return &Stmt{tx: t, query: query}, nil
	}
	st, err := t.tx.Prepare(query)
	if err != nil {
		return nil, err
	}
	return &Stmt{tx: t, st: st}, nil
}

func (t *Tx) Commit() error {
	defer t.ended()
	return t.d.told(t.tx.Commit())
}

// Rollback undoes a transaction that was not committed, and does nothing after one that was.
func (t *Tx) Rollback() error {
	defer t.ended()
	return t.tx.Rollback()
}

// Stmt is a statement of a transaction.
type Stmt struct {
	st    *sql.Stmt
	tx    *Tx
	query string
}

func (s *Stmt) Exec(args ...any) (sql.Result, error) {
	if s.st == nil {
		return s.tx.Exec(s.query, args...)
	}
	return s.st.Exec(args...)
}

func (s *Stmt) QueryRow(args ...any) *Row {
	if s.st == nil {
		return s.tx.QueryRow(s.query, args...)
	}
	return &Row{row: s.st.QueryRow(args...), d: s.tx.d}
}
