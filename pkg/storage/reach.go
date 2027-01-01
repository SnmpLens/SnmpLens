package storage

import (
	"cmp"
	"database/sql"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
)

// When each device answered (pkg/availability): what each session found of it.

const (
	reachColumns = `target, session_id, starts_at, ends_at, up, every, ended`
	reachValues  = `(?, ?, ?, ?, ?, ?, ?)`
	reachAtOnce  = 50
)

// SaveReach writes stretches, over what was written of those that are there.
func (s *Storage) SaveReach(list []availability.Stretch) error {
	for part := range slices.Chunk(list, flushPoints) {
		if err := s.db.In(func(tx *database.Tx) error { return saveReach(tx, part) }); err != nil {
			return err
		}
	}
	return nil
}

func saveReach(tx *database.Tx, list []availability.Stretch) error {
	// Together, one row may not be written twice by a statement.
	type one struct {
		target, session string
		from            int64
	}
	last := map[one]int{}
	for i, r := range list {
		last[one{r.Target, r.Session, r.From}] = i
	}
	if len(last) < len(list) {
		kept := make([]availability.Stretch, 0, len(last))
		for i, r := range list {
			if last[one{r.Target, r.Session, r.From}] == i {
				kept = append(kept, r)
			}
		}
		list = kept
	}
	for some := range slices.Chunk(list, reachAtOnce) {
		args := make([]any, 0, 7*len(some))
		for _, r := range some {
			args = append(args, r.Target, r.Session, r.From, r.To, r.Up, r.Every, r.Ended)
		}
		if _, err := tx.Exec(`INSERT INTO reach (`+reachColumns+`) VALUES `+reachValues+strings.Repeat(", "+reachValues, len(some)-1)+`
			ON CONFLICT (target, session_id, starts_at) DO UPDATE SET ends_at = excluded.ends_at, up = excluded.up, every = excluded.every, ended = excluded.ended`, args...); err != nil {
			return err
		}
	}
	return nil
}

func (s *Storage) reachWhere(where string, args ...any) ([]availability.Stretch, error) {
	rows, err := s.db.Query(`SELECT `+reachColumns+` FROM reach WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []availability.Stretch
	for rows.Next() {
		var r availability.Stretch
		if err := rows.Scan(&r.Target, &r.Session, &r.From, &r.To, &r.Up, &r.Every, &r.Ended); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReachSince is what was found of some devices since a moment, or of all when targets is nil.
func (s *Storage) ReachSince(from int64, targets []string) ([]availability.Stretch, error) {
	if targets == nil {
		return s.reachWhere(`ends_at >= ?`, from)
	}
	var out []availability.Stretch
	for some := range slices.Chunk(targets, 500) {
		args := make([]any, 0, len(some)+1)
		for _, t := range some {
			args = append(args, t)
		}
		list, err := s.reachWhere(`target IN (`+placeholders(len(some))+`) AND ends_at >= ?`, append(args, from)...)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// ReachBefore is the last thing found of a device before a moment, if there is any, and
// when it was first asked anything, 0 when it never was.
func (s *Storage) ReachBefore(target string, at int64) (last []availability.Stretch, first int64, err error) {
	if err = s.db.QueryRow(`SELECT COALESCE(MIN(starts_at), 0) FROM reach WHERE target = ?`, target).Scan(&first); err == nil {
		last, err = s.reachWhere(`target = ? AND ends_at < ? ORDER BY ends_at DESC LIMIT 1`, target, at)
	}
	return last, first, err
}

// forgetReach deletes what is past the time it is kept for.
func (s *Storage) forgetReach(now time.Time) error {
	_, err := s.db.Exec(`DELETE FROM reach WHERE ends_at < ?`, now.Add(-availability.Kept).UnixMilli())
	return err
}

// Unanswered is an event that said a device had stopped answering.
type Unanswered struct {
	At time.Time
	// Event is its ID while the journal has it, and Incident the incident it is in.
	Event    string
	Incident int64
}

// UnansweredSince are those of a device since a moment, oldest first: those the journal
// has, and those an incident kept.
func (s *Storage) UnansweredSince(target string, from time.Time) ([]Unanswered, error) {
	rows, err := s.db.Query(`
		SELECT e.ts AS at, e.id, e.id, COALESCE(e.incident, 0) FROM events e
			WHERE e.category = ? AND e.source = ? AND e.state = ? AND e.ts >= ?
		UNION ALL
		SELECT m.at AS at, m.event_id, '', m.incident FROM incident_events m
			JOIN incident_subjects x ON x.incident = m.incident AND x.subject = m.subject
			WHERE x.category = ? AND x.source = ? AND m.phase = 'begins' AND m.at >= ?`,
		events.CategoryReachability, target, events.StateOpen, stamp(from), events.CategoryReachability, target, stamp(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := map[string]int{}
	var out []Unanswered
	for rows.Next() {
		var u Unanswered
		var when, id string
		if err := rows.Scan(&when, &id, &u.Event, &u.Incident); err != nil {
			return nil, err
		}
		if u.At, err = time.Parse(time.RFC3339, when); err != nil {
			continue
		}
		if i, ok := at[id]; ok {
			out[i].Event, out[i].Incident = cmp.Or(out[i].Event, u.Event), cmp.Or(out[i].Incident, u.Incident)
			continue
		}
		at[id] = len(out)
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b Unanswered) int { return a.At.Compare(b.At) })
	return out, rows.Err()
}

// answeredSQL says whether a round had an answer of a device: what a device answers that has
// no such object is one (monitor.Reading.Answered).
const answeredSQL = `MAX(CASE WHEN error IS NULL OR error IN ('', 'noSuchObject', 'noSuchInstance', 'endOfMibView', 'no result returned') THEN 1 ELSE 0 END)`

// PastReach are the sessions whose readings are still to be gone through.
func (s *Storage) PastReach() (ids []string, err error) {
	rows, err := s.db.Query(`SELECT session_id FROM reach_past ORDER BY session_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FillReach goes through the readings a session had before SnmpLens kept when the devices
// answered, a day at a time, and writes what they say. going is asked between two days; what
// was left is done again from its beginning, which comes to the same.
func (s *Storage) FillReach(id string, going func() bool) error {
	var before, every int64
	var first, last sql.NullString
	if err := s.db.QueryRow(`SELECT before FROM reach_past WHERE session_id = ?`, id).Scan(&before); err != nil {
		return err
	}
	until := time.UnixMilli(before).UTC()
	if err := s.db.QueryRow(`SELECT COALESCE((SELECT interval_ms FROM sessions WHERE id = ?), 0),
		(SELECT MIN(timestamp) FROM data_points WHERE session_id = ?), (SELECT MAX(timestamp) FROM data_points WHERE session_id = ?)`, id, id, id).
		Scan(&every, &first, &last); err != nil {
		return err
	}
	if first.Valid && last.Valid {
		from, err := time.Parse(time.RFC3339, first.String)
		if err != nil {
			return err
		}
		if to, err := time.Parse(time.RFC3339, last.String); err == nil && to.Before(until) {
			until = to.Add(time.Second)
		}
		tr := new(availability.Tracker)
		for at := from.UTC(); at.Before(until); {
			if !going() {
				return nil
			}
			next := at.Truncate(24 * time.Hour).Add(24 * time.Hour)
			if next.After(until) {
				next = until
			}
			if err := s.pastRounds(id, at, next, every, tr); err != nil {
				return err
			}
			if err := s.SaveReach(tr.Take()); err != nil {
				return err
			}
			at = next
		}
	}
	_, err := s.db.Exec(`DELETE FROM reach_past WHERE session_id = ?`, id)
	return err
}

// pastRounds gives a tracker the rounds of a session over a time.
func (s *Storage) pastRounds(id string, from, to time.Time, every int64, tr *availability.Tracker) error {
	rows, err := s.db.Query(`SELECT timestamp, target, `+answeredSQL+` FROM data_points
		WHERE session_id = ? AND timestamp >= ? AND timestamp < ?
		  AND COALESCE(oid, '') NOT LIKE 'calc:%' AND COALESCE(error, '') NOT LIKE 'the credentials of this session%'
		GROUP BY timestamp, target ORDER BY timestamp`, id, s.edge(from), s.edge(to))
	if err != nil {
		return err
	}
	defer rows.Close()
	var at string
	round := map[string]bool{}
	tell := func() {
		if when, err := time.Parse(time.RFC3339, at); err == nil && len(round) > 0 {
			tr.Round(id, when.UnixMilli(), every, round)
		}
	}
	for rows.Next() {
		var when, target string
		var answered int
		if err := rows.Scan(&when, &target, &answered); err != nil {
			return err
		}
		if when != at {
			tell()
			at, round = when, map[string]bool{}
		}
		round[target] = answered > 0
	}
	tell()
	return rows.Err()
}

// edge is a moment to compare the time of a reading with. SQLite compares texts, and a
// fraction of a second comes before the Z of a time that has none.
func (s *Storage) edge(t time.Time) string {
	return strings.TrimSuffix(stamp(t), s.db.Pick("Z", ""))
}
