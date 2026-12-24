package storage

import (
	"database/sql"
	"encoding/json"
	"log"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
)

// *Storage must satisfy the dispatcher's queue contract; this fails the build
// rather than at runtime if a signature drifts.
var _ notify.Queue = (*Storage)(nil)

// Delivery is one queued attempt to hand an event to a sink.
type Delivery struct {
	ID        int64  `json:"id"`
	EventID   string `json:"eventId"`
	SinkID    string `json:"sinkId"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	Attempts  int    `json:"attempts"`
	NextTryAt string `json:"nextTryAt"`
	LastError string `json:"lastError,omitempty"`
	State     string `json:"state"` // pending | sent | dead, or held back: waiting | held | dropped (pace.go)
	CreatedAt string `json:"createdAt"`
	// Output is what the destination answered, a program printed.
	Output string `json:"output,omitempty"`
	// Event is the snapshot the sink will render. Stored inline so the
	// dispatcher never has to read the journal.
	Event events.Event `json:"event"`
}

// --- Sinks ---

// ListSinks returns every configured destination.
func (s *Storage) ListSinks() ([]notify.SinkConfig, error) {
	rows, err := s.db.Query(`SELECT id, name, kind, enabled, config FROM notify_sinks ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []notify.SinkConfig{}
	for rows.Next() {
		var cfg notify.SinkConfig
		var enabled int
		var raw string
		if err := rows.Scan(&cfg.ID, &cfg.Name, &cfg.Kind, &enabled, &raw); err != nil {
			return nil, err
		}
		cfg.Enabled = enabled == 1
		// The typed sub-config lives in the JSON blob so adding a sink kind
		// never needs a migration.
		json.Unmarshal([]byte(raw), &cfg)
		out = append(out, cfg)
	}
	return out, rows.Err()
}

// SaveSink inserts or updates a destination.
func (s *Storage) SaveSink(cfg notify.SinkConfig) (notify.SinkConfig, error) {
	if cfg.ID == "" {
		cfg.ID = generateUUID()
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return cfg, err
	}
	_, err = s.db.Exec(`
		INSERT INTO notify_sinks (id, name, kind, enabled, config) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, kind = excluded.kind,
			enabled = excluded.enabled, config = excluded.config`,
		cfg.ID, cfg.Name, cfg.Kind, boolToInt(cfg.Enabled), string(raw))
	return cfg, err
}

// DeleteSink removes a destination.
func (s *Storage) DeleteSink(id string) error {
	_, err := s.db.Exec(`DELETE FROM notify_sinks WHERE id = ?`, id)
	return err
}

// --- Routes ---

// ListRoutes returns every routing rule.
func (s *Storage) ListRoutes() ([]notify.Route, error) {
	pace := "pace"
	if !s.canPace {
		pace = "NULL"
	}
	rows, err := s.db.Query(`SELECT id, name, enabled, priority, stop, match, sink_ids, COALESCE(` + pace + `, '')
	                         FROM notify_routes ORDER BY priority, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []notify.Route{}
	for rows.Next() {
		var r notify.Route
		var enabled, stop int
		var matchJSON, sinkJSON, paceJSON string
		if err := rows.Scan(&r.ID, &r.Name, &enabled, &r.Priority, &stop, &matchJSON, &sinkJSON, &paceJSON); err != nil {
			return nil, err
		}
		r.Enabled = enabled == 1
		r.Stop = stop == 1
		json.Unmarshal([]byte(matchJSON), &r.Match)
		json.Unmarshal([]byte(sinkJSON), &r.SinkIDs)
		if paceJSON != "" {
			json.Unmarshal([]byte(paceJSON), &r.Pace)
		}
		if r.SinkIDs == nil {
			r.SinkIDs = []string{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveRoute inserts or updates a routing rule.
func (s *Storage) SaveRoute(r notify.Route) (notify.Route, error) {
	if r.ID == "" {
		r.ID = generateUUID()
	}
	matchJSON, err := json.Marshal(r.Match)
	if err != nil {
		return r, err
	}
	if r.SinkIDs == nil {
		r.SinkIDs = []string{}
	}
	sinkJSON, err := json.Marshal(r.SinkIDs)
	if err != nil {
		return r, err
	}
	_, err = s.db.Exec(`
		INSERT INTO notify_routes (id, name, enabled, priority, stop, match, sink_ids)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, enabled = excluded.enabled,
			priority = excluded.priority, stop = excluded.stop,
			match = excluded.match, sink_ids = excluded.sink_ids`,
		r.ID, r.Name, boolToInt(r.Enabled), r.Priority, boolToInt(r.Stop),
		string(matchJSON), string(sinkJSON))
	if err != nil || r.Pace.IsZero() && !s.canPace {
		return r, err
	}
	paceJSON := ""
	if !r.Pace.IsZero() {
		b, err := json.Marshal(r.Pace)
		if err != nil {
			return r, err
		}
		paceJSON = string(b)
	}
	_, err = s.db.Exec(`UPDATE notify_routes SET pace = ? WHERE id = ?`, paceJSON, r.ID)
	return r, err
}

// DeleteRoute removes a routing rule.
func (s *Storage) DeleteRoute(id string) error {
	_, err := s.db.Exec(`DELETE FROM notify_routes WHERE id = ?`, id)
	return err
}

// --- Outbox ---

// EnqueueDeliveries queues one event for each sink, in a single transaction.
//
// INSERT OR IGNORE, not plain INSERT: with a UNIQUE(event_id, sink_id) a replay
// would otherwise abort the whole publish — losing the EVENT, not merely the
// duplicate delivery.
func (s *Storage) EnqueueDeliveries(e events.Event, sinkIDs []string, subject, body string) error {
	return s.EnqueueRouted([]RoutedGroup{{Event: e, SinkIDs: sinkIDs, Subject: subject, Body: body}}, 0)
}

// DueSinks names the destinations something is due for. Part of notify.Queue.
func (s *Storage) DueSinks() ([]string, error) {
	rows, err := s.db.Query(`
		SELECT DISTINCT sink_id FROM notify_outbox
		WHERE state = 'pending' AND next_try_at <= ?`, rfc3339Now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DueDeliveries returns one destination's deliveries whose retry time has
// arrived, in the order they are to leave. Part of notify.Queue.
//
// The id settles a tie, and ties are the ordinary case: next_try_at holds whole
// seconds, and a linkDown and its linkUp are queued within one.
func (s *Storage) DueDeliveries(sinkID string, limit int) ([]notify.Queued, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`
		SELECT id, event_id, sink_id, event_json, subject, body, attempts, next_try_at,
		       COALESCE(last_error, ''), state, created_at, ''
		FROM notify_outbox
		WHERE state = 'pending' AND sink_id = ? AND next_try_at <= ?
		ORDER BY next_try_at, id LIMIT ?`, sinkID, rfc3339Now(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	rowsOut, err := scanDeliveries(rows)
	if err != nil {
		return nil, err
	}
	queued := make([]notify.Queued, 0, len(rowsOut))
	for _, d := range rowsOut {
		queued = append(queued, notify.Queued{
			ID:       d.ID,
			SinkID:   d.SinkID,
			Subject:  d.Subject,
			Body:     d.Body,
			Attempts: d.Attempts,
			Event:    d.Event,
		})
	}
	return queued, nil
}

// ListDeliveries returns the delivery log, newest first. state may be empty for
// all, or "pending"/"sent"/"dead"/"dropped", or "held" for what a rule holds
// back, for one reason or the other. A line of a message that left is not one:
// the message is.
func (s *Storage) ListDeliveries(state string, limit int) ([]Delivery, error) {
	if limit <= 0 {
		limit = 100
	}
	next := "next_try_at"
	if s.canPace {
		// What is gathered leaves with its group, which may leave sooner than it
		// was going to when this one joined it.
		next = `COALESCE(CASE WHEN state = 'held' THEN (SELECT closes_at FROM notify_windows w
		                 WHERE w.grp = notify_outbox.grp) END, next_try_at)`
	}
	output := "output"
	if !s.haveOutput {
		output = "NULL"
	}
	query := `SELECT id, event_id, sink_id, event_json, subject, body, attempts, ` + next + `,
	                 COALESCE(last_error, ''), state, created_at, COALESCE(` + output + `, '') FROM notify_outbox`
	args := []interface{}{}
	switch state {
	case "":
		query += ` WHERE state <> 'grouped'`
	case "held":
		query += ` WHERE state IN ('held', 'waiting')`
	default:
		query += ` WHERE state = ?`
		args = append(args, state)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanDeliveries(rows)
}

func scanDeliveries(rows *sql.Rows) ([]Delivery, error) {
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		var snapshot string
		if err := rows.Scan(&d.ID, &d.EventID, &d.SinkID, &snapshot, &d.Subject, &d.Body,
			&d.Attempts, &d.NextTryAt, &d.LastError, &d.State, &d.CreatedAt, &d.Output); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(snapshot), &d.Event)
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkSent closes deliveries successfully, in one write. Part of notify.Queue.
func (s *Storage) MarkSent(ids ...int64) error {
	if len(ids) == 0 {
		return nil
	}
	which, args := oneOf(ids)
	_, err := s.db.Exec(`UPDATE notify_outbox SET state = 'sent', last_error = NULL, attempts = attempts + 1 WHERE id IN `+which, args...)
	s.noteOutboxWrites(len(ids))
	return err
}

func oneOf(ids []int64) (list string, args []any) {
	for _, id := range ids {
		args = append(args, id)
	}
	return "(" + placeholders(len(ids)) + ")", args
}

// noteOutboxWrites trims delivered rows every so often.
//
// TrimOutbox existed, was documented as the retention policy, and had NO CALLER
// anywhere in the app — the event journal has a trimmer, the outbox had none.
// Measured: 30 threshold breaches through the real chain left 30 'sent' rows,
// each holding the complete event JSON plus the rendered subject and body,
// still there after every delivery succeeded.
//
// That is unbounded growth and a retention surface at once: the outbox holds
// the alert bodies of a REDACTING sink and a non-redacting one alike, in the
// clear, in a file the app has no other reason to keep growing.
//
// The cadence mirrors the event trimmer for the same reason: a DELETE on every
// delivery is work the delivery path does not need to do.
func (s *Storage) noteOutboxWrites(n int) {
	s.mu.Lock()
	before := s.outboxWrites
	s.outboxWrites += n
	shouldTrim := before/64 != s.outboxWrites/64
	s.mu.Unlock()
	if shouldTrim {
		if err := s.TrimOutbox(OutboxRetention); err != nil {
			log.Printf("storage: trimming the delivery outbox failed: %v", err)
		}
		if _, err := s.TrimDelivered(MaxDelivered); err != nil {
			log.Printf("storage: capping the delivered list failed: %v", err)
		}
		for _, state := range []string{"grouped", "dropped"} {
			if _, err := s.keepNewest(state, MaxDelivered); err != nil {
				log.Printf("storage: capping the %s deliveries failed: %v", state, err)
			}
		}
		if n, err := s.TrimDeadLetters(MaxDeadLetters); err != nil {
			log.Printf("storage: capping the dead-letter list failed: %v", err)
		} else if n > 0 {
			log.Printf("storage: discarded %d dead letters beyond the newest %d; "+
				"a destination has been failing long enough to fill the outbox", n, MaxDeadLetters)
		}
	}
}

// MarkFailed records a failure and schedules the next attempt, or gives up. A
// dead letter is kept, never deleted: it is the only way an operator learns
// that a notification never arrived. Part of notify.Queue.
func (s *Storage) MarkFailed(id int64, errMsg string, nextTry time.Time, dead bool) error {
	state := "pending"
	if dead {
		state = "dead"
	}
	_, err := s.db.Exec(`
		UPDATE notify_outbox
		SET attempts = attempts + 1, last_error = ?, next_try_at = ?, state = ?
		WHERE id = ?`,
		errMsg, nextTry.UTC().Format(time.RFC3339), state, id)
	// A failure is a write like any other, and this was the one write path
	// that did not say so. The trimmer therefore stopped exactly when the
	// outbox was growing fastest: a sink nothing can reach produces failures
	// and no MarkSent at all, so nothing ever ran retention again.
	s.noteOutboxWrites(1)
	return err
}

// FailDue records one failed attempt for everything due to a destination that
// cannot be reached, each row by the policy MarkFailed's caller applies to it,
// and says how many were given up. Part of notify.Queue.
func (s *Storage) FailDue(sinkID, errMsg string) (dead int, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now()
	due := now.UTC().Format(time.RFC3339)
	// The most tried first: a row moved up a step is then never met again.
	for tried := notify.MaxAttempts - 1; tried >= 0; tried-- {
		state, which := "pending", "attempts = ?"
		if tried == notify.MaxAttempts-1 {
			state, which = "dead", "attempts >= ?"
		}
		res, err := tx.Exec(`
			UPDATE notify_outbox
			SET attempts = attempts + 1, last_error = ?, next_try_at = ?, state = ?
			WHERE state = 'pending' AND sink_id = ? AND next_try_at <= ? AND `+which,
			errMsg, now.Add(notify.Backoff(tried+1)).UTC().Format(time.RFC3339), state, sinkID, due, tried)
		if err != nil {
			return 0, err
		}
		if state == "dead" {
			n, err := res.RowsAffected()
			if err != nil {
				return 0, err
			}
			dead = int(n)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.noteOutboxWrites(1)
	return dead, nil
}

// Discard removes deliveries that were not to be made. Part of notify.Queue.
func (s *Storage) Discard(ids ...int64) error {
	if len(ids) == 0 {
		return nil
	}
	which, args := oneOf(ids)
	_, err := s.db.Exec(`DELETE FROM notify_outbox WHERE id IN `+which, args...)
	return err
}

// KeepOutput keeps what a program printed with the delivery it was run for.
// Part of notify.Queue.
func (s *Storage) KeepOutput(id int64, output string) error {
	if !s.haveOutput {
		return nil
	}
	_, err := s.db.Exec(`UPDATE notify_outbox SET output = ? WHERE id = ?`, output, id)
	return err
}

func rfc3339Now() string { return time.Now().UTC().Format(time.RFC3339) }

// RetryDelivery puts a dead letter back in the queue with a clean slate.
//
// attempts is reset, and that is the whole point. A dead letter has spent all
// MaxAttempts, and Drain gives up when attempts+1 >= MaxAttempts — so leaving
// the count alone gave the retried delivery exactly ONE attempt with no backoff
// and no second try. Asking to retry something after fixing the relay means the
// normal policy applies to it again, not that it gets one more roll.
func (s *Storage) RetryDelivery(id int64) error {
	_, err := s.db.Exec(`
		UPDATE notify_outbox
		SET state = 'pending', next_try_at = ?, last_error = NULL, attempts = 0
		WHERE id = ?`, time.Now().UTC().Format(time.RFC3339), id)
	return err
}

// OutboxRetention is how long a DELIVERED row is kept.
//
// Long enough to answer "did the alert go out on Tuesday night?", short enough
// that the rendered bodies of every alert ever sent do not accumulate in
// monitoring.db forever. Pending and dead rows are not covered: a pending row
// is an alert still owed, and a dead letter is the only record that one was
// lost.
const OutboxRetention = 14 * 24 * time.Hour

// groupedFor is how long the lines of a message that left are kept.
const groupedFor = 24 * time.Hour

// MaxDelivered caps how many delivered rows are kept, whatever their age. Two
// weeks of alerts are a few hundred rows; two weeks of every trap of a network
// forwarded to another manager are millions, each with the notification in it.
const MaxDelivered = 20000

// MaxDeadLetters caps how many given-up deliveries are kept.
//
// Retention deliberately does not cover dead rows — a dead letter is the only
// record that a notification never arrived — and with nothing else bounding
// them that made the outbox the one table in the database with no ceiling at
// all. A trap flood routed to an unreachable collector produces one row per
// event per sink, each holding the complete event JSON plus the rendered
// subject and body, and every one of them ends up dead. That fills the disk,
// and a full disk takes the event journal, the monitoring history and the
// credential store with it.
//
// So the trade is explicit: the newest 5 000 are kept and older ones are
// discarded, with a log line saying so. Five thousand is far more than an
// operator will ever work through by hand, and the hundred-thousandth dead
// letter from one broken relay carries no information the first hundred did
// not. Losing the oldest few is a real loss; losing the database is a larger
// one.
//
// The right answer to the underlying situation is a circuit breaker that stops
// queueing for a destination that has been failing for hours. This is the
// ceiling, not that.
const MaxDeadLetters = 5000

// TrimDeadLetters keeps the newest keep dead rows and reports how many it
// removed.
//
// Ordered by id rather than created_at: id is AUTOINCREMENT, so it is the
// insertion order exactly, and created_at is a text timestamp several rows can
// share to the second.
func (s *Storage) TrimDeadLetters(keep int) (int64, error) { return s.keepNewest("dead", keep) }

// TrimDelivered keeps the newest keep delivered rows, as TrimDeadLetters does
// the dead ones.
func (s *Storage) TrimDelivered(keep int) (int64, error) { return s.keepNewest("sent", keep) }

// keepNewest is the ceiling on the rows of one state, which must be spelt out:
// a partial index is used for a condition the query states, not for a value
// bound to it.
func (s *Storage) keepNewest(state string, keep int) (int64, error) {
	if keep < 0 {
		keep = 0
	}
	res, err := s.db.Exec(`
		DELETE FROM notify_outbox
		WHERE state = '`+state+`'
		  AND id <= COALESCE(
		        (SELECT id FROM notify_outbox WHERE state = '`+state+`'
		          ORDER BY id DESC LIMIT 1 OFFSET ?), -1)`, keep)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// TrimOutbox drops delivered rows older than the retention window. Dead letters
// are not covered here — they have their own ceiling, MaxDeadLetters, because
// age is the wrong axis for a record the operator has not read yet.
func (s *Storage) TrimOutbox(keepSentFor time.Duration) error {
	cutoff := time.Now().Add(-keepSentFor).UTC().Format(time.RFC3339)
	if _, err := s.db.Exec(`DELETE FROM notify_outbox WHERE state IN ('sent', 'dropped') AND created_at < ?`, cutoff); err != nil {
		return err
	}
	// A line of a message that left is kept for a replay to find, and the
	// message says what it said.
	_, err := s.db.Exec(`DELETE FROM notify_outbox WHERE state = 'grouped' AND created_at < ?`,
		stamp(time.Now().Add(-min(keepSentFor, groupedFor))))
	return err
}
