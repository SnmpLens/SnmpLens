package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
)

// What the person wrote of the cables is on the links of the map, one is found by its ID,
// and what is proposed is written by nobody but the window.
func TestTheCablesOfTheNetwork(t *testing.T) {
	check := func(t *testing.T, b *bench, life *app.Lifecycle, save func(key, value string) error) {
		core, hidden := b.catalyst.Target(), b.other.Target()
		var all, out topologyOut
		b.must("topology", nil, &all)
		i := slices.IndexFunc(all.Links, func(l link) bool {
			return l.From == "Core switch" && l.FromPort != "" || l.To == "Core switch" && l.ToPort != ""
		})
		if i < 0 {
			t.Fatalf("no link of the core: %+v", all.Links)
		}
		port := all.Links[i].FromPort
		if all.Links[i].To == "Core switch" {
			port = all.Links[i].ToPort
		}
		b.refused("topology", `no cable of the map has the ID "ly-1"`, map[string]any{"cable": "LY-1"})

		in := map[string]any{"cables": []map[string]any{{"device": "core switch", "port": port, "cableType": "om4", "cableId": "LY-F-0024"}}}
		b.refused("cables_propose", "which cables", map[string]any{"cables": []any{}})
		b.refused("cables_propose", "its type, its ID", map[string]any{"cables": []map[string]any{{"device": core, "port": port}}})
		b.refused("cables_propose", "not one the person granted", map[string]any{"cables": []map[string]any{{"device": hidden, "port": "1", "cableId": "x"}}})
		b.refused("cables_propose", "two different things", map[string]any{"cables": []map[string]any{{"device": core, "port": port, "cableId": "a"}, {"device": "core switch", "port": port, "cableId": "b"}}})
		var offer cablesOffer
		b.must("cables_propose", in, &offer)
		if len(offer.Cables) != 1 || offer.Cables[0] != (cableOffer{Device: core, Port: port, Is: "OM4 LY-F-0024"}) || offer.Note != proposedHere {
			t.Errorf("what is proposed: %+v", offer)
		}
		b.refused("topology", "no cable of the map", map[string]any{"cable": "LY-F-0024"}) // nobody has agreed

		plans, err := life.PlanCables(as[agent.CablesProposal](t, in), nil)
		if err != nil || len(plans) != 1 || plans[0].Is != (app.CableNote{Type: "OM4", ID: "LY-F-0024"}) || plans[0].Was != (app.CableNote{}) {
			t.Fatalf("in the window: %+v, %v", plans, err)
		}
		notes := app.CableNotes{}
		if err := notes.Say(plans[0].Is, app.CableEnd{Address: core, Port: port}); err != nil {
			t.Fatal(err)
		}
		_ = notes.Say(app.CableNote{ID: "LY-SPARE"}, app.CableEnd{Address: core, Port: "Gi9/9/9"})
		_ = notes.Say(app.CableNote{ID: "NOT-YOURS"}, app.CableEnd{Address: hidden, Port: "Gi9/9/9"})
		raw, _ := json.Marshal(notes)
		if err := save(app.CablesKey, string(raw)); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the cable is found", func() bool { return b.call("topology", map[string]any{"cable": "ly-f-0024"}, &out) == "" })
		if len(out.Links) != 1 || out.Links[0].CableID != "LY-F-0024" || out.Links[0].CableType != "OM4" || len(out.Devices) != 2 {
			t.Errorf("found by its ID: %+v, %+v", out.Links, out.Devices)
		}
		b.must("topology", map[string]any{"cable": "f-00"}, &out)
		if len(out.Links) != 1 {
			t.Errorf("found by a part of it: %+v", out.Links)
		}
		b.must("topology", nil, &all)
		if n := len(slices.DeleteFunc(slices.Clone(all.Links), func(l link) bool { return l.CableID == "" })); n != 1 {
			t.Errorf("%d links have an ID", n)
		}
		b.refused("topology", "on the port gi9/9/9 of "+core, map[string]any{"cable": "ly-spare"})
		b.refused("topology", "no cable of the map", map[string]any{"cable": "not-yours"})
		b.refused("cables_propose", "written down already", in)

		// One of the two is said, and the other stays.
		in = map[string]any{"cables": []map[string]any{{"device": core, "port": port, "cableId": "LY-F-0025"}}}
		b.must("cables_propose", in, &offer)
		if offer.Cables[0].Is != "OM4 LY-F-0025" || offer.Cables[0].Was != "OM4 LY-F-0024" {
			t.Errorf("another ID: %+v", offer.Cables)
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		_, life, _ := b.window()
		check(t, b, life, func(key, value string) error {
			return os.WriteFile(filepath.Join(b.dir, "state", key+".state"), []byte(value), 0o600)
		})
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		check(t, b, s.Lifecycle, s.host.StateSave)
	})
}

// What a plan's cables are is read and proposed with them.
func TestTheCablesOfAPlan(t *testing.T) {
	b := newBench(t)
	device := func(id string) map[string]any {
		return map[string]any{"id": id, "name": "Access " + id, "kind": "switch"}
	}
	in := map[string]any{"name": "New floor", "devices": []map[string]any{device("a"), device("b")},
		"cables": []map[string]any{{"a": "a", "b": "b", "cableType": "cat6a", "cableId": "LY-C-1"}, {"a": "a", "b": "b", "media": "fibre", "cableType": "MPO trunk"}}}
	b.must("plan_propose", in, nil)
	_, life, _ := b.window()
	p, err := life.PlanNetwork(as[agent.PlanProposal](t, in), nil)
	if err != nil || len(p.Cables) != 2 || p.Cables[0].Said() != (app.CableNote{Type: "Cat 6A", ID: "LY-C-1"}) || p.Cables[0].Media != "copper" || p.Cables[1].CableType != "MPO trunk" || p.Cables[1].Media != "fibre" {
		t.Fatalf("%+v, %v", p.Cables, err)
	}
	raw, _ := json.Marshal(map[string]any{"p1": map[string]any{"name": p.Name, "plan": map[string]any{"made": 1, "devices": p.Devices, "cables": p.Cables}}})
	if err := os.WriteFile(filepath.Join(b.dir, "state", app.PlansKey+".state"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	var out plansOut
	eventually(t, "the plan", func() bool { return b.call("plans", map[string]any{"plan": "New floor"}, &out) == "" })
	if len(out.Cables) != 2 || !slices.ContainsFunc(out.Cables, func(c plannedCable) bool { return c.Type == "Cat 6A" && c.Label == "LY-C-1" && c.Media == "copper" }) {
		t.Errorf("read: %+v", out.Cables)
	}
	if body := b.text("plans", map[string]any{"plan": "New floor"}); !strings.Contains(body, "MPO trunk") {
		t.Errorf("a type of their own: %s", body)
	}
}
