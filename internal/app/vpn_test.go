package app

import (
	"context"
	"net/netip"
	"slices"
	"testing"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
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
