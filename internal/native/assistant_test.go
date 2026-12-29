package native

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/agentcli"
	"SnmpLens/internal/app"
	"SnmpLens/internal/assistant"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/preset"
)

// fakeAssistant is an agent whose answers the test gives.
type fakeAssistant struct {
	asstMu sync.Mutex
	// noAgent says none is installed; startErr is what starting answers.
	noAgent  bool
	startErr error
	language string
	says     func(assistant.Event)
	heard    []string
	stopped  int
	closed   int
	added    []preset.Preset
	addErr   error
	// plan is what a proposal to write comes to; written what was.
	plan             app.SetPlan
	planErr, sendErr error
	written          []app.SetPlan
	fakeDeeds
}

func (f *fakeAssistant) CheckPreset(p preset.Preset) app.PresetDetail {
	return app.PresetDetail{Preset: p, Errors: preset.Validate(p), Cost: app.PresetCost{Cost: preset.Estimate(p)}}
}

func (f *fakeAssistant) PlanSet(agent.SetProposal) (app.SetPlan, error) {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	return f.plan, f.planErr
}

func (f *fakeAssistant) SendSet(p app.SetPlan) error {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	f.written = append(f.written, p)
	return f.sendErr
}

func (f *fakeAssistant) AddPreset(p preset.Preset) (string, error) {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	if f.addErr != nil {
		return "", f.addErr
	}
	f.added = append(f.added, p)
	return "mine.json", nil
}

func (f *fakeAssistant) FindAssistant(context.Context) (agentcli.Program, bool) {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	return agentcli.Program{ID: agentcli.ClaudeCode, Name: "Claude Code", Path: "/bin/claude"}, !f.noAgent
}

func (f *fakeAssistant) StartAssistant(_, language string, emit func(assistant.Event)) (app.AssistantSession, error) {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	if f.startErr != nil {
		return nil, f.startErr
	}
	f.language, f.says = language, emit
	return fakeConversation{f}, nil
}

type fakeConversation struct{ f *fakeAssistant }

func (c fakeConversation) Ask(q string) error {
	c.f.asstMu.Lock()
	defer c.f.asstMu.Unlock()
	c.f.heard = append(c.f.heard, q)
	return nil
}
func (c fakeConversation) Stop() {
	c.f.asstMu.Lock()
	c.f.stopped++
	c.f.asstMu.Unlock()
	c.f.says(assistant.Event{Kind: assistant.Done, Stopped: true})
}
func (c fakeConversation) Close() {
	c.f.asstMu.Lock()
	defer c.f.asstMu.Unlock()
	c.f.closed++
}

// questions are what was asked, without what was on screen.
func (f *fakeAssistant) questions() []string {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	var out []string
	for _, q := range f.heard {
		if _, after, ok := strings.Cut(q, "\n</screen>\n\n"); ok {
			before, _, _ := strings.Cut(q, "<screen>\n")
			q = before + after
		}
		out = append(out, q)
	}
	return out
}

// screens are what went with them of the screen, "" where nothing did.
func (f *fakeAssistant) screens() []string {
	f.asstMu.Lock()
	defer f.asstMu.Unlock()
	var out []string
	for _, q := range f.heard {
		_, q, _ = strings.Cut(q, "<screen>\n")
		q, _, _ = strings.Cut(q, "\n</screen>\n\n")
		out = append(out, q)
	}
	return out
}

var doneEvent = assistant.Event{Kind: assistant.Done}

// openAssistant opens the panel on a bench where access is on.
func (s *shell) openAssistant() *assistantPanel {
	s.t.Helper()
	s.u.m.started = true
	p := s.u.m.assist
	s.settle("the agent found", func() bool { return p.found })
	s.press("I", key.ModShortcut)
	s.settle("the access", func() bool { return p.open && p.accessRead })
	return p
}

func (s *shell) allowed() *shell {
	s.app.agent.Enabled = true
	s.app.agent.Targets = []app.AgentTarget{{Address: "10.0.0.1", Label: "Core", Granted: true}}
	return s
}

func TestTheAssistantAnswersInItsPanel(t *testing.T) {
	s := newShell(t, 1400).allowed()
	p := s.openAssistant()
	s.push(&p.ready[1])
	s.settle("the question asked", func() bool { return p.session != nil && len(s.app.questions()) == 1 })
	if s.app.fakeAssistant.language != "English" || !p.answering || p.entries[0].text != s.app.questions()[0] {
		t.Errorf("asked in %q: %+v", s.app.fakeAssistant.language, p.entries[0])
	}
	for _, e := range []assistant.Event{
		{Kind: assistant.Text, Text: "Let me look."},
		{Kind: assistant.Call, ID: "1", Tool: "snmp_table", Input: `{"target":"10.0.0.1","table":"ifTable","rows":5}`},
		{Kind: assistant.Call, ID: "2", Tool: "events", Input: `{}`},
		{Kind: assistant.CallDone, ID: "1"},
		{Kind: assistant.CallDone, ID: "2", Failed: true},
		{Kind: assistant.Text, Text: "\n\n**Two"},
		{Kind: assistant.Text, Text: " ports** on `10.0.0.1`:\n\n| Port | Alias |\n|---|---|\n| Gi0/3 | desk |"},
	} {
		s.app.fakeAssistant.says(e)
	}
	s.frame()
	if len(p.entries) != 5 || p.entries[2].text != "snmp_table 10.0.0.1 ifTable rows=5" || !p.entries[2].done || p.entries[2].failed || !p.entries[3].failed {
		t.Fatalf("the conversation: %+v", p.entries)
	}
	if b := p.entries[4].blocks; len(b) != 2 || b[1].kind != noteTable || len(b[1].rows) != 2 {
		t.Errorf("the answer: %+v", b)
	}
	// Masked in Anonymous Mode, as everything drawn is.
	if !strings.Contains(s.drawn(), "10.0.0.1") {
		t.Fatal("the address is not drawn: the next check would show nothing")
	}
	s.press("A", key.ModShortcut|key.ModShift)
	s.frame()
	if strings.Contains(s.drawn(), "10.0.0.1") {
		t.Error("an address is drawn in Anonymous Mode")
	}
	s.press("A", key.ModShortcut|key.ModShift)

	// Stopped, and asked again in the same conversation, by Enter.
	s.push(&p.stop)
	s.settle("the stop", func() bool { return !p.answering })
	if s.app.fakeAssistant.stopped != 1 || p.entries[len(p.entries)-1].kind != chatStopped {
		t.Errorf("stopped %d times: %+v", s.app.fakeAssistant.stopped, p.entries[len(p.entries)-1])
	}
	p.question.SetText("and now?")
	s.gtx.Execute(key.FocusCmd{Tag: &p.question})
	s.frame()
	s.press(key.NameReturn, 0)
	s.frame()
	if q := s.app.questions(); len(q) != 2 || q[1] != "and now?" || p.question.Text() != "" {
		t.Errorf("by Enter: %q, %q left", q, p.question.Text())
	}
	// Forgotten: what the old conversation still says is not shown.
	s.push(&p.fresh)
	s.app.fakeAssistant.says(assistant.Event{Kind: assistant.Text, Text: "late"})
	s.frame()
	s.settle("the session closed", func() bool {
		s.app.asstMu.Lock()
		defer s.app.asstMu.Unlock()
		return s.app.fakeAssistant.closed == 1
	})
	if len(p.entries) != 0 || p.answering {
		t.Errorf("a new conversation: %+v", p.entries)
	}
}

func TestTheAssistantSaysWhyItCannotAnswer(t *testing.T) {
	// No agent, no button and no shortcut.
	s := newShell(t, 1400)
	s.app.noAgent = true
	s.u.m.started = true
	s.settle("looked for", func() bool { return s.u.m.assist.looked })
	s.frame()
	s.press("I", key.ModShortcut)
	if s.u.m.assist.open {
		t.Error("opened with no agent installed")
	}

	// The access off: nothing is asked, and the way to it is offered.
	s = newShell(t, 1400)
	s.app.agent.Enabled = false
	p := s.openAssistant()
	s.u.askAssistant("hello?")
	if len(p.entries) != 0 {
		t.Error("asked with the access off")
	}
	s.push(&p.allow)
	if !s.u.settings.open || settingsSections[s.u.settings.nav.Selected].id != "agent" {
		t.Error("the button did not open the Agent section")
	}
	// Switched on there, the panel knows it once the settings close.
	s.app.agentMu.Lock()
	s.app.agent.Enabled = true
	s.app.agentMu.Unlock()
	s.press(key.NameEscape, 0)
	s.settle("the access read again", func() bool { return !s.u.settings.open && p.access.Enabled })

	s.app.fakeAssistant.startErr = errors.New("no such file")
	s.u.askAssistant("hello?")
	s.settle("the failure", func() bool { return !p.answering })
	if last := p.entries[len(p.entries)-1]; last.kind != chatProblem || last.text != "no such file" || p.session != nil {
		t.Errorf("after a failed start: %+v", last)
	}
	// A session that ends is started again by the next question.
	s.app.fakeAssistant.startErr = nil
	s.u.askAssistant("again")
	s.settle("the session", func() bool { return p.session != nil })
	s.app.fakeAssistant.says(assistant.Event{Kind: assistant.Ended, Err: assistant.ErrSignedOut})
	s.frame()
	if last := p.entries[len(p.entries)-1]; p.session != nil || !strings.Contains(last.text, "signed in to Claude Code") {
		t.Errorf("signed out: %+v", last)
	}
}

// The panel is dragged by its left edge, beside the page where there is room
// and over it where there is not.
func TestTheAssistantIsResizedFromItsEdge(t *testing.T) {
	s := newShell(t, 1400).allowed()
	p := s.openAssistant()
	from := p.drawnAt
	if p.over || from != int(assistantWidth) {
		t.Fatalf("over the page %v, %d wide", p.over, from)
	}
	edge := float32(s.size.X - from + 3)
	at := func(kind pointer.Kind, x float32) {
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, 400)})
		s.frame()
	}
	at(pointer.Press, edge)
	for x := edge; x >= edge-100; x -= 20 {
		at(pointer.Move, x)
	}
	at(pointer.Release, edge-100)
	s.frame()
	if p.drawnAt < from+95 || p.drawnAt > from+105 {
		t.Errorf("dragged 100 wider: %d, from %d", p.drawnAt, from)
	}
	s = newShell(t, 800).allowed()
	if p := s.openAssistant(); !p.over {
		t.Error("beside a page with no room")
	}
}

// allowedAt is somebody of a server who may have an agent, with it switched on.
func (s *shell) allowedAt(role accounts.Role, change func(*app.TeamState)) *shell {
	s.allowed()
	s.app.isAt(atServer(role, func(st *app.TeamState) {
		st.Agent = true
		if change != nil {
			change(st)
		}
	}))
	s.frame()
	return s
}

// On a server it is there for whom an administrator allows an agent, and leaves with that
// right; what one person asked is not there for the next.
func TestTheAssistantOnAServerIsForWhoIsAllowed(t *testing.T) {
	s := newMember(t, 1400, accounts.Reader).allowedAt(accounts.Reader, nil)
	p := s.openAssistant()
	ask := func() {
		s.t.Helper()
		s.u.askAssistant("what is wrong?")
		s.settle("the session", func() bool { return p.session != nil })
		s.app.fakeAssistant.says(doneEvent)
		s.frame()
	}
	ask()

	// A server that is away for a moment ends nothing.
	s.allowedAt(accounts.Reader, lostWith(team.Away))
	if !p.open || p.session == nil {
		t.Error("the conversation ended with the connection")
	}

	s.app.isAt(atServer(accounts.Reader, nil))
	s.frame()
	if p.open || p.found || p.session != nil || len(p.entries) != 0 || s.shows(&s.u.hdr.assistant) {
		t.Errorf("the right is gone: %+v", p)
	}
	s.press("I", key.ModShortcut)
	if p.open {
		t.Error("opened by its shortcut without the right")
	}

	s.allowedAt(accounts.Reader, nil)
	if !p.found {
		t.Fatal("not there again with the right")
	}
	s.press("I", key.ModShortcut)
	ask()
	s.allowedAt(accounts.Reader, func(st *app.TeamState) { st.User, st.Person.Name = "bob", "bob" })
	if p.open || p.session != nil || len(p.entries) != 0 {
		t.Errorf("bob finds what ana asked: %+v", p.entries)
	}
}
