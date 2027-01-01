package server

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// A server remembers what every device of the maps said, and says itself what stops with some:
// to a window that has opened no map too. Whoever sees a part is told how many others there are.
func TestATeamIsToldWhatStops(t *testing.T) {
	t.Parallel()
	names := []string{"core", "floor", "phone"}
	models := []string{"cisco-catalyst-9300", "aruba-2930f-24", "ip-phone"}
	var list []simulator.Device
	for i, name := range names {
		address := simtest.OwnAddress(t, 60+i)
		list = append(list, simulator.Device{ID: name, Name: name, Model: models[i], Address: address, Port: simtest.FreePort(t, address), Versions: []string{"v2c"}, Community: "public", EngineBoots: 1})
	}
	plan := simulator.PlanBench(list, []simulator.Link{
		{ID: "l1", A: simulator.LinkEnd{Device: "core", Port: "Te1/1/1"}, B: simulator.LinkEnd{Device: "floor", Port: "25"}},
		{ID: "l2", A: simulator.LinkEnd{Device: "floor", Port: "18"}, B: simulator.LinkEnd{Device: "phone", Port: "eth0"}},
	})
	var at []string
	for _, d := range list {
		d.Wiring = plan[d.ID]
		d.Wiring.Only = true
		at = append(at, simtest.Start(t, d).Target())
	}
	gate := simtest.Start(t, simulator.Device{Model: "fortigate-60f", Name: "gate", Versions: []string{"v2c"}}).Target()
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader}})
	r.targets("public", strings.Join(append(slices.Clone(at), gate), "\n"))
	alice, bob := r.come("alice"), r.come("bob")
	stops := func(c *caller, of ...string) (o app.Outage) {
		t.Helper()
		if err := c.ask("TeamOutage", []any{of}, &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := stops(bob, at[1]); o.Mapped || len(o.Unknown) != 0 {
		t.Errorf("before any map: %+v", o)
	}
	if err := alice.ask("TeamMap", []any{app.MapRound{Devices: append(slices.Clone(at), gate), Links: true}}, new(app.MapReading)); err != nil {
		t.Fatal(err)
	}
	o := stops(bob, at[1])
	if len(o.Stopped) != 1 || o.Stopped[0].Addresses[0] != at[1] || len(o.Cut) != 1 || !slices.Equal(o.Cut[0].Addresses, at[2:]) || o.Apart != 1 || time.Since(o.At) > time.Hour {
		t.Errorf("with the floor's switch: %+v", o)
	}
	if !slices.ContainsFunc(o.Near, func(n maintenance.Near) bool { return n.Address == at[0] && len(n.Ports) > 0 }) {
		t.Errorf("the core's port is not said: %+v", o.Near)
	}

	// The tunnels are read by the server, which keeps them, and the other layers are not.
	said := map[string]app.LayerReading{}
	var mu sync.Mutex
	err := bob.Call(t.Context(), func(raw json.RawMessage) {
		var part map[string]app.LayerReading
		if err := json.Unmarshal(raw, &part); err != nil {
			t.Error(err)
		}
		mu.Lock()
		defer mu.Unlock()
		for device, r := range part {
			said[device] = r
		}
	}, "TeamLayers", []any{app.LayerRound{Ask: map[string][]string{gate: {layers.VPN, layers.Links}, "127.0.0.1:9": {layers.VPN}}}})
	mu.Lock()
	defer mu.Unlock()
	if err != nil || len(said) != 2 || said[gate].VPN == nil || len(said[gate].VPN.Lines) == 0 || said[gate].Ports != nil || said["127.0.0.1:9"].Wrong == "" {
		t.Errorf("%+v, %v", said, err)
	}

	// Planned by her, with the ports the server found.
	w := maintenance.Window{Reason: "new switch", Start: time.Now(), End: time.Now().Add(time.Hour), Devices: []maintenance.Device{{Address: at[1]}, {Address: at[2], Why: maintenance.Cut}}}
	if err := alice.ask("MaintenanceSave", []any{w, ""}, &w); err != nil || len(w.Near) == 0 {
		t.Fatalf("%+v, %v", w, err)
	}
	var page maintenance.Page
	if err := bob.ask("MaintenanceQuery", []any{maintenance.Filter{}}, &page); err != nil || len(page.Now) != 1 || len(page.Now[0].Near) != len(w.Near) ||
		!slices.ContainsFunc(page.Now[0].Devices, func(d maintenance.Device) bool { return d.Address == at[2] && d.Why == maintenance.Cut }) {
		t.Errorf("%+v, %v", page, err)
	}
}
