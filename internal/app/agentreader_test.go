package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
	r := NewAgentReaders(a.dataDir).Now()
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
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": d.Target()})
	_ = a.allowAgent(true)
	_ = a.grantAgent([]string{d.Target()}, true)
	r := NewAgentReaders(a.dataDir).Now()
	if _, err := r.Get(context.Background(), d.Target(), []string{"1.3.6.1.2.1.1.5.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.a.secrets.Get(secrets.SettingsKeyRef()); err != secrets.ErrNotFound {
		t.Errorf("a settings key was made: %v", err)
	}
}

func TestADeviceIsNamedByItsAddressOrItsOwnLabel(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1 # core\n10.0.0.2 # edge\n//10.0.0.3 # edge\n10.0.0.4 # secret"})
	_ = a.allowAgent(true)
	if err := a.grantAgent([]string{"10.0.0.1", "10.0.0.2", "10.0.0.3", "10.9.9.9"}, true); err != nil {
		t.Fatal(err)
	}
	r := NewAgentReaders(a.dataDir).Now()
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
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1\n10.0.0.2"})
	if err := a.grantAgent([]string{"10.0.0.1", "10.0.0.2"}, true); err != nil {
		t.Fatal(err)
	}
	saveSettings(t, a, map[string]any{"targets": "10.0.0.2"})
	saveSettings(t, a, map[string]any{"targets": "10.0.0.1\n10.0.0.2\n10.0.0.5"})
	if acc, _ := agent.Load(a.dataDir); !slices.Equal(acc.Targets, []string{"10.0.0.2"}) {
		t.Errorf("a target deleted and added again is granted: %v", acc.Targets)
	}
	if err := a.grantAgent([]string{"10.0.0.5"}, true); err != nil {
		t.Fatal(err)
	}
	if acc, _ := agent.Load(a.dataDir); !slices.Equal(acc.Targets, []string{"10.0.0.2", "10.0.0.5"}) {
		t.Errorf("granted: %v", acc.Targets)
	}
	if err := a.StateRemove("settings"); err != nil {
		t.Fatal(err)
	}
	if acc, _ := agent.Load(a.dataDir); len(acc.Targets) != 0 {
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
	r := NewAgentReaders(a.dataDir).Now()
	mibs, err := r.MIBs(context.Background())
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
	if mibs, err = r.MIBs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if o, err := mibs.Describe("ifDescr"); err != nil || o.Module != "IF-MIB" {
		t.Errorf("after IF-MIB was added: %+v, %v", o, err)
	}
}

// An import writes a module's new version over the old one, in place: the
// folder's own time does not move.
func TestTheAgentSeesAMIBReplacedInPlace(t *testing.T) {
	a := newBackupApp(t)
	for _, name := range []string{"SNMPv2-SMI", "SNMPv2-TC", "SNMPv2-CONF"} {
		copyMib(t, a, name)
	}
	_ = a.allowAgent(true)
	src := filepath.Join(t.TempDir(), "PROBE-MIB")
	version := func(date, object string) {
		t.Helper()
		body := `PROBE-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;
probe MODULE-IDENTITY
    LAST-UPDATED "` + date + `0000Z"
    ORGANIZATION "x"
    CONTACT-INFO "x"
    DESCRIPTION "x"
    ::= { enterprises 99999 }
` + object + ` OBJECT IDENTIFIER ::= { probe 1 }
END
`
		if err := os.WriteFile(src, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if res := a.ImportMibFiles([]string{src}); len(res) != 1 || !res[0].Success || res[0].Skipped {
			t.Fatalf("importing it: %+v", res)
		}
	}
	version("20200101", "probeBefore")
	r := NewAgentReaders(a.dataDir).Now()
	mibs, err := r.MIBs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mibs.OIDOf("probeBefore"); err != nil {
		t.Fatal(err)
	}
	version("20240101", "probeNow")
	r.checked = r.checked.Add(-mibCheckEvery)
	if mibs, err = r.MIBs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := mibs.OIDOf("probeNow"); err != nil {
		t.Errorf("the version imported over the old one is not loaded: %v", err)
	}
}

// A file of a folder under one added in the settings is read by the name the
// library gives it, loaded, and loaded again once it changed.
func TestTheAgentReadsTheFoldersUnderAnAddedOne(t *testing.T) {
	a := newBackupApp(t)
	copyMib(t, a, "SNMPv2-SMI")
	added := t.TempDir()
	if err := a.StateSave(mibPathsKey, `{"customPaths":["`+jsonEscape(added)+`"]}`); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(added, "poe"), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "ACME-MIB DEFINITIONS ::= BEGIN\nIMPORTS enterprises FROM SNMPv2-SMI;\nacme OBJECT IDENTIFIER ::= { enterprises 99999 }\nEND\n"
	path := filepath.Join(added, "poe", "ACME-MIB")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	// A module of that name being written in the editor is another file.
	if err := a.MibEditorSaveDraft("ACME-MIB", "a draft"); err != nil {
		t.Fatal(err)
	}
	_ = a.allowAgent(true)
	r := NewAgentReaders(a.dataDir).Now()
	ctx := context.Background()
	mibs, err := r.MIBs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mibs.OIDOf("acme"); err != nil {
		t.Errorf("the module is not loaded: %v", err)
	}
	if f, err := r.MibFile(ctx, "poe/ACME-MIB"); err != nil || f.Text != text || f.Unsaved {
		t.Errorf("its file: %+v, %v", f, err)
	}
	if f, err := r.MibFile(ctx, "ACME-MIB"); err != nil || f.Text != "a draft" || !f.Unsaved {
		t.Errorf("the draft: %+v, %v", f, err)
	}
	for _, name := range []string{"poe", "poe/../poe/ACME-MIB", path, "../agent.json", ""} {
		if f, err := r.MibFile(ctx, name); err == nil {
			t.Errorf("%q is read: %+v", name, f)
		}
	}

	if err := os.WriteFile(path, []byte(strings.ReplaceAll(text, "acme ", "acmeNow ")), 0o644); err != nil {
		t.Fatal(err)
	}
	r.checked = r.checked.Add(-mibCheckEvery)
	if mibs, err = r.MIBs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := mibs.OIDOf("acmeNow"); err != nil {
		t.Errorf("its new version is not loaded: %v", err)
	}
}

// A module found is in the state the Library gives it, its file the only one
// judged.
func TestAModuleFoundIsJudgedAsTheLibraryJudgesIt(t *testing.T) {
	a := newBackupApp(t)
	for _, name := range []string{"SNMPv2-SMI", "SNMPv2-TC", "SNMPv2-CONF", "SNMPv2-MIB", "IANAifType-MIB", "IF-MIB"} {
		copyMib(t, a, name)
	}
	for name, body := range map[string]string{
		"PART-MIB": `PART-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, enterprises FROM SNMPv2-SMI;
partOne OBJECT-TYPE SYNTAX Integerr32 MAX-ACCESS read-only STATUS current DESCRIPTION "x" ::= { enterprises 99998 }
END
`,
		"NOTHING-MIB": "NOTHING-MIB DEFINITIONS ::= BEGIN\nthis is not SMI\nEND\n",
	} {
		if err := os.WriteFile(filepath.Join(a.mibDir(), name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = a.allowAgent(true)
	r := NewAgentReaders(a.dataDir).Now()
	for _, query := range []string{"IF-MIB", "PART-MIB", "NOTHING-MIB", "CISCO-PROCESS-MIB", "1.3.6.1.2.1.2.2.1.8"} {
		rows, total, err := r.FindModules(context.Background(), query, 3)
		if err != nil || len(rows) == 0 || total < len(rows) {
			t.Fatalf("%s: %d rows of %d, %v", query, len(rows), total, err)
		}
		if n := len(r.a.mibStatuses.entries); query == "IF-MIB" && n != 1 {
			t.Errorf("%d files were judged for one module", n)
		}
		page, err := r.a.MibLibrarySearch(MibLibraryQuery{Text: query, Index: true}, r.a.keptMibSources())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rows, page.Rows[:len(rows)]) {
			t.Errorf("%s:\n%+v\nin the Library:\n%+v", query, rows, page.Rows[:len(rows)])
		}
		t.Logf("%s: %s, %d in all", rows[0].Module, rows[0].State, total)
		// Judged again from nothing at the next question.
		r.a.mibStatuses.entries = nil
	}
}

// A question ends when its time does, and what it was waiting for goes on.
func TestAQuestionDoesNotWaitForTheMIBs(t *testing.T) {
	a := newBackupApp(t)
	copyMib(t, a, "SNMPv2-SMI")
	_ = a.allowAgent(true)
	r := NewAgentReaders(a.dataDir).Now()
	r.mibMu.Lock() // a load under way
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := r.FindModules(ctx, "IF-MIB", 5); !errors.Is(err, ErrStillReading) {
		t.Errorf("while the MIBs are loading: %v", err)
	}
	r.mibMu.Unlock()
	if _, err := r.MIBs(context.Background()); err != nil {
		t.Error(err)
	}
	if _, err := within(context.Background(), func() (int, error) { panic("x") }); err == nil {
		t.Error("a panic was not an error")
	}
}

func copyMib(t *testing.T, a *App, name string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(repoRoot, "mibs", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.mibDir(), name), body, 0o644); err != nil {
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
