package mcpserver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/preset"
)

const brokenMib = `BROKEN-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, enterprises FROM SNMPv2-SMI;
broken OBJECT IDENTIFIER ::= { enterprises 99999 }
thing OBJECT-TYPE
    SYNTAX Integerr32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "A thing."
    ::= { broken 1 }
END
`

func TestAMibIsReadCheckedAndCorrected(t *testing.T) {
	b := newBench(t)
	if err := os.WriteFile(filepath.Join(b.dir, "mibs", "BROKEN-MIB"), []byte(brokenMib), 0o600); err != nil {
		t.Fatal(err)
	}
	var src mibSourceOut
	if err := b.call("mib_source", map[string]any{"file": "BROKEN-MIB"}, &src); err != "" || src.Text != brokenMib || src.Unsaved || src.Next != 0 {
		t.Fatalf("the source: %s %+v", err, src)
	}
	// A long one comes in pages that put end to end are the file.
	whole, _ := os.ReadFile("../../mibs/IP-MIB")
	want := strings.ReplaceAll(string(whole), "\r\n", "\n")
	var parts []string
	for from, n := 1, 0; from > 0 && n < 50; n++ {
		if err := b.call("mib_source", map[string]any{"file": "IP-MIB", "from": from}, &src); err != "" {
			t.Fatal(err)
		}
		parts, from = append(parts, src.Text), src.Next
	}
	if len(parts) < 2 || strings.Join(parts, "\n") != want {
		t.Errorf("IP-MIB in %d pages is not the file", len(parts))
	}

	var c mibCheckOut
	if err := b.call("mib_check", map[string]any{"file": "BROKEN-MIB"}, &c); err != "" || c.Errors == 0 || c.Problems[0].Severity != "error" || !strings.Contains(c.Problems[0].Message, "Integerr32") || c.Problems[0].Line != 5 {
		t.Fatalf("as it is: %s %+v", err, c)
	}
	fix := []any{map[string]any{"old": "SYNTAX Integerr32", "new": "SYNTAX Integer32"}}
	if err := b.call("mib_check", map[string]any{"file": "BROKEN-MIB", "edits": fix}, &c); err != "" || c.Errors != 0 || !slices.Equal(c.Missing, []string{"Integer32 FROM SNMPv2-SMI"}) {
		t.Errorf("corrected: %s %+v", err, c)
	}
	if err := b.call("mib_propose", map[string]any{"file": "BROKEN-MIB", "edits": fix, "summary": "the type"}, &c); err != "" || !strings.Contains(c.Note, "shown to the person") {
		t.Errorf("proposed: %s %+v", err, c)
	}
	for what, args := range map[string]map[string]any{
		"not in the file": {"file": "BROKEN-MIB", "edits": []any{map[string]any{"old": "nothing of it", "new": "x"}}},
		"2 times":         {"file": "BROKEN-MIB", "edits": []any{map[string]any{"old": "broken", "new": "x"}}},
		"nothing to":      {"file": "BROKEN-MIB"},
		"no MIB file":     {"file": "../monitoring.db", "edits": fix},
	} {
		if err := b.call("mib_propose", args, nil); !strings.Contains(err, what) {
			t.Errorf("%v: %q, want %q", args, err, what)
		}
	}
	if now, _ := os.ReadFile(filepath.Join(b.dir, "mibs", "BROKEN-MIB")); string(now) != brokenMib {
		t.Error("the file was changed")
	}

	// The editor's unsaved text is what is read and corrected.
	if err := os.MkdirAll(filepath.Join(b.dir, "mib-drafts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.dir, "mib-drafts", "BROKEN-MIB.draft"), []byte(strings.ReplaceAll(brokenMib, "Integerr32", "Integer32")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.call("mib_check", map[string]any{"file": "BROKEN-MIB"}, &c); err != "" || c.Errors != 0 {
		t.Errorf("the draft: %s %+v", err, c)
	}
	// Nothing else of the directory is a MIB.
	if err := b.call("mib_source", map[string]any{"file": "../state/settings.state"}, nil); err == "" {
		t.Error("a file that is no MIB is read")
	}
}

func TestAPresetIsCheckedOnADevice(t *testing.T) { onBoth(t, testAPresetIsCheckedOnADevice) }

func testAPresetIsCheckedOnADevice(t *testing.T, b *bench) {
	if errs := preset.Validate(examplePreset()); len(errs) > 0 {
		t.Fatalf("the example is not valid: %v", errs)
	}
	for _, k := range preset.WidgetKinds() {
		if !strings.Contains(presetFormat, "- "+k.Kind+": ") {
			t.Errorf("the format does not say what a %s is", k.Kind)
		}
	}
	for _, s := range preset.ShapeTypes() {
		if !strings.Contains(presetFormat, s) {
			t.Errorf("the format does not name the shape %s", s)
		}
	}
	view := reflect.TypeFor[preset.View]()
	for i := range view.NumField() {
		if name, _, _ := strings.Cut(view.Field(i).Tag.Get("json"), ","); !strings.Contains(presetFormat, name) {
			t.Errorf("the format does not say what the option %s is", name)
		}
	}
	for option, words := range preset.ViewWords() {
		for _, w := range words {
			if !strings.Contains(presetFormat, w) {
				t.Errorf("the format does not name %s, of %s", w, option)
			}
		}
	}
	for _, of := range []reflect.Type{reflect.TypeFor[preset.Match](), reflect.TypeFor[preset.Discover](), reflect.TypeFor[preset.Where](), reflect.TypeFor[preset.Threshold]()} {
		for i := range of.NumField() {
			if name, _, _ := strings.Cut(of.Field(i).Tag.Get("json"), ","); name != "vendor" && !strings.Contains(presetFormat, name) {
				t.Errorf("the format does not say what %s of a %s is", name, of.Name())
			}
		}
	}
	_, err := calc.Parse("nothing(1.3.6.1)")
	_, functions, _ := strings.Cut(err.Error(), ": ")
	for _, f := range strings.Fields(strings.NewReplacer(",", "", " and ", " ").Replace(functions)) {
		if !strings.Contains(presetFormat, f+"(") {
			t.Errorf("the format does not name the function %s", f)
		}
	}
	for _, k := range preset.WidgetKinds() {
		if k.MaxOIDs > 8 && k.Kind != preset.KindTable && !strings.Contains(presetFormat, fmt.Sprintf("- %s: up to %d", k.Kind, k.MaxOIDs)) {
			t.Errorf("the format does not say that a %s takes %d", k.Kind, k.MaxOIDs)
		}
	}
	var f presetFormatOut
	if err := b.call("preset_format", nil, &f); err != "" || len(f.Example.Widgets) == 0 {
		t.Fatalf("the format: %s %+v", err, f)
	}
	asMap := func(p preset.Preset) (m map[string]any) {
		body, _ := json.Marshal(p)
		_ = json.Unmarshal(body, &m)
		return m
	}
	var c presetCheckOut
	// The server has a processor; the Catalyst answers no hrProcessorLoad.
	if err := b.call("preset_check", map[string]any{"preset": asMap(f.Example), "target": b.linux.Target()}, &c); err != "" || len(c.Problems)+len(c.Missing) > 0 || c.Cost.Requests == 0 || !c.Cost.AtMost {
		t.Errorf("on the server: %s %+v", err, c)
	}
	if err := b.call("preset_check", map[string]any{"preset": asMap(f.Example), "target": b.catalyst.Target()}, &c); err != "" || len(c.Missing) != 1 || !strings.Contains(c.Missing[0], "Processor") {
		t.Errorf("on the switch: %s %+v", err, c)
	}
	p := examplePreset()
	p.Widgets = append(p.Widgets, preset.Widget{Kind: preset.KindValue, Title: "Nothing", OIDs: []string{"1.3.6.1.2.1.1.99.0"}})
	if err := b.call("preset_check", map[string]any{"preset": asMap(p), "target": b.linux.Target()}, &c); err != "" || !slices.Equal(c.Missing, []string{`"Nothing": 1.3.6.1.2.1.1.99.0`}) {
		t.Errorf("an object it has not: %s %+v", err, c)
	}
	// Of several ways of one thing, one is enough; and a filter that keeps no row leaves nothing.
	p = examplePreset()
	p.Widgets = []preset.Widget{
		{Kind: preset.KindGauge, Title: "Load", Unit: "%", Variant: "load", OIDs: []string{"1.3.6.1.4.1.9.2.1.57.0"}},
		{Kind: preset.KindGauge, Title: "Load", Unit: "%", Variant: "load", Calcs: []preset.Calc{{Formula: "mean(1.3.6.1.2.1.25.3.3.1.2.{#})"}},
			Discover: &preset.Discover{Walk: "1.3.6.1.2.1.25.3.3.1.2", Together: true}},
		{Kind: preset.KindValue, Title: "Battery", Variant: "battery", OIDs: []string{"1.3.6.1.2.1.33.1.2.4.0"}},
		{Kind: preset.KindGrid, Title: "Tunnels", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.{#}"}, Labels: map[string]string{"1": "up"},
			Discover: &preset.Discover{Walk: "1.3.6.1.2.1.2.2.1.2", Where: &preset.Where{Column: "1.3.6.1.2.1.2.2.1.3", Is: []string{"131"}}}},
	}
	if err := b.call("preset_check", map[string]any{"preset": asMap(p), "target": b.linux.Target()}, &c); err != "" || len(c.Problems) > 0 || !slices.Equal(c.Missing, []string{
		`"Battery": the device answers none of the ways it is given (variant battery)`,
		`"Tunnels": nothing under 1.3.6.1.2.1.2.2.1.2, where its instances are looked for`}) {
		t.Errorf("several ways: %s %+v", err, c)
	}
	p = examplePreset()
	if err := b.call("preset_check", map[string]any{"preset": asMap(p), "target": b.other.Target()}, nil); !strings.Contains(err, "not one the person granted") {
		t.Errorf("on a device not granted: %q", err)
	}
	if err := b.call("preset_propose", map[string]any{"preset": asMap(p)}, &c); err != "" || c.Note != proposedHere {
		t.Errorf("proposed: %s %+v", err, c)
	}
	p.Widgets[1].Layout.W = 12
	if err := b.call("preset_check", map[string]any{"preset": asMap(p)}, &c); err != "" || !slices.ContainsFunc(c.Problems, func(s string) bool {
		return strings.HasPrefix(s, "widgets[1].layout") && strings.Contains(s, "layout overflow")
	}) {
		t.Errorf("past the grid: %s %+v", err, c)
	}
	if err := b.call("preset_propose", map[string]any{"preset": asMap(p)}, nil); !strings.Contains(err, "not shown") {
		t.Errorf("one that is not valid is proposed: %q", err)
	}
	p.Widgets[1].Layout.W = 6
	misspelt := asMap(p)
	misspelt["intervalSeconds"] = 60
	if err := b.call("preset_propose", map[string]any{"preset": misspelt}, nil); !strings.Contains(err, "intervalSeconds") {
		t.Errorf("a field there is none of: %q", err)
	}
}

// A view of the map is held to what there is, and shown by the window alone.
func TestAViewOfTheMapIsProposed(t *testing.T) {
	b := newBench(t)
	var out viewOffer
	for _, in := range []map[string]any{
		{"view": "racks", "summary": "where they are"}, {"group": "site", "layers": []string{"vpn", "traffic"}, "infrastructure": true}, {"device": "core-sw-01"},
	} {
		if err := b.call("map_view_propose", in, &out); err != "" || out.Note != proposedHere {
			t.Errorf("%v: %s %+v", in, err, out)
		}
	}
	for what, in := range map[string]map[string]any{
		"no view":      {"view": "everything"},
		"no group":     {"group": "colour"},
		"no layer":     {"layers": []string{"weather"}},
		"not both":     {"view": "racks", "shape": "tree"},
		"nothing to s": {"summary": "x"},
	} {
		if err := b.call("map_view_propose", in, nil); !strings.Contains(err, what) {
			t.Errorf("%v: %q", in, err)
		}
	}
}

// A network tool is proposed with what it takes, and started by nobody: what the person ticked
// for the tests is not asked, since it is they who run it.
func TestANetworkToolIsProposed(t *testing.T) {
	b := newBench(t)
	var out viewOffer
	for _, in := range []map[string]any{
		{"tool": "radius", "target": "192.0.2.12", "summary": "try a login"}, {"tool": "dhcp"}, {"tool": "wake", "target": "00:00:5e:00:53:01"},
		{"tool": "tls", "target": "admin:hunter2xyz@nas.example"},
	} {
		if err := b.call("open_tool_propose", in, &out); err != "" || out.Note != proposedHere {
			t.Errorf("%v: %s %+v", in, err, out)
		}
	}
	for what, in := range map[string]map[string]any{
		"no tool":     {"tool": "nmap"},
		"give mac":    {"tool": "wake", "target": "nas.example"},
		"leave targe": {"tool": "vpn", "target": "192.0.2.12"},
	} {
		if err := b.call("open_tool_propose", in, nil); !strings.Contains(err, what) {
			t.Errorf("%v: %q", in, err)
		}
	}
	calls, err := agent.Recent(b.readers.Now().Dir(), 100)
	if err != nil || !slices.ContainsFunc(calls, func(c agent.Call) bool { return c.Asked == "tls nas.example" }) {
		t.Errorf("what is written down: %+v, %v", calls, err)
	}
}
