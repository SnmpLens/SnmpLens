package engine

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// paced is an engine with one destination and one rule of the given pace, whose
// clock the test moves.
type paced struct {
	*testing.T
	eng  *Engine
	sink notify.SinkConfig
	rule notify.Route
	n    int
}

func newPaced(t *testing.T, pace notify.Pace, match notify.RouteMatch) *paced {
	t.Helper()
	p := &paced{T: t, eng: newTestApp(t)}
	var err error
	if p.sink, err = p.eng.NotifySaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true,
		Webhook: notify.WebhookConfig{URL: "http://127.0.0.1:9/x"}}); err != nil {
		t.Fatal(err)
	}
	if p.rule, err = p.eng.NotifySaveRoute(notify.Route{Name: "r", Enabled: true, SinkIDs: []string{p.sink.ID},
		Match: match, Pace: pace}); err != nil {
		t.Fatal(err)
	}
	return p
}

// record journals an event and routes it, as a producer does.
func (p *paced) record(e events.Event, payload string) events.Event {
	p.Helper()
	p.n++
	e.ID, e.TitleKey = fmt.Sprintf("ev-%d", p.n), "events.kind."+e.Kind
	if e.Ts == "" {
		e.Ts = time.Now().UTC().Format(time.RFC3339)
	}
	if err := p.eng.recordEvent(e, payload); err != nil {
		p.Fatal(err)
	}
	return e
}

func (p *paced) trap(source, oid string, port int) events.Event {
	p.Helper()
	params := map[string]any{"source": source}
	if port > 0 {
		params["ifIndex"] = fmt.Sprint(port)
	}
	return p.record(events.Event{Category: events.CategoryTrap, Kind: events.KindTrapReceived,
		Severity: "minor", State: events.StateOneshot, Source: source, OID: "." + oid,
		DedupKey: "trap|" + source + "|" + oid, Summary: "Trap from " + source, Params: params}, "")
}

func (p *paced) device(source string, up bool, corr string) events.Event {
	p.Helper()
	e := events.Event{Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Severity: "major",
		State: events.StateOpen, Source: source, DedupKey: "reach|" + source, CorrID: corr, Summary: source + " stopped responding"}
	if up {
		e.Kind, e.State, e.Severity, e.Summary = events.KindReachabilityUp, events.StateResolved, "info", source+" answers again"
	}
	return p.record(e, "")
}

// after lets go of what is due once d has passed.
func (p *paced) after(d time.Duration) {
	p.Helper()
	if err := p.eng.releaseHeld(time.Now().Add(d), make(chan struct{})); err != nil {
		p.Fatal(err)
	}
}

// log is the delivery log, oldest first.
func (p *paced) log(state string) []storage.Delivery {
	p.Helper()
	list, err := p.eng.storage.ListDeliveries(state, 0)
	if err != nil {
		p.Fatal(err)
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list
}

func (p *paced) want(state string, n int) []storage.Delivery {
	p.Helper()
	list := p.log(state)
	if len(list) != n {
		for _, d := range p.log("") {
			p.Logf("  %s %q %s", d.State, d.Subject, d.LastError)
		}
		p.Fatalf("%d deliveries are %q, want %d", len(list), state, n)
	}
	return list
}

// snap is what a delivery keeps of its event.
func snap(d storage.Delivery) string { b, _ := json.Marshal(d.Event); return string(b) }

const (
	trapDown = "1.3.6.1.6.3.1.1.5.3"
	trapUp   = "1.3.6.1.6.3.1.1.5.4"
)

// The request behind it all: one message every ten minutes at most, that lists
// what came meanwhile.
func TestAMessageEveryTenMinutesListsWhatCame(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600, By: notify.ByAll}, notify.RouteMatch{})
	p.trap("10.0.0.1", trapDown, 3)
	p.trap("10.0.0.2", trapDown, 1)
	p.trap("10.0.0.1", trapDown, 3)
	p.want("held", 3)
	p.want("pending", 0)
	p.after(9 * time.Minute)
	p.want("pending", 0)
	p.after(11 * time.Minute)
	m := p.want("pending", 1)[0]
	for _, want := range []string{"3 alerts from 2 devices", "10.0.0.1", "10.0.0.2", "linkDown, interface 3", "(2 times)"} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("the message does not say %q:\n%s", want, m.Body)
		}
	}
	p.want("held", 0)
	if len(p.want("", 1)) != 1 {
		t.Error("the lines of the message are in the log beside it")
	}
}

// "The first at once" then one message for the ones that follow, never sooner
// than the time after the last one that left.
func TestTheFirstLeavesAtOnceAndTheRestIsGathered(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600, By: notify.ByRepeat, First: true}, notify.RouteMatch{})
	p.trap("10.0.0.1", trapDown, 3)
	p.want("pending", 1)
	p.trap("10.0.0.2", trapDown, 3) // another device: its own first
	p.want("pending", 2)
	for range 53 {
		p.trap("10.0.0.1", trapDown, 3)
	}
	p.want("pending", 2)
	p.after(11 * time.Minute)
	last := p.want("pending", 3)[2]
	if !strings.Contains(last.Body, "53 alerts from 10.0.0.1") {
		t.Errorf("the message says:\n%s", last.Body)
	}
	// The window goes on after a message, and closes once nothing came.
	at, some, err := p.eng.storage.NextHold()
	if err != nil || !some || time.Until(at) < 15*time.Minute {
		t.Errorf("after a message the next may leave at %v (%v, %v)", at, some, err)
	}
	p.after(40 * time.Minute)
	if _, some, _ := p.eng.storage.NextHold(); some {
		t.Error("a group that gathered nothing is kept")
	}
	p.want("pending", 3)
}

func TestOneMessagePerDevice(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600}, notify.RouteMatch{})
	for range 3 {
		p.trap("10.0.0.1", trapDown, 1)
		p.trap("10.0.0.2", trapDown, 1)
	}
	p.after(11 * time.Minute)
	for _, m := range p.want("pending", 2) {
		if strings.Contains(m.Body, "10.0.0.1") == strings.Contains(m.Body, "10.0.0.2") {
			t.Errorf("a message is about both devices or neither:\n%s", m.Body)
		}
	}
}

func TestTheMessageLeavesSoonerOnceFull(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 3600, By: notify.ByAll, Max: 5}, notify.RouteMatch{})
	for i := range 4 {
		p.trap(fmt.Sprintf("10.0.0.%d", i), trapDown, 1)
	}
	p.after(time.Second)
	p.want("pending", 0)
	p.trap("10.0.0.9", trapDown, 1)
	p.after(time.Second)
	if m := p.want("pending", 1)[0]; !strings.Contains(m.Subject, "5 alerts") {
		t.Errorf("the message is titled %q", m.Subject)
	}
}

// One alert alone is that alert, not a list of one.
func TestAnAlertGatheredAloneIsSentAsItself(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600}, notify.RouteMatch{})
	p.device("10.0.0.1", false, "c1")
	p.after(11 * time.Minute)
	if m := p.want("pending", 1)[0]; !strings.Contains(m.Body, "10.0.0.1 stopped responding") || strings.Contains(m.Body, "1 alerts") {
		t.Errorf("sent:\n%s", m.Body)
	}
}

// --- the wait ---

func TestAnAlertThatEndsDuringItsWaitIsNotSent(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300, Ends: true}, notify.RouteMatch{MinSeverity: "major"})
	p.device("10.0.0.1", false, "c1")
	p.want("held", 1)
	p.device("10.0.0.1", true, "c1")
	p.after(10 * time.Minute)
	dropped := p.want("dropped", 2)
	if dropped[0].LastError != storage.DroppedEnded || dropped[1].LastError != storage.DroppedUntold {
		t.Errorf("dropped because %q and %q", dropped[0].LastError, dropped[1].LastError)
	}
	p.want("pending", 0)
}

// A rule that asks for major alerts never sends the end, which still has to
// drop what waits.
func TestAnEndNobodyIsSentStillDropsTheAlert(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300}, notify.RouteMatch{MinSeverity: "major"})
	p.device("10.0.0.1", false, "c1")
	p.device("10.0.0.1", true, "c1")
	p.want("dropped", 1)
	p.want("held", 0)
}

func TestAnAlertThatLastsIsSentAndSoIsItsEnd(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300, Ends: true}, notify.RouteMatch{MinSeverity: "major"})
	p.device("10.0.0.1", false, "c1")
	p.after(4 * time.Minute)
	p.want("pending", 0)
	p.after(6 * time.Minute)
	p.want("pending", 1)
	p.device("10.0.0.1", true, "c1")
	p.want("pending", 2)
}

func TestAnAcknowledgedAlertIsNotSent(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300}, notify.RouteMatch{})
	e := p.device("10.0.0.1", false, "c1")
	if err := p.eng.EventsAck([]string{e.ID}); err != nil {
		t.Fatal(err)
	}
	p.after(6 * time.Minute)
	if d := p.want("dropped", 1)[0]; d.LastError != storage.DroppedAcked {
		t.Errorf("dropped because %q", d.LastError)
	}
}

// linkUp ends the linkDown of ITS interface and no other.
func TestALinkComingBackDropsItsOwnAlertAlone(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300}, notify.RouteMatch{})
	p.trap("10.0.0.1", trapDown, 3)
	p.trap("10.0.0.1", trapDown, 4)
	p.trap("10.0.0.2", trapDown, 3)
	p.trap("10.0.0.1", trapUp, 3)
	p.after(6 * time.Minute)
	p.want("dropped", 2) // the linkDown of port 3, and its linkUp
	sent := p.want("pending", 2)
	if !strings.Contains(snap(sent[0]), `"ifIndex":"4"`) || !strings.Contains(snap(sent[1]), "10.0.0.2") {
		t.Errorf("sent:\n%s\n%s", snap(sent[0]), snap(sent[1]))
	}
}

// What cannot end has nothing to wait for.
func TestWhatCannotEndDoesNotWait(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300}, notify.RouteMatch{})
	p.trap("10.0.0.1", "1.3.6.1.6.3.1.1.5.1", 0) // coldStart
	p.trap("10.0.0.1", trapDown, 0)              // a link nobody can name
	p.want("pending", 2)
}

// A pair written in the rule, told apart by the instance of one of its objects,
// which only the journal has.
func TestAPairOfTrapsIsToldApartByItsObject(t *testing.T) {
	const down, up, peer = "1.3.6.1.2.1.15.0.2", "1.3.6.1.2.1.15.0.1", "1.3.6.1.2.1.15.3.1.2"
	p := newPaced(t, notify.Pace{WaitSec: 300, Pairs: []notify.TrapPair{{Start: down, End: up, Object: peer}}}, notify.RouteMatch{})
	say := func(oid, neighbour string) {
		payload, _ := json.Marshal([]map[string]any{{"oid": "." + peer + "." + neighbour, "value": "1", "type": "Integer"}})
		p.record(events.Event{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Severity: "minor",
			State: events.StateOneshot, Source: "10.0.0.1", OID: "." + oid, Summary: "bgp " + neighbour}, string(payload))
	}
	say(down, "192.0.2.1")
	say(down, "192.0.2.2")
	say(up, "192.0.2.2")
	p.after(6 * time.Minute)
	if sent := p.want("pending", 1)[0]; !strings.Contains(snap(sent), "bgp 192.0.2.1") {
		t.Errorf("sent: %s", snap(sent))
	}
}

// Two events a few milliseconds apart can be routed in the wrong order: the end
// is then routed before the alert is in the queue. The next time the link goes
// down is another matter.
func TestAnEndRoutedFirstDropsItsAlert(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 300}, notify.RouteMatch{})
	journalled := func(id, oid string) events.Event {
		e, err := p.eng.storage.InsertEvent(events.Event{ID: id, TitleKey: "t", Ts: "2026-01-01T00:00:00Z", Category: events.CategoryTrap,
			Kind: events.KindTrapReceived, Severity: "minor", State: events.StateOneshot, Source: "10.0.0.1", OID: "." + oid,
			Params: map[string]any{"ifIndex": "3"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	down, up, again := journalled("a", trapDown), journalled("b", trapUp), journalled("c", trapDown)
	p.eng.routeEvent(up)
	p.eng.routeEvent(down)
	if d := p.want("dropped", 1)[0]; d.LastError != storage.DroppedEnded || d.EventID != "a" {
		t.Errorf("%s dropped because %q", d.EventID, d.LastError)
	}
	p.eng.routeEvent(again)
	p.want("held", 1)
}

// Waiting, then gathered: what lasts goes into the message.
func TestWhatOutlastsItsWaitIsGathered(t *testing.T) {
	p := newPaced(t, notify.Pace{WaitSec: 60, EverySec: 600, By: notify.ByAll}, notify.RouteMatch{})
	p.device("10.0.0.1", false, "c1")
	p.device("10.0.0.2", false, "c2")
	p.device("10.0.0.3", false, "c3")
	p.device("10.0.0.2", true, "c2")
	p.after(2 * time.Minute)
	p.want("pending", 0)
	p.after(13 * time.Minute)
	m := p.want("pending", 1)[0]
	if !strings.Contains(m.Body, "10.0.0.1") || !strings.Contains(m.Body, "10.0.0.3") || strings.Contains(m.Body, "10.0.0.2") {
		t.Errorf("the message is:\n%s", m.Body)
	}
}

// --- what holding must not break ---

// A replay finds an event already held, or already sent as a line, and counts
// it once.
func TestAReplayDoesNotCountTwice(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600, By: notify.ByAll}, notify.RouteMatch{})
	a, b := p.trap("10.0.0.1", trapDown, 1), p.trap("10.0.0.1", trapDown, 2)
	p.eng.routeEvent(a)
	p.eng.routeEvent(b)
	p.want("held", 2)
	p.after(11 * time.Minute)
	if m := p.want("pending", 1)[0]; !strings.Contains(m.Subject, "2 alerts") {
		t.Errorf("the message is titled %q", m.Subject)
	}
	p.eng.routeEvent(a)
	p.want("held", 0)
	p.want("pending", 1)
}

// Two rules naming one destination: the first decides, so an urgent alert has a
// rule above and does not wait for the list.
func TestTheFirstRuleDecidesTheRhythm(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600, By: notify.ByAll}, notify.RouteMatch{})
	p.rule.Priority = 10
	if _, err := p.eng.NotifySaveRoute(p.rule); err != nil {
		t.Fatal(err)
	}
	if _, err := p.eng.NotifySaveRoute(notify.Route{Name: "urgent", Enabled: true, Priority: 1,
		SinkIDs: []string{p.sink.ID}, Match: notify.RouteMatch{MinSeverity: "major"}}); err != nil {
		t.Fatal(err)
	}
	p.trap("10.0.0.1", trapDown, 1)
	p.device("10.0.0.1", false, "c1")
	p.want("held", 1)
	p.want("pending", 1)
}

func TestADestinationSwitchedOffGetsNoMessage(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600, By: notify.ByAll}, notify.RouteMatch{})
	p.trap("10.0.0.1", trapDown, 1)
	p.trap("10.0.0.1", trapDown, 2)
	p.sink.Enabled = false
	if _, err := p.eng.NotifySaveSink(p.sink); err != nil {
		t.Fatal(err)
	}
	p.after(11 * time.Minute)
	for _, d := range p.want("dropped", 2) {
		if d.LastError != storage.DroppedNoSink {
			t.Errorf("dropped because %q", d.LastError)
		}
	}
	p.want("dead", 0)
}

// A destination that masks addresses finds none in the message, nor in the
// columns the message is gathered with.
func TestAMaskedDestinationIsGivenNoAddress(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: 600, WaitSec: 60}, notify.RouteMatch{})
	p.sink.Redact = true
	if _, err := p.eng.NotifySaveSink(p.sink); err != nil {
		t.Fatal(err)
	}
	p.trap("10.0.0.1", trapDown, 1)
	p.trap("10.0.0.1", trapDown, 2)
	p.after(2 * time.Minute)
	p.after(13 * time.Minute)
	m := p.want("pending", 1)[0]
	if s := m.Subject + m.Body + snap(m); strings.Contains(s, "10.0.0.1") {
		t.Errorf("the message gives the address:\n%s", s)
	}
}

// A link that comes back says since when it was down, and the two are one
// conversation.
func TestALinkComingBackSaysHowLongItWasDown(t *testing.T) {
	p := newPaced(t, notify.Pace{Ends: true}, notify.RouteMatch{})
	base := events.Event{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Severity: "minor",
		State: events.StateOneshot, Source: "10.0.0.1", Params: map[string]any{"ifIndex": "3"}}
	down, up := base, base
	down.OID, down.Ts = "."+trapDown, "2026-01-01T10:00:00Z"
	up.OID, up.Ts = "."+trapUp, "2026-01-01T10:04:30Z"
	p.record(down, "")
	p.record(up, "")
	sent := p.want("pending", 2)
	if !strings.Contains(sent[1].Body, "4 min 30 s") {
		t.Errorf("the end says:\n%s", sent[1].Body)
	}
	a, b := sent[0].Event, sent[1].Event
	if a.CorrID == "" || a.CorrID != b.CorrID {
		t.Errorf("the two are tied by %q and %q", a.CorrID, b.CorrID)
	}
}

// The pacer itself: something held is let go with nobody asking.
func TestThePacerLetsGoByItself(t *testing.T) {
	p := newPaced(t, notify.Pace{EverySec: notify.MinEverySec, By: notify.ByAll, Max: 2}, notify.RouteMatch{})
	p.eng.pacer = newPacer(p.eng)
	p.eng.pacer.start()
	defer p.eng.pacer.stop()
	p.trap("10.0.0.1", trapDown, 1)
	p.trap("10.0.0.1", trapDown, 2)
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if len(p.log("pending")) == 1 {
			return
		}
	}
	p.want("pending", 1)
}

// The whole way: an engine opened as the application opens it, closed while it
// holds alerts back, opened again, and one request that lists them.
func TestWhatIsHeldOutlivesARestart(t *testing.T) {
	got := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- string(b)
	}))
	defer srv.Close()
	dir, db := t.TempDir(), dbtest.Open(t)
	open := func() *Engine {
		eng := New(Options{DataDir: dir, Database: db})
		if err := eng.Open(); err != nil {
			t.Fatal(err)
		}
		return eng
	}
	eng := open()
	p := &paced{T: t, eng: eng}
	sink, err := eng.NotifySaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true,
		Webhook: notify.WebhookConfig{URL: srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.NotifySaveRoute(notify.Route{Name: "r", Enabled: true, SinkIDs: []string{sink.ID},
		Pace: notify.Pace{EverySec: 3600, By: notify.ByAll, Max: 3}}); err != nil {
		t.Fatal(err)
	}
	p.trap("10.0.0.1", trapDown, 1)
	p.trap("10.0.0.2", trapDown, 1)
	eng.Close()

	p.eng = open()
	defer p.eng.Close()
	p.want("held", 2)
	p.trap("10.0.0.3", trapDown, 1)
	select {
	case body := <-got:
		for _, want := range []string{"3 alerts from 3 devices", "10.0.0.1", "10.0.0.2", "10.0.0.3"} {
			if !strings.Contains(body, want) {
				t.Errorf("the request does not say %q:\n%s", want, body)
			}
		}
	case <-time.After(30 * time.Second):
		p.want("pending", 1)
		t.Fatal("nothing was sent")
	}
	select {
	case body := <-got:
		t.Errorf("a second request was sent:\n%s", body)
	case <-time.After(500 * time.Millisecond):
	}
}
