// Package storage is what a supervision keeps: its sessions and their readings, the journal
// of events, the notifications and where they go, the history of what was asked. It is
// written for SQLite and for PostgreSQL (pkg/database), a server's readings being laid out
// for their number (points_postgres.go).
package storage

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
)

// Storage is the monitoring database.
type Storage struct {
	db *database.DB
	// owns says that the database is opened, and closed, with it.
	owns bool
	// limits are how much of what comes by itself is kept.
	limits limits

	mu           sync.Mutex
	batch        []DataPoint
	flushing     sync.Mutex // held by whoever writes the batch, taken before mu
	batchTicker  *time.Ticker
	closeOnce    sync.Once
	working      sync.WaitGroup
	done         chan struct{}
	historySaves int // counts, to trim only now and then
	eventWrites  int
	outboxWrites int

	trimming atomic.Bool

	// weeks is a server's readings (points_postgres.go).
	weeks weeks
}

func generateUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Init opens the monitoring database kept in a file, made when it is not there.
func Init(path string) (*Storage, error) {
	db, err := database.Open(context.Background(), path)
	if err != nil {
		return nil, err
	}
	s, err := Open(db)
	if err != nil {
		db.Close()
		return nil, err
	}
	s.owns = true
	return s, nil
}

// Open is the monitoring part of a database, brought up to date. Close leaves db open.
func Open(db *database.DB) (*Storage, error) {
	if err := Part.Migrate(db); err != nil {
		return nil, err
	}
	s := &Storage{db: db, limits: limitsOf(db.Kind()), batchTicker: time.NewTicker(5 * time.Second), done: make(chan struct{})}
	if db.Kind() == database.Postgres {
		if err := s.openWeeks(); err != nil {
			return nil, err
		}
	}
	s.working.Go(func() {
		for {
			select {
			case <-s.batchTicker.C:
				s.flushBatch()
			case <-s.done:
				return
			}
		}
	})
	logs.Infof("Monitoring storage initialized: %s", db)
	return s, nil
}

// Close writes the readings that wait and closes the database it opened. A second call does
// nothing: whatever holds a storage may close it.
func (s *Storage) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.batchTicker.Stop()
		s.mu.Lock() // aside
		close(s.done)
		s.mu.Unlock()
		s.working.Wait() // nothing writes under a database being closed
		s.flushBatch()
		if s.owns {
			err = s.db.Close()
		}
	})
	return err
}

// patience is how long an event waits for a database that does not answer. Past it, waiting
// would only keep whoever tells of the next ones, the trap listener among them.
var patience = 10 * time.Second

// patiently does what may be done again as it is, waiting for a database that is away.
func (s *Storage) patiently(do func() error) error {
	for until := time.Now().Add(patience); ; {
		if err := do(); !database.Away(err) || time.Now().After(until) || !s.db.Wait(patience, s.done) {
			return err
		}
	}
}

// aside does something nobody waits for but Close, and nothing once it is closing.
func (s *Storage) aside(do func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
	default:
		s.working.Go(do)
	}
}

// orNull is a text a column holds nothing for when there is none.
func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// document is v as a column that holds a document takes it.
func document(v any) (string, error) {
	raw, err := json.Marshal(v)
	return database.JSON(raw), err
}

// instant is a time somebody else wrote, as a column that holds one takes it, or otherwise
// when there is none. SQLite's is a text and takes any; PostgreSQL's is a time, and a row
// would be lost over one that is not.
func (s *Storage) instant(at string, otherwise any) any {
	if at == "" {
		return otherwise
	}
	if s.db.Kind() == database.Postgres {
		if _, err := time.Parse(time.RFC3339, at); err != nil {
			return otherwise
		}
	}
	return at
}

// step is the start of the step a reading is in, in seconds since 1970, for steps of ?
// seconds, given twice.
func (s *Storage) step() string {
	return s.db.Pick("unixepoch(timestamp)", "floor(extract(epoch FROM timestamp))::bigint") + " / ? * ?"
}
