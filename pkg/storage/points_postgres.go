package storage

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
)

// A server's readings, in PostgreSQL (schema/1_postgres.sql). What a reading is of is a
// series, looked up once and remembered; the readings are in a table a week, which is made
// before it is needed and dropped whole once it is past what is kept; and a batch is one
// statement, a round trip for each reading being most of what writing them would cost.

// weeks is what is remembered of the tables.
type weeks struct {
	mu     sync.Mutex
	made   map[string]bool
	series map[seriesKey]int64
	// sweep says that a session was deleted, whose readings are still to be taken out.
	sweep chan struct{}
}

type seriesKey struct{ session, target, oid, kind string }

// forget drops what is remembered of sessions that are gone.
func (w *weeks) forget(sessions ...string) {
	if len(sessions) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	maps.DeleteFunc(w.series, func(k seriesKey, _ int64) bool { return slices.Contains(sessions, k.session) })
}

const (
	weekPrefix = "points_"
	weekDay    = "20060102"
	week       = 7 * 24 * time.Hour
	// weekAhead is how long before a week begins its table is made.
	weekAhead = 48 * time.Hour
)

// weekOf is the Monday the week of t began.
func weekOf(t time.Time) time.Time {
	t = t.UTC()
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
}

func (s *Storage) openWeeks() error {
	s.weeks.made, s.weeks.series, s.weeks.sweep = map[string]bool{}, map[seriesKey]int64{}, make(chan struct{}, 1)
	now := time.Now()
	if err := s.makeWeeks(now, now.Add(weekAhead)); err != nil {
		return err
	}
	s.working.Go(s.sweeping)
	s.sweepSoon() // what the last run had begun
	return nil
}

// makeWeeks makes the tables of the weeks some times are in.
func (s *Storage) makeWeeks(times ...time.Time) error {
	s.weeks.mu.Lock()
	defer s.weeks.mu.Unlock()
	for _, t := range times {
		from := weekOf(t)
		name := weekPrefix + from.Format(weekDay)
		if s.weeks.made[name] {
			continue
		}
		if err := s.db.In(func(tx *database.Tx) error {
			var there bool
			if err := tx.QueryRow(`SELECT to_regclass(?) IS NOT NULL`, name).Scan(&there); err != nil || there {
				return err
			}
			// Made apart, then attached: made as a part, it would wait for whatever reads
			// the readings, and hold up whatever would after.
			_, err := tx.Exec(fmt.Sprintf(`CREATE TABLE %s (LIKE points INCLUDING DEFAULTS);
				ALTER TABLE points ATTACH PARTITION %s FOR VALUES FROM ('%s') TO ('%s')`,
				name, name, from.Format(time.RFC3339), from.Add(week).Format(time.RFC3339)))
			return err
		}); err != nil {
			return fmt.Errorf("the table of the readings of the week of %s: %w", from.Format(time.DateOnly), err)
		}
		s.weeks.made[name] = true
	}
	return nil
}

// writeWeeks writes a batch in one transaction, all or nothing. The readings of a session
// that is gone are left out.
func (s *Storage) writeWeeks(points []DataPoint) error {
	times := make([]time.Time, 0, len(points)+1)
	for _, p := range points {
		at, err := time.Parse(time.RFC3339, p.Timestamp)
		if err != nil {
			logs.Warnf("storage: a reading of %q is left out, which is no time", p.Timestamp)
			at = time.Time{}
		}
		times = append(times, at)
	}
	needed := map[time.Time]bool{time.Now().Add(weekAhead): true}
	for _, at := range times {
		if !at.IsZero() {
			needed[weekOf(at)] = true
		}
	}
	if err := s.makeWeeks(slices.Collect(maps.Keys(needed))...); err != nil {
		return err
	}
	ids, err := s.seriesOf(points)
	if err != nil {
		return err
	}
	var (
		series             []int64
		at                 []time.Time
		value, delta, rate []*float64
		latency            []int32
		failure            []*string
		gone               int
		last               string
	)
	for i, p := range points {
		id, ok := ids[keyOf(p)]
		switch {
		case !ok:
			gone, last = gone+1, p.SessionID
			continue
		case times[i].IsZero():
			continue
		}
		series, at = append(series, id), append(at, times[i])
		value, delta, rate = append(value, p.Value), append(delta, p.Delta), append(rate, p.Rate)
		latency = append(latency, int32(min(p.ResponseTimeMs, 1<<31-1)))
		var why *string
		if p.Error != "" {
			said := database.Text(p.Error)
			why = &said
		}
		failure = append(failure, why)
	}
	if gone > 0 {
		logs.Warnf("storage: %d readings of sessions that are gone were left out, %s among them", gone, last)
	}
	if len(series) == 0 {
		return nil
	}
	_, err = s.db.Exec(`INSERT INTO points (series_id, timestamp, value, delta, rate, response_time_ms, error)
		SELECT * FROM unnest(?::bigint[], ?::timestamptz[], ?::float8[], ?::float8[], ?::float8[], ?::int[], ?::text[])`,
		series, at, value, delta, rate, latency, failure)
	return err
}

func keyOf(p DataPoint) seriesKey {
	return seriesKey{p.SessionID, database.Text(p.Target), database.Text(p.OID), p.SnmpType}
}

// seriesOf gives the series of some readings, made when they are new. A session that is gone
// has none.
func (s *Storage) seriesOf(points []DataPoint) (map[seriesKey]int64, error) {
	ids := map[seriesKey]int64{}
	missing := map[seriesKey]bool{}
	s.weeks.mu.Lock()
	for _, p := range points {
		k := keyOf(p)
		if id, ok := s.weeks.series[k]; ok {
			ids[k] = id
		} else {
			missing[k] = true
		}
	}
	s.weeks.mu.Unlock()
	if len(missing) == 0 {
		return ids, nil
	}
	var sessions, targets, oids, kinds []string
	for k := range missing {
		sessions, targets, oids, kinds = append(sessions, k.session), append(targets, k.target), append(oids, k.oid), append(kinds, k.kind)
	}
	const wanted = `unnest(?1::text[], ?2::text[], ?3::text[], ?4::text[]) AS w(session_id, target, oid, snmp_type)`
	found := map[seriesKey]int64{}
	err := s.db.In(func(tx *database.Tx) error {
		if _, err := tx.Exec(`INSERT INTO series (session_id, target, oid, snmp_type)
			SELECT w.* FROM `+wanted+` JOIN sessions ON sessions.id = w.session_id ON CONFLICT DO NOTHING`,
			sessions, targets, oids, kinds); err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT s.id, s.session_id, s.target, s.oid, s.snmp_type FROM series s JOIN `+wanted+`
			USING (session_id, target, oid, snmp_type)`, sessions, targets, oids, kinds)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var k seriesKey
			if err := rows.Scan(&id, &k.session, &k.target, &k.oid, &k.kind); err != nil {
				return err
			}
			found[k] = id
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	maps.Copy(ids, found)
	s.weeks.mu.Lock()
	maps.Copy(s.weeks.series, found)
	s.weeks.mu.Unlock()
	return ids, nil
}

// newestOfEach is the tail of a session, a limit from each of its series: sorted together,
// they would all be read to find the newest.
func newestOfEach(between string) string {
	return `SELECT s.session_id, s.target, p.timestamp, p.value, p.delta, p.rate, p.response_time_ms, p.error,
			NULLIF(s.snmp_type, '') AS snmp_type, NULLIF(s.oid, '') AS oid
		FROM (SELECT * FROM series WHERE session_id = ?) AS s CROSS JOIN LATERAL (
			SELECT * FROM points WHERE series_id = s.id` + between + ` ORDER BY timestamp DESC LIMIT ?) AS p`
}

// dropWeeksBefore takes out the readings from before a time, and says how many: the weeks
// that ended before it with their tables, and what the one it is in holds of them.
func (s *Storage) dropWeeksBefore(cutoff time.Time) (int64, error) {
	rows, err := s.db.Query(`SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = to_regclass('points') ORDER BY c.relname`)
	if err != nil {
		return 0, err
	}
	var past []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return 0, err
		}
		from, err := time.Parse(weekDay, strings.TrimPrefix(name, weekPrefix))
		if err == nil && !from.Add(week).After(cutoff) {
			past = append(past, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var all int64
	for _, name := range past {
		var n int64
		if err := s.db.In(func(tx *database.Tx) error {
			// It waits for whatever reads the readings, and holds up what would after: not
			// for long, the next time being tomorrow.
			if _, err := tx.Exec(`SET LOCAL lock_timeout = '10s'`); err != nil {
				return err
			}
			if err := tx.QueryRow(`SELECT COUNT(*) FROM ` + name).Scan(&n); err != nil {
				return err
			}
			_, err := tx.Exec(`DROP TABLE ` + name)
			return err
		}); err != nil {
			return all, err
		}
		all += n
		s.weeks.mu.Lock()
		delete(s.weeks.made, name)
		s.weeks.mu.Unlock()
	}
	res, err := s.db.Exec(`DELETE FROM points WHERE timestamp < ?`, cutoff)
	if err != nil {
		return all, err
	}
	n, err := res.RowsAffected()
	return all + n, err
}

// sweepSoon has the readings of deleted sessions taken out.
func (s *Storage) sweepSoon() {
	if s.db.Kind() != database.Postgres {
		return // SQLite's went with them
	}
	select {
	case s.weeks.sweep <- struct{}{}:
	default:
	}
}

func (s *Storage) sweeping() {
	for {
		select {
		case <-s.done:
			return
		case <-s.weeks.sweep:
			if err := s.sweep(); err != nil {
				logs.Warnf("storage: the readings of deleted sessions could not all be taken out, and will be at the next start: %v", err)
			}
		}
	}
}

// sweep takes out the readings of the series whose session is gone, one series at a time: a
// stop loses what it was at, and the rest is there to be found again.
func (s *Storage) sweep() error {
	for {
		select {
		case <-s.done:
			return nil
		default:
		}
		var id int64
		var any bool
		if err := s.db.QueryRow(`SELECT COALESCE(MIN(id), 0), COUNT(*) > 0 FROM series WHERE session_id IS NULL`).Scan(&id, &any); err != nil || !any {
			return err
		}
		if err := s.db.In(func(tx *database.Tx) error {
			if _, err := tx.Exec(`DELETE FROM points WHERE series_id = ?`, id); err != nil {
				return err
			}
			_, err := tx.Exec(`DELETE FROM series WHERE id = ?`, id)
			return err
		}); err != nil {
			return err
		}
	}
}
