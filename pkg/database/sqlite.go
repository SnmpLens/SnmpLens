package database

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// sqliteConnections is how many readers SQLite has at once. More would not make a writer
// faster: measured under three writers and two readers, sixteen connections ended the waits
// for one and made an insert slightly slower, since there is one writer whatever there is.
const sqliteConnections = 4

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
	pool, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)&_txlock=immediate")
	if err != nil {
		return nil, fmt.Errorf("open the database: %w", err)
	}
	pool.SetMaxOpenConns(sqliteConnections)
	pool.SetMaxIdleConns(sqliteConnections)
	return &DB{kind: SQLite, at: path, pool: pool}, nil
}

// sqliteConstraint is SQLITE_CONSTRAINT, the primary code every broken rule of the tables
// extends: a foreign key's is 787, whose low byte is this.
const sqliteConstraint = 19

var errNoFile = errors.New("this database is a server's, and copied with its own tools")

// Refused says that a write will be refused for ever, as it is: the row breaks a rule of the
// tables, or holds what a column cannot. It is read from the code the database gave and never
// from its words. Whatever else fails may pass the next time.
func Refused(err error) bool { return refused(err) || refusedByPostgres(err) }
