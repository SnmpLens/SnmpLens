package storage

import (
	"database/sql"
	"sync"
	"sync/atomic"
	"time"
)

// database is the pool of connections, what writes in it one at a time and in turn.
//
// SQLite lets one transaction write, and has the others try again now and then for
// busy_timeout. Nobody is next: with three writing large rows, one write in five hundred
// failed after its five seconds where each takes 8 ms, and what fails may be a trap. A
// mutex is handed over in the order it was asked for, and who waits for it holds none of
// the connections that readers need.
//
// Whoever has the turn does not ask for it again: what writes in a transaction calls
// nothing that writes outside of it before the end.
type database struct {
	*sql.DB
	turn   sync.Mutex
	waits  atomic.Int64
	waited atomic.Int64 // nanoseconds
}

func (d *database) take() {
	if d.turn.TryLock() {
		return
	}
	at := time.Now()
	d.turn.Lock()
	d.waits.Add(1)
	d.waited.Add(int64(time.Since(at)))
}

// Exec runs a statement that writes. One that only reads, and takes its time, is DB's.
func (d *database) Exec(query string, args ...any) (sql.Result, error) {
	d.take()
	defer d.turn.Unlock()
	return d.DB.Exec(query, args...)
}

// Begin opens a transaction that writes. The turn is its own until it ends.
func (d *database) Begin() (*writing, error) {
	d.take()
	tx, err := d.DB.Begin()
	if err != nil {
		d.turn.Unlock()
		return nil, err
	}
	return &writing{Tx: tx, ended: sync.OnceFunc(d.turn.Unlock)}, nil
}

// writing is a transaction that has the turn, and gives it back once, at the first of
// Commit and Rollback.
type writing struct {
	*sql.Tx
	ended func()
}

func (w *writing) Commit() error {
	defer w.ended()
	return w.Tx.Commit()
}

func (w *writing) Rollback() error {
	defer w.ended()
	return w.Tx.Rollback()
}
