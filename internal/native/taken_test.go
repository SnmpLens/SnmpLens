package native

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
)

// journalOf has the Events tab open on n events, in a window whose person has this role.
func journalOf(t *testing.T, role accounts.Role, n int) (*shell, []string) {
	s := newMember(t, 1280, role)
	var ids []string
	for i := range n {
		ids = append(ids, s.app.add(events.Event{Category: "reachability", Severity: "critical", Source: "10.0.0.1", Summary: fmt.Sprint("e", i)}).ID)
	}
	s.u.tab.Selected = indexOf(tabEvents)
	s.settle("the journal", func() bool { return len(s.u.events.items) == n && !s.u.events.loading })
	return s, ids
}

// journalDone is what the server says once something was done to events by anybody, with
// nothing asked of the journal a moment ago.
func (s *shell) journalDone() {
	s.u.events.looked = time.Time{}
	s.u.m.onEvent("event:changed")
}

// On a server an event says who sees to it: whoever is here takes one, several, or gives
// them back, and takes over from somebody else.
func TestAnEventIsTakenInCharge(t *testing.T) {
	s, ids := journalOf(t, accounts.Operator, 3)
	p := &s.u.events
	at := func(i int) events.Event { return p.items[len(p.items)-1-i] }
	s.wants("Taken or not")
	s.push(&p.row(ids[2]).take)
	if at(2).TakenBy != "ana" {
		t.Error("not marked at once")
	}
	s.settle("the journal's own", func() bool { return at(2).TakenAt == "2026-12-26T10:00:00Z" || s.app.takenBy(ids[2]) == "ana" })
	s.wants("You")

	// Somebody else took another.
	s.app.change(ids[:1], func(e *events.Event) bool { e.TakenBy, e.TakenAt = "bob", "2026-12-26T09:00:00Z"; return true })
	s.journalDone()
	s.settle("his", func() bool { return at(0).TakenBy == "bob" })
	s.wants("bob")
	if tip := s.u.takenTip(at(0)); tip != "Taken by bob, "+eventTime("2026-12-26T09:00:00Z")+". Click to take it over." {
		t.Errorf("the tip reads %q", tip)
	}
	s.push(&p.row(ids[0]).take)
	s.settle("taken over", func() bool { return s.app.takenBy(ids[0]) == "ana" })
	s.push(&p.row(ids[0]).take)
	s.settle("given back", func() bool { return s.app.takenBy(ids[0]) == "" && at(0).TakenBy == "" })

	// Several: taken when one of them is not hers, given back when all are.
	s.push(&p.row(ids[0]).sel)
	s.push(&p.row(ids[2]).sel)
	s.wants("Take")
	s.push(&p.bulkTake)
	s.settle("both", func() bool { return s.app.takenBy(ids[0]) == "ana" && s.app.takenBy(ids[2]) == "ana" })
	s.push(&p.row(ids[0]).sel)
	s.push(&p.row(ids[2]).sel)
	s.wants("Give back")
	s.push(&p.bulkTake)
	s.settle("neither", func() bool { return s.app.takenBy(ids[0]) == "" && s.app.takenBy(ids[2]) == "" })
	if len(p.selected) != 0 {
		t.Errorf("%d still ticked", len(p.selected))
	}

	// The filter.
	s.app.change(ids[1:2], func(e *events.Event) bool { e.TakenBy = "ana"; return true })
	for choice, want := range map[int][]string{takenByMe: {ids[1]}, takenByNobody: {ids[2], ids[0]}} {
		p.taken.Choose(choice)
		s.settle("the filter", func() bool { return !p.loading && slices.Equal(eventIDs(p.items), want) })
	}
}

func eventIDs(items []events.Event) (ids []string) {
	for _, e := range items {
		ids = append(ids, e.ID)
	}
	return ids
}

func (f *fakeJournal) takenBy(id string) string {
	page, _ := f.EventsQuery(events.Filter{IDs: []string{id}})
	if len(page.Items) == 0 {
		return ""
	}
	return page.Items[0].TakenBy
}

// What others do to events shows here without the rows moving under the pointer: one
// they acknowledged stays where it is however the list is filtered, one they deleted
// goes, and what is ticked stays ticked.
func TestWhatOthersDoToEventsIsFollowed(t *testing.T) {
	s, ids := journalOf(t, accounts.Admin, 4)
	p := &s.u.events
	s.tick(&p.unacked)
	s.settle("the filter", func() bool { return p.filter.UnackedOnly && !p.loading })
	s.push(&p.row(ids[1]).sel)
	s.push(&p.row(ids[3]).sel)
	s.app.change(ids[1:3], func(e *events.Event) bool {
		e.Acked, e.AckedBy, e.AckedAt = true, "bob", "2026-12-26T09:00:00Z"
		return e.ID == ids[1]
	})
	s.journalDone()
	s.settle("what he did", func() bool { return len(p.items) == 3 && p.items[1].Acked })
	if want := []string{ids[3], ids[1], ids[0]}; !slices.Equal(eventIDs(p.items), want) || p.total != 3 {
		t.Errorf("listed %v of %d, want %v", eventIDs(p.items), p.total, want)
	}
	if !slices.Equal(p.selectedIDs(), []string{ids[3], ids[1]}) {
		t.Errorf("ticked %v", p.selectedIDs())
	}
	if tip := s.u.ackedTip(p.items[1]); tip != "Acknowledged by bob, "+eventTime("2026-12-26T09:00:00Z") {
		t.Errorf("the tip reads %q", tip)
	}
	s.settle("the count", func() bool { return p.counts.Unacked == 2 })

	// A storm of acknowledgements is one question a moment.
	asked := s.app.queriesAsked()
	p.looked = time.Now()
	for range 20 {
		s.u.m.onEvent("event:changed")
		s.frame()
	}
	if n := s.app.queriesAsked() - asked; n > 0 {
		t.Errorf("%d questions in a moment", n)
	}

	// The connection comes back: what was journalled meanwhile was told to nobody.
	missed := s.app.add(events.Event{Category: "trap", Severity: "info", Summary: "while away"})
	s.u.m.onEvent("backend:changed")
	s.settle("what was missed", func() bool { return len(p.items) > 0 && p.items[0].ID == missed.ID })
}

func (f *fakeJournal) queriesAsked() int {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	return f.queries
}

// What was marked at once and refused is shown as it is again.
func TestARefusedAcknowledgementIsTakenBack(t *testing.T) {
	s, ids := journalOf(t, accounts.Operator, 1)
	p := &s.u.events
	s.app.refuseWrites(team.NotYours)
	s.push(&p.row(ids[0]).ack)
	p.looked = time.Time{}
	if said := s.settle("as it is", func() bool { return !p.items[0].Acked }); !slices.Contains(said, "Your account may not do this") {
		t.Errorf("said %q", said)
	}
}

// With the server away nothing can be read of what became of them, so what was not done
// is not shown as done: an event acknowledged on this screen alone is nobody's.
func TestNothingIsDoneToEventsWhileTheServerIsAway(t *testing.T) {
	s, ids := journalOf(t, accounts.Admin, 3)
	p := &s.u.events
	was := slices.Clone(p.items)
	s.app.isAt(atServer(accounts.Admin, lostWith(team.Away)))
	s.settle("the server gone", s.u.away)
	s.app.refuseWrites(team.Away)
	asked := s.app.queriesAsked()
	for what, do := range map[string]func(){
		"acknowledged": func() { s.push(&p.row(ids[1]).ack) },
		"taken":        func() { s.push(&p.row(ids[1]).take) },
		"deleted": func() {
			s.push(&p.row(ids[0]).sel)
			s.push(&p.row(ids[1]).sel)
			s.push(&p.bulkDel)
		},
		"all acknowledged": func() { s.push(&p.ackAll) },
		"cleared": func() {
			s.push(&p.clearAll)
			s.push(&p.clearYes)
		},
	} {
		from := len(s.said)
		do()
		s.settle(what, func() bool { return len(s.said) > from && reflect.DeepEqual(p.items, was) && p.total == len(was) })
		if said := s.said[from:]; !slices.Equal(said, []string{"The server cannot be reached"}) {
			t.Errorf("%s: said %q", what, said)
		}
	}
	if n := s.app.queriesAsked() - asked; n > 0 {
		t.Errorf("%d questions to a server that is away", n)
	}
}

// Whoever only reads is offered nothing the server refuses.
func TestAReaderIsOfferedToReadTheJournal(t *testing.T) {
	for _, c := range []struct {
		role                     accounts.Role
		ticks, takes, acks, more bool
	}{{accounts.Reader, false, false, false, false}, {accounts.Operator, true, true, true, false}, {accounts.Admin, true, true, true, true}} {
		s, ids := journalOf(t, c.role, 1)
		p := &s.u.events
		r := p.row(ids[0])
		if s.shows(&r.sel) != c.ticks || s.shows(&r.take) != c.takes || s.shows(&r.ack) != c.acks || s.shows(&r.try) != c.more {
			t.Errorf("%s: ticks %v, takes %v, acknowledges %v, tries a rule %v", c.role, s.shows(&r.sel), s.shows(&r.take), s.shows(&r.ack), s.shows(&r.try))
		}
		s.push(&p.clearAll)
		if p.clearAsked != c.more {
			t.Errorf("%s: asked to clear the journal: %v", c.role, p.clearAsked)
		}
	}
}
