package devicesheet

import (
	"slices"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// A question goes to the makes that may answer it: another's scalar is one more refusal
// for an SNMPv1 agent.
func TestWhoAsksTheMakerAlone(t *testing.T) {
	const synology, apc, printer = "1.3.6.1.4.1.6574.1.5.1.0", "1.3.6.1.4.1.318.1.1.1.1.1.1.0", "1.3.6.1.2.1.43.5.1.1.16.1"
	for of, want := range map[string][3]bool{
		"1.3.6.1.4.1.9.1.2068":    {false, false, true},
		"1.3.6.1.4.1.318.1.3.27":  {false, true, true},
		"1.3.6.1.4.1.3180.1":      {false, false, true},
		"1.3.6.1.4.1.8072.3.2.10": {true, true, true},
		"1.3.6.1.4.1.6574.1":      {true, false, true},
		"":                        {false, false, true},
	} {
		q := AsksWhoMore(Answer{Objects: map[string]gosnmp.SnmpPDU{sysObjectID: oid(of)}})
		for i, o := range []string{synology, apc, printer} {
			if slices.Contains(q.Objects, o) != want[i] {
				t.Errorf("%q asked %s: %v", of, o, !want[i])
			}
		}
	}
}

func TestReadWho(t *testing.T) {
	stack := [][]Row{{
		row(entity, "1", map[int]any{2: "Stack", 5: 11, 13: ""}),
		row(entity, "1000", map[int]any{2: "Chassis 1", 5: 3, 12: "Acme", 13: "X-48"}),
		row(entity, "2000", map[int]any{2: "Chassis 2", 5: 3, 13: "X-24"}),
	}}
	ticks := func(d time.Duration) gosnmp.SnmpPDU {
		return gosnmp.SnmpPDU{Type: gosnmp.TimeTicks, Value: uint32(d / (10 * time.Millisecond))}
	}
	for name, c := range map[string]struct {
		a    Answer
		want Who
	}{
		"nothing": {Answer{}, Who{}},
		"a stack of switches": {
			Answer{Objects: objects(map[string]any{sysName: "sw", sysServices: 6, bridgePorts: 52, sysUpTime: ticks(time.Hour)}), Tables: stack},
			Who{Name: "sw", Kind: "switch", Model: "X-48", Vendor: "Acme", Up: time.Hour}},
		"a machine that is up for longer than its agent": {
			Answer{Objects: objects(map[string]any{sysServices: 76, ipForwarding: 2, sysUpTime: ticks(time.Minute), hostUptime: ticks(48 * time.Hour)})},
			Who{Kind: "host", Up: 48 * time.Hour}},
		"a printer":              {Answer{Objects: objects(map[string]any{sysServices: 72, printerOf: 3})}, Who{Kind: "printer"}},
		"a ups":                  {Answer{Objects: objects(map[string]any{upsOf: "Maker"})}, Who{Kind: "ups"}},
		"a router with a ups in": {Answer{Objects: objects(map[string]any{sysServices: 78, ipForwarding: 1, upsOf: "Maker"})}, Who{Kind: "router"}},
	} {
		if got := ReadWho(c.a); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	a := Answer{At: time.Now(), Objects: objects(map[string]any{sysName: "a"})}
	b := a.Add(Answer{Objects: objects(map[string]any{sysServices: 6}), Tables: stack})
	if len(a.Objects) != 1 || len(b.Objects) != 2 || len(b.Tables) != 1 || !b.At.Equal(a.At) {
		t.Errorf("together: %+v", b)
	}
}
