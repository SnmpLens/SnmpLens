package storage

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
)

type DataPoint struct {
	SessionID      string   `json:"sessionId"`
	Target         string   `json:"target"`
	Timestamp      string   `json:"timestamp"`
	Value          *float64 `json:"value"`
	Delta          *float64 `json:"delta"`
	Rate           *float64 `json:"rate"`
	ResponseTimeMs int      `json:"responseTimeMs"`
	Error          string   `json:"error,omitempty"`
	// SnmpType is the SNMP syntax of the sampled value (Counter32, Gauge32,
	// TimeTicks…). Kept so the UI can correct counter wraps and pick a unit.
	SnmpType string `json:"snmpType,omitempty"`
	// OID this sample came from. A session may poll several OIDs, each charted
	// as its own small multiple, so points must say which one they belong to.
	OID string `json:"oid,omitempty"`
}

// maxBufferedPoints caps the unwritten sample buffer.
//
// Roughly an hour of a busy session. Past this the database has been unwritable
// long enough that keeping more costs memory without buying anything.
const maxBufferedPoints = 100_000

// flushPoints is how many readings one transaction of a flush writes in SQLite. It has one
// writer: whoever else wants to write, the trap listener above all, waits for one of these
// and not for all that is buffered, which is a hundred thousand after the database could not
// be written for a while.
const flushPoints = 1_000

// pointsAtOnce is how many readings a statement writes. One each, a transaction takes twice
// as long, and it does again when a single statement has them all.
const pointsAtOnce = 50

// QueueDataPoints adds data points to the batch buffer for async insertion.
func (s *Storage) QueueDataPoints(points []DataPoint) {
	if len(points) == 0 {
		return
	}
	s.mu.Lock()
	s.batch = append(s.batch, points...)
	s.mu.Unlock()
}

// flushBatch writes the buffered data points.
//
// A failed write puts the points BACK. They used to be taken out of the buffer
// before the transaction was even begun, so a SQLITE_BUSY — which is ordinary
// on a machine where the trap listener and the router are also writing — lost a
// whole batch of monitoring samples with nothing but a log line. Samples are the
// thing a monitoring session exists to produce; losing them silently makes a
// chart lie.
//
// They are written a part at a time (flushPoints), in order: what was written is not put
// back, and the part that could not be is, with those after it.
func (s *Storage) flushBatch() {
	// One flush at a time, or a copy of the database made after one (SnapshotTo) would lack
	// the parts another had still to write.
	s.flushing.Lock()
	defer s.flushing.Unlock()

	s.mu.Lock()
	points := s.batch
	s.batch = nil
	s.mu.Unlock()

	atOnce := flushPoints
	if s.db.Kind() == database.Postgres {
		atOnce = len(points) // it has as many writers as there are
	}
	var written, dropped int
	var refusal error
	for len(points) > 0 {
		part := points[:min(atOnce, len(points))]
		n, err := len(part), s.writePoints(part)
		if database.Refused(err) {
			// Permanent: one row has poisoned the part, and putting it back poisons
			// every flush after it. See writeSalvaging.
			refusal = err
			var lost int
			n, lost, err = s.writeSalvaging(part)
			dropped += lost
		}
		if err != nil {
			// Transient: keep them, which is what the put-back is for.
			logs.Warnf("storage: %d data points could not be written (%v); keeping them "+
				"for the next flush", len(points), err)
			s.restoreBatch(points)
			break
		}
		written += n
		points = points[len(part):]
	}
	if refusal != nil {
		logs.Errorf("storage: %d data points the database refuses permanently were dropped "+
			"(%v); %d written", dropped, refusal, written)
	}
}

// restoreBatch puts unwritten points back at the front of the buffer.
//
// Capped, because a database that is permanently unwritable must not grow the
// buffer without bound: at that point the oldest samples are dropped, loudly,
// rather than the process running out of memory.
func (s *Storage) restoreBatch(points []DataPoint) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.batch = append(points, s.batch...)
	if over := len(s.batch) - maxBufferedPoints; over > 0 {
		logs.Errorf("storage: dropping the %d oldest buffered data points; the "+
			"database has been unwritable for %d samples", over, len(s.batch))
		s.batch = s.batch[over:]
	}
}

// writePoints inserts some points in one transaction, all or nothing: silently partial, they
// are a chart with a hole in it.
func (s *Storage) writePoints(points []DataPoint) error {
	if s.db.Kind() == database.Postgres {
		return s.writeWeeks(points)
	}
	return s.db.In(func(tx *database.Tx) error {
		var stmt *database.Stmt
		var row []any
		for some := range slices.Chunk(points, pointsAtOnce) {
			if stmt == nil || len(some) < pointsAtOnce { // the last ones
				var err error
				if stmt, err = tx.Prepare(insertPoint + strings.Repeat(", "+pointValues, len(some)-1)); err != nil {
					return err
				}
			}
			row = row[:0]
			for _, p := range some {
				row = append(row, pointRow(p)...)
			}
			if _, err := stmt.Exec(row...); err != nil {
				return err
			}
		}
		return nil
	})
}

const (
	pointValues = `(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	insertPoint = `INSERT INTO data_points (` + pointColumns + `) VALUES ` + pointValues
)

func pointRow(p DataPoint) []any {
	return []any{p.SessionID, p.Target, p.Timestamp, p.Value, p.Delta, p.Rate, p.ResponseTimeMs,
		orNull(p.Error), orNull(p.SnmpType), orNull(p.OID)}
}

// writeSalvaging writes a batch one row at a time, dropping only the rows the
// database refuses permanently, and reports how many of each.
//
// It exists because each part is ONE transaction, which is right: silently
// partial, it is a chart with a hole in it. But pairing that with a put-back
// on EVERY failure had a hole of its own. A data point whose session has been
// deleted violates `data_points.session_id REFERENCES sessions(id)`, the whole
// transaction is refused, every point goes back into the buffer, and the next
// flush fails on the same row. Nothing is ever persisted again, for ANY
// session, until the process restarts -- while the charts keep drawing from
// memory and look perfectly healthy. Observed in the wild: 234 points, and one
// line in a log nobody reads.
//
// Row by row is slow, and is paid only here, after a batch has already failed.
// A statement refused inside a SQLite transaction does not abort the
// transaction, so the rows around it still commit. PostgreSQL's does, and each
// row there is a transaction of its own.
func (s *Storage) writeSalvaging(points []DataPoint) (written, dropped int, err error) {
	if s.db.Kind() == database.Postgres {
		for i, p := range points {
			switch err := s.writeWeeks([]DataPoint{p}); {
			case err == nil:
				written++
			case database.Refused(err):
				dropped++
			default:
				s.restoreBatch(points[i:])
				return written, dropped, nil
			}
		}
		return written, dropped, nil
	}
	err = s.db.In(func(tx *database.Tx) error {
		stmt, err := tx.Prepare(insertPoint)
		if err != nil {
			return err
		}
		for _, p := range points {
			// Transient here means the database went busy mid-salvage: give the
			// whole batch back rather than committing a part of it.
			if _, err := stmt.Exec(pointRow(p)...); database.Refused(err) {
				dropped++
				continue
			} else if err != nil {
				return err
			}
			written++
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return written, dropped, nil
}

const pointColumns = `session_id, target, timestamp, value, delta, rate, response_time_ms, error, snmp_type, oid`

// QueryDataPoints retrieves data points for a session, oldest first, optionally filtered by
// time range; with a limit, the newest that many.
func (s *Storage) QueryDataPoints(sessionID, from, to string, limit int) ([]DataPoint, error) {
	args := []any{sessionID}
	between := ""
	if from != "" {
		between += ` AND timestamp >= ?`
		args = append(args, from)
	}
	if to != "" {
		between += ` AND timestamp <= ?`
		args = append(args, to)
	}
	query := `SELECT ` + pointColumns + ` FROM data_points WHERE session_id = ?` + between + ` ORDER BY timestamp ASC`
	if limit > 0 {
		tail := `SELECT ` + pointColumns + ` FROM data_points WHERE session_id = ?` + between
		if s.db.Kind() == database.Postgres {
			tail = newestOfEach(between)
			args = append(args, limit)
		}
		query = `SELECT * FROM (` + tail + ` ORDER BY timestamp DESC LIMIT ?) AS newest ORDER BY timestamp ASC`
		args = append(args, limit)
	}

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []DataPoint
	for rows.Next() {
		p, err := scanPoint(rows)
		if err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// scanPoint reads one of pointColumns.
func scanPoint(rows *sql.Rows) (p DataPoint, err error) {
	var failure, kind, oid sql.NullString
	var latency sql.NullInt64
	err = rows.Scan(&p.SessionID, &p.Target, &p.Timestamp, &p.Value, &p.Delta, &p.Rate, &latency, &failure, &kind, &oid)
	p.ResponseTimeMs, p.Error, p.SnmpType, p.OID = int(latency.Int64), failure.String, kind.String, oid.String
	return p, err
}

type SessionStats struct {
	TotalPoints    int      `json:"totalPoints"`
	FirstTimestamp string   `json:"firstTimestamp"`
	LastTimestamp  string   `json:"lastTimestamp"`
	MinValue       *float64 `json:"minValue"`
	MaxValue       *float64 `json:"maxValue"`
	AvgValue       *float64 `json:"avgValue"`
	AvgLatency     *float64 `json:"avgLatency"`
	ErrorCount     int      `json:"errorCount"`
}

// failed is a reading that is an error, and not an answer.
const failed = `error IS NOT NULL AND error <> ''`

// GetSessionStats computes aggregate statistics for a session.
func (s *Storage) GetSessionStats(sessionID string) (SessionStats, error) {
	var stats SessionStats
	var first, last sql.NullString
	err := s.db.QueryRow(`
		SELECT COUNT(*), MIN(timestamp), MAX(timestamp), MIN(value), MAX(value), AVG(value), AVG(response_time_ms),
			COALESCE(SUM(CASE WHEN `+failed+` THEN 1 ELSE 0 END), 0)
		FROM data_points WHERE session_id = ?`, sessionID).Scan(
		&stats.TotalPoints, &first, &last, &stats.MinValue, &stats.MaxValue, &stats.AvgValue, &stats.AvgLatency, &stats.ErrorCount)
	stats.FirstTimestamp, stats.LastTimestamp = first.String, last.String
	return stats, err
}

// Cleanup deletes data points older than the given duration, and says how many that was
// and which sessions went for holding none any more.
func (s *Storage) Cleanup(olderThan time.Duration) (int64, []string, error) {
	n, err := s.deletePointsBefore(time.Now().Add(-olderThan).UTC())
	if err != nil {
		return n, nil, err
	}
	if err := s.forgetReach(time.Now()); err != nil {
		logs.Warnf("storage: cleanup could not remove when devices answered long ago: %v", err)
	}
	// Also remove sessions with no data points that are inactive.
	//
	// Their ids are RETURNED, because a session's community and v3 passphrases
	// live in pkg/secrets under SessionRef(id) and not in this database — so a
	// caller that deletes the row and nothing else leaves credentials behind
	// under a key nothing will ever look up again. That was the defect in
	// MonitorDeleteSession; deleting them in bulk here is the same defect at a
	// larger scale, and the caller cannot fix it without knowing which ids went.
	removed, err := s.deleteEmptyInactiveSessions()
	if err != nil {
		logs.Warnf("storage: cleanup could not remove empty sessions: %v", err)
	}
	return n, removed, nil
}

func (s *Storage) deletePointsBefore(cutoff time.Time) (int64, error) {
	if s.db.Kind() == database.Postgres {
		return s.dropWeeksBefore(cutoff)
	}
	res, err := s.db.Exec(`DELETE FROM data_points WHERE timestamp < ?`, stamp(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// deleteEmptyInactiveSessions removes finished sessions that hold no data, and
// says which ones it removed.
//
// A dashboard is kept, stopped and empty as it is: somebody may have made it
// here, and it is nowhere else.
func (s *Storage) deleteEmptyInactiveSessions() (ids []string, err error) {
	err = s.db.In(func(tx *database.Tx) error {
		rows, err := tx.Query(`DELETE FROM sessions
			WHERE active = 0 AND NOT EXISTS (SELECT 1 FROM data_points p WHERE p.session_id = sessions.id)
			  AND (preset IS NULL OR preset ` + tx.Pick(`IN ('', 'null')`, `= 'null'`) + `)
			RETURNING id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	s.weeks.forget(ids...)
	return ids, nil
}

// ImportLocalStorageData imports legacy data from the frontend's localStorage migration. What
// cannot be kept of it is left out, and the rest is: only a file has any to take.
func (s *Storage) ImportLocalStorageData(sessions []Session, points map[string][]DataPoint) error {
	return s.db.In(func(tx *database.Tx) error {
		one, err := tx.Prepare(`INSERT INTO sessions (id, name, oid, targets, interval_ms, snmp_version, started_at, thresholds, active)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`)
		if err != nil {
			return err
		}
		point, err := tx.Prepare(insertPoint)
		if err != nil {
			return err
		}
		for _, sess := range sessions {
			docs, err := documentsOf(sess)
			if err != nil {
				continue
			}
			targets, _ := document(sess.Targets)
			one.Exec(sess.ID, orNull(sess.Name), sess.OID, targets, sess.IntervalMs, sess.SnmpVersion, sess.StartedAt, docs.thresholds, boolToInt(sess.Active))
			for _, p := range points[sess.ID] {
				point.Exec(pointRow(p)...)
			}
		}
		return nil
	})
}

// Bucket is an aggregated slice of data points over a time window, used to
// render long time ranges without shipping every raw sample to the frontend.
type Bucket struct {
	Target     string   `json:"target"`
	OID        string   `json:"oid"`
	Timestamp  string   `json:"timestamp"`
	AvgValue   *float64 `json:"avgValue"`
	MinValue   *float64 `json:"minValue"`
	MaxValue   *float64 `json:"maxValue"`
	AvgRate    *float64 `json:"avgRate"`
	MinRate    *float64 `json:"minRate,omitempty"`
	MaxRate    *float64 `json:"maxRate,omitempty"`
	AvgLatency *float64 `json:"avgLatency"`
	Count      int      `json:"count"`
	ErrorCount int      `json:"errorCount"`
}

// QueryBuckets aggregates a session's data points into fixed-width time buckets
// so long ranges render from a bounded number of points instead of every raw
// sample. bucketSec is the window width in seconds; from/to are optional
// RFC3339 bounds. Buckets are returned per target, oldest first.
func (s *Storage) QueryBuckets(sessionID, from, to string, bucketSec int) ([]Bucket, error) {
	if bucketSec <= 0 {
		bucketSec = 60
	}
	args := []any{bucketSec, bucketSec, sessionID}
	between := ""
	if from != "" {
		between += ` AND timestamp >= ?`
		args = append(args, from)
	}
	if to != "" {
		between += ` AND timestamp <= ?`
		args = append(args, to)
	}
	rows, err := s.db.Query(`SELECT target, COALESCE(oid, ''), `+s.step()+` AS at,
		       AVG(value), MIN(value), MAX(value), AVG(rate), AVG(response_time_ms),
		       COUNT(*), SUM(CASE WHEN `+failed+` THEN 1 ELSE 0 END)
		FROM data_points WHERE session_id = ?`+between+`
		GROUP BY target, oid, at ORDER BY at ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	buckets := []Bucket{}
	for rows.Next() {
		var b Bucket
		var at int64
		if err := rows.Scan(&b.Target, &b.OID, &at, &b.AvgValue, &b.MinValue, &b.MaxValue, &b.AvgRate, &b.AvgLatency, &b.Count, &b.ErrorCount); err != nil {
			return nil, err
		}
		b.Timestamp = stamp(time.Unix(at, 0))
		buckets = append(buckets, b)
	}
	return buckets, rows.Err()
}

// QuerySeries aggregates some of a session's series over a time, in buckets of
// bucketSec: what a dashboard's charts show past the readings a window holds.
//
// The lowest and the highest come with the average, the rate's as the value's:
// over an hour and a half, an average says nothing of the minute the port was
// full.
//
// One call for every chart of one period, and in a file no index of its own. Measured on
// 2.9 million readings of 200 series: the scan of the session's rows is most of
// the 2.5 seconds, whatever the number of series asked. An index by series
// took it to 1 second, and grew the file by 40 % and an upgrade's first start
// by 26 seconds.
func (s *Storage) QuerySeries(sessionID string, oids []string, from, to string, bucketSec int) ([]Bucket, error) {
	if len(oids) == 0 {
		return []Bucket{}, nil
	}
	bucketSec = max(1, bucketSec)
	args := []any{bucketSec, bucketSec, sessionID, from, to}
	for _, o := range oids {
		args = append(args, o)
	}
	rows, err := s.db.Query(`SELECT target, oid, `+s.step()+` AS at,
		       AVG(value), MIN(value), MAX(value), AVG(rate), MIN(rate), MAX(rate),
		       COUNT(*), SUM(CASE WHEN `+failed+` THEN 1 ELSE 0 END)
		FROM data_points WHERE session_id = ? AND timestamp >= ? AND timestamp <= ?
		AND oid IN (`+placeholders(len(oids))+`)
		GROUP BY target, oid, at ORDER BY at ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bucket{}
	for rows.Next() {
		var b Bucket
		var at int64
		if err := rows.Scan(&b.Target, &b.OID, &at, &b.AvgValue, &b.MinValue, &b.MaxValue, &b.AvgRate, &b.MinRate, &b.MaxRate, &b.Count, &b.ErrorCount); err != nil {
			return nil, err
		}
		b.Timestamp = stamp(time.Unix(at, 0))
		out = append(out, b)
	}
	return out, rows.Err()
}

// StateBucket is how many readings of one series were in one state during one
// step. State is nil for those that held none: an error, counted in Errors, or
// an answer that is no number.
type StateBucket struct {
	Target    string `json:"target"`
	OID       string `json:"oid"`
	Timestamp string `json:"timestamp"`
	State     *int64 `json:"state,omitempty"`
	Count     int    `json:"count"`
	Errors    int    `json:"errors,omitempty"`
}

// QueryStates counts what some of a session's series were over a time, in
// steps of bucketSec: when a port went down, and how much of the time it was.
// An average says neither, 1.5 being no state. Without states it only counts
// what answered, for a series whose value is a measurement: each would be a
// state of its own.
func (s *Storage) QueryStates(sessionID string, oids []string, from, to string, bucketSec int, states bool) ([]StateBucket, error) {
	if len(oids) == 0 {
		return []StateBucket{}, nil
	}
	bucketSec = max(1, bucketSec)
	state := `NULL`
	if states {
		state = `CASE WHEN ` + failed + ` THEN NULL ELSE CAST(ROUND(value) AS BIGINT) END`
	}
	args := []any{bucketSec, bucketSec, sessionID, from, to}
	for _, o := range oids {
		args = append(args, o)
	}
	rows, err := s.db.Query(fmt.Sprintf(`SELECT target, oid, %s AS at, %s AS state, COUNT(*), SUM(CASE WHEN `+failed+` THEN 1 ELSE 0 END)
		FROM data_points WHERE session_id = ? AND timestamp >= ? AND timestamp <= ?
		AND oid IN (%s)
		GROUP BY target, oid, at, state ORDER BY at, state NULLS FIRST`, s.step(), state, placeholders(len(oids))), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StateBucket{}
	for rows.Next() {
		var b StateBucket
		var at int64
		if err := rows.Scan(&b.Target, &b.OID, &at, &b.State, &b.Count, &b.Errors); err != nil {
			return nil, err
		}
		b.Timestamp = stamp(time.Unix(at, 0))
		out = append(out, b)
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
