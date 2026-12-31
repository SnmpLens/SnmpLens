package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
)

// RoutedGroup is one rendering, and the sinks it goes to.
//
// Routing produces one of these per group of destinations that share a rendered
// subject and body, which is what EnqueueDeliveries takes for a single event.
// This is the same thing for many events at once.
type RoutedGroup struct {
	Event   events.Event
	SinkIDs []string
	Subject string
	Body    string
	// What a rule that holds deliveries back needs to know (pace.go): the rule,
	// its pace, what it gathers this event with, and what the event says of
	// something that lasts.
	RouteID  string
	Pace     notify.Pace
	Group    string
	Incident notify.Incident
	// Over is set on an alert whose end was routed before it: two events a few
	// milliseconds apart can be handed over in the wrong order.
	Over bool
	// Ended are the incidents this event ends, whatever it is sent to: a rule
	// that asks for major alerts waits for an end that is only information.
	Ended []string
	// Withheld is the maintenance that kept it from being sent, one that a rule sends all
	// the same included: it is marked, and counted once.
	Withheld maintenance.Key
}

// RoutedThrough returns the seq routing has been carried through.
//
// Anything above it has been journalled but may not have had its deliveries
// written, so it is replayed at startup. Replay is safe to repeat because a
// delivery is UNIQUE(event_id, sink_id), and one that is there is left alone.
func (s *Storage) RoutedThrough() (int64, error) {
	var mark int64
	err := s.db.QueryRow(`SELECT routed_through_seq FROM notify_watermark WHERE id = 1`).Scan(&mark)
	if errors.Is(err, sql.ErrNoRows) {
		// The schema seeds this row, so an absent one means a database from
		// before the column existed, or one that has been replaced underneath
		// us. Seeding to the newest event is the conservative answer: it
		// replays nothing rather than replaying everything.
		return s.seedWatermark()
	}
	if err != nil {
		return 0, err
	}

	// A watermark above the newest event means the events table was replaced or
	// trimmed below it — the only signature of a swapped database. Trust the
	// events, not the number.
	var newest int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&newest); err != nil {
		return mark, nil
	}
	if mark > newest {
		if _, err := s.db.Exec(
			`UPDATE notify_watermark SET routed_through_seq = ? WHERE id = 1`, newest); err == nil {
			return newest, nil
		}
	}
	return mark, nil
}

func (s *Storage) seedWatermark() (int64, error) {
	var newest int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&newest); err != nil {
		return 0, err
	}
	_, err := s.db.Exec(`
		INSERT INTO notify_watermark (id, routed_through_seq) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET routed_through_seq = excluded.routed_through_seq`, newest)
	return newest, err
}

// EnqueueRouted writes many events' deliveries and moves the watermark, in ONE
// transaction.
//
// The two must be atomic together. A watermark written separately could commit
// while the deliveries did not, and the events it names would then never be
// replayed and never be delivered — the exact loss the watermark exists to
// prevent.
//
// The caller decides how many groups to pass. It should not be "all of them":
// SQLite serialises writers, so this transaction holds the write lock against
// the trap listener's InsertEvent for as long as it runs. Ten thousand rows was
// measured at 392 ms, and a replay of the full retention caps would be about
// 14 seconds — long enough for the busy timeout to expire and a trap to be lost
// while its INFORM is acknowledged.
func (s *Storage) EnqueueRouted(groups []RoutedGroup, watermark int64) error {
	return s.pace(func(tx *database.Tx) error {
		// Never backwards. A batch that finishes out of order — the flush covering
		// seq 100 committing after the one covering seq 120 — must not un-route what
		// the later one accounted for.
		if _, err := tx.Exec(`
			UPDATE notify_watermark SET routed_through_seq = ?
			WHERE id = 1 AND routed_through_seq < ?`, watermark, watermark); err != nil {
			return err
		}
		if len(groups) == 0 {
			return nil
		}
		stmt, err := tx.Prepare(`
			INSERT INTO notify_outbox (event_id, sink_id, event_json, subject, body, attempts, next_try_at, state, created_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, 'pending', ?) ON CONFLICT DO NOTHING`)
		if err != nil {
			return err
		}
		at := time.Now()
		now := stamp(at)
		p := newPacing(tx, at)
		for _, g := range groups {
			if err := p.end(g.Ended); err != nil {
				return err
			}
			if err := p.withhold(g); err != nil {
				return err
			}
			if len(g.SinkIDs) == 0 {
				continue
			}
			if g.Pace.Holds() {
				for _, sinkID := range g.SinkIDs {
					if err := p.enqueue(g, sinkID); err != nil {
						return err
					}
				}
				continue
			}
			snapshot, err := json.Marshal(g.Event)
			if err != nil {
				return fmt.Errorf("snapshot event %s: %w", g.Event.ID, err)
			}
			for _, sinkID := range g.SinkIDs {
				if _, err := stmt.Exec(g.Event.ID, sinkID, string(snapshot), g.Subject, g.Body, now, now); err != nil {
					return err
				}
			}
		}
		return p.flush()
	})
}

// EventsAfter returns journalled events above seq, oldest first, for replay.
func (s *Storage) EventsAfter(seq int64, limit int) ([]events.Event, error) {
	if limit <= 0 {
		limit = 500
	}
	rows, err := s.db.Query(`SELECT `+eventColumns+` FROM events WHERE seq > ? ORDER BY seq LIMIT ?`, seq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []events.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PoolWaits reports how long callers have spent waiting for the database,
// cumulatively since the process started (database.DB.Waits).
//
// This is worth surfacing because the wait is INVISIBLE otherwise: a caller that
// cannot get a connection simply blocks. Measured with all four of SQLite's held:
// InsertEvent blocked 748 ms and returned err=nil, with nothing in any log.
//
// The answer is not a bigger pool, for a file (database.sqliteConnections), nor a
// deadline on the trap insert: failing that loses the event and leaves an INFORM
// unacknowledged, which is worse than waiting. So the wait stays, and is reported
// instead.
func (s *Storage) PoolWaits() (count int64, waited time.Duration) { return s.db.Waits() }

// Conn is one connection of the database, for a test to occupy them.
func (s *Storage) Conn() (*sql.Conn, error) { return s.db.Conn(context.Background()) }
