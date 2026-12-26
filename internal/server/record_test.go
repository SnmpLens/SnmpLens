package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/team"
	"SnmpLens/pkg/database/dbtest"
)

func newRecord(t *testing.T) *Record {
	t.Helper()
	r, err := OpenRecord(dbtest.Open(t))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// asked is what a question is answered, by what each was about.
func asked(t *testing.T, r *Record, q team.RecordQuestion) (string, []Done) {
	t.Helper()
	list, err := r.Newest(q)
	if err != nil {
		t.Fatal(err)
	}
	var of []string
	for _, d := range list {
		of = append(of, d.About)
	}
	return strings.Join(of, " "), list
}

// written is what the record holds that is like that, the newest first.
func written(t *testing.T, r *Record, like func(Done) bool) []Done {
	t.Helper()
	_, list := asked(t, r, team.RecordQuestion{Most: maxAsked})
	return slices.DeleteFunc(list, func(d Done) bool { return !like(d) })
}

func TestTheRecordIsReadTheNewestFirst(t *testing.T) {
	r := newRecord(t)
	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for i := range 6 {
		d := Done{At: at.Add(time.Duration(i) * time.Minute), Who: "alice", From: "10.0.0.1", What: "x", About: fmt.Sprint("n", i)}
		if i%2 == 0 {
			r.Add(d)
		} else {
			d.Who, d.What, d.Error, d.Code = "Mallory", didSignIn, "no", "refused"
			r.TurnedAway(d)
		}
	}
	got, list := asked(t, r, team.RecordQuestion{Most: 4})
	if got != "n5 n4 n3 n2" {
		t.Errorf("the newest: %s", got)
	}
	if d := list[0]; !d.At.Equal(at.Add(5*time.Minute)) || d.Who != "Mallory" || d.From != "10.0.0.1" || d.What != didSignIn || d.Error != "no" || d.Code != "refused" {
		t.Errorf("%+v", d)
	}
	for _, c := range []struct {
		q    team.RecordQuestion
		want string
	}{
		{team.RecordQuestion{Most: 4, Before: list[3].Seq}, "n1 n0"},
		{team.RecordQuestion{Who: "alice"}, "n4 n2 n0"},
		{team.RecordQuestion{Text: "mallo"}, "n5 n3 n1"},
		{team.RecordQuestion{Text: "N2"}, "n2"},
		{team.RecordQuestion{Text: "nothing like it"}, ""},
		{team.RecordQuestion{Text: "in the words of a window", Did: []string{didSignIn}}, "n5 n3 n1"},
		{team.RecordQuestion{Text: "'; DROP TABLE record; --"}, ""},
	} {
		if got, _ := asked(t, r, c.q); got != c.want {
			t.Errorf("%+v: %q", c.q, got)
		}
	}
}

// Guessing passwords for days does not have the record forget who did what, none of it
// grows for ever, and one line is no longer than another may be.
func TestTheRecordIsBounded(t *testing.T) {
	r := newRecord(t)
	was := recordKeeps
	defer func() { recordKeeps = was }()
	recordKeeps = []keptOf{{itsDoings, 365, 10}, {itsRefusals, 90, 5}, {itsQuestions, 365, 7}}

	r.Add(Done{Who: "alice", What: "session.delete", About: "the-one-looked-for"})
	r.Add(Done{At: time.Now().AddDate(-1, 0, -2), Who: "alice", What: "x", About: "of-the-year-before"})
	long := strings.Repeat("é", 10*maxAbout)
	for range trimRecord {
		r.TurnedAway(Done{Who: long, From: long, What: didSignIn, About: long, Error: long, Code: long})
	}
	_, list := asked(t, r, team.RecordQuestion{Most: maxAsked})
	if len(list) != 8 { // alice's, the five that are kept, and two since
		t.Errorf("%d are kept", len(list))
	}
	if d := list[0]; len([]rune(d.About)) != maxAbout || len([]rune(d.Error)) != maxAbout || len([]rune(d.Who)) != maxName || len([]rune(d.From)) != maxName {
		t.Errorf("a line of %d characters", len([]rune(d.Who+d.From+d.About+d.Error)))
	}
	if got, _ := asked(t, r, team.RecordQuestion{Who: "alice"}); got != "the-one-looked-for" {
		t.Errorf("of alice: %s", got)
	}
	for range 20 {
		r.Add(Done{Who: "bob", What: "x"})
	}
	if err := r.trim(); err != nil {
		t.Fatal(err)
	}
	// An agent that asks all day long pushes out nothing of what people did.
	for range 3 * trimRecord {
		if err := r.Asked(Done{Who: "alice", What: didAgentAsk, About: "snmp_get"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.trim(); err != nil {
		t.Fatal(err)
	}
	if _, list := asked(t, r, team.RecordQuestion{Agents: true}); len(list) != 7 {
		t.Errorf("%d questions of an agent are kept", len(list))
	}
	// Whoever fills it loses their own, and not what the others did.
	if _, list := asked(t, r, team.RecordQuestion{Who: "bob"}); len(list) != 9 {
		t.Errorf("%d of bob's are kept", len(list))
	}
	if got, _ := asked(t, r, team.RecordQuestion{Who: "alice"}); got != "the-one-looked-for" {
		t.Errorf("of alice, once bob has filled it: %s", got)
	}
}
