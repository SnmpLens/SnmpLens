package app

import (
	"context"
	"testing"
	"time"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/traffic"
)

// The traffic of a switch, read twice: its ports by name with their speed, what
// goes through one that carries something, and nothing through one that is down.
// What "Keep watching" would poll then gives the same figures.
func TestTheTrafficOfASwitch(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Name: "sw"})
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	device := d.Target()
	saveSettings(t, l.App, map[string]any{"targets": device})

	first, err := life.ReadTraffic(context.Background(), device, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	second, err := life.ReadTraffic(context.Background(), device, first)
	if err != nil {
		t.Fatal(err)
	}
	rates := traffic.Between(first, second)
	if len(rates) < 26 || second.More {
		t.Fatalf("%d ports, more %v", len(rates), second.More)
	}
	var busy *traffic.Rate
	for i, r := range rates {
		if r.Name == "" || r.TooFast {
			t.Errorf("port %d: %+v", r.Index, r)
		}
		if r.Up && r.In.Use != nil && *r.In.Use > 0 && busy == nil {
			busy = &rates[i]
		}
		if !r.Up && r.In.Bits != nil && *r.In.Bits > 0 {
			t.Errorf("%s is down and receives %v bit/s", r.Name, *r.In.Bits)
		}
	}
	if busy == nil {
		t.Fatal("no port that is up receives anything")
	}
	if !busy.Wide || busy.Speed <= 0 || *busy.In.Use > 100 || busy.In.Errors == nil || busy.Out.Bits == nil {
		t.Errorf("%+v", busy)
	}

	limit := 90.0
	var calcs []calc.Value
	for _, src := range []string{busy.UseFormula(false), busy.UseFormula(true), busy.ErrorsFormula(false)} {
		calcs = append(calcs, calc.Value{Key: calc.Key(src, ""), Name: "x", Formula: src, Unit: "%"})
	}
	started, err := life.StartPolling(PollForm{Calcs: calcs, Targets: []string{device}, IntervalMs: 1000,
		Thresholds: map[string]*storage.Thresholds{calcs[0].Key: {Max: &limit, AlertEnabled: true}}})
	if err != nil || len(started.IDs) != 1 || len(started.NotStarted) > 0 {
		t.Fatalf("%+v, %v", started, err)
	}
	got := map[string]float64{}
	l.await(t, started.IDs[0], 10*time.Second, func(points []monitor.Point) bool {
		for _, p := range points {
			if p.Error != "" {
				t.Fatalf("%s: %s", p.OID, p.Error)
			}
			if p.Value != nil {
				got[p.OID] = *p.Value
			}
		}
		return len(got) == len(calcs)
	})
	if use := got[calcs[0].Key]; use <= 0 || use > 100 {
		t.Errorf("the session says the port uses %v %% of its speed, the view %v", use, *busy.In.Use)
	}
}
