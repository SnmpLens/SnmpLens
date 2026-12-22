package native

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
)

// fakeAgent is what an agent is allowed, as the Agent section reads and
// writes it.
type fakeAgent struct {
	agentMu sync.Mutex
	agent   app.AgentSettings
	broken  error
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

	s.app.agentMu.Lock()
	s.app.broken = errors.New("disk full")
	s.app.agentMu.Unlock()
	s.tick(&v.enabled)
	s.settle("the refusal", func() bool { return !v.saving })
	if !v.enabled.Value {
		t.Error("the box says off while the access is on")
	}
}
