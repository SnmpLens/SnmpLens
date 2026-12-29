package app

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/agentcli"
	"SnmpLens/pkg/flatpak"
	"SnmpLens/pkg/logs"
)

// Settings > Agent, for the window drawn without the webview: whether an AI
// agent may use SnmpLens, which targets it may query, how its program is told
// to start `SnmpLens mcp`, and what it has asked. The classic window has no
// such section: nothing is added to the window that goes.

// AgentSettings is what the section shows.
type AgentSettings struct {
	Enabled bool
	// Writes is whether values to write may be proposed, and Proposes whether an agent
	// connected from outside may propose anything.
	Writes, Proposes bool
	// Tests is whether an agent may test the network, and Places what the person listed for
	// it beside the targets granted.
	Tests  bool
	Places []string
	// Problem is why the access could not be read; nothing is allowed then.
	Problem string
	// Targets is the target list, each with whether it is granted.
	Targets []AgentTarget
	// ClaudeCode is the command that adds SnmpLens to Claude Code; Config is
	// what the other programs read, the mcpServers object most of them share.
	ClaudeCode string
	Config     string
	// Calls are the newest calls, the newest first.
	Calls []agent.Call
}

// AgentTarget is a target of the list and whether the agent may query it.
type AgentTarget struct {
	Address string
	Label   string
	Granted bool
}

// recentCalls is how many calls the section lists.
const recentCalls = 15

func (a *App) agentSettings() AgentSettings {
	dir := a.agentDir()
	acc, err := agent.Load(dir)
	s := AgentSettings{Enabled: acc.Enabled, Writes: acc.Writes, Proposes: acc.Proposes, Tests: acc.Tests, Places: acc.Places}
	if err != nil {
		s.Problem = err.Error()
	}
	for _, t := range readTargetBook(a.loadSettings()).List {
		s.Targets = append(s.Targets, AgentTarget{Address: t.Address, Label: t.Label, Granted: slices.Contains(acc.Targets, t.Address)})
	}
	s.ClaudeCode, s.Config = agentConnect(agentCommand(), runtime.GOOS)
	s.Calls, err = agent.Recent(dir, recentCalls)
	if err != nil && s.Problem == "" {
		s.Problem = err.Error()
	}
	return s
}

// agentCommand is how a program outside starts this copy's MCP server.
func agentCommand() []string {
	if flatpak.Sandboxed() {
		return []string{"flatpak", "run", flatpak.ID(), "mcp"}
	}
	exe, err := os.Executable()
	if err != nil {
		exe = "SnmpLens"
	}
	return []string{exe, "mcp"}
}

// agentConnect writes that command as Claude Code's own command line, and as
// the JSON the others keep.
func agentConnect(command []string, goos string) (claudeCode, config string) {
	words := []string{"claude", "mcp", "add", "--scope", "user", "snmplens", "--"}
	for _, w := range command {
		words = append(words, shellWord(w, goos))
	}
	body, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{
		"snmplens": map[string]any{"command": command[0], "args": command[1:]},
	}}, "", "  ")
	return strings.Join(words, " "), string(body)
}

// shellWord quotes a word for the shell a person of that system pastes into:
// double quotes on Windows, which cmd and PowerShell both read and no path can
// contain, single ones elsewhere.
func shellWord(w, goos string) string {
	plain := !strings.ContainsFunc(w, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(`-_./:\+@`, r))
	})
	switch {
	case goos == "windows" && plain:
		return w
	case goos == "windows":
		return `"` + w + `"`
	case plain && !strings.Contains(w, `\`):
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

// allowAgent switches the agent's access on or off, the targets granted kept.
func (a *App) allowAgent(on bool) error {
	if a.team != nil {
		return a.team.allowAgent(on)
	}
	_, err := agent.Change(a.dataDir, func(acc *agent.Access) { acc.Enabled = on })
	return err
}

// grantAgent grants targets of the list to the agent, or takes them back.
func (a *App) grantAgent(addresses []string, on bool) error {
	d, err := a.readSettings()
	if err != nil {
		return err
	}
	listed := listedTargets(d)
	_, err = agent.Change(a.agentDir(), func(acc *agent.Access) {
		acc.Targets = slices.DeleteFunc(acc.Targets, func(t string) bool { return !listed[t] || slices.Contains(addresses, t) })
		if on {
			for _, t := range addresses {
				if listed[t] && !slices.Contains(acc.Targets, t) {
					acc.Targets = append(acc.Targets, t)
				}
			}
		}
	})
	return err
}

func listedTargets(d settingsDoc) map[string]bool {
	listed := map[string]bool{}
	for _, t := range readTargetBook(d).List {
		listed[t.Address] = true
	}
	return listed
}

// dropGrants takes back what was granted for targets the list no longer
// holds, each time the settings are written, by either window: a target
// deleted and added again one day is another target, and is granted again or
// not at all.
//
// It is this computer's list, whichever one the window shows: what was granted
// on a server is apart (dropTeamGrants).
func (a *App) dropGrants() { a.dropGrantsOf(a.dataDir, localDocuments{a}) }

func (a *App) dropGrantsOf(dir string, docs documents) {
	acc, err := agent.Load(dir)
	if err != nil || len(acc.Targets) == 0 {
		return
	}
	d, _, err := settingsOf(docs)
	if err != nil {
		return
	}
	listed := listedTargets(d)
	gone := func(t string) bool { return !listed[t] }
	if !slices.ContainsFunc(acc.Targets, gone) {
		return
	}
	if _, err := agent.Change(dir, func(acc *agent.Access) { acc.Targets = slices.DeleteFunc(acc.Targets, gone) }); err != nil {
		logs.Warnf("agent: the targets removed could not be taken back: %v", err)
	}
}

// AgentPrograms are the agents installed for this person, each with whether it
// starts this copy's server; seen is false in a Flatpak, whose sandbox shows
// none of the computer's programs. It starts each of them, so it is asked for
// when the section is opened and not every time the section reads itself.
func (l *Lifecycle) AgentPrograms(ctx context.Context) (programs []agentcli.Program, seen bool) {
	if flatpak.Sandboxed() {
		return nil, false
	}
	return agentcli.List(ctx, agentCommand()), true
}

// ConnectAgent adds this copy's server to the program id.
func (l *Lifecycle) ConnectAgent(ctx context.Context, id string) error {
	return agentcli.Connect(ctx, id, agentCommand())
}

// DisconnectAgent takes it out again.
func (l *Lifecycle) DisconnectAgent(ctx context.Context, id string) error {
	return agentcli.Disconnect(ctx, id)
}

// AgentSettings is the Agent section of the settings, read afresh.
func (l *Lifecycle) AgentSettings() AgentSettings { return l.a.agentSettings() }

// AllowAgent switches the access for AI agents on or off.
func (l *Lifecycle) AllowAgent(on bool) error { return l.a.allowAgent(on) }

// AllowProposals switches on or off that an agent connected from outside may propose what the
// Assistant does, in this window.
func (l *Lifecycle) AllowProposals(on bool) error {
	_, err := agent.Change(l.a.agentDir(), func(acc *agent.Access) { acc.Proposes = on })
	return err
}

// AllowWrites switches on or off that the assistant may propose values to
// write.
func (l *Lifecycle) AllowWrites(on bool) error {
	_, err := agent.Change(l.a.agentDir(), func(acc *agent.Access) { acc.Writes = on })
	return err
}

// AllowTests switches on or off that an agent may test the network.
func (l *Lifecycle) AllowTests(on bool) error {
	_, err := agent.Change(l.a.agentDir(), func(acc *agent.Access) { acc.Tests = on })
	return err
}

// ListPlaces adds to where the tests may go what was typed, all of it or none.
func (l *Lifecycle) ListPlaces(text string) error {
	places, err := agent.ReadPlaces(text)
	if err != nil {
		return err
	}
	full := false
	_, err = agent.Change(l.a.agentDir(), func(acc *agent.Access) {
		list := slices.Clone(acc.Places)
		for _, p := range places {
			if s := p.String(); !slices.Contains(list, s) {
				list = append(list, s)
			}
		}
		if full = len(list) > agent.MaxPlaces; !full {
			acc.Places = list
		}
	})
	if err == nil && full {
		return agent.ErrPlacesFull
	}
	return err
}

// UnlistPlace takes one out.
func (l *Lifecycle) UnlistPlace(place string) error {
	_, err := agent.Change(l.a.agentDir(), func(acc *agent.Access) {
		acc.Places = slices.DeleteFunc(acc.Places, func(p string) bool { return p == place })
	})
	return err
}

// GrantAgent grants targets to the agent, or takes them back.
func (l *Lifecycle) GrantAgent(addresses []string, on bool) error {
	return l.a.grantAgent(addresses, on)
}
