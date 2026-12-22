package mcpserver

import (
	"slices"
	"strings"
	"testing"
)

func TestAStationIsFoundOnItsPort(t *testing.T) {
	b := newBench(t)
	core := b.catalyst.Target()
	var all, one portMapOut
	b.must("port_map", map[string]any{"switch": "Core switch", "used": true}, &all)
	if len(all.Ports) == 0 || all.Stations == 0 || all.Read == "" {
		t.Fatalf("the map: %+v", all)
	}
	i := slices.IndexFunc(all.Ports, func(p port) bool { return !p.Uplink && len(p.Stations) > 0 })
	if i < 0 {
		t.Fatal("no station on an access port")
	}
	want := all.Ports[i]
	mac := want.Stations[0].MAC
	for _, written := range []string{mac, strings.ToUpper(strings.ReplaceAll(mac, ":", "-")), strings.ReplaceAll(mac, ":", "")} {
		b.must("port_map", map[string]any{"switch": core, "find": written}, &one)
		if one.Total != 1 || one.Ports[0].Name != want.Name || len(one.Ports[0].Stations) != 1 || one.Read != all.Read {
			t.Errorf("%s: %+v, want it on %s", written, one, want.Name)
		}
	}
	// A port looked for by its name keeps everything behind it.
	b.must("port_map", map[string]any{"switch": core, "find": want.Name}, &one)
	if j := slices.IndexFunc(one.Ports, func(p port) bool { return p.Name == want.Name }); j < 0 || len(one.Ports[j].Stations) != len(want.Stations) {
		t.Errorf("the port %s: %+v", want.Name, one)
	}
	b.must("port_map", map[string]any{"switch": core, "find": "00:00:5e:00:53:01"}, &one)
	if one.Total != 0 || one.Note == "" {
		t.Errorf("a station that is not there: %+v", one)
	}
	for what, args := range map[string]map[string]any{
		"the switch": {"switch": b.other.Target()},
		"a router":   {"switch": core, "routers": []string{b.other.Target()}},
	} {
		if msg := b.call("port_map", args, nil); !strings.Contains(msg, "granted") {
			t.Errorf("%s is not granted: %q", what, msg)
		}
	}
	// Taken back, it is refused though its map is still kept.
	b.allow(true, b.linux.Target())
	if msg := b.call("port_map", map[string]any{"switch": core}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("taken back: %q", msg)
	}
}

func TestTheMapIsOfTheGrantedDevices(t *testing.T) {
	b := newBench(t)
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
	if read != 2 || len(out.Devices) == read || len(out.Links) == 0 {
		t.Errorf("%d devices read, %d in all, %d links", read, len(out.Devices), len(out.Links))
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
}
