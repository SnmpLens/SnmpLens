package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

func TestSeveralDevicesAreAskedAtOnce(t *testing.T) { onBoth(t, testSeveralDevicesAreAskedAtOnce) }

func testSeveralDevicesAreAskedAtOnce(t *testing.T, b *bench) {
	core, linux := b.catalyst.Target(), b.linux.Target()
	var all, down surveyOut
	b.must("snmp_survey", map[string]any{"objects": []string{"sysName", "ifDescr", "ifAdminStatus", "ifOperStatus"}, "rows": 200}, &all)
	if all.Total != 2 || len(all.Devices) != 2 || all.Devices[0].Target != core || all.Devices[1].Target != linux || all.Devices[0].Label != "Core switch" {
		t.Fatalf("the devices: %+v", all)
	}
	for _, d := range all.Devices {
		if len(d.Values) != 1 || d.Values[0].Name != "SNMPv2-MIB::sysName.0" || len(d.Rows) == 0 || d.RowsRead != len(d.Rows) || d.Error != "" || d.Rows[0].Index["ifIndex"] == "" {
			t.Errorf("%s: %+v", d.Target, d)
		}
	}
	// What the filter keeps is what reading everything finds.
	want := map[string]int{}
	for _, d := range all.Devices {
		for _, r := range d.Rows {
			if r.Cells["ifOperStatus"] == "down(2)" {
				want[d.Target]++
			}
		}
	}
	if want[core] == 0 {
		t.Fatal("no port of the Catalyst is down: the test shows nothing")
	}
	for _, is := range []string{"down", "2", "DOWN(2)"} {
		b.must("snmp_survey", map[string]any{"objects": []string{"ifDescr", "ifOperStatus"}, "rows": 1,
			"where": []map[string]any{{"object": "IF-MIB::ifOperStatus", "is": []string{is}}}}, &down)
		for _, d := range down.Devices {
			if got := len(d.Rows) + d.MoreRows; got != want[d.Target] || len(d.Rows) > 1 {
				t.Errorf("%s down on %s: %d and %d more, want %d", is, d.Target, len(d.Rows), d.MoreRows, want[d.Target])
			}
		}
	}
	// ifXTable's rows are ifTable's; another table's are not.
	b.must("snmp_survey", map[string]any{"targets": []string{"core switch"}, "objects": []string{"ifDescr", "ifName"}}, &down)
	if len(down.Devices) != 1 || down.Devices[0].Rows[0].Cells["ifName"] == nil || down.Devices[0].Rows[0].Cells["ifDescr"] == nil {
		t.Errorf("two tables of one index: %+v", down)
	}
	for what, args := range map[string]map[string]any{
		"two calls":  {"objects": []string{"ifDescr", "ipAdEntIfIndex"}},
		"not one of": {"objects": []string{"ifDescr"}, "where": []map[string]any{{"object": "ifType", "is": []string{"1"}}}},
		"is or not":  {"objects": []string{"ifDescr"}, "where": []map[string]any{{"object": "ifDescr"}}},
		"granted":    {"objects": []string{"sysName"}, "targets": []string{core, b.other.Target()}},
		"at least":   {"objects": []string{}},
		"group":      {"objects": []string{"sysName"}, "group": "Paris"},
	} {
		if msg := b.call("snmp_survey", args, nil); !strings.Contains(msg, what) {
			t.Errorf("%v: %q, want %q", args, msg, what)
		}
	}
}

// A device that does not answer is said as what it is, and does not cost the
// others their answer.
func TestADeviceThatDoesNotAnswerIsExplained(t *testing.T) {
	b := newBench(t)
	stopped := simulator.Device{ID: "d1", Name: "Rack 4", Address: "127.0.0.1", Port: simtest.FreePort(t, "127.0.0.1")}
	nothing := simtest.FreePort(t, "127.0.0.1")
	target := stopped.Listen()
	closed := simulator.Device{Address: "127.0.0.1", Port: nothing}.Listen()
	path := filepath.Join(b.dir, "state", "settings.state")
	var doc map[string]any
	body, _ := os.ReadFile(path)
	_ = json.Unmarshal(body, &doc)
	doc["targets"] = doc["targets"].(string) + target + "\n" + closed + "\n"
	doc["timeout"], doc["retries"] = 1, 0
	body, _ = json.Marshal(doc)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	kept, _ := json.Marshal(map[string]any{"formatVersion": 1, "devices": []simulator.Device{stopped}})
	if err := os.WriteFile(filepath.Join(b.dir, "simulator.json"), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	b.allow(true, b.catalyst.Target(), target, closed)
	for name, args := range map[string]map[string]any{
		"snmp_get":   {"oids": []string{"sysName"}},
		"snmp_walk":  {"oid": "system"},
		"snmp_table": {"table": "ifTable"},
	} {
		args["target"] = target
		if msg := b.call(name, args, nil); !strings.Contains(msg, `"Rack 4"`) || !strings.Contains(msg, "not running") {
			t.Errorf("%s of a simulated device nobody started: %q", name, msg)
		}
		args["target"] = closed
		// Windows does not tell a socket of a port unreachable.
		if msg := b.call(name, args, nil); msg == "" || strings.Contains(msg, "recvfrom") || strings.Contains(msg, "Rack 4") {
			t.Errorf("%s of a closed port: %q", name, msg)
		}
	}
	// The first object named is among those a second request would have asked for,
	// and what is said is still what the device did.
	var many []string
	for i := 40; i > 0; i-- {
		many = append(many, fmt.Sprintf("ifInOctets.%d", i))
	}
	if msg := b.call("snmp_get", map[string]any{"target": closed, "oids": many}, nil); !strings.Contains(msg, "get failed") || strings.Contains(msg, "not asked") {
		t.Errorf("%d objects of a closed port: %q", len(many), msg)
	}
	var out surveyOut
	b.must("snmp_survey", map[string]any{"objects": []string{"sysName"}}, &out)
	if len(out.Devices) != 3 || len(out.Devices[0].Values) != 1 || !strings.Contains(out.Devices[1].Error, "Rack 4") {
		t.Errorf("with one that answers: %+v", out)
	}
}

// Every tool a ready question names is one the server has.
func TestTheReadyQuestionsNameRealTools(t *testing.T) {
	b := newBench(t)
	ctx := context.Background()
	tools, err := b.client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, tool := range tools.Tools {
		have[tool.Name] = true
	}
	list, err := b.client.ListPrompts(ctx, nil)
	if err != nil || len(list.Prompts) != len(prompts) {
		t.Fatalf("the questions: %+v, %v", list, err)
	}
	named := regexp.MustCompile(`\b[a-z]+_[a-z_]+\b`)
	for _, p := range list.Prompts {
		got, err := b.client.GetPrompt(ctx, &mcp.GetPromptParams{Name: p.Name, Arguments: map[string]string{p.Arguments[0].Name: "core"}})
		if err != nil {
			t.Fatal(err)
		}
		text := got.Messages[0].Content.(*mcp.TextContent).Text
		if !strings.Contains(text, "core") {
			t.Errorf("%s does not carry what it is given: %s", p.Name, text)
		}
		for _, name := range named.FindAllString(text, -1) {
			if !have[name] {
				t.Errorf("%s names %s, which is no tool", p.Name, name)
			}
		}
	}
}

// Only the devices with something to say, and numbers compared.
func TestTheDevicesThatMatchAreGivenAlone(t *testing.T) {
	onBoth(t, testTheDevicesThatMatchAreGivenAlone)
}

func testTheDevicesThatMatchAreGivenAlone(t *testing.T, b *bench) {
	core, linux := b.catalyst.Target(), b.linux.Target()
	var all, out surveyOut
	b.must("snmp_survey", map[string]any{"objects": []string{"hrStorageDescr", "hrStorageSize", "hrStorageUsed"}, "rows": 200}, &all)
	want := 0
	for _, r := range all.Devices[1].Rows {
		used, _ := r.Cells["hrStorageUsed"].(float64)
		if size, _ := r.Cells["hrStorageSize"].(float64); size > 0 && used/size > 0.5 {
			want++
		}
	}
	if want == 0 || want == len(all.Devices[1].Rows) {
		t.Fatalf("%d of %d stores are half full: the test shows nothing", want, len(all.Devices[1].Rows))
	}
	half := []map[string]any{{"object": "hrStorageUsed", "percentOf": "HOST-RESOURCES-MIB::hrStorageSize", "above": 50}}
	ask := map[string]any{"objects": []string{"hrStorageDescr", "hrStorageSize", "hrStorageUsed"}, "where": half, "onlyMatching": true}
	b.must("snmp_survey", ask, &out)
	if len(out.Devices) != 1 || out.Devices[0].Target != linux || len(out.Devices[0].Rows) != want || out.LeftOut != 1 || out.Total != 2 || out.More {
		t.Errorf("more than half full: %+v", out)
	}
	ask["count"] = true
	b.must("snmp_survey", ask, &out)
	if len(out.Devices) != 1 || len(out.Devices[0].Rows) != 0 || out.Devices[0].MoreRows != want {
		t.Errorf("counted: %+v", out)
	}
	// A device's own object says which devices are kept, whether or not it is asked.
	for args, target := range map[string]string{"Paris, rack 4": core, "Madrid, rack 1": linux} {
		b.must("snmp_survey", map[string]any{"objects": []string{"sysLocation", "ifDescr"}, "where": []map[string]any{{"object": "sysLocation", "is": []string{args}}}}, &out)
		if len(out.Devices) != 1 || out.Devices[0].Target != target || len(out.Devices[0].Rows) == 0 || out.LeftOut != 1 {
			t.Errorf("%s: %+v", args, out)
		}
	}
	b.must("snmp_survey", map[string]any{"objects": []string{"sysName"}, "site": "Madrid"}, &out)
	if out.Total != 1 || out.Devices[0].Target != linux {
		t.Errorf("a site: %+v", out)
	}
	for want, where := range map[string]map[string]any{
		"above or below": {"object": "hrStorageUsed"},
		"no part of":     {"object": "hrStorageUsed", "percentOf": "sysUpTime", "above": 1},
		"not one of":     {"object": "hrStorageUsed", "percentOf": "ifSpeed", "above": 1},
	} {
		if msg := b.call("snmp_survey", map[string]any{"objects": []string{"hrStorageUsed", "sysUpTime"}, "where": []map[string]any{where}}, nil); !strings.Contains(msg, want) {
			t.Errorf("%v: %q", where, msg)
		}
	}
}
