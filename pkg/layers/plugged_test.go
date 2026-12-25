package layers

import (
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"SnmpLens/pkg/portmap"
)

func card(s string) []byte {
	mac, _ := net.ParseMAC(s)
	return mac
}

// cardArcs is an address as the index of a forwarding table has it.
func cardArcs(s string) string {
	var out []string
	for _, b := range card(s) {
		out = append(out, fmt.Sprint(b))
	}
	return strings.Join(out, ".")
}

// A switch says what it has learnt on each port, its own addresses left out, and
// cables that work as one are one port.
func TestTheMachinesASwitchHasLearnt(t *testing.T) {
	const learnt, basePort, stack = "1.3.6.1.2.1.17.7.1.2.2.1.2", "1.3.6.1.2.1.17.1.4.1.2", ifStackStatus
	m := ReadMachines(walked(
		ifPhysAddress+".101", card("00:1b:54:00:00:01"), ifPhysAddress+".102", card("00:1b:54:00:00:01"), ifPhysAddress+".1", []byte{},
		dot1dBridge+".0", card("00:1b:54:00:00:00"),
		basePort+".1", 101, basePort+".2", 102, basePort+".50", 5000,
		ifName+".101", []byte("Gi1/0/1"), ifName+".102", []byte("Gi1/0/2"), ifName+".149", []byte("Gi1/0/49"), ifDescr+".150", []byte("GigabitEthernet1/0/50"), ifName+".5000", []byte("Po1"),
		stack+".5000.149", 1, stack+".5000.150", 1,
		learnt+".20."+cardArcs("b8:27:eb:00:00:02"), 1,
		learnt+".10."+cardArcs("b8:27:eb:00:00:01"), 1, learnt+".20."+cardArcs("b8:27:eb:00:00:01"), 1,
		learnt+".10."+cardArcs("00:1b:54:00:00:01"), 1,
		learnt+".10."+cardArcs("00:50:56:00:00:09"), 50), nil)
	want := &Machines{
		Own: []string{"00:1b:54:00:00:01", "00:1b:54:00:00:00"},
		Ports: []MachinePort{
			{Index: 101, Name: "Gi1/0/1", Learnt: []Station{{"b8:27:eb:00:00:01", 10}, {"b8:27:eb:00:00:02", 20}}},
			{Index: 5000, Name: "Po1", Members: []int{149, 150}, As: []string{"Gi1/0/49", "GigabitEthernet1/0/50"}, Learnt: []Station{{"00:50:56:00:00:09", 10}}},
		},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("%+v", m)
	}
	if s := (Said{Machines: ReadMachines(nil, nil)}); !s.Nothing(Plugged) || !s.Has(Plugged) {
		t.Error("a device that knows of nobody")
	}
}

// What a port has when it leads to the rest of the network is counted alone.
func TestAPortWithTheWholeNetworkIsCounted(t *testing.T) {
	w := walked("1.3.6.1.2.1.17.1.4.1.2.1", 7, ifName+".7", []byte("1/1"))
	for i := range maxLearnt + 1 {
		w = append(w, walked(fmt.Sprintf("1.3.6.1.2.1.17.4.3.1.2.0.80.86.0.%d.%d", i>>8, i&255), 1)...)
	}
	m := ReadMachines(w, nil)
	if len(m.Ports) != 1 || m.Ports[0].Learnt != nil || m.Ports[0].Many() != maxLearnt+1 {
		t.Errorf("%d ports, %d machines", len(m.Ports), m.Ports[0].Many())
	}
}

// The ARP cache is read from the old table and the new, but for what is no
// machine's: a group's address, one that is of a link alone.
func TestTheAddressesARouterKnows(t *testing.T) {
	m := ReadMachines(portmap.Walk(walked(
		arpMedia+".3.10.0.10.21", card("b8:27:eb:00:00:01"), arpMedia+".3.10.0.10.22", []byte{},
		arpMedia+".3.224.0.0.5", card("01:00:5e:00:00:05"),
		arpPhysical+".3.1.4.10.0.10.23", card("b8:27:eb:00:00:03"),
		arpPhysical+".3.2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.1", card("b8:27:eb:00:00:01"),
		arpPhysical+".3.2.16.254.128.0.0.0.0.0.0.0.0.0.0.0.0.0.1", card("b8:27:eb:00:00:01"),
		arpPhysical+".3.1.4.10.0", card("b8:27:eb:00:00:04"))), nil)
	want := map[netip.Addr]string{ip("10.0.10.21"): "b8:27:eb:00:00:01", ip("10.0.10.23"): "b8:27:eb:00:00:03", ip("2001:db8::1"): "b8:27:eb:00:00:01"}
	if !reflect.DeepEqual(m.Held, want) || len(m.Ports) != 0 {
		t.Errorf("%+v", m)
	}
}
