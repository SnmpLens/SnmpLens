package storage

import (
	"encoding/json"

	"SnmpLens/pkg/events"
)

// Alert is something wrong with a device that nobody has acknowledged: its
// newest event, and how many said the same.
type Alert struct {
	Event events.Event `json:"event"`
	Count int          `json:"count"`
}

// SourceAlerts are the alerts of one source of events.
type SourceAlerts struct {
	Source string `json:"source"`
	// Total counts the alerts, Newest holds the first of them.
	Total  int     `json:"total"`
	Newest []Alert `json:"newest"`
}

// maxAlertsShown is how many alerts of one source are given whole.
const maxAlertsShown = 20

// openAlerts gives, for each alert of some sources, its newest event and how
// many events it is. The sources are one parameter, a JSON list: a device
// answers on as many addresses as it has interfaces.
//
// An alert that ended by itself is none: a link whose linkUp came after its
// linkDown, a reading back in its band. A linkDown that names no interface
// cannot be ended, and a linkUp is never an alert.
func (s *Storage) openAlerts() string {
	return `
WITH mine AS (SELECT value AS source FROM ` + s.eachIn("?1") + `),
links AS (
	SELECT seq, source, acked, ltrim(oid, '.') = '1.3.6.1.6.3.1.1.5.3' AS down,
	       COALESCE(` + s.db.Pick(`json_extract(params, '$.ifIndex')`, `params ->> 'ifIndex'`) + `, '') AS port
	FROM events
	WHERE category = 'trap' AND source IN (SELECT source FROM mine)
	  AND oid IN ('1.3.6.1.6.3.1.1.5.3', '.1.3.6.1.6.3.1.1.5.3', '1.3.6.1.6.3.1.1.5.4', '.1.3.6.1.6.3.1.1.5.4')),
ups AS (SELECT source, port, MAX(seq) AS seq FROM links WHERE NOT down AND port <> '' GROUP BY source, port)
SELECT l.source, MAX(l.seq) AS newest, COUNT(*)
FROM links l LEFT JOIN ups u ON u.source = l.source AND u.port = l.port
WHERE l.down AND l.acked = 0 AND l.seq > COALESCE(u.seq, 0)
GROUP BY l.source, l.port
UNION ALL
SELECT source, MAX(seq), COUNT(*)
FROM events
WHERE category = 'trap' AND acked = 0 AND source IN (SELECT source FROM mine)
  AND COALESCE(ltrim(oid, '.'), '') NOT IN ('1.3.6.1.6.3.1.1.5.3', '1.3.6.1.6.3.1.1.5.4')
GROUP BY source, oid
UNION ALL
SELECT source, MAX(seq), COUNT(*)
FROM events
WHERE category = 'threshold' AND state = 'open' AND acked = 0 AND source IN (SELECT source FROM mine)
  AND COALESCE(corr_id, '') NOT IN (
	SELECT corr_id FROM events WHERE category = 'threshold' AND state = 'resolved' AND corr_id IS NOT NULL)
GROUP BY source, dedup_key
ORDER BY 2 DESC`
}

// eachIn is the table of the elements of a JSON list, in its column value.
func (s *Storage) eachIn(list string) string {
	return s.db.Pick(`json_each(`+list+`)`, `json_array_elements_text(`+list+`::json)`)
}

// OpenAlerts are the alerts of some sources, those that have any, the newest
// first.
func (s *Storage) OpenAlerts(sources []string) ([]SourceAlerts, error) {
	out := []SourceAlerts{}
	if len(sources) == 0 {
		return out, nil
	}
	list, err := json.Marshal(sources)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(s.openAlerts(), string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := map[string]int{}
	type place struct{ source, alert int }
	wanted := map[int64]place{}
	seqs := []int64{}
	for rows.Next() {
		var source string
		var seq int64
		var count int
		if err := rows.Scan(&source, &seq, &count); err != nil {
			return nil, err
		}
		i, ok := at[source]
		if !ok {
			i = len(out)
			at[source] = i
			out = append(out, SourceAlerts{Source: source})
		}
		a := &out[i]
		if a.Total++; a.Total <= maxAlertsShown {
			wanted[seq] = place{i, len(a.Newest)}
			seqs = append(seqs, seq)
			a.Newest = append(a.Newest, Alert{Count: count})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	if list, err = json.Marshal(seqs); err != nil {
		return nil, err
	}
	rows, err = s.db.Query(`SELECT `+eventColumns+` FROM events
		WHERE seq IN (SELECT `+s.db.Pick("value", "value::bigint")+` FROM `+s.eachIn("?")+` AS list)`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		p := wanted[e.Seq]
		out[p.source].Newest[p.alert].Event = e
	}
	return out, rows.Err()
}
