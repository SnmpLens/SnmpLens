package native

import (
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
)

const hcIn1 = "1.3.6.1.2.1.31.1.1.1.6.1"

// The share of a port's speed in use, as a session keeps it.
var inUse = calc.Value{Key: calc.Key("rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8", "1"), Name: "Gi0/1 Inbound use",
	Formula: "rate(" + hcIn1 + ") * 8 / 1000000000 * 100", Unit: "%"}

// computed is a reading of it: its value, or why it has none.
func computed(at time.Time, v *float64, err string) point {
	return point{at: at, target: "10.0.0.1", typ: calc.Type, value: v, err: err, latency: 12}
}

// A computed value is drawn beside the counter it comes from, under its own
// name and in its own unit, and is its value whatever reading the card shows:
// put on its rate, as a session with a counter is, it has none to show.
func TestAComputedValueIsDrawnAsItsValueInEveryMode(t *testing.T) {
	s := openMonitor(t)
	now := time.Now()
	limit := 90.0
	sess := storage.Session{ID: "w", OID: hcIn1, Calcs: []calc.Value{inUse}, Targets: []string{"10.0.0.1"}, IntervalMs: 5000,
		Thresholds: map[string]*storage.Thresholds{inUse.Key: {Max: &limit, AlertEnabled: true}}}
	byOID := map[string][]point{
		hcIn1: {{at: now.Add(-5 * time.Second), target: "10.0.0.1", typ: "Counter64", value: ptr(1e9)},
			{at: now, target: "10.0.0.1", typ: "Counter64", value: ptr(1.6e9), delta: ptr(6e8), rate: ptr(1.2e8)}},
		inUse.Key: {computed(now, ptr(96), "")},
	}
	showSessions(s, []storage.Session{sess}, nil, map[string]map[string][]point{"w": byOID})
	c := s.u.monitor.cards["w"]
	if c.mode.Selected != modeRate {
		t.Fatalf("a session with a counter is on mode %d, not its rate", c.mode.Selected)
	}
	for _, mode := range []int{modeRaw, modeDelta, modeRate} {
		c.mode.Selected = mode
		rows := s.u.tilesOf(sess, c, byOID, sess.Series(), false)[0].rows
		if len(rows) != 2 {
			t.Fatalf("mode %d: %d rows", mode, len(rows))
		}
		r := rows[1]
		if got := statText("last", r.stats.values["last"], r.format); r.name != inUse.Name || got != "96.0 %" || !r.outOfBand || r.failing {
			t.Errorf("mode %d: %q %q, out of its band %v, failing %v", mode, r.name, got, r.outOfBand, r.failing)
		}
		ch := s.u.separateChart(sess, c, byOID, inUse.Key, mode, true)
		if ch.unit != "%" || len(ch.spec.bands) != 1 || *ch.lines[0].points[0].v != 96 {
			t.Errorf("mode %d: unit %q, %d bands, %+v", mode, ch.unit, len(ch.spec.bands), ch.lines)
		}
	}
	c.mode.Selected = modeLatency
	if ch := s.u.separateChart(sess, c, byOID, inUse.Key, modeLatency, true); ch.unit != "ms" || *ch.lines[0].points[0].v != 12 || len(ch.spec.bands) != 0 {
		t.Errorf("its response time: %q %+v", ch.unit, ch.lines)
	}
	if tip := s.u.shownIn(sess, inUse.Key).tip; !strings.HasPrefix(tip, "rate(") || strings.Contains(tip, "calc:") {
		t.Errorf("under the pointer: %q", tip)
	}
	s.frame()
}

// A port with no speed has no share of it: that is a dash, and neither a
// failure nor an outage. A counter that did not answer is one.
func TestAValueTheDeviceHasNotGotIsNoFailure(t *testing.T) {
	now := time.Now()
	none, lost := computed(now, nil, calc.DividesByZero), computed(now, nil, hcIn1+": request timeout")
	if none.failed() || !lost.failed() {
		t.Errorf("no such value failed: %v; no answer failed: %v", none.failed(), lost.failed())
	}
	if e := statsOf([]point{none, lost}, modeRaw).values["errors"]; *e != 1 {
		t.Errorf("%v failures of one", *e)
	}
	if out := outagesOf([]point{none}); len(out) != 0 {
		t.Errorf("a port with no speed is an outage: %v", out)
	}
	for _, c := range []struct {
		p    point
		word string
		kind kit.State
	}{
		{none, "—", kit.StateUnknown},
		{lost, "request timeout", kit.StateFailed},
		{computed(now, ptr(0.042), ""), "0.04 %", kit.StateValue},
		{computed(now, ptr(42), ""), "42.0 %", kit.StateValue},
		{computed(now, ptr(97.5), ""), "97.5 %", kit.StateBad},
	} {
		limit := 90.0
		word, kind := cellOf(&c.p, preset.Widget{Kind: preset.KindGrid, Unit: "%"}, &storage.Thresholds{Max: &limit, AlertEnabled: true}, nil)
		if word != c.word || kind != c.kind {
			t.Errorf("%+v is %q %v, want %q %v", c.p, word, kind, c.word, c.kind)
		}
	}
	// A state keeps the word its author gave it.
	up := point{at: now, value: ptr(1), typ: "Integer"}
	if word, kind := cellOf(&up, preset.Widget{Kind: preset.KindGrid, Labels: map[string]string{"1": "up"}}, nil, nil); word != "up" || kind != kit.StateGood {
		t.Errorf("a port that is up is %q %v", word, kind)
	}
}

func TestAFigureIsWrittenInItsUnit(t *testing.T) {
	for _, c := range []struct {
		unit string
		v    float64
		want string
	}{
		{"bit/s", 1.25e9, "1.2 Gbit/s"}, {"bit/s", 0, "0 bit/s"}, {"%", 0.004, "0.00 %"}, {"%", 12, "12.0 %"},
		{"B", 1536, "1.5 KiB"}, {"GB", 12.34, "12.3 GB"}, {"€", 2e6, "2000000 €"}, {"", 12345, "12.35 k"}, {"", 3, "3"},
	} {
		if got := inUnit(c.unit)(c.v); got != c.want {
			t.Errorf("%v in %q is %q, want %q", c.v, c.unit, got, c.want)
		}
	}
}

// An event about a computed value has a key where another has an OID.
func TestAnEventNamesTheComputedValue(t *testing.T) {
	s := openMonitor(t)
	e := events.Event{OID: inUse.Key, Params: map[string]any{"oid": inUse.Name}}
	if got := s.u.eventOID(e).name; got != inUse.Name {
		t.Errorf("the event is about %q", got)
	}
	if got := s.u.eventOID(events.Event{OID: "1.3.6.1.4.1.99999.1"}).name; got != "1.3.6.1.4.1.99999.1" {
		t.Errorf("an unknown OID is %q", got)
	}
}
