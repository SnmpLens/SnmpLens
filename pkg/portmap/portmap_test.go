package portmap

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/gosnmp/gosnmp"
)

func pdu(oid string, v any) gosnmp.SnmpPDU {
	return gosnmp.SnmpPDU{Name: "." + oid, Value: v}
}

func macArcs(mac string) string {
	hw, _ := net.ParseMAC(mac)
	parts := make([]string, len(hw))
	for i, b := range hw {
		parts[i] = fmt.Sprint(b)
	}
	return strings.Join(parts, ".")
}

func mac(s string) []byte {
	hw, _ := net.ParseMAC(s)
	return hw
}

// A two-port switch: bridge ports 1 and 2 are ifIndex 10101 and 10102, so a
// map that read a bridge port as an ifIndex puts nothing anywhere.
func smallSwitch() Walk {
	return Walk{
		pdu(sysObjectID+".0", ".1.3.6.1.4.1.8072.3.2.10"),
		pdu(basePortIfIndex+".1", 10101),
		pdu(basePortIfIndex+".2", 10102),
		pdu(ifName+".10101", []byte("Gi1/0/1")),
		pdu(ifName+".10102", []byte("Gi1/0/2")),
		pdu(ifName+".1", []byte("Vlan1")), // not a bridge port
		pdu(ifAlias+".10101", []byte("desk 12")),
		pdu(ifOperStatus+".10101", 1),
		pdu(ifOperStatus+".10102", 2),
		pdu(ifHighSpeed+".10101", uint(1000)),
		pdu(qPvid+".1", uint(20)),
	}
}

func TestStationsArePlacedThroughTheBridgePortTable(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(fdbPort+"."+macArcs("00:11:22:33:44:55"), 1),
		pdu(fdbStatus+"."+macArcs("00:11:22:33:44:55"), 3),
		pdu(fdbPort+"."+macArcs("00:aa:bb:cc:dd:ee"), 0), // the switch itself
		pdu(fdbStatus+"."+macArcs("00:aa:bb:cc:dd:ee"), 4),
		pdu(fdbPort+"."+macArcs("02:00:00:00:00:09"), 7), // a bridge port no interface answers
	)
	m := Build(Input{Switch: sw})
	if len(m.Ports) != 2 {
		t.Fatalf("ports = %+v", m.Ports)
	}
	p := m.Ports[0]
	if p.IfIndex != 10101 || p.BridgePort != 1 || p.Name != "Gi1/0/1" || p.Alias != "desk 12" || !p.Up ||
		p.SpeedMbps != 1000 || p.VLAN != 20 {
		t.Errorf("port = %+v", p)
	}
	if len(p.Stations) != 1 || p.Stations[0].MAC != "00:11:22:33:44:55" {
		t.Errorf("stations = %+v", p.Stations)
	}
	if m.Source != "bridge" || m.Stations != 2 || len(m.Unplaced) != 1 {
		t.Errorf("source %q, %d stations, unplaced %+v", m.Source, m.Stations, m.Unplaced)
	}
}

// Q-BRIDGE says which VLAN a station is on, so it is read first.
func TestQBridgeIsPreferredAndCarriesTheVLAN(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(fdbPort+"."+macArcs("00:11:22:33:44:55"), 2),
		pdu(qFdbPort+".30."+macArcs("00:11:22:33:44:55"), 1),
		pdu(qFdbStatus+".30."+macArcs("00:11:22:33:44:55"), 3),
	)
	m := Build(Input{Switch: sw})
	if m.Source != "q-bridge" || len(m.Ports[0].Stations) != 1 || m.Ports[0].Stations[0].VLAN != 30 {
		t.Fatalf("map = %+v", m)
	}
	if len(m.Ports[1].Stations) != 0 {
		t.Errorf("BRIDGE-MIB's entry was used beside Q-BRIDGE's: %+v", m.Ports[1].Stations)
	}
}

// Cisco answers BRIDGE-MIB one VLAN at a time.
func TestAPerVLANWalkIsReadWithItsVLAN(t *testing.T) {
	m := Build(Input{Switch: smallSwitch(), ByVLAN: map[int]Walk{
		20: {pdu(basePortIfIndex+".1", 10101), pdu(fdbPort+"."+macArcs("00:11:22:33:44:55"), 1)},
		30: {pdu(basePortIfIndex+".2", 10102), pdu(fdbPort+"."+macArcs("00:11:22:33:44:66"), 2)},
	}})
	if m.Source != "bridge-per-vlan" || m.Stations != 2 {
		t.Fatalf("map = %+v", m)
	}
	if s := m.Ports[1].Stations; len(s) != 1 || s[0].VLAN != 30 {
		t.Errorf("stations on port 2 = %+v", s)
	}
}

func TestARPCachesGiveTheAddresses(t *testing.T) {
	sw := append(smallSwitch(), pdu(fdbPort+"."+macArcs("00:11:22:33:44:55"), 1))
	gateway := Walk{
		pdu(arpMedia+".3.192.0.2.10", mac("00:11:22:33:44:55")),
		pdu(arpPhysical+".3.2.16.32.1.13.184.0.0.0.0.0.0.0.0.0.0.0.10", mac("00:11:22:33:44:55")),
		pdu(arpPhysical+".3.1.4.192.0.2.10", mac("00:11:22:33:44:55")), // the same address twice
		pdu(arpPhysical+".3.1.5.1.2.3.4.5", mac("00:11:22:33:44:55")),  // a length that is not IPv4's
	}
	m := Build(Input{Switch: sw, ARP: []Walk{gateway}})
	got := m.Ports[0].Stations[0].IPs
	if strings.Join(got, ",") != "192.0.2.10,2001:db8::a" {
		t.Errorf("IPs = %v", got)
	}
}

// An index arc above 255 is no octet. Truncated, 341 is 0x55 and 266 is 10, and the
// entry would be read as another station's MAC and another station's address.
func TestAnIndexArcThatIsNoOctetIsRefused(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(fdbPort+".0.17.34.51.68.341", 1),
		pdu(qFdbPort+".30.0.17.34.51.68.341", 1),
		pdu(fdbPort+"."+macArcs("00:11:22:33:44:66"), 2),
	)
	gateway := Walk{
		pdu(arpPhysical+".3.1.4.192.0.2.266", mac("00:11:22:33:44:66")),
		pdu(arpMedia+".3.192.0.2.20", mac("00:11:22:33:44:66")),
	}
	m := Build(Input{Switch: sw, ARP: []Walk{gateway}})
	if m.Stations != 1 || len(m.Ports[0].Stations) != 0 {
		t.Fatalf("%d stations, port 1 has %+v", m.Stations, m.Ports[0].Stations)
	}
	got := m.Ports[1].Stations[0]
	if got.MAC != "00:11:22:33:44:66" || strings.Join(got.IPs, ",") != "192.0.2.20" {
		t.Errorf("station = %+v", got)
	}
}

// What LLDP numbers a port is the agent's choice; each way is resolved.
func TestLLDPNeighboursFindTheirPort(t *testing.T) {
	sw := append(smallSwitch(),
		// By name: lldpLocPortNum 7 is named Gi1/0/2.
		pdu(lldpLocPort+".2.7", 5),
		pdu(lldpLocPort+".3.7", []byte("Gi1/0/2")),
		pdu(lldpRem+".9.0.7.1", []byte("core-sw")),
		pdu(lldpRem+".6.0.7.1", 5),
		pdu(lldpRem+".7.0.7.1", []byte("Te1/1/1")),
		pdu(lldpRem+".12.0.7.1", []byte{0x28}), // bridge and router
		// By bridge port: 1 is no ifIndex here, and bridge port 1 is.
		pdu(lldpRem+".9.0.1.1", []byte("ap-hall")),
		pdu(lldpRem+".4.0.1.1", 4),
		pdu(lldpRem+".5.0.1.1", mac("00:0c:29:aa:bb:cc")),
		pdu(lldpRem+".12.0.1.1", []byte{0x30}), // an access point, which bridges
	)
	m := Build(Input{Switch: sw})
	if n := m.Ports[1].Neighbour; n == nil || n.Name != "core-sw" || n.Port != "Te1/1/1" || n.Protocol != "lldp" {
		t.Errorf("port 2's neighbour = %+v", n)
	}
	if n := m.Ports[0].Neighbour; n == nil || n.Name != "ap-hall" || n.Chassis != "00:0c:29:aa:bb:cc" {
		t.Errorf("port 1's neighbour = %+v", n)
	}
	if m.Ports[1].Neighbour.Kind != "switch" || m.Ports[0].Neighbour.Kind != "ap" {
		t.Errorf("kinds: %q, %q", m.Ports[1].Neighbour.Kind, m.Ports[0].Neighbour.Kind)
	}
	if !m.Ports[1].Uplink || m.Ports[0].Uplink {
		t.Errorf("uplinks: to a switch %v, to an access point %v", m.Ports[1].Uplink, m.Ports[0].Uplink)
	}
}

// A desk phone says it is a bridge as well, for its PC port, and is still a
// phone; an access point bridges for however many clients, and is still the end
// of the line. Neither makes its port an uplink.
func TestAPhoneAndABusyAccessPointAreNotUplinks(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(lldpRem+".9.0.10101.1", []byte("phone-2-03")),
		pdu(lldpRem+".6.0.10101.1", 5),
		pdu(lldpRem+".7.0.10101.1", []byte("eth0")),
		pdu(lldpRem+".12.0.10101.1", []byte{0x24}), // bridge and telephone
		pdu(lldpRem+".9.0.10102.1", []byte("ap-hall")),
		pdu(lldpRem+".6.0.10102.1", 5),
		pdu(lldpRem+".7.0.10102.1", []byte("eth0")),
		pdu(lldpRem+".12.0.10102.1", []byte{0x30}), // WLAN and bridge
	)
	for i := 0; i < ManyStations+2; i++ {
		sw = append(sw, pdu(fdbPort+"."+macArcs(fmt.Sprintf("02:00:00:00:01:%02x", i)), 2))
	}
	m := Build(Input{Switch: sw})
	phone, ap := m.Ports[0], m.Ports[1]
	if phone.Neighbour == nil || phone.Neighbour.Kind != "phone" || phone.Uplink {
		t.Errorf("the phone's port: %+v, uplink %v", phone.Neighbour, phone.Uplink)
	}
	if ap.Neighbour == nil || ap.Neighbour.Kind != "ap" || ap.Uplink || len(ap.Stations) < ManyStations {
		t.Errorf("the access point's port: %+v, %d stations, uplink %v", ap.Neighbour, len(ap.Stations), ap.Uplink)
	}
	if got := cdpKind([]byte{0, 0, 0x02, 0x90}); got != "phone" {
		t.Errorf("CDP host, phone and two-port MAC relay is %q", got)
	}
}

// What a Cisco answers without a VLAN is VLAN 1's view once its other VLANs are
// read in their own: a station there is in VLAN 1, not in no VLAN.
func TestACiscosDefaultViewIsVLAN1(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(sysObjectID+".0", ".1.3.6.1.4.1.9.1.716"),
		pdu(fdbPort+"."+macArcs("00:11:22:33:44:01"), 2),
	)
	m := Build(Input{Switch: sw, ByVLAN: map[int]Walk{
		10: {pdu(basePortIfIndex+".1", 10101), pdu(fdbPort+"."+macArcs("00:11:22:33:44:10"), 1)},
	}})
	if !m.Cisco || m.Stations != 2 {
		t.Fatalf("map = %+v", m)
	}
	if s := m.Ports[1].Stations; len(s) != 1 || s[0].VLAN != 1 {
		t.Errorf("the default view's station: %+v", s)
	}
	if s := m.Ports[0].Stations; len(s) != 1 || s[0].VLAN != 10 {
		t.Errorf("VLAN 10's station: %+v", s)
	}
}

func TestCDPNamesANeighbourLLDPDoesNot(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(cdpCache+".6.10102.1", []byte("dist-1.example")),
		pdu(cdpCache+".7.10102.1", []byte("GigabitEthernet0/48")),
		pdu(cdpCache+".3.10102.1", 1),
		pdu(cdpCache+".4.10102.1", []byte{192, 0, 2, 1}),
		pdu(cdpCache+".9.10102.1", []byte{0, 0, 0, 0x29}), // router, switch, IGMP
	)
	m := Build(Input{Switch: sw})
	n := m.Ports[1].Neighbour
	if n == nil || n.Protocol != "cdp" || n.Name != "dist-1.example" || n.Address != "192.0.2.1" || n.Kind != "switch" {
		t.Errorf("neighbour = %+v", n)
	}
}

func TestManyStationsMakeAnUplink(t *testing.T) {
	sw := smallSwitch()
	for i := range ManyStations {
		sw = append(sw, pdu(fdbPort+fmt.Sprintf(".0.17.34.51.68.%d", i), 2))
	}
	sw = append(sw, pdu(fdbPort+"."+macArcs("00:11:22:33:44:55"), 1))
	m := Build(Input{Switch: sw})
	if m.Ports[0].Uplink || !m.Ports[1].Uplink {
		t.Errorf("uplinks: port 1 %v, port 2 %v", m.Ports[0].Uplink, m.Ports[1].Uplink)
	}
}

func TestCiscoIsRecognisedAndItsVLANsListed(t *testing.T) {
	sw := Walk{pdu(sysObjectID+".0", ".1.3.6.1.4.1.9.1.716")}
	if !IsCisco(sw) || IsCisco(smallSwitch()) {
		t.Error("IsCisco")
	}
	// 911 is not 9: a prefix compared as text says it is.
	if IsCisco(Walk{pdu(sysObjectID+".0", ".1.3.6.1.4.1.911.1")}) {
		t.Error("enterprise 911 was taken for Cisco")
	}
	vtp := Walk{
		pdu(VTPVlanState+".1.1", 1), pdu(VTPVlanState+".1.20", 1), pdu(VTPVlanState+".1.30", 2),
		pdu(VTPVlanState+".1.1002", 1), pdu(VTPVlanState+".1.1005", 1),
	}
	if got := fmt.Sprint(CiscoVLANs(vtp)); got != "[1 20]" {
		t.Errorf("VLANs = %s", got)
	}
}

func TestAMalformedIndexIsSkippedNotMisread(t *testing.T) {
	sw := append(smallSwitch(),
		pdu(fdbPort+".1.2.3", 1),                             // five arcs short of a MAC
		pdu(basePortIfIndex+".x", 10101),                     // not a number
		pdu(arpMedia+".3.192.0.2", mac("00:11:22:33:44:55")), // three octets
	)
	m := Build(Input{Switch: sw})
	if m.Stations != 0 {
		t.Errorf("stations = %d", m.Stations)
	}
}

// Two cables that work as one are one bridge port, and the neighbour is heard on
// each cable: the aggregate leads to it.
func TestAnAggregateLeadsWhereItsCablesDo(t *testing.T) {
	for _, numbered := range []bool{false, true} { // the cables bridge ports of their own or not
		sw := append(smallSwitch(),
			pdu(basePortIfIndex+".50", 5000),
			pdu(ifName+".5000", []byte("Po1")),
			pdu(ifName+".10149", []byte("Gi1/0/49")),
			pdu(ifName+".10150", []byte("Gi1/0/50")),
			pdu(ifStackStatus+".5000.10149", 1),
			pdu(ifStackStatus+".5000.10150", 1),
			pdu(ifStackStatus+".5000.10102", 2), // not in service
			pdu(ifStackStatus+".1.10101", 1),    // the VLAN's, over a port of its own
			pdu(ifStackStatus+".0.5000", 1),
			pdu(lldpRem+".9.0.10150.1", []byte("core-sw")),
			pdu(lldpRem+".6.0.10150.1", 5),
			pdu(lldpRem+".7.0.10150.1", []byte("Te1/1/1")),
			pdu(lldpRem+".12.0.10150.1", []byte{0x28}),
			pdu(fdbPort+"."+macArcs("00:0c:29:00:00:01"), 50),
		)
		if numbered {
			sw = append(sw, pdu(basePortIfIndex+".49", 10149), pdu(basePortIfIndex+".51", 10150))
		}
		m := Build(Input{Switch: sw})
		var po *Port
		for i := range m.Ports {
			if p := &m.Ports[i]; p.Name == "Po1" {
				po = p
			} else if p.Neighbour != nil || len(p.Members) > 0 {
				t.Errorf("%s: %+v", p.Name, p)
			}
		}
		if po == nil || po.Neighbour == nil || po.Neighbour.Name != "core-sw" || !po.Uplink || len(po.Stations) != 1 {
			t.Fatalf("the aggregate: %+v", po)
		}
		if len(po.Members) != 2 || po.Members[0] != 10149 || po.Members[1] != 10150 {
			t.Errorf("made of %v", po.Members)
		}
	}
}
