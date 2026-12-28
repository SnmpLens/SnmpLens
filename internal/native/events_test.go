package native

import (
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
)

// fakeJournal is the event journal as the Events tab asks it: in memory,
// queried newest first by the filter's rules, a page at a time.
type fakeJournal struct {
	jMu      sync.Mutex
	journal  []events.Event
	seq      int64
	queries  int
	payloads map[string]string
	// refusal is what every write is answered, when there is one.
	refusal error
	// real, when there is one, is a supervision that keeps the journal and the incidents.
	real *engine.Engine
}

func (f *fakeJournal) refuseWrites(err error) {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	f.refusal = err
}

func (f *fakeJournal) writeRefused() error {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	return f.refusal
}

// add journals an event, as the engine does before it emits "event:new".
func (f *fakeJournal) add(e events.Event) events.Event {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	f.seq++
	e.Seq = f.seq
	if e.ID == "" {
		e.ID = fmt.Sprintf("ev-%d", f.seq)
	}
	if e.Ts == "" {
		e.Ts = time.Now().UTC().Format(time.RFC3339)
	}
	f.journal = append(f.journal, e)
	return e
}

func (f *fakeJournal) EventsQuery(filter events.Filter) (events.Page, error) {
	if f.real != nil {
		return f.real.EventsQuery(filter)
	}
	f.jMu.Lock()
	defer f.jMu.Unlock()
	f.queries++
	var match []events.Event
	for _, e := range f.journal {
		if liveMatches(e, filter) {
			match = append(match, e)
		}
	}
	sort.Slice(match, func(i, j int) bool { return match[i].Seq > match[j].Seq })
	page := events.Page{Items: []events.Event{}, Total: len(match)}
	limit := filter.Limit
	if limit == 0 {
		limit = 100
	}
	for _, e := range match {
		if filter.BeforeSeq != 0 && e.Seq >= filter.BeforeSeq {
			continue
		}
		if len(page.Items) == limit {
			page.NextCursor = page.Items[len(page.Items)-1].Seq
			break
		}
		page.Items = append(page.Items, e)
	}
	return page, nil
}

func (f *fakeJournal) EventsPayload(id string) (string, error) {
	if p := f.payloads[id]; p != "" {
		return p, nil
	}
	return `{"pdu":"` + id + `"}`, nil
}

func (f *fakeJournal) EventsCounts() (events.Counts, error) {
	if f.real != nil {
		return f.real.EventsCounts()
	}
	f.jMu.Lock()
	defer f.jMu.Unlock()
	c := events.Counts{UnackedBySev: map[string]int{}, UnackedByCatego: map[string]int{}}
	for _, e := range f.journal {
		if !e.Acked {
			c.Unacked++
			c.UnackedBySev[e.Severity]++
			c.UnackedByCatego[e.Category]++
		}
	}
	return c, nil
}

func (f *fakeJournal) change(ids []string, do func(*events.Event) bool) {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	on := map[string]bool{}
	for _, id := range ids {
		on[id] = true
	}
	kept := f.journal[:0]
	for _, e := range f.journal {
		if ids == nil || on[e.ID] {
			if !do(&e) {
				continue
			}
		}
		kept = append(kept, e)
	}
	f.journal = kept
}

func (f *fakeJournal) EventsAck(ids []string) error {
	if err := f.writeRefused(); err != nil {
		return err
	}
	f.change(ids, func(e *events.Event) bool { e.Acked = true; return true })
	return nil
}

func (f *fakeJournal) EventsAckAll(filter events.Filter) error {
	if f.real != nil {
		return f.real.EventsAckAll(filter)
	}
	if err := f.writeRefused(); err != nil {
		return err
	}
	f.change(nil, func(e *events.Event) bool {
		if liveMatches(*e, filter) {
			e.Acked = true
		}
		return true
	})
	return nil
}

func (f *fakeJournal) TakeEvents(ids []string, held string, mine bool) (n int, err error) {
	if err := f.writeRefused(); err != nil {
		return 0, err
	}
	f.change(ids, func(e *events.Event) bool {
		if e.TakenBy != held {
			return true
		}
		n++
		e.TakenBy, e.TakenAt = "", ""
		if mine {
			e.TakenBy, e.TakenAt = "ana", "2026-12-26T10:00:00Z"
		}
		return true
	})
	return n, nil
}

func (f *fakeJournal) EventsDelete(ids []string) error {
	if f.real != nil {
		return f.real.EventsDelete(ids)
	}
	if err := f.writeRefused(); err != nil {
		return err
	}
	f.change(ids, func(*events.Event) bool { return false })
	return nil
}

func (f *fakeJournal) EventsClear() error {
	if err := f.writeRefused(); err != nil {
		return err
	}
	f.change(nil, func(*events.Event) bool { return false })
	return nil
}

func (f *fakeJournal) acked(id string) bool {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	for _, e := range f.journal {
		if e.ID == id {
			return e.Acked
		}
	}
	return false
}

func (f *fakeJournal) size() int {
	f.jMu.Lock()
	defer f.jMu.Unlock()
	return len(f.journal)
}

// The tab lists the journal newest first, titled in the window's language,
// filtered by Go, and pages with Load more.
func TestTheJournalIsListedAndFiltered(t *testing.T) {
	s := newShell(t, 1280)
	for i := 0; i < 120; i++ {
		s.app.add(events.Event{Category: "trap", Kind: "trap.received", Severity: "info", Source: "10.0.0.1",
			TitleKey: "events.kind.trap.received", Summary: fmt.Sprintf("trap %d", i)})
	}
	s.app.add(events.Event{Category: "reachability", Kind: "reachability.down", Severity: "critical",
		Source: "10.0.0.9", TitleKey: "events.kind.reachability.down",
		Params: map[string]any{"target": "10.0.0.9"}, Summary: "10.0.0.9 stopped responding"})
	s.u.tab.Selected = indexOf(tabEvents)
	p := &s.u.events
	s.settle("the newest page", func() bool { return len(p.items) == 100 && !p.loading })
	if p.total != 121 || p.next == 0 || p.counts.Unacked != 121 {
		t.Errorf("total %d, next %d, unacked %d", p.total, p.next, p.counts.Unacked)
	}
	if got := s.u.eventTitle(p.items[0]); got != "10.0.0.9 is down" && got != "10.0.0.9 stopped responding" {
		t.Errorf("the newest reads %q", got)
	}
	// A key no locale has reads as what was written when it was recorded.
	if got := s.u.eventTitle(events.Event{TitleKey: "events.kind.nothing", Summary: "as recorded"}); got != "as recorded" {
		t.Errorf("an unknown key reads %q", got)
	}
	// What only the English says is not hidden behind a word for them all.
	for _, e := range []events.Event{
		{Kind: events.KindSystemInfo, TitleKey: "events.kind.system.info", Summary: "The trap listener could not bind its port"},
		{Kind: events.KindSystemInfo, TitleKey: "events.kind.system.info", Params: map[string]any{"detail": "x"}, Summary: "The database is the bottleneck"},
		{Kind: events.KindSystemMibLoadFailed, TitleKey: "events.kind.system.mib_load_failed", Summary: "The MIB tree no longer resolves"},
	} {
		if got := s.u.eventTitle(e); got != e.Summary {
			t.Errorf("%q reads %q", e.Summary, got)
		}
	}
	p.list.Position.First = len(p.items) // Load more is under the rows
	s.frame()
	s.push(&p.loadMore)
	s.settle("the next page", func() bool { return len(p.items) == 121 && !p.loading })
	if p.next != 0 {
		t.Error("a cursor past the end")
	}

	// The severity is a minimum, the categories a set, the search Go's.
	s.push(&p.sevs[0]) // critical
	s.settle("the critical", func() bool { return len(p.items) == 1 && !p.loading })
	s.push(&p.sevs[0])
	s.push(&p.cats[2]) // reachability
	s.settle("the reachability", func() bool { return len(p.items) == 1 && !p.loading })
	s.push(&p.cats[2])
	p.search.SetText("trap 11")
	s.frame()
	p.typedAt = time.Now().Add(-time.Second)
	s.settle("the search", func() bool { return len(p.items) == 11 && !p.loading })
}

// What is journalled while the tab is open joins the list when it matches
// the filter; a major or critical one is said wherever the window is.
func TestTheLiveTailFollowsTheFilter(t *testing.T) {
	s := newShell(t, 1280)
	p := &s.u.events
	s.u.tab.Selected = indexOf(tabEvents)
	s.settle("the empty journal", func() bool { return p.shown && !p.loading })
	s.push(&p.sevs[1]) // major and above
	s.settle("the filter", func() bool { return !p.loading && p.filter.MinSeverity == "major" })

	info := s.app.add(events.Event{Category: "trap", Severity: "info", Summary: "a trap"})
	s.u.m.onEvent("event:new", info)
	crit := s.app.add(events.Event{Category: "threshold", Severity: "critical", Summary: "ifInOctets above 90"})
	s.u.m.onEvent("event:new", crit)
	said := s.settle("the live tail", func() bool { return len(p.items) == 1 })
	if p.items[0].ID != crit.ID {
		t.Errorf("listed %s", p.items[0].Summary)
	}
	if len(said) != 1 || said[0] != "ifInOctets above 90" {
		t.Errorf("said %q", said)
	}
	if p.counts.Unacked != 2 {
		t.Errorf("%d unacknowledged", p.counts.Unacked)
	}
	// Sent twice — a page fetched while the emit was in flight — it is
	// listed once.
	s.u.m.onEvent("event:new", crit)
	s.frame()
	if len(p.items) != 1 {
		t.Errorf("%d rows", len(p.items))
	}
}

// A row is acknowledged, several are acknowledged or deleted together, and
// the journal is cleared only once confirmed.
func TestEventsAreAcknowledgedDeletedAndCleared(t *testing.T) {
	s := newShell(t, 1280)
	var ids []string
	for i := 0; i < 3; i++ {
		ids = append(ids, s.app.add(events.Event{Category: "system", Severity: "warning", Summary: fmt.Sprint("e", i), PayloadSize: 10}).ID)
	}
	p := &s.u.events
	s.u.tab.Selected = indexOf(tabEvents)
	s.settle("the journal", func() bool { return len(p.items) == 3 })
	s.push(&p.row(ids[2]).ack)
	s.settle("the ack", func() bool { return s.app.acked(ids[2]) && p.counts.Unacked == 2 })
	if !p.items[0].Acked {
		t.Error("not marked at once")
	}

	s.push(&p.row(ids[1]).sel)
	s.push(&p.row(ids[0]).sel)
	if len(p.selected) != 2 {
		t.Fatalf("%d selected", len(p.selected))
	}
	s.push(&p.bulkDel)
	s.settle("the delete", func() bool { return s.app.size() == 1 && len(p.items) == 1 && len(p.selected) == 0 })

	s.push(&p.row(ids[2]).payload)
	s.settle("the payload", func() bool { return p.payload != nil })
	if p.payload.Text() != `{"pdu":"`+ids[2]+`"}` {
		t.Errorf("payload %q", p.payload.Text())
	}
	s.push(&p.payloadDone)
	if p.payload != nil {
		t.Error("the payload stayed open")
	}

	s.push(&p.clearAll)
	if !p.clearAsked || s.app.size() != 1 {
		t.Fatal("cleared without asking")
	}
	s.push(&p.clearYes)
	s.settle("the clear", func() bool { return s.app.size() == 0 && len(p.items) == 0 && !p.loading })
}

// The live tail's filter is the SQL's: what a reload would not list is not
// added.
func TestTheLiveFilterIsTheQuerys(t *testing.T) {
	e := events.Event{Category: "trap", Severity: "minor", Source: "10.0.0.7", OID: "1.3.6.1.6.3.1.1.5.3", Summary: "linkDown from core"}
	for _, c := range []struct {
		f    events.Filter
		want bool
	}{
		{events.Filter{}, true},
		{events.Filter{Categories: []string{"system"}}, false},
		{events.Filter{MinSeverity: "minor"}, true},
		{events.Filter{MinSeverity: "major"}, false},
		{events.Filter{Search: "LINKDOWN"}, true},
		{events.Filter{Search: "10.0.0.7"}, true},
		{events.Filter{Search: "1.1.5.3"}, true},
		{events.Filter{Search: "router"}, false},
		{events.Filter{UnackedOnly: true}, true},
	} {
		if got := liveMatches(e, c.f); got != c.want {
			t.Errorf("%+v: %v", c.f, got)
		}
	}
}
