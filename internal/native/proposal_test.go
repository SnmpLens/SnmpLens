package native

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/assistant"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
)

// proposed has the agent call one of its tools that propose, and gives the
// card.
func (s *shell) proposed(p *assistantPanel, tool string, in any, failed bool) *proposal {
	s.t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		s.t.Fatal(err)
	}
	if p.session == nil {
		s.u.askAssistant("correct it")
		s.settle("the session", func() bool { return p.session != nil })
	}
	id := string(rune('a' + len(p.entries)))
	s.app.fakeAssistant.says(assistant.Event{Kind: assistant.Call, ID: id, Tool: tool, Input: string(body)})
	s.frame()
	pr := p.entries[len(p.entries)-1].proposal
	if pr == nil || pr.state != proposalChecking {
		s.t.Fatalf("while it is checked: %+v", pr)
	}
	s.app.fakeAssistant.says(assistant.Event{Kind: assistant.CallDone, ID: id, Failed: failed})
	s.app.fakeAssistant.says(doneEvent)
	s.frame()
	s.frame()
	return pr
}

// lastAsked asks a question and gives what the agent was sent.
func (s *shell) lastAsked(p *assistantPanel, q string) string {
	s.t.Helper()
	n := len(s.app.questions())
	s.u.askAssistant(q)
	s.settle("asked", func() bool { return len(s.app.questions()) == n+1 })
	s.app.fakeAssistant.says(doneEvent)
	s.frame()
	return s.app.questions()[n]
}

func TestAProposedCorrectionGoesIntoTheEditorWhenAccepted(t *testing.T) {
	s, e := editorShell(t)
	s.allowed()
	s.openFile(e, "OTHER-MIB")
	before := e.buffer
	first := strings.SplitN(before, "\n", 2)[0]
	p := s.openAssistant()
	fix := agent.MibProposal{File: "OTHER-MIB", Edits: []agent.MibEdit{{Old: first, New: first + " -- corrected"}}, Summary: "A remark"}

	pr := s.proposed(p, agent.ToolProposeMib, fix, false)
	if e.buffer != before || pr.state != proposalOffered {
		t.Fatalf("written before it was accepted: %+v", pr)
	}
	if d := s.drawn(); !strings.Contains(d, "corrected") || !strings.Contains(d, "A remark") {
		t.Errorf("the card does not show it: %q", d)
	}
	s.push(&pr.decline)
	if e.buffer != before || pr.state != proposalDeclined {
		t.Errorf("declined: %+v", pr)
	}
	if q := s.lastAsked(p, "another way"); !strings.Contains(q, `the person declined the proposal for "OTHER-MIB"`) || !strings.HasSuffix(q, "another way") {
		t.Errorf("told %q", q)
	}

	pr = s.proposed(p, agent.ToolProposeMib, fix, false)
	s.push(&pr.apply)
	s.settle("in the editor", func() bool { return e.buffer != before })
	if pr.state != proposalApplied || !strings.HasPrefix(e.buffer, first+" -- corrected\n") || !e.dirty() {
		t.Errorf("applied: %+v, %q", pr, e.buffer)
	}
	if q := s.lastAsked(p, "and now?"); !strings.Contains(q, "not saved yet") {
		t.Errorf("told %q", q)
	}
	if q := s.lastAsked(p, "again"); q != "again" {
		t.Errorf("told twice: %q", q)
	}
	if !e.surface.undo() || e.surface.text() != before {
		t.Error("it is not one undo")
	}
	s.u.editorChanged()

	// The text changed meanwhile: nothing is written, and it is said.
	pr = s.proposed(p, agent.ToolProposeMib, agent.MibProposal{File: "OTHER-MIB", Edits: []agent.MibEdit{{Old: "not there", New: "x"}}}, false)
	s.push(&pr.apply)
	if pr.state != proposalOffered || pr.problem == "" || e.buffer != before {
		t.Errorf("over a text that moved: %+v", pr)
	}
	// One the tool refused is a call that failed, with nothing to press.
	if pr = s.proposed(p, agent.ToolProposeMib, fix, true); pr.state != proposalChecking {
		t.Errorf("a refused proposal is offered: %+v", pr)
	}
}

func TestAProposalOpensItsFile(t *testing.T) {
	s, e := editorShell(t)
	s.allowed()
	p := s.openAssistant()
	pr := s.proposed(p, agent.ToolProposeMib, agent.MibProposal{File: "NEW-MIB", Text: "NEW-MIB DEFINITIONS ::= BEGIN\nEND\n"}, false)
	s.push(&pr.apply)
	s.settle("a new file", func() bool { return e.src != nil && e.src.Name == "NEW-MIB" && e.dirty() })
	if pr.state != proposalApplied || !s.u.lib.editor || !strings.HasPrefix(e.buffer, "NEW-MIB DEF") {
		t.Errorf("a new module: %+v %q", pr, e.buffer)
	}
	// Another file, over changes not saved: asked first.
	pr = s.proposed(p, agent.ToolProposeMib, agent.MibProposal{File: "OTHER-MIB", Text: "OTHER-MIB DEFINITIONS ::= BEGIN\n-- rewritten\nEND\n"}, false)
	s.push(&pr.apply)
	s.settle("the question", func() bool { return e.asking != nil })
	if pr.state != proposalOffered || e.src.Name != "NEW-MIB" {
		t.Errorf("before the answer: %+v %s", pr, e.src.Name)
	}
	then := e.asking.then
	e.asking = nil
	then()
	s.settle("the other file", func() bool { return e.src.Name == "OTHER-MIB" && e.dirty() })

	pr = s.proposed(p, agent.ToolProposeMib, agent.MibProposal{File: "../service.json", Text: "x"}, false)
	s.push(&pr.apply)
	s.settle("the path refused", func() bool { return pr.problem != "" })
	if pr.state != proposalOffered || e.src.Name != "OTHER-MIB" {
		t.Errorf("a path is taken: %+v", pr)
	}
}

func TestAProposedPresetIsAddedWhenAccepted(t *testing.T) {
	s := newShell(t, 1400).allowed()
	p := s.openAssistant()
	in := agent.PresetProposal{Summary: "The uptime", Preset: preset.Preset{FormatVersion: 1, Name: "Core uptime", IntervalSec: 60,
		Widgets: []preset.Widget{{Kind: preset.KindValue, Title: "Up since", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}}}
	pr := s.proposed(p, agent.ToolProposePreset, in, false)
	if d := s.drawn(); pr.state != proposalOffered || !strings.Contains(d, "Core uptime") || !strings.Contains(d, "Up since") {
		t.Fatalf("the card: %+v %q", pr, s.drawn())
	}
	s.app.addErr = errors.New("the disk is full")
	s.push(&pr.apply)
	s.settle("the failure", func() bool { return pr.problem != "" })
	if pr.state != proposalOffered {
		t.Errorf("failed: %+v", pr)
	}
	s.app.asstMu.Lock()
	s.app.addErr = nil
	s.app.asstMu.Unlock()
	s.frame()
	s.push(&pr.apply)
	s.settle("added", func() bool { return pr.state == proposalApplied })
	if len(s.app.added) != 1 || s.app.added[0].Name != "Core uptime" || pr.problem != "" {
		t.Errorf("added %+v", s.app.added)
	}
	s.frame()
	s.app.library = map[string]preset.Preset{pr.file: *pr.preset}
	s.push(&pr.to)
	s.frame()
	if l := s.u.watching.library; l == nil || l.open != pr.file || s.u.tab.Selected != indexOf(tabMonitor) {
		t.Error("the model is not opened")
	}
	s.u.watching.library = nil
	s.frame()
	// One that is not valid is not offered, whatever the agent's process said.
	in.Preset.Widgets[0].OIDs = []string{"sysUpTime.0"}
	if pr = s.proposed(p, agent.ToolProposePreset, in, false); pr.state != proposalChecking {
		t.Errorf("offered: %+v", pr)
	}
}

func TestTheAssistantIsAskedFromTheEditorAndThePresets(t *testing.T) {
	s, e := editorShell(t)
	s.allowed()
	s.u.m.started = true
	p := s.u.m.assist
	s.settle("the agent found", func() bool { return p.found })
	s.openFile(e, "OTHER-MIB")
	s.frame()
	s.push(&e.askFile)
	if p.attached == nil || p.attached.label != "OTHER-MIB" || !strings.Contains(p.attached.text, "MIB file open") {
		t.Fatalf("about the file: %+v", p.attached)
	}
	p.question.SetText("")
	s.u.askAboutMib("OTHER-MIB", 0, []mib.Diagnostic{{Line: 1, Severity: "error", Code: "syntax", Message: "wrong here"}})
	if a := p.attached; !strings.Contains(a.label, "OTHER-MIB") || !strings.Contains(a.text, "line 1, error, syntax: wrong here") || !strings.Contains(a.text, "on line 1") {
		t.Errorf("about a word: %+v", a)
	}
	if p.question.Text() != s.u.tr.T("native.assistant.correct") {
		t.Errorf("begun: %q", p.question.Text())
	}
	offered := false
	for _, en := range textMenu(textAbout{ask: true}) {
		offered = offered || en.action == "ask"
	}
	if !offered {
		t.Error("the text's menu does not offer it")
	}
	for _, en := range textMenu(textAbout{}) {
		if en.action == "ask" {
			t.Error("offered with no agent")
		}
	}

	s.u.tab.Selected = indexOf(tabMonitor)
	s.u.openModels("")
	s.frame()
	s.push(&s.u.watching.library.ask)
	if s.u.settings.open || p.attached != nil || !strings.HasPrefix(p.question.Text(), s.u.tr.T("native.assistant.makePreset")) {
		t.Errorf("a preset: settings open %v, %q", s.u.settings.open, p.question.Text())
	}
}

func TestAProposedSetIsSentWhenAccepted(t *testing.T) {
	s := newShell(t, 1400).allowed()
	p := s.openAssistant()
	s.app.plan = app.SetPlan{Target: "10.0.0.1", Label: "Core", Changes: []app.PlannedSet{
		{Name: "ifAdminStatus.3", OID: "1.3.6.1.2.1.2.2.1.7.3", Value: "2", Type: "Integer", Shown: "down(2)", Current: "up(1)"}}}
	in := agent.SetProposal{Target: "Core", Summary: "Harmless", Changes: []agent.SetChange{{Object: "ifAdminStatus.3", Value: "down"}}}
	offered := func() *proposal {
		pr := s.proposed(p, agent.ToolProposeSet, in, false)
		s.settle("the plan", func() bool { return pr.state != proposalChecking })
		s.frame()
		return pr
	}
	pr := offered()
	if d := s.drawn(); !strings.Contains(d, "ifAdminStatus.3") || !strings.Contains(d, "up(1)") || !strings.Contains(d, "down(2)") || !strings.Contains(d, "Core") {
		t.Fatalf("the card: %q", d)
	}
	// Pressed the moment it appears, it is a click meant for something else.
	pr.armed = s.gtx.Now.Add(time.Hour)
	s.frame()
	pr.apply.Click()
	s.frame()
	if len(s.app.fakeAssistant.written) != 0 || pr.state != proposalOffered {
		t.Fatalf("sent before the button answers: %+v", pr)
	}
	pr.armed = time.Time{}
	s.frame()
	s.push(&pr.apply)
	s.settle("sent", func() bool { return pr.state == proposalApplied })
	if len(s.app.fakeAssistant.written) != 1 || s.app.fakeAssistant.written[0].Changes[0].Value != "2" {
		t.Errorf("sent %+v", s.app.fakeAssistant.written)
	}
	if q := s.lastAsked(p, "well?"); !strings.Contains(q, "the device accepted") {
		t.Errorf("told %q", q)
	}

	// Refused by the device: said, and not offered again.
	s.app.sendErr = errors.New("set failed: notWritable")
	pr = offered()
	pr.armed = time.Time{}
	s.frame()
	s.push(&pr.apply)
	s.settle("refused", func() bool { return pr.state == proposalRefused })
	if !strings.Contains(pr.problem, "notWritable") || !strings.Contains(s.lastAsked(p, "?"), "notWritable") {
		t.Errorf("refused: %+v", pr)
	}
	// Taken back in the settings since: nothing to press.
	s.app.planErr = app.ErrWritesOff
	if pr = offered(); pr.state != proposalRefused || pr.problem == "" {
		t.Errorf("while it is off: %+v", pr)
	}
	pr.apply.Click()
	s.frame()
	if len(s.app.fakeAssistant.written) != 2 {
		t.Errorf("%d were sent", len(s.app.fakeAssistant.written))
	}
}

// What the agent proposes on a server is applied with the rights of the person: a card says
// who could, and sends nothing for the others.
func TestAProposalOnAServerTakesTheRightsOfThePerson(t *testing.T) {
	s := newMember(t, 1400, accounts.Reader).allowedAt(accounts.Reader, nil)
	p := s.openAssistant()
	dash := agent.PresetProposal{Summary: "The uptime", Preset: preset.Preset{FormatVersion: 1, Name: "Core uptime", IntervalSec: 60,
		Widgets: []preset.Widget{{Kind: preset.KindValue, Title: "Up since", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}}}
	module := agent.MibProposal{File: "NEW-MIB", Summary: "A module", Text: "NEW-MIB DEFINITIONS ::= BEGIN\nEND\n"}
	set := agent.SetProposal{Target: "Core", Summary: "Harmless", Changes: []agent.SetChange{{Object: "ifAdminStatus.3", Value: "down"}}}
	s.app.plan = app.SetPlan{Target: "10.0.0.1", Changes: []app.PlannedSet{{Name: "ifAdminStatus.3", OID: "1.3.6.1.2.1.2.2.1.7.3", Value: "2", Type: "Integer", Shown: "down(2)"}}}

	for tool, in := range map[string]any{agent.ToolProposePreset: dash, agent.ToolProposeMib: module} {
		pr := s.proposed(p, tool, in, false)
		if pr.state != proposalOffered || s.shows(&pr.apply) || !s.shows(&pr.decline) {
			t.Errorf("%s to a reader: %+v", tool, pr)
		}
		s.push(&pr.decline)
	}
	pr := s.proposed(p, agent.ToolProposeSet, set, false)
	s.settle("the plan", func() bool { return pr.state != proposalChecking })
	if pr.state != proposalRefused || s.shows(&pr.apply) {
		t.Errorf("values to somebody who may write none: %+v", pr)
	}
	s.wants("ifAdminStatus.3", s.u.tr.T("native.team.only.write"))

	s.allowedAt(accounts.Operator, func(st *app.TeamState) { st.Writes, st.Mibs = true, true })
	for tool, in := range map[string]any{agent.ToolProposePreset: dash, agent.ToolProposeMib: module, agent.ToolProposeSet: set} {
		pr := s.proposed(p, tool, in, false)
		s.settle("the card", func() bool { return pr.state == proposalOffered })
		pr.armed = time.Time{}
		s.frame()
		if !s.shows(&pr.apply) {
			t.Errorf("%s is not offered to who may: %+v", tool, pr)
		}
	}
}

// A tool of the Network tab is opened with what it is about, and asks nobody anything.
func TestAProposedToolIsOpenedAndNotStarted(t *testing.T) {
	s := newShell(t, 1280)
	s.allowed()
	p := s.openAssistant()
	for _, c := range []struct {
		in   agent.OpenProposal
		view int
		held func() string
	}{
		{agent.OpenProposal{Tool: "radius", Target: "192.0.2.12"}, netRADIUS, func() string { return s.u.network.pages.radius.server.Text() }},
		{agent.OpenProposal{Tool: "all", Target: "https://user:hunter2xyz@nas.example/login"}, netAll, func() string { return s.u.network.pages.all.target.Text() }},
		{agent.OpenProposal{Tool: "wake", Target: "00:00:5e:00:53:01"}, netWake, func() string { return s.u.network.tools.wake.mac.Text() }},
		{agent.OpenProposal{Tool: "ipscan", Target: "192.0.2.0/28"}, netIPScan, func() string { return s.u.network.ips.addresses.Text() }},
		{agent.OpenProposal{Tool: "dhcp"}, netDHCP, nil},
	} {
		s.u.tab.Selected = 0
		pr := s.proposed(p, agent.ToolProposeOpen, c.in, false)
		if pr.state != proposalOffered || tabs[s.u.tab.Selected].id == tabNetwork {
			t.Fatalf("%s, opened before it was accepted: %+v", c.in.Tool, pr)
		}
		s.wants(s.u.say(toolOf(c.view).name), s.u.tr.T("native.assistant.openTool"))
		s.push(&pr.apply)
		s.frame()
		if pr.state != proposalApplied || tabs[s.u.tab.Selected].id != tabNetwork || s.u.network.view != c.view {
			t.Errorf("%s: %+v, on view %d", c.in.Tool, pr, s.u.network.view)
		}
		if c.held != nil && c.held() != c.in.What() {
			t.Errorf("%s holds %q, want %q", c.in.Tool, c.held(), c.in.What())
		}
		if strings.Contains(s.drawn(), "hunter2xyz") {
			t.Errorf("%s shows what was in the address", c.in.Tool)
		}
	}
	if asked := s.app.netCalls(); len(asked) != 0 || s.u.network.pages.all.running() {
		t.Errorf("asked: %q", asked)
	}
	if q := s.lastAsked(p, "done"); !strings.Contains(q, `the network tool "radius"`) || !strings.Contains(q, "has not necessarily run") {
		t.Errorf("told %q", q)
	}
}

// The words an agent has for the tools are those of the list, with what each is given.
func TestTheToolsTheAgentNamesAreTheWindows(t *testing.T) {
	ours := map[string]netTyped{}
	for _, k := range netKinds {
		for _, n := range k.tools {
			ours[n.id] = n.takes
		}
	}
	for id, takes := range agent.NetTools {
		var typed netTyped
		for _, k := range takes {
			typed |= typedKinds[k]
		}
		if have, ok := ours[id]; !ok || have != typed {
			t.Errorf("%s: the agent's is given %v, the window's %v, there %v", id, typed, have, ok)
		}
		delete(ours, id)
	}
	for id := range ours {
		t.Errorf("%s: the agent has no word for it", id)
	}
	words := reflect.TypeFor[agent.OpenProposal]().Field(0).Tag.Get("jsonschema")
	for id := range agent.NetTools {
		if !regexp.MustCompile(`\b` + id + `\b`).MatchString(words) {
			t.Errorf("%s: its schema does not say it", id)
		}
	}
}
