package topology

import (
	"fmt"
	"net/netip"
	"reflect"
	"testing"

	"SnmpLens/pkg/layers"
)

func learnt(vlan int, macs ...string) []layers.Station {
	var out []layers.Station
	for _, m := range macs {
		out = append(out, layers.Station{MAC: m, VLAN: vlan})
	}
	return out
}

// Every switch has learnt every machine, and each is on one port: where it is
// alone, not on the cable to the other switch, and not when it is a device of the
// map.
func TestWhereTheMachinesArePlugged(t *testing.T) {
	const a1, a2, b1, wifi, vm, pc, srv, box, tel = "b8:27:eb:00:00:a1", "b8:27:eb:00:00:a2", "b8:27:eb:00:00:b1", "b8:27:eb:00:00:c1",
		"00:50:56:00:00:01", "b8:27:eb:00:00:d1", "00:1b:54:00:00:05", "00:1b:54:00:00:09", "08:00:0f:00:00:10"
	at := netip.MustParseAddr
	g := &Graph{
		Nodes: []Node{{ID: "sw-a", Kind: "switch"}, {ID: "sw-b", Kind: "switch"}, {ID: "srv", Kind: "host", Address: "10.0.0.5"}, {ID: "n:00:1b:54:00:00:09", Kind: "ap"},
			{ID: "n:tel", Kind: "phone"}, {ID: "nas", Kind: "host"}, {ID: "sw-c", Kind: "switch"}},
		Links: []Link{
			{A: "sw-a", APort: "Gi1/0/49", AIndex: 149, B: "sw-b", BPort: "Trk1", BIndex: 60},
			{A: "sw-a", APort: "Gi1/0/3", B: "n:00:1b:54:00:00:09", BPort: "eth0"},
			{A: "sw-a", APort: "Gi1/0/4", AIndex: 4, B: "srv", BPort: "eno1"},
			{A: "sw-a", APort: "Gi1/0/5", AIndex: 5, B: "n:tel", BPort: "08:00:0F:00:00:10"},
			{A: "sw-b", APort: "7", AIndex: 7, B: "nas", Supposed: true, Others: 1},
			{A: "sw-b", APort: "9", AIndex: 9, B: "sw-c", BPort: "1"}, // it was not read
			{A: "sw-a", APort: "Gi1/0/1", AIndex: 1, B: "srv", Session: &Session{}},
		},
	}
	said := map[string]*layers.Machines{
		"sw-a": {Ports: []layers.MachinePort{
			{Index: 1, Name: "Gi1/0/1", Learnt: learnt(10, a1)},
			{Index: 2, Name: "Gi1/0/2", Learnt: learnt(10, a2, "00:00:5e:00:01:0a")},
			{Index: 3, Name: "GigabitEthernet1/0/3", Learnt: learnt(30, wifi, box)},
			{Index: 4, Name: "Gi1/0/4", Learnt: learnt(20, srv, vm)},
			{Index: 5, Name: "Gi1/0/5", Learnt: learnt(40, tel, pc)},
			{Index: 5000, Name: "Po1", Members: []int{149, 150}, Learnt: learnt(10, b1, "b8:27:eb:00:01:01")},
		}},
		"sw-b": {Ports: []layers.MachinePort{
			{Index: 6, Name: "6", Learnt: learnt(10, b1)},
			{Index: 7, Name: "7", Learnt: learnt(10, "b8:27:eb:00:01:01", "00:1b:54:00:00:77")},
			{Index: 9, Name: "9", Learnt: learnt(10, "b8:27:eb:00:01:02")},
			{Index: 60, Name: "Trk1", Learnt: learnt(10, a1, a2, wifi, srv, vm, pc)},
		}},
		"srv": {Own: []string{srv}},
		"nas": {Own: []string{"00:1b:54:00:00:77"}, Held: map[netip.Addr]string{at("10.0.10.21"): a1, at("10.0.10.20"): a1, at("10.0.10.22"): a2, at("10.0.0.5"): "00:1b:54:00:00:99"}},
	}
	m := MachinesOf(g, said)
	got := map[string]string{}
	for _, x := range m.All {
		got[x.MAC] = x.Node + " " + x.Switch + " " + x.Port
	}
	want := map[string]string{a1: "sw-a sw-a Gi1/0/1", a2: "sw-a sw-a Gi1/0/2", wifi: "n:00:1b:54:00:00:09 sw-a GigabitEthernet1/0/3", vm: "srv sw-a Gi1/0/4", pc: "n:tel sw-a Gi1/0/5",
		b1: "sw-b sw-b 6", "b8:27:eb:00:01:01": "sw-b sw-b 7", "b8:27:eb:00:01:02": "sw-c sw-b 9"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	if m.On["sw-a"] != 2 || m.On["sw-b"] != 2 || m.On["srv"] != 1 || len(m.Crowds) != 0 {
		t.Errorf("%v, %v", m.On, m.Crowds)
	}
	if !reflect.DeepEqual(m.Onwards, map[string][]int{"sw-a": {5000}, "sw-b": {60}}) {
		t.Errorf("the ports that lead to a switch: %v", m.Onwards)
	}
	for _, x := range m.All {
		if x.MAC == a1 && !reflect.DeepEqual(x.Addresses, []netip.Addr{at("10.0.10.20"), at("10.0.10.21")}) {
			t.Errorf("known as %v", x.Addresses)
		}
	}
}

// A port with many behind it, and nothing at its end that says what it is, is
// said: listed when they are few enough to be, counted otherwise.
func TestAPortWithACrowd(t *testing.T) {
	var many []string
	for i := range 9 {
		many = append(many, fmt.Sprintf("b8:27:eb:00:00:%02x", i))
	}
	g := &Graph{Nodes: []Node{{ID: "sw", Kind: "switch"}}}
	m := MachinesOf(g, map[string]*layers.Machines{"sw": {Ports: []layers.MachinePort{
		{Index: 1, Name: "1", Learnt: learnt(1, many...)}, {Index: 2, Name: "2", Learnt: learnt(1, "b8:27:eb:00:01:00")}, {Index: 3, Name: "3", Count: 700}}}})
	if !reflect.DeepEqual(m.Crowds, []Crowd{{"sw", "3", 3, 700, false, "sw"}, {"sw", "1", 1, 9, true, "sw"}}) || len(m.All) != 10 {
		t.Errorf("%+v, %d machines", m.Crowds, len(m.All))
	}
}
