package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall/js"
	"time"
)

// In a browser (design/wasm-demo.md) the database is SQLite as its authors
// compile it to WebAssembly (@sqlite.org/sqlite-wasm), which the page loads and
// leaves as globalThis.sqlite3 before Go starts: the same engine, the same
// schema and queries, in memory. This is the driver over it, registered under
// the name modernc's goes by on the desktop.
//
// The database lives in its file as on the desktop, a step behind: opened, it
// is read from the file when the file holds one, and it is written back into
// the file a few seconds after it changed (keep). The page keeps its files
// between visits (tools/nativedemo/memfs.js), and the database with them.
//
// Every connection of the pool opens the same database, as connections to one
// file do. What SQLite's lock does between them — one writer at a time, readers
// never waiting (WAL) — is done here: a statement that writes waits for the
// writer's turn, as busy_timeout makes it wait, and a transaction holds it from
// BEGIN to the end.

func init() { sql.Register("sqlite", jsDriver{}) }

// busyTimeout is how long a writer waits for its turn: the DSN's busy_timeout.
const busyTimeout = 5 * time.Second

// sqliteBusy is SQLITE_BUSY, what a writer is told when its turn never came.
const sqliteBusy = 5

type jsDriver struct{}

var (
	dbsMu sync.Mutex
	dbs   = map[string]*jsDB{}
)

// jsDB is one database and its writer's turn.
type jsDB struct {
	db   js.Value // the oo1.DB
	ptr  js.Value // its sqlite3*, for the C API
	capi js.Value
	s3   js.Value
	turn sync.Mutex
}

// keepEvery is how often a database is written back into its file when it
// changed: what a page closed at the wrong moment loses at most.
const keepEvery = 5 * time.Second

// restore makes the database the one data holds, a file SQLite wrote.
func (d *jsDB) restore(data []byte) error {
	buf := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(buf, data)
	return catch(func() {
		// Allocated by SQLite, which frees it with the database and grows
		// it as the database grows.
		p := d.s3.Get("wasm").Call("allocFromTypedArray", buf)
		flags := d.capi.Get("SQLITE_DESERIALIZE_FREEONCLOSE").Int() | d.capi.Get("SQLITE_DESERIALIZE_RESIZEABLE").Int()
		rc := d.call("sqlite3_deserialize", d.ptr, "main", p, len(data), len(data), flags).Int()
		if rc != 0 {
			panic(js.Error{Value: js.ValueOf(map[string]any{"resultCode": rc,
				"message": d.call("sqlite3_errstr", rc).String()})})
		}
	})
}

// keep writes the database back into its file, at most every keepEvery and
// only when a row changed, until the file is gone: a database whose file was
// removed — a test's, at its end — is not written back.
func (d *jsDB) keep(path string) {
	written := d.changes()
	for range time.Tick(keepEvery) {
		if _, err := os.Stat(path); err != nil {
			return
		}
		if d.changes() == written {
			continue
		}
		// The writer's turn, so that no transaction is half in it.
		if d.takeTurn() != nil {
			continue
		}
		written = d.changes()
		var image js.Value
		err := catch(func() { image = d.call("sqlite3_js_db_export", d.ptr, "main") })
		d.turn.Unlock()
		if err == nil {
			data := make([]byte, image.Get("length").Int())
			js.CopyBytesToGo(data, image)
			// Beside it, then in its place: the file is the old database or
			// the new one, never half of one, whenever the page keeps it.
			if err = os.WriteFile(path+"~", data, 0o600); err == nil {
				err = os.Rename(path+"~", path)
			}
		}
		if err != nil {
			log.Printf("storage: writing %s: %v", path, err)
		}
	}
}

// changes counts the rows written since the database was opened.
func (d *jsDB) changes() int { return d.call("sqlite3_total_changes", d.ptr).Int() }

func (jsDriver) Open(dsn string) (driver.Conn, error) {
	path, params, _ := strings.Cut(dsn, "?")
	dbsMu.Lock()
	defer dbsMu.Unlock()
	if d := dbs[path]; d != nil {
		return &jsConn{d: d}, nil
	}
	s3 := js.Global().Get("sqlite3")
	if s3.IsUndefined() || s3.IsNull() {
		return nil, errors.New("storage: this page has not loaded SQLite")
	}
	// The file is there as the desktop's is: what asks whether a directory
	// holds a database (engine.StopSessionsAt) is answered alike.
	file := path != "" && path != ":memory:"
	var kept []byte
	if file {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		kept, err = io.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	d := &jsDB{capi: s3.Get("capi"), s3: s3}
	if err := catch(func() { d.db = s3.Get("oo1").Get("DB").New(":memory:", "c") }); err != nil {
		return nil, err
	}
	d.ptr = d.db.Get("pointer")
	if len(kept) > 0 {
		if err := d.restore(kept); err != nil {
			// A file SQLite cannot read starts the database again, as an
			// empty one; the next write puts a readable one in its place.
			log.Printf("storage: %s could not be read again, starting empty: %v", path, err)
		}
	}
	if file {
		go d.keep(path)
	}
	// What SQLite refuses reaches the caller as an error; its warning on the
	// console of each refusal would say it twice.
	s3.Get("config").Set("warn", js.FuncOf(func(js.Value, []js.Value) any { return nil }))
	// The pragmas the DSN carries that mean something in memory; the turn
	// above is what busy_timeout's wait is here, and it is said as SQLite
	// would say it.
	for _, p := range []struct{ dsn, sql string }{
		{"foreign_keys(ON)", "PRAGMA foreign_keys = ON"},
		{"busy_timeout(5000)", "PRAGMA busy_timeout = 5000"},
	} {
		if !strings.Contains(params, p.dsn) {
			continue
		}
		if err := catch(func() { d.db.Call("exec", p.sql) }); err != nil {
			return nil, err
		}
	}
	dbs[path] = d
	return &jsConn{d: d}, nil
}

// takeTurn waits for the writer's turn, as long as busy_timeout would.
func (d *jsDB) takeTurn() error {
	deadline := time.Now().Add(busyTimeout)
	for !d.turn.TryLock() {
		if time.Now().After(deadline) {
			return &jsError{code: sqliteBusy, msg: "database is locked (SQLITE_BUSY)"}
		}
		time.Sleep(time.Millisecond)
	}
	return nil
}

func (d *jsDB) call(name string, args ...any) js.Value { return d.capi.Call(name, args...) }

// jsError is an error SQLite gave: its result code, as modernc's Error has.
type jsError struct {
	code int
	msg  string
}

func (e *jsError) Error() string { return e.msg }

// Code is SQLite's result code, extended when SQLite gave one.
func (e *jsError) Code() int { return e.code }

// catch runs f, and turns what SQLite threw into an error.
func catch(f func()) (err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		je, ok := r.(js.Error)
		if !ok {
			panic(r)
		}
		e := &jsError{code: 1, msg: je.Error()}
		if je.Value.Type() == js.TypeObject {
			if rc := je.Value.Get("resultCode"); rc.Type() == js.TypeNumber {
				e.code = rc.Int()
			}
			if m := je.Value.Get("message"); m.Type() == js.TypeString {
				e.msg = m.String()
			}
		}
		err = e
	}()
	f()
	return nil
}

// permanentWrite: see sqlite.go.
func permanentWrite(err error) bool {
	var e *jsError
	if !errors.As(err, &e) {
		return false
	}
	return e.Code()&0xff == sqliteConstraint
}

type jsConn struct {
	d    *jsDB
	inTx bool
}

var (
	_ driver.ExecerContext  = (*jsConn)(nil)
	_ driver.QueryerContext = (*jsConn)(nil)
	_ driver.ConnBeginTx    = (*jsConn)(nil)
)

func (c *jsConn) Close() error { return nil }

func (c *jsConn) Prepare(q string) (driver.Stmt, error) { return c.prepare(q) }

func (c *jsConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *jsConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	if err := c.d.takeTurn(); err != nil {
		return nil, err
	}
	if err := catch(func() { c.d.db.Call("exec", "BEGIN") }); err != nil {
		c.d.turn.Unlock()
		return nil, err
	}
	c.inTx = true
	return jsTx{c}, nil
}

type jsTx struct{ c *jsConn }

func (t jsTx) Commit() error   { return t.end("COMMIT") }
func (t jsTx) Rollback() error { return t.end("ROLLBACK") }

func (t jsTx) end(sql string) error {
	err := catch(func() { t.c.d.db.Call("exec", sql) })
	if err != nil && sql == "COMMIT" {
		// A COMMIT SQLite refused leaves the transaction open; it is rolled
		// back, as the caller's Rollback would find nothing to do.
		_ = catch(func() { t.c.d.db.Call("exec", "ROLLBACK") })
	}
	t.c.inTx = false
	t.c.d.turn.Unlock()
	return err
}

// ExecContext runs q. Without arguments it may hold several statements, as
// the schema does, and SQLite runs them all.
func (c *jsConn) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) == 0 {
		if !c.inTx {
			if err := c.d.takeTurn(); err != nil {
				return nil, err
			}
			defer c.d.turn.Unlock()
		}
		if err := catch(func() { c.d.db.Call("exec", q) }); err != nil {
			return nil, err
		}
		return c.d.result(), nil
	}
	s, err := c.prepare(q)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.ExecContext(context.Background(), args)
}

func (c *jsConn) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	s, err := c.prepare(q)
	if err != nil {
		return nil, err
	}
	rows, err := s.query(args)
	if err != nil {
		s.Close()
		return nil, err
	}
	rows.finalize = true
	return rows, nil
}

type jsStmt struct {
	c        *jsConn
	s        js.Value
	readonly bool
	n        int
}

var (
	_ driver.StmtExecContext  = (*jsStmt)(nil)
	_ driver.StmtQueryContext = (*jsStmt)(nil)
)

func (c *jsConn) prepare(q string) (*jsStmt, error) {
	var s js.Value
	if err := catch(func() { s = c.d.db.Call("prepare", q) }); err != nil {
		return nil, err
	}
	return &jsStmt{
		c:        c,
		s:        s,
		readonly: c.d.call("sqlite3_stmt_readonly", s.Get("pointer")).Int() != 0,
		n:        s.Get("parameterCount").Int(),
	}, nil
}

func (s *jsStmt) Close() error {
	_ = catch(func() { s.s.Call("finalize") })
	return nil
}

func (s *jsStmt) NumInput() int { return s.n }

func (s *jsStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.ExecContext(context.Background(), named(args))
}

func (s *jsStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.QueryContext(context.Background(), named(args))
}

func named(args []driver.Value) []driver.NamedValue {
	out := make([]driver.NamedValue, len(args))
	for i, a := range args {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: a}
	}
	return out
}

// writes says whether the statement must wait for the writer's turn.
func (s *jsStmt) writes() bool { return !s.readonly && !s.c.inTx }

func (s *jsStmt) ExecContext(_ context.Context, args []driver.NamedValue) (driver.Result, error) {
	if s.writes() {
		if err := s.c.d.takeTurn(); err != nil {
			return nil, err
		}
		defer s.c.d.turn.Unlock()
	}
	if err := s.bind(args); err != nil {
		return nil, err
	}
	err := catch(func() {
		for s.s.Call("step").Bool() {
		}
	})
	_ = catch(func() { s.s.Call("reset", true) })
	if err != nil {
		return nil, err
	}
	return s.c.d.result(), nil
}

func (s *jsStmt) QueryContext(_ context.Context, args []driver.NamedValue) (driver.Rows, error) {
	return s.query(args)
}

func (s *jsStmt) query(args []driver.NamedValue) (*jsRows, error) {
	r := &jsRows{s: s}
	if s.writes() {
		// INSERT … RETURNING: a write read as rows, holding the turn until
		// they are closed.
		if err := s.c.d.takeTurn(); err != nil {
			return nil, err
		}
		r.unlock = s.c.d.turn.Unlock
	}
	if err := s.bind(args); err != nil {
		if r.unlock != nil {
			r.unlock()
		}
		return nil, err
	}
	n := s.s.Get("columnCount").Int()
	r.cols = make([]string, n)
	for i := range r.cols {
		r.cols[i] = s.s.Call("getColumnName", i).String()
	}
	return r, nil
}

// bind gives the statement its arguments, as modernc converts them.
func (s *jsStmt) bind(args []driver.NamedValue) error {
	return catch(func() {
		s.s.Call("clearBindings")
		for _, a := range args {
			s.s.Call("bind", a.Ordinal, jsValueOf(a.Value))
		}
	})
}

// maxSafe is the largest integer a JavaScript number holds exactly.
const maxSafe = 1<<53 - 1

func jsValueOf(v driver.Value) any {
	switch v := v.(type) {
	case nil:
		return js.Null()
	case int64:
		if v > maxSafe || v < -maxSafe {
			return js.Global().Call("BigInt", strconv.FormatInt(v, 10))
		}
		return float64(v)
	case float64:
		return v
	case bool:
		if v {
			return 1
		}
		return 0
	case []byte:
		b := js.Global().Get("Uint8Array").New(len(v))
		js.CopyBytesToJS(b, v)
		return b
	case string:
		return v
	case time.Time:
		// As modernc writes a time it is given.
		return v.Format("2006-01-02 15:04:05.999999999-07:00")
	}
	return js.Null()
}

func (d *jsDB) result() driver.Result {
	id, _ := strconv.ParseInt(js.Global().Call("String", d.call("sqlite3_last_insert_rowid", d.ptr)).String(), 10, 64)
	return jsResult{id: id, n: int64(d.db.Call("changes").Int())}
}

type jsResult struct{ id, n int64 }

func (r jsResult) LastInsertId() (int64, error) { return r.id, nil }
func (r jsResult) RowsAffected() (int64, error) { return r.n, nil }

// SQLite's fundamental types, as sqlite3_column_type gives them.
const (
	sqliteInteger = 1
	sqliteFloat   = 2
	sqliteText    = 3
	sqliteBlob    = 4
)

type jsRows struct {
	s        *jsStmt
	cols     []string
	finalize bool
	unlock   func()
	done     bool
}

func (r *jsRows) Columns() []string { return r.cols }

func (r *jsRows) Close() error {
	if r.done {
		return nil
	}
	r.done = true
	_ = catch(func() { r.s.s.Call("reset", true) })
	if r.finalize {
		r.s.Close()
	}
	if r.unlock != nil {
		r.unlock()
	}
	return nil
}

func (r *jsRows) Next(dest []driver.Value) error {
	var more bool
	if err := catch(func() { more = r.s.s.Call("step").Bool() }); err != nil {
		return err
	}
	if !more {
		return io.EOF
	}
	p := r.s.s.Get("pointer")
	d := r.s.c.d
	for i := range dest {
		switch d.call("sqlite3_column_type", p, i).Int() {
		case sqliteInteger:
			// As text, which SQLite writes exactly: a number beyond 2^53 would
			// not cross into JavaScript whole.
			n, err := strconv.ParseInt(d.call("sqlite3_column_text", p, i).String(), 10, 64)
			if err != nil {
				return err
			}
			dest[i] = n
		case sqliteFloat:
			dest[i] = d.call("sqlite3_column_double", p, i).Float()
		case sqliteText:
			dest[i] = d.call("sqlite3_column_text", p, i).String()
		case sqliteBlob:
			v := r.s.s.Call("get", i)
			b := make([]byte, v.Length())
			js.CopyBytesToGo(b, v)
			dest[i] = b
		default:
			dest[i] = nil
		}
	}
	return nil
}
