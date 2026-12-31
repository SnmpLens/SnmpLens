package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
)

// as reads a proposal the way the window does: from what the tool was given.
func as[T any](t *testing.T, in map[string]any) (out T) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// refused calls a tool with what it is to refuse, naming why.
func (b *bench) refused(name, why string, in map[string]any) {
	b.t.Helper()
	if msg := b.call(name, in, nil); !strings.Contains(msg, why) {
		b.t.Errorf("%s %v: %q does not say %q", name, in, msg, why)
	}
}

// journal has an event written in the window's own journal.
func (b *bench) journal(e events.Event) {
	b.t.Helper()
	kept, err := storage.Init(filepath.Join(b.dir, "monitoring.db"))
	if err != nil {
		b.t.Fatal(err)
	}
	defer kept.Close()
	if _, err := kept.InsertEvent(e, ""); err != nil {
		b.t.Fatal(err)
	}
}

func TestAnIncidentIsProposed(t *testing.T) {
	check := func(t *testing.T, b *bench, journal func(events.Event), life *app.Lifecycle) {
		core, hidden := b.catalyst.Target(), b.other.Target()
		journal(stopped(core, 0))
		journal(stopped(hidden, 1))
		b.allow(true, core, hidden)
		var j eventsOut
		eventually(t, "both are journalled", func() bool { b.must("events", nil, &j); return len(j.Events) == 2 })
		ids := map[string]string{}
		for _, e := range j.Events {
			ids[e.Target] = e.ID
		}
		b.allow(true, core)

		b.refused("incident_propose", "needs a title", map[string]any{"note": "x"})
		b.refused("incident_propose", "no severity", map[string]any{"title": "x", "severity": "awful"})
		b.refused("incident_propose", "not one the person granted", map[string]any{"title": "x", "device": hidden})
		b.refused("incident_propose", "1 of these events", map[string]any{"title": "x", "events": []string{ids[core], ids[hidden]}})
		b.refused("incident_propose", "no incident", map[string]any{"number": 4096, "note": "x"})

		in := map[string]any{"title": "Core switch lost", "device": "core switch", "severity": "major", "events": []string{ids[core]}, "note": "it does not answer a ping either"}
		var out incidentOffer
		b.must("incident_propose", in, &out)
		if out.Title != "Core switch lost" || out.Device != core || len(out.Events) != 1 || !strings.Contains(out.Events[0], "stopped responding") || out.Note != proposedHere || out.Proposal != "" {
			t.Errorf("what is proposed: %+v", out)
		}
		var none incidentsOut
		if b.must("incidents", nil, &none); len(none.Incidents) != 0 {
			t.Fatalf("it was opened with nobody's yes: %+v", none)
		}
		plan, err := life.PlanIncident(as[agent.IncidentProposal](t, in))
		if err != nil || plan.Label != "Core switch" || len(plan.Events) != 1 || !plan.Draft.Follows {
			t.Fatalf("in the window: %+v, %v", plan, err)
		}
		number, err := life.KeepIncident(&plan)
		if err != nil || number == 0 {
			t.Fatal(number, err)
		}

		// Then a note, and its end.
		in = map[string]any{"number": number, "note": "its supply was changed", "resolved": "a new power supply"}
		b.must("incident_propose", in, &out)
		if out.Number != number || out.Title != "Core switch lost" {
			t.Errorf("to add to it: %+v", out)
		}
		if plan, err = life.PlanIncident(as[agent.IncidentProposal](t, in)); err != nil {
			t.Fatal(err)
		}
		if _, err := life.KeepIncident(&plan); err != nil {
			t.Fatal(err)
		}
		d, err := life.Incident(number)
		if err != nil || d.Status != incidents.Resolved || d.Resolution != "a new power supply" || !slices.ContainsFunc(d.Entries, func(e incidents.Entry) bool { return e.Text == "its supply was changed" }) {
			t.Fatalf("once agreed: %+v, %v", d, err)
		}
		b.refused("incident_propose", "is resolved", map[string]any{"number": number, "resolved": "again"})
		// Done again, nothing is written twice.
		if _, err := life.KeepIncident(&plan); err != nil {
			t.Error(err)
		}
		if again, _ := life.Incident(number); len(again.Entries) != len(d.Entries) {
			t.Errorf("%d entries, then %d", len(d.Entries), len(again.Entries))
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		_, life, _ := b.window()
		check(t, b, b.journal, life)
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		check(t, b, s.journal, s.Lifecycle)
	})
}

func TestDevicesToWatchAreProposed(t *testing.T) {
	check := func(t *testing.T, b *bench, life *app.Lifecycle) {
		core := b.catalyst.Target()
		var fit modelsOut
		b.must("models", map[string]any{"target": core}, &fit)
		if len(fit.Models) == 0 {
			t.Fatal("no model is for the switch")
		}
		model := fit.Models[0].File
		b.refused("watch_propose", "say which devices", map[string]any{"devices": []string{core}, "models": []string{}})
		b.refused("watch_propose", "no model", map[string]any{"devices": []string{core}, "models": []string{"nothing.json"}})
		b.refused("watch_propose", "not one the person granted", map[string]any{"devices": []string{b.other.Target()}, "models": []string{model}})
		b.refused("watch_propose", "every 5 seconds", map[string]any{"devices": []string{core}, "models": []string{model}, "everySec": 1})

		in := map[string]any{"devices": []string{"core switch", core}, "models": []string{model}, "everySec": 300, "withoutAlerts": true}
		var out watchOffer
		b.must("watch_propose", in, &out)
		if len(out.Watch) != 1 || out.Watch[0] != (watched{Device: core, Model: model}) {
			t.Fatalf("what is proposed: %+v", out)
		}
		plans, err := life.PlanWatch(t.Context(), as[agent.WatchProposal](t, in))
		if err != nil || len(plans) != 1 || plans[0].Err != nil || plans[0].Draft.Reads == 0 || plans[0].Draft.Board.IntervalMs != 300_000 {
			t.Fatalf("in the window: %+v, %v", plans, err)
		}
		s, err := life.StartModel(plans[0].Draft, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range s.Thresholds {
			if l.AlertEnabled {
				t.Errorf("it alerts: %+v", l)
			}
		}
		eventually(t, "it is watched", func() bool {
			msg := b.call("watch_propose", in, nil)
			return strings.Contains(msg, "already")
		})
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		_, life, _ := b.window()
		check(t, b, life)
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		check(t, b, s.Lifecycle)
	})
}

func TestAPlanIsProposed(t *testing.T) {
	b := newBench(t)
	core := b.catalyst.Target()
	device := func(id string, more map[string]any) map[string]any {
		out := map[string]any{"id": id, "name": "Access " + id, "kind": "switch"}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	propose := func(devices, cables []map[string]any) map[string]any {
		return map[string]any{"name": "New floor", "devices": devices, "cables": cables}
	}
	b.refused("plan_propose", "nothing to draw", map[string]any{"name": "x"})
	b.refused("plan_propose", "no kind", propose([]map[string]any{device("a", map[string]any{"kind": "toaster"})}, nil))
	b.refused("plan_propose", "no IP address", propose([]map[string]any{device("a", map[string]any{"address": "10.1.300.1"})}, nil))
	b.refused("plan_propose", "no network", propose([]map[string]any{device("a", map[string]any{"subnet": "10.1.2.0"})}, nil))
	b.refused("plan_propose", "two devices", propose([]map[string]any{device("a", nil), device("a", nil)}, nil))
	b.refused("plan_propose", "no device of the plan", propose([]map[string]any{device("a", nil)}, []map[string]any{{"a": "a", "b": "z"}}))
	b.refused("plan_propose", "to itself", propose([]map[string]any{device("a", nil)}, []map[string]any{{"a": "a", "b": "a"}}))
	b.refused("plan_propose", "not one the person granted", propose([]map[string]any{{"id": "a", "target": b.other.Target()}}, nil))
	b.refused("plan_propose", "no plan", map[string]any{"plan": "attic", "devices": []map[string]any{device("a", nil)}})

	in := propose([]map[string]any{{"id": "core", "target": "core switch"}, device("1", map[string]any{"address": "10.9.0.3", "subnet": "10.9.0.0/24", "rack": "R2"})},
		[]map[string]any{{"a": "core", "aPort": "Gi0/3", "b": "1", "bPort": "49", "media": "Fibre"}})
	var out planOffer
	b.must("plan_propose", in, &out)
	if out.Plan != "New floor" || out.Devices != 2 || out.Cables != 1 {
		t.Errorf("what is proposed: %+v", out)
	}
	_, life, _ := b.window()
	p, err := life.PlanNetwork(as[agent.PlanProposal](t, in), nil)
	if err != nil || p.ID != "" || len(p.Devices) != 2 || p.Devices[0].Target != core || p.Devices[1].Place.Rack != "R2" || p.Cables[0].A != p.Devices[0].ID || p.Cables[0].B != p.Devices[1].ID || p.Cables[0].Media != "fibre" {
		t.Fatalf("in the window: %+v, %v", p, err)
	}
	// Added to: what is there is named by its name or its target, and never drawn twice.
	p.ID = "p1"
	more := map[string]any{"plan": "new FLOOR", "devices": []map[string]any{device("2", nil), {"id": "core", "target": core}},
		"cables": []map[string]any{{"a": "2", "b": "core"}, {"a": "2", "b": "access 1"}}}
	added, err := life.PlanNetwork(as[agent.PlanProposal](t, more), []app.Plan{p})
	if err != nil || added.ID != "p1" || len(added.Devices) != 1 || len(added.Cables) != 2 || added.Cables[0].B != p.Devices[0].ID || added.Cables[1].B != p.Devices[1].ID {
		t.Fatalf("added to it: %+v, %v", added, err)
	}
}

func TestSomethingIsProposedOfTheSimulatedDevices(t *testing.T) {
	b := newBench(t)
	b.refused("simulator_propose", "window is not open", map[string]any{"do": "start", "device": "UPS"})
	a, life, _ := b.window()
	do := func(in map[string]any) (simulatorOffer, app.SimulatedPlan) {
		t.Helper()
		var out simulatorOffer
		b.must("simulator_propose", in, &out)
		plan, err := life.PlanSimulated(as[agent.SimulatorProposal](t, in))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := life.DoSimulated(plan); err != nil {
			t.Fatal(err)
		}
		return out, plan
	}
	made, err := a.SimulatorSaveDevice(simulator.Device{Name: "UPS", Model: "apc-smart-ups", Address: "127.0.0.1", Port: simtest.FreePort(t, "127.0.0.1"), Versions: []string{"v2c"}, Community: community})
	if err != nil {
		t.Fatal(err)
	}
	now := func() app.SimulatedDevice {
		list := a.ListSimulatedDevices()
		return list[slices.IndexFunc(list, func(d app.SimulatedDevice) bool { return d.ID == made.ID })]
	}
	b.refused("simulator_propose", "not told to", map[string]any{"do": "explode", "device": "UPS"})
	b.refused("simulator_propose", "goes by this name", map[string]any{"do": "start", "device": "Nobody"})
	b.refused("simulator_propose", "stopped already", map[string]any{"do": "stop", "device": "UPS"})
	b.refused("simulator_propose", "while it runs", map[string]any{"do": "break", "device": "UPS", "breakdown": "x"})
	if do(map[string]any{"do": "start", "device": "ups"}); !now().Running {
		t.Fatal("it does not run")
	}

	var page simulatorOut
	b.must("simulator", map[string]any{"device": "UPS"}, &page)
	var level, state simControl
	for _, c := range page.Page.Controls {
		if c.Max != nil && c.Rows == 0 && level.Key == "" {
			level = c
		}
		if len(c.States) > 1 && c.Rows == 0 {
			state = c
		}
	}
	if level.Key == "" || state.Key == "" {
		t.Fatalf("the values of it: %+v", page.Page.Controls)
	}
	b.refused("simulator_propose", "has no value", map[string]any{"do": "set", "device": "UPS", "values": map[string]any{"nothing": 1}})
	b.refused("simulator_propose", "goes from", map[string]any{"do": "set", "device": "UPS", "values": map[string]any{level.Key: *level.Max + 1}})
	b.refused("simulator_propose", "has no state", map[string]any{"do": "set", "device": "UPS", "values": map[string]any{state.Key: "marvellous"}})
	last := state.States[len(state.States)-1]
	out, _ := do(map[string]any{"do": "set", "device": "UPS", "values": map[string]any{level.Key: *level.Min, state.Key: strings.ToUpper(last)}})
	if len(out.Values) != 2 {
		t.Errorf("what is proposed: %+v", out)
	}
	set, err := life.SimulatedPage(made.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range set.Controls {
		if c.Key == level.Key && c.To != *level.Min || c.Key == state.Key && c.States[slices.IndexFunc(c.States, func(s simulator.State) bool { return float64(s.Value) == c.To })].Name != last {
			t.Errorf("once agreed: %+v", c)
		}
	}
	do(map[string]any{"do": "release", "device": "UPS", "values": map[string]any{level.Key: nil}})

	broken := page.Page.Breakdowns[0]
	in := map[string]any{"do": "break", "device": "UPS", "breakdown": broken.ID}
	if broken.Rows > 0 {
		b.refused("simulator_propose", "give its row", in)
		in["row"] = 1
	}
	if out, _ := do(in); !strings.Contains(out.Does, broken.Name) && broken.Rows == 0 || len(now().Breakdowns) != 1 {
		t.Errorf("broken down: %+v, %+v", out, now())
	}
	if do(map[string]any{"do": "mend", "device": "UPS", "breakdown": broken.ID}); len(now().Breakdowns) != 0 {
		t.Errorf("mended: %+v", now())
	}
	b.refused("simulator_propose", "times its speed", map[string]any{"do": "autopilot", "device": "UPS", "autopilot": map[string]any{"on": true, "speed": 7}})
	if do(map[string]any{"do": "autopilot", "device": "UPS", "autopilot": map[string]any{"on": true, "speed": 60, "breaksDownEvery": "6h"}}); !now().Pilot || now().Mishaps != "6h" {
		t.Errorf("by itself: %+v", now())
	}
	if out, _ := do(map[string]any{"do": "faults", "device": "UPS", "faults": map[string]any{"lossPercent": 20}}); now().Faults.LossPercent != 20 || !strings.Contains(out.Does, "20 %") {
		t.Errorf("its faults: %+v, %+v", out, now().Faults)
	}
	do(map[string]any{"do": "faults", "device": "UPS", "faults": map[string]any{}})
	do(map[string]any{"do": "restore", "device": "UPS"})
	if do(map[string]any{"do": "stop", "device": "UPS"}); now().Running {
		t.Error("it still runs")
	}

	// A model somebody wrote, then a device of it that is a target.
	b.refused("simulator_propose", "", map[string]any{"do": "model", "file": "{}"})
	b.must("simulator", map[string]any{"model": "apc-smart-ups"}, &page)
	var file map[string]any
	if err := json.Unmarshal([]byte(page.File), &file); err != nil {
		t.Fatal(err)
	}
	file["id"], file["name"] = "my-ups", "My UPS"
	raw, _ := json.Marshal(file)
	if out, plan := do(map[string]any{"do": "model", "file": string(raw)}); out.Does != "model My UPS" || plan.Replaces || plan.Model != "custom:my-ups" {
		t.Errorf("the model: %+v, %+v", out, plan)
	}
	b.refused("simulator_propose", "no model", map[string]any{"do": "add", "device": "x", "model": "custom:nothing"})
	in = map[string]any{"do": "add", "device": "Second UPS", "model": "custom:my-ups", "asTarget": true}
	b.must("simulator_propose", in, nil)
	plan, err := life.PlanSimulated(as[agent.SimulatorProposal](t, in))
	if err != nil {
		t.Fatal(err)
	}
	target, err := life.DoSimulated(plan)
	if err != nil || target == "" {
		t.Fatal(target, err)
	}
	if list := a.ListSimulatedDevices(); len(list) != 2 || !slices.ContainsFunc(list, func(d app.SimulatedDevice) bool { return d.Name == "Second UPS" && d.Running }) {
		t.Errorf("the devices: %+v", list)
	}
	if book := life.Targets(); !slices.ContainsFunc(book.List, func(t app.Target) bool { return t.Address == target }) {
		t.Errorf("%s is no target", target)
	}
}

// The file of a model is read to be written over: cut of its translations, it is one still.
func TestTheFileOfAModelIsOneStill(t *testing.T) {
	cutShort := 0
	for _, m := range simulator.Models() {
		raw, ok := simulator.ShippedModel(m.ID)
		if !ok {
			continue
		}
		lines := untranslated(string(raw))
		short := strings.Join(lines, "\n")
		// Whatever the system it was checked out on.
		if plain := strings.ReplaceAll(string(raw), "\r\n", "\n"); !slices.Equal(lines, untranslated(strings.ReplaceAll(plain, "\n", "\r\n"))) || !slices.Equal(lines, untranslated(plain)) {
			t.Errorf("%s is cut according to how its lines end", m.ID)
		}
		if len(short) < len(raw) {
			cutShort++
		}
		var whole, file map[string]any
		if err := json.Unmarshal(raw, &whole); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(short), &file); err != nil {
			t.Fatalf("%s: %v", m.ID, err)
		}
		if delete(whole, "translations"); !reflect.DeepEqual(whole, file) {
			t.Errorf("%s lost something else than its translations", m.ID)
		}
		// One is read again whole, as whoever starts from it has it read.
		if m.ID != "environment-probe" {
			continue
		}
		file["id"] = "copy"
		again, _ := json.Marshal(file)
		if _, err := simulator.ParseCustomModel(again); err != nil {
			t.Errorf("%s: %v", m.ID, err)
		}
	}
	if cutShort < 30 {
		t.Errorf("%d files are cut", cutShort)
	}
}

// An agent connected from outside proposes when the person lets it, and the window shows it.
func TestAnAgentFromOutsideProposes(t *testing.T) {
	b := newBench(t)
	settle := b.connectAs(false)
	tools := func() (n int) {
		res, err := b.client.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Tools)
	}
	if n := tools(); n != 38 {
		t.Fatalf("%d tools before the person lets it", n)
	}
	_, life, _ := b.window()
	if err := life.AllowProposals(true); err != nil {
		t.Fatal(err)
	}
	ctx, done := context.WithCancel(context.Background())
	t.Cleanup(done)
	go settle(ctx)
	eventually(t, "it has the tools that propose", func() bool { return tools() == 50 })

	in := map[string]any{"tool": "settings/notify"}
	b.refused("open_tool_propose", "classic one", in)
	var got []app.Offered
	refuse := false
	life.TakeOffers(func(o app.Offered) error {
		if refuse {
			return app.ErrOfferLocked
		}
		got = append(got, o)
		return nil
	})
	b.refused("open_tool_propose", "no tool", map[string]any{"tool": "nothing"})
	var out viewOffer
	b.must("open_tool_propose", in, &out)
	if out.Proposal != "1" || out.Note != proposedOutside || len(got) != 1 || got[0].Tool != agent.ToolProposeOpen || got[0].Client != "test-agent 7" || !strings.Contains(got[0].Input, "settings/notify") {
		t.Fatalf("handed to the window: %+v, %+v", out, got)
	}
	var said proposalsOut
	if b.must("proposals", nil, &said); len(said.Proposals) != 1 || said.Proposals[0].State != app.OfferWaiting {
		t.Errorf("it waits: %+v", said)
	}
	life.OfferBecame("1", app.OfferFailed, errors.New("no way").Error())
	if b.must("proposals", nil, &said); said.Proposals[0].State != app.OfferFailed || said.Proposals[0].Said != "no way" {
		t.Errorf("what became of it: %+v", said)
	}
	refuse = true
	b.refused("open_tool_propose", "is locked", in)
	refuse = false
	for range 10 {
		b.must("open_tool_propose", in, nil)
	}
	b.refused("open_tool_propose", "wait for the person", in)

	// Taken back, it holds at once, and the tools go.
	if err := life.AllowProposals(false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "they are taken back", func() bool { return tools() == 38 })
}
