package storage

import "SnmpLens/pkg/database"

// Readings are the tables of the readings, which each database lays out its own way
// (points_postgres.go): whoever copies one into the other (database.Tx.Fill) leaves them to
// CopyReadings.
var Readings = []string{"data_points", "series", "points"}

// CopyReadings writes the readings another database holds, whose sessions are here already,
// and says how many there are. told hears how many are written so far, now and then.
func (s *Storage) CopyReadings(from *database.Tx, told func(int64)) (int64, error) {
	rows, err := from.Query(`SELECT ` + pointColumns + ` FROM data_points` + from.Pick(` ORDER BY id`, ``))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	const atOnce = 10_000
	var all int64
	batch := make([]DataPoint, 0, atOnce)
	write := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := s.writePoints(batch); err != nil {
			return err
		}
		all += int64(len(batch))
		batch = batch[:0]
		told(all)
		return nil
	}
	for rows.Next() {
		p, err := scanPoint(rows)
		if err != nil {
			return all, err
		}
		if batch = append(batch, p); len(batch) == atOnce {
			if err := write(); err != nil {
				return all, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return all, err
	}
	return all, write()
}
