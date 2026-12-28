package simulator

import (
	"cmp"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/gosnmp/gosnmp"
)

// What a switch says of its ports besides their traffic: the kind of each in
// MAU-MIB, the module in it in ENTITY-MIB, and the ports that work as one in
// IEEE8023-LAG-MIB.

// aggregateIndex is the ifIndex of a switch's first aggregate, less one.
const aggregateIndex = 5000

// bundled gives s an interface for each aggregate its cables make.
func (s *stack) bundled() {
	of := map[int][]int{} // by number, where each member is in s.ifs
	for i, f := range s.ifs {
		if n := s.wiring.Ports[f.ifName()].Group; n > 0 {
			of[n] = append(of[n], i)
		}
	}
	for n := 1; len(of[n]) > 0; n++ {
		name, descr := fmt.Sprintf("Trk%d", n), fmt.Sprintf("Trk%d", n)
		if s.bridge != nil && s.bridge.perVLAN { // a Cisco
			name, descr = fmt.Sprintf("Po%d", n), fmt.Sprintf("Port-channel%d", n)
		}
		first := s.ifs[of[n][0]]
		whole := iface{index: aggregateIndex + n, name: name, descr: descr, alias: first.alias, ifType: ifTypeLAG,
			mtu: first.mtu, mac: first.mac, up: true}
		for _, i := range of[n] {
			f := &s.ifs[i]
			f.into = whole.index
			whole.under = append(whole.under, f.index)
			whole.speed += f.speed
			whole.inRate, whole.outRate, whole.errorRate = whole.inRate+f.inRate, whole.outRate+f.outRate, whole.errorRate+f.errorRate
			whole.of = f.of
			for k := range f.by {
				whole.by[k] = slices.Concat(whole.by[k], f.by[k])
			}
		}
		s.ifs = append(s.ifs, whole)
	}
}

// cabled is what a switch bridges once its cables are in: a port to another
// switch carries every VLAN but what one of the two does not let through, and an
// aggregate is one port in the place of its own.
func (b bridgeInfo) cabled(ifs []iface, w *Wiring) *bridgeInfo {
	b.ports, b.vlans = slices.Clone(b.ports), slices.Clone(b.vlans)
	byIndex := map[int]iface{}
	for _, f := range ifs {
		byIndex[f.index] = f
	}
	without := func(ports []int, p int) []int {
		return slices.DeleteFunc(slices.Clone(ports), func(o int) bool { return o == p })
	}
	for i, ifIndex := range b.ports {
		wire, ok := w.Ports[byIndex[ifIndex].ifName()]
		if !ok || !wire.Peer.Switch {
			continue
		}
		for k := range b.vlans {
			v := &b.vlans[k]
			v.untagged, v.tagged = without(v.untagged, i+1), without(v.tagged, i+1)
			switch {
			case v.id == 1:
				v.untagged = append(v.untagged, i+1)
			case v.id != wire.Cut:
				v.tagged = append(v.tagged, i+1)
			}
		}
	}
	b.gone = map[int]int{}
	for _, f := range ifs {
		if len(f.under) == 0 {
			continue
		}
		b.ports = append(b.ports, f.index)
		whole := len(b.ports)
		for _, i := range f.under {
			p := slices.Index(b.ports, i) + 1
			b.gone[p] = whole
			for k := range b.vlans {
				v := &b.vlans[k]
				for _, set := range []*[]int{&v.untagged, &v.tagged} {
					if slices.Contains(*set, p) {
						*set = append(without(without(*set, p), whole), whole)
					}
				}
			}
		}
	}
	return &b
}

// addCiscoPorts adds what a Catalyst says of its ports in Cisco's own MIBs: which
// are trunks and what they carry (CISCO-VTP-MIB), the VLAN of the others
// (CISCO-VLAN-MEMBERSHIP-MIB) and the part of each in the rapid spanning tree of
// every VLAN (CISCO-STP-EXTENSIONS-MIB).
func addCiscoPorts(o *objects, b bridgeInfo, byIndex map[int]iface, blocked map[int]bool) {
	const trunks, member, stp = "1.3.6.1.4.1.9.9.46.1.6.1.1.", "1.3.6.1.4.1.9.9.68.1.", "1.3.6.1.4.1.9.9.82.1."
	o.add(stp+"6.1.0", gosnmp.Integer, Const(4)) // rapidPvstPlus
	carried := func(port int) (untagged int, all, tagged []int) {
		untagged = 1
		for _, v := range b.vlans {
			if slices.Contains(v.untagged, port) {
				untagged, all = v.id, append(all, v.id)
			}
			if slices.Contains(v.tagged, port) {
				tagged, all = append(tagged, v.id), append(all, v.id)
			}
		}
		return untagged, all, tagged
	}
	for i, ifIndex := range b.ports {
		// A port of an aggregate says what the aggregate does.
		port, f := cmp.Or(b.gone[i+1], i+1), byIndex[ifIndex]
		own, all, tagged := carried(port)
		trunk := len(tagged) > 0 && f.up && !f.adminDown
		// Four columns of 1024 VLANs, a bit for each, VLAN 0 the first.
		allowed := make([]byte, 128)
		if !trunk {
			allowed = append([]byte{0x7f}, slices.Repeat([]byte{0xff}, 127)...)
		}
		for _, v := range all {
			allowed[v/8] |= 0x80 >> (v % 8)
		}
		col := func(c int) string { return fmt.Sprintf(trunks+"%d.%d", c, ifIndex) }
		rest := slices.Repeat([]byte{0xff}, 128)
		if trunk {
			rest = make([]byte, 128)
		}
		status, native := 2, 1
		if trunk {
			status, native = 1, own
		}
		o.add(col(4), gosnmp.OctetString, Const(allowed))
		o.add(col(5), gosnmp.Integer, Const(native))
		o.add(col(13), gosnmp.Integer, Const(4))      // auto
		o.add(col(14), gosnmp.Integer, Const(status)) // trunking, or not
		o.add(col(16), gosnmp.Integer, Const(4))      // dot1Q
		for c := range 3 {
			o.add(col(17+c), gosnmp.OctetString, Const(rest))
		}
		if !trunk {
			o.add(fmt.Sprintf(member+"2.2.1.1.%d", ifIndex), gosnmp.Integer, Const(1)) // static
			o.add(fmt.Sprintf(member+"2.2.1.2.%d", ifIndex), gosnmp.Integer, Const(own))
			o.add(fmt.Sprintf(member+"5.1.1.1.%d", ifIndex), gosnmp.Integer, Const(4096)) // no voice VLAN
		}
		if b.gone[i+1] != 0 || !f.up || f.adminDown {
			continue
		}
		role := 3 // designated
		switch {
		case port == b.uplink:
			role = 2 // root
		case blocked[port]:
			role = 4 // alternate
		}
		for _, v := range all {
			o.add(fmt.Sprintf(stp+"12.2.1.3.%d.%d", v, port), gosnmp.Integer, Const(role))
		}
	}
}

// moduleOf is what is in a port that takes a module: its description and its
// model, "" when there is nothing.
func moduleOf(f iface, mfg string) (descr, model string) {
	if !f.up && !f.plugged || !f.cage || !f.fibre && f.either {
		return "", ""
	}
	fast := f.speed >= 10_000_000_000
	if strings.HasPrefix(mfg, "Aruba") {
		switch {
		case !f.fibre:
			return "Aruba 1G SFP RJ45 T 100m Cat5e XCVR", "J8177D"
		case fast:
			return "Aruba 10G SFP+ LC SR 300m MMF XCVR", "J9150D"
		}
		return "Aruba 1G SFP LC SX 500m MMF XCVR", "J4858D"
	}
	switch {
	case !f.fibre:
		return "1000BaseT SFP", "GLC-TE"
	case fast:
		return "SFP-10GBase-SR", "SFP-10G-SR"
	}
	return "1000BaseSX SFP", "GLC-SX-MMD"
}

// withModules is a switch's hardware with the cage of each port that takes a
// module, and the module in it: the port is in the module, which is in the cage.
func withModules(parts []physical, ifs []iface) []physical {
	// What is added to a port's own index: more than any there is, in a stack whose
	// members are numbered by the thousand.
	last := slices.MaxFunc(parts, func(a, b physical) int { return a.index - b.index }).index
	cages := max(3000, (last/1000+1)*1000)
	plugged := 2 * cages
	mfg := parts[0].mfg
	out := slices.Clone(parts)
	for i, p := range parts {
		at := slices.IndexFunc(ifs, func(f iface) bool { return p.ifIndex != 0 && f.index == p.ifIndex && f.cage })
		if at < 0 {
			continue
		}
		cage := physical{index: p.index + cages, container: p.container, class: classContainer, relPos: p.relPos,
			descr: p.descr + " Container", name: p.name + " Container"}
		out = append(out, cage)
		out[i].container, out[i].relPos = cage.index, 1
		if descr, model := moduleOf(ifs[at], mfg); model != "" {
			module := physical{index: p.index + plugged, container: cage.index, class: classModule, relPos: 1, descr: descr,
				name: p.name + " Transceiver", model: model, serial: fmt.Sprintf("AGD%08X", mix(uint64(p.index))&0xffffffff),
				mfg: cmp.Or(mfg, "OEM"), fru: true}
			out = append(out, module)
			out[i].container = module.index
		}
	}
	return out
}

// mauOf is a port's kind in IANA-MAU-MIB (dot3MauType), 0 when nothing is in it.
func mauOf(f iface) int {
	kind := 0
	switch {
	case f.cage && !f.either && !f.up && !f.plugged:
		return 0
	case f.fibre && f.speed >= 10_000_000_000:
		return 36 // 10GBASE-SR
	case f.fibre:
		kind = 26 // 1000BASE-SX, full duplex
	case f.speed >= 10_000_000_000:
		return 54 // 10GBASE-T
	case f.speed >= 1_000_000_000:
		kind = 30 // 1000BASE-T, full duplex
	case f.speed >= 100_000_000:
		kind = 16 // 100BASE-TX, full duplex
	default:
		kind = 11 // 10BASE-T, full duplex
	}
	if f.half {
		kind-- // the same in half duplex
	}
	return kind
}

// addMAU adds MAU-MIB's ifMauTable: one MAU for each Ethernet port.
func addMAU(o *objects, ifs []iface) {
	zero := Const(uint32(0))
	for _, f := range ifs {
		if f.ifType != ifTypeEthernet {
			continue
		}
		col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.26.2.1.1.%d.%d.1", c, f.index) }
		kind := ".0.0"
		if n := mauOf(f); n > 0 {
			kind = fmt.Sprintf(".1.3.6.1.2.1.26.4.%d", n)
		}
		media, autoneg := 4, 1 // notAvailable, true
		if f.up && !f.adminDown {
			media = 3 // available
		}
		if f.fibre {
			autoneg = 2
		}
		o.add(col(1), gosnmp.Integer, Const(f.index))
		o.add(col(2), gosnmp.Integer, Const(1))
		o.add(col(3), gosnmp.ObjectIdentifier, Const(kind))
		o.add(col(4), gosnmp.Integer, Const(3)) // operational
		o.add(col(5), gosnmp.Integer, Const(media))
		o.add(col(6), gosnmp.Counter32, zero)
		o.add(col(7), gosnmp.Integer, Const(3)) // noJabber
		o.add(col(8), gosnmp.Counter32, zero)
		o.add(col(9), gosnmp.Counter32, zero)
		o.add(col(11), gosnmp.ObjectIdentifier, Const(kind))
		o.add(col(12), gosnmp.Integer, Const(autoneg))
	}
}

// addAggregates adds IEEE8023-LAG-MIB when s has aggregates: each of them, the
// ports it is made of, and what each port says of the other end's.
func addAggregates(o *objects, s stack) {
	const lag = "1.2.840.10006.300.43.1."
	own := []byte(deviceMAC(s.seed, 0))
	partner := func(ifIndex int) net.HardwareAddr {
		for _, f := range s.ifs {
			if f.index == ifIndex {
				return s.wiring.Ports[f.ifName()].Peer.Chassis
			}
		}
		return nil
	}
	for _, f := range s.ifs {
		if len(f.under) == 0 {
			continue
		}
		key := f.index - aggregateIndex
		col := func(c int) string { return fmt.Sprintf(lag+"1.1.1.%d.%d", c, f.index) }
		o.add(col(2), gosnmp.OctetString, Const([]byte(f.mac)))
		o.add(col(3), gosnmp.Integer, Const(32768))
		o.add(col(4), gosnmp.OctetString, Const(own))
		o.add(col(5), gosnmp.Integer, Const(1)) // an aggregate
		o.add(col(6), gosnmp.Integer, Const(key))
		o.add(col(7), gosnmp.Integer, Const(key))
		o.add(col(8), gosnmp.OctetString, Const([]byte(partner(f.under[0]))))
		o.add(col(9), gosnmp.Integer, Const(32768))
		o.add(col(10), gosnmp.Integer, Const(key))
		o.add(col(11), gosnmp.Integer, Const(0))
		for _, i := range f.under {
			port := func(c int) string { return fmt.Sprintf(lag+"2.1.1.%d.%d", c, i) }
			o.add(port(2), gosnmp.Integer, Const(32768))
			o.add(port(3), gosnmp.OctetString, Const(own))
			o.add(port(4), gosnmp.Integer, Const(key))
			o.add(port(5), gosnmp.Integer, Const(key))
			o.add(port(7), gosnmp.Integer, Const(32768))
			o.add(port(9), gosnmp.OctetString, Const([]byte(partner(i))))
			o.add(port(11), gosnmp.Integer, Const(key))
			o.add(port(12), gosnmp.Integer, Const(f.index))
			o.add(port(13), gosnmp.Integer, Const(f.index))
			o.add(port(14), gosnmp.Integer, Const(i))
			o.add(port(15), gosnmp.Integer, Const(32768))
			// Active, short timeout, aggregating, in step, collecting, distributing.
			o.add(port(21), gosnmp.OctetString, Const([]byte{0xfc}))
			o.add(port(23), gosnmp.OctetString, Const([]byte{0xfc}))
			o.add(port(24), gosnmp.Integer, Const(1))
		}
	}
}
