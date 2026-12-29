package native

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/agentcli"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
)

// fakeAgent is what an agent is allowed, as the Agent section reads and
// writes it.
type fakeAgent struct {
	agentMu sync.Mutex
	agent   app.AgentSettings
	broken  error
	// programs are the agents of the computer; changed the changes asked.
	programs []agentcli.Program
	changed  []string
}

func (f *fakeAgent) AgentSettings() app.AgentSettings {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	st := f.agent
	st.Targets = slices.Clone(st.Targets)
	return st
}

func (f *fakeAgent) AllowAgent(on bool) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	if f.broken != nil {
		return f.broken
	}
	f.agent.Enabled = on
	return nil
}

func (f *fakeAgent) AllowWrites(on bool) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	f.agent.Writes = on
	return nil
}

func (f *fakeAgent) AllowProposals(on bool) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	f.agent.Proposes = on
	return nil
}

func (f *fakeAgent) AllowTests(on bool) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	f.agent.Tests = on
	return nil
}

func (f *fakeAgent) ListPlaces(text string) error {
	list, err := agent.ReadPlaces(text)
	if err != nil {
		return err
	}
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	for _, p := range list {
		f.agent.Places = append(slices.Clone(f.agent.Places), p.String())
	}
	return nil
}

func (f *fakeAgent) UnlistPlace(place string) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	f.agent.Places = slices.DeleteFunc(slices.Clone(f.agent.Places), func(p string) bool { return p == place })
	return nil
}

func (f *fakeAgent) GrantAgent(addresses []string, on bool) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	for i, t := range f.agent.Targets {
		if slices.Contains(addresses, t.Address) {
			f.agent.Targets[i].Granted = on
		}
	}
	return nil
}

func (f *fakeAgent) AgentPrograms(context.Context) ([]agentcli.Program, bool) {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	return slices.Clone(f.programs), true
}

func (f *fakeAgent) setProgram(id string, st agentcli.State) error {
	f.agentMu.Lock()
	defer f.agentMu.Unlock()
	f.changed = append(f.changed, id+" "+string(st))
	if f.broken != nil {
		return f.broken
	}
	for i := range f.programs {
		if f.programs[i].ID == id {
			f.programs[i].State = st
		}
	}
	return nil
}

func (f *fakeAgent) ConnectAgent(_ context.Context, id string) error {
	return f.setProgram(id, agentcli.Connected)
}

func (f *fakeAgent) DisconnectAgent(_ context.Context, id string) error {
	return f.setProgram(id, agentcli.Absent)
}

// An agent found on the computer is connected by its button and disconnected
// by the one that takes its place; a failure leaves it as it is.
func TestAnAgentFoundIsConnectedByItsButton(t *testing.T) {
	s := newShell(t, 1280)
	s.app.programs = []agentcli.Program{
		{ID: agentcli.ClaudeCode, Name: "Claude Code", Version: "2.1.355", State: agentcli.Absent, CanRemove: true},
		{ID: agentcli.OpenCode, Name: "opencode", Version: "2.5.1", State: agentcli.Elsewhere},
	}
	v := s.openAgent()
	p := &v.programs
	s.settle("the agents installed", func() bool { return p.read })
	s.push(&p.buttons[agentcli.ClaudeCode].connect)
	s.settle("the connection", func() bool { return p.busy == "" && p.list[0].State == agentcli.Connected })
	s.push(&p.buttons[agentcli.ClaudeCode].disconnect)
	s.settle("the disconnection", func() bool { return p.busy == "" && p.list[0].State == agentcli.Absent })
	s.app.agentMu.Lock()
	s.app.broken = errors.New("no such command")
	s.app.agentMu.Unlock()
	s.push(&p.buttons[agentcli.OpenCode].connect)
	s.settle("the refusal", func() bool { return p.busy == "" })
	if p.list[1].State != agentcli.Elsewhere || len(s.app.changed) != 3 {
		t.Errorf("after a failure: %+v, %v", p.list, s.app.changed)
	}
}

func (s *shell) openAgent() *agentForm {
	s.t.Helper()
	s.app.agent.Targets = []app.AgentTarget{{Address: "10.0.0.1", Label: "Core"}, {Address: "10.0.0.2"}}
	s.app.agent.ClaudeCode = "claude mcp add snmplens -- snmplens mcp"
	s.app.agent.Calls = []agent.Call{{Time: time.Now(), Client: "claude-code 2", Tool: "snmp_get", Target: "10.0.0.1", Asked: "sysDescr.0", Outcome: agent.Refused, Error: "not granted"}}
	s.u.openSettings()
	s.u.settings.nav.Selected = slices.IndexFunc(settingsSections, func(sec struct{ id, key, icon string }) bool { return sec.id == "agent" })
	v := &s.u.settings.agent
	s.settle("the agent's access", func() bool { return v.state != nil })
	return v
}

// Each box is written as it is ticked, and holds what Go then says.
func TestTheAgentSectionWritesWhatIsTicked(t *testing.T) {
	s := newShell(t, 1280)
	v := s.openAgent()
	s.tick(&v.enabled)
	s.settle("the access switched on", func() bool { return !v.saving && v.state.Enabled })
	s.tick(v.targets["10.0.0.2"])
	s.settle("one target granted", func() bool { return !v.saving && v.state.Targets[1].Granted })
	if s.app.AgentSettings().Targets[0].Granted {
		t.Error("the other target was granted with it")
	}

	s.tick(&v.writes)
	s.settle("writing allowed", func() bool { return !v.saving && v.state.Writes })
	s.tick(&v.writes)
	s.settle("writing taken back", func() bool { return !v.saving && !v.state.Writes })

	s.app.agentMu.Lock()
	s.app.broken = errors.New("disk full")
	s.app.agentMu.Unlock()
	s.tick(&v.enabled)
	s.settle("the refusal", func() bool { return !v.saving })
	if !v.enabled.Value {
		t.Error("the box says off while the access is on")
	}
}

// The network tests are a switch of their own, and what they reach is listed under it: what is
// wrong with something typed is said there, and it stays to be corrected.
func TestWhatTheNetworkTestsReachIsListed(t *testing.T) {
	s := newShell(t, 1280)
	v := s.openAgent()
	t1 := &v.tests
	if s.shows(&t1.on) {
		t.Error("tests can be allowed while no agent is")
	}
	s.tick(&v.enabled)
	s.settle("the access switched on", func() bool { return !v.saving && v.state.Enabled })
	if t1.on.Value || s.shows(&t1.add) {
		t.Error("the tests are on, or something is asked for them while they are off")
	}
	s.tick(&t1.on)
	s.settle("the tests allowed", func() bool { return !v.saving && v.state.Tests })

	list := func(text string) {
		t.Helper()
		t1.typed.SetText(text)
		s.frame()
		s.push(&t1.add)
		s.settle("listed or not", func() bool { return !v.saving })
		s.frame()
	}
	list("192.0.2.0/24, com")
	s.wants("com: " + s.u.tr.T("native.refusal.placeOpen"))
	if t1.typed.Text() == "" || len(v.state.Places) != 0 {
		t.Errorf("half of it is listed, or it is lost: %q, %q", t1.typed.Text(), v.state.Places)
	}
	list("0.0.0.0/0")
	s.wants(s.u.tr.T("native.refusal.placeTooBig"))
	list("192.0.2.0/24 *.Corp.example")
	if !slices.Equal(v.state.Places, []string{"192.0.2.0/24", "corp.example"}) || t1.typed.Text() != "" || t1.wrong != "" {
		t.Errorf("%q, %q, %q", v.state.Places, t1.typed.Text(), t1.wrong)
	}
	s.wants("corp.example")
	s.push(&t1.remove["corp.example"].click)
	s.settle("one taken out", func() bool { return !v.saving && len(v.state.Places) == 1 })

	// Off, what is listed is still there to be seen, and taken out.
	s.tick(&t1.on)
	s.settle("the tests taken back", func() bool { return !v.saving && !v.state.Tests })
	s.wants("192.0.2.0/24")
	if !s.shows(&t1.remove["192.0.2.0/24"].click) {
		t.Error("it cannot be taken out")
	}
}

// On a server an administrator allows it, person by person: whoever may not have one is
// told so, and is offered nothing that would be refused.
func TestAnAgentOnAServerIsForWhoIsAllowed(t *testing.T) {
	s := newMember(t, 1400, accounts.Reader)
	s.begins()
	s.app.agent.Targets = []app.AgentTarget{{Address: "10.0.0.1", Label: "Core"}}
	v := &s.u.settings.agent
	s.u.openSection("agent")
	s.frame()
	s.wants("On this server an administrator decides")
	if s.shows(&v.enabled) || v.programs.asked || s.u.m.assist.looked || s.shows(&s.u.hdr.assistant) {
		t.Error("an agent is offered to somebody who may not have one")
	}

	may := func(st *app.TeamState) { st.Agent = true }
	s.app.isAt(atServer(accounts.Reader, may))
	s.settle("the agent's access", func() bool { return v.state != nil })
	s.wants("the agent reads its devices and what it supervises, as you see them")
	s.app.agentMu.Lock()
	s.app.broken = team.NotYours
	s.app.agentMu.Unlock()
	s.tick(&v.enabled)
	s.settle("the refusal", func() bool { return !v.saving })
	s.frame()
	s.wants(s.u.tr.T("native.team.refusal.notYours"))
	if v.enabled.Value {
		t.Error("the box says on while the server said no")
	}
	s.app.agentMu.Lock()
	s.app.broken = nil
	s.app.agentMu.Unlock()
	s.tick(&v.enabled)
	s.settle("the access switched on", func() bool { return !v.saving && v.state.Enabled })
	if s.shows(&v.writes) {
		t.Error("proposing values is offered to somebody who may write none")
	}
	s.app.isAt(atServer(accounts.Reader, func(st *app.TeamState) { st.Agent, st.Writes = true, true }))
	s.frame()
	if !s.shows(&v.writes) {
		t.Error("proposing values is not offered to somebody who may write")
	}

	// Switched off with the server away, never on.
	away := func(st *app.TeamState) { may(st); lostWith(team.Away)(st) }
	s.app.isAt(atServer(accounts.Reader, away))
	s.frame()
	if !s.shows(&v.enabled) {
		t.Error("it cannot be switched off while the server is away")
	}
	s.tick(&v.enabled)
	s.settle("the access switched off", func() bool { return !v.saving && !v.state.Enabled })
	if s.shows(&v.enabled) {
		t.Error("it can be switched on while the server is away")
	}
}
