package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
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
	// The ports of the links are known by their numbers, and can be asked.
	ports := map[string][]int{}
	for _, k := range live.Links {
		if device, own := strings.CutPrefix(k.A, "d:"); own {
			if k.AIndex == 0 {
				t.Errorf("%s has no number for %q", device, k.APort)
			}
			ports[device] = append(ports[device], k.AIndex)
		}
	}
	first, err := life.ReadPorts(ctx, ports, nil)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	ports[gone] = []int{1}
	second, err := life.ReadPorts(ctx, ports, first)
	if err != nil {
		t.Fatal(err)
	}
	busy := 0
	for _, device := range []string{sw, router} {
		if second[device] == nil {
			t.Fatalf("%s is not among those read", device)
		}
		for _, rate := range traffic.Between(first[device], second[device]) {
			if !rate.Counted() || rate.Speed <= 0 || rate.In.Bits == nil || rate.Name == "" {
				t.Errorf("%s: %+v", device, rate)
			} else if *rate.In.Bits > 0 {
				busy++
			}
		}
	}
	if len(ports) != 3 || len(second) != 2 || busy == 0 {
		t.Errorf("asked %v, read of %d devices, %d ports in use", ports, len(second), busy)
	}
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

// A device that names no neighbour is put on the port its switch has learnt it
// on, whichever VLAN of a Cisco switch that is in.
func TestADeviceWithoutNeighboursIsFoundInTheSwitchesTables(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	ctx := context.Background()
	const own = "00:c0:b7:12:34:56"
	sw := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Name: "access-1", Overrides: []simulator.Override{
		{OID: "1.3.6.1.2.1.17.4.3.1.1.0.192.183.18.52.86", Type: "OctetString", Value: own, Hex: true},
		{OID: "1.3.6.1.2.1.17.4.3.1.2.0.192.183.18.52.86", Type: "Integer", Value: "11"},
		{OID: "1.3.6.1.2.1.17.4.3.1.3.0.192.183.18.52.86", Type: "Integer", Value: "3"},
	}}).Target()

	// A station of the switch, on a port with nobody else and in another VLAN
	// than the first: the address of the second device.
	pm, err := life.MapPorts(sw, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var station, port string
	for _, p := range pm.Ports {
		if p.Neighbour == nil && len(p.Stations) == 1 && p.Stations[0].VLAN > 1 {
			station, port = p.Stations[0].MAC, p.Name
			break
		}
	}
	if station == "" {
		t.Fatal("the simulated switch has no station alone on a port")
	}
	mac := func(v string) []simulator.Override {
		return []simulator.Override{{OID: "1.3.6.1.2.1.2.2.1.6.2", Type: "OctetString", Value: v, Hex: true}}
	}
	ups := simtest.Start(t, simulator.Device{Model: "apc-smart-ups", Name: "ups-1", Overrides: mac(own)}).Target()
	nas := simtest.Start(t, simulator.Device{Model: "synology-nas", Name: "nas-1", Overrides: mac(station)}).Target()

	round := MapRound{Devices: []string{sw, ups, nas}, Links: true}
	r, err := life.ReadMap(ctx, round, nil)
	if err != nil || r.Tables {
		t.Fatalf("tables read without being asked for: %v, %v", r.Tables, err)
	}
	told := func(r MapReading) map[string]topology.Link {
		out := map[string]topology.Link{}
		g, _ := topology.Draw(r.Seen)
		for _, k := range g.Links {
			if k.Supposed {
				out[k.B] = k
			}
		}
		return out
	}
	if got := told(r); len(got) != 0 {
		t.Errorf("supposed before anything was read: %+v", got)
	}

	round.Tables = true
	reading := false
	if r, err = life.ReadMap(ctx, round, func(p TopologyProgress) { reading = reading || p.Tables }); err != nil || !r.Tables || !reading {
		t.Fatalf("tables %v, said %v: %v", r.Tables, reading, err)
	}
	got := told(r)
	if k := got["d:"+ups]; k.A != "d:"+sw || k.APort != "Fa0/11" {
		t.Errorf("the UPS: %+v", k)
	}
	if k := got["d:"+nas]; k.A != "d:"+sw || k.APort != port || k.BPort == "" || k.Others != 0 {
		t.Errorf("the NAS, on %s: %+v", port, k)
	}
	for _, s := range r.Seen {
		if (s.Stations > 0) != (s.Address == sw) {
			t.Errorf("%s has learnt %d addresses", s.Address, s.Stations)
		}
	}

	// Nothing is left to look for on a map whose devices are all joined.
	round.Devices = []string{sw}
	if r, err = life.ReadMap(ctx, round, nil); err != nil || r.Tables {
		t.Errorf("tables read for nobody: %v, %v", r.Tables, err)
	}
}
