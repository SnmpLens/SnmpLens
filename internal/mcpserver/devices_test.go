package mcpserver

import (
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/clocks"
	"SnmpLens/pkg/layers"
)

// settle asks until what is read is read: the reading goes on without the question.
func (b *bench) settle(name string, args map[string]any, out any) {
	b.t.Helper()
	for range 10 {
		msg := b.call(name, args, out)
		if msg == "" {
			return
		}
		if !strings.Contains(msg, "still reading") {
			b.t.Fatalf("%s: %s", name, msg)
		}
	}
	b.t.Fatalf("%s: never read", name)
}

func codesOf(list []found) []string {
	var out []string
	for _, f := range list {
		out = append(out, f.Code)
	}
	return out
}

func TestADeviceIsDiagnosed(t *testing.T) {
	t.Run("alone", func(t *testing.T) { testADeviceIsDiagnosed(t, newBench(t)) })
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		testADeviceIsDiagnosed(t, b)
		if list := s.questions(); !slices.ContainsFunc(list, func(d team.Done) bool { return strings.Contains(d.About, "snmp_diagnose "+b.linux.Target()) }) {
			t.Errorf("the server did not write it down: %+v", list)
		}
	})
	t.Run("by a reader's agent", func(t *testing.T) {
		b, _ := newTeamBench(t)
		if msg := b.call("snmp_diagnose", map[string]any{"target": b.catalyst.Target()}, nil); !strings.Contains(msg, "operator's rights") {
			t.Errorf("%q", msg)
		}
	})
}

func testADeviceIsDiagnosed(t *testing.T, b *bench) {
	var out diagnoseOut
	b.settle("snmp_diagnose", map[string]any{"target": "core switch"}, &out)
	if !out.Answers || out.Target != b.catalyst.Target() || out.Asked.Whose != "defaults" || out.Asked.Version != "v2c" || out.Device == nil || !strings.Contains(out.Device.Descr, "Cisco") || out.Stopped != "" {
		t.Errorf("a switch that answers: %+v", out)
	}
	if !slices.Contains(codesOf(out.Findings), "answers") || strings.Contains(out.Findings[0].Says, "=") || !strings.Contains(out.Findings[0].Says, " ") || out.Findings[0].Severity == "" {
		t.Errorf("what is found: %+v", out.Findings)
	}
	b.settle("snmp_diagnose", map[string]any{"target": b.linux.Target()}, &out)
	if !out.Answers || out.Asked.Profile != "Operations" || out.Asked.Level == "" || out.Asked.Priv == "" || out.Engine == nil || out.Engine.ID == "" {
		t.Errorf("a server in v3, by a profile: %+v", out)
	}
	if msg := b.call("snmp_diagnose", map[string]any{"target": b.other.Target()}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("one that is not granted: %q", msg)
	}
}

func TestTheClocksOfTheDevices(t *testing.T) { onBoth(t, testTheClocksOfTheDevices) }

func testTheClocksOfTheDevices(t *testing.T, b *bench) {
	var out clocksOut
	b.settle("clocks", nil, &out)
	if out.Devices != 2 || len(out.Clocks) != 2 || out.Read == "" || out.More {
		t.Fatalf("the granted devices: %+v", out)
	}
	i := slices.IndexFunc(out.Clocks, func(k timekept) bool { return k.Target == b.linux.Target() })
	if k := out.Clocks[i]; k.Time == "" || k.AheadMs == nil || k.Off || *k.AheadMs > 3000 || *k.AheadMs < -3000 {
		t.Errorf("a server on this very computer: %+v", k)
	}
	b.settle("clocks", map[string]any{"targets": []string{"Core switch"}, "onlyWrong": true, "fresh": true}, &out)
	if out.Devices != 1 {
		t.Errorf("one device: %+v", out)
	}
	b.settle("clocks", map[string]any{"kind": "switch"}, &out)
	if out.Devices != 1 || out.Clocks[0].Target != b.catalyst.Target() {
		t.Errorf("the switches: %+v", out)
	}
	if msg := b.call("clocks", map[string]any{"targets": []string{b.other.Target()}}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("one that is not granted: %q", msg)
	}
}

// What a device does not say is not said to be right, and a doubt is no fault.
func TestAClockIsRankedByWhatIsKnown(t *testing.T) {
	at := time.Now()
	server := layers.Ask{Name: "ntp.corp.example", Used: true}
	for name, c := range map[string]struct {
		clock app.AgentClock
		rank  int
		off   bool
		syncs string
	}{
		"far off":      {app.AgentClock{Clock: &clocks.Clock{State: layers.ClockSet, Told: true, Date: &clocks.Date{At: at, Zone: true, Apart: time.Minute}}}, 0, true, "yes"},
		"in doubt":     {app.AgentClock{Clock: &clocks.Clock{Date: &clocks.Date{At: at, Zone: true, Apart: 6 * time.Second, Within: 2 * time.Second}}}, 3, false, notSaid},
		"no zone":      {app.AgentClock{Clock: &clocks.Clock{State: layers.ClockSet, Date: &clocks.Date{At: at, Apart: time.Hour}}}, 4, false, "yes"},
		"adrift":       {app.AgentClock{Clock: &clocks.Clock{State: layers.ClockAdrift, Told: true, Date: &clocks.Date{At: at, Zone: true}}}, 1, false, "no"},
		"no time":      {app.AgentClock{Clock: &clocks.Clock{}}, 2, false, notSaid},
		"no answer":    {app.AgentClock{Err: "timeout"}, 2, false, notSaid},
		"as it should": {app.AgentClock{Clock: &clocks.Clock{State: layers.ClockSet, Servers: []layers.Ask{server}, Date: &clocks.Date{At: at, Zone: true}}}, 4, false, "yes"},
	} {
		k := keptBy(c.clock, 5*time.Second)
		if k.rank != c.rank || k.Off != c.off || k.Synced != c.syncs || (name == "no zone") != k.NoZone || k.NoZone && k.AheadMs != nil {
			t.Errorf("%s: %+v, rank %d", name, k, k.rank)
		}
	}
}

func TestTheSheetOfADevice(t *testing.T) { onBoth(t, testTheSheetOfADevice) }

func testTheSheetOfADevice(t *testing.T, b *bench) {
	var out sheetOut
	b.settle("device_sheet", map[string]any{"target": b.linux.Target()}, &out)
	if out.System == nil || !strings.Contains(out.System.Descr, "Linux") || out.System.Running == nil || len(out.Processors) == 0 || len(out.Memory) == 0 || len(out.Disks) == 0 || out.Disks[0].Percent == nil {
		t.Errorf("a server: %+v", out)
	}
	if !slices.Equal(out.Others, []string{"interfaces", "processes", "software"}) || len(out.NotGiven) != 0 || out.Power != nil {
		t.Errorf("what else there is: %+v", out)
	}
	b.settle("device_sheet", map[string]any{"target": b.linux.Target(), "section": "processes", "limit": 3}, &out)
	if len(out.Processes) != 3 || out.Total <= 3 || !out.More || out.Next != "3" || out.System != nil {
		t.Fatalf("its processes: %+v", out)
	}
	first := out.Processes[0].PID
	b.settle("device_sheet", map[string]any{"target": b.linux.Target(), "section": "processes", "limit": 3, "after": out.Next}, &out)
	if len(out.Processes) == 0 || out.Processes[0].PID == first {
		t.Errorf("the next page: %+v", out)
	}
	b.settle("device_sheet", map[string]any{"target": "Core switch", "section": "interfaces", "search": "0/1", "limit": 5}, &out)
	if len(out.Interfaces) == 0 || out.Interfaces[0].Speed == 0 || out.Interfaces[0].MAC == "" || !slices.ContainsFunc(out.Interfaces, func(i iface) bool { return i.In != nil && i.In.Bps != nil }) {
		t.Errorf("a switch's interfaces: %+v", out)
	}
	// A switch lists no process, which is not to have none.
	b.settle("device_sheet", map[string]any{"target": "Core switch", "section": "processes"}, &out)
	if !slices.Equal(out.NotGiven, []string{"processes"}) || out.Total != 0 {
		t.Errorf("what a switch does not give: %+v", out)
	}
	for _, args := range []map[string]any{{"target": b.other.Target()}, {"target": "Core switch", "section": "secrets"}, {"target": "Core switch", "section": "interfaces", "after": "x"}} {
		if msg := b.call("device_sheet", args, nil); msg == "" {
			t.Errorf("answered: %v", args)
		}
	}
}

// A device that is not there is said to be so, with what the way there says.
func TestADeviceThatIsNotThere(t *testing.T) {
	b := newBench(t)
	b.catalyst.Stop()
	host, _, _ := net.SplitHostPort(b.catalyst.Target())
	var out diagnoseOut
	b.settle("snmp_diagnose", map[string]any{"target": "Core switch"}, &out)
	if out.Answers || out.Address != host || len(out.Findings) == 0 || out.Findings[0].Severity != "bad" {
		t.Errorf("%+v", out)
	}
	if msg := b.call("device_sheet", map[string]any{"target": "Core switch"}, nil); msg == "" {
		t.Error("the sheet of a device that is not there")
	}
	var c clocksOut
	b.settle("clocks", nil, &c)
	if c.Silent != 1 || c.Clocks[0].Target != b.catalyst.Target() || c.Clocks[0].Error == "" {
		t.Errorf("its clock: %+v", c)
	}
}
