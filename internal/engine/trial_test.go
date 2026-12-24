package engine

import (
	"cmp"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// hook is a webhook that keeps what it was sent.
type hook struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
}

func newHook(t *testing.T) *hook {
	h := &hook{}
	h.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.bodies = append(h.bodies, string(b))
		h.mu.Unlock()
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hook) got() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.bodies)
}

func linkTrial(t *testing.T, oid string) RuleTrial {
	t.Helper()
	carried, err := snmp.KeepTrap(oid, []gosnmp.SnmpPDU{{Name: "1.3.6.1.2.1.2.2.1.1.7", Type: gosnmp.Integer, Value: 7}})
	if err != nil {
		t.Fatal(err)
	}
	return RuleTrial{Carried: carried, Event: events.Event{Ts: "2026-12-24T10:00:00Z", Category: events.CategoryTrap,
		Kind: events.KindTrapReceived, Severity: "minor", Source: "10.0.0.1", OID: oid, Summary: "Trap from 10.0.0.1"}}
}

const (
	linkDownOID = ".1.3.6.1.6.3.1.1.5.3"
	linkUpOID   = ".1.3.6.1.6.3.1.1.5.4"
)

// A trial says what routing would do, by the rules kept and by one being
// written, and leaves no trace of having asked.
func TestATrialSaysWhatRoutingWouldDo(t *testing.T) {
	eng, _ := listeningEngine(t)
	h := newHook(t)
	save := func(c notify.SinkConfig) string {
		t.Helper()
		saved, err := eng.NotifySaveSink(c)
		if err != nil {
			t.Fatal(err)
		}
		return saved.ID
	}
	web := save(notify.SinkConfig{Name: "Hook", Kind: notify.SinkWebhook, Enabled: true, Webhook: notify.WebhookConfig{URL: h.URL}})
	off := save(notify.SinkConfig{Name: "Off", Kind: notify.SinkWebhook, Webhook: notify.WebhookConfig{URL: h.URL}})
	next := save(notify.SinkConfig{Name: "Manager", Kind: notify.SinkTrap, Enabled: true,
		Trap: notify.TrapConfig{Host: "127.0.0.1", Port: 9, Version: "v2c"}, Secret: notify.TrapSecret{Community: "c"}.String()})
	rule, err := eng.NotifySaveRoute(notify.Route{Name: "all", Enabled: true, SinkIDs: []string{web, off, next, "gone"},
		Pace: notify.Pace{WaitSec: 60}})
	if err != nil {
		t.Fatal(err)
	}

	trial := linkTrial(t, linkDownOID)
	out, err := eng.NotifyTryRules(trial)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rules) != 1 || out.Rules[0].Fate != notify.RuleTakes || len(out.Sends) != 4 {
		t.Fatalf("%+v", out)
	}
	hooked, down, manager, gone := out.Sends[0], out.Sends[1], out.Sends[2], out.Sends[3]
	if hooked.Skip != "" || hooked.Pace.WaitSec != 60 || !hooked.Begins || !strings.Contains(hooked.Message.Body, notify.TestMark) {
		t.Errorf("the webhook: %+v", hooked)
	}
	if down.Skip != SkipOff || gone.Skip != SkipGone {
		t.Errorf("skipped for %q and %q", down.Skip, gone.Skip)
	}
	if manager.Skip != "" || manager.Pace.WaitSec != 0 || manager.Message.Format != "trap" ||
		!strings.Contains(manager.Message.Body, "32473.0.1") || !strings.Contains(manager.Message.Body, "2.2.1.1.7") {
		t.Errorf("the manager: %+v", manager)
	}
	if up, err := eng.NotifyTryRules(linkTrial(t, linkUpOID)); err != nil || !up.Sends[0].Ends || up.Sends[0].Begins {
		t.Errorf("a linkUp: %v, %+v", err, up.Sends)
	}
	other := RuleTrial{Event: notify.SampleEvent(events.CategorySystem)}
	if out, err = eng.NotifyTryRules(other); err != nil || out.Sends[2].Skip != SkipNotTrap {
		t.Errorf("a system event for a manager: %v, %+v", err, out.Sends)
	}

	// The rule being written takes the place of the one kept, or joins them.
	draft := rule
	draft.Match.MinSeverity = "critical"
	trial.Rule = &draft
	if out, _ = eng.NotifyTryRules(trial); len(out.Rules) != 1 || !slices.Equal(out.Rules[0].Unmet, []string{notify.OnSeverity}) || len(out.Sends) != 0 {
		t.Errorf("the draft of a rule kept: %+v", out)
	}
	draft.ID, draft.Match = "", notify.RouteMatch{}
	if out, _ = eng.NotifyTryRules(trial); len(out.Rules) != 2 || !slices.ContainsFunc(out.Rules, func(r notify.RuleReading) bool { return r.Rule.ID == DraftRule }) {
		t.Errorf("a new one: %+v", out.Rules)
	}

	if page, _ := eng.EventsQuery(events.Filter{Limit: 10}); len(page.Items) != 0 {
		t.Errorf("trying journalled %+v", page.Items)
	}
	if sent, _ := eng.NotifyListDeliveries("", 10); len(sent) != 0 || len(h.got()) != 0 {
		t.Errorf("trying queued %+v and sent %q", sent, h.got())
	}
}

// A test goes out at once whatever the rule waits for, says that it is one, and
// goes nowhere no rule sends it.
func TestATrialIsSentAsATest(t *testing.T) {
	p, h := newPaced(t, notify.Pace{WaitSec: 600, EverySec: 600}, notify.RouteMatch{}), newHook(t)
	p.sink.Webhook.URL = h.URL
	if _, err := p.eng.NotifySaveSink(p.sink); err != nil {
		t.Fatal(err)
	}
	trial := linkTrial(t, linkDownOID)
	run, err := p.eng.NotifySendTrial(trial, p.sink.ID)
	if err != nil || run.Error != "" {
		t.Fatalf("%v, %+v", err, run)
	}
	var got struct {
		Test  bool         `json:"test"`
		Event events.Event `json:"event"`
	}
	if sent := h.got(); len(sent) != 1 || json.Unmarshal([]byte(sent[0]), &got) != nil {
		t.Fatalf("sent %q", sent)
	}
	if !got.Test || !strings.HasPrefix(got.Event.Summary, notify.TestMark) || got.Event.Ts == trial.Event.Ts ||
		got.Event.Params["ifIndex"] != "7" || !strings.HasPrefix(got.Event.ID, "test-") {
		t.Errorf("sent %+v", got)
	}

	if _, err := p.eng.NotifySendTrial(trial, "elsewhere"); err == nil {
		t.Error("sent to a destination no rule names")
	}
	h.Close()
	if run, err = p.eng.NotifySendTrial(trial, p.sink.ID); err != nil || run.Error == "" {
		t.Errorf("nobody answers: %v, %+v", err, run)
	}
	if sent, _ := p.eng.NotifyListDeliveries("", 10); len(sent) != 0 {
		t.Errorf("a test is in the delivery log: %+v", sent)
	}
	// What was tried ends nothing that is real.
	p.eng.NotifySendTrial(linkTrial(t, linkUpOID), p.sink.ID)
	p.trap("10.0.0.1", strings.TrimPrefix(linkDownOID, "."), 7)
	p.want("waiting", 1)
}

// Another manager is told in a trap of its own, never by the one tried.
func TestATriedTrapIsNotTakenForTheRealOne(t *testing.T) {
	here, _ := listeningEngine(t)
	next, nextPort := listeningEngine(t)
	saved := forwardTo(t, here, notify.TrapConfig{Version: "v2c", Inform: true, Port: nextPort}, notify.TrapSecret{Community: "x"})
	for range 2 { // and is not kept from a second try
		if run, err := here.NotifySendTrial(linkTrial(t, linkDownOID), saved.ID); err != nil || run.Error != "" {
			t.Fatalf("%v, %+v", err, run)
		}
	}
	for _, got := range journalled(t, next, events.CategoryTrap, 2) {
		payload, _ := next.EventsPayload(got.ID)
		if strings.TrimPrefix(got.OID, ".") != "1.3.6.1.4.1.32473.0.1" || !strings.Contains(payload, "[TEST]") || !strings.Contains(payload, "2.2.1.1.7") {
			t.Errorf("%s carrying %s", got.OID, payload)
		}
	}
}

// What a person leaves out reads as whoever journals such an event writes it.
func TestATrialIsWrittenAsTheRealOneIs(t *testing.T) {
	v := 97.5
	for kind, want := range map[string]struct {
		category, state, summary, lasted string
	}{
		events.KindTrapReceived:         {"trap", "resolved", "Trap from 10.0.0.1 (2c, 3 varbinds)", "5 min"},
		events.KindThresholdOpened:      {"threshold", "open", "1.3.6.1.2.1.2.2.1.10.1 on 10.0.0.1 is out of its band (value 97.5)", ""},
		events.KindThresholdResolved:    {"threshold", "resolved", "1.3.6.1.2.1.2.2.1.10.1 on 10.0.0.1 is back within range (value 97.5)", "5 min"},
		events.KindReachabilityDown:     {"reachability", "open", "10.0.0.1 stopped responding", ""},
		events.KindReachabilityUp:       {"reachability", "resolved", "10.0.0.1 is responding again", "5 min"},
		events.KindSystemSinkDeadLetter: {"system", "", "system.sink_dead_letter", ""},
		events.KindOperationFailed:      {"operation", "", "SET 1.3.6.1.2.1.2.2.1.10.1 on 10.0.0.1 was refused: noAccess", ""},
	} {
		trial := RuleTrial{Event: events.Event{Kind: kind, Source: "10.0.0.1", OID: "1.3.6.1.2.1.2.2.1.10.1", Value: &v}}
		if kind == events.KindTrapReceived {
			trial.Carried, trial.Event.OID = linkTrial(t, linkUpOID).Carried, linkUpOID
			want.state = ""
		}
		e, err := trial.asJournalled()
		if err != nil {
			t.Fatal(err)
		}
		_, body := notify.RenderFor(notify.SinkConfig{Template: notify.MessageTemplate{Body: "{{duration}}"}, Kind: notify.SinkEmail}, e)
		if e.Category != want.category || e.State != cmp.Or(want.state, events.StateOneshot) || e.Summary != want.summary ||
			e.Ts == "" || e.TitleKey != "events.kind."+kind || strings.TrimSpace(body) != want.lasted {
			t.Errorf("%s: %+v, lasted %q", kind, e, body)
		}
		if trial.Event.Summary = "as written"; trial.Event.Params != nil {
			t.Errorf("%s: the trial was changed", kind)
		}
		if e, _ = trial.asJournalled(); e.Summary != "as written" {
			t.Errorf("%s: its text became %q", kind, e.Summary)
		}
	}
}
