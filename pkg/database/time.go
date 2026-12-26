package database

import (
	"database/sql"
	"fmt"
	"time"
)

// Stamp is a time as a column of either database takes it: in UTC and to the millisecond, so
// that SQLite's, which are texts, sort as times do.
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// Time reads a time into t, the zero one where there is none.
func Time(t *time.Time) sql.Scanner { return scanned{t} }

type scanned struct{ to *time.Time }

func (s scanned) Scan(v any) (err error) {
	switch v := v.(type) {
	case nil:
		*s.to = time.Time{}
	case time.Time:
		*s.to = v.UTC()
	case string:
		*s.to, err = time.Parse(time.RFC3339, v)
	case []byte:
		*s.to, err = time.Parse(time.RFC3339, string(v))
	default:
		err = fmt.Errorf("%T is no time", v)
	}
	return err
}
