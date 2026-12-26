package mcpserver

import (
	"slices"
	"strings"
	"testing"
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
