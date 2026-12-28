package storage

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// portTrap journals a linkDown, or a linkUp, of a port of a device, minutes after ten.
func portTrap(t *testing.T, st *Storage, source string, port, minute int, up bool) Joining {
	t.Helper()
	oid := "1.3.6.1.6.3.1.1.5.3"
	if up {
		oid = "1.3.6.1.6.3.1.1.5.4"
	}
	e, err := st.InsertEvent(events.Event{
		Ts:       time.Date(2026, 12, 28, 10, minute, 0, 0, time.UTC).Format(time.RFC3339),
		Category: events.CategoryTrap, Kind: events.KindTrapReceived, Severity: "minor", TitleKey: "k", Source: source, OID: oid,
		DedupKey: "trap|" + source + "|" + oid, Params: map[string]any{"ifIndex": port}, Summary: fmt.Sprintf("port %d of %s", port, source),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	return Joining{Event: e, Subject: incidents.SubjectOf(e, nil, nil)}
}

func openIncident(t *testing.T, st *Storage, d incidents.Draft, with ...Joining) incidents.Incident {
	t.Helper()
	for _, j := range with {
		d.Events = append(d.Events, j.Event.ID)
	}
	if d.Title == "" {
		d.Title = "a port that falls"
	}
	i, err := st.OpenIncident(d, with, "ada")
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func readIncident(t *testing.T, st *Storage, number int64) incidents.Detail {
	t.Helper()
	d, err := st.Incident(number)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// did are the entries of an incident, as one text each.
func did(d incidents.Detail) []string {
	out := []string{}
	for _, e := range d.Entries {
		out = append(out, strings.Join([]string{e.By, e.Did, e.Was, e.Is, e.Text}, ","))
	}
	return out
}

// incidentHolding is the number of the incident an event is in, by the journal.
func incidentHolding(t *testing.T, st *Storage, id string) int64 {
	t.Helper()
	list, err := st.EventsOf([]string{id})
	if err != nil || len(list) != 1 {
		t.Fatalf("%v, %v", list, err)
	}
	return list[0].Incident
}

func TestAnIncidentIsOpenedWithEvents(t *testing.T) {
	st := newTestStorage(t)
	a, b := portTrap(t, st, "10.0.0.7", 3, 5, false), portTrap(t, st, "10.0.0.7", 3, 1, false)
	i := openIncident(t, st, incidents.Draft{Device: "10.0.0.7", Severity: "major", Assignee: "bob", Follows: true, Note: "looking"}, a, b)
	if i.Number == 0 || i.Status != incidents.Open || i.Severity != "major" || i.Assignee != "bob" || !i.Follows || i.OpenedBy != "ada" ||
		i.Events != 2 || i.FirstAt != "2026-12-28T10:01:00Z" || i.LastAt != "2026-12-28T10:05:00Z" || i.RecoveredAt != "" || i.EndedAt != "" {
		t.Errorf("opened as %+v", i)
	}
	d := readIncident(t, st, i.Number)
	if len(d.Members) != 2 || d.Members[0].Event.ID != a.Event.ID || d.Members[0].By != "ada" || d.Members[0].ByItself || d.Members[0].Gone ||
		d.Members[0].Phase != incidents.Begins || d.Members[0].Event.Params["ifIndex"] != 3.0 {
		t.Errorf("holds %+v", d.Members)
	}
	if want := []string{"ada,open,,2,", "ada,note,,,looking"}; !slices.Equal(did(d), want) {
		t.Errorf("history %q", did(d))
	}
	page, err := st.QueryEvents(events.Filter{Incident: i.Number})
	if err != nil || page.Total != 2 || page.Items[0].Incident != i.Number {
		t.Fatalf("the journal says %+v, %v", page, err)
	}
	// Nothing of the journal is changed but that.
	if page.Items[0].Acked || page.Items[0].TakenBy != "" {
		t.Errorf("the event became %+v", page.Items[0])
	}

	if _, err := st.OpenIncident(incidents.Draft{Title: "a", Events: []string{"gone"}}, nil, ""); !errors.Is(err, incidents.ErrNoEvent) {
		t.Errorf("opened with events that are gone: %v", err)
	}
	if _, err := st.OpenIncident(incidents.Draft{}, nil, ""); !errors.Is(err, incidents.ErrNoTitle) {
		t.Errorf("opened with no title: %v", err)
	}
	if page, err := st.QueryIncidents(incidents.Filter{}, nil); err != nil || len(page.Items) != 1 {
		t.Errorf("what was refused left something: %+v, %v", page, err)
	}
	if i := openIncident(t, st, incidents.Draft{Title: "by telephone"}); i.Events != 0 || i.FirstAt != "" {
		t.Errorf("one with no event: %+v", i)
	}
}

// The next events of the same kind come in while it is open, and change nothing else of it.
func TestTheNextEventsComeByThemselves(t *testing.T) {
	st := newTestStorage(t)
	i := openIncident(t, st, incidents.Draft{Follows: true, Severity: "warning"}, portTrap(t, st, "10.0.0.7", 3, 1, false))
	still := openIncident(t, st, incidents.Draft{}, portTrap(t, st, "10.0.0.8", 3, 1, false))
	if keys, err := st.FollowedSubjects(); err != nil || len(keys) != 1 || !keys["link|10.0.0.7|3"] {
		t.Fatalf("follows %v, %v", keys, err)
	}
	up, other, theirs := portTrap(t, st, "10.0.0.7", 3, 6, true), portTrap(t, st, "10.0.0.7", 4, 6, false), portTrap(t, st, "10.0.0.8", 3, 7, false)
	if n, err := st.JoinFollowed([]Joining{up, other, theirs}); err != nil || n != 1 {
		t.Fatalf("%d came, %v", n, err)
	}
	d := readIncident(t, st, i.Number)
	if d.Events != 2 || d.LastAt != "2026-12-28T10:06:00Z" || d.RecoveredAt != "2026-12-28T10:06:00Z" || d.Status != incidents.Open || d.Severity != "warning" || !d.Members[1].ByItself {
		t.Errorf("became %+v", d)
	}
	if len(d.Entries) != 1 {
		t.Errorf("history %q", did(d))
	}
	if incidentHolding(t, st, other.Event.ID) != 0 || incidentHolding(t, st, theirs.Event.ID) != 0 || readIncident(t, st, still.Number).Events != 1 {
		t.Error("an event of another kind came in, or one into an incident that takes none")
	}
	// Routed again after a crash, it is there already.
	if n, err := st.JoinFollowed([]Joining{up}); err != nil || n != 0 || readIncident(t, st, i.Number).Events != 2 {
		t.Errorf("the same one came again: %d, %v", n, err)
	}
	// It falls again: it is not over any more.
	if _, err := st.JoinFollowed([]Joining{portTrap(t, st, "10.0.0.7", 3, 9, false)}); err != nil || readIncident(t, st, i.Number).RecoveredAt != "" {
		t.Errorf("over, once it fell again: %v", err)
	}
	// Resolved, it takes nothing more, and is not opened again.
	if err := st.ChangeIncident(i.Number, []incidents.Edit{{Field: incidents.DidStatus, Was: incidents.Open, Is: incidents.Resolved}}, "the cable", "ada"); err != nil {
		t.Fatal(err)
	}
	late := portTrap(t, st, "10.0.0.7", 3, 20, false)
	if n, err := st.JoinFollowed([]Joining{late}); err != nil || n != 0 || readIncident(t, st, i.Number).Status != incidents.Resolved {
		t.Errorf("one that is resolved took %d, %v", n, err)
	}
	// The next one takes them, and is linked to it.
	next := openIncident(t, st, incidents.Draft{Follows: true, Previous: i.Number}, late)
	if next.Previous != i.Number || readIncident(t, st, i.Number).Next != next.Number {
		t.Errorf("not linked: %+v", next)
	}
	if n, err := st.JoinFollowed([]Joining{portTrap(t, st, "10.0.0.7", 3, 21, true)}); err != nil || n != 1 || readIncident(t, st, next.Number).Events != 2 {
		t.Errorf("the next one took %d, %v", n, err)
	}
}

// A device that sends the same trap for days is counted, and does not fill the database.
func TestAStormIsCountedAndNotKept(t *testing.T) {
	st := newTestStorage(t)
	first := portTrap(t, st, "10.0.0.7", 3, 0, false)
	i := openIncident(t, st, incidents.Draft{Follows: true}, first)
	const n = 700
	var last string
	for from := 0; from < n; from += 50 {
		var batch []Joining
		for range 50 {
			batch = append(batch, portTrap(t, st, "10.0.0.7", 3, 1, false))
		}
		last = batch[49].Event.ID
		if _, err := st.JoinFollowed(batch); err != nil {
			t.Fatal(err)
		}
	}
	d := readIncident(t, st, i.Number)
	if d.Events != n+1 || len(d.Members) > firstMembers+lastMembers+spareMembers || len(d.Members) < firstMembers+lastMembers ||
		d.Members[0].Event.ID != first.Event.ID || d.Members[len(d.Members)-1].Event.ID != last {
		t.Errorf("%d counted, %d kept", d.Events, len(d.Members))
	}
	if page, err := st.QueryEvents(events.Filter{Incident: i.Number, Limit: 1}); err != nil || page.Total != n+1 {
		t.Errorf("the journal has %d of them, %v", page.Total, err)
	}
}

func TestEventsAreMovedAndTakenOut(t *testing.T) {
	st := newTestStorage(t)
	a, b, c := portTrap(t, st, "10.0.0.7", 3, 1, false), portTrap(t, st, "10.0.0.7", 3, 4, true), portTrap(t, st, "10.0.0.9", 1, 8, false)
	one := openIncident(t, st, incidents.Draft{Follows: true}, a, b)
	two := openIncident(t, st, incidents.Draft{Follows: true}, c)
	if one.RecoveredAt == "" {
		t.Errorf("a port that came back is not over: %+v", one)
	}
	// An event is in one at most.
	if n, err := st.JoinIncident(two.Number, []Joining{b, c}, "bob"); err != nil || n != 1 {
		t.Fatalf("%d joined, %v", n, err)
	}
	d1, d2 := readIncident(t, st, one.Number), readIncident(t, st, two.Number)
	if d1.Events != 1 || d1.LastAt != "2026-12-28T10:01:00Z" || d1.RecoveredAt != "" || len(d1.Members) != 1 || d2.Events != 2 || d2.FirstAt != "2026-12-28T10:04:00Z" {
		t.Errorf("moved: %+v and %+v", d1, d2)
	}
	if want := []string{"ada,open,,2,", fmt.Sprintf("bob,remove,%d,1,", two.Number)}; !slices.Equal(did(d1), want) {
		t.Errorf("the first says %q", did(d1))
	}
	if want := []string{"ada,open,,1,", "bob,add,,1,"}; !slices.Equal(did(d2), want) {
		t.Errorf("the second says %q", did(d2))
	}
	// Taken out, the last one of its kind takes the others with it.
	if n, err := st.LeaveIncident(one.Number, []string{a.Event.ID, "nothing"}, "bob"); err != nil || n != 1 {
		t.Fatalf("%d left, %v", n, err)
	}
	if d := readIncident(t, st, one.Number); d.Events != 0 || d.FirstAt != "" || d.LastAt != "" || incidentHolding(t, st, a.Event.ID) != 0 {
		t.Errorf("once empty: %+v", d)
	}
	if keys, _ := st.FollowedSubjects(); !keys["link|10.0.0.9|1"] || !keys["link|10.0.0.7|3"] || len(keys) != 2 {
		t.Errorf("follows %v", keys)
	}
	if n, err := st.JoinFollowed([]Joining{portTrap(t, st, "10.0.0.7", 3, 9, false)}); err != nil || n != 1 || readIncident(t, st, two.Number).Events != 3 {
		t.Errorf("the one it was moved to took %d, %v", n, err)
	}
	if err := st.ChangeIncident(one.Number, []incidents.Edit{{Field: incidents.DidStatus, Was: "open", Is: "closed"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.JoinIncident(one.Number, []Joining{a}, ""); !errors.Is(err, incidents.ErrNotOpen) {
		t.Errorf("a closed one took an event: %v", err)
	}
	if _, err := st.JoinIncident(99, []Joining{a}, ""); !errors.Is(err, incidents.ErrGone) {
		t.Errorf("none took an event: %v", err)
	}
}

func TestWhatIsSaidOfAnIncidentIsChanged(t *testing.T) {
	st := newTestStorage(t)
	n := openIncident(t, st, incidents.Draft{Severity: "minor"}).Number
	change := func(text, field, was, is string) error {
		return st.ChangeIncident(n, []incidents.Edit{{Field: field, Was: was, Is: is}}, text, "bob")
	}
	for _, c := range [][3]string{{"title", "a port that falls", "Port 3"}, {"device", "", "10.0.0.7"}, {"severity", "minor", "critical"},
		{"assignee", "", "eve"}, {"follows", "", "yes"}, {"status", "open", "resolved"}} {
		if err := change("the cable", c[0], c[1], c[2]); err != nil {
			t.Fatalf("%s: %v", c[0], err)
		}
	}
	d := readIncident(t, st, n)
	if d.Title != "Port 3" || d.Device != "10.0.0.7" || d.Severity != "critical" || d.Assignee != "eve" || !d.Follows || d.Status != "resolved" ||
		d.Resolution != "the cable" || d.EndedAt == "" {
		t.Errorf("became %+v", d)
	}
	if got := did(d); len(got) != 7 || got[3] != "bob,severity,minor,critical," || got[6] != "bob,status,open,resolved,the cable" {
		t.Errorf("history %q", got)
	}
	// What is so already is not written again, and what somebody else changed is not changed
	// unawares, nor anything with it.
	if err := change("", "title", "a port that falls", "Port 3"); err != nil {
		t.Errorf("the same title: %v", err)
	}
	if err := st.ChangeIncident(n, []incidents.Edit{{Field: "severity", Was: "critical", Is: "info"}, {Field: "assignee", Was: "", Is: "bob"}}, "", "bob"); !errors.Is(err, incidents.ErrOvertaken) {
		t.Errorf("taken from somebody unawares: %v", err)
	}
	if d := readIncident(t, st, n); len(d.Entries) != 7 || d.Severity != "critical" || d.Assignee != "eve" {
		t.Errorf("half of it was done: %+v", d)
	}
	ended := d.EndedAt
	if err := change("", "status", "resolved", "closed"); err != nil {
		t.Fatal(err)
	}
	if d := readIncident(t, st, n); d.Resolution != "the cable" || d.EndedAt != ended {
		t.Errorf("closed: %+v", d)
	}
	if err := change("", "status", "closed", "open"); err != nil {
		t.Fatal(err)
	}
	if d := readIncident(t, st, n); d.Resolution != "" || d.EndedAt != "" || !strings.Contains(strings.Join(did(d), "\n"), "the cable") {
		t.Errorf("opened again: %+v", d)
	}
	if err := change("", "number", "1", "2"); err == nil {
		t.Error("its number was changed")
	}
	if err := st.NoteIncident(n, "  ", "bob"); !errors.Is(err, incidents.ErrNoNote) {
		t.Errorf("an empty note: %v", err)
	}
	if err := st.NoteIncident(99, "a", "bob"); !errors.Is(err, incidents.ErrGone) {
		t.Errorf("a note in none: %v", err)
	}
}

// What the journal forgets stays readable in the incident, and is said to be gone.
func TestAnIncidentOutlivesTheJournal(t *testing.T) {
	st := newTestStorage(t)
	a, b := portTrap(t, st, "10.0.0.7", 3, 1, false), portTrap(t, st, "10.0.0.7", 3, 2, true)
	i := openIncident(t, st, incidents.Draft{Note: "seen"}, a, b)
	if err := st.DeleteEvents([]string{a.Event.ID}); err != nil {
		t.Fatal(err)
	}
	d := readIncident(t, st, i.Number)
	if d.Events != 2 || len(d.Members) != 2 || !d.Members[0].Gone || d.Members[1].Gone || d.Members[0].Event.Summary != "port 3 of 10.0.0.7" {
		t.Errorf("holds %+v", d.Members)
	}
	if err := st.ClearEvents(); err != nil {
		t.Fatal(err)
	}
	if d := readIncident(t, st, i.Number); !d.Members[1].Gone || len(d.Entries) != 2 || d.RecoveredAt == "" {
		t.Errorf("once the journal is empty: %+v", d)
	}
	if n, err := st.LeaveIncident(i.Number, []string{a.Event.ID}, ""); err != nil || n != 1 || readIncident(t, st, i.Number).Events != 1 {
		t.Errorf("one that is gone is taken out: %d, %v", n, err)
	}

	c := portTrap(t, st, "10.0.0.7", 4, 2, true)
	next := openIncident(t, st, incidents.Draft{Previous: i.Number}, c)
	if err := st.DeleteIncident(i.Number); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Incident(i.Number); !errors.Is(err, incidents.ErrGone) || !errors.Is(st.DeleteIncident(i.Number), incidents.ErrGone) {
		t.Errorf("deleted, it is there: %v", err)
	}
	if d := readIncident(t, st, next.Number); d.Previous != 0 {
		t.Errorf("linked to one that is deleted: %+v", d)
	}
	if err := st.DeleteIncident(next.Number); err != nil || incidentHolding(t, st, c.Event.ID) != 0 {
		t.Errorf("the journal keeps the event, in no incident: %v", err)
	}
	// A number is never given again: somebody has it in a message.
	if again := openIncident(t, st, incidents.Draft{}); again.Number <= next.Number {
		t.Errorf("number %d after %d", again.Number, next.Number)
	}
}

func TestIncidentsAreFiltered(t *testing.T) {
	st := newTestStorage(t)
	a := openIncident(t, st, incidents.Draft{Title: "Port three", Device: "sw1", Severity: "major", Assignee: "bob"}, portTrap(t, st, "10.0.0.7", 3, 1, false))
	b := openIncident(t, st, incidents.Draft{Title: "Port four", Device: "sw2", Severity: "minor", Note: "the CABLE"}, portTrap(t, st, "10.0.0.8", 3, 1, false))
	sys, err := st.InsertEvent(events.Event{Category: events.CategorySystem, Kind: "system.info", TitleKey: "k", Severity: "info"}, "")
	if err != nil {
		t.Fatal(err)
	}
	c := openIncident(t, st, incidents.Draft{Title: "A thing", Severity: "info"}, Joining{Event: sys, Subject: incidents.SubjectOf(sys, nil, nil)})
	e := openIncident(t, st, incidents.Draft{Title: "Nothing yet", Severity: "info"})
	if err := st.ChangeIncident(b.Number, []incidents.Edit{{Field: "status", Was: "open", Is: "closed"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name     string
		f        incidents.Filter
		subjects []string
		want     []int64
	}{
		{"all", incidents.Filter{}, nil, []int64{e.Number, c.Number, b.Number, a.Number}},
		{"open", incidents.Filter{Statuses: []string{"open"}}, nil, []int64{e.Number, c.Number, a.Number}},
		{"closed or resolved", incidents.Filter{Statuses: []string{"closed", "resolved"}}, nil, []int64{b.Number}},
		{"severity", incidents.Filter{MinSeverity: "minor"}, nil, []int64{b.Number, a.Number}},
		{"assignee", incidents.Filter{Assignee: "bob"}, nil, []int64{a.Number}},
		{"nobody's", incidents.Filter{Unassigned: true}, nil, []int64{e.Number, c.Number, b.Number}},
		{"device", incidents.Filter{Device: "sw1"}, nil, []int64{a.Number}},
		{"device, by its events", incidents.Filter{Device: "10.0.0.8"}, nil, []int64{b.Number}},
		{"category", incidents.Filter{Category: "system"}, nil, []int64{c.Number}},
		{"a title", incidents.Filter{Search: "port"}, nil, []int64{b.Number, a.Number}},
		{"a note", incidents.Filter{Search: "cable"}, nil, []int64{b.Number}},
		{"a number", incidents.Filter{Search: fmt.Sprintf("#%d", c.Number)}, nil, []int64{c.Number}},
		{"a name the window knows", incidents.Filter{Search: "core", Labelled: []string{"sw2"}}, nil, []int64{b.Number}},
		{"a quote", incidents.Filter{Search: "'"}, nil, nil},
		{"numbers", incidents.Filter{Numbers: []int64{a.Number, 99}}, nil, []int64{a.Number}},
		{"like", incidents.Filter{Like: []string{"x"}}, []string{"link|10.0.0.8|3"}, []int64{b.Number}},
		{"like nothing", incidents.Filter{Like: []string{"x"}}, nil, nil},
		{"after", incidents.Filter{Before: c.Number}, nil, []int64{b.Number, a.Number}},
		// Somebody held to some devices: what is also of another is not theirs.
		{"within", incidents.Filter{Within: true, Sources: []string{"sw1"}, TrapSources: []string{"10.0.0.7"}}, nil, []int64{a.Number}},
		{"within, no trap", incidents.Filter{Within: true, Sources: []string{"sw1"}}, nil, nil},
		{"within another", incidents.Filter{Within: true, Sources: []string{"sw3"}, TrapSources: []string{"10.0.0.8"}}, nil, nil},
		{"within nothing", incidents.Filter{Within: true}, nil, nil},
	} {
		page, err := st.QueryIncidents(x.f, x.subjects)
		if err != nil {
			t.Errorf("%s: %v", x.name, err)
			continue
		}
		var got []int64
		for _, i := range page.Items {
			got = append(got, i.Number)
		}
		if !slices.Equal(got, x.want) {
			t.Errorf("%s: %v, not %v", x.name, got, x.want)
		}
	}
	page, err := st.QueryIncidents(incidents.Filter{Statuses: []string{"open"}, Limit: 2}, nil)
	if err != nil || !page.More || len(page.Items) != 2 || page.Counts["open"] != 3 || page.Counts["closed"] != 1 {
		t.Errorf("%+v, %v", page, err)
	}
}
