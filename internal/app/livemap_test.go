package app

import (
	"context"
	"strings"
	"testing"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/topology"
)

// A map's round over the wire: who answers, asked alone or with the walks of
// those that do, and a device that has stopped answering drawn with the links
// it had.
func TestAMapFollowsItsDevices(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	sw := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Name: "access-1"}).Target()
	router := simtest.Start(t, simulator.Device{Model: "cisco-isr-4331", Name: "edge-r1"}).Target()
	gone := "127.0.0.1:1"
	if err := life.ChangeTargets(func(b *TargetBook) error { return b.Add(gone, "", "", "") }); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	r, err := life.ReadMap(ctx, MapRound{Devices: []string{sw, router, gone}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Answers[sw] != "" || r.Answers[router] != "" || r.Answers[gone] == "" || len(r.Answers) != 3 || r.Walked || len(r.Seen) != 0 {
		t.Fatalf("asked alone: %+v", r)
	}
	walked := 0
	if r, err = life.ReadMap(ctx, MapRound{Devices: []string{sw, router, gone}, Links: true}, func(p TopologyProgress) { walked = p.Walked }); err != nil {
		t.Fatal(err)
	}
	if walked != 2 || len(r.Seen) != 2 || len(r.Warnings) != 0 {
		t.Fatalf("walked %d, saw %d, %q", walked, len(r.Seen), r.Warnings)
	}
	live, _ := topology.Draw(r.Seen)
	for i := range r.Seen {
		r.Seen[i].Silent = r.Seen[i].Address == router
	}
	g, _ := topology.Draw(append(r.Seen, topology.Sighting{Address: gone, Silent: true}))
	if len(g.Nodes) != len(live.Nodes)+1 || len(g.Links) != len(live.Links) {
		t.Errorf("a silent device: %d nodes for %d, %d links for %d", len(g.Nodes), len(live.Nodes), len(g.Links), len(live.Links))
	}
	lost, kept := 0, 0
	for _, k := range g.Links {
		switch {
		case k.Lost && (k.A == "d:"+router || k.B == "d:"+router):
			lost++
		case k.Lost:
			t.Errorf("lost, and between two devices that answer: %+v", k)
		default:
			kept++
		}
	}
	if lost == 0 || kept == 0 {
		t.Errorf("%d links lost, %d kept", lost, kept)
	}

	stopped, stop := context.WithCancel(ctx)
	stop()
	if _, err := life.ReadMap(stopped, MapRound{Devices: []string{sw}, Links: true}, nil); err == nil {
		t.Error("a round given up gave an answer")
	}
}

// A trap is a device's whichever of its addresses it left from, and a reading
// is of the target as the list writes it.
func TestADevicesAlertsAreFoundUnderItsAddresses(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	journal := func(e events.Event) {
		t.Helper()
		e.TitleKey, e.Severity = "t", "minor"
		l.App.host.Journal(e)
	}
	trap := events.Event{Category: events.CategoryTrap, Kind: events.KindTrapReceived, OID: ".1.3.6.1.4.1.9.9.1", Ts: "2026-01-01T10:00:00Z"}
	trap.Source = "192.168.5.1"
	journal(trap)
	trap.Source, trap.Ts = "10.0.0.2", "2026-01-01T11:00:00Z"
	journal(trap)
	journal(events.Event{Category: events.CategoryThreshold, Kind: events.KindThresholdOpened, State: events.StateOpen,
		Source: "10.0.0.1:1161", CorrID: "c1", DedupKey: "d1", OID: "1.3.6.1.2.1.1.3.0", Ts: "2026-01-01T12:00:00Z"})

	devices := map[string][]string{
		"core":  {"10.0.0.1:1161", "10.0.0.1", "192.168.5.1"},
		"edge":  {"10.0.0.2"},
		"quiet": {"10.0.0.3"},
	}
	got, err := life.DeviceAlerts(devices)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["core"].Total != 2 || got["edge"].Total != 1 {
		t.Fatalf("alerts: %+v", got)
	}
	if n := got["core"].Newest; !strings.HasPrefix(n[0].Event.Kind, "threshold") || n[1].Event.Source != "192.168.5.1" {
		t.Errorf("the newest first: %+v", n)
	}

	// Up to what was read: the reading came after.
	if err := life.AcknowledgeDevice(devices["core"], "2026-01-01T11:30:00Z"); err != nil {
		t.Fatal(err)
	}
	if got, _ = life.DeviceAlerts(devices); got["core"].Total != 1 || got["edge"].Total != 1 {
		t.Errorf("after acknowledging what was read: %+v", got)
	}
	if err := life.AcknowledgeDevice(nil, "2027-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if got, _ = life.DeviceAlerts(devices); len(got) != 2 {
		t.Error("acknowledging nobody's alerts acknowledged everybody's")
	}
}
