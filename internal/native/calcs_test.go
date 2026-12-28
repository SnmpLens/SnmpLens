package native

import (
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

// A port with no speed has no share of it: that is a dash, and no
// failure. A counter that did not answer is one.
func TestAValueTheDeviceHasNotGotIsNoFailure(t *testing.T) {
	now := time.Now()
	none, lost := computed(now, nil, calc.DividesByZero), computed(now, nil, hcIn1+": request timeout")
	if none.failed() || !lost.failed() {
		t.Errorf("no such value failed: %v; no answer failed: %v", none.failed(), lost.failed())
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
