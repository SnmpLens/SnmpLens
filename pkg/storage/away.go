package storage

import (
	"errors"
	"log"
	"time"

	"SnmpLens/pkg/database"
)

// A server's database is another program, often on another computer, and is restarted now
// and then. An event that happens meanwhile waits for it. Past patience, waiting would only
// keep whoever tells of the next ones, the trap listener among them: each fails at once
// until the database answers again.

var patience = 10 * time.Second

const askAgain = time.Second

// ErrAway says that the database has not answered for a while.
var ErrAway = errors.New("the database does not answer")

// patiently does what may be done again as it is, waiting for a database that is away.
func (s *Storage) patiently(do func() error) error {
	if s.away.Load() {
		return ErrAway
	}
	until := time.Now().Add(patience)
	for wait := patience / 100; ; wait = min(2*wait, askAgain) {
		err := do()
		if !database.Away(err) {
			return err
		}
		if time.Now().After(until) || !s.pause(wait) {
			s.lost(err)
			return err
		}
	}
}

// pause waits, and says whether the storage is still open.
func (s *Storage) pause(d time.Duration) bool {
	select {
	case <-s.done:
		return false
	case <-time.After(d):
		return true
	}
}

// lost has the database asked whether it is back, until it is.
func (s *Storage) lost(why error) {
	if !s.away.CompareAndSwap(false, true) {
		return
	}
	log.Printf("storage: the database does not answer: %v", why)
	s.aside(func() {
		for s.pause(askAgain) {
			if _, err := s.db.Exec(`SELECT 1`); !database.Away(err) {
				s.away.Store(false)
				log.Print("storage: the database answers again")
				return
			}
		}
	})
}
