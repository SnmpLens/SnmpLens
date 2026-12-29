package native

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/simulator"
)

// The autopilot is switched on and set from the page: what leads and what follows are
// told apart, a value moved by hand is held until it is given back, and what comes of
// something says why.
func TestADeviceLivesByItselfOnItsPage(t *testing.T) {
	s, p := theILO(t, 1400)
	if inlet, cpu := p.control("inlet"), p.control("cpu1"); inlet.Goes != "" || cpu.Goes != simulator.GoesAfter || !inlet.Leads {
		t.Fatalf("without the autopilot the inlet goes %q and the processor %q", inlet.Goes, cpu.Goes)
	}
	s.u.pilotTo(p, simulator.Pilot{On: true})
	s.settle("on its own", func() bool { return p.data.Pilot.On && p.control("inlet").Goes == simulator.GoesAlone })
	s.u.pilotTo(p, simulator.Pilot{On: true, Speed: 60})
	s.settle("faster", func() bool { return p.data.Pilot.Speed == 60 })
	if p.pilot.speed.Selected != 1 || !p.pilot.on.Value {
		t.Error("the line does not show how the device lives")
	}

	// Held where it is by its button, then where the slider is let go, then given back.
	s.push(p.modes["cpuLoad"])
	s.settle("held where it is", func() bool { return p.control("cpuLoad").ByHand })
	s.u.set(p, "cpuLoad", 90, true)
	s.settle("held at 90", func() bool { return p.control("cpuLoad").To == 90 })
	s.settle("the processors heat up", func() bool { return p.control("cpu1").Value > 60 })
	s.push(p.modes["cpuLoad"])
	s.settle("given back", func() bool { return !p.control("cpuLoad").ByHand })

	// Something set right after it was given back is not lost with it.
	s.u.set(p, "inlet", 30, true)
	s.settle("held", func() bool { return p.control("inlet").ByHand })
	made(p.modes, "inlet").Click()
	s.frame()
	s.u.set(p, "inlet", 25, true)
	s.settle("held at the last value", func() bool { c := p.control("inlet"); return c.ByHand && c.To == 25 })

	// Breakdowns come by themselves, about once a day unless said otherwise.
	next := p.lives()
	next.Every = "24h"
	s.u.pilotTo(p, next)
	s.settle("they come", func() bool { return p.data.Pilot.Every == "24h" })
	p.pilot.often.Choose(2)
	s.settle("once a week", func() bool { return p.data.Pilot.Every == "7d" })

	// Why: a breakdown is what a stopped fan comes from, and says how long it lasts.
	if err := s.app.simFleet.BreakDown("ilo", "fan-stopped", 2); err != nil {
		t.Fatal(err)
	}
	m := s.u.modelOf("hpe-ilo5")
	s.settle("said with its reason", func() bool {
		return slices.ContainsFunc(p.data.Changes, func(c simulator.Change) bool {
			return strings.Contains(s.u.simWhy(m, c.Why), "A fan stops")
		})
	})
	for _, c := range p.data.Changes {
		if why := s.u.simWhy(m, c.Why); c.Why != nil && strings.Contains(why, ": 4") {
			t.Errorf("a state is said by its number: %q", why)
		}
	}
}

// A value is given a shape: found again as it was left, for one or for all there are of
// it, written as a file would have it, and taken back.
func TestAValueIsGivenAShape(t *testing.T) {
	s, p := theILO(t, 1400)
	s.u.pilotTo(p, simulator.Pilot{On: true})
	s.settle("on its own", func() bool { return p.data.Pilot.On })

	// One the model has follow others opens on none.
	s.push(p.shapings["cpu1"])
	f := p.shaping
	if f == nil || f.shape != "" {
		t.Fatal("the processor does not open as its model has it")
	}
	s.push(&f.save)
	if p.shaping == nil {
		t.Fatal("nothing chosen was kept")
	}
	s.u.sim.escape()
	if p.shaping != nil || s.u.sim.page == nil {
		t.Fatal("Escape did not go back to the page")
	}

	s.push(p.shapings["inlet"])
	f = p.shaping
	if f.shape != simulator.ShapeWave || f.sets[f.shape].Set["every"] != 86400 {
		t.Fatalf("the inlet opens on %q, %v", f.shape, f.sets[f.shape].Set)
	}
	for _, shape := range simulator.AutoShapes {
		s.push(f.picks[shape])
		if f.shape != shape {
			t.Fatalf("%q was not chosen", shape)
		}
		if got := f.big.Values; len(got) == 0 {
			t.Errorf("%q is not drawn", shape)
		}
		for _, k := range f.settings() {
			if k.kind == simulator.FieldDays {
				continue
			}
			r, at, to := k.between()
			if at < r.Min || at > r.Max {
				t.Errorf("%s stands at %v, out of %v to %v", k.id, at, r.Min, r.Max)
			}
			if to(at) != *k.at {
				t.Errorf("%s: %v read back as %v", k.id, *k.at, to(at))
			}
			if s.u.knobSaid(k) == "" {
				t.Errorf("%s says nothing", k.id)
			}
		}
		var in map[string]any
		if text := s.u.shapeInFile(p, f); json.Unmarshal([]byte("{"+text+"}"), &in) != nil {
			t.Errorf("%q is written as no JSON: %s", shape, text)
		}
	}
	s.push(f.picks[simulator.ShapeSwitch])
	f.sets[simulator.ShapeSwitch].Set["low"] = 19
	f.noisy.Value, f.peaky.Value = false, true
	s.push(&f.save)
	s.settle("kept", func() bool { return p.shaping == nil && p.control("inlet").Own })
	if a := p.data.Pilot.Shapes["inlet"]; a.Shape != simulator.ShapeSwitch || a.Set["low"] != 19 || a.Spikes == nil || a.Noise == nil || *a.Noise != 0 {
		t.Errorf("kept as %+v", a)
	}
	if how := s.u.simHow(s.u.modelOf("hpe-ilo5"), p.control("inlet")); how != "on and off, with peaks" {
		t.Errorf("it is said to go %q", how)
	}
	s.push(p.shapings["inlet"])
	f = p.shaping
	if f.shape != simulator.ShapeSwitch || f.noisy.Value || !f.peaky.Value {
		t.Errorf("opened again on %q, noise %v, peaks %v", f.shape, f.noisy.Value, f.peaky.Value)
	}
	s.push(&f.model)
	s.settle("as the model has it", func() bool { return p.shaping == nil && !p.control("inlet").Own })
	if a := p.control("inlet").Shape; a == nil || a.Shape != simulator.ShapeWave {
		t.Errorf("the model's own is %+v", a)
	}
}

// What there are many of may take one shape together.
func TestAShapeIsGivenToAllOfAKind(t *testing.T) {
	s, p := simulated(t, 1400, simulator.Device{ID: "sw", Name: "sw-01", Model: "cisco-catalyst-24"})
	i := slices.IndexFunc(p.data.Controls, func(c simulator.PageControl) bool { return c.Level != nil && c.Rows > 1 && p.shows(&c) })
	if i < 0 {
		i = slices.IndexFunc(p.data.Controls, func(c simulator.PageControl) bool { return c.Level != nil && c.Rows > 1 })
	}
	if i < 0 {
		t.Fatal("the switch has no level there are several of")
	}
	c := p.data.Controls[i]
	id := controlID(c.Key)
	p.shaping = s.u.newShapeForm(p, &c)
	s.frame()
	f := p.shaping
	s.push(f.picks[simulator.ShapeDay])
	f.every.Value = true
	s.push(&f.save)
	s.settle("kept for all", func() bool { _, ok := p.data.Pilot.Shapes[id]; return ok && p.shaping == nil })
	own := p.control(id + ".2")
	s.u.pilotTo(p, simulator.Pilot{On: true, Shapes: p.data.Pilot.Shapes})
	s.settle("the second has it", func() bool { own = p.control(id + ".2"); return own.Own && own.Shape != nil })
	p.shaping = s.u.newShapeForm(p, own)
	if !p.shaping.every.Value {
		t.Error("a shape given to all opens as one's own")
	}
}

// What several of a kind are called without saying which.
func TestAKindIsSaidWithoutItsNumber(t *testing.T) {
	s := newShell(t, 1400)
	for in, want := range map[string]string{
		"Fan {#}": "Fan", "Fan {#members}/{##}": "Fan", "Power on 1/0/{#}": "Power on 1/0/…", "Traffic of Fa0/{#}": "Traffic of Fa0/…", "Datastore {#} is there": "Datastore … is there",
		"Eth1/{#+48}, to spine {#}": "Eth1/…, to spine", "风扇 {#}": "风扇", "{#} 的流量": "… 的流量", "Air intake": "Air intake",
	} {
		if got := s.u.kindOf(nil, in); got != want {
			t.Errorf("%q is said %q, want %q", in, got, want)
		}
	}
}
