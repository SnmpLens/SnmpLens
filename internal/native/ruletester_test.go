package native

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"
	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// ruleBench is a window over real rules: links go to the NOC, what is major to
// the mail and to a hook, and everything else nowhere.
func ruleBench(t *testing.T) (s *shell, sent func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, string(b))
	}))
	t.Cleanup(srv.Close)
	eng := engine.New(engine.Options{DataDir: t.TempDir()})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	s = newShell(t, 1400)
	s.app.ntRules = eng
	hook := func(name string, on bool) string {
		c, err := eng.NotifySaveSink(notify.SinkConfig{Name: name, Kind: notify.SinkWebhook, Enabled: on, Webhook: notify.WebhookConfig{URL: srv.URL}})
		if err != nil {
			t.Fatal(err)
		}
		s.app.ntSinks = append(s.app.ntSinks, c)
		return c.ID
	}
	noc, mail, off := hook("NOC", true), hook("On call", true), hook("Old relay", false)
	for _, r := range []notify.Route{
		{Name: "Links", Priority: 10, Enabled: true, Stop: true, SinkIDs: []string{noc}, Match: notify.RouteMatch{OIDPrefix: "1.3.6.1.6.3.1.1.5"},
			Pace: notify.Pace{WaitSec: 300, EverySec: 600, First: true}},
		{Name: "Major", Priority: 20, Enabled: true, SinkIDs: []string{mail, noc, off}, Match: notify.RouteMatch{MinSeverity: "major",
			QuietHours: &notify.Window{From: "22:00", To: "07:00"}}},
	} {
		saved, err := eng.NotifySaveRoute(r)
		if err != nil {
			t.Fatal(err)
		}
		s.app.ntRoutes = append(s.app.ntRoutes, saved)
	}
	return s, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, bodies...)
	}
}

// The tester says of an alert made up what each rule makes of it, follows the
// form as it changes, and sends a test that says it is one.
func TestTheRulesAreTriedOnAnAlertMadeUp(t *testing.T) {
	s, sent := ruleBench(t)
	f := openDestinations(t, s)
	s.push(&f.try)
	p := s.u.trial
	if p == nil {
		t.Fatal("the tester is not open")
	}
	s.settle("tried", p.ready)
	s.settle("named", func() bool { return len(p.sinks) == 3 })
	s.wants("This alert would go to: NOC", "takes it", "not read", "It would wait 5 min", "at most every 10 min, for each device", "By the rule: Links")
	if strings.Contains(s.drawn(), "The first alert leaves at once.") {
		t.Error("an alert that waits is said to leave at once")
	}
	if got := p.carries.Text(); !strings.HasSuffix(got, "\nifOperStatus.3 = INTEGER: 2") {
		t.Errorf("it carries %q", got)
	}

	// A reading out of its band is major: the second rule's, but at night.
	p.hours.SetText("12:00")
	p.example.Choose(5)
	s.settle("another alert", func() bool { return p.ready() && p.seen.kind == events.KindThresholdOpened })
	s.wants("Asks for an OID under 1.3.6.1.6.3.1.1.5", "This destination is off")
	p.hours.SetText("23:10")
	s.settle("at night", func() bool { return p.ready() && p.seen.hours == "23:10" })
	s.wants("Nobody would be told of this alert.", "Quiet from 22:00 to 07:00")
	p.hours.SetText("12:00")
	p.text.SetText("Fan 2 stopped")
	s.settle("by day", func() bool { return p.ready() && p.seen.text != "" })
	s.wants("This alert would go to: On call, NOC")

	s.push(&p.sendAll)
	s.settle("sent", func() bool {
		return len(p.sent) == 2 && !p.sent[s.app.ntSinks[0].ID].busy && !p.sent[s.app.ntSinks[1].ID].busy
	})
	s.wants("marked [TEST]")
	if got := sent(); len(got) != 2 || !strings.Contains(got[0], `[TEST] Fan 2 stopped`) {
		t.Errorf("sent %q", got)
	}
	s.push(p.toggles[s.app.ntSinks[1].ID])
	s.frame()
	s.wants(`"test": true`)

	// What is wrong with the form is said, and nothing can be sent of it.
	p.value.SetText("many")
	s.settle("wrong", func() bool { return p.wrong != nil })
	s.wants("many is not a number.")
	if p.ready() {
		t.Error("a form that is wrong may be sent")
	}
	s.press(key.NameEscape, 0)
	if s.u.trial != nil || !s.u.settings.open {
		t.Error("Escape closes the tester, and the tester alone")
	}
}

// Each example can be tried as it stands, and asks only for what it has.
func TestEveryExampleCanBeTried(t *testing.T) {
	s, _ := ruleBench(t)
	s.u.openRuleTester(nil, nil)
	p := s.u.trial
	for i, x := range trialExamples {
		p.example.Choose(i)
		s.settle(x.key, func() bool { return p.shown == i && (p.ready() || p.wrong != nil) && p.seen.kind == x.kind })
		if p.wrong != nil {
			t.Errorf("%s: %+v", x.key, p.wrong)
			continue
		}
		e := p.outcome.Event
		if e.Summary == "" || e.Severity != x.severity || (e.Source != "") != hasDevice(x.kind) {
			t.Errorf("%s is tried as %+v", x.key, e)
		}
	}
}

// An event of the journal is tried as it was, at the time it came.
func TestTheRulesAreTriedOnAnEventOfTheJournal(t *testing.T) {
	s, _ := ruleBench(t)
	payload, err := snmp.KeepTrap(".1.3.6.1.4.1.9.9.1", []gosnmp.SnmpPDU{{Name: "1.3.6.1.2.1.2.2.1.8.7", Type: gosnmp.Integer, Value: 2}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 24, 14, 5, 0, 0, time.Local)
	s.app.payloads = map[string]string{"a": payload}
	s.app.fakeJournal.journal = []events.Event{
		{ID: "a", Seq: 2, Ts: at.UTC().Format(time.RFC3339), Category: "trap", Kind: events.KindTrapReceived, Severity: "minor", State: events.StateOneshot,
			Source: "10.0.0.7", OID: ".1.3.6.1.4.1.9.9.1", Summary: "Trap from 10.0.0.7", PayloadSize: 9},
		{ID: "b", Seq: 1, Ts: at.UTC().Format(time.RFC3339), Category: "reachability", Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen,
			Source: "10.0.0.8", Summary: "10.0.0.8 stopped responding", SessionName: "WAN"},
	}
	s.press("6", key.ModShortcut)
	s.settle("the journal", func() bool { return len(s.u.events.items) == 2 })
	s.push(&s.u.events.row("a").try)
	p := s.u.trial
	if p == nil {
		t.Fatal("the tester is not open")
	}
	s.settle("the trap", func() bool { return p.carries.Text() != "" && p.ready() && len(p.found) == 2 })
	if got := p.carries.Text(); got != "ifOperStatus.7 = INTEGER: 2" || p.hours.Text() != "14:05" || p.source.Text() != "10.0.0.7" {
		t.Errorf("read as %q at %s from %s", got, p.hours.Text(), p.source.Text())
	}
	s.wants("Nobody would be told of this alert.", "Asks for Major at least")

	s.push(p.picks["b"])
	s.settle("the other", func() bool { return p.ready() && p.seen.base == "b" })
	s.wants("This alert would go to: On call, NOC")
	p.search.SetText("nothing like it")
	s.settle("searched", func() bool { return p.foundRead && len(p.found) == 0 })
	s.wants("No event of the journal matches.")
	// Back to an example, the form is the example's again.
	s.push(p.from.Option(0))
	s.settle("the example", func() bool { return p.ready() && p.seen.base == "" })
	s.wants("This alert would go to: NOC")
}

// A rule is tried as it is being written, before it is saved.
func TestARuleIsTriedBeforeItIsSaved(t *testing.T) {
	s, _ := ruleBench(t)
	f := openDestinations(t, s)
	s.push(&f.rows["route:"+s.app.ntRoutes[0].ID].edit)
	f.route.oidPrefix.SetText("1.3.6.1.4.1")
	s.push(&f.route.try)
	p := s.u.trial
	s.settle("tried", p.ready)
	s.wants("Nobody would be told", "Asks for an OID under 1.3.6.1.4.1", "The rule being written")
	s.press(key.NameEscape, 0)
	if s.u.trial != nil || f.route == nil || len(s.app.ntRoute) != 0 {
		t.Error("Escape goes back to the rule being written, which nothing saved")
	}
	s.press(key.NameEscape, 0)
	if f.route != nil || !s.u.settings.open {
		t.Error("Escape closes the rule, and leaves the settings")
	}
	s.push(&f.rows["sink:"+s.app.ntSinks[0].ID].edit)
	s.press(key.NameEscape, 0)
	if f.sink != nil || !s.u.settings.open {
		t.Error("Escape closes the destination, and leaves the settings")
	}
}

// What a trap carries is written an object a line, and what cannot be read is
// said of its line.
func TestWhatATrapCarriesIsReadFromItsLines(t *testing.T) {
	names := func(s string) (string, bool) {
		if s == "ifIndex.3" {
			return "1.3.6.1.2.1.2.2.1.1.3", true
		}
		return strings.TrimPrefix(s, "."), strings.HasPrefix(s, "1.") || strings.HasPrefix(s, ".1.")
	}
	payload, wrong := carriedOf(".1.3.6.1.6.3.1.1.5.3", "\n# a note\nifIndex.3 = INTEGER: 3\n.1.3.6.1.2.1.2.2.1.2.3 = STRING: \"Gi0/3 = up\"\n", names)
	if wrong != nil {
		t.Fatal(wrong)
	}
	if pdus, err := snmp.TrapCarries(payload); err != nil || len(pdus) != 2 || string(pdus[1].Value.([]byte)) != "Gi0/3 = up" {
		t.Errorf("%v: %+v", err, pdus)
	}
	for lines, want := range map[string]string{
		"1.3.6.1 INTEGER: 3":     "native.trial.badLine",
		"1.3.6.1.2 = NUMBER: 3":  "native.trial.badLine",
		"ifIndex.9 = INTEGER: 3": "notify.pace.unknownName",
	} {
		if _, wrong := carriedOf("", lines, names); wrong == nil || wrong.key != want {
			t.Errorf("%q: %+v", lines, wrong)
		}
	}
}
