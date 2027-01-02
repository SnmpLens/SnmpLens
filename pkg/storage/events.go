package storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
)

// InsertEvent writes an event, its optional payload and its outbox rows in ONE
// transaction, synchronously.
//
// This is a deliberate divergence from QueueDataPoints, which buffers and
// flushes on a ticker: losing five seconds of chart samples in a crash is
// tolerable, losing five seconds of alerts between "the operator was notified"
// and "a row exists" destroys the audit trail. Data points batch. Events do not.
func (s *Storage) InsertEvent(e events.Event, payload string) (events.Event, error) {
	if err := events.Validate(e); err != nil {
		return e, err
	}
	if e.ID == "" {
		e.ID = generateUUID()
	}
	if e.Ts == "" {
		e.Ts = rfc3339Now()
	}
	if e.State == "" {
		e.State = events.StateOneshot
	}
	if e.Summary == "" {
		e.Summary = e.Kind
	}

	if _, err := time.Parse(time.RFC3339, e.Ts); err != nil {
		e.Ts = rfc3339Now() // whoever wrote it: what happened is not lost over when
	}
	params := "{}"
	if len(e.Params) > 0 {
		if doc, err := document(e.Params); err == nil {
			params = doc
		}
	}
	e.PayloadSize = len(payload)

	err := s.patiently(func() error { return s.insertEvent(&e, params, payload) })
	if err != nil {
		return e, err
	}
	s.noteEventWrite()
	return e, nil
}

func (s *Storage) insertEvent(e *events.Event, params, payload string) error {
	return s.db.In(func(tx *database.Tx) error {
		err := tx.QueryRow(`
			INSERT INTO events (id, ts, category, kind, severity, state, source, oid,
			                    session_id, session_name, dedup_key, corr_id,
			                    title_key, params, summary, value, payload_size, acked, maintenance)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO NOTHING RETURNING seq`,
			e.ID, e.Ts, e.Category, e.Kind, int(events.ParseSeverity(e.Severity)), e.State,
			orNull(e.Source), orNull(e.OID), orNull(e.SessionID), orNull(e.SessionName),
			orNull(e.DedupKey), orNull(e.CorrID),
			e.TitleKey, params, e.Summary, e.Value, e.PayloadSize, boolToInt(e.Acked), noneOf(e.Maintenance),
		).Scan(&e.Seq)
		if errors.Is(err, sql.ErrNoRows) {
			// It is there: the database went away as it was saying so.
			return tx.QueryRow(`SELECT seq FROM events WHERE id = ?`, e.ID).Scan(&e.Seq)
		}
		if err != nil {
			return fmt.Errorf("insert event: %w", err)
		}
		if payload == "" {
			return nil
		}
		if _, err := tx.Exec(`INSERT INTO event_payloads (event_id, body) VALUES (?, ?)
			ON CONFLICT (event_id) DO UPDATE SET body = excluded.body`, e.ID, payload); err != nil {
			return fmt.Errorf("insert event payload: %w", err)
		}
		return nil
	})
}

// noteEventWrite trims periodically rather than on every insert: the hot path
// stays a single INSERT, and the caps are soft by design.
func (s *Storage) noteEventWrite() {
	s.mu.Lock()
	s.eventWrites++
	shouldTrim := s.eventWrites%s.limits.trimEvery == 0
	s.mu.Unlock()
	if !shouldTrim {
		return
	}
	if s.db.Kind() == database.SQLite {
		s.TrimEvents()
		return
	}
	// Writers do not wait for each other there, and nobody need wait for this one.
	if s.trimming.CompareAndSwap(false, true) {
		s.aside(func() {
			defer s.trimming.Store(false)
			s.TrimEvents()
		})
	}
}

// TrimEvents enforces the per-category caps and drops orphaned payloads.
func (s *Storage) TrimEvents() {
	for category, keep := range s.limits.events {
		s.trimCategory(category, keep)
	}
	s.trimPayloads()
}

// trimCategory drops everything in a category older than its newest `keep`.
//
// The shape matters more than it looks. This used to be one statement,
//
//	DELETE FROM events WHERE category = ? AND seq NOT IN (
//	    SELECT seq FROM events WHERE category = ? ORDER BY seq DESC LIMIT ?)
//
// which EXPLAIN QUERY PLAN shows materialising a twenty-thousand-entry LIST
// SUBQUERY and a bloom filter on EVERY call — measured 80 ms for the trap
// category alone, and 130-330 ms for a whole trim.
//
// That cost lands on the CALLER's goroutine, and for a trap that caller is
// gosnmp's serial UDP receive loop: every millisecond here is a millisecond not
// reading the socket. Moving it to a background goroutine does not help and was
// measured making things worse — SQLite serialises writers, so InsertEvent just
// blocks on the write lock instead (mean 2.5 -> 8.5 ms, worst case 62 -> 335 ms).
//
// Finding the cutoff first turns the delete into an indexed RANGE over
// idx_ev_cat_seq(category, seq), which is what that index is for.
func (s *Storage) trimCategory(category string, keep int) {
	var cutoff int64
	err := s.db.QueryRow(`
		SELECT seq FROM events WHERE category = ?
		ORDER BY seq DESC LIMIT 1 OFFSET ?`, category, keep-1).Scan(&cutoff)
	if errors.Is(err, sql.ErrNoRows) {
		return // fewer rows than the cap: nothing to do
	}
	if err != nil {
		return
	}

	// The payloads first, while their events still name them: deleting the
	// events first would turn every one of these into an orphan for the sweep
	// below to find the expensive way.
	if _, err := s.db.Exec(`
		DELETE FROM event_payloads WHERE event_id IN (
			SELECT id FROM events WHERE category = ? AND seq < ? AND payload_size > 0)`,
		category, cutoff); err != nil {
		return
	}
	s.db.Exec(`DELETE FROM events WHERE category = ? AND seq < ?`, category, cutoff)
}

// trimPayloads enforces the payload cap and reaps anything orphaned.
//
// Explicit reaping: there is no CASCADE, because deletion must not depend on a
// connection-scoped pragma.
func (s *Storage) trimPayloads() {
	var cutoff int64
	err := s.db.QueryRow(`
		SELECT seq FROM events WHERE payload_size > 0
		ORDER BY seq DESC LIMIT 1 OFFSET ?`, s.limits.payloads-1).Scan(&cutoff)
	if err == nil {
		s.db.Exec(`
			DELETE FROM event_payloads WHERE event_id IN (
				SELECT id FROM events WHERE payload_size > 0 AND seq < ?)`, cutoff)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return
	}

	// NOT EXISTS rather than NOT IN: events.id is UNIQUE, so this is one index
	// lookup per payload row. NOT IN materialised every id in the journal —
	// seventy thousand of them — to check at most a couple of thousand rows,
	// and planned as a full SCAN of events.
	s.db.Exec(`
		DELETE FROM event_payloads WHERE NOT EXISTS (
			SELECT 1 FROM events WHERE events.id = event_payloads.event_id)`)
}

// eventWhere turns a filter into a WHERE fragment plus its arguments.
func (s *Storage) eventWhere(f events.Filter) (string, []any) {
	var clauses []string
	var args []any

	// A single category is an index search on idx_ev_cat_seq. An IN() over
	// several plans as a search PLUS a temp b-tree sort of the whole match set,
	// so emit no predicate at all when every category is selected.
	if len(f.Categories) == 1 {
		clauses = append(clauses, "category = ?")
		args = append(args, f.Categories[0])
	} else if len(f.Categories) > 1 && len(f.Categories) < len(s.limits.events) {
		clauses = append(clauses, "category IN ("+placeholders(len(f.Categories))+")")
		for _, c := range f.Categories {
			args = append(args, c)
		}
	}
	if len(f.Kinds) > 0 {
		clauses = append(clauses, "kind IN ("+placeholders(len(f.Kinds))+")")
		for _, k := range f.Kinds {
			args = append(args, k)
		}
	}
	if f.MinSeverity != "" {
		clauses = append(clauses, "severity >= ?")
		args = append(args, int(events.ParseSeverity(f.MinSeverity)))
	}
	if f.Source != "" {
		clauses = append(clauses, s.db.Like("source"))
		args = append(args, "%"+f.Source+"%")
	}
	if len(f.Sources) > 0 || len(f.TrapSources) > 0 {
		var either []string
		if len(f.Sources) > 0 {
			either = append(either, "source IN ("+placeholders(len(f.Sources))+")")
			for _, from := range f.Sources {
				args = append(args, from)
			}
		}
		if len(f.TrapSources) > 0 {
			either = append(either, "(category = ? AND source IN ("+placeholders(len(f.TrapSources))+"))")
			args = append(args, events.CategoryTrap)
			for _, from := range f.TrapSources {
				args = append(args, from)
			}
		}
		clauses = append(clauses, "("+strings.Join(either, " OR ")+")")
	}
	if f.OID != "" {
		clauses = append(clauses, s.db.Like("oid"))
		args = append(args, f.OID+"%")
	}
	if under := strings.Trim(f.Under, "."); under != "" {
		// A trap's OID is kept as gosnmp writes it, with a leading dot; a
		// reading's is not.
		clauses = append(clauses, "(ltrim(oid, '.') = ? OR "+s.db.Like("ltrim(oid, '.')")+")")
		args = append(args, under, under+".%")
	}
	if f.SessionID != "" {
		clauses = append(clauses, "session_id = ?")
		args = append(args, f.SessionID)
	}
	if f.From != "" {
		clauses = append(clauses, "ts >= ?")
		args = append(args, f.From)
	}
	if f.To != "" {
		clauses = append(clauses, "ts <= ?")
		args = append(args, f.To)
	}
	if f.Search != "" {
		clauses = append(clauses, "("+s.db.Like("summary")+" OR "+s.db.Like("source")+" OR "+s.db.Like("oid")+")")
		like := "%" + f.Search + "%"
		args = append(args, like, like, like)
	}
	if f.UnackedOnly {
		clauses = append(clauses, "acked = 0")
	}
	if f.TakenBy != "" {
		clauses = append(clauses, "taken_by = ?")
		args = append(args, f.TakenBy)
	}
	if f.Untaken {
		clauses = append(clauses, "taken_by IS NULL")
	}
	if f.Incident > 0 {
		clauses = append(clauses, "incident = ?")
		args = append(args, f.Incident)
	}
	if f.Maintenance > 0 {
		clauses = append(clauses, "maintenance = ? AND withheld")
		args = append(args, f.Maintenance)
	}
	if len(f.IDs) > 0 {
		clauses = append(clauses, "id IN ("+placeholders(len(f.IDs))+")")
		for _, id := range f.IDs {
			args = append(args, id)
		}
	}

	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// noneOf is a number as a column that may hold none takes it.
func noneOf(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CountSince is how many events of a category there have been since a moment, as many as
// most: past that, how many matters to nobody.
func (s *Storage) CountSince(category string, since time.Time, most int) (int, error) {
	// From the newest back, so that what is read is what is counted, whatever the journal
	// holds.
	rows, err := s.db.Query(`SELECT ts FROM events WHERE category = ? ORDER BY seq DESC LIMIT ?`, category, most)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var ts string
		if err := rows.Scan(&ts); err != nil {
			return n, err
		}
		if at, err := time.Parse(time.RFC3339, ts); err != nil || at.Before(since) {
			break
		}
		n++
	}
	return n, rows.Err()
}

// QueryEvents returns one page, newest first, using keyset pagination.
//
// Keyset rather than OFFSET: the journal is written to while it is being read,
// so an OFFSET page would skip or repeat rows as new events arrive.
func (s *Storage) QueryEvents(f events.Filter) (events.Page, error) {
	page := events.Page{Items: []events.Event{}}

	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}

	where, args := s.eventWhere(f)

	if err := s.db.QueryRow(`SELECT COUNT(*) FROM events`+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}

	query := `SELECT ` + eventColumns + ` FROM events` + where
	pageArgs := append([]interface{}{}, args...)
	if f.BeforeSeq > 0 {
		if where == "" {
			query += " WHERE seq < ?"
		} else {
			query += " AND seq < ?"
		}
		pageArgs = append(pageArgs, f.BeforeSeq)
	}
	query += " ORDER BY seq DESC LIMIT ?"
	pageArgs = append(pageArgs, limit)

	rows, err := s.db.Query(query, pageArgs...)
	if err != nil {
		return page, err
	}
	defer rows.Close()

	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, e)
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	if len(page.Items) == limit {
		page.NextCursor = page.Items[len(page.Items)-1].Seq
	}
	return page, nil
}

// eventColumns are those scanEvent reads.
const eventColumns = `seq, id, ts, category, kind, severity, state, source, oid,
	session_id, session_name, dedup_key, corr_id, title_key, params, summary, value, payload_size, acked,
	acked_by, acked_at, taken_by, taken_at, incident, maintenance, withheld`

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanEvent(rows rowScanner) (events.Event, error) {
	var e events.Event
	var sev, acked int
	var source, oid, sessionID, sessionName, dedupKey, corrID sql.NullString
	var ackedBy, ackedAt, takenBy, takenAt sql.NullString
	var incident, maintenance sql.NullInt64
	var params string

	if err := rows.Scan(&e.Seq, &e.ID, &e.Ts, &e.Category, &e.Kind, &sev, &e.State,
		&source, &oid, &sessionID, &sessionName, &dedupKey, &corrID, &e.TitleKey,
		&params, &e.Summary, &e.Value, &e.PayloadSize, &acked, &ackedBy, &ackedAt, &takenBy, &takenAt, &incident, &maintenance, &e.Withheld); err != nil {
		return e, err
	}

	e.Severity = events.Severity(sev).String()
	e.Acked = acked == 1
	e.AckedBy, e.AckedAt, e.TakenBy, e.TakenAt = ackedBy.String, ackedAt.String, takenBy.String, takenAt.String
	e.Incident, e.Maintenance = incident.Int64, maintenance.Int64
	e.Source = source.String
	e.OID = oid.String
	e.SessionID = sessionID.String
	e.SessionName = sessionName.String
	e.DedupKey = dedupKey.String
	e.CorrID = corrID.String
	if params != "" && params != "{}" {
		json.Unmarshal([]byte(params), &e.Params)
	}
	return e, nil
}

// EventPayload returns the bulk detail of one event, loaded only on demand.
func (s *Storage) EventPayload(id string) (string, error) {
	var body string
	err := s.db.QueryRow(`SELECT body FROM event_payloads WHERE event_id = ?`, id).Scan(&body)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return body, err
}

// EventCounts feeds the unacknowledged badge without fetching rows: over what a
// filter keeps.
func (s *Storage) EventCounts(f events.Filter) (events.Counts, error) {
	counts := events.Counts{
		UnackedBySev:    map[string]int{},
		UnackedByCatego: map[string]int{},
	}
	f.UnackedOnly = true
	where, args := s.eventWhere(f)
	rows, err := s.db.Query(`SELECT category, severity, COUNT(*) FROM events`+where+` GROUP BY category, severity`, args...)
	if err != nil {
		return counts, err
	}
	defer rows.Close()
	for rows.Next() {
		var category string
		var sev, n int
		if err := rows.Scan(&category, &sev, &n); err != nil {
			return counts, err
		}
		counts.Unacked += n
		counts.UnackedByCatego[category] += n
		counts.UnackedBySev[events.Severity(sev).String()] += n
	}
	return counts, rows.Err()
}

// AckEvents marks events as acknowledged so they stop counting towards the badge.
func (s *Storage) AckEvents(ids []string) error {
	return s.eachOf(ids, `UPDATE events SET acked = 1 WHERE id = ?`)
}

// AckAllEvents acknowledges everything matching a filter — the "clear the badge"
// action, which must not require paging through thousands of rows. by is who
// does, "" where one person has the application to themselves; one acknowledged
// already stays whoever's it was.
func (s *Storage) AckAllEvents(f events.Filter, by string) error {
	f.UnackedOnly = true
	where, args := s.eventWhere(f)
	set := `acked = 1`
	if by != "" {
		set, args = `acked = 1, acked_by = ?, acked_at = ?`, append([]any{by, rfc3339Now()}, args...)
	}
	_, err := s.db.Exec(`UPDATE events SET `+set+where, args...)
	return err
}

// TakeEvents writes who sees to what matches a filter, or that nobody does, and gives
// how many that was.
func (s *Storage) TakeEvents(f events.Filter, by string) (int, error) {
	where, args := s.eventWhere(f)
	var who, at any
	if by != "" {
		who, at = by, rfc3339Now()
	}
	r, err := s.db.Exec(`UPDATE events SET taken_by = ?, taken_at = ?`+where, append([]any{who, at}, args...)...)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	return int(n), err
}

// DeleteEvents removes events and their payloads.
func (s *Storage) DeleteEvents(ids []string) error {
	if err := s.eachOf(ids, `DELETE FROM events WHERE id = ?`); err != nil {
		return err
	}
	return s.eachOf(ids, `DELETE FROM event_payloads WHERE event_id = ?`)
}

// ClearEvents empties the journal entirely.
func (s *Storage) ClearEvents() error {
	if _, err := s.db.Exec(`DELETE FROM events`); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM event_payloads`)
	return err
}

// --- Episode state (restart-safe dwell tracking) ---

// Episode is an in-progress threshold or reachability breach.
type Episode struct {
	DedupKey  string `json:"dedupKey"`
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	Target    string `json:"target"`
	OID       string `json:"oid"`
	FirstSeen string `json:"firstSeen"`
	FiredAt   string `json:"firedAt"`
	CorrID    string `json:"corrId"`
}

// LoadEpisodes returns every open episode, so a restart resumes them instead of
// re-raising an incident that was already reported.
func (s *Storage) LoadEpisodes() ([]Episode, error) {
	rows, err := s.db.Query(`SELECT dedup_key, kind, COALESCE(session_id, ''), target,
		COALESCE(oid, ''), first_seen, fired_at, COALESCE(corr_id, '') FROM event_episodes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	episodes := []Episode{}
	for rows.Next() {
		var e Episode
		var firedAt sql.NullString
		if err := rows.Scan(&e.DedupKey, &e.Kind, &e.SessionID, &e.Target, &e.OID,
			&e.FirstSeen, &firedAt, &e.CorrID); err != nil {
			return nil, err
		}
		e.FiredAt = firedAt.String
		episodes = append(episodes, e)
	}
	return episodes, rows.Err()
}

// SaveEpisode records or updates an in-progress breach.
func (s *Storage) SaveEpisode(e Episode) error {
	_, err := s.db.Exec(`
		INSERT INTO event_episodes (dedup_key, kind, session_id, target, oid, first_seen, fired_at, corr_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (dedup_key) DO UPDATE SET kind = excluded.kind, session_id = excluded.session_id, target = excluded.target,
			oid = excluded.oid, first_seen = excluded.first_seen, fired_at = excluded.fired_at, corr_id = excluded.corr_id`,
		e.DedupKey, e.Kind, orNull(e.SessionID), e.Target, orNull(e.OID),
		s.instant(e.FirstSeen, rfc3339Now()), s.instant(e.FiredAt, nil), orNull(e.CorrID))
	return err
}

// DeleteEpisode closes an episode.
func (s *Storage) DeleteEpisode(dedupKey string) error {
	_, err := s.db.Exec(`DELETE FROM event_episodes WHERE dedup_key = ?`, dedupKey)
	return err
}
