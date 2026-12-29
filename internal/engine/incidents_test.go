package engine

import (
	"errors"
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/notify"
)

// saying is an emitter that keeps the names of what it is told.
type saying chan string

func (s saying) Emit(event string, _ ...any) {
	select {
	case s <- event:
	default:
	}
}

func portEvent(source string, port int, up bool) events.Event {
	e := trapEvent(port)
	e.Source, e.OID, e.Params = source, "1.3.6.1.6.3.1.1.5.3", map[string]any{"ifIndex": port}
	if up {
		e.OID = "1.3.6.1.6.3.1.1.5.4"
	}
	e.DedupKey = "trap|" + source + "|" + e.OID
	return e
}

func journals(t *testing.T, eng *Engine, list ...events.Event) {
	t.Helper()
	for _, e := range list {
		if err := eng.recordEvent(e, ""); err != nil {
			t.Fatal(err)
		}
	}
}

// ids are the events of the journal, the last first.
func ids(t *testing.T, eng *Engine) []string {
	t.Helper()
	page, err := eng.EventsQuery(events.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range page.Items {
		out = append(out, e.ID)
	}
	return out
}

func countOf(t *testing.T, eng *Engine, number int64) int {
	t.Helper()
	d, err := eng.IncidentRead(number)
	if err != nil {
		t.Fatal(err)
	}
	return d.Events
}

// What is journalled comes into the open incident by the router, with no window open, and
// its alert leaves all the same.
func TestAnEventComesIntoItsIncident(t *testing.T) {
	eng, _ := routerApp(t)
	journals(t, eng, portEvent("10.0.0.7", 3, false))
	i, err := eng.IncidentOpen(incidents.Draft{Title: "port 3", Events: ids(t, eng), Follows: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	said := make(saying, 100)
	eng.emitter = said
	journals(t, eng, portEvent("10.0.0.7", 3, true), portEvent("10.0.0.7", 4, true), portEvent("10.0.0.7", 3, false))
	if n := waitForDeliveries(t, eng, 4, 30*time.Second); n != 4 {
		t.Errorf("%d alerts left", n)
	}
	if n := countOf(t, eng, i.Number); n != 3 {
		t.Errorf("%d events in it, not 3", n)
	}
	for told := false; !told; {
		select {
		case event := <-said:
			told = event == incidentsChanged
		case <-time.After(30 * time.Second):
			t.Fatal("no window was told")
		}
	}
	page, err := eng.IncidentsQuery(incidents.Filter{Like: ids(t, eng)[:1]})
	if err != nil || len(page.Items) != 1 || page.Items[0].Number != i.Number {
		t.Errorf("about the same thing: %+v, %v", page, err)
	}
}

// What came between the moment somebody chose the events and the moment the incident was
// there is in it; what came before that moment and was left out is not.
func TestWhatCameMeanwhileIsNotLost(t *testing.T) {
	eng, _ := routerApp(t)
	journals(t, eng, portEvent("10.0.0.7", 3, false), portEvent("10.0.0.7", 3, true), portEvent("10.0.0.7", 3, false))
	page, err := eng.EventsQuery(events.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if n := waitForDeliveries(t, eng, 3, 30*time.Second); n != 3 { // routed, with no incident there
		t.Fatalf("%d routed", n)
	}
	last, middle, first := page.Items[0], page.Items[1], page.Items[2]
	i, err := eng.IncidentOpen(incidents.Draft{Title: "a", Events: []string{first.ID}, After: middle.Seq, Follows: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	d, err := eng.IncidentRead(i.Number)
	if err != nil || len(d.Members) != 2 || d.Members[0].Event.ID != first.ID || d.Members[1].Event.ID != last.ID || !d.Members[1].ByItself {
		t.Errorf("holds %+v, %v", d.Members, err)
	}
	alone, err := eng.IncidentOpen(incidents.Draft{Title: "b", Events: []string{middle.ID}, After: 1}, "")
	if err != nil || countOf(t, eng, alone.Number) != 1 {
		t.Errorf("one that takes none took some: %v", err)
	}
}

// The end of a pair of traps is of the same kind as its beginning, for the pairs of the rules.
func TestAPairOfTheRulesIsOneThing(t *testing.T) {
	eng := newTestApp(t)
	pace := notify.Pace{WaitSec: 60, Pairs: []notify.TrapPair{{Start: "1.9.1", End: "1.9.2", Object: "1.9.3"}}}
	if _, err := eng.storage.SaveRoute(notify.Route{Name: "bgp", Enabled: true, Pace: pace}); err != nil {
		t.Fatal(err)
	}
	peer := func(oid, ip string) {
		e := trapEvent(1)
		e.OID, e.DedupKey = oid, "trap|10.0.0.1|"+oid
		if err := eng.recordEvent(e, `[{"oid":".1.9.3.`+ip+`"}]`); err != nil {
			t.Fatal(err)
		}
	}
	peer("1.9.1", "10.1.1.1")
	i, err := eng.IncidentOpen(incidents.Draft{Title: "a peer", Events: ids(t, eng), Follows: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	peer("1.9.2", "10.1.1.2")
	if d, _ := eng.IncidentRead(i.Number); d.Events != 1 || d.RecoveredAt != "" {
		t.Errorf("another peer came in: %+v", d)
	}
	peer("1.9.2", "10.1.1.1")
	if d, _ := eng.IncidentRead(i.Number); d.Events != 2 || d.RecoveredAt == "" {
		t.Errorf("the end of it did not: %+v", d)
	}
}

// An alert never waits for an incident: when that cannot be written the alert leaves as it
// would, and the event comes into its incident later.
func TestAnAlertDoesNotWaitForItsIncident(t *testing.T) {
	eng := newTestApp(t)
	sink, err := eng.storage.SaveSink(notify.SinkConfig{Name: "s", Kind: notify.SinkWebhook, Enabled: true, Webhook: notify.WebhookConfig{URL: "https://hooks.example.com/x"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.storage.SaveRoute(notify.Route{Name: "r", Enabled: true, SinkIDs: []string{sink.ID}}); err != nil {
		t.Fatal(err)
	}
	journals(t, eng, portEvent("10.0.0.7", 3, false))
	i, err := eng.IncidentOpen(incidents.Draft{Title: "a", Events: ids(t, eng), Follows: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	do := func(statement string) {
		t.Helper()
		c, err := eng.storage.Conn()
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if _, err := c.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	do(`ALTER TABLE incident_events RENAME TO elsewhere`)
	journals(t, eng, portEvent("10.0.0.7", 3, true))
	if n := waitForDeliveries(t, eng, 2, 30*time.Second); n != 2 {
		t.Errorf("%d alerts left", n)
	}
	do(`ALTER TABLE elsewhere RENAME TO incident_events`)
	journals(t, eng, portEvent("10.0.0.7", 9, true)) // of another kind: the one owed goes with it
	if n := countOf(t, eng, i.Number); n != 2 {
		t.Errorf("%d events in it once it can be written", n)
	}
}

// Whoever takes over the supervision has the incidents to lose: they are what people wrote.
func TestIncidentsAreSomethingToLose(t *testing.T) {
	eng := newTestApp(t)
	if some, err := holds(eng.storage); err != nil || some {
		t.Fatalf("a new one holds something: %v, %v", some, err)
	}
	i, err := eng.IncidentOpen(incidents.Draft{Title: "by telephone"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.IncidentNote(i.Number, "a note", "ada"); err != nil {
		t.Fatal(err)
	}
	if some, err := holds(eng.storage); err != nil || !some {
		t.Errorf("one with an incident holds something: %v, %v", some, err)
	}
}

func TestAnIncidentThatIsNotThere(t *testing.T) {
	eng := newTestApp(t)
	if err := eng.IncidentDelete(7); !errors.Is(err, incidents.ErrGone) || CodeOf(err) != ErrGone.ErrorCode() {
		t.Errorf("deleted: %v", err)
	}
	if CodeOf(incidents.ErrOvertaken) != ErrOvertaken.ErrorCode() {
		t.Error("two names for one refusal")
	}
	if _, err := eng.IncidentOpen(incidents.Draft{Title: "a", Events: slices.Repeat([]string{"x"}, incidents.MaxEvents+1)}, ""); !errors.Is(err, incidents.ErrTooLong) {
		t.Errorf("opened with too many: %v", err)
	}
}
