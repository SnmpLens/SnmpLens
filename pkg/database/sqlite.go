package database

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// sqliteConnections is how many readers SQLite has at once. More would not make a writer
// faster: measured under three writers and two readers, sixteen connections ended the waits
// for one and made an insert slightly slower, since there is one writer whatever there is.
const sqliteConnections = 4

// busyTimeout is how long a writer waits for its turn.
const busyTimeout = 5 * time.Second

func openSQLite(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("make the database's directory: %w", err)
	}
	// The pragmas travel in the address, and not in an Exec: they are a connection's, and
	// an Exec sets those of whichever one it is given. The others would have foreign_keys
	// off, so that a session deleted left its readings, and busy_timeout at 0.
	//
	// A transaction takes the right to write as it begins. One that reads first and writes
	// after is refused at once when another process wrote in between, whatever
	// busy_timeout says.
	pool, err := sql.Open("sqlite", fmt.Sprintf("%s?_pragma=busy_timeout(%d)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_txlock=immediate",
		path, busyTimeout.Milliseconds()))
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	pool.SetMaxOpenConns(sqliteConnections)
	pool.SetMaxIdleConns(sqliteConnections)
	// The first connection to a new file puts it in WAL. Of two programs that do so at once
	// one is refused on the spot, whatever busy_timeout says, since each has read the file
	// and would wait for the other. Anything else that is wrong is said by the first use.
	for giveUp := time.Now().Add(busyTimeout); says(pool.Ping(), sqliteBusy) && time.Now().Before(giveUp); {
		time.Sleep(5 * time.Millisecond)
	}
	return opened(SQLite, path, pool), nil
}

// The primary codes this reads, SQLITE_BUSY and SQLITE_CONSTRAINT. Every broken rule of the
// tables extends the second: a foreign key's is 787, whose low byte is this.
const (
	sqliteBusy       = 5
	sqliteConstraint = 19
)

var errNoFile = errors.New("this database is a server's, and copied with its own tools")

// Refused says that a write will be refused for ever, as it is: the row breaks a rule of the
// tables, or holds what a column cannot. It is read from the code the database gave and never
// from its words. Whatever else fails may pass the next time.
func Refused(err error) bool { return says(err, sqliteConstraint) || refusedByPostgres(err) }
