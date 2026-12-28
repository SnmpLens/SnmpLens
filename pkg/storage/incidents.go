package storage

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// The incidents (pkg/incidents), beside the journal and not in it: of an event the journal
// only knows which one it is in.

// Joining is an event about to come into an incident, and what it is about.
type Joining struct {
	Event   events.Event
	Subject incidents.Subject
}

// The members kept of what came by itself: the first ones and the last ones. The others are
// counted, or a device that sends the same trap for days would fill the database.
const (
	firstMembers = 100
	lastMembers  = 400
	spareMembers = 100 // how many more there are before they are taken out
)

const incidentColumns = `i.number, i.title, i.device, i.severity, i.status, i.assignee, i.follows, i.opened_at, i.opened_by,
	i.first_at, i.last_at, i.events, i.touched_at, i.ended_at, i.resolution, i.previous,
	(SELECT MAX(n.number) FROM incidents n WHERE n.previous = i.number),
	(SELECT CASE WHEN SUM(CASE WHEN x.phase = 'begins' THEN 1 ELSE 0 END) = 0 THEN MAX(CASE WHEN x.phase = 'ends' THEN x.phase_at END) END
		FROM incident_subjects x WHERE x.incident = i.number)`

func scanIncident(row rowScanner) (incidents.Incident, error) {
	var i incidents.Incident
	var severity int
	var first, last, ended, recovered sql.NullString
	var previous, next sql.NullInt64
	err := row.Scan(&i.Number, &i.Title, &i.Device, &severity, &i.Status, &i.Assignee, &i.Follows, &i.OpenedAt, &i.OpenedBy,
		&first, &last, &i.Events, &i.TouchedAt, &ended, &i.Resolution, &previous, &next, &recovered)
	i.Severity = events.Severity(severity).String()
	i.FirstAt, i.LastAt, i.EndedAt, i.RecoveredAt = first.String, last.String, ended.String, recovered.String
	i.Previous, i.Next = previous.Int64, next.Int64
	return i, err
}

// incidentWhere turns a filter into a WHERE fragment and its arguments. subjects are what
// the events of f.Like are about.
func (s *Storage) incidentWhere(f incidents.Filter, subjects []string) (string, []any) {
	var clauses []string
	var args []any
	add := func(clause string, values ...any) {
		clauses, args = append(clauses, clause), append(args, values...)
	}
	in := func(column string, list []string) string {
		if len(list) == 0 {
			return "1 = 0" // PostgreSQL has no empty list
		}
		for _, v := range list {
			args = append(args, v)
		}
		return column + " IN (" + placeholders(len(list)) + ")"
	}
	if len(f.Statuses) > 0 {
		clauses = append(clauses, in("i.status", f.Statuses))
	}
	if f.MinSeverity != "" {
		add("i.severity >= ?", int(events.ParseSeverity(f.MinSeverity)))
	}
	if f.Assignee != "" {
		add("i.assignee = ?", f.Assignee)
	}
	if f.Unassigned {
		add("i.assignee = ''")
	}
	if f.Device != "" {
		add("(i.device = ? OR EXISTS (SELECT 1 FROM incident_subjects x WHERE x.incident = i.number AND x.source = ?))", f.Device, f.Device)
	}
	if f.Category != "" {
		add("EXISTS (SELECT 1 FROM incident_subjects x WHERE x.incident = i.number AND x.category = ?)", f.Category)
	}
	if len(f.Numbers) > 0 {
		clauses = append(clauses, "i.number IN ("+placeholders(len(f.Numbers))+")")
		for _, n := range f.Numbers {
			args = append(args, n)
		}
	}
	if len(f.Like) > 0 {
		clauses = append(clauses, "EXISTS (SELECT 1 FROM incident_subjects x WHERE x.incident = i.number AND "+in("x.subject", subjects)+")")
	}
	if search := strings.TrimSpace(f.Search); search != "" {
		like := "%" + search + "%"
		either := []string{s.db.Like("i.title"), s.db.Like("i.device"), s.db.Like("i.resolution"), s.db.Like("i.assignee"),
			"EXISTS (SELECT 1 FROM incident_entries y WHERE y.incident = i.number AND " + s.db.Like("y.said") + ")"}
		args = append(args, like, like, like, like, like)
		if n, err := strconv.ParseInt(strings.TrimPrefix(search, "#"), 10, 64); err == nil {
			either, args = append(either, "i.number = ?"), append(args, n)
		}
		if len(f.Labelled) > 0 {
			either = append(either, in("i.device", f.Labelled))
		}
		clauses = append(clauses, "("+strings.Join(either, " OR ")+")")
	}
	if f.Within {
		// Of their devices and of no other: what an incident says of one is written beside
		// what it says of the rest.
		all := slices.Compact(slices.Sorted(slices.Values(slices.Concat(f.Sources, f.TrapSources))))
		clauses = append(clauses, "(i.device = '' OR "+in("i.device", all)+")",
			"(i.device <> '' OR EXISTS (SELECT 1 FROM incident_subjects x WHERE x.incident = i.number))")
		theirs := in("x.source", f.Sources)
		args = append(args, events.CategoryTrap)
		clauses = append(clauses, "NOT EXISTS (SELECT 1 FROM incident_subjects x WHERE x.incident = i.number AND NOT ("+
			theirs+" OR (x.category = ? AND "+in("x.source", f.TrapSources)+")))")
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// QueryIncidents gives those a filter keeps, the last opened first.
func (s *Storage) QueryIncidents(f incidents.Filter, subjects []string) (incidents.Page, error) {
	page := incidents.Page{Items: []incidents.Incident{}, Counts: map[string]int{}}
	limit := min(cmp.Or(max(f.Limit, 0), 200), 500)

	whatever := f
	whatever.Statuses = nil
	where, args := s.incidentWhere(whatever, subjects)
	rows, err := s.db.Query(`SELECT i.status, COUNT(*) FROM incidents i`+where+` GROUP BY i.status`, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return page, err
		}
		page.Counts[status] = n
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	rows.Close()

	where, args = s.incidentWhere(f, subjects)
	if f.Before > 0 {
		where += map[bool]string{true: " WHERE ", false: " AND "}[where == ""] + "i.number < ?"
		args = append(args, f.Before)
	}
	list, err := s.db.Query(`SELECT `+incidentColumns+` FROM incidents i`+where+` ORDER BY i.number DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return page, err
	}
	defer list.Close()
	for list.Next() {
		i, err := scanIncident(list)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, i)
	}
	if len(page.Items) > limit {
		page.Items, page.More = page.Items[:limit], true
	}
	return page, list.Err()
}

// Incident gives one with all that is in it. incidents.ErrGone when there is none.
func (s *Storage) Incident(number int64) (incidents.Detail, error) {
	d := incidents.Detail{Members: []incidents.Member{}, Entries: []incidents.Entry{}}
	var err error
	if d.Incident, err = incidentOf(s.db, number); err != nil {
		return d, err
	}
	rows, err := s.db.Query(`
		SELECT m.event, m.seq, m.subject, m.phase, m.by_itself, m.added_by, e.id IS NULL
		FROM incident_events m LEFT JOIN events e ON e.id = m.event_id
		WHERE m.incident = ? ORDER BY m.seq`, number)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var m incidents.Member
		var doc string
		var seq int64
		if err := rows.Scan(&doc, &seq, &m.Subject, &m.Phase, &m.ByItself, &m.By, &m.Gone); err != nil {
			return d, err
		}
		if err := json.Unmarshal([]byte(doc), &m.Event); err != nil {
			return d, err
		}
		m.Event.Seq, m.Event.Incident = seq, number
		d.Members = append(d.Members, m)
	}
	if err := rows.Err(); err != nil {
		return d, err
	}
	entries, err := s.db.Query(`SELECT id, at, by_whom, did, was, became, said FROM incident_entries WHERE incident = ? ORDER BY id`, number)
	if err != nil {
		return d, err
	}
	defer entries.Close()
	for entries.Next() {
		var e incidents.Entry
		if err := entries.Scan(&e.ID, &e.At, &e.By, &e.Did, &e.Was, &e.Is, &e.Text); err != nil {
			return d, err
		}
		d.Entries = append(d.Entries, e)
	}
	return d, entries.Err()
}

func incidentOf(q database.Querier, number int64) (incidents.Incident, error) {
	i, err := scanIncident(q.QueryRow(`SELECT `+incidentColumns+` FROM incidents i WHERE i.number = ?`, number))
	if errors.Is(err, sql.ErrNoRows) {
		return i, incidents.ErrGone
	}
	return i, err
}

// EventsOf are certain events of the journal, oldest first, those it still has.
func (s *Storage) EventsOf(ids []string) ([]events.Event, error) {
	var out []events.Event
	for some := range slices.Chunk(ids, 500) {
		args := make([]any, len(some))
		for i, id := range some {
			args[i] = id
		}
		list, err := s.eventsWhere(`id IN (`+placeholders(len(some))+`)`, args...)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	slices.SortFunc(out, func(a, b events.Event) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, nil
}

// Unjoined are the events of certain sources journalled after one that are in no incident,
// oldest first, atMost of them.
func (s *Storage) Unjoined(after int64, sources []string, atMost int) ([]events.Event, error) {
	args := []any{after}
	for _, source := range sources {
		args = append(args, source)
	}
	return s.eventsWhere(`seq > ? AND incident IS NULL AND COALESCE(source, '') IN (`+placeholders(len(sources))+`) ORDER BY seq LIMIT ?`, append(args, atMost)...)
}

func (s *Storage) eventsWhere(where string, args ...any) ([]events.Event, error) {
	rows, err := s.db.Query(`SELECT `+eventColumns+` FROM events WHERE `+where, args...)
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

// NewestEvent is the Seq of the last event journalled, 0 for none.
func (s *Storage) NewestEvent() (seq int64, err error) {
	err = s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&seq)
	return seq, err
}

// FollowedSubjects are what the next events are looked for by: of the incidents that are
// open and take them by themselves.
func (s *Storage) FollowedSubjects() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT DISTINCT x.subject FROM incident_subjects x JOIN incidents i ON i.number = x.incident
		WHERE i.status = 'open' AND i.follows`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var subject string
		if err := rows.Scan(&subject); err != nil {
			return nil, err
		}
		out[subject] = true
	}
	return out, rows.Err()
}

// --- what is written ---

// inIncidents runs a transaction that changes incidents, one at a time: it reads how one
// stands and writes what it becomes.
func (s *Storage) inIncidents(do func(*database.Tx) error) error {
	return s.db.In(func(tx *database.Tx) error {
		if err := tx.Alone("incidents"); err != nil {
			return err
		}
		return do(tx)
	})
}

func addEntry(tx *database.Tx, number int64, now string, e incidents.Entry) error {
	if _, err := tx.Exec(`INSERT INTO incident_entries (incident, at, by_whom, did, was, became, said) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		number, now, e.By, e.Did, e.Was, e.Is, e.Text); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE incidents SET touched_at = ? WHERE number = ?`, now, number)
	return err
}

// OpenIncident opens one with some events, which leave the one they were in.
func (s *Storage) OpenIncident(d incidents.Draft, with []Joining, by string) (incidents.Incident, error) {
	var out incidents.Incident
	d, err := d.Check()
	if err != nil {
		return out, err
	}
	err = s.inIncidents(func(tx *database.Tx) error {
		now := rfc3339Now()
		var previous any
		if d.Previous > 0 {
			if _, err := incidentOf(tx, d.Previous); err == nil {
				previous = d.Previous
			} else if !errors.Is(err, incidents.ErrGone) {
				return err
			}
		}
		var number int64
		if err := tx.QueryRow(`INSERT INTO incidents (title, device, severity, status, assignee, follows, opened_at, opened_by, touched_at, previous)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING number`,
			d.Title, d.Device, int(events.ParseSeverity(d.Severity)), incidents.Open, d.Assignee, d.Follows, now, by, now, previous).Scan(&number); err != nil {
			return err
		}
		n, err := join(tx, number, with, by, now)
		if err != nil {
			return err
		}
		if n == 0 && len(d.Events) > 0 {
			return incidents.ErrNoEvent
		}
		if err := addEntry(tx, number, now, incidents.Entry{By: by, Did: incidents.DidOpen, Is: strconv.Itoa(n)}); err != nil {
			return err
		}
		if d.Note != "" {
			if err := addEntry(tx, number, now, incidents.Entry{By: by, Did: incidents.DidNote, Text: d.Note}); err != nil {
				return err
			}
		}
		out, err = incidentOf(tx, number)
		return err
	})
	return out, err
}

// JoinIncident puts events in one that is open, by somebody's hand, and gives how many were
// not in it. They leave the one they were in.
func (s *Storage) JoinIncident(number int64, with []Joining, by string) (n int, err error) {
	err = s.inIncidents(func(tx *database.Tx) error {
		i, err := incidentOf(tx, number)
		if err != nil {
			return err
		}
		if i.Status != incidents.Open {
			return incidents.ErrNotOpen
		}
		now := rfc3339Now()
		if n, err = join(tx, number, with, by, now); err != nil || n == 0 {
			return err
		}
		return addEntry(tx, number, now, incidents.Entry{By: by, Did: incidents.DidAdd, Is: strconv.Itoa(n)})
	})
	return n, err
}

// join puts events somebody chose in an incident, and gives how many were not in it.
func join(tx *database.Tx, number int64, with []Joining, by, now string) (int, error) {
	from := map[int64][]string{}
	var in []Joining
	for _, j := range with {
		var other sql.NullInt64
		err := tx.QueryRow(`SELECT incident FROM events WHERE id = ?`, j.Event.ID).Scan(&other)
		if errors.Is(err, sql.ErrNoRows) || err == nil && other.Int64 == number {
			continue
		}
		if err != nil {
			return 0, err
		}
		if other.Int64 > 0 {
			from[other.Int64] = append(from[other.Int64], j.Event.ID)
		}
		in = append(in, j)
	}
	for other, ids := range from {
		n, err := leave(tx, other, ids)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue
		}
		if err := addEntry(tx, other, now, incidents.Entry{By: by, Did: incidents.DidRemove, Is: strconv.Itoa(n), Was: strconv.FormatInt(number, 10)}); err != nil {
			return 0, err
		}
	}
	return admit(tx, number, in, by, false, now)
}

// JoinFollowed puts each event in the open incident that takes those of its kind, and gives
// how many were: the last one opened, when there are several.
func (s *Storage) JoinFollowed(list []Joining) (n int, err error) {
	if len(list) == 0 {
		return 0, nil
	}
	err = s.inIncidents(func(tx *database.Tx) error {
		n = 0
		of := map[int64][]Joining{}
		known := map[string]int64{}
		for _, j := range list {
			number, ok := known[j.Subject.Key]
			if !ok {
				var last sql.NullInt64
				if err := tx.QueryRow(`SELECT MAX(i.number) FROM incident_subjects x JOIN incidents i ON i.number = x.incident
					WHERE x.subject = ? AND i.status = 'open' AND i.follows`, j.Subject.Key).Scan(&last); err != nil {
					return err
				}
				number = last.Int64
				known[j.Subject.Key] = number
			}
			if number > 0 {
				of[number] = append(of[number], j)
			}
		}
		now := rfc3339Now()
		for number, some := range of {
			came, err := admit(tx, number, some, "", true, now)
			if err != nil {
				return err
			}
			if came == 0 {
				continue
			}
			n += came
			if _, err := tx.Exec(`UPDATE incidents SET touched_at = ? WHERE number = ?`, now, number); err != nil {
				return err
			}
			if err := thin(tx, number); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// admit writes events that are in no incident into one, and what they are about, and gives
// how many the journal still had.
func admit(tx *database.Tx, number int64, with []Joining, by string, byItself bool, now string) (int, error) {
	if len(with) == 0 {
		return 0, nil
	}
	mark, err := tx.Prepare(`UPDATE events SET incident = ? WHERE id = ? AND incident IS NULL`)
	if err != nil {
		return 0, err
	}
	keep, err := tx.Prepare(`INSERT INTO incident_events (event_id, incident, seq, at, subject, phase, by_itself, added_by, event)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`)
	if err != nil {
		return 0, err
	}
	about, err := tx.Prepare(`INSERT INTO incident_subjects (incident, subject, category, source, phase, phase_seq, phase_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (incident, subject) DO UPDATE SET phase = excluded.phase, phase_seq = excluded.phase_seq, phase_at = excluded.phase_at
		WHERE excluded.phase_seq > incident_subjects.phase_seq`)
	if err != nil {
		return 0, err
	}
	n := 0
	var first, last string
	for _, j := range with {
		e := j.Event
		r, err := mark.Exec(number, e.ID)
		if err != nil {
			return 0, err
		}
		if had, err := r.RowsAffected(); err != nil || had == 0 {
			if err != nil {
				return 0, err
			}
			continue
		}
		// Who acknowledged it or took it is the journal's, and changes there.
		e.Acked, e.AckedBy, e.AckedAt, e.TakenBy, e.TakenAt, e.Incident = false, "", "", "", "", 0
		doc, err := document(e)
		if err != nil {
			return 0, err
		}
		if _, err := keep.Exec(e.ID, number, e.Seq, e.Ts, j.Subject.Key, j.Subject.Phase, byItself, by, doc); err != nil {
			return 0, err
		}
		var seq int64
		var at any
		if j.Subject.Phase != "" {
			seq, at = e.Seq, e.Ts
		}
		if _, err := about.Exec(number, j.Subject.Key, e.Category, e.Source, j.Subject.Phase, seq, at); err != nil {
			return 0, err
		}
		if first == "" || before(e.Ts, first) {
			first = e.Ts
		}
		if last == "" || before(last, e.Ts) {
			last = e.Ts
		}
		n++
	}
	if n == 0 {
		return 0, nil
	}
	_, err = tx.Exec(`UPDATE incidents SET events = events + ?,
		first_at = CASE WHEN first_at IS NULL OR first_at > ? THEN ? ELSE first_at END,
		last_at = CASE WHEN last_at IS NULL OR last_at < ? THEN ? ELSE last_at END WHERE number = ?`,
		n, first, first, last, last, number)
	return n, err
}

// before says that a time comes before another, both as the journal writes them.
func before(a, b string) bool {
	x, err := time.Parse(time.RFC3339, a)
	y, err2 := time.Parse(time.RFC3339, b)
	if err != nil || err2 != nil {
		return a < b
	}
	return x.Before(y)
}

// thin takes out the members that came by themselves between the first ones and the last.
func thin(tx *database.Tx, number int64) error {
	var kept int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM incident_events WHERE incident = ?`, number).Scan(&kept); err != nil || kept <= firstMembers+lastMembers+spareMembers {
		return err
	}
	var from, to int64
	if err := tx.QueryRow(`SELECT seq FROM incident_events WHERE incident = ? ORDER BY seq LIMIT 1 OFFSET ?`, number, firstMembers-1).Scan(&from); err != nil {
		return err
	}
	if err := tx.QueryRow(`SELECT seq FROM incident_events WHERE incident = ? ORDER BY seq DESC LIMIT 1 OFFSET ?`, number, lastMembers-1).Scan(&to); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM incident_events WHERE incident = ? AND seq > ? AND seq < ? AND by_itself`, number, from, to)
	return err
}

// LeaveIncident takes events out of one, and gives how many were in it.
func (s *Storage) LeaveIncident(number int64, ids []string, by string) (n int, err error) {
	err = s.inIncidents(func(tx *database.Tx) error {
		if _, err := incidentOf(tx, number); err != nil {
			return err
		}
		if n, err = leave(tx, number, ids); err != nil || n == 0 {
			return err
		}
		return addEntry(tx, number, rfc3339Now(), incidents.Entry{By: by, Did: incidents.DidRemove, Is: strconv.Itoa(n)})
	})
	return n, err
}

func leave(tx *database.Tx, number int64, ids []string) (int, error) {
	n := 0
	subjects := map[string]bool{}
	for _, id := range ids {
		var subject sql.NullString
		if err := tx.QueryRow(`SELECT subject FROM incident_events WHERE event_id = ? AND incident = ?`, id, number).Scan(&subject); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		was, err := tx.Exec(`UPDATE events SET incident = NULL WHERE id = ? AND incident = ?`, id, number)
		if err != nil {
			return 0, err
		}
		marked, err := was.RowsAffected()
		if err != nil {
			return 0, err
		}
		if subject.Valid {
			subjects[subject.String] = true
			if _, err := tx.Exec(`DELETE FROM incident_events WHERE event_id = ?`, id); err != nil {
				return 0, err
			}
		}
		if subject.Valid || marked > 0 {
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	for subject := range subjects {
		if err := settle(tx, number, subject); err != nil {
			return 0, err
		}
	}
	_, err := tx.Exec(`UPDATE incidents SET events = events - ?,
		first_at = (SELECT MIN(m.at) FROM incident_events m WHERE m.incident = ?),
		last_at = (SELECT MAX(m.at) FROM incident_events m WHERE m.incident = ?) WHERE number = ?`, n, number, number, number)
	return n, err
}

// settle works out again what is known of a subject once an event about it has left: whether
// it is over, and nothing at all once none is there, so that no other comes by itself.
func settle(tx *database.Tx, number int64, subject string) error {
	var left int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM incident_events WHERE incident = ? AND subject = ?`, number, subject).Scan(&left); err != nil {
		return err
	}
	if left == 0 {
		_, err := tx.Exec(`DELETE FROM incident_subjects WHERE incident = ? AND subject = ?`, number, subject)
		return err
	}
	var phase string
	var seq int64
	var at any
	var when string
	err := tx.QueryRow(`SELECT phase, seq, at FROM incident_events WHERE incident = ? AND subject = ? AND phase <> '' ORDER BY seq DESC LIMIT 1`,
		number, subject).Scan(&phase, &seq, &when)
	if err == nil {
		at = when
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = tx.Exec(`UPDATE incident_subjects SET phase = ?, phase_seq = ?, phase_at = ? WHERE incident = ? AND subject = ?`, phase, seq, at, number, subject)
	return err
}

// ChangeIncident changes some of what is said of one. text is what was written with it: how
// it was resolved. What somebody else has changed since it was read is not
// changed, and then nothing is.
func (s *Storage) ChangeIncident(number int64, edits []incidents.Edit, text, by string) error {
	edits, text = slices.Clone(edits), strings.TrimSpace(text)
	for i := range edits {
		var err error
		if edits[i], err = edits[i].Check(); err != nil {
			return err
		}
	}
	if text != "" {
		if _, err := incidents.CheckNote(text); err != nil {
			return err
		}
	}
	return s.inIncidents(func(tx *database.Tx) error {
		i, err := incidentOf(tx, number)
		if err != nil {
			return err
		}
		now := rfc3339Now()
		for _, e := range edits {
			is := i.Of(e.Field)
			if is == e.Is {
				continue
			}
			if is != e.Was {
				return incidents.ErrOvertaken
			}
			entry := incidents.Entry{By: by, Did: e.Field, Was: is, Is: e.Is}
			set, args := e.Field+" = ?", []any{e.Is}
			switch e.Field {
			case incidents.DidSeverity:
				args[0] = int(events.ParseSeverity(e.Is))
			case incidents.DidFollows:
				args[0] = e.Is != ""
			case incidents.DidStatus:
				entry.Text = text
				switch {
				case e.Is == incidents.Open:
					set += ", ended_at = NULL, resolution = ''"
				case is == incidents.Open:
					set, args = set+", ended_at = ?, resolution = ?", append(args, now, text)
				case text != "":
					set, args = set+", resolution = ?", append(args, text)
				}
			}
			if _, err := tx.Exec(`UPDATE incidents SET `+set+` WHERE number = ?`, append(args, number)...); err != nil {
				return err
			}
			if err := addEntry(tx, number, now, entry); err != nil {
				return err
			}
		}
		return nil
	})
}

// NoteIncident writes a note in one, open or not.
func (s *Storage) NoteIncident(number int64, text, by string) error {
	text, err := incidents.CheckNote(text)
	if err != nil {
		return err
	}
	return s.inIncidents(func(tx *database.Tx) error {
		if _, err := incidentOf(tx, number); err != nil {
			return err
		}
		return addEntry(tx, number, rfc3339Now(), incidents.Entry{By: by, Did: incidents.DidNote, Text: text})
	})
}

// DeleteIncident deletes one with all that was written in it. The journal keeps its events.
func (s *Storage) DeleteIncident(number int64) error {
	return s.inIncidents(func(tx *database.Tx) error {
		if _, err := tx.Exec(`UPDATE events SET incident = NULL WHERE incident = ?`, number); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE incidents SET previous = NULL WHERE previous = ?`, number); err != nil {
			return err
		}
		r, err := tx.Exec(`DELETE FROM incidents WHERE number = ?`, number)
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, error(incidents.ErrGone))
		}
		return nil
	})
}
