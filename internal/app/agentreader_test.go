package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// The agent's process opens what the window sealed, and writes nothing.
func TestTheAgentsProcessOpensTheSealedIdentifiers(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Community: "s3cr3t-ro"})
	a := newBackupApp(t)
	sealed, err := a.SettingsSeal([]string{"s3cr3t-ro"})
	if err != nil {
		t.Fatal(err)
	}
	saveSettings(t, a, map[string]any{"community": sealed[0], "targets": d.Target()})
	if err := a.allowAgent(true); err != nil {
		t.Fatal(err)
	}
	if err := a.grantAgent([]string{d.Target()}, true); err != nil {
		t.Fatal(err)
	}
	r := NewAgentReader(a.configDir)
	res, err := r.Get(context.Background(), d.Target(), []string{"1.3.6.1.2.1.1.5.0"})
	if err != nil || len(res.Results) != 1 {
		t.Fatalf("reading with a sealed community: %+v, %v", res, err)
	}
	if r.a.secrets.Set("x", "y") == nil || r.a.secrets.Delete(secrets.SettingsKeyRef()) == nil {
		t.Error("the agent's process can write the secret store")
	}
}

// Settings that seal nothing need no key, and a question does not make one.
func TestAQuestionMintsNoKey(t *testing.T) {
	d := simtest.Start(t, simulator.Device{})
	a := &App{configDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": d.Target()})
	_ = a.allowAgent(true)
	_ = a.grantAgent([]string{d.Target()}, true)
	r := NewAgentReader(a.configDir)
	if _, err := r.Get(context.Background(), d.Target(), []string{"1.3.6.1.2.1.1.5.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.a.secrets.Get(secrets.SettingsKeyRef()); err != secrets.ErrNotFound {
		t.Errorf("a settings key was made: %v", err)
	}
}

func TestADeviceIsNamedByItsAddressOrItsOwnLabel(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1 # core\n10.0.0.2 # edge\n//10.0.0.3 # edge\n10.0.0.4 # secret"})
	_ = a.allowAgent(true)
	if err := a.grantAgent([]string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.9.9.9"}, true); err != nil {
		t.Fatal(err)
	}
	r := NewAgentReader(a.configDir)
	// Switched off in the list is out of the Operations tab, not of the grant.
	if devices, err := r.Devices(); err != nil || len(devices) != 3 {
		t.Fatalf("the devices: %+v, %v", devices, err)
	}
	if d, err := r.Device("CORE"); err != nil || d.Address != "10.0.0.1" {
		t.Errorf("by its label: %+v, %v", d, err)
	}
	if _, err := r.Device("edge"); err == nil || !strings.Contains(err.Error(), "2 targets") {
		t.Errorf("a label two bear: %v", err)
	}
	for _, name := range []string{"secret", "10.0.0.4", "10.9.9.9", ""} {
		if d, err := r.Device(name); err != ErrNotGranted {
			t.Errorf("%q: %+v, %v", name, d, err)
		}
	}
}

// A grant goes with its target.
func TestAGrantLeavesWithItsTarget(t *testing.T) {
	a := &App{configDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1\n10.0.0.2"})
	if err := a.grantAgent([]string{"10.0.0.1", "10.0.0.2"}, true); err != nil {
		t.Fatal(err)
	}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.2"})
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1\n10.0.0.2\n10.0.0.5"})
	if acc, _ := agent.Load(a.configDir); !slices.Equal(acc.Targets, []string{"10.0.0.2"}) {
		t.Errorf("a target deleted and added again is granted: %v", acc.Targets)
	}
	if err := a.grantAgent([]string{"10.0.0.5"}, true); err != nil {
		t.Fatal(err)
	}
	if acc, _ := agent.Load(a.configDir); !slices.Equal(acc.Targets, []string{"10.0.0.2", "10.0.0.5"}) {
		t.Errorf("granted: %v", acc.Targets)
	}
	if err := a.StateRemove("settings"); err != nil {
		t.Fatal(err)
	}
	if acc, _ := agent.Load(a.configDir); len(acc.Targets) != 0 {
		t.Errorf("granted after the settings were reset: %v", acc.Targets)
	}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1\n10.0.0.2\n10.0.0.5"})
	if err := a.grantAgent([]string{"10.0.0.2", "10.0.0.5"}, true); err != nil {
		t.Fatal(err)
	}
	if err := a.grantAgent([]string{"10.0.0.2"}, false); err != nil {
		t.Fatal(err)
	}
	s := a.agentSettings()
	if s.Enabled || !reflect.DeepEqual(s.Targets, []AgentTarget{{Address: "10.0.0.1"}, {Address: "10.0.0.2"}, {Address: "10.0.0.5", Granted: true}}) {
		t.Errorf("the section: %+v", s)
	}
}

// A MIB added while the agent's process runs is one it knows.
func TestTheAgentSeesTheMIBsAsTheyChange(t *testing.T) {
	a := newBackupApp(t)
	for _, name := range []string{"SNMPv2-SMI", "SNMPv2-TC", "SNMPv2-CONF"} {
		copyMib(t, a, name)
	}
	_ = a.allowAgent(true)
	r := NewAgentReader(a.configDir)
	mibs, err := r.MIBs()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mibs.Describe("ifDescr"); err == nil {
		t.Fatal("IF-MIB is loaded before it is there")
	}
	for _, name := range []string{"IF-MIB", "IANAifType-MIB", "SNMPv2-MIB"} {
		copyMib(t, a, name)
	}
	r.checked = r.checked.Add(-mibCheckEvery)
	if mibs, err = r.MIBs(); err != nil {
		t.Fatal(err)
	}
	if o, err := mibs.Describe("ifDescr"); err != nil || o.Module != "IF-MIB" {
		t.Errorf("after IF-MIB was added: %+v, %v", o, err)
	}
}

func copyMib(t *testing.T, a *App, name string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot, "mibs", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.persistentMibDir, name), body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTheCommandIsQuotedForItsShell(t *testing.T) {
	for _, c := range []struct{ exe, goos, want string }{
		{"/usr/bin/snmplens", "linux", "claude mcp add --scope user snmplens -- /usr/bin/snmplens mcp"},
		{"/home/o'neil/My Apps/SnmpLens", "linux", `claude mcp add --scope user snmplens -- '/home/o'\''neil/My Apps/SnmpLens' mcp`},
		{`C:\Program Files\SnmpLens\SnmpLens.exe`, "windows", `claude mcp add --scope user snmplens -- "C:\Program Files\SnmpLens\SnmpLens.exe" mcp`},
	} {
		got, config := agentConnect([]string{c.exe, "mcp"}, c.goos)
		if got != c.want {
			t.Errorf("%s: %s\nwant %s", c.exe, got, c.want)
		}
		if !strings.Contains(config, `"mcpServers"`) || !strings.Contains(config, `"args"`) {
			t.Errorf("the configuration: %s", config)
		}
	}
}
