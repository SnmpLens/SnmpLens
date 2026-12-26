package server

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database"
	"SnmpLens/pkg/logs"
)

// Record is who did what: who came in, what was changed, what was written to a device,
// and who was not let in. Never a value: a record is read by more people than what it
// is about. The questions of the AI agents are in it too, since what a device answers one
// goes to whoever runs the model behind it.
//
// Those who were not let in are counted apart, with what was refused: whoever guesses
// passwords could otherwise have all the rest leave the record. So are the questions of the
// agents, which ask all day long. And past what is kept, it is the lines of whoever has the
// most that go, for the same reason.
type Record struct {
	db  *database.DB
	now func() time.Time

	mu     sync.Mutex
	writes int
	// refused is how many times each was refused something in the hour.
	hour    time.Time
	refused map[string]int
	// wrote is told of each line that was written, nil for nobody.
	wrote func()
}

//go:embed tables.sql
var tables string

// recordPart is where it is kept.
var recordPart = database.Part{Name: "server", Steps: []database.Step{
	{Name: "the record", SQL: tables},
	{Name: "the questions of the AI agents", SQL: `
		ALTER TABLE record ADD COLUMN agent BOOLEAN NOT NULL DEFAULT FALSE;
		CREATE INDEX record_agents ON record (agent, seq);`},
	// Marked one by one and not up to a number: two that are written at once are not always
	// there in the order of theirs.
	{Name: "what was sent to a collector", SQL: `
		ALTER TABLE record ADD COLUMN forwarded BOOLEAN NOT NULL DEFAULT FALSE;
		CREATE INDEX record_unsent ON record (seq) WHERE NOT forwarded;`},
}}

// Done is one thing somebody did, or was refused.
type Done = team.Done

// part is one of those the record is kept in, each with its own bounds.
type part struct{ turnedAway, agent bool }

var (
	itsDoings    = part{}
	itsRefusals  = part{turnedAway: true}
	itsQuestions = part{agent: true}
)

// How long what is in a part is kept, and how much of it at most.
type keptOf struct {
	part
	days, most int
}

var recordKeeps = []keptOf{{itsDoings, 2 * 365, 1_000_000}, {itsRefusals, 90, 100_000}, {itsQuestions, 365, 300_000}}

const (
	// maxAbout bounds what is written down of what something was about, and why it was
	// not done; maxName the rest.
	maxAbout = 500
	maxName  = 100
	// refusedTold is how many refusals of one person are written down in an hour.
	refusedTold = 100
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
func (r *Record) Add(d Done) { r.logged(d, r.write(d, itsDoings)) }

// TurnedAway writes down that somebody was not let in.
func (r *Record) TurnedAway(d Done) { r.logged(d, r.write(d, itsRefusals)) }

// Asked writes down a question of an AI agent, which is not answered when it cannot be.
func (r *Record) Asked(d Done) error { return r.write(d, itsQuestions) }

// Refused writes down what somebody asked for and may not do, with those who were not let in
// and no more than refusedTold an hour of each: it takes nothing to be refused, and the rest of
// the record would leave it for that.
func (r *Record) Refused(d Done) {
	r.mu.Lock()
	if hour := r.now().Truncate(time.Hour); r.hour != hour {
		r.hour, r.refused = hour, map[string]int{}
	}
	r.refused[d.Who]++
	n := r.refused[d.Who]
	r.mu.Unlock()
	if n <= refusedTold {
		r.TurnedAway(d)
	}
}

func (r *Record) logged(d Done, err error) {
	if err != nil {
		line, _ := json.Marshal(d)
		logs.Errorf("server: the record cannot be written: %v: %s", err, line)
	}
}

func (r *Record) write(d Done, in part) error {
	if d.At.IsZero() {
		d.At = r.now()
	}
	d.Who, d.From, d.What, d.Code = shortened(d.Who, maxName), shortened(d.From, maxName), shortened(d.What, maxName), shortened(d.Code, maxName)
	d.About, d.Error = shortened(d.About, maxAbout), shortened(d.Error, maxAbout)
	if err := r.db.In(func(tx *database.Tx) error {
		return tx.QueryRow(`INSERT INTO record (at, who, place, what, about, error, code, turned_away, agent) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING seq`,
			database.Stamp(d.At), d.Who, d.From, d.What, d.About, d.Error, d.Code, in.turnedAway, in.agent).Scan(&d.Seq)
	}); err != nil {
		return err
	}
	kept{d, in}.said()
	r.mu.Lock()
	r.writes++
	due, wrote := r.writes%trimRecord == 0, r.wrote
	r.mu.Unlock()
	if wrote != nil {
		wrote()
	}
	if due {
		if err := r.trim(); err != nil {
			logs.Warnf("server: the oldest of the record cannot be deleted: %v", err)
		}
	}
	return nil
}

// kept is a line of it with the part it is in.
type kept struct {
	Done
	part
}

// said has it in the log as well, by the number it has here: the log is read where the rest of
// what a computer does is, and the record in a window.
func (d kept) said() {
	level := slog.LevelInfo
	if d.turnedAway || d.Error != "" {
		level = slog.LevelWarn
	} else if d.agent {
		level = slog.LevelDebug
	}
	logs.Say(level, d.What, "record", strconv.FormatInt(d.Seq, 10), "who", d.Who, "from", d.From, "about", d.About, "error", d.Error, "code", d.Code)
}

// unsent is the oldest of what no collector was sent.
func (r *Record) unsent(most int) (list []kept, err error) {
	rows, err := r.db.Query(`SELECT seq, at, who, place, what, about, error, code, turned_away, agent FROM record WHERE NOT forwarded ORDER BY seq LIMIT ?`, most)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d kept
		if err := rows.Scan(&d.Seq, database.Time(&d.At), &d.Who, &d.From, &d.What, &d.About, &d.Error, &d.Code, &d.turnedAway, &d.agent); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// sent marks some as sent.
func (r *Record) sent(list []kept) error {
	numbers := make([]any, len(list))
	for i, d := range list {
		numbers[i] = d.Seq
	}
	_, err := r.db.Exec(`UPDATE record SET forwarded = TRUE WHERE seq IN (?`+strings.Repeat(", ?", len(list)-1)+`)`, numbers...)
	return err
}

// waiting is how many no collector was sent.
func (r *Record) waiting() (n int, err error) {
	err = r.db.QueryRow(`SELECT COUNT(*) FROM record WHERE NOT forwarded`).Scan(&n)
	return n, err
}

func shortened(s string, most int) string {
	if rs := []rune(s); len(rs) > most {
		return string(rs[:most-1]) + "…"
	}
	return s
}

// trim deletes what is past what is kept: what is old, then the oldest of whoever has the most.
func (r *Record) trim() error {
	var errs []error
	for _, k := range recordKeeps {
		_, err := r.db.Exec(`DELETE FROM record WHERE turned_away = ? AND agent = ? AND at < ?`, k.turnedAway, k.agent, database.Stamp(r.now().AddDate(0, 0, -k.days)))
		errs = append(errs, err, r.trimMost(k))
	}
	return errors.Join(errs...)
}

func (r *Record) trimMost(k keptOf) error {
	for {
		var all int
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM record WHERE turned_away = ? AND agent = ?`, k.turnedAway, k.agent).Scan(&all); err != nil || all <= k.most {
			return err
		}
		// Those who were not let in say whichever name they like: they go by the place.
		by := "who"
		if k.turnedAway {
			by = "place"
		}
		var most string
		var has int
		if err := r.db.QueryRow(`SELECT `+by+`, COUNT(*) FROM record WHERE turned_away = ? AND agent = ? GROUP BY `+by+` ORDER BY COUNT(*) DESC, `+by+` LIMIT 1`, k.turnedAway, k.agent).
			Scan(&most, &has); err != nil {
			return err
		}
		if _, err := r.db.Exec(`DELETE FROM record WHERE seq IN (SELECT seq FROM record WHERE turned_away = ? AND agent = ? AND `+by+` = ? ORDER BY seq LIMIT ?)`,
			k.turnedAway, k.agent, most, min(all-k.most, max(1, has/2))); err != nil {
			return err
		}
	}
}

// Newest is what answers a question, the newest first.
func (r *Record) Newest(q team.RecordQuestion) ([]Done, error) {
	where, args := []string{"agent = ?"}, []any{q.Agents}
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
