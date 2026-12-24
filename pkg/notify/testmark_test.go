package notify

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
)

func testEvent() events.Event { return AsTest(SampleEvent(events.CategoryThreshold), "test-1") }

// Every way a message is written says that it is a test where it is read first.
func TestATestSaysSoFirst(t *testing.T) {
	for name, cfg := range map[string]SinkConfig{
		"mail":            {Kind: SinkEmail},
		"own subject":     {Kind: SinkEmail, Template: MessageTemplate{Subject: "{{source}} is in trouble", Body: "Call {{sinkName}}"}},
		"syslog":          {Kind: SinkSyslog},
		"own syslog line": {Kind: SinkSyslog, Template: MessageTemplate{Body: "{{source}} {{oid}}"}},
		"webhook":         {Kind: SinkWebhook},
		"mark elsewhere":  {Kind: SinkEmail, Template: MessageTemplate{Subject: "a {{test}} b"}},
	} {
		subject, body, err := RenderTest(cfg, testEvent())
		if err != nil || !strings.HasPrefix(subject, TestMark+" ") || strings.Count(subject, TestMark) != 1 || !strings.HasPrefix(body, TestMark+" ") {
			t.Errorf("%s: %v\n%s\n%s", name, err, subject, body)
		}
	}
	html := SinkConfig{Kind: SinkEmail, Email: EmailConfig{Format: EmailFormatHTML}}
	for tpl, before := range map[string]string{"": "", "<html><BODY class=x><p>{{source}}</p></BODY></html>": "<html><BODY class=x>"} {
		html.Template.Body = tpl
		_, body, err := RenderTest(html, testEvent())
		if rest, ok := strings.CutPrefix(body, before+"<p "); err != nil || !ok || !strings.Contains(rest[:strings.Index(rest, "</p>")], TestMark) {
			t.Errorf("%q: %v\n%s", tpl, err, body)
		}
	}
}

// A template that is the whole request has no place of ours: it shows the mark
// itself, in whatever way its format writes it, or no test goes through it.
func TestAWholeRequestMustShowTheMark(t *testing.T) {
	for _, c := range []struct {
		format, body string
		shows        bool
	}{
		{BodyJSON, "", true},
		{BodyJSON, `{"text":"{{summary}}"}`, true},
		{BodyJSON, `{"labels":{"device":"{{source}}","test":"{{test}}"}}`, true},
		{BodyJSON, `{"device":"{{source}}"}`, false},
		{BodyForm, "msg={{summary}}", true},
		{BodyForm, "device={{source}}", false},
		{BodyXML, "<a>{{test}}</a>", true},
	} {
		cfg := SinkConfig{Kind: SinkWebhook, Webhook: WebhookConfig{PayloadMode: PayloadTemplate, BodyFormat: c.format},
			Template: MessageTemplate{Body: c.body}}
		if _, body, err := RenderTest(cfg, testEvent()); errors.Is(err, ErrNoTestMark) == c.shows {
			t.Errorf("%s %s: %v\n%s", c.format, c.body, err, body)
		}
	}
	// And an alert says nothing of it.
	real := SampleEvent(events.CategoryTrap)
	if _, body := RenderFor(SinkConfig{Kind: SinkEmail, Template: MessageTemplate{Body: "{{#test}}T{{/test}}{{test|no}}"}}, real); strings.TrimSpace(body) != "no" {
		t.Errorf("an alert came out as %q", body)
	}
}

// What a program reads says it too, and a receiver that follows an incident by
// its key does not take the test for a part of the real one.
func TestATestIsToldToPrograms(t *testing.T) {
	real := SampleEvent(events.CategoryThreshold)
	e := AsTest(real, "test-1")
	if e.CorrID == real.CorrID || e.DedupKey == real.DedupKey || e.ID != "test-1" || e.Seq != 0 {
		t.Errorf("under the keys of the real one: %+v", e)
	}
	e.Params["oid"] = "changed"
	if real.Params["oid"] == "changed" || real.Test {
		t.Error("the alert itself was changed")
	}

	var header string
	var got struct {
		Test  bool `json:"test"`
		Event struct {
			Test bool `json:"test"`
		} `json:"event"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Get("X-SnmpLens-Test")
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
	}))
	defer srv.Close()
	if err := (WebhookSink{Config: WebhookConfig{URL: srv.URL}}).Send(e, "s", "b"); err != nil {
		t.Fatal(err)
	}
	if header != "1" || !got.Test || !got.Event.Test {
		t.Errorf("header %q, body %+v", header, got)
	}
	if line := FormatRFC5424(SyslogConfig{}, e, "x"); !strings.Contains(line, ` test="1"]`) {
		t.Errorf("the line is %s", line)
	}
	if line := FormatRFC5424(SyslogConfig{}, real, "x"); strings.Contains(line, "test=") {
		t.Errorf("an alert's line is %s", line)
	}
	if m := buildMessage(EmailConfig{}, e, "s", "b"); !strings.Contains(m, "\r\nX-SnmpLens-Test: 1\r\n") {
		t.Errorf("the mail is %s", m)
	}
	if !NewProgramInput(e).Test || NewProgramInput(real).Test {
		t.Error("a program is not told")
	}
}

// What explains the rules is what decides.
func TestTheRulesSayWhatEachMakesOfAnAlert(t *testing.T) {
	at := time.Date(2026, 12, 24, 23, 10, 0, 0, time.Local)
	e := SampleEvent(events.CategoryTrap) // minor, linkDown from 10.0.0.1
	rules := []Route{
		{ID: "all", Priority: 100, Enabled: true, SinkIDs: []string{"mail", "log"}},
		{ID: "off", Priority: 5, SinkIDs: []string{"mail"}, Match: RouteMatch{MinSeverity: "major"}},
		{ID: "misses", Priority: 10, Enabled: true, SinkIDs: []string{"mail"}, Match: RouteMatch{
			Categories: []string{"threshold"}, Kinds: []string{"trap.inform"}, SessionIDs: []string{"s"}, States: []string{"open"},
			MinSeverity: "major", Sources: []string{"192.168.0.0/16"}, OIDPrefix: "1.3.6.1.4.1", Contains: "fan",
			QuietHours: &Window{From: "22:00", To: "07:00"}}},
		{ID: "links", Priority: 20, Enabled: true, SinkIDs: []string{"mail"}, Match: RouteMatch{OIDPrefix: "1.3.6.1.6.3.1.1.5"}},
		{ID: "last", Priority: 100, Enabled: true, Stop: true, SinkIDs: []string{"hook"}},
		{ID: "never", Priority: 200, Enabled: true, SinkIDs: []string{"mail"}},
	}
	var got []string
	for _, r := range ReadRules(rules, e, at) {
		got = append(got, r.Rule.ID+" "+r.Fate+" "+strings.Join(r.Unmet, ",")+" >"+strings.Join(r.Sends, ",")+" ="+strings.Join(r.Already, ","))
	}
	want := []string{
		"off off severity > =",
		"misses misses category,kind,session,state,severity,source,oid,text,quiet > =",
		"links takes  >mail =",
		"all takes  >log =mail",
		"last takes  >hook =",
		"never unread  > =",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(conditions) != 9 {
		t.Error("a condition was added that this test does not hold")
	}

	end := SampleEvent(events.CategoryThreshold)
	end.State, end.Severity = events.StateResolved, "info"
	asks := Route{ID: "a", Enabled: true, SinkIDs: []string{"mail"}, Match: RouteMatch{MinSeverity: "major"}}
	if r := ReadRules([]Route{asks}, end, at)[0]; r.Fate != RuleMisses || r.AsEnd {
		t.Errorf("an end nobody asked for: %+v", r)
	}
	asks.Pace.Ends = true
	if r := ReadRules([]Route{asks}, end, at)[0]; r.Fate != RuleTakes || !r.AsEnd {
		t.Errorf("an end the rule asks for: %+v", r)
	}
}
