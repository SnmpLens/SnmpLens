package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

// remember writes what the devices of a campus said as a window does, with what some layers add.
func (c campus) remember(t *testing.T, said map[string]LayerReading) {
	t.Helper()
	doc := map[string]MapSeen{}
	for _, s := range c.seen {
		m := MapSeen{Sighting: s, At: time.Now()}
		m.Hears(said[s.Address])
		doc[s.Address] = m
	}
	raw, err := json.Marshal(doc)
	if err == nil {
		err = c.life.a.documents().save(mapSeenKey, "", string(raw))
	}
	if err != nil {
		t.Fatal(err)
	}
}

// A network as it is made and read: what one of its switches cuts off is what hangs from it,
// the same whether its devices answer or not, and a maintenance of it knows the ports that go
// down with it.
func TestWhatStopsInASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 90, Sites: 3, VPN: true}, "cisco-catalyst-9300", "cisco-catalyst-24", "cisco-catalyst-48", "aruba-2930f-24", "fortigate-60f", "cisco-isr-4331", "ip-phone", "unifi-ap")
	ctx := context.Background()
	if o, err := c.life.Outage(ctx, c.devices[:1]); err != nil || o.Mapped || o.Sure() || len(o.Cut)+len(o.Stopped) != 0 {
		t.Fatalf("with no map: %+v, %v", o, err)
	}
	c.remember(t, nil)

	// Any switch with something behind it.
	cuts := topology.CutsOf(&c.graph)
	tried := 0
	for i, s := range c.seen {
		behind := cuts.Without(c.at[i])
		if s.Kind != "switch" || len(behind) == 0 {
			continue
		}
		tried++
		o, err := c.life.Outage(ctx, []string{s.Address})
		if err != nil || len(o.Stopped) != 1 || o.Stopped[0].Name != s.Name || o.At.IsZero() || !o.Mapped {
			t.Fatalf("%s: %+v, %v", s.Name, o, err)
		}
		var got, want []string
		for _, d := range o.Cut {
			got = append(got, d.Name)
		}
		for _, id := range behind {
			want = append(want, c.name[id])
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s cuts off %q, want %q", s.Name, got, want)
		}
		// Each neighbour of it that is a target has the port that leads to it, by its number.
		near := map[string]bool{}
		for _, l := range c.graph.Links {
			for _, e := range [][3]any{{l.A, l.B, l.BIndex}, {l.B, l.A, l.AIndex}} {
				if e[0] == c.at[i] && e[2].(int) > 0 {
					near[fmt.Sprint(c.name[e[1].(string)], " ", e[2])] = true
				}
			}
		}
		for _, n := range o.Near {
			at := slices.IndexFunc(c.seen, func(s topology.Sighting) bool { return s.Address == n.Address })
			for _, port := range n.Ports {
				delete(near, fmt.Sprint(c.seen[at].Name, " ", port))
			}
		}
		if len(near) > 0 || len(o.Near) == 0 {
			t.Errorf("%s: no port for %q among %+v", s.Name, slices.Sorted(maps.Keys(near)), o.Near)
		}
	}
	if tried < 3 {
		t.Errorf("%d switches were tried", tried)
	}
	// Some of those cables work as one, and what they make has a number of its own.
	if !slices.ContainsFunc(c.seen, func(s topology.Sighting) bool { return len(s.Over) > 0 }) {
		t.Error("no aggregate was read")
	}

	// Sites that only a tunnel joins are apart until somebody has read the tunnels.
	gate := c.seen[slices.IndexFunc(c.seen, func(s topology.Sighting) bool { return s.Kind == "switch" })].Address
	before, err := c.life.Outage(ctx, []string{gate})
	if err != nil || before.Apart == 0 || before.Sure() {
		t.Errorf("before the tunnels are read: %+v, %v", before, err)
	}
	said, err := c.life.ReadLayers(ctx, askLayers(layers.VPN, c.devices...), nil)
	if err != nil {
		t.Fatal(err)
	}
	c.remember(t, said)
	if after, err := c.life.Outage(ctx, []string{gate}); err != nil || after.Apart != 0 || !after.Sure() {
		t.Errorf("after: %d apart, %+v, %v", after.Apart, after.Unknown, err)
	}

	// What is kept of a maintenance.
	o, err := c.life.Outage(ctx, []string{gate})
	if err != nil {
		t.Fatal(err)
	}
	w := maintenance.Window{Reason: "new firmware", Start: time.Now(), End: time.Now().Add(time.Hour), Devices: []maintenance.Device{{Address: gate}}}
	for _, d := range o.Cut {
		for _, a := range d.Addresses {
			w.Devices = append(w.Devices, maintenance.Device{Address: a, Why: maintenance.Cut})
		}
	}
	if w, err = c.life.SaveMaintenance(w); err != nil {
		t.Fatal(err)
	}
	if len(w.Near) != len(o.Near) || len(w.Near[0].Senders) == 0 {
		t.Errorf("beside it: %+v, and not %+v", w.Near, o.Near)
	}
	page, err := c.life.Maintenances(maintenance.Filter{})
	if err != nil || len(page.Now) != 1 || len(page.Now[0].Near) != len(o.Near) || len(maintenance.Worked(page.Now[0].Devices)) != 1 {
		t.Errorf("%+v, %v", page.Now, err)
	}
}

// A target that never answered is known by what its neighbours say of it.
func TestATargetThatNeverAnsweredIsCutOffToo(t *testing.T) {
	l := newLiveApp(t)
	saveSettings(t, l.App, map[string]any{"targets": "10.0.0.1 # Floor\n10.0.0.2 # Camera"})
	c := campus{life: &Lifecycle{a: l.App}, seen: []topology.Sighting{{Address: "10.0.0.1", Name: "floor", Kind: "switch", Neighbours: []topology.Heard{
		{On: "3", Neighbour: portmap.Neighbour{Name: "cam", Address: "10.0.0.2", Protocol: "lldp"}},
		{On: "4", Neighbour: portmap.Neighbour{Name: "phone", Address: "10.0.0.3", Protocol: "lldp"}},
		{On: "1", Neighbour: portmap.Neighbour{Name: "core", Address: "10.0.0.9", Protocol: "lldp"}},
	}}, {Address: "10.0.0.9", Name: "core", Kind: "switch", Neighbours: []topology.Heard{{On: "7", Neighbour: portmap.Neighbour{Name: "server", Address: "10.0.0.8", Protocol: "lldp"}}}}}}
	c.remember(t, nil)
	o, err := c.life.Outage(t.Context(), []string{"10.0.0.1"})
	if err != nil || len(o.Cut) != 2 || o.Cut[0].Name != "Camera" || !slices.Equal(o.Cut[0].Addresses, []string{"10.0.0.2"}) || len(o.Cut[1].Addresses) != 0 {
		t.Errorf("%+v, %v", o, err)
	}
}

// With no map, a maintenance is what it was before there was any.
func TestAMaintenanceWithNoMap(t *testing.T) {
	l := newLiveApp(t)
	saveSettings(t, l.App, map[string]any{"targets": "10.0.0.1\n10.0.0.2"})
	life := &Lifecycle{a: l.App}
	w, err := life.SaveMaintenance(maintenance.Window{Reason: "x", Start: time.Now(), End: time.Now().Add(time.Hour), Devices: []maintenance.Device{{Address: "10.0.0.1"}}})
	if err != nil || len(w.Near) != 0 || len(w.Devices) != 1 || !slices.Equal(w.Devices[0].Senders, []string{"10.0.0.1"}) {
		t.Errorf("%+v, %v", w, err)
	}
}
