package storage

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"

	"SnmpLens/pkg/database"
)

// The history of what was asked of devices. An entry is a document its window wrote, kept
// whole, with a few of its fields beside it.

// maxHistoryEntries caps how many query-history rows are retained, and maxHistoryBytes what
// they weigh together, the newest apart.
const (
	maxHistoryEntries = 2000
	maxHistoryBytes   = 4 << 30
)

// historyTrimInterval trims the table only once every N saves, so the common
// per-operation write path stays a single INSERT (the cap is soft: the table
// may briefly exceed maxHistoryEntries by up to this many rows).
const historyTrimInterval = 128

// HistoryCut is the field that says an entry was listed without its results.
const HistoryCut = "cut"

// historyWhole is how long an entry is listed whole, in bytes.
const historyWhole = 4096

// newestHistory orders the history, the newest first: by when each entry was made, whatever
// time it says.
func (s *Storage) newestHistory() string { return s.db.Pick("rowid", "seq") }

// trimHistory keeps the newest entries, up to that many and that much together. A walk's
// results are megabytes.
func (s *Storage) trimHistory(entries, bytes int64) {
	order := s.newestHistory()
	// octet_length reads neither what SQLite keeps on other pages nor what PostgreSQL keeps
	// apart: the length alone is asked for.
	s.db.Exec(`DELETE FROM query_history WHERE `+order+` <= COALESCE((
		SELECT at FROM (
			SELECT `+order+` AS at, ROW_NUMBER() OVER (ORDER BY `+order+` DESC) AS n,
			       SUM(octet_length(data)) OVER (ORDER BY `+order+` DESC) AS weight
			FROM query_history) AS kept
		WHERE n > ? OR (weight > ? AND n > 1) ORDER BY at DESC LIMIT 1), 0)`,
		entries, bytes)
}

// historyRow is an entry as the table has it: the entry, and what it is listed as when it is
// long, which is itself without its results.
func (s *Storage) historyRow(entry map[string]any) (row []any, err error) {
	id, _ := entry["id"].(string)
	if id == "" {
		return nil, fmt.Errorf("history entry missing id")
	}
	ts, _ := entry["timestamp"].(string)
	op, _ := entry["operation"].(string)
	success, _ := entry["success"].(bool)
	data, err := document(entry)
	if err != nil {
		return nil, fmt.Errorf("marshal history entry: %w", err)
	}
	var head any
	if len(data) > historyWhole && entry["totalResults"] != nil {
		short := maps.Clone(entry)
		delete(short, "results")
		short[HistoryCut] = true
		if head, err = document(short); err != nil {
			return nil, err
		}
	}
	return []any{id, s.instant(ts, rfc3339Now()), op, boolToInt(success), data, head}, nil
}

// insertHistory writes an entry over the one of the same ID, and makes it the newest.
func (s *Storage) insertHistory() string {
	const row = ` INTO query_history (id, timestamp, operation, success, data, head) VALUES (?, ?, ?, ?, ?, ?)`
	return s.db.Pick(`INSERT OR REPLACE`+row, `INSERT`+row+` ON CONFLICT (id) DO UPDATE SET seq = DEFAULT,
		timestamp = excluded.timestamp, operation = excluded.operation, success = excluded.success, data = excluded.data, head = excluded.head`)
}

// SaveHistory inserts (or replaces) a single query-history entry. The full
// entry is stored as JSON in the data column; id/timestamp/operation/success
// are also extracted into their own columns for ordering and filtering.
func (s *Storage) SaveHistory(entry map[string]any) error {
	row, err := s.historyRow(entry)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(s.insertHistory(), row...); err != nil {
		return fmt.Errorf("save history: %w", err)
	}
	// Trim only periodically to keep the hot write path a single INSERT.
	s.mu.Lock()
	s.historySaves++
	shouldTrim := s.historySaves%historyTrimInterval == 0
	s.mu.Unlock()
	if shouldTrim {
		s.trimHistory(maxHistoryEntries, maxHistoryBytes)
	}
	return nil
}

// LoadHistory returns all persisted history entries, newest first, decoded
// from their JSON blobs.
func (s *Storage) LoadHistory() ([]map[string]any, error) {
	return s.history(`SELECT data FROM query_history ORDER BY ` + s.newestHistory() + ` DESC`)
}

// RecentHistory lists the newest n entries of the history, newest first, all of them
// when n is negative. One that is long and says how many results it has comes without
// them, marked HistoryCut: a list shows none, and a walk's are megabytes.
func (s *Storage) RecentHistory(n int) ([]map[string]any, error) {
	if n < 0 {
		n = math.MaxInt32
	}
	head := `COALESCE(head, data)`
	if s.db.Kind() == database.SQLite {
		// An entry from before there was a head is cut as it is read.
		head = fmt.Sprintf(`COALESCE(head, CASE WHEN length(data) > %d AND json_valid(data) AND json_extract(data, '$.totalResults') IS NOT NULL
			THEN json_set(json_remove(data, '$.results'), '$.%s', json('true')) ELSE data END)`, historyWhole, HistoryCut)
	}
	return s.history(`SELECT `+head+` FROM query_history ORDER BY `+s.newestHistory()+` DESC LIMIT ?`, n)
}

// HistoryEntry is one entry of the history, whole, nil when it is no longer kept.
func (s *Storage) HistoryEntry(id string) (map[string]any, error) {
	list, err := s.history(`SELECT data FROM query_history WHERE id = ?`, id)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return list[0], nil
}

func (s *Storage) history(query string, args ...any) ([]map[string]any, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []map[string]any{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			continue // skip corrupt rows rather than failing the whole load
		}
		entries = append(entries, m)
	}
	return entries, rows.Err()
}

// DeleteHistoryEntry removes a single history entry by id.
func (s *Storage) DeleteHistoryEntry(id string) error { return s.DeleteHistoryEntries([]string{id}) }

// DeleteHistoryEntries removes several history entries in one transaction.
func (s *Storage) DeleteHistoryEntries(ids []string) error {
	return s.eachOf(ids, `DELETE FROM query_history WHERE id = ?`)
}

// eachOf runs one statement for each of some identifiers, in one transaction.
func (s *Storage) eachOf(ids []string, query string) error {
	if len(ids) == 0 {
		return nil
	}
	return s.db.In(func(tx *database.Tx) error {
		stmt, err := tx.Prepare(query)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if _, err := stmt.Exec(id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClearHistory removes every history entry.
func (s *Storage) ClearHistory() error {
	_, err := s.db.Exec(`DELETE FROM query_history`)
	return err
}

// CountHistory returns the number of persisted history entries.
func (s *Storage) CountHistory() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM query_history`).Scan(&n)
	return n, err
}

// ImportHistoryEntries bulk-inserts entries; used for the localStorage
// migration and for JSON import from the UI. One that is none is left out.
func (s *Storage) ImportHistoryEntries(entries []map[string]any) error {
	if len(entries) == 0 {
		return nil
	}
	if err := s.db.In(func(tx *database.Tx) error {
		stmt, err := tx.Prepare(s.insertHistory())
		if err != nil {
			return err
		}
		for _, entry := range entries {
			row, err := s.historyRow(entry)
			if err != nil {
				continue
			}
			if _, err := stmt.Exec(row...); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.trimHistory(maxHistoryEntries, maxHistoryBytes)
	return nil
}
