package app

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/vpn"
)

// The two ends of one tunnel, over the wire and in each version: what each make
// gives of it, and what it does not.
func TestTheVPNOfADevice(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	versions := []string{"v1", "v2c"}
	router := simtest.Start(t, simulator.Device{Model: "cisco-isr-4331", Name: "edge", Versions: versions}).Target()
	firewall := simtest.Start(t, simulator.Device{Model: "fortigate-60f", Name: "branch", Versions: versions}).Target()
	inDMZ := netip.MustParseAddr("172.16.10.8")
	for _, version := range versions {
		saveSettings(t, l.App, map[string]any{"targets": router + "\n" + firewall, "snmpVersion": version})
		read := func(device string) *vpn.Table {
			t.Helper()
			told := 0
			got, err := life.ReadVPN(context.Background(), device, func(n int) { told = n })
			if err != nil {
				t.Fatal(err)
			}
			if told != len(got.Entries) || got.Unread != 0 || got.More || len(got.Addresses) == 0 {
				t.Errorf("%s in %s: %d rows, told of %d, %d unread, more %v, addresses %v", device, version, len(got.Entries), told, got.Unread, got.More, got.Addresses)
			}
			return got
		}
		count := func(got *vpn.Table) [4]int {
			ikes, _ := got.Count(vpn.IKE)
			tunnels, down := got.Count(vpn.Tunnel)
			sas, _ := got.Count(vpn.SA)
			return [4]int{ikes, tunnels, down, sas}
		}

		edge, branch := read(router), read(firewall)
		if got := count(edge); edge.Family != "Cisco" || got != [4]int{2, 3, 0, 8} {
			t.Errorf("%s, %s: %v", edge.Family, version, got)
		}
		if got := count(branch); branch.Family != "Fortinet" || got != [4]int{0, 4, 1, 0} {
			t.Errorf("%s, %s: %v", branch.Family, version, got)
		}

		// Each end names the other, and the same networks from its side.
		here := edge.Entries[slices.IndexFunc(edge.Entries, func(e vpn.Entry) bool { return e.ID == "2001" })]
		there := branch.Entries[slices.IndexFunc(branch.Entries, func(e vpn.Entry) bool { return e.Part == "to-hq-dmz" })]
		if here.Local != there.Remote || here.Remote != there.Local || !slices.Contains(branch.Addresses, here.Remote) || !slices.Contains(edge.Addresses, there.Remote) {
			t.Errorf("%v to %v, and %v to %v", here.Local, here.Remote, there.Local, there.Remote)
		}
		if a, b := here.Selectors[0], there.Selectors[0]; a.Local != b.Remote || a.Remote != b.Local || !a.Remote.Holds(inDMZ) {
			t.Errorf("%+v and %+v", a, b)
		}
		if n, m := len(edge.Find(inDMZ)), len(branch.Find(inDMZ)); n != 6 || m != 1 {
			t.Errorf("%d rows of the router and %d of the firewall are about %s", n, m, inDMZ)
		}
		if here.In == nil || *here.In == 0 || here.Active < 53*3600 || edge.Entry(here.Parent) == nil {
			t.Errorf("%+v", here)
		}
		// SNMPv1 has no Counter64: what a FortiGate counts so is not given.
		if (there.In != nil) != (version == "v2c") {
			t.Errorf("%s: carried %v", version, there.In)
		}
	}

	// Given up, it says so and keeps what it read.
	ctx, stop := context.WithCancel(context.Background())
	got, err := life.ReadVPN(ctx, router, func(int) { stop() })
	if err == nil || len(got.Entries) == 0 {
		t.Errorf("given up: %d rows, %v", len(got.Entries), err)
	}
}

// A device with no tunnel, one whose MIB is not read, and one that does not
// answer are three things.
func TestADeviceWithNoVPN(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	idle, err := simulator.ParseCustomModel([]byte(`{"kind": "snmplens-simulator-model", "formatVersion": 1, "id": "idle-gate", "name": "Idle",
		"category": "security", "system": {"descr": "A firewall", "objectId": "1.3.6.1.4.1.12356.101.1.644"},
		"objects": [{"oid": "1.3.6.1.4.1.12356.101.12.1.1.0", "type": "Integer32", "value": 0}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := simulator.SetCustomModels([]simulator.CustomModel{idle}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = simulator.SetCustomModels(nil) })
	for _, c := range []struct{ model, family string }{{idle.ID(), "Fortinet"}, {"cisco-catalyst-24", ""}, {"linux-server", ""}} {
		for _, version := range []string{"v1", "v2c"} {
			device := simtest.Start(t, simulator.Device{Model: c.model, Name: "x", Versions: []string{version}}).Target()
			saveSettings(t, l.App, map[string]any{"targets": device, "snmpVersion": version})
			got, err := life.ReadVPN(context.Background(), device, func(int) { t.Error("told of a row") })
			if err != nil || got.Family != c.family || len(got.Entries) != 0 {
				t.Errorf("%s in %s: %+v, %v", c.model, version, got, err)
			}
		}
	}
	saveSettings(t, l.App, map[string]any{"targets": "127.0.0.1:9", "timeout": 1, "retries": 0})
	if got, err := life.ReadVPN(context.Background(), "127.0.0.1:9", func(int) {}); err == nil {
		t.Errorf("a device that is not there has said %+v", got)
	}
}

func askLayers(layer string, devices ...string) LayerRound {
	r := LayerRound{Ask: map[string][]string{}}
	for _, d := range devices {
		r.Ask[d] = []string{layer}
	}
	return r
}

// What a map asks of several devices for its VPN layer: in short, and one that
// does not answer keeps none of the others from it.
func TestTheVPNsOfAMap(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	of := func(model string) string {
		return simtest.Start(t, simulator.Device{Model: model, Name: model, Versions: []string{"v2c"}}).Target()
	}
	router, firewall, server, nobody := of("cisco-isr-4331"), of("fortigate-60f"), of("linux-server"), "127.0.0.1:9"
	saveSettings(t, l.App, map[string]any{"targets": strings.Join([]string{router, firewall, server, nobody}, "\n"), "snmpVersion": "v2c", "timeout": 1, "retries": 0})
	told := 0
	got, err := life.ReadLayers(context.Background(), askLayers(layers.VPN, router, firewall, server, nobody), func(done, of int) {
		if told++; done != told || of != 4 {
			t.Errorf("told of %d of %d", done, of)
		}
	})
	if err != nil || told != 4 || len(got) != 4 {
		t.Fatalf("%+v, %v, told %d times", got, err, told)
	}
	if r := got[nobody]; r.VPN != nil || r.Wrong == "" {
		t.Errorf("a device that is not there: %+v", r)
	}
	if r := got[server]; r.VPN == nil || r.VPN.Family != "" || r.Wrong != "" {
		t.Errorf("a device with none: %+v", r)
	}
	// The same as the page that reads them whole.
	for _, device := range []string{router, firewall} {
		whole, err := life.ReadVPN(context.Background(), device, func(int) {})
		if err != nil {
			t.Fatal(err)
		}
		a, b := whole.Summary(), got[device].VPN
		if len(a.Lines) != len(b.Lines) || len(b.Lines) < 3 || a.Family != b.Family {
			t.Fatalf("%+v, and in short %+v", a, b)
		}
		for i := range a.Lines {
			x, y := a.Lines[i], b.Lines[i]
			if x.Name != y.Name || x.Remote != y.Remote || x.Local != y.Local || x.Tunnels != y.Tunnels || x.Health() != y.Health() || !slices.Equal(x.Selectors, y.Selectors) || (x.In == nil) != (y.In == nil) {
				t.Errorf("%+v, and in short %+v", x, y)
			}
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if got, err := life.ReadLayers(ctx, askLayers(layers.VPN, router), func(int, int) {}); err == nil || len(got) != 0 {
		t.Errorf("given up: %+v, %v", got, err)
	}
}

// A network whose sites are joined by tunnels, as the map reads it: without the
// layer it is in parts, and with it each part is reached, the two ends of a
// tunnel being the two devices.
func TestTheTunnelsOfASimulatedNetwork(t *testing.T) {
	simtest.OwnAddress(t, 40)
	l := newLiveApp(t)
	life, ctx := &Lifecycle{a: l.App}, context.Background()
	if _, err := life.CreateSimulatedNetwork(ctx, SimulatedNetworkSpec{Name: "Campus", Devices: 40, Sites: 4, VPN: true, Outages: true, Targets: true}, nil); err != nil {
		t.Fatal(err)
	}
	// Those that break down now and then are no matter of this test.
	var seeds []string
	models := map[string]string{}
	for _, d := range l.ListSimulatedDevices() {
		switch d.Model {
		case "fortigate-60f", "cisco-isr-4331", "cisco-catalyst-9300":
			seeds = append(seeds, d.Address+":"+strconv.Itoa(d.Port))
			models[d.Name] = d.Model
		}
	}
	r, err := life.ReadMap(ctx, MapRound{Devices: seeds, Links: true, Tables: true}, nil)
	if err != nil || len(r.Seen) != len(seeds) {
		t.Fatalf("%d of %d devices: %v, %v", len(r.Seen), len(seeds), r.Unanswered, err)
	}
	read, err := life.ReadLayers(ctx, askLayers(layers.VPN, seeds...), nil)
	if err != nil {
		t.Fatal(err)
	}
	g, ids := topology.Draw(r.Seen)
	said, addresses, names := map[string]*vpn.Summary{}, map[string][]string{}, map[string]string{}
	for i, s := range r.Seen {
		got := read[s.Address]
		if got.Wrong != "" || got.VPN == nil {
			t.Errorf("%s: %+v", s.Name, got)
			continue
		}
		said[ids[i]], addresses[ids[i]], names[ids[i]] = got.VPN, s.Addresses, s.Name
	}
	parts := func() int {
		in := map[string]string{}
		var root func(id string) string
		root = func(id string) string {
			if in[id] == "" || in[id] == id {
				return id
			}
			return root(in[id])
		}
		for i := range g.Links {
			if k := &g.Links[i]; k.Passable() {
				in[root(k.A)] = root(k.B)
			}
		}
		apart := map[string]bool{}
		for _, id := range ids {
			apart[root(id)] = true
		}
		return len(apart)
	}
	if n := parts(); n != 2 {
		t.Errorf("without the tunnels, %d parts", n)
	}
	topology.AddTunnels(&g, said, addresses, true)
	if n := parts(); n != 1 {
		t.Errorf("with the tunnels, %d parts", n)
	}
	health := map[vpn.Health]int{}
	for i := range g.Links {
		k := &g.Links[i]
		if k.Tunnel == nil || names[k.A] == "" || names[k.B] == "" {
			continue
		}
		health[k.Tunnel.Health]++
		if a, b := models[names[k.A]], models[names[k.B]]; a == b || a == "cisco-catalyst-9300" || b == "cisco-catalyst-9300" {
			t.Errorf("a tunnel between %s and %s", names[k.A], names[k.B])
		}
		if up := k.Tunnel.Health == vpn.Works; up != (len(k.Tunnel.AtA) == 1 && len(k.Tunnel.AtB) == 1) || k.Tunnel.Disagree || k.Over == up {
			t.Errorf("%s to %s: over a cable %v, %+v", names[k.A], names[k.B], k.Over, k.Tunnel)
		}
	}
	if health[vpn.Works] != 1 || health[vpn.Stopped] != 1 || len(health) != 2 {
		t.Errorf("the tunnels between the sites: %v", health)
	}
}
