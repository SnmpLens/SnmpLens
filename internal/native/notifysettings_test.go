package native

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// fakeNotify is the application's destinations, rules and deliveries, and
// what the Notifications section asked of them, behind its own lock.
type fakeNotify struct {
	ntMu sync.Mutex
	// ntHold has the list of every delivery wait, while it is there.
	ntHold   chan struct{}
	ntAsked  []string
	ntSinks  []notify.SinkConfig
	ntRoutes []notify.Route
	ntSaved  []notify.SinkConfig
	ntRoute  []notify.Route
	// ntWas and ntRouteWas are what those saved were said to have been.
	ntWas       []notify.SinkConfig
	ntRouteWas  []notify.Route
	ntPreviewed []string
	ntPrograms  engine.ProgramRules
	ntRun       engine.ProgramRun
	// ntRules answers the rule tester: a real engine, since what is tested is
	// that the window says what the rules do.
	ntRules *engine.Engine
}

func (f *fakeNotify) TryRules(t engine.RuleTrial) (engine.TrialOutcome, error) {
	return f.ntRules.NotifyTryRules(t)
}

func (f *fakeNotify) SendTrial(t engine.RuleTrial, sinkID string) (engine.ProgramRun, error) {
	return f.ntRules.NotifySendTrial(t, sinkID)
}

func (f *fakeNotify) noteNt(s string) {
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	f.ntAsked = append(f.ntAsked, s)
}

func (f *fakeNotify) ntCalls() []string {
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	return slices.Clone(f.ntAsked)
}

func (f *fakeNotify) NotifyListSinks() ([]notify.SinkConfig, error) {
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	return slices.Clone(f.ntSinks), nil
}

func (f *fakeNotify) SaveSink(was, s notify.SinkConfig) (notify.SinkConfig, error) {
	if s.Kind == notify.SinkProgram {
		f.noteNt("program saved")
	}
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	f.ntSaved, f.ntWas = append(f.ntSaved, s), append(f.ntWas, was)
	if s.ID == "" {
		s.ID = "sink-new"
		f.ntSinks = append(f.ntSinks, s)
	}
	// A destination pointed elsewhere loses the credential it was stored
	// against.
	s.HasSecret = false
	return s, nil
}

func (f *fakeNotify) NotifyDeleteSink(id string) error { f.noteNt("delete sink " + id); return nil }
func (f *fakeNotify) NotifyTestSink(s notify.SinkConfig) error {
	f.noteNt("test " + s.Name)
	return nil
}

func (f *fakeNotify) ProgramRules() engine.ProgramRules {
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	return f.ntPrograms
}

func (f *fakeNotify) TestProgram(s notify.SinkConfig) (engine.ProgramRun, error) {
	f.noteNt("run " + s.Program.Path)
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	return f.ntRun, nil
}

func (f *fakeNotify) NotifyClearSinkSecret(id string) error { f.noteNt("clear " + id); return nil }

func (f *fakeNotify) NotifyListRoutes() ([]notify.Route, error) {
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	return slices.Clone(f.ntRoutes), nil
}

func (f *fakeNotify) SaveRoute(was, r notify.Route) (notify.Route, error) {
	f.ntMu.Lock()
	defer f.ntMu.Unlock()
	f.ntRoute, f.ntRouteWas = append(f.ntRoute, r), append(f.ntRouteWas, was)
	return r, nil
}

func (f *fakeNotify) NotifyDeleteRoute(id string) error { f.noteNt("delete route " + id); return nil }

func (f *fakeNotify) NotifyListDeliveries(state string, limit int) ([]storage.Delivery, error) {
	f.noteNt("deliveries " + state)
	f.ntMu.Lock()
	hold := f.ntHold
	f.ntMu.Unlock()
	if hold != nil && state == "" {
		<-hold
	}
	all := []storage.Delivery{
		{ID: 7, SinkID: "hook", Subject: "linkDown", Attempts: 6, State: "dead", LastError: "503", CreatedAt: "2026-12-15T10:00:00Z"},
		{ID: 8, SinkID: "gone", Subject: "coldStart", Attempts: 1, State: "sent", CreatedAt: "2026-12-15T10:01:00Z"},
	}
	return slices.DeleteFunc(all, func(d storage.Delivery) bool { return state != "" && d.State != state }), nil
}

func (f *fakeNotify) NotifyRetryDelivery(id int64) error {
	f.noteNt("retry " + map[int64]string{7: "7"}[id])
	return nil
}

func (f *fakeNotify) NotifyTemplateVariables() []notify.VariableDoc {
	return []notify.VariableDoc{{Name: "summary", Example: "Interface down"}, {Name: "source", Example: "10.0.0.1", Redacted: true}}
}

func (f *fakeNotify) NotifyPreviewTemplate(s notify.SinkConfig, kind string) engine.TemplatePreview {
	f.ntMu.Lock()
	f.ntPreviewed = append(f.ntPreviewed, kind+" "+s.Template.Body)
	f.ntMu.Unlock()
	return engine.TemplatePreview{Subject: "S", Body: `{"a":1}`, Format: "json", Bytes: 7, ContentType: "application/json"}
}

func (f *fakeNotify) NotifyDefaultBody(format string) string { return `{"default":"` + format + `"}` }
func (f *fakeNotify) SecretsBackend() string                 { return "file" }

// The headers are edited as lines, as the webview edits them, and the
// lists split as it splits them.
func TestTheNotificationFieldsAreReadAsTheWebviewReadsThem(t *testing.T) {
	h := map[string]string{"X-B": "2", "X-A": "{{secret}}"}
	if got := headersText(h); got != "X-A: {{secret}}\nX-B: 2" {
		t.Errorf("headers %q", got)
	}
	got := textHeaders("X-A: a: b\n: nameless\nnone\n  X-C :  c  ")
	if len(got) != 2 || got["X-A"] != "a: b" || got["X-C"] != "c" {
		t.Errorf("headers read %v", got)
	}
	if got := splitList(" a@x, b@x;;c@x ", recipientSeparators); !slices.Equal(got, []string{"a@x", "b@x", "c@x"}) {
		t.Errorf("recipients %q", got)
	}
	if got := splitList("10.0.0.0/8, sw-* ;x", sourceSeparators); !slices.Equal(got, []string{"10.0.0.0/8", "sw-*", "x"}) {
		t.Errorf("sources %q", got)
	}
	for in, want := range map[string]int{"0": 0, " 7 ": 7, "": 100, "x": 100, "1e2": 100} {
		if got := priorityOf(in); got != want {
			t.Errorf("priority %q: %d, want %d", in, got, want)
		}
	}
	if !isPlaintextURL(" HTTP://x") || isPlaintextURL("https://x") {
		t.Error("plain HTTP")
	}
}

// The section lists the destinations, the rules and the log; a destination
// is made, previewed, tested and saved, keeping what the form does not show;
// a rule is made over it; a dead letter is retried.
func TestTheNotificationSectionChangesWhereAlertsGo(t *testing.T) {
	s := newShell(t, 1400)
	s.app.ntSinks = []notify.SinkConfig{{ID: "hook", Name: "Slack", Kind: "webhook", Enabled: true, HasSecret: true,
		Webhook: notify.WebhookConfig{URL: "https://hooks.example/x", Method: "PUT", PayloadMode: "template", BodyFormat: "xml", Timeout: 30}}}
	s.app.ntRoutes = []notify.Route{{ID: "r1", Name: "All", Enabled: true, Priority: 0, SinkIDs: []string{"hook"}}}
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = slices.IndexFunc(settingsSections, func(x struct{ id, key, icon string }) bool { return x.id == "notify" })
	s.frame()
	f := &st.notify
	s.settle("the section", func() bool {
		return len(f.sinks) == 1 && len(f.routes) == 1 && len(f.deliveries) == 2 && f.backend == "file"
	})

	// An existing destination opens on its own values and keeps the rest.
	s.push(&f.rows["sink:hook"].edit)
	e := f.sink
	if e == nil || e.method.Selected != 1 || e.payload.Selected != 1 || e.bodyFormat.Selected != 2 {
		t.Fatalf("the webhook opened as %+v", e)
	}
	e.tpl.body.SetText("<x>{{summary}}</x>")
	s.settle("the preview", func() bool { return e.tpl.preview != nil && e.tpl.vars != nil })
	s.push(&e.tpl.toggle)
	e.tpl.last = &e.tpl.subject
	s.push(&e.tpl.varClicks[0])
	if got := e.tpl.subject.Text(); got != "{{summary}}" {
		t.Errorf("the variable went in as %q", got)
	}
	s.push(&e.save)
	s.settle("saved", func() bool { return f.sink == nil })
	s.settle("said", func() bool { return len(s.said) >= 2 })
	said := s.said
	if !slices.Contains(said, s.u.tr.T("notify.secretUnbound")) {
		t.Errorf("an unbound credential is not said: %q", said)
	}
	saved := s.app.ntSaved[0]
	if saved.Webhook.Timeout != 30 || saved.Webhook.Method != "PUT" || saved.Template.Subject != "{{summary}}" || saved.Secret != "" {
		raw, _ := json.Marshal(saved)
		t.Errorf("saved %s", raw)
	}

	// A new syslog destination over TLS.
	s.push(&f.addSyslog)
	e = f.sink
	e.name.SetText("NOC")
	e.address.SetText("10.0.0.50:6514")
	e.protocol.Selected = 2
	e.facility.SetText("")
	e.secret.SetText("KEY")
	s.frame()
	s.push(&e.test)
	s.push(&e.save)
	s.settle("the syslog saved", func() bool { return f.sink == nil && len(s.app.ntSaved) == 2 })
	y := s.app.ntSaved[1]
	if y.Kind != "syslog" || y.Syslog.Protocol != "tls" || y.Syslog.Facility != 0 || y.Syslog.AppName != "SnmpLens" || y.Secret != "KEY" || !y.Enabled {
		raw, _ := json.Marshal(y)
		t.Errorf("the syslog saved as %s", raw)
	}

	// A rule, its name required first.
	s.push(&f.addRoute)
	r := f.route
	s.push(&r.save)
	if f.route == nil {
		t.Fatal("a rule with no name was saved")
	}
	r.name.SetText("Critical")
	r.priority.SetText("0")
	r.severity.Selected = 5
	r.sources.SetText("10.0.0.0/8, sw-*")
	r.from.SetText("22:00")
	s.push(&r.cats[0])
	s.frame()
	s.push(r.sinkClicks["hook"])
	s.push(&r.save)
	s.settle("the rule saved", func() bool { return f.route == nil })
	got := s.app.ntRoute[0]
	if got.Name != "Critical" || got.Priority != 0 || got.Match.MinSeverity != "critical" || !slices.Equal(got.Match.Categories, []string{"trap"}) ||
		!slices.Equal(got.Match.Sources, []string{"10.0.0.0/8", "sw-*"}) || got.Match.QuietHours == nil || got.Match.QuietHours.From != "22:00" ||
		!slices.Equal(got.SinkIDs, []string{"hook"}) || !got.Enabled {
		raw, _ := json.Marshal(got)
		t.Errorf("the rule saved as %s", raw)
	}

	s.push(&f.filters[slices.IndexFunc(deliveryStates, func(x struct{ state, key string }) bool { return x.state == "dead" })])
	s.settle("the dead letters", func() bool { return f.filter == "dead" && len(f.deliveries) == 1 })
	s.push(f.retry[7])
	s.settle("retried", func() bool { return slices.Contains(s.app.ntCalls(), "retry 7") })
	if calls := strings.Join(s.app.ntCalls(), "|"); !strings.Contains(calls, "test NOC") {
		t.Errorf("asked %s", calls)
	}
}

// The section is read again once a rule is saved, and somebody may have asked for the
// dead letters by the time the whole list comes: it stays the dead letters.
func TestALateReadLeavesTheFilterChosenSince(t *testing.T) {
	s := newShell(t, 1400)
	s.app.ntSinks = []notify.SinkConfig{{ID: "hook", Name: "Slack", Kind: "webhook", Enabled: true}}
	s.press(",", key.ModShortcut)
	st := &s.u.settings
	st.nav.Selected = slices.IndexFunc(settingsSections, func(x struct{ id, key, icon string }) bool { return x.id == "notify" })
	s.frame()
	f := &st.notify
	s.settle("the section", func() bool { return len(f.sinks) == 1 && len(f.deliveries) == 2 })

	hold := make(chan struct{})
	s.app.ntMu.Lock()
	s.app.ntHold = hold
	s.app.ntSinks = append(s.app.ntSinks, notify.SinkConfig{ID: "noc", Name: "NOC", Kind: "syslog", Enabled: true})
	s.app.ntMu.Unlock()
	s.u.readNotify()
	s.push(&f.filters[slices.IndexFunc(deliveryStates, func(x struct{ state, key string }) bool { return x.state == "dead" })])
	s.settle("the dead letters", func() bool { return len(f.deliveries) == 1 })
	close(hold)
	s.settle("what was read before", func() bool { return len(f.sinks) == 2 })
	if f.filter != "dead" || len(f.deliveries) != 1 {
		t.Errorf("under %q there are %d deliveries", f.filter, len(f.deliveries))
	}
}
