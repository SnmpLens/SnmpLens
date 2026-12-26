package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"

	"SnmpLens/pkg/logs"
)

// ErrHeld is a database another program works from.
var ErrHeld = errors.New("another server works from this database")

const (
	holdEvery  = 5 * time.Second
	holdAnswer = 10 * time.Second
)

// Hold makes this program the only one that works from a server's database, until release:
// two would ask every device twice, and send every alert twice. A file has the lock of its
// directory for that (pkg/dirlock).
//
// The database holds it for a connection, so a program that dies gives it back. One whose
// connection is cut takes it again as soon as it can; when another took it meanwhile, lost
// is called, once, and this one is to stop.
func (d *DB) Hold(lost func()) (release func(), err error) {
	if d.kind != Postgres {
		return func() {}, nil
	}
	c, err := d.hold(context.Background())
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if c != nil {
				let(c)
			}
		}()
		tick := time.NewTicker(holdEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			if c != nil {
				if holds(ctx, c) {
					continue
				}
				if ctx.Err() != nil {
					return
				}
				logs.Errorf("database: the connection that holds %s was cut", d.at)
				let(c)
			}
			switch c, err = d.hold(ctx); {
			case errors.Is(err, ErrHeld):
				logs.Warnf("database: %v", err)
				lost()
				return
			case err == nil:
				logs.Infof("database: %s is held again", d.at)
			}
		}
	}()
	return func() { stop(); <-done }, nil
}

const holdKey = `hashtext('snmplens.hold'), hashtext(current_schema())`

func (d *DB) hold(ctx context.Context) (*sql.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, holdAnswer)
	defer cancel()
	c, err := d.pool.Conn(ctx)
	if err != nil {
		return nil, err
	}
	var got bool
	if err = c.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(`+holdKey+`)`).Scan(&got); err == nil && !got {
		err = ErrHeld
	}
	if err != nil {
		let(c)
		return nil, err
	}
	return c, nil
}

// let ends a connection, and what it holds with it. Closed as any other, it would go back to
// the pool and hold on.
func let(c *sql.Conn) {
	_ = c.Raw(func(any) error { return driver.ErrBadConn })
	c.Close()
}

// holds says whether c still answers: what it holds goes with it.
func holds(ctx context.Context, c *sql.Conn) bool {
	ctx, cancel := context.WithTimeout(ctx, holdAnswer)
	defer cancel()
	var one int
	return c.QueryRowContext(ctx, `SELECT 1`).Scan(&one) == nil
}
