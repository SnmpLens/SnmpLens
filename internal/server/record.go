package server

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
)

// Record is who did what: who came in, what was changed, what was written to a device,
// and who was not let in. Never a value: a record is read by more people than what it
// is about.
//
// Those who were not let in are counted apart: whoever guesses passwords could otherwise
// have all the rest leave the record.
type Record struct {
	db  *database.DB
	now func() time.Time

	mu     sync.Mutex
	writes int
}

//go:embed tables.sql
var tables string

// recordPart is where it is kept.
var recordPart = database.Part{Name: "server", Steps: []database.Step{{Name: "the record", SQL: tables}}}

// Done is one thing somebody did, or was refused.
type Done = team.Done

// How long what was done is kept, and how much of it at most.
type keptOf struct {
	turnedAway bool
	days, most int
}

var recordKeeps = []keptOf{{false, 2 * 365, 1_000_000}, {true, 90, 100_000}}

const (
	// maxAbout bounds what is written down of what something was about, and why it was
	// not done; maxName the rest.
	maxAbout = 500
	maxName  = 100
	// trimRecord is after how many writes the oldest go.
	trimRecord = 1000
	// maxAsked is how much of it is given at once.
	maxAsked = 1000
)

// OpenRecord is the record a database keeps.
func OpenRecord(db *database.DB) (*Record, error) {
	if err := recordPart.Migrate(db); err != nil {
		return nil, err
	}
	r := &Record{db: db, now: time.Now}
	return r, r.trim()
}

// Add writes one down. What cannot be written is in the log at least.
func (r *Record) Add(d Done) { r.logged(d, r.write(d, false)) }

// TurnedAway writes down that somebody was not let in.
func (r *Record) TurnedAway(d Done) { r.logged(d, r.write(d, true)) }

func (r *Record) logged(d Done, err error) {
	if err != nil {
		line, _ := json.Marshal(d)
		log.Printf("server: the record cannot be written: %v: %s", err, line)
	}
}

func (r *Record) write(d Done, turnedAway bool) error {
	if d.At.IsZero() {
		d.At = r.now()
	}
	d.Who, d.From, d.What, d.Code = shortened(d.Who, maxName), shortened(d.From, maxName), shortened(d.What, maxName), shortened(d.Code, maxName)
	d.About, d.Error = shortened(d.About, maxAbout), shortened(d.Error, maxAbout)
	if _, err := r.db.Exec(`INSERT INTO record (at, who, place, what, about, error, code, turned_away) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		database.Stamp(d.At), d.Who, d.From, d.What, d.About, d.Error, d.Code, turnedAway); err != nil {
		return err
	}
	r.mu.Lock()
	r.writes++
	due := r.writes%trimRecord == 0
	r.mu.Unlock()
	if due {
		if err := r.trim(); err != nil {
			log.Printf("server: the oldest of the record cannot be deleted: %v", err)
		}
	}
	return nil
}

func shortened(s string, most int) string {
	if rs := []rune(s); len(rs) > most {
		return string(rs[:most-1]) + "…"
	}
	return s
}

// trim deletes what is past what is kept.
func (r *Record) trim() error {
	var errs []error
	for _, k := range recordKeeps {
		_, err := r.db.Exec(`DELETE FROM record WHERE turned_away = ? AND (at < ? OR seq <= COALESCE(
			(SELECT seq FROM record WHERE turned_away = ? ORDER BY seq DESC LIMIT 1 OFFSET ?), 0))`,
			k.turnedAway, database.Stamp(r.now().AddDate(0, 0, -k.days)), k.turnedAway, k.most)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Newest is what answers a question, the newest first.
func (r *Record) Newest(q team.RecordQuestion) ([]Done, error) {
	where, args := []string{"TRUE"}, []any{}
	ask := func(clause string, with ...any) { where, args = append(where, clause), append(args, with...) }
	if q.Before > 0 {
		ask("seq < ?", q.Before)
	}
	if q.Who != "" {
		ask("who = ?", q.Who)
	}
	if q.Text != "" {
		of, in, with := []string{}, "%"+q.Text+"%", []any{}
		for _, column := range []string{"who", "place", "about", "error"} {
			of, with = append(of, r.db.Like(column)), append(with, in)
		}
		for _, what := range q.Did[:min(len(q.Did), maxName)] {
			of, with = append(of, "what = ?"), append(with, what)
		}
		ask("("+strings.Join(of, " OR ")+")", with...)
	}
	rows, err := r.db.Query(`SELECT seq, at, who, place, what, about, error, code FROM record WHERE `+strings.Join(where, " AND ")+` ORDER BY seq DESC LIMIT ?`,
		append(args, min(max(cmp.Or(q.Most, 200), 1), maxAsked))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Done{}
	for rows.Next() {
		var d Done
		if err := rows.Scan(&d.Seq, database.Time(&d.At), &d.Who, &d.From, &d.What, &d.About, &d.Error, &d.Code); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
