package native

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// fakeIncidents answers with the supervision the journal has, as somebody of this name, or
// has none.
type fakeIncidents struct {
	// stops is what stops with some devices, nothing being known of the network when it is nil.
	stops   func(addresses []string) (app.Outage, error)
	journal *fakeJournal
	incMu   sync.Mutex
	as_     string
	names   []string
	fails   error
}

func (f *fakeIncidents) theirs() (*engine.Engine, string, error) {
	f.incMu.Lock()
	defer f.incMu.Unlock()
	return f.journal.real, f.as_, f.fails
}

func (f *fakeIncidents) Incidents(q incidents.Filter) (incidents.Page, error) {
	eng, _, err := f.theirs()
	if eng == nil || err != nil {
		return incidents.Page{}, err
	}
	return eng.IncidentsQuery(q)
}

func (f *fakeIncidents) Incident(number int64) (incidents.Detail, error) {
	eng, _, err := f.theirs()
	if eng == nil || err != nil {
		return incidents.Detail{}, err
	}
	return eng.IncidentRead(number)
}

func (f *fakeIncidents) OpenIncident(d incidents.Draft) (incidents.Incident, error) {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return incidents.Incident{}, err
	}
	return eng.IncidentOpen(d, by)
}

func (f *fakeIncidents) JoinIncident(number int64, ids []string) (int, error) {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return 0, err
	}
	return eng.IncidentJoin(number, ids, by)
}

func (f *fakeIncidents) LeaveIncident(number int64, ids []string) (int, error) {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return 0, err
	}
	return eng.IncidentLeave(number, ids, by)
}

func (f *fakeIncidents) ChangeIncident(number int64, edits []incidents.Edit, text string) error {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return err
	}
	return eng.IncidentChange(number, edits, text, by)
}

func (f *fakeIncidents) NoteIncident(number int64, text string) error {
	eng, by, err := f.theirs()
	if eng == nil || err != nil {
		return err
	}
	return eng.IncidentNote(number, text, by)
}

func (f *fakeIncidents) DeleteIncident(number int64) error {
	eng, _, err := f.theirs()
	if eng == nil || err != nil {
		return err
	}
	return eng.IncidentDelete(number)
}

func (f *fakeIncidents) People() ([]string, error) { return f.names, nil }

// noSecrets is a store with nothing in it: these tests keep no credential.
type noSecrets struct{}

func (noSecrets) Get(string) (string, error) { return "", nil }
func (noSecrets) Set(string, string) error   { return nil }
func (noSecrets) Delete(string) error        { return nil }
func (noSecrets) Backend() string            { return "none" }

// telling passes on to the window what the supervision says.
type telling struct{ m *model }

func (e telling) Emit(name string, data ...any) { e.m.onEvent(name, data...) }

// supervised is a window with a supervision of its own, on the Events tab.
func supervised(t *testing.T, width int) *shell {
	t.Helper()
	s := newShell(t, width)
	s.size.Y = 1000
	eng := engine.New(engine.Options{DataDir: t.TempDir(), Secrets: noSecrets{}, Emitter: telling{s.u.m}})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	s.app.fakeJournal.real = eng
	s.u.m.started = true
	s.u.tab.Selected = indexOf(tabEvents)
	return s
}

const (
	linkDownOID = "1.3.6.1.6.3.1.1.5.3"
	linkUpOID   = "1.3.6.1.6.3.1.1.5.4"
)

// port journals what a switch says of one of its ports, minutes ago.
func (s *shell) port(source string, port string, up bool, ago time.Duration) {
	s.t.Helper()
	oid, severity := linkDownOID, "minor"
	if up {
		oid, severity = linkUpOID, "info"
	}
	s.app.fakeJournal.real.Journal(events.Event{Ts: time.Now().Add(-ago).UTC().Format(time.RFC3339Nano), Category: events.CategoryTrap, Kind: events.KindTrapReceived,
		Severity: severity, State: events.StateOneshot, Source: source, OID: oid, Params: map[string]any{"ifIndex": port, "source": source, "pduType": "SNMPv2-Trap", "version": "v2c", "varbinds": 3},
		TitleKey: "events.kind.trap.received", Summary: "a trap of " + source, DedupKey: "trap|" + source + "|" + oid})
}

// ticked ticks the rows of the journal, the newest first, and waits for the bar.
func (s *shell) ticked(rows ...int) {
	s.t.Helper()
	for _, row := range rows {
		s.push(&s.u.events.row(s.u.events.items[row].ID).sel)
	}
	s.frame()
	if len(s.u.events.selected) != len(rows) {
		s.t.Fatalf("%d ticked, not %d", len(s.u.events.selected), len(rows))
	}
}

// opens opens an incident from the rows ticked, as proposed, and waits for its panel.
func (s *shell) opens(rows ...int) *incidentPane {
	s.t.Helper()
	p := &s.u.incidents
	s.ticked(rows...)
	s.push(&s.u.events.bulkIncident)
	if p.form == nil {
		s.t.Fatal("no form")
	}
	s.push(&p.form.save)
	s.settle("the incident", func() bool { return p.form == nil && p.pane != nil && p.pane.known })
	return p.pane
}

func (s *shell) journalled(n int) {
	s.t.Helper()
	s.settle("the journal", func() bool { return len(s.u.events.items) == n && !s.u.events.loading && s.u.incidents.known })
}

// From the journal to the end of it: events ticked open one, the next of the same kind come
// into it by themselves, a note is written, it is resolved, and its events acknowledged.
func TestAnIncidentFromTheJournalToItsEnd(t *testing.T) {
	s := supervised(t, 1500)
	p := &s.u.incidents
	s.port("10.0.0.7", "3", false, 10*time.Minute)
	s.port("10.0.0.7", "3", true, 8*time.Minute)
	s.port("10.0.0.7", "9", false, 7*time.Minute)
	s.journalled(3)
	if p.ever() {
		t.Error("there is one already")
	}
	s.wants("No open incident", "New incident")

	s.ticked(1, 2)
	s.push(&s.u.events.bulkIncident)
	f := p.form
	if f == nil || !f.follows.Value || !strings.Contains(f.title.Text(), "ifIndex 3") || !strings.Contains(f.title.Text(), "10.0.0.7") ||
		f.devices[f.device.Selected] != "10.0.0.7" || eventSeverities[f.severity.Selected] != "minor" {
		t.Fatalf("the form begins with %+v, %q", f, f.title.Text())
	}
	f.title.SetText("Port 3 goes up and down")
	f.note.SetText("The cable?")
	s.frame()
	s.push(&f.save)
	s.settle("the incident", func() bool { return p.form == nil && p.pane != nil && p.pane.known && p.ever() })
	q := p.pane
	if q.d.Events != 2 || len(q.d.Entries) != 2 || q.d.Number != 1 {
		t.Errorf("opened with %d events, %+v", q.d.Events, q.d.Entries)
	}
	s.settle("the journal says which", func() bool { return s.u.events.items[2].Incident == 1 && s.u.events.items[0].Incident == 0 })
	s.wants("1 open incident", "#1", "Port 3 goes up and down", "The cable?", "back after 2m")

	// The next one of the same port comes by itself; one of another port does not.
	s.port("10.0.0.7", "3", false, time.Minute)
	s.port("10.0.0.7", "10", false, time.Minute)
	s.settle("the next one", func() bool { return q.d.Events == 3 && len(s.u.events.items) == 5 })
	s.wants("added by itself", "occurrence 2")

	q.note.SetText("Cable changed.")
	s.frame()
	s.push(&q.addNote)
	s.settle("the note", func() bool { return len(q.d.Entries) == 3 && q.note.Text() == "" })

	// Resolving asks how, and acknowledges its events when it is ticked.
	s.push(&q.resolve)
	if p.end == nil || q.d.Status != incidents.Open {
		t.Fatal("resolved without asking")
	}
	p.end.text.SetText("A new cable.")
	s.tick(&p.end.ack)
	s.push(&p.end.yes)
	s.settle("the end", func() bool {
		return q.d.Status == incidents.Resolved && q.d.EndedAt != "" && len(p.open.Items) == 0 && s.u.events.counts.Unacked == 2
	})
	s.wants("A new cable.", "Open again")
	s.settle("its events acknowledged, and no other", func() bool {
		return !slices.ContainsFunc(s.u.events.items, func(e events.Event) bool { return e.Acked != (e.Incident == 1) })
	})

	// What comes after stays in the journal; an incident of it follows the one before.
	s.port("10.0.0.7", "3", false, 0)
	s.settle("the journal", func() bool { return len(s.u.events.items) == 6 })
	if s.u.events.items[0].Incident != 0 {
		t.Error("it went in one that is over")
	}
	s.ticked(0)
	s.push(&s.u.events.bulkIncident)
	s.settle("the one before", func() bool { return p.form.before.Number == 1 })
	s.wants("#1, ended on")
	s.push(&p.form.save)
	s.settle("the second", func() bool { return p.pane != nil && p.pane.number == 2 && p.pane.known })
	if p.pane.d.Previous != 1 {
		t.Errorf("follows %d", p.pane.d.Previous)
	}
	s.push(&p.pane.previous)
	s.settle("the first again", func() bool { return p.pane.number == 1 && p.pane.known && p.pane.d.Next == 2 })
}

// What is ticked goes in an open one or out of it, and what is not of an incident is
// listed without the rest.
func TestEventsGoInAndOut(t *testing.T) {
	s := supervised(t, 1500)
	p, e := &s.u.incidents, &s.u.events
	s.port("10.0.0.7", "3", false, 10*time.Minute)
	s.port("10.0.0.8", "1", false, 9*time.Minute)
	s.journalled(2)
	s.opens(1)
	s.ticked(0)
	s.push(&e.bulkInto)
	if !p.into.IsOpen() || len(p.intoOf) != 1 {
		t.Fatalf("no list of the open ones: %v", p.intoOf)
	}
	s.press("↓", 0)
	s.press("⏎", 0)
	s.settle("the second event", func() bool { return p.pane.d.Events == 2 })

	// A press on its card closes the panel, another opens it.
	s.push(&p.card(1).click)
	if p.pane != nil {
		t.Error("the panel stayed")
	}
	s.push(&p.card(1).click)
	s.settle("the panel", func() bool { return p.pane != nil && p.pane.known })

	s.settle("the journal", func() bool { return e.items[0].Incident == 1 && e.items[1].Incident == 1 })
	s.ticked(0)
	s.push(&e.bulkOut)
	s.settle("the event gone", func() bool { return p.pane.d.Events == 1 && e.items[0].Incident == 0 })

	s.push(&p.pane.only.click)
	s.settle("its events alone", func() bool { return len(e.items) == 1 && !e.loading && e.incident == 1 })
	s.wants("Incident #1")
	s.push(&e.incidentGone)
	s.settle("all of them", func() bool { return len(e.items) == 2 })

	// A line taken out of what happened is taken out of the incident.
	h := p.pane.story[len(p.pane.story)-1]
	s.push(&p.pane.out[h.first.Event.ID].click)
	s.settle("nothing in it", func() bool { return p.pane.d.Events == 0 })
}

// The one shown is changed from the panel; another change made meanwhile is said and not
// undone.
func TestAnIncidentIsChanged(t *testing.T) {
	s := supervised(t, 1500)
	p := &s.u.incidents
	s.port("10.0.0.7", "3", false, 10*time.Minute)
	s.journalled(1)
	q := s.opens(0)
	s.push(&q.rename)
	q.title.SetText("The uplink")
	s.frame()
	s.push(&q.keep)
	s.settle("the title", func() bool { return p.open.Items[0].Title == "The uplink" && !q.renaming })
	s.tick(&q.follows)
	s.settle("no more by itself", func() bool { return !p.open.Items[0].Follows })

	real := s.app.fakeJournal.real
	if err := real.IncidentChange(1, []incidents.Edit{{Field: incidents.DidSeverity, Was: "minor", Is: "major"}}, "", ""); err != nil {
		t.Fatal(err)
	}
	s.u.changeIncident(incidents.DidSeverity, "critical", "")
	s.settle("what it is", func() bool { return q.d.Severity == "major" })
	if len(s.said) == 0 || !strings.Contains(s.said[len(s.said)-1], "since") {
		t.Errorf("said %q", s.said)
	}

	// Its note is kept while another is looked at.
	q.note.SetText("half a note")
	s.push(&q.close)
	s.u.openIncident(1)
	if p.pane.note.Text() != "half a note" {
		t.Errorf("the note is %q", p.pane.note.Text())
	}
	s.settle("the panel", func() bool { return p.pane.known })

	// One that somebody deleted meanwhile is said to be, and no longer shown.
	other, err := real.IncidentOpen(incidents.Draft{Title: "Another", Severity: "info"}, "")
	if err != nil {
		t.Fatal(err)
	}
	s.u.openIncident(other.Number)
	s.settle("the other", func() bool { return p.pane.known })
	if err := real.IncidentDelete(other.Number); err != nil {
		t.Fatal(err)
	}
	s.settle("it is gone", func() bool { return !p.pane.known && p.pane.why != "" })
	s.wants(p.pane.why)
	s.u.openIncident(1)
	s.settle("the first", func() bool { return p.pane.known })

	// Deleted, asked first.
	s.push(&p.pane.remove.click)
	if p.remove == nil {
		t.Fatal("deleted without asking")
	}
	s.press("⎋", 0)
	if p.remove != nil {
		t.Fatal("Escape left the question")
	}
	s.push(&p.pane.remove.click)
	s.push(&p.remove.yes)
	s.settle("no incident", func() bool { return p.pane == nil && len(p.open.Items) == 0 && s.u.events.items[0].Incident == 0 })
}

// All of them are listed in the place of the journal, searched by the name a device has in
// this window too.
func TestAllTheIncidentsAreListed(t *testing.T) {
	s := supervised(t, 1500)
	s.app.book.List = append(s.app.book.List, app.Target{Address: "10.0.0.8", Label: "Storage of Lyon", Enabled: true})
	p := &s.u.incidents
	real := s.app.fakeJournal.real
	open := func(title, device, severity string) int64 {
		i, err := real.IncidentOpen(incidents.Draft{Title: title, Device: device, Severity: severity}, "")
		if err != nil {
			t.Fatal(err)
		}
		return i.Number
	}
	first := open("Fan", "10.0.0.7", "major")
	open("Disk", "10.0.0.8", "warning")
	open("Paper", "", "info")
	if err := real.IncidentChange(first, []incidents.Edit{{Field: incidents.DidStatus, Was: incidents.Open, Is: incidents.Closed}}, "none left", ""); err != nil {
		t.Fatal(err)
	}
	s.journalled(0)
	s.settle("the incidents", func() bool { return p.total() == 3 })
	s.u.traps.labelsAt = time.Time{}
	s.push(&p.toAll)
	l := p.all
	s.settle("all of them", func() bool { return l.known && len(l.page.Items) == 3 })
	s.wants("Fan", "Disk", "Paper", "Closed 1", "Open 2")

	s.push(l.chips[incidents.Closed])
	s.settle("the closed", func() bool { return len(l.page.Items) == 1 && !l.loading })
	s.push(l.chips[incidents.Closed])
	s.settle("all again", func() bool { return len(l.page.Items) == 3 && !l.loading })

	l.search.SetText("lyon")
	s.frame()
	l.typedAt = time.Now().Add(-time.Second)
	s.settle("the search", func() bool { return len(l.page.Items) == 1 && l.page.Items[0].Title == "Disk" })
	s.wants("Storage of Lyon")

	files := s.u.files.(*fakeDialogs)
	s.push(&l.export)
	s.settle("the export", func() bool { return files.calls() > 0 })
	s.push(&l.back)
	if p.all != nil {
		t.Error("the list stayed")
	}
}

// In a team one is given to somebody, who is told, wherever they are; a reader reads, and
// an administrator deletes.
func TestAnIncidentInATeam(t *testing.T) {
	s := supervised(t, 1500)
	p, e := &s.u.incidents, &s.u.events
	s.app.names, s.app.as_ = []string{"ana", "bo"}, "ana"
	s.port("10.0.0.7", "3", false, 10*time.Minute)
	s.as(accounts.Operator)
	s.journalled(1)
	s.settle("the names", func() bool { return len(p.people) == 2 })
	q := s.opens(0) // whoever opens one is on it, unless they say otherwise
	if q.d.Assignee != "ana" || len(s.said) != 0 {
		t.Errorf("given to %q, said %q", q.d.Assignee, s.said)
	}
	s.wants("You")
	s.u.changeIncident(incidents.DidAssignee, "bo", "")
	s.settle("bo on it", func() bool { return p.open.Items[0].Assignee == "bo" })
	s.wants("bo")

	// Given back by somebody else, while the window shows something else.
	s.u.tab.Selected = indexOf(tabOperations)
	s.frame()
	if err := s.app.fakeJournal.real.IncidentChange(1, []incidents.Edit{{Field: incidents.DidAssignee, Was: "bo", Is: "ana"}}, "", "bo"); err != nil {
		t.Fatal(err)
	}
	s.settle("it is said", func() bool { return len(s.said) == 1 })
	if !strings.Contains(s.said[0], "#1") {
		t.Errorf("said %q", s.said)
	}
	s.u.tab.Selected = indexOf(tabEvents)
	s.settle("the panel, and the journal read again", func() bool { return p.pane != nil && p.pane.d.Assignee == "ana" && e.shown && !e.loading })

	s.ticked(0)
	for _, role := range []accounts.Role{accounts.Reader, accounts.Operator, accounts.Admin} {
		s.as(role)
		q := p.pane
		q.note.SetText("a note")
		s.frame()
		for _, o := range []offer{
			{"a note", &q.addNote, accounts.Operator}, {"resolving it", &q.resolve, accounts.Operator},
			{"its name", &q.rename, accounts.Operator}, {"taking an event out", &q.out[q.story[len(q.story)-1].first.Event.ID].click, accounts.Operator},
			{"one from the journal", &e.bulkIncident, accounts.Operator}, {"deleting it", &q.remove.click, accounts.Admin},
			{"its report", &q.copy.click, accounts.Reader}, {"its events", &q.only.click, accounts.Reader},
		} {
			if got := s.shows(o.click); got != role.Covers(o.least) {
				t.Errorf("%s: %s offered: %v", role, o.name, got)
			}
		}
	}
}

// A server of a version that has none shows the journal as it was.
func TestAServerWithoutIncidents(t *testing.T) {
	s := supervised(t, 1500)
	s.app.fakeIncidents.fails = team.Earlier
	s.port("10.0.0.7", "3", false, time.Minute)
	s.settle("the journal", func() bool { return len(s.u.events.items) == 1 && s.u.incidents.earlier })
	if s.u.incidents.known || strings.Contains(s.drawn(), "ncident") || len(s.said) != 0 {
		t.Errorf("incidents are offered, said %q", s.said)
	}
}

// What happened is told in the order it did, an end with what it ends, what repeats on one
// line, and which time it is only while every event is known.
func TestTheStoryOfAnIncident(t *testing.T) {
	at := func(minute int) string {
		return time.Date(2026, 12, 28, 10, minute, 0, 0, time.UTC).Format(time.RFC3339Nano)
	}
	of := func(id, subject, phase string, minute int) incidents.Member {
		return incidents.Member{Event: events.Event{ID: id, Ts: at(minute), Kind: "k", OID: subject + phase}, Subject: subject, Phase: phase}
	}
	d := incidents.Detail{
		Members: []incidents.Member{
			of("down1", "port", incidents.Begins, 1), of("hot", "fan", "", 2), of("up1", "port", incidents.Ends, 3),
			of("down2", "port", incidents.Begins, 5), of("down2b", "port", incidents.Begins, 6), of("up2", "port", incidents.Ends, 7),
			of("cold1", "cold", "", 8), of("cold2", "cold", "", 9), of("cold3", "cold", "", 11),
		},
		Entries: []incidents.Entry{{At: at(4), Did: incidents.DidOpen, Is: "2"}, {At: at(10), Did: incidents.DidNote, Text: "a note"}},
	}
	d.Events = len(d.Members)
	d.Members[4].Gone = true
	told := func() (lines []string) {
		story, lost := storyOf(d)
		for _, h := range story {
			line := fmt.Sprintf("%d ", h.at.Minute())
			if h.entry != nil {
				line += h.entry.Did
			} else {
				line += fmt.Sprintf("%s-%s %d of %d over %v nth %d", h.first.Event.ID, h.last.Event.ID, len(h.ids), h.count, h.over, h.nth)
			}
			lines = append(lines, line)
		}
		return append(lines, fmt.Sprint("lost ", lost))
	}
	want := []string{"1 down1-up1 2 of 2 over true nth 1", "2 hot-hot 1 of 1 over false nth 0", "4 open", "5 down2-up2 2 of 3 over true nth 2",
		"8 cold1-cold2 2 of 2 over false nth 0", "10 note", "11 cold3-cold3 1 of 1 over false nth 0", "lost 0"}
	if got := told(); !slices.Equal(got, want) {
		t.Errorf("told as\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	d.Events += 40
	if got := told(); got[0] != "1 down1-up1 2 of 2 over true nth 0" || got[len(got)-1] != "lost 40" {
		t.Errorf("with some no longer known: %q", got)
	}
}

// The report says all of it in the window's words, and names nobody in Anonymous Mode.
func TestTheReportOfAnIncident(t *testing.T) {
	s := supervised(t, 1500)
	s.port("10.0.0.7", "3", false, 10*time.Minute)
	s.port("10.0.0.7", "3", true, 8*time.Minute)
	s.journalled(2)
	q := s.opens(1, 0)
	if err := s.app.fakeJournal.real.IncidentNote(1, "seen at 10.0.0.7\nand again", ""); err != nil {
		t.Fatal(err)
	}
	s.settle("the note", func() bool { return len(q.d.Entries) == 2 })
	text := s.u.incidentReport(q.d, time.Now())
	for _, want := range []string{"#1 ", "Status: Open", "Severity: Minor", "Device: 10.0.0.7", "Events: 2", "back after 2m", "Incident opened with 2 events", "seen at 10.0.0.7\n    and again"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is not in\n%s", want, text)
		}
	}
	s.u.anon.on = true
	s.frame()
	if text := s.u.incidentReport(q.d, time.Now()) + s.drawn(); strings.Contains(text, "10.0.0.7") {
		t.Errorf("the address is there:\n%s", text)
	}
	s.ticked(0)
	s.push(&s.u.events.bulkIncident)
	if got := s.u.incidents.form.title.Text(); got != "" {
		t.Errorf("a title proposed while names are hidden: %q", got)
	}
}
