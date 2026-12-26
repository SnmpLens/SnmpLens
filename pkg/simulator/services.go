package simulator

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The services a generated network stands on. Its first Linux server watches over
// it: Zabbix, the notifications, the logs and the time. Its first Windows server
// has its directory: names, LDAP, Kerberos and RADIUS. The others are configured to
// ask them, or have a connection to them, each saying it in the MIBs it has, and
// the two servers say who is connected.

// BenchServices is what a device asks of the servers of its network, and what it
// gives when it is one of them.
type BenchServices struct {
	// Watch and Rule are the addresses of the two servers.
	Watch, Rule netip.Addr
	// Time and Logs are who it asks the time and sends its logs to: Watch, or for
	// a device nobody told that the server was replaced, another.
	Time, Logs netip.Addr
	// In is how it says it: InCisco, InRadius, or empty when it says nothing of
	// what it was configured with.
	In string
	// TCP and UDP are the ports it listens on for others, and Sessions the
	// connections it has with them.
	TCP, UDP []uint16
	Sessions []BenchSession
}

// BenchSession is a TCP connection of a device.
type BenchSession struct {
	Local uint16
	Peer  netip.AddrPort
}

// The MIBs a device says it in.
const (
	InCisco  = "cisco"
	InRadius = "radius"
)

const (
	zabbixAgentPort  = 10050
	zabbixServerPort = 10051
	ldapPort         = 389
)

// services works out who asks whom, by device.
func (p *planner) services(devices []Device) map[string]*BenchServices {
	out := map[string]*BenchServices{}
	type network struct {
		of          []Device
		watch, rule string
	}
	nets, order := map[string]*network{}, []string{}
	for _, d := range devices {
		if d.Network == "" || p.desc[d.ID] == nil || len(p.adj[d.ID]) == 0 {
			continue
		}
		n := nets[d.Network]
		if n == nil {
			n = &network{}
			nets[d.Network], order = n, append(order, d.Network)
		}
		n.of = append(n.of, d)
		if p.ip[d.ID].IsValid() {
			switch {
			case d.Model == linuxServer.ID && n.watch == "":
				n.watch = d.ID
			case d.Model == windowsServer.ID && n.rule == "":
				n.rule = d.ID
			}
		}
	}
	for _, name := range order {
		n := nets[name]
		if n.watch == "" {
			continue
		}
		if n.rule == "" {
			n.rule = n.watch
		}
		watch, rule := p.ip[n.watch], p.ip[n.rule]
		at := func(id string) *BenchServices {
			if out[id] == nil {
				out[id] = &BenchServices{Watch: watch, Rule: rule, Time: watch, Logs: watch}
			}
			return out[id]
		}
		// join gives both ends their half of a connection.
		join := func(client string, port uint16, server string) {
			from := uint16(49152 + mix(deviceSeed(client)+uint64(port))%16000)
			c, s := at(client), at(server)
			c.Sessions = append(c.Sessions, BenchSession{from, netip.AddrPortFrom(p.ip[server], port)})
			s.Sessions = append(s.Sessions, BenchSession{port, netip.AddrPortFrom(p.ip[client], from)})
		}
		for _, d := range n.of {
			s := at(d.ID)
			switch {
			case p.desc[d.ID].cdp:
				s.In = InCisco
			case d.Model == aruba2930F.ID:
				s.In = InRadius
			}
			if d.Old {
				// The time server that was replaced, and a log collector that is
				// not one.
				s.Time, s.Logs = hostIn(netip.PrefixFrom(watch, 24), lastStation(d.Site)), rule
			}
			if !p.ip[d.ID].IsValid() {
				continue
			}
			server := d.Model == linuxServer.ID || d.Model == windowsServer.ID
			if server {
				s.TCP = append(s.TCP, zabbixAgentPort)
				if d.ID != n.watch {
					join(n.watch, zabbixAgentPort, d.ID)
				}
			}
			if (server || d.Model == synologyNAS.ID) && d.ID != n.rule {
				join(d.ID, ldapPort, n.rule)
			}
		}
		s := at(n.watch)
		s.TCP, s.UDP = append(s.TCP, zabbixServerPort), append(s.UDP, 123, 162, 514)
		s = at(n.rule)
		s.TCP, s.UDP = append(s.TCP, 53, 88, ldapPort, 636), append(s.UDP, 53, 88, ldapPort, 1812, 1813)
	}
	return out
}

// serving is s with what it listens on for the network, and who is connected.
func (s stack) serving(v *BenchServices) stack {
	add := func(to, ports []uint16) []uint16 {
		for _, port := range ports {
			if !slices.Contains(to, port) {
				to = append(slices.Clip(to), port)
			}
		}
		return to
	}
	s.listen, s.udp = add(s.listen, v.TCP), add(s.udp, v.UDP)
	for _, c := range v.Sessions {
		s.sessions = append(slices.Clip(s.sessions), session{c.Local, c.Peer})
	}
	return s
}

// addServices adds what a device was configured with, in the MIBs it has.
func addServices(o *objects, id Identity, s stack) {
	receivers := id.Receivers
	if s.wiring != nil && s.wiring.Services != nil {
		v := s.wiring.Services
		if v.In != "" {
			receivers = append(slices.Clip(receivers), netip.AddrPortFrom(v.Watch, 162))
		}
		switch v.In {
		case InCisco:
			addCiscoServices(o, v)
		case InRadius:
			addRadius(o, s.seed, v.Rule)
		}
	}
	addTargets(o, receivers)
}

// addTargets adds SNMP-TARGET-MIB's snmpTargetAddrTable: who the device's
// notifications are sent to. Its index is a name, IMPLIED.
func addTargets(o *objects, receivers []netip.AddrPort) {
	for i, to := range receivers {
		name := ""
		for _, b := range []byte("receiver" + strconv.Itoa(i+1)) {
			name += "." + strconv.Itoa(int(b))
		}
		domain := ".1.3.6.1.6.1.1"
		if to.Addr().Is6() {
			domain = ".1.3.6.1.2.1.100.1.2"
		}
		col := func(c int) string { return fmt.Sprintf("1.3.6.1.6.3.12.1.2.1.%d%s", c, name) }
		o.add(col(2), gosnmp.ObjectIdentifier, Const(domain))
		o.add(col(3), gosnmp.OctetString, Const(binary.BigEndian.AppendUint16(to.Addr().AsSlice(), to.Port())))
		o.add(col(4), gosnmp.Integer, Const(1500))
		o.add(col(5), gosnmp.Integer, Const(3))
		o.add(col(6), gosnmp.OctetString, Const("traps"))
		o.add(col(7), gosnmp.OctetString, Const("traps"))
		o.add(col(8), gosnmp.Integer, Const(3)) // nonVolatile
		o.add(col(9), gosnmp.Integer, Const(1)) // active
	}
}

// addCiscoServices adds what IOS says of them: CISCO-NTP-MIB, CISCO-AAA-SERVER-MIB,
// CISCO-SYSLOG-MIB's servers and CISCO-DNS-CLIENT-MIB.
func addCiscoServices(o *objects, v *BenchServices) {
	const ntp, peer = "1.3.6.1.4.1.9.9.168.1.", 1
	leap, stratum, follows, reach, ref := 0, 3, peer, 255, v.Time.AsSlice()
	// It is a millisecond behind its server, the second number being 16.16 seconds;
	// or, since nobody has told it the time for months, minutes behind everybody.
	behind, offset := time.Millisecond, uint32(1<<16/1000)
	if v.Time != v.Watch {
		leap, stratum, follows, reach, ref = 3, 16, 0, 0, []byte{0, 0, 0, 0}
		behind, offset = 4*time.Minute+12*time.Second, 0
	}
	o.add(ntp+"1.1.0", gosnmp.Integer, Const(leap))
	o.add(ntp+"1.2.0", gosnmp.Integer, Const(stratum))
	o.add(ntp+"1.6.0", gosnmp.OctetString, Const(ref))
	o.add(ntp+"1.9.0", gosnmp.Integer, Const(follows))
	o.add(ntp+"1.10.0", gosnmp.OctetString, ntpTime{behind})
	col := func(c int) string { return fmt.Sprintf(ntp+"2.1.1.%d.%d", c, peer) }
	o.add(col(2), gosnmp.Integer, Const(1)) // configured
	o.add(col(3), gosnmp.IPAddress, Const(v.Time.String()))
	o.add(col(4), gosnmp.Integer, Const(123))
	o.add(col(8), gosnmp.Integer, Const(3)) // client
	o.add(col(9), gosnmp.Integer, Const(stratum-1+leap/3))
	o.add(col(21), gosnmp.Integer, Const(reach))
	o.add(col(23), gosnmp.OctetString, Const(binary.BigEndian.AppendUint32(nil, offset)))
	o.add(col(30), gosnmp.Integer, Const(1)) // ipv4
	o.add(col(31), gosnmp.OctetString, Const(v.Time.AsSlice()))

	const aaa, radius = "1.3.6.1.4.1.9.10.56.1.", "2.1"
	o.add(aaa+"1.2.1.3."+radius, gosnmp.IPAddress, Const(v.Rule.String()))
	o.add(aaa+"1.2.1.4."+radius, gosnmp.Integer, Const(1812))
	o.add(aaa+"1.2.1.5."+radius, gosnmp.Integer, Const(1813))
	o.add(aaa+"1.2.1.8."+radius, gosnmp.Integer, Const(1))
	o.add(aaa+"2.1.1.1."+radius, gosnmp.Counter32, Counter(1.0/900, 40, Swing{}))
	o.add(aaa+"2.1.1.2."+radius, gosnmp.Counter32, Const(uint32(0)))
	o.add(aaa+"2.1.1.25."+radius, gosnmp.Integer, Const(1)) // up

	o.add("1.3.6.1.4.1.9.9.41.1.3.1.0", gosnmp.Gauge32, Const(uint32(16)))
	o.add("1.3.6.1.4.1.9.9.41.1.3.2.1.3.1.4."+v.Logs.String(), gosnmp.Integer, Const(1))

	const dns = "1.3.6.1.4.1.9.9.436.1.1.4.1."
	o.add(dns+"2.1", gosnmp.Integer, Const(1)) // ipv4
	o.add(dns+"3.1", gosnmp.OctetString, Const(v.Rule.AsSlice()))
}

// addRadius adds RADIUS-AUTH-CLIENT-MIB's table of servers, the version-neutral
// one.
func addRadius(o *objects, seed uint64, server netip.Addr) {
	col := func(c int) string { return fmt.Sprintf("1.3.6.1.2.1.67.1.2.1.1.4.1.%d.1", c) }
	asked := Counter(1.0/600, 30, Swing{Depth: 0.5, Period: time.Hour, Seed: seed})
	o.add(col(2), gosnmp.Integer, Const(1)) // ipv4
	o.add(col(3), gosnmp.OctetString, Const(server.AsSlice()))
	o.add(col(4), gosnmp.Gauge32, Const(uint32(1812)))
	o.add(col(5), gosnmp.TimeTicks, Const(uint32(1)))
	o.add(col(6), gosnmp.Counter32, asked)
	o.add(col(8), gosnmp.Counter32, asked)
	for _, c := range []int{7, 9, 10, 11, 12, 14, 15, 16} {
		o.add(col(c), gosnmp.Counter32, Const(uint32(0)))
	}
	o.add(col(13), gosnmp.Gauge32, Const(uint32(0)))
}
