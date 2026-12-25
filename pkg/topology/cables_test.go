package topology

import (
	"testing"

	"SnmpLens/pkg/layers"
)

func cabled(a, b layers.Port, others ...layers.Port) *Cable {
	g := Graph{Links: []Link{{A: "a", B: "b", APort: a.Name, BPort: b.Name}}}
	said := map[string]*layers.Ports{"a": {Ports: []layers.Port{a}}, "b": {Ports: []layers.Port{b}}}
	for _, o := range others {
		said["a"].Ports = append(said["a"].Ports, o)
	}
	AddCables(&g, said)
	return g.Links[0].Cable
}

// What is said by one end stands for the other, and two ends that do not say the
// same are told by what it means.
func TestWhatACableIs(t *testing.T) {
	gi := func(name string, mbps int, m layers.Medium, d layers.Duplex) layers.Port {
		return layers.Port{Index: 1, Name: name, Mbps: mbps, Medium: m, Duplex: d}
	}
	for what, c := range map[string]struct {
		a, b   layers.Port
		mbps   int
		medium layers.Medium
		faults Faults
		bad    bool
	}{
		"both say the same":            {gi("Te1/1/1", 10_000, layers.Fibre, layers.Full), gi("25", 10_000, layers.Fibre, layers.Full), 10_000, layers.Fibre, 0, false},
		"one says the medium":          {gi("Gi0/1", 1000, "", ""), gi("ge-0/0/1", 1000, layers.Copper, layers.Full), 1000, layers.Copper, 0, false},
		"one does not say the speed":   {gi("Gi0/1", 0, "", ""), gi("eth0", 1000, "", ""), 1000, "", 0, false},
		"half to full":                 {gi("Fa0/1", 100, layers.Copper, layers.Half), gi("eth0", 100, "", layers.Full), 100, layers.Copper, DuplexDiffers, true},
		"half, and nobody contradicts": {gi("Fa0/1", 10, layers.Copper, layers.Half), gi("eth0", 10, "", ""), 10, layers.Copper, HalfDuplex, true},
		"a pair of wires that broke":   {gi("Gi0/1", 100, layers.Copper, layers.Full), gi("GigabitEthernet1/0/7", 100, layers.Copper, layers.Full), 100, layers.Copper, Slow, true},
		"a telephone at 100":           {gi("Gi0/1", 100, layers.Copper, layers.Full), gi("eth0", 100, "", layers.Full), 100, layers.Copper, 0, false},
		"something is between them":    {gi("Te1/1/1", 10_000, layers.Fibre, ""), gi("Gi0/1", 1000, layers.Copper, ""), 1000, "", SpeedsDiffer, false},
	} {
		got := cabled(c.a, c.b)
		if got == nil || got.Mbps != c.mbps || got.Medium != c.medium || got.Faults != c.faults || got.Faults.Bad() != c.bad || got.Bundle != nil {
			t.Errorf("%s: %+v", what, got)
		}
	}
}

// A port is found by its ifIndex, or by its name however it is written; one end
// that says nothing leaves the other's word, and two leave none.
func TestTheEndsOfACableAreFound(t *testing.T) {
	said := map[string]*layers.Ports{"a": {Ports: []layers.Port{{Index: 7, Name: "GigabitEthernet1/0/7", Mbps: 1000}}}}
	g := Graph{Links: []Link{{A: "a", B: "b", APort: "Gi1/0/7"}, {A: "b", B: "a", BIndex: 7}, {A: "a", B: "b", APort: "Gi1/0/8"}, {A: "b", B: "c"}}}
	AddCables(&g, said)
	if c := g.Links[0].Cable; c == nil || c.AtA == nil || c.AtB != nil || c.Mbps != 1000 {
		t.Errorf("by its name: %+v", c)
	}
	if c := g.Links[1].Cable; c == nil || c.AtB == nil || c.AtA != nil {
		t.Errorf("by its index: %+v", c)
	}
	if g.Links[2].Cable != nil || g.Links[3].Cable != nil {
		t.Errorf("nobody said: %+v, %+v", g.Links[2].Cable, g.Links[3].Cable)
	}
}

// An aggregate is judged by all of its ports, those with no cable on the map
// included, and by whether the other end has one too.
func TestAnAggregateIsJudgedWhole(t *testing.T) {
	in := func(i int, name string, whole int, down bool) layers.Port {
		p := layers.Port{Index: i, Name: name, Mbps: 10_000, Down: down, Into: whole}
		if whole != 0 {
			p.IntoAs = "Po1"
		}
		return p
	}
	c := cabled(in(1, "Te1", 100, false), in(1, "25", 200, false), in(2, "Te2", 100, true))
	if n := c.Bundle; n == nil || n.Ports != 2 || n.Up != 1 || n.Mbps != 10_000 || c.Faults != BundleShort || n.AtA != "Po1" || n.AtB != "Po1" {
		t.Errorf("one of its ports is down: %+v, %+v", c, c.Bundle)
	}
	// The other end has aggregates, and this port is in none of them.
	g := Graph{Links: []Link{{A: "a", B: "b", APort: "Te1", BPort: "25"}}}
	said := map[string]*layers.Ports{
		"a": {Ports: []layers.Port{in(1, "Te1", 100, false), in(2, "Te2", 100, false)}},
		"b": {Ports: []layers.Port{in(1, "25", 0, false), in(2, "26", 300, false), in(3, "27", 300, false)}},
	}
	AddCables(&g, said)
	if c := g.Links[0].Cable; !c.Bundle.OneSided || c.Faults != BundleOneSided {
		t.Errorf("one end alone: %+v, %+v", c, c.Bundle)
	}
	// One that has none may have no table that says it: it is not accused.
	said["b"] = &layers.Ports{Ports: []layers.Port{in(1, "25", 0, false)}}
	AddCables(&g, said)
	if c := g.Links[0].Cable; c.Bundle.OneSided || c.Faults != 0 {
		t.Errorf("one end does not say: %+v, %+v", c, c.Bundle)
	}
}
