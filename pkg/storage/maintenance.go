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
	"SnmpLens/pkg/maintenance"
)

// KeptWindow is a window as it is kept.
type KeptWindow struct {
	maintenance.Window
	// Seen is when it was last looked at: its times that begin after that have not begun.
	Seen time.Time
}

// keptRuns is how many times that are over are kept: ten years of one a day, and more.
const keptRuns = 5000

const (
	windowColumns = `number, reason, devices, starts_at, ends_at, again, days, last_day, zone, off, made_by, made_at, rev, seen_at, near`
	runColumns    = `maintenance, starts_at, ends_at, planned_at, is_over, reason, devices, made_by, moved_by, held, remained, more, near`
)

// whens reads the times of a row.
func whens(of map[*time.Time]string) error {
	for into, text := range of {
		at, err := time.Parse(time.RFC3339, text)
		if err != nil {
			return err
		}
		*into = at.UTC()
	}
	return nil
}

func scanWindow(row rowScanner) (KeptWindow, error) {
	var w KeptWindow
	var devices, starts, ends, days, made, seen, near string
	if err := row.Scan(&w.Number, &w.Reason, &devices, &starts, &ends, &w.Again, &days, &w.Last, &w.Zone, &w.Off, &w.By, &made, &w.Rev, &seen, &near); err != nil {
		return w, err
	}
	for d := range strings.SplitSeq(days, ",") {
		if n, err := strconv.Atoi(d); err == nil {
			w.Days = append(w.Days, n)
		}
	}
	if err := errors.Join(json.Unmarshal([]byte(devices), &w.Devices), json.Unmarshal([]byte(near), &w.Near)); err != nil {
		return w, err
	}
	return w, whens(map[*time.Time]string{&w.Start: starts, &w.End: ends, &w.MadeAt: made, &w.Seen: seen})
}

func scanRun(row rowScanner) (maintenance.Run, error) {
	var r maintenance.Run
	var starts, ends, planned, devices, left, near string
	if err := row.Scan(&r.Window, &starts, &ends, &planned, &r.Over, &r.Reason, &devices, &r.By, &r.MovedBy, &r.Held, &left, &r.More, &near); err != nil {
		return r, err
	}
	if err := errors.Join(json.Unmarshal([]byte(devices), &r.Devices), json.Unmarshal([]byte(left), &r.Left), json.Unmarshal([]byte(near), &r.Near)); err != nil {
		return r, err
	}
	return r, whens(map[*time.Time]string{&r.Start: starts, &r.End: ends, &r.Planned: planned})
}

// who writes the devices a window or a run is about, and those that are beside them.
func who(list []maintenance.Device, beside []maintenance.Near) (devices, near string, err error) {
	if beside == nil {
		beside = []maintenance.Near{}
	}
	if devices, err = document(list); err == nil {
		near, err = document(beside)
	}
	return devices, near, err
}

func daysOf(w maintenance.Window) string {
	var out []string
	for _, d := range w.Days {
		out = append(out, strconv.Itoa(d))
	}
	return strings.Join(out, ",")
}

// Maintenances are the windows that are not over, by number.
func (s *Storage) Maintenances() ([]KeptWindow, error) {
	rows, err := s.db.Query(`SELECT ` + windowColumns + ` FROM maintenances ORDER BY number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []KeptWindow
	for rows.Next() {
		w, err := scanWindow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Storage) runs(where string, args ...any) ([]maintenance.Run, error) {
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM maintenance_runs WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []maintenance.Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RunsSince are the times that are not over, and those that ended after a moment, the first
// begun first.
func (s *Storage) RunsSince(at time.Time) ([]maintenance.Run, error) {
	return s.runs(`NOT is_over OR ends_at >= ? ORDER BY starts_at, maintenance`, stamp(at))
}

// PastRuns are the times that are over, the last begun first, with whether there are more
// and how many in all. devices keeps those that are about one of them, nil for all.
func (s *Storage) PastRuns(f maintenance.Filter) (list []maintenance.Run, more bool, total int, err error) {
	limit := min(cmp.Or(max(f.Limit, 0), 100), 500)
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM maintenance_runs WHERE is_over`).Scan(&total); err != nil {
		return nil, false, 0, err
	}
	where, args := `is_over`, []any{}
	if f.Before.Window > 0 {
		at := stamp(f.Before.Start)
		where += ` AND (starts_at < ? OR starts_at = ? AND maintenance < ?)`
		args = append(args, at, at, f.Before.Window)
	}
	where += ` ORDER BY starts_at DESC, maintenance DESC`
	if f.Devices == nil {
		list, err = s.runs(where+` LIMIT ?`, append(args, limit+1)...)
	} else {
		var all []maintenance.Run
		if all, err = s.runs(`is_over ORDER BY starts_at DESC, maintenance DESC`); err != nil {
			return nil, false, 0, err
		}
		of := map[string]bool{}
		for _, a := range f.Devices {
			of[a] = true
		}
		all = slices.DeleteFunc(all, func(r maintenance.Run) bool {
			return !slices.ContainsFunc(r.Devices, func(d maintenance.Device) bool { return of[d.Address] })
		})
		total = len(all)
		for _, r := range all {
			if f.Before.Window == 0 || r.Start.Before(f.Before.Start) || r.Start.Equal(f.Before.Start) && r.Window < f.Before.Window {
				list = append(list, r)
			}
		}
	}
	if len(list) > limit {
		list, more = list[:limit], true
	}
	return list, more, total, err
}

// SaveMaintenance keeps a window: a new one, which is given its number, or one that is kept
// as it is told to have been. Its times that begin after seen are to come.
func (s *Storage) SaveMaintenance(w maintenance.Window, seen time.Time) (maintenance.Window, error) {
	devices, near, err := who(w.Devices, w.Near)
	if err != nil {
		return w, err
	}
	err = s.db.In(func(tx *database.Tx) error {
		if w.Number == 0 {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM maintenances`).Scan(&n); err != nil {
				return err
			}
			if n >= maintenance.MostWindows {
				return maintenance.ErrTooMany
			}
			w.Rev, w.MadeAt = 1, time.Now().UTC().Truncate(time.Second)
			return tx.QueryRow(`INSERT INTO maintenances (reason, devices, starts_at, ends_at, again, days, last_day, zone, off, made_by, made_at, rev, seen_at, near)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING number`,
				w.Reason, devices, stamp(w.Start), stamp(w.End), w.Again, daysOf(w), w.Last, w.Zone, w.Off, w.By, stamp(w.MadeAt), w.Rev, stamp(seen), near).Scan(&w.Number)
		}
		res, err := tx.Exec(`UPDATE maintenances SET reason = ?, devices = ?, starts_at = ?, ends_at = ?, again = ?, days = ?, last_day = ?, zone = ?, off = ?,
			seen_at = ?, near = ?, rev = rev + 1 WHERE number = ? AND rev = ?`,
			w.Reason, devices, stamp(w.Start), stamp(w.End), w.Again, daysOf(w), w.Last, w.Zone, w.Off, stamp(seen), near, w.Number, w.Rev)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n > 0 {
			w.Rev++
			return err
		}
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM maintenances WHERE number = ?`, w.Number).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return maintenance.ErrOvertaken
		}
		return maintenance.ErrGone
	})
	return w, err
}

// BeginRuns writes the times of a window that have begun, and that it was looked at.
func (s *Storage) BeginRuns(number int64, runs []maintenance.Run, seen time.Time) error {
	return s.db.In(func(tx *database.Tx) error {
		for _, r := range runs {
			devices, near, err := who(r.Devices, r.Near)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO maintenance_runs (maintenance, starts_at, ends_at, planned_at, reason, devices, made_by, remained, near)
				VALUES (?, ?, ?, ?, ?, ?, ?, '[]', ?) ON CONFLICT DO NOTHING`,
				number, stamp(r.Start), stamp(r.End), stamp(r.Planned), r.Reason, devices, r.By, near); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE maintenances SET seen_at = ? WHERE number = ? AND seen_at < ?`, stamp(seen), number, stamp(seen))
		return err
	})
}

// ChangeRun writes when a time that is not over is to end and by whom that was moved, what
// it is for and its devices. ErrNotNow when it is over, or when there is none.
func (s *Storage) ChangeRun(r maintenance.Run) error {
	devices, near, err := who(r.Devices, r.Near)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE maintenance_runs SET ends_at = ?, moved_by = ?, reason = ?, devices = ?, near = ? WHERE maintenance = ? AND starts_at = ? AND NOT is_over`,
		stamp(r.End), r.MovedBy, r.Reason, devices, near, r.Window, stamp(r.Start))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return maintenance.ErrNotNow
	}
	return nil
}

// EndRun writes that a time is over, with what is left of it, and queues what is said of
// that: together, or it could be said twice, or not at all. A window that does not come
// again goes with it.
func (s *Storage) EndRun(r maintenance.Run, say []RoutedGroup) error {
	left, err := document(r.Left)
	if err != nil {
		return err
	}
	if r.Left == nil {
		left = "[]"
	}
	now := rfc3339Now()
	return s.db.In(func(tx *database.Tx) error {
		res, err := tx.Exec(`UPDATE maintenance_runs SET is_over = TRUE, remained = ?, more = ? WHERE maintenance = ? AND starts_at = ? AND NOT is_over`,
			left, r.More, r.Window, stamp(r.Start))
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		for _, g := range say {
			snapshot, err := json.Marshal(g.Event)
			if err != nil {
				return err
			}
			for _, sinkID := range g.SinkIDs {
				if _, err := tx.Exec(`INSERT INTO notify_outbox (event_id, sink_id, event_json, subject, body, attempts, next_try_at, state, created_at)
					VALUES (?, ?, ?, ?, ?, 0, ?, 'pending', ?) ON CONFLICT DO NOTHING`,
					g.Event.ID, sinkID, string(snapshot), g.Subject, g.Body, now, now); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`DELETE FROM maintenances WHERE number = ? AND again = '' AND starts_at <= ?`, r.Window, stamp(r.Start)); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM maintenance_runs WHERE is_over AND starts_at < (
			SELECT starts_at FROM maintenance_runs WHERE is_over ORDER BY starts_at DESC LIMIT 1 OFFSET ?)`, keptRuns)
		return err
	})
}

// DeleteMaintenance takes away a window, and leaves the times it was.
func (s *Storage) DeleteMaintenance(number int64) error {
	res, err := s.db.Exec(`DELETE FROM maintenances WHERE number = ?`, number)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return maintenance.ErrGone
	}
	return nil
}

// EventsSince are the events of some sources since a moment, oldest first.
func (s *Storage) EventsSince(sources []string, since time.Time) ([]events.Event, error) {
	var out []events.Event
	for some := range slices.Chunk(sources, 500) {
		args := []any{stamp(since)}
		for _, a := range some {
			args = append(args, a)
		}
		list, err := s.eventsWhere(`ts >= ? AND source IN (`+placeholders(len(some))+`)`, args...)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	slices.SortFunc(out, func(a, b events.Event) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, nil
}

// Opened is the event that opened what another one ends, by what ties the two.
func (s *Storage) Opened(e events.Event) (events.Event, bool, error) {
	opened, err := scanEvent(s.db.QueryRow(`SELECT `+eventColumns+` FROM events WHERE category = ? AND seq < ? AND corr_id = ? AND state = ? ORDER BY seq DESC LIMIT 1`,
		e.Category, e.Seq, e.CorrID, events.StateOpen))
	if errors.Is(err, sql.ErrNoRows) {
		return opened, false, nil
	}
	return opened, err == nil, err
}

// TrapsBefore are the last traps of a sender journalled before one, the last first.
func (s *Storage) TrapsBefore(e events.Event, atMost int) ([]events.Event, error) {
	return s.eventsWhere(`category = ? AND seq < ? AND source = ? ORDER BY seq DESC LIMIT ?`, events.CategoryTrap, e.Seq, e.Source, atMost)
}
