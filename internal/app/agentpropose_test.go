package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/preset"
)

func TestAProposedPresetIsWrittenOnceValidAndOverNothing(t *testing.T) {
	a, dir := newPresetApp(t)
	l := &Lifecycle{a: a}
	p := preset.Preset{FormatVersion: 1, Name: "Réseau : Core / switch", IntervalSec: 60,
		Widgets: []preset.Widget{{Kind: preset.KindValue, Title: "Up", OIDs: []string{"1.3.6.1.2.1.1.3.0"}}}}
	if d := l.CheckPreset(p); len(d.Errors) != 0 || d.Errors == nil || d.Cost.OIDs != 1 || d.Cost.RequestsPerDay != 1440 {
		t.Errorf("checked: %+v", d)
	}
	first, err := l.AddPreset(p)
	if err != nil || first != "r-seau-core-switch.json" {
		t.Fatalf("added as %q (%v)", first, err)
	}
	second, err := l.AddPreset(p)
	if err != nil || second != "r-seau-core-switch-2.json" {
		t.Errorf("a second one is %q (%v)", second, err)
	}
	if d, err := a.ReadPreset(first); err != nil || len(d.Errors) != 0 || d.Preset.Name != p.Name {
		t.Errorf("read back: %+v (%v)", d, err)
	}
	p.Widgets[0].OIDs = []string{"sysUpTime.0"}
	if _, err := l.AddPreset(p); err == nil {
		t.Error("one that is not valid is written")
	}
	if files, _ := os.ReadDir(dir); len(files) != 2 {
		t.Errorf("%d files in the library", len(files))
	}
}

func TestAPresetsFileNameIsAName(t *testing.T) {
	for name, want := range map[string]string{
		"../../x": "preset-x", "CON": "preset-con", "": "preset", "交换机": "preset", "UPS (APC) 2": "ups-apc-2",
		strings.Repeat("ab ", 40): strings.TrimRight(strings.Repeat("ab-", 20), "-"),
	} {
		if got := presetStem(name); got != want {
			t.Errorf("%q is %q, want %q", name, got, want)
		}
	}
}

func TestACorrectionIsWholeOrNothing(t *testing.T) {
	got, err := agent.ApplyEdits("a b c", []agent.MibEdit{{Old: "a", New: "x"}, {Old: "x b", New: "y"}})
	if err != nil || got != "y c" {
		t.Errorf("in order: %q %v", got, err)
	}
	for _, bad := range [][]agent.MibEdit{{{Old: "a", New: "x"}, {Old: "z"}}, {{Old: ""}}, {{Old: " "}}} {
		if got, err := agent.ApplyEdits("a b c", bad); err == nil || got != "" {
			t.Errorf("%+v gives %q", bad, got)
		}
	}
}

func TestTheAssistantAloneIsOfferedTheProposals(t *testing.T) {
	if c := assistantCommand(); c[len(c)-1] != "--assistant" || filepath.Base(c[0]) == "" {
		t.Errorf("the assistant's server: %v", c)
	}
	for _, arg := range agentCommand() {
		if strings.Contains(arg, "assistant") {
			t.Errorf("an agent from outside is offered the proposals: %v", agentCommand())
		}
	}
}
