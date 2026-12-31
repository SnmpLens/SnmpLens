package storage

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
)

// Deliveries a rule holds back (notify.Pace).
//
// They are rows of the outbox like the others, so that closing SnmpLens loses
// none, in states the dispatcher never reads:
//
//	waiting  an alert that can still end, looked at again at next_try_at
//	held     a line of a message that has not left, whose group is in grp
//	grouped  a line of a message that has: kept a day, for a replay to find
//	dropped  not to be sent, last_error saying why
//
// notify_windows has a row for each group being gathered. Groups and incidents
// are named by a hash: a destination that masks addresses must not find them in
// a column of its own delivery.

// Why a delivery was dropped, as last_error keeps it.
const (
	DroppedEnded  = "it ended before the wait was over"
	DroppedAcked  = "it was acknowledged before the wait was over"
	DroppedUntold = "it ends an alert that was not sent"
	DroppedNoSink = "the destination was switched off or deleted"
	DroppedMoved  = "the supervision that took over sends it"
)

// maxHeld is how many alerts one group keeps. A message lists two hundred; the
// ones past this are counted, or a storm of an hour would write a row for each
// of its million traps to be read again for a line saying how many they were.
const maxHeld = 2000

// opaque names something without saying what it is.
func opaque(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:12])
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// pace runs a transaction that holds alerts back or lets them go, one at a time: it reads
// how a group stands and writes what it becomes, and two together would each count without
// the other's. SQLite has one writer whatever is done; elsewhere the watermark's row is the
// turn, which routing is to move anyway.
func (s *Storage) pace(do func(*database.Tx) error) error {
	return s.db.In(func(tx *database.Tx) error {
		if tx.Kind() == database.Postgres {
			if _, err := tx.Exec(`SELECT 1 FROM notify_watermark WHERE id = 1 FOR UPDATE`); err != nil {
				return err
			}
		}
		return do(tx)
	})
}

// pacing is what one transaction holds back: a routed batch under a storm is
// fifty events of one group, whose statements are prepared once and whose
// window is written once.
type pacing struct {
	tx      *database.Tx
	now     time.Time
	stmts   map[string]*database.Stmt
	windows map[string]*window
	// withheld is how many events each maintenance kept from being sent.
	withheld map[maintenance.Key]int
}

// window is a group as notify_windows has it.
type window struct {
	sinkID, thread string
	closes         time.Time
	held, over     int
	every          int
	first          bool
	open, changed  bool
}

func newPacing(tx *database.Tx, now time.Time) *pacing {
	return &pacing{tx: tx, now: now, stmts: map[string]*database.Stmt{}, windows: map[string]*window{}, withheld: map[maintenance.Key]int{}}
}

// prepared is a statement of the transaction, which closes it when it ends.
func (p *pacing) prepared(query string) (*database.Stmt, error) {
	if st := p.stmts[query]; st != nil {
		return st, nil
	}
	st, err := p.tx.Prepare(query)
	if err == nil {
		p.stmts[query] = st
	}
	return st, err
}

func (p *pacing) exec(query string, args ...any) error {
	st, err := p.prepared(query)
	if err == nil {
		_, err = st.Exec(args...)
	}
	return err
}

// read scans one row, and says whether there was one.
func (p *pacing) read(query string, args []any, into ...any) (bool, error) {
	st, err := p.prepared(query)
	if err != nil {
		return false, err
	}
	err = st.QueryRow(args...).Scan(into...)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// end drops what was waiting to say that these incidents began.
func (p *pacing) end(keys []string) error {
	for _, k := range keys {
		if err := p.exec(`UPDATE notify_outbox SET state = 'dropped', last_error = ? WHERE incident = ? AND state = 'waiting'`,
			DroppedEnded, opaque(k)); err != nil {
			return err
		}
	}
	return nil
}

// withhold marks an event that a maintenance kept from being sent, and counts it in it. One
// that is marked was counted: it is routed again.
func (p *pacing) withhold(g RoutedGroup) error {
	if g.Withheld.Window == 0 {
		return nil
	}
	st, err := p.prepared(`UPDATE events SET withheld = TRUE WHERE id = ? AND NOT withheld`)
	if err != nil {
		return err
	}
	res, err := st.Exec(g.Event.ID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		p.withheld[maintenance.Key{Window: g.Withheld.Window, Start: g.Withheld.Start.UTC()}]++
	}
	return nil
}

// enqueue queues an event for one destination under a rule that may hold it
// back.
func (p *pacing) enqueue(g RoutedGroup, sinkID string) error {
	var last string
	there, err := p.read(`SELECT state FROM notify_outbox WHERE event_id = ? AND sink_id = ?`, []any{g.Event.ID, sinkID}, &last)
	if there || err != nil {
		return err // a replay: it must not be counted in its group again
	}
	row := pacedRow{event: g.Event, sinkID: sinkID, subject: g.Subject, body: g.Body,
		group: opaque(g.RouteID, sinkID, g.Group), pace: g.Pace}
	if g.Incident.Key != "" {
		row.incident = opaque(g.Incident.Key)
	}
	state, next, why := "", p.now, ""
	if g.Pace.WaitSec > 0 && row.incident != "" {
		switch {
		case g.Incident.Start && g.Over:
			state, why = "dropped", DroppedEnded
		case g.Incident.Start:
			state, next = "waiting", p.now.Add(time.Duration(g.Pace.WaitSec)*time.Second)
		default:
			if _, err := p.read(`SELECT state FROM notify_outbox WHERE incident = ? AND sink_id = ? ORDER BY id DESC LIMIT 1`,
				[]any{row.incident, sinkID}, &last); err != nil {
				return err
			}
			if last == "dropped" {
				state, why = "dropped", DroppedUntold
			}
		}
	}
	if state == "" {
		var thread string
		if state, next, thread, err = p.place(row); err != nil {
			return err
		}
		if state == "" {
			return nil // counted, and that is all
		}
		row.tie(thread)
	}
	return p.insert(row, state, next, why)
}

// pacedRow is a delivery on its way into the outbox.
type pacedRow struct {
	event           events.Event
	sinkID          string
	subject, body   string
	group, incident string
	pace            notify.Pace
}

// tie gives the first alert of a group what the message that follows it has, so
// that a mail client shows them together.
func (r *pacedRow) tie(thread string) {
	if r.event.CorrID == "" {
		r.event.CorrID = thread
	}
}

func (p *pacing) insert(r pacedRow, state string, next time.Time, why string) error {
	snapshot, err := json.Marshal(r.event)
	if err != nil {
		return err
	}
	pace := ""
	if state == "waiting" {
		b, err := json.Marshal(r.pace)
		if err != nil {
			return err
		}
		pace = string(b)
	}
	return p.exec(`
		INSERT INTO notify_outbox
			(event_id, sink_id, event_json, subject, body, attempts, next_try_at, state, created_at,
			 last_error, incident, grp, pace)
		VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		r.event.ID, r.sinkID, string(snapshot), r.subject, r.body, stamp(next), state, stamp(p.now),
		orNull(why), orNull(r.incident), r.group, pace)
}

// window is a group, closed when there is none open.
func (p *pacing) window(group string) (*window, error) {
	if w := p.windows[group]; w != nil {
		return w, nil
	}
	w := &window{}
	var closes string
	var err error
	if w.open, err = p.read(`SELECT closes_at, thread, held, over FROM notify_windows WHERE grp = ?`, []any{group},
		&closes, &w.thread, &w.held, &w.over); err != nil {
		return nil, err
	}
	if w.open {
		if w.closes, err = time.Parse(time.RFC3339, closes); err != nil {
			w.closes = p.now
		}
	}
	p.windows[group] = w
	return w, nil
}

// place says where a delivery that need not wait any more goes: out at once,
// thread tying it to the message that will follow it, or into its group. An
// empty state is a group that is full: the alert was counted.
func (p *pacing) place(r pacedRow) (state string, next time.Time, thread string, err error) {
	if r.pace.EverySec <= 0 {
		return "pending", p.now, "", nil
	}
	w, err := p.window(r.group)
	if err != nil {
		return "", p.now, "", err
	}
	w.changed = true
	w.sinkID, w.every, w.first = r.sinkID, r.pace.EverySec, r.pace.First
	if !w.open || w.held+w.over == 0 && !w.closes.After(p.now) {
		// Nothing left lately: this one opens the group.
		w.open, w.thread, w.held, w.over = true, generateUUID(), 0, 0
		w.closes = p.now.Add(time.Duration(w.every) * time.Second)
		if w.first {
			return "pending", p.now, w.thread, nil
		}
	}
	state = "held"
	if w.held >= maxHeld {
		state = ""
		w.over++
	} else {
		w.held++
	}
	if r.pace.Max > 0 && w.held+w.over >= r.pace.Max && w.closes.After(p.now) {
		w.closes = p.now
	}
	return state, w.closes, "", nil
}

// flush writes the windows the transaction changed.
func (p *pacing) flush() error {
	for k, n := range p.withheld {
		if err := p.exec(`UPDATE maintenance_runs SET held = held + ? WHERE maintenance = ? AND starts_at = ?`, n, k.Window, stamp(k.Start)); err != nil {
			return err
		}
	}
	for group, w := range p.windows {
		if !w.changed {
			continue
		}
		if err := p.exec(`
			INSERT INTO notify_windows (grp, sink_id, closes_at, thread, held, over, every_sec, first)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (grp) DO UPDATE SET sink_id = excluded.sink_id, closes_at = excluded.closes_at, thread = excluded.thread,
				held = excluded.held, over = excluded.over, every_sec = excluded.every_sec, first = excluded.first`,
			group, w.sinkID, stamp(w.closes), w.thread, w.held, w.over, w.every, boolToInt(w.first)); err != nil {
			return err
		}
	}
	return nil
}

// NextHold is when something held back must be looked at again, and whether
// anything is.
func (s *Storage) NextHold() (at time.Time, any bool, err error) {
	var next sql.NullString
	err = s.db.QueryRow(`
		SELECT MIN(at) FROM (
			SELECT MIN(next_try_at) AS at FROM notify_outbox WHERE state = 'waiting'
			UNION ALL
			SELECT MIN(closes_at) FROM notify_windows) AS due`).Scan(&next)
	if err != nil || !next.Valid {
		return time.Time{}, false, err
	}
	if at, err = time.Parse(time.RFC3339, next.String); err != nil {
		return time.Now(), true, nil
	}
	return at, true, nil
}

// waitedBatch bounds one transaction, which holds the write lock against the
// trap listener's insert.
const waitedBatch = 50

// waited is an alert whose wait is over.
type waited struct {
	id int64
	pacedRow
	acked bool
}

// Waited moves on the alerts whose wait is over and that did not end during it:
// dropped when they were acknowledged, else sent, or gathered if their rule
// gathers. It says whether there may be more.
func (s *Storage) Waited(now time.Time) (more bool, err error) {
	moved := 0
	err = s.pace(func(tx *database.Tx) error {
		list, err := waitIsOver(tx, now)
		if err != nil {
			return err
		}
		p := newPacing(tx, now)
		for _, d := range list {
			state, next, thread, why := "dropped", now, "", DroppedAcked
			if !d.acked {
				why = ""
				if state, next, thread, err = p.place(d.pacedRow); err != nil {
					return err
				}
				if state == "" {
					state = "grouped"
				}
			}
			d.tie(thread)
			snapshot, err := json.Marshal(d.event)
			if err != nil {
				return err
			}
			if err := p.exec(`UPDATE notify_outbox SET state = ?, next_try_at = ?, last_error = ?, event_json = ? WHERE id = ?`,
				state, stamp(next), orNull(why), string(snapshot), d.id); err != nil {
				return err
			}
		}
		moved = len(list)
		return p.flush()
	})
	if err != nil || moved == 0 {
		return false, err
	}
	s.noteOutboxWrites(moved)
	return moved == waitedBatch, nil
}

func waitIsOver(tx *database.Tx, now time.Time) ([]waited, error) {
	rows, err := tx.Query(`
		SELECT id, event_json, sink_id, COALESCE(grp, ''), COALESCE(incident, ''), COALESCE(pace, ''),
		       COALESCE((SELECT acked FROM events WHERE events.id = event_id), 0)
		FROM notify_outbox WHERE state = 'waiting' AND next_try_at <= ? ORDER BY next_try_at, id LIMIT ?`, stamp(now), waitedBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []waited
	for rows.Next() {
		var d waited
		var snapshot, pace string
		if err := rows.Scan(&d.id, &snapshot, &d.sinkID, &d.group, &d.incident, &pace, &d.acked); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(snapshot), &d.event)
		json.Unmarshal([]byte(pace), &d.pace)
		list = append(list, d)
	}
	return list, rows.Err()
}

// ForgetHeld drops everything held back: another supervision has a copy of it
// and will send it.
func (s *Storage) ForgetHeld(why string) error {
	return s.pace(func(tx *database.Tx) error {
		if _, err := tx.Exec(`UPDATE notify_outbox SET state = 'dropped', last_error = ? WHERE state IN ('waiting', 'held')`, why); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM notify_windows`)
		return err
	})
}

// Window is a group whose message is due.
type Window struct {
	Group, SinkID, Thread string
	// Events are the alerts it holds, in the order they came, masked if the
	// destination masks them. Over is how many more were only counted.
	Events []events.Event
	Over   int
	last   int64 // the last of them: what comes while the message is written waits
}

// DueWindow returns a group whose time has come, nil when there is none. One
// that gathered nothing is closed on the way.
func (s *Storage) DueWindow(now time.Time) (*Window, error) {
	if _, err := s.db.Exec(`DELETE FROM notify_windows WHERE closes_at <= ? AND held + over = 0`, stamp(now)); err != nil {
		return nil, err
	}
	var w Window
	err := s.db.QueryRow(`SELECT grp, sink_id, thread, over FROM notify_windows WHERE closes_at <= ? ORDER BY closes_at LIMIT 1`, stamp(now)).
		Scan(&w.Group, &w.SinkID, &w.Thread, &w.Over)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, event_json FROM notify_outbox WHERE state = 'held' AND grp = ? ORDER BY id`, w.Group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var snapshot string
		var e events.Event
		if err := rows.Scan(&w.last, &snapshot); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(snapshot), &e); err != nil {
			continue
		}
		w.Events = append(w.Events, e)
	}
	return &w, rows.Err()
}

// SendWindow lets a group go: as the one alert it holds, or as message, which
// stands for all of them.
func (s *Storage) SendWindow(w *Window, message *RoutedGroup, now time.Time) error {
	return s.closeWindow(w, now, func(tx *database.Tx) error {
		if message == nil {
			_, err := tx.Exec(`UPDATE notify_outbox SET state = 'pending', next_try_at = ? WHERE state = 'held' AND grp = ? AND id <= ?`,
				stamp(now), w.Group, w.last)
			return err
		}
		snapshot, err := json.Marshal(message.Event)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO notify_outbox (event_id, sink_id, event_json, subject, body, attempts, next_try_at, state, created_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, 'pending', ?)`,
			message.Event.ID, w.SinkID, string(snapshot), message.Subject, message.Body, stamp(now), stamp(now)); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE notify_outbox SET state = 'grouped', subject = '', body = '' WHERE state = 'held' AND grp = ? AND id <= ?`,
			w.Group, w.last)
		return err
	})
}

// DropWindow is a group with nowhere to go.
func (s *Storage) DropWindow(w *Window, why string, now time.Time) error {
	return s.closeWindow(w, now, func(tx *database.Tx) error {
		_, err := tx.Exec(`UPDATE notify_outbox SET state = 'dropped', last_error = ? WHERE state = 'held' AND grp = ? AND id <= ?`,
			why, w.Group, w.last)
		return err
	})
}

// closeWindow runs what becomes of a group's alerts and opens it again for its
// next period: a message has just left, and the next may not before that. A
// group whose first alert waits like the others opens with that alert instead.
func (s *Storage) closeWindow(w *Window, now time.Time, do func(*database.Tx) error) error {
	err := s.pace(func(tx *database.Tx) error {
		if err := do(tx); err != nil {
			return err
		}
		var left int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM notify_outbox WHERE state = 'held' AND grp = ?`, w.Group).Scan(&left); err != nil {
			return err
		}
		var over, every, first int
		if err := tx.QueryRow(`SELECT over, every_sec, first FROM notify_windows WHERE grp = ?`, w.Group).Scan(&over, &every, &first); err != nil {
			return err
		}
		if left == 0 && first == 0 {
			_, err := tx.Exec(`DELETE FROM notify_windows WHERE grp = ?`, w.Group)
			return err
		}
		_, err := tx.Exec(`UPDATE notify_windows SET held = ?, over = ?, closes_at = ? WHERE grp = ?`,
			left, max(over-w.Over, 0), stamp(now.Add(time.Duration(every)*time.Second)), w.Group)
		return err
	})
	if err != nil {
		return err
	}
	s.noteOutboxWrites(len(w.Events))
	return nil
}
