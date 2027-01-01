package mcpserver

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/topology"
)

func TestTheMapIsOfTheGrantedDevices(t *testing.T) { onBoth(t, testTheMapIsOfTheGrantedDevices) }

func testTheMapIsOfTheGrantedDevices(t *testing.T, b *bench) {
	var out topologyOut
	b.must("topology", nil, &out)
	read := 0
	for _, n := range out.Devices {
		if n.Read {
			read++
		}
		if n.Address == b.other.Target() {
			t.Error("a device that is not granted was read")
		}
	}
	if read != 2 || len(out.Devices) == read || len(out.Links) == 0 || out.Total == nil || out.Total.Devices != len(out.Devices) || out.Total.Links != len(out.Links) {
		t.Errorf("%d devices read, %d in all, %d links, %+v", read, len(out.Devices), len(out.Links), out.Total)
	}
	if !slices.ContainsFunc(out.Devices, func(n node) bool { return n.Name == "Core switch" }) {
		t.Error("a device is called something else than its label")
	}
	for _, l := range out.Links {
		for _, end := range []string{l.From, l.To} {
			if !slices.ContainsFunc(out.Devices, func(n node) bool { return n.Name == end }) {
				t.Errorf("a link ends on %q, which is no device of the map", end)
			}
		}
	}
	if msg := b.call("topology", map[string]any{"targets": []string{b.other.Target()}}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("one that is not granted: %q", msg)
	}
	if msg := b.call("topology", map[string]any{"layers": []string{"wifi"}}, nil); !strings.Contains(msg, "wifi") || !strings.Contains(msg, "vlans") {
		t.Errorf("a layer there is not: %q", msg)
	}
}

func TestTheMapIsGivenWithItsLayers(t *testing.T) { onBoth(t, testTheMapIsGivenWithItsLayers) }

func testTheMapIsGivenWithItsLayers(t *testing.T, b *bench) {
	var out topologyOut
	b.must("topology", map[string]any{"layers": []string{"links", "vlans", "stp"}}, &out)
	if len(out.VLANs) == 0 || len(out.Trees) == 0 {
		t.Errorf("a Catalyst has VLANs and a spanning tree: %+v, %+v", out.VLANs, out.Trees)
	}
	speeds := 0
	for _, l := range out.Links {
		if l.SpeedMbps > 0 && l.VLANs != "" {
			speeds++
		}
	}
	if speeds == 0 {
		t.Errorf("no link says what it is: %+v", out.Links)
	}

	var near topologyOut
	b.must("topology", map[string]any{"layers": []string{"links", "vlans", "stp"}, "around": "Core switch"}, &near)
	if near.Read != out.Read || len(near.Devices) == 0 || len(near.Devices) > len(out.Devices) {
		t.Errorf("around the switch: %d devices of %d", len(near.Devices), len(out.Devices))
	}
	for _, l := range near.Links {
		if l.From != "Core switch" && l.To != "Core switch" && !(slices.ContainsFunc(near.Devices, func(n node) bool { return n.Name == l.From })) {
			t.Errorf("a link of another part: %+v", l)
		}
	}
	if msg := b.call("topology", map[string]any{"around": "nobody"}, nil); !strings.Contains(msg, "nobody") {
		t.Errorf("around a device that is not there: %q", msg)
	}
	if msg := b.call("topology", map[string]any{"after": "100000"}, nil); !strings.Contains(msg, "after") {
		t.Errorf("a page there is not: %q", msg)
	}
}

func TestADeviceThatDoesNotAnswerIsAProblemOfTheMap(t *testing.T) {
	onBoth(t, testADeviceThatDoesNotAnswerIsAProblemOfTheMap)
}

func testADeviceThatDoesNotAnswerIsAProblemOfTheMap(t *testing.T, b *bench) {
	b.linux.Stop()
	var out topologyOut
	b.must("topology", nil, &out)
	i := slices.IndexFunc(out.Problems, func(p mapProblem) bool { return p.What == "does not answer" })
	if i < 0 || out.Problems[i].Reading == "" {
		t.Fatalf("the problems: %+v", out.Problems)
	}
	if j := slices.IndexFunc(out.Devices, func(n node) bool { return n.Address == b.linux.Target() }); j < 0 || out.Devices[j].Read || out.Devices[j].Error == "" || out.Devices[j].Name != out.Problems[i].Device {
		t.Errorf("the device: %+v", out.Devices)
	}
}

func TestAPathIsFollowedFromAGrantedDevice(t *testing.T) {
	onBoth(t, testAPathIsFollowedFromAGrantedDevice)
}

func testAPathIsFollowedFromAGrantedDevice(t *testing.T, b *bench) {
	var out pathOut
	b.must("network_path", map[string]any{"from": b.linux.Target(), "to": "203.0.113.9"}, &out)
	if out.To != "203.0.113.9" || len(out.Hops) == 0 || len(out.Hops[0].Ways) == 0 || out.Hops[0].Ways[0].Route == "" || out.Reached == "" {
		t.Errorf("the path: %+v", out)
	}
	if msg := b.call("network_path", map[string]any{"from": b.other.Target(), "to": "203.0.113.9"}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("from a device that is not granted: %q", msg)
	}
	if msg := b.call("network_path", map[string]any{"from": "Core switch", "to": "the moon"}, nil); !strings.Contains(msg, "the moon") {
		t.Errorf("to what is no address: %q", msg)
	}
}

// A hop of more ways than are given says how many are not, and gives those the verdict
// rests on.
func TestTheWaysOfAHopLeftOutAreCounted(t *testing.T) {
	m := mapWords{&app.AgentMap{Graph: &topology.Graph{Nodes: []topology.Node{{ID: "a", Address: "10.0.0.1"}, {ID: "b"}}}}, map[string]string{"a": "core", "b": "edge"}}
	ways := func(n int, last routes.End) []routes.Way {
		out := make([]routes.Way, n)
		for i := range out {
			out[i] = routes.Way{Next: "b", End: routes.Goes}
		}
		out[n-1].End = last
		return out
	}
	for _, c := range []struct {
		ways  []routes.Way
		more  int
		first string
		want  string
	}{
		{ways(3, routes.Arrives), 0, endWords[routes.Goes], "yes"},
		{ways(pathWays, routes.NoRoute), 0, endWords[routes.Goes], "no"},
		{ways(pathWays+1, routes.NoRoute), 1, endWords[routes.NoRoute], "no"},
		{ways(pathWays+3, routes.Untold), 3, endWords[routes.Untold], "unknown"},
	} {
		hops, reached := m.way(routes.Path{From: "a", Hops: []routes.Hop{{Device: "a", Ways: c.ways}}})
		if len(hops) != 1 || hops[0].More != c.more || len(hops[0].Ways)+hops[0].More != len(c.ways) || hops[0].Ways[0].Then != c.first || reached != c.want {
			t.Errorf("%d ways: %+v, %q", len(c.ways), hops, reached)
		}
		if c.ways[0].End != routes.Goes {
			t.Error("the path itself is changed")
		}
	}
}
