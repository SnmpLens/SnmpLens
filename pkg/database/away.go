package database

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"SnmpLens/pkg/logs"
)

// A server's database is another program, often on another computer, and is restarted now
// and then. While it does not answer, everything asked of it fails at once: each question
// would otherwise wait for a connection of its own, and whoever asks with it. One that is
// asked again and again says when it is back.

// ErrAway says that the database does not answer.
var ErrAway = away{}

type away struct{}

func (away) Error() string { return "the database does not answer" }

// ErrorCode is what a window has words for it by.
func (away) ErrorCode() string { return "database" }

const (
	askAgain  = time.Second
	askedFor  = 5 * time.Second
	oneWasCut = 100 * time.Millisecond
)

// outage is what is known of a database that does not answer.
type outage struct {
	mu sync.Mutex
	// asking says that it is being asked whether it answers.
	asking bool
	since  time.Time
	// back is closed when it answers again, nil while it does.
	back chan struct{}
	// over is closed with the database.
	over  chan struct{}
	close sync.Once
}

// Answers is ErrAway while the database is known not to.
func (d *DB) Answers() error {
	d.outage.mu.Lock()
	defer d.outage.mu.Unlock()
	if d.outage.back != nil {
		return ErrAway
	}
	return nil
}

// told gives an error back, as ErrAway when that is what it says: why is in the log, with
// where the database is, which not everybody is to know.
func (d *DB) told(err error) error {
	if err == nil || err == ErrAway || d.kind != Postgres || !Away(err) {
		return err
	}
	o := &d.outage
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.asking {
		o.asking = true
		go d.ask(time.Now(), err)
	}
	return ErrAway
}

// ask asks the database whether it answers until it does. One of its connections may have
// been cut, and nothing else be wrong.
func (d *DB) ask(since time.Time, why error) {
	o := &d.outage
	for first := true; ; first = false {
		ctx, cancel := context.WithTimeout(context.Background(), askedFor)
		var one int
		err := d.pool.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
		cancel()
		o.mu.Lock()
		if err == nil || !Away(err) {
			if o.back != nil {
				logs.Infof("database: %s answers again, after %v", d.at, time.Since(since).Round(time.Second))
				close(o.back)
			}
			o.asking, o.back = false, nil
			o.mu.Unlock()
			return
		}
		if first {
			logs.Errorf("database: %s does not answer: %v", d.at, why)
			o.since, o.back = since, make(chan struct{})
		}
		o.mu.Unlock()
		select {
		case <-o.over:
			return
		case <-time.After(askAgain):
		}
	}
}

// Wait is for whoever was told ErrAway and would rather wait: until the database answers
// again, for most since it was lost, or until giveUp is closed. It says whether to ask it
// again. Past most nobody waits, so that one thing after another is not kept from failing.
func (d *DB) Wait(most time.Duration, giveUp <-chan struct{}) bool {
	d.outage.mu.Lock()
	back, left := d.outage.back, most-time.Since(d.outage.since)
	d.outage.mu.Unlock()
	known := back != nil
	if !known {
		left = oneWasCut // a connection, and it may be all
	}
	select {
	case <-back:
		return true
	case <-time.After(left):
		return !known
	case <-giveUp:
		return false
	}
}

// Row is one row asked for.
type Row struct {
	row *sql.Row
	d   *DB
	err error
}

// Scan reads it: sql.ErrNoRows when there is none.
func (r *Row) Scan(into ...any) error {
	if r.err != nil {
		return r.err
	}
	return r.d.told(r.row.Scan(into...))
}
