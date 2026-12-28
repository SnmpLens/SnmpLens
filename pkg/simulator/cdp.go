package simulator

import (
	"encoding/binary"
	"fmt"
	"net/netip"

	"github.com/gosnmp/gosnmp"
)

// What a Cisco says besides the standard MIBs, whichever file makes it: whom CDP
// hears on its ports, and its VLANs as VTP knows them.

// coreDescr is what the core switch the access switches hang from says of itself.
const coreDescr = "Cisco IOS Software [Cupertino], Catalyst L3 Switch Software (CAT9K_IOSXE), Version 17.9.4a, RELEASE SOFTWARE (fc3)"

// cdpNeighbour is a device CDP has heard on a port.
type cdpNeighbour struct {
	ifIndex                       int
	name, version, port, platform string
	addr                          netip.Addr
	caps                          uint32 // router 0x01, switch 0x08, IGMP 0x20…
	nativeVLAN                    int
}

// cdpOf is a Cisco's CDP cache: on the bench, the Cisco at the far end of each
// cable, by the address it answers on, and the neighbours its model invents on
// the ports with no cable in them; elsewhere what its model invents.
func cdpOf(id Identity, ifs []iface, invented []cdpNeighbour) []cdpNeighbour {
	w := id.Wiring
	if w == nil {
		w = &Wiring{}
	}
	byName, byIndex := map[string]int{}, map[int]string{}
	for _, f := range ifs {
		byName[f.ifName()] = f.index
		if !f.silent() {
			byIndex[f.index] = f.ifName()
		}
	}
	var out []cdpNeighbour
	for _, n := range invented {
		name, there := byIndex[n.ifIndex]
		if _, cabled := w.Ports[name]; there && !cabled && !w.Only {
			out = append(out, n)
		}
	}
	for _, name := range sortedKeys(w.Ports) {
		p := w.Ports[name].Peer
		ifIndex, ok := byName[name]
		// CDP's address here is IPv4: a neighbour answering on ::1 alone is
		// heard by LLDP.
		if !ok || !p.CDP || p.Quiet || w.Ports[name].Dead || !p.Addr.Is4() {
			continue
		}
		out = append(out, cdpNeighbour{ifIndex: ifIndex, name: p.Name, addr: p.Addr, version: p.Descr,
			port: p.PortDescr, platform: p.Platform, caps: cdpCaps(p.Caps), nativeVLAN: 1})
	}
	return out
}

// cdpCaps is cdpCacheCapabilities for LLDP capabilities: router 0x01, switch
// 0x08, host 0x10, phone 0x80.
func cdpCaps(lldp byte) uint32 {
	var c uint32
	if lldp&capRouter != 0 {
		c |= 0x01
	}
	if lldp&capBridge != 0 {
		c |= 0x08 | 0x20 // a switch, which snoops IGMP
	}
	if lldp&capTelephone != 0 {
		c = 0x80 | 0x10
	}
	if c == 0 {
		c = 0x10
	}
	return c
}

// addCDP adds CISCO-CDP-MIB: CDP running, and its cache, indexed by the port
// and a number.
func addCDP(o *objects, id Identity, neighbours []cdpNeighbour) {
	const cdp = "1.3.6.1.4.1.9.9.23.1."
	running := 1
	if id.Quiet {
		running, neighbours = 2, nil
	}
	o.add(cdp+"3.1.0", gosnmp.Integer, Const(running))
	o.add(cdp+"3.2.0", gosnmp.Integer, Const(60))
	o.add(cdp+"3.3.0", gosnmp.Integer, Const(180))
	o.add(cdp+"3.4.0", gosnmp.OctetString, Const(id.Name))
	for i, n := range neighbours {
		col := func(c int) string { return fmt.Sprintf(cdp+"2.1.1.%d.%d.%d", c, n.ifIndex, i+1) }
		addr := []byte{} // of one that gives none
		if n.addr.Is4() {
			addr = n.addr.AsSlice()
		}
		caps := binary.BigEndian.AppendUint32(nil, n.caps)
		o.add(col(3), gosnmp.Integer, Const(1)) // ip
		o.add(col(4), gosnmp.OctetString, Const(addr))
		o.add(col(5), gosnmp.OctetString, Const(n.version))
		o.add(col(6), gosnmp.OctetString, Const(n.name))
		o.add(col(7), gosnmp.OctetString, Const(n.port))
		o.add(col(8), gosnmp.OctetString, Const(n.platform))
		o.add(col(9), gosnmp.OctetString, Const(caps))
		o.add(col(10), gosnmp.OctetString, Const(""))
		o.add(col(11), gosnmp.Integer, Const(n.nativeVLAN))
		o.add(col(12), gosnmp.Integer, Const(3)) // full duplex
	}
}

// vtpVLAN is one of CISCO-VTP-MIB's VLANs, and the interface routing it.
type vtpVLAN struct {
	id      int
	name    string
	ifIndex int
}

// addVTP adds CISCO-VTP-MIB's management domain and its VLANs: the ones the
// switch carries, and the four every IOS switch keeps for FDDI and Token Ring.
func addVTP(o *objects, domain string, vlans []vtpVLAN) {
	const vtp = "1.3.6.1.4.1.9.9.46.1."
	o.add(vtp+"2.1.1.2.1", gosnmp.OctetString, Const(domain))
	type row struct {
		vtpVLAN
		kind int // ethernet(1), fddi(2), tokenRing(3), fddiNet(4), trNet(5)
	}
	rows := make([]row, 0, len(vlans)+4)
	for _, v := range vlans {
		rows = append(rows, row{v, 1})
	}
	rows = append(rows, row{vtpVLAN{1002, "fddi-default", 0}, 2}, row{vtpVLAN{1003, "token-ring-default", 0}, 3},
		row{vtpVLAN{1004, "fddinet-default", 0}, 4}, row{vtpVLAN{1005, "trnet-default", 0}, 5})
	for _, v := range rows {
		col := func(c int) string { return fmt.Sprintf(vtp+"3.1.1.%d.1.%d", c, v.id) }
		o.add(col(2), gosnmp.Integer, Const(1)) // operational
		o.add(col(3), gosnmp.Integer, Const(v.kind))
		o.add(col(4), gosnmp.OctetString, Const(v.name))
		o.add(col(5), gosnmp.Integer, Const(1500))
		o.add(col(6), gosnmp.OctetString, Const(binary.BigEndian.AppendUint32(nil, uint32(100000+v.id))))
		o.add(col(18), gosnmp.Integer, Const(v.ifIndex))
	}
}
