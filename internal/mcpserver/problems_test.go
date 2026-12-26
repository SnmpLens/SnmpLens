package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/events"
)

// What is wrong comes in one call, the most severe first, with the devices, what was
// read and since when.
func TestWhatIsWrongIsSaidInOneCall(t *testing.T) {
	b := newBench(t)
	core, linux := b.catalyst.Target(), b.linux.Target()
	b.linux.Stop()
	var out problemsOut
	b.must("problems", nil, &out)
	if out.Devices != 2 || !slices.ContainsFunc(out.Unknown, func(s string) bool { return strings.Contains(s, "not running") }) {
		t.Errorf("of the bench: %+v", out)
	}
	h, _, _ := b.supervise()
	eng := h.Engine()
	for _, e := range []events.Event{
		{Ts: "2026-12-21T09:00:00Z", Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen, Source: linux, TitleKey: "k"},
		{Ts: "2026-12-21T09:30:00Z", Category: events.CategoryReachability, Kind: events.KindReachabilityUp, Severity: "info", State: events.StateResolved, Source: linux, TitleKey: "k"},
		{Ts: "2026-12-21T10:00:00Z", Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen, Source: linux, TitleKey: "k"},
		{Ts: "2026-12-21T11:00:00Z", Category: events.CategoryThreshold, Kind: events.KindThresholdOpened, Severity: "critical", State: events.StateOpen, Source: core, TitleKey: "k",
			OID: "1.3.6.1.2.1.2.2.1.8.1", CorrID: "c1", DedupKey: "d1", Summary: "2 is above 1"},
		{Ts: "2026-12-21T11:00:00Z", Category: events.CategoryThreshold, Kind: events.KindThresholdOpened, Severity: "critical", State: events.StateOpen, Source: b.other.Target(), TitleKey: "k", CorrID: "c2", DedupKey: "d2"},
	} {
		eng.Journal(e)
	}
	b.must("problems", nil, &out)
	if out.Total != len(out.Problems) || len(out.Unknown) > 0 || !slices.IsSortedFunc(out.Problems, func(a, b problem) int {
		return int(events.ParseSeverity(b.Severity) - events.ParseSeverity(a.Severity))
	}) {
		t.Fatalf("the list: %+v", out)
	}
	if p := out.Problems[0]; p.Severity != "critical" || p.Address != core || p.Device != "Core switch" || p.Site != "Paris" || !strings.HasSuffix(p.What, "IF-MIB::ifOperStatus.1") ||
		p.Reading != "2 is above 1" || p.Since != "2026-12-21T11:00:00Z" || p.Times != 1 {
		t.Errorf("the reading out of its bounds: %+v", p)
	}
	i := slices.IndexFunc(out.Problems, func(p problem) bool { return p.What == "does not answer" })
	if i < 0 || out.Problems[i].Address != linux || out.Problems[i].Since != "2026-12-21T10:00:00Z" || out.Problems[i].Reading == "" {
		t.Errorf("the device that stopped: %+v", out.Problems)
	}
	counted := 0
	for _, s := range out.Summary {
		counted += s.Count
	}
	if counted != out.Total {
		t.Errorf("%d counted of %d: %+v", counted, out.Total, out.Summary)
	}

	// A page at a time, and a part at a time.
	whole := out
	var seen []problem
	for after := ""; ; {
		b.must("problems", map[string]any{"limit": 1, "after": after}, &out)
		seen = append(seen, out.Problems...)
		if !out.More {
			break
		}
		after = out.Next
	}
	if len(seen) != whole.Total || seen[len(seen)-1] != whole.Problems[whole.Total-1] {
		t.Errorf("in pages: %d of %d", len(seen), whole.Total)
	}
	for _, p := range []struct {
		args map[string]any
		ok   func(problem) bool
	}{
		{map[string]any{"minSeverity": "major"}, func(p problem) bool { return p.Severity == "major" || p.Severity == "critical" }},
		{map[string]any{"site": "paris"}, func(p problem) bool { return p.Site == "Paris" }},
		{map[string]any{"kind": "switch"}, func(p problem) bool { return p.Address == core }},
		{map[string]any{"about": []string{"alerts"}}, func(p problem) bool { return p.What == "does not answer" || p.Times > 0 }},
	} {
		b.must("problems", p.args, &out)
		if out.Total == 0 || out.Total == whole.Total && len(p.args) == 1 && p.args["about"] == nil && whole.Total > 2 || slices.ContainsFunc(out.Problems, func(q problem) bool { return !p.ok(q) }) {
			t.Errorf("%v: %+v", p.args, out.Problems)
		}
	}
	for want, args := range map[string]map[string]any{
		"alerts":         {"about": []string{"weather"}},
		"they are Paris": {"site": "Rome"},
		"switch":         {"kind": "toaster"},
		"group":          {"group": "nobody"},
		"severity":       {"minSeverity": "awful"},
		"after":          {"after": "900"},
	} {
		if msg := b.call("problems", args, nil); !strings.Contains(msg, want) {
			t.Errorf("%v: %q", args, msg)
		}
	}
}

func TestWhatIsWrongWithWhatADeviceRunsOn(t *testing.T) {
	n := func(v int) *int { return &v }
	store := func(name string, used float64) devicesheet.Store {
		return devicesheet.Store{Name: name, Size: 100, Used: used}
	}
	for _, c := range []struct {
		what string
		h    app.AgentHealth
		want []string
	}{
		{"nothing read", app.AgentHealth{}, nil},
		{"all well", app.AgentHealth{Hardware: &devicesheet.Resources{Disks: []devicesheet.Store{store("/", 60), {Name: "cd"}}, Processors: []devicesheet.Processor{{Load: 99}, {Load: 3}}},
			Power: &devicesheet.Supply{Charge: n(100), Minutes: n(40)}}, nil},
		{"full", app.AgentHealth{Hardware: &devicesheet.Resources{Disks: []devicesheet.Store{store("/", 91), store("/var", 97)}, Memory: []devicesheet.Store{store("", 96)}, Processors: []devicesheet.Processor{{Load: 95}}}},
			[]string{"minor: / 91.0 % used", "major: /var 97.0 % used", "minor: 96.0 % used", "minor: 95 % over the last minute"}},
		{"on battery", app.AgentHealth{Power: &devicesheet.Supply{OnBattery: true, Seconds: 90, Low: true, Charge: n(20), Minutes: n(3)}},
			[]string{"critical: for 1m30s, 20 % charged, 3 minutes left", "critical: 20 % charged, 3 minutes left"}},
		{"old batteries", app.AgentHealth{Power: &devicesheet.Supply{Replace: true, Charge: n(100), Minutes: n(4), Alarms: 1}},
			[]string{"minor: 100 % charged, 4 minutes left", "major: ", "minor: 1 in upsAlarmTable"}},
		{"nothing said of the battery", app.AgentHealth{Power: &devicesheet.Supply{OnBattery: true}}, []string{"critical: "}},
	} {
		var got []string
		for _, p := range healthProblems(c.h) {
			got = append(got, p.Severity+": "+p.Reading)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.what, got, c.want)
		}
	}
}

// A large network is looked at a part at a time.
func TestAPartOfTheNetworkIsAsked(t *testing.T) { onBoth(t, testAPartOfTheNetworkIsAsked) }

func testAPartOfTheNetworkIsAsked(t *testing.T, b *bench) {
	core, linux := b.catalyst.Target(), b.linux.Target()
	var all, some topologyOut
	b.must("topology", nil, &all)
	b.must("topology", map[string]any{"site": "PARIS"}, &some)
	if len(some.Devices) == 0 || len(some.Devices) >= len(all.Devices) || some.Read != all.Read || slices.ContainsFunc(some.Devices, func(n node) bool { return n.Site != "Paris" }) {
		t.Errorf("one site: %d devices of %d", len(some.Devices), len(all.Devices))
	}
	b.must("topology", map[string]any{"kind": "switch"}, &some)
	if len(some.Devices) == 0 || slices.ContainsFunc(some.Devices, func(n node) bool { return n.Kind != "switch" }) || len(some.Links) == 0 {
		t.Errorf("the switches: %+v", some.Devices)
	}

	var list targetsOut
	for _, c := range []struct {
		args  map[string]any
		want  []string
		total int
		more  bool
	}{
		{nil, []string{core, linux}, 2, false},
		{map[string]any{"limit": 1}, []string{core}, 2, true},
		{map[string]any{"after": core}, []string{linux}, 2, false},
		{map[string]any{"search": "CORE"}, []string{core}, 1, false},
		{map[string]any{"site": "madrid"}, []string{linux}, 1, false}, // as it says itself
		{map[string]any{"group": "Paris"}, nil, 0, false},
	} {
		b.must("targets", c.args, &list)
		var got []string
		for _, d := range list.Targets {
			got = append(got, d.Address)
		}
		if !slices.Equal(got, c.want) || list.Total != c.total || list.More != c.more {
			t.Errorf("%v: %v, %d in all, more %v", c.args, got, list.Total, list.More)
		}
	}
	for want, args := range map[string]map[string]any{"Madrid, Paris": {"site": "Rome"}, "without after": {"after": b.other.Target()}} {
		if msg := b.call("targets", args, nil); !strings.Contains(msg, want) {
			t.Errorf("%v: %q", args, msg)
		}
	}
}
