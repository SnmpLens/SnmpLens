package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
)

func TestAPaceThatWouldHoldForGoodIsRefused(t *testing.T) {
	pair := func(start, end, object string) Pace {
		return Pace{WaitSec: 60, Pairs: []TrapPair{{Start: start, End: end, Object: object}}}
	}
	for _, c := range []struct {
		name string
		pace Pace
		ok   bool
	}{
		{"nothing", Pace{}, true},
		{"an hour's wait", Pace{WaitSec: 3600}, true},
		{"longer", Pace{WaitSec: 3601}, false},
		{"negative", Pace{WaitSec: -1}, false},
		{"ten minutes", Pace{EverySec: 600, By: ByAll, Max: 20, First: true}, true},
		{"every second", Pace{EverySec: 1}, false},
		{"a week", Pace{EverySec: 7 * 86400}, false},
		{"a number with no time", Pace{Max: 5}, false},
		{"the first with no time", Pace{First: true}, false},
		{"an unknown way", Pace{EverySec: 600, By: "moon"}, false},
		{"too many", Pace{EverySec: 600, Max: MaxGathered + 1}, false},
		{"a pair", pair(".1.3.6.1.2.1.15.0.2", "1.3.6.1.2.1.15.0.1", "1.3.6.1.2.1.15.3.1.7"), true},
		{"a name for an OID", pair("bgpBackwardTransition", "1.3.6.1.2.1.15.0.1", ""), false},
		{"a trap that ends itself", pair(".1.3.6.1.2.1.15.0.1", "1.3.6.1.2.1.15.0.1", ""), false},
	} {
		if err := c.pace.Validate(); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// A rule from before the pace is written as it was, and read as sending each
// alert at once.
func TestARuleWithNoPaceSaysNothingOfIt(t *testing.T) {
	b, err := json.Marshal(Route{ID: "r"})
	if err != nil || strings.Contains(string(b), "pace") {
		t.Errorf("%s, %v", b, err)
	}
	b, _ = json.Marshal(Route{Pace: Pace{EverySec: 60}})
	var back Route
	if err := json.Unmarshal(b, &back); err != nil || back.Pace.EverySec != 60 {
		t.Errorf("read back as %+v, %v", back.Pace, err)
	}
}

// A rule that asks for major alerts sends their end too when told to, and
// nothing else that is only information.
func TestARuleSendsTheEndOfWhatItSends(t *testing.T) {
	r := Route{ID: "r", Enabled: true, SinkIDs: []string{"s"}, Match: RouteMatch{MinSeverity: "major"}}
	end := events.Event{Severity: "info", State: events.StateResolved, Category: events.CategoryThreshold}
	chat := events.Event{Severity: "info", State: events.StateOneshot, Category: events.CategoryTrap}
	if len(Choose([]Route{r}, end, time.Now())) != 0 {
		t.Error("the end is sent by a rule that does not ask for it")
	}
	r.Pace.Ends = true
	if len(Choose([]Route{r}, end, time.Now())) != 1 {
		t.Error("the end is not sent")
	}
	if len(Choose([]Route{r}, chat, time.Now())) != 0 {
		t.Error("an information that ends nothing is sent")
	}
	r.Match.Categories = []string{events.CategoryTrap}
	if len(Choose([]Route{r}, end, time.Now())) != 0 {
		t.Error("the end of what the rule does not send is sent")
	}
}

func TestLasted(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0 s", 42 * time.Second: "42 s", 4*time.Minute + 30*time.Second: "4 min 30 s", time.Hour: "1 h",
		2*time.Hour + 5*time.Minute + 9*time.Second: "2 h 5 min", 50 * time.Hour: "2 d 2 h", time.Hour + 5*time.Second: "1 h",
	} {
		if got := Lasted(d); got != want {
			t.Errorf("%v is said %q, want %q", d, got, want)
		}
	}
}

// gathered is a message of n alerts, one in two of them from a device whose
// name would end a JSON string or open an HTML tag.
func gathered(n int) events.Event {
	var d Digest
	at := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	for i := range n {
		src := "10.0.0.1"
		if i%2 == 1 {
			src = `<b>"x"`
		}
		d.Add(events.Event{Ts: at.Add(time.Duration(i) * time.Second).Format(time.RFC3339), Source: src,
			Severity: "major", Kind: "k", DedupKey: fmt.Sprint(i), Summary: fmt.Sprintf("alert %d\nof %s", i, src)})
	}
	return d.Event("digest-1", 0, false)
}

// Whatever the destination's format, the message has the list and stays that
// format.
func TestAGatheredMessageIsWrittenInEachFormat(t *testing.T) {
	e := gathered(4)
	webhook := func(format, body string) SinkConfig {
		return SinkConfig{Kind: SinkWebhook, Webhook: WebhookConfig{PayloadMode: PayloadTemplate, BodyFormat: format},
			Template: MessageTemplate{Body: body}}
	}
	for name, cfg := range map[string]SinkConfig{
		"plain mail":           {Kind: SinkEmail},
		"HTML mail":            {Kind: SinkEmail, Email: EmailConfig{Format: EmailFormatHTML}},
		"a template of one":    {Kind: SinkEmail, Template: MessageTemplate{Subject: "[{{severity}}] {{summary}}", Body: "{{source}} says {{value}}"}},
		"JSON":                 webhook(BodyJSON, ""),
		"a chat's JSON":        webhook(BodyJSON, `{"text": "{{summary}}"}`),
		"JSON naming the list": webhook(BodyJSON, `{"n": {{count}}, "list": "{{digest}}"}`),
		"XML":                  webhook(BodyXML, `<a>{{summary}}</a>`),
	} {
		_, body := RenderFor(cfg, e)
		for i := range 4 {
			if !strings.Contains(body, fmt.Sprintf("alert %d", i)) {
				t.Errorf("%s: alert %d is missing:\n%s", name, i, body)
			}
		}
		if cfg.Kind == SinkWebhook {
			if err := cfg.Webhook.wellFormed(body); err != nil {
				t.Errorf("%s: %v\n%s", name, err, body)
			}
		}
		if name == "HTML mail" && strings.Contains(body, "<b>") {
			t.Errorf("what a device wrote is markup in the mail:\n%s", body)
		}
	}
}

// A message has a length, and says how many alerts it leaves out.
func TestAGatheredMessageHasAnEnd(t *testing.T) {
	list := stringifyParam(gathered(digestLines + 50).Params["digest"])
	if !strings.Contains(list, "and 50 more") {
		t.Errorf("the list ends: %q", list[len(list)-80:])
	}
	var d Digest
	for i := range 60 {
		d.Add(events.Event{Ts: "2026-01-01T10:00:00Z", Source: "a", DedupKey: fmt.Sprint(i), Summary: "x"})
	}
	e := d.Event("digest-2", 1000, true)
	if stringifyParam(e.Params["count"]) != "1060" {
		t.Errorf("counted %v", e.Params["count"])
	}
	list = stringifyParam(e.Params["digest"])
	if n := strings.Count(list, "\n"); n != digestLinesSyslog || !strings.Contains(list, "and 1040 more") {
		t.Errorf("%d lines for a collector:\n%s", n, list)
	}
}

// The mails of one incident name one ancestor, and a mail about nothing that
// lasts names none.
func TestTheMailsOfOneIncidentAreOneConversation(t *testing.T) {
	cfg := EmailConfig{From: "a@b.c", To: []string{"d@e.f"}}
	head := func(e events.Event) string {
		h, _, _ := strings.Cut(buildMessage(cfg, e, "s", "b"), "\r\n\r\n")
		return h
	}
	open := head(events.Event{ID: "1", CorrID: "c-9", State: events.StateOpen})
	end := head(events.Event{ID: "2", CorrID: "c-9", State: events.StateResolved})
	for _, h := range []string{open, end} {
		if !strings.Contains(h, "References: <c-9@snmplens>") || !strings.Contains(h, "In-Reply-To: <c-9@snmplens>") {
			t.Errorf("a mail names no ancestor:\n%s", h)
		}
	}
	if h := head(events.Event{ID: "3"}); strings.Contains(h, "References") {
		t.Errorf("a mail about nothing that lasts names one:\n%s", h)
	}
	if h := head(events.Event{ID: "4", CorrID: "x\r\nBcc: evil@example.com"}); strings.Contains(h, "\r\nBcc:") {
		t.Errorf("a correlation ID wrote a header:\n%s", h)
	}
}
