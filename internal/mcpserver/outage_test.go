package mcpserver

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// What stops with a device is asked of the map, of the granted devices alone, and a maintenance
// is proposed with what it cuts off.
func TestWhatStopsIsSaidToAnAgent(t *testing.T) {
	check := func(t *testing.T, b *bench, life *app.Lifecycle, settings func([]byte), kept bool) {
		names := []string{"core", "floor", "phone", "desk"}
		var list []simulator.Device
		for i, model := range []string{"cisco-catalyst-9300", "aruba-2930f-24", "ip-phone", "ip-phone"} {
			address := simtest.OwnAddress(t, 90+i)
			list = append(list, simulator.Device{ID: names[i], Name: names[i], Model: model, Address: address, Port: simtest.FreePort(t, address), Versions: []string{"v2c"}, Community: community, EngineBoots: 1})
		}
		plan := simulator.PlanBench(list, []simulator.Link{
			{ID: "l1", A: simulator.LinkEnd{Device: "core", Port: "Te1/1/1"}, B: simulator.LinkEnd{Device: "floor", Port: "25"}},
			{ID: "l2", A: simulator.LinkEnd{Device: "floor", Port: "18"}, B: simulator.LinkEnd{Device: "phone", Port: "eth0"}},
			{ID: "l3", A: simulator.LinkEnd{Device: "floor", Port: "17"}, B: simulator.LinkEnd{Device: "desk", Port: "eth0"}},
		})
		at := map[string]string{}
		var lines []string
		for _, d := range list {
			d.Wiring = plan[d.ID]
			d.Wiring.Only = true
			at[d.ID] = simtest.Start(t, d).Target()
			lines = append(lines, at[d.ID]+" # The "+d.ID)
		}
		doc, _ := json.Marshal(map[string]any{"community": community, "targets": strings.Join(lines, "\n")})
		settings(doc)
		granted := []string{at["core"], at["floor"], at["phone"]}
		b.allow(true, granted...)

		// The person's map has read nothing: the devices are asked.
		stopped := func(in map[string]any) *stops {
			t.Helper()
			var out topologyOut
			b.must("topology", in, &out)
			if out.Stops == nil || out.Read == "" || len(out.Devices)+len(out.Links) != 0 {
				t.Fatalf("%v: %+v", in, out)
			}
			return out.Stops
		}
		floor := map[string]any{"ifStopped": []string{"The floor"}}
		said := func(s *stops, in bool) {
			t.Helper()
			if !slices.Equal(s.Stopped, []string{"The floor"}) || s.Count != 2 || s.More != 1 || len(s.Cut) != 1 ||
				s.Cut[0].Address != at["phone"] || s.Cut[0].Name != "The phone" || s.Cut[0].In != in {
				t.Errorf("with the floor's switch: %+v", s)
			}
			if len(s.Ports) != 1 || !strings.HasPrefix(s.Ports[0], "The core: ") {
				t.Errorf("the port of the core is not said: %q", s.Ports)
			}
		}
		propose := map[string]any{"devices": []string{"The floor"}, "reason": "New firmware", "for": "2h"}
		var offer maintenanceOffer
		b.must("maintenance_propose", propose, &offer)
		if offer.Stops == nil || offer.Stops.Certain || len(offer.Stops.Unknown) != 1 || !slices.Equal(offer.Targets, []string{at["floor"]}) {
			t.Errorf("with no map, it is proposed and says what it does not know: %+v, %+v", offer, offer.Stops)
		}
		propose["withCutOff"] = true
		b.refused("maintenance_propose", "never read the network", propose)
		s := stopped(floor)
		if said(s, false); !s.Certain || len(s.Unknown) != 0 {
			t.Errorf("all of it is known: %+v", s)
		}
		if body := b.text("topology", floor); strings.Contains(body, "The desk") || strings.Contains(body, at["desk"]) {
			t.Errorf("one that is not granted is named: %s", body)
		}
		for why, in := range map[string]map[string]any{
			"not one the person granted": {"ifStopped": []string{at["desk"]}},
			"not both":                   {"ifStopped": []string{at["core"]}, "ifMaintenance": 3},
			"no maintenance of":          {"ifMaintenance": 3},
		} {
			b.refused("topology", why, in)
		}

		// With one, and what the agent proposes.
		read, err := life.ReadMap(t.Context(), app.MapRound{Devices: slices.Collect(maps.Values(at)), Links: true}, nil)
		if err != nil || len(read.Seen) != len(at) {
			t.Fatal(len(read.Seen), err)
		}
		if !kept {
			known := map[string]app.MapSeen{}
			for _, s := range read.Seen {
				known[s.Address] = app.MapSeen{Sighting: s, At: time.Now()}
			}
			doc, _ := json.Marshal(known)
			if err := life.SaveDocument("snmplens_native_map_seen", "", string(doc)); err != nil {
				t.Fatal(err)
			}
		}
		said(stopped(floor), false)
		delete(propose, "withCutOff")
		offer = maintenanceOffer{}
		b.must("maintenance_propose", propose, &offer)
		if said(offer.Stops, false); len(offer.CutOff) != 0 {
			t.Errorf("nobody asked for these: %+v", offer)
		}
		propose["withCutOff"] = true
		offer = maintenanceOffer{}
		b.must("maintenance_propose", propose, &offer)
		if said(offer.Stops, true); !slices.Equal(offer.Targets, []string{at["floor"]}) || !slices.Equal(offer.CutOff, []string{at["phone"]}) {
			t.Errorf("with what it cuts off: %+v", offer)
		}
		b.refused("maintenance_propose", "one in progress", map[string]any{"number": 1, "withCutOff": true})

		// In the window it is the same, with those the agent was not told of.
		asked := as[agent.MaintenanceProposal](t, propose)
		planned, err := life.PlanMaintenance(asked)
		if err != nil || planned.Stops == nil || len(planned.Stops.Cut) != 2 || len(planned.Window.Devices) != 3 {
			t.Fatalf("in the window: %+v, %v", planned, err)
		}
		number, err := life.KeepMaintenance(asked)
		if err != nil {
			t.Fatal(err)
		}
		var out maintenancesOut
		b.must("maintenances", nil, &out)
		if len(out.Going) != 1 || !slices.Equal(out.Going[0].Targets, []string{at["floor"]}) || !slices.Equal(out.Going[0].CutOff, []string{at["phone"]}) || out.Going[0].Others != 1 {
			t.Errorf("in progress: %+v", out.Going)
		}
		var all targetsOut
		b.must("targets", nil, &all)
		for _, d := range all.Targets {
			if got := strings.HasPrefix(d.Maintenance, "cut off by it, until "); got != (d.Address == at["phone"]) {
				t.Errorf("%s: %q", d.Label, d.Maintenance)
			}
		}
		s = stopped(map[string]any{"ifMaintenance": number})
		if said(s, true); s.Certain || len(s.Unknown) != 1 || !strings.Contains(s.Unknown[0], "too: 1. ") {
			t.Errorf("one of its devices was not granted: %+v", s)
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		_, life, _ := b.window()
		check(t, b, life, func(doc []byte) {
			if err := life.SaveDocument("settings", "", string(doc)); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(b.dir, "state", "settings.state")); err != nil {
				t.Fatal(err)
			}
		}, false)
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Admin)
		check(t, b, s.Lifecycle, func(doc []byte) {
			if err := s.host.StateSave("settings", string(doc)); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the window has the targets", func() bool { return len(s.AgentSettings().Targets) == 4 })
		}, true)
	})
}
