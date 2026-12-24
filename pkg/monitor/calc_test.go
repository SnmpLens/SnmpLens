package monitor

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
)

const (
	inOctets = "1.3.6.1.2.1.2.2.1.10.3"
	speed    = "1.3.6.1.2.1.31.1.1.1.15.3"
	uptime   = "1.3.6.1.2.1.1.3.0"
)

func computed(t *testing.T, name, src string) Calc {
	t.Helper()
	f, err := calc.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return Calc{Key: calc.Key(src, ""), Name: name, Formula: f}
}

// calcRig is a session polled by hand, ten seconds a round, over a device
// whose answers the test writes.
type calcRig struct {
	t      *testing.T
	s      *Scheduler
	spec   SessionSpec
	last   map[string]lastSample
	now    time.Time
	answer map[string]Reading
	asked  []string
	stored []Point
	events []events.Event
}

func newCalcRig(t *testing.T, spec SessionSpec) *calcRig {
	r := &calcRig{t: t, s: NewScheduler(), spec: spec, last: map[string]lastSample{},
		now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC), answer: map[string]Reading{}}
	r.spec.ID, r.spec.Name, r.spec.Targets = "s1", "uplink", []string{"sw"}
	r.spec.Fetch = func(_ context.Context, oids, targets []string) []Reading {
		r.asked = oids
		var out []Reading
		for _, target := range targets {
			for _, oid := range oids {
				a := r.answer[oid]
				a.Target, a.OID = target, oid
				out = append(out, a)
			}
		}
		return out
	}
	e := NewEvaluator()
	e.Record = func(ev events.Event, _ string) error { r.events = append(r.events, ev); return nil }
	r.s.Persist = func(p []Point) { r.stored = append(r.stored, p...) }
	r.s.Evaluate = e.Ingest
	r.s.Now = func() time.Time { return r.now }
	return r
}

func (r *calcRig) round() ([]Point, cycleStat) {
	r.stored = nil
	stat := r.s.tick(context.Background(), r.spec, r.last)
	r.now = r.now.Add(10 * time.Second)
	return r.stored, stat
}

func counter(v float64) Reading {
	return Reading{Value: f64(v), SnmpType: "Counter32", ResponseTimeMs: 4}
}
func gauge(v float64) Reading { return Reading{Value: f64(v), SnmpType: "Gauge32", ResponseTimeMs: 2} }

const usage = "rate(" + inOctets + ") * 8 / (" + speed + " * 1000000) * 100"

func TestAComputedValueIsAReadingOfItsOwn(t *testing.T) {
	c := computed(t, "Gi3 in", usage)
	r := newCalcRig(t, SessionSpec{OIDs: []string{"." + speed}, Calcs: []Calc{c},
		Thresholds: map[string]*Threshold{c.Key: {Max: f64(90), AlertEnabled: true}}})

	r.answer["."+speed], r.answer[inOctets] = gauge(100), counter(math.MaxUint32-1e6)
	points, _ := r.round()
	if !slices.Equal(r.asked, []string{"." + speed, inOctets}) {
		t.Fatalf("polled %v", r.asked)
	}
	// The counter is what the formula reads: it is not shown, and the value
	// has no rate to be made of yet.
	if len(points) != 1 || points[0].OID != "."+speed {
		t.Fatalf("the first round stored %+v", points)
	}

	// Through the wrap: 12.5 MB in 10 s is 10 Mbit/s, 10 % of 100.
	r.answer[inOctets] = counter(11.5e6 - 1)
	points, _ = r.round()
	if len(points) != 2 || points[1].OID != c.Key || points[1].Value == nil || math.Abs(*points[1].Value-10) > 1e-6 ||
		points[1].SnmpType != calc.Type || points[1].Error != "" || points[1].ResponseTimeMs != 4 || points[1].Delta != nil || points[1].Rate != nil {
		t.Fatalf("the second round stored %+v", points)
	}
	if len(r.events) != 0 {
		t.Fatalf("raised %+v", r.events)
	}

	r.answer[inOctets] = counter(11.5e6 - 1 + 118.75e6)
	if points, _ = r.round(); math.Abs(*points[1].Value-95) > 1e-6 {
		t.Fatalf("stored %+v", points[1])
	}
	if len(r.events) != 1 || r.events[0].OID != c.Key || r.events[0].Params["oid"] != "Gi3 in" ||
		!strings.HasPrefix(r.events[0].Summary, "Gi3 in on sw is above 90") {
		t.Fatalf("raised %+v", r.events)
	}
	r.round()
	if len(r.events) != 2 || r.events[1].Kind != events.KindThresholdResolved || !strings.HasPrefix(r.events[1].Summary, "Gi3 in on sw") {
		t.Fatalf("raised %+v", r.events)
	}
}

// Whether a device answers is judged on what it was asked. A formula with
// nothing to say takes no device down, and one working from nothing brings
// none back up.
func TestAComputedValueSaysNothingOfTheDevice(t *testing.T) {
	c := computed(t, "in", usage)
	r := newCalcRig(t, SessionSpec{Calcs: []Calc{c}})
	r.answer[inOctets], r.answer[speed] = counter(0), gauge(0)
	r.round()
	points, stat := r.round()
	if len(points) != 1 || points[0].Error != calc.DividesByZero || points[0].Value != nil {
		t.Fatalf("stored %+v", points)
	}
	if stat.readings != 2 || stat.failed != 0 || len(r.events) != 0 {
		t.Fatalf("a formula counted as a reading: %+v, %+v", stat, r.events)
	}

	r.answer[inOctets], r.answer[speed] = Reading{Error: "request timeout"}, Reading{Error: "request timeout"}
	points, stat = r.round()
	if len(points) != 1 || points[0].Error != inOctets+": request timeout" || stat.failed != 2 {
		t.Fatalf("stored %+v, %+v", points, stat)
	}
	r.round()
	if len(r.events) != 1 || r.events[0].Kind != events.KindReachabilityDown || r.events[0].Params["error"] != "request timeout" {
		t.Fatalf("raised %+v", r.events)
	}
	// Back, with nothing to compute from yet: up all the same, and nothing stored.
	r.answer[inOctets], r.answer[speed] = counter(5), gauge(100)
	if points, _ = r.round(); len(points) != 0 || len(r.events) != 2 || r.events[1].Kind != events.KindReachabilityUp {
		t.Fatalf("stored %+v, raised %+v", points, r.events)
	}
	if points, _ = r.round(); len(points) != 1 || points[0].Value == nil || *points[0].Value != 0 {
		t.Fatalf("stored %+v", points)
	}
}

// Each target is worked out from its own readings.
func TestEachTargetIsComputedApart(t *testing.T) {
	c := computed(t, "", "("+uptime+" + 1) * 2")
	s := NewScheduler()
	var got []Point
	s.Persist = func(p []Point) { got = p }
	s.tick(context.Background(), SessionSpec{ID: "s", Targets: []string{"a", "b", "c"}, Calcs: []Calc{c},
		Fetch: func(_ context.Context, oids, targets []string) []Reading {
			return []Reading{{Target: "b", OID: uptime, Value: f64(2)}, {Target: "a", OID: uptime, Value: f64(1)}, {Target: "c", OID: uptime}}
		}}, map[string]lastSample{})
	if len(got) != 3 || got[0].Target != "b" || *got[0].Value != 6 || got[1].Target != "a" || *got[1].Value != 4 || got[2].Error != uptime+" is not a number" {
		t.Fatalf("stored %+v", got)
	}
}

// A session may hold computed values alone.
func TestASessionOfComputedValuesRuns(t *testing.T) {
	c := &collector{}
	s := NewScheduler()
	s.Persist = c.persist
	s.Start(SessionSpec{ID: "s1", Targets: []string{"a"}, Interval: 20 * time.Millisecond, Fetch: counterFetch(10),
		Calcs: []Calc{computed(t, "", "delta("+uptime+") / 2")}})
	defer s.StopAll()
	waitFor(t, func() bool { p, _, _ := c.snapshot(); return len(p) >= 2 }, "two computed values")
	if points, _, _ := c.snapshot(); *points[0].Value != 5 {
		t.Errorf("stored %+v", points[0])
	}
}
