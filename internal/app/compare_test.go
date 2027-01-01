package app

import (
	"testing"

	"SnmpLens/pkg/topology"
)

// A network drawn as it was made is found as it was drawn, every device and every cable of it
// read over the wire; and what is drawn otherwise is what is said, and nothing else.
func TestAPlanBesideASimulatedNetwork(t *testing.T) {
	c := newCampus(t, SimulatedNetworkSpec{Devices: 90, Sites: 3}, "cisco-catalyst-9300", "cisco-catalyst-24", "cisco-catalyst-48", "aruba-2930f-24", "fortigate-60f",
		"cisco-isr-4331", "ip-phone", "unifi-ap")
	net := topology.Remember(c.seen, nil)
	is := map[string]bool{}
	for _, a := range c.devices {
		is[a] = true
	}
	// The plan is what was made on the bench, and not what was read of it.
	p := &Plan{}
	at := map[string]string{}
	for _, d := range c.life.a.ListSimulatedDevices() {
		if a := SimulatedTargetOf(d); is[a] {
			at[d.ID] = a
			p.Devices = append(p.Devices, PlanDevice{ID: d.ID, Target: a, Name: d.Name})
		}
	}
	for _, l := range c.life.a.ListSimulatorLinks() {
		if at[l.A.Device] != "" && at[l.B.Device] != "" {
			p.Cables = append(p.Cables, PlanCable{ID: l.ID, A: l.A.Device, APort: l.A.Port, B: l.B.Device, BPort: l.B.Port})
		}
	}
	if len(p.Devices) < 30 || len(p.Cables) < 30 {
		t.Fatalf("%d devices, %d cables", len(p.Devices), len(p.Cables))
	}
	quiet := 0
	b := net.Compare(p.Wanted())
	for i, d := range b.Devices {
		if d.State != topology.BuiltThere || d.Elsewhere+d.Name+d.Kind != "" {
			t.Errorf("%+v: %+v", p.Devices[i], d)
		}
	}
	for i, cable := range b.Cables {
		if cable.State == topology.CableUnknown {
			quiet++ // a device that says nothing of its neighbours
		} else if cable.State != topology.CableAsDrawn {
			t.Errorf("%+v: %+v", p.Cables[i], cable)
		}
	}
	if len(b.Extra) > 0 || quiet > len(p.Cables)/2 {
		t.Errorf("%d cables nobody drew, %d of %d nobody can tell of", len(b.Extra), quiet, len(p.Cables))
	}

	// One is drawn in another port, one is forgotten.
	wrong, forgotten := -1, -1
	for i := range b.Cables {
		if b.Cables[i].State != topology.CableAsDrawn || b.Cables[i].Supposed {
			continue
		}
		if wrong < 0 {
			wrong = i
		} else {
			forgotten = i
			break
		}
	}
	left := p.Cables[forgotten]
	p.Cables[wrong].APort = "Gi9/9/99"
	p.Cables = append(p.Cables[:forgotten], p.Cables[forgotten+1:]...)
	was := b
	b = net.Compare(p.Wanted())
	if got := b.Cables[wrong]; got.State != topology.CableOtherPorts || got.APort != was.Cables[wrong].APort {
		t.Errorf("drawn in another port: %+v", got)
	}
	if len(b.Extra) != 1 {
		t.Fatalf("%+v was not drawn: %d", left, len(b.Extra))
	}
	l := net.Graph.Links[b.Extra[0]]
	if a, z := net.Node[at[left.A]], net.Node[at[left.B]]; (l.A != a || l.B != z) && (l.A != z || l.B != a) {
		t.Errorf("%+v was not drawn: %+v", left, l)
	}
}
