package simulator

import (
	"fmt"
	"math"
	"net/netip"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The two ends of the site-to-site tunnel the simulated ISR and FortiGate have
// with each other: each one's address on its provider's network. Their networks
// are the same on both, seen from each side.
var (
	isrWAN       = netip.MustParseAddr("203.0.113.2")
	fortiGateWAN = netip.MustParseAddr("198.51.100.34")
	hqNet        = netip.MustParsePrefix("10.0.0.0/16")
	dmzNet       = netip.MustParsePrefix("172.16.10.0/24")
	storeGateway = netip.MustParseAddr("192.0.2.144")
	storeNet     = netip.MustParsePrefix("10.12.0.0/24")
)

// ciscoSA is a tunnel of CISCO-IPSEC-FLOW-MONITOR-MIB with what it carries.
type ciscoSA struct {
	index, ike int
	remote     netip.Addr
	transport  bool
	// encrypt and dh are numbers as an agent of today sends them, past the last
	// the MIB names.
	encrypt, dh int
	since       time.Duration
	// rate is what comes in, in octets a second, and sent what goes out: half as
	// much when it is not given.
	rate, sent float64
	networks   []ciscoEndPoint
	// rekeying keeps the pair of SAs before the present one, expiring.
	rekeying bool
}

// ciscoEndPoint is a pair of networks, or of addresses with a protocol.
type ciscoEndPoint struct {
	local, remote netip.Prefix
	protocol      int
}

const (
	ikeLife   = 86_400
	ipsecLife = 3_600
)

// octets is an address as CISCO-IPSEC-TC's IPSIpAddress writes it.
func octets(a netip.Addr) Reading { return Const(string(a.AsSlice())) }

// active is a TimeInterval, the hundredths of a second since a moment before the
// agent started.
func active(before time.Duration) Reading {
	return derived{typ: gosnmp.Integer, f: func(c clock) any {
		return int(min((before.Seconds()+elapsed(c))*100, math.MaxInt32))
	}}
}

// renewed counts how many times something that lasts life seconds was made
// again.
func renewed(before time.Duration, life float64) Reading {
	return derived{typ: gosnmp.Counter32, f: func(c clock) any { return uint32((before.Seconds() + elapsed(c)) / life) }}
}

// part is one count worked out from another.
func part(t gosnmp.Asn1BER, of Reading, f func(float64) float64) Reading {
	return derived{typ: t, f: func(c clock) any { return as(t, math.Floor(f(number(of, c)))) }}
}

// addCiscoIPSec gives a router two IKE SAs and the tunnels under them. As the MIB
// has it, only what is up is listed.
func addCiscoIPSec(o *objects, id Identity, wan netip.Addr) {
	const flow = "1.3.6.1.4.1.9.9.171.1."
	seed := id.Seed
	type ike struct {
		index  int
		remote netip.Addr
		since  time.Duration
		aes    int
	}
	ikes := []ike{{1001, fortiGateWAN, 53 * time.Hour, 6}, {1002, storeGateway, 7 * time.Hour, 4}}
	tunnels := []ciscoSA{
		{index: 2001, ike: 1001, remote: fortiGateWAN, encrypt: 6, dh: 6, since: 53 * time.Hour, rate: 72_000, rekeying: true,
			networks: []ciscoEndPoint{{local: hqNet, remote: dmzNet}}},
		{index: 2002, ike: 1002, remote: storeGateway, encrypt: 4, dh: 1, since: 7 * time.Hour, rate: 9_000,
			networks: []ciscoEndPoint{{local: hqNet, remote: storeNet}, {local: netip.MustParsePrefix("10.99.0.0/16"), remote: storeNet}}},
		// Its IKE SA has ended and it goes on until its own keys do: a GRE tunnel
		// between two routers, in transport mode.
		{index: 2003, ike: 990, remote: netip.MustParseAddr("192.0.2.200"), transport: true, encrypt: 3, dh: 3, since: 31 * time.Minute, rate: 700,
			networks: []ciscoEndPoint{{local: netip.PrefixFrom(isrWAN, 32), remote: netip.MustParsePrefix("192.0.2.200/32"), protocol: 47}}},
	}
	if own, none := id.tunnels(); !none {
		ikes, tunnels = nil, nil
		for i, t := range own {
			if !t.Up {
				continue
			}
			since := time.Duration(2+unit(t.Seed+2)*300) * time.Hour
			ikes = append(ikes, ike{1001 + i, t.Remote, since, 6})
			tunnels = append(tunnels, ciscoSA{index: 2001 + i, ike: 1001 + i, remote: t.Remote, encrypt: 6, dh: 6, since: since,
				rate: t.In, sent: t.Out, networks: []ciscoEndPoint{{local: t.Local, remote: t.Far}}})
		}
	}
	o.add(flow+"2.1.1.0", gosnmp.Gauge32, Const(uint32(len(ikes))))    // cikeGlobalActiveTunnels
	o.add(flow+"3.1.1.0", gosnmp.Gauge32, Const(uint32(len(tunnels)))) // cipSecGlobalActiveTunnels

	for i, k := range ikes {
		col := func(c int) string { return fmt.Sprintf(flow+"2.3.1.%d.%d", c, k.index) }
		s := Swing{Depth: 0.3, Period: 20 * time.Minute, Seed: seed + 41000 + uint64(i)}
		in, out := Counter(3, 40_000, s), Counter(3, 39_000, s)
		o.add(col(2), gosnmp.Integer, Const(1)) // ipAddrPeer
		o.add(col(3), gosnmp.OctetString, Const(wan.String()))
		o.add(col(4), gosnmp.OctetString, octets(wan))
		o.add(col(5), gosnmp.OctetString, Const(""))
		o.add(col(6), gosnmp.Integer, Const(1))
		o.add(col(7), gosnmp.OctetString, Const(k.remote.String()))
		o.add(col(8), gosnmp.OctetString, octets(k.remote))
		o.add(col(9), gosnmp.OctetString, Const(""))
		o.add(col(10), gosnmp.Integer, Const(1)) // main
		o.add(col(11), gosnmp.Integer, Const(6))
		o.add(col(12), gosnmp.Integer, Const(k.aes))
		o.add(col(13), gosnmp.Integer, Const(3)) // sha
		o.add(col(14), gosnmp.Integer, Const(2)) // preSharedKey
		o.add(col(15), gosnmp.Integer, Const(ikeLife))
		o.add(col(16), gosnmp.Integer, active(k.since))
		o.add(col(17), gosnmp.Integer, Const(ikeLife*95/100))
		o.add(col(18), gosnmp.Counter32, renewed(k.since, ikeLife))
		o.add(col(19), gosnmp.Counter32, in)
		o.add(col(20), gosnmp.Counter32, part(gosnmp.Counter32, in, func(n float64) float64 { return n / 90 }))
		o.add(col(21), gosnmp.Counter32, Const(uint32(0)))
		o.add(col(27), gosnmp.Counter32, out)
		o.add(col(28), gosnmp.Counter32, part(gosnmp.Counter32, out, func(n float64) float64 { return n / 90 }))
		o.add(col(29), gosnmp.Counter32, Const(uint32(0)))
		o.add(col(35), gosnmp.Integer, Const(1)) // active
	}
	for i, t := range tunnels {
		addCiscoTunnel(o, seed+42000+100*uint64(i), wan, t)
	}
}

func addCiscoTunnel(o *objects, seed uint64, wan netip.Addr, t ciscoSA) {
	const phase2 = "1.3.6.1.4.1.9.9.171.1.3."
	col := func(c int) string { return fmt.Sprintf(phase2+"2.1.%d.%d", c, t.index) }
	mode := 1 // tunnel
	if t.transport {
		mode = 2
	}
	pairs := 1
	if t.rekeying {
		pairs = 2
	}
	o.add(col(2), gosnmp.Integer, Const(t.ike))
	alive := 1
	if t.ike < 1000 {
		alive = 2 // false: its IKE SA ended
	}
	o.add(col(3), gosnmp.Integer, Const(alive))
	o.add(col(4), gosnmp.OctetString, octets(wan))
	o.add(col(5), gosnmp.OctetString, octets(t.remote))
	o.add(col(6), gosnmp.Integer, Const(1)) // ike
	o.add(col(7), gosnmp.Integer, Const(mode))
	o.add(col(8), gosnmp.Integer, Const(4_608_000)) // kilobytes
	o.add(col(9), gosnmp.Integer, Const(ipsecLife))
	o.add(col(10), gosnmp.Integer, active(t.since))
	o.add(col(11), gosnmp.Integer, Const(4_608_000*95/100))
	o.add(col(12), gosnmp.Integer, Const(ipsecLife*95/100))
	o.add(col(13), gosnmp.Counter32, renewed(t.since, ipsecLife))
	o.add(col(14), gosnmp.Counter32, renewed(t.since, ipsecLife))
	o.add(col(15), gosnmp.Gauge32, Const(uint32(2*pairs)))
	for _, first := range []int{16, 21} { // in, then out
		o.add(col(first), gosnmp.Integer, Const(t.dh))
		o.add(col(first+1), gosnmp.Integer, Const(t.encrypt))
		o.add(col(first+2), gosnmp.Integer, Const(1)) // no AH
		o.add(col(first+3), gosnmp.Integer, Const(3)) // hmacSha
		o.add(col(first+4), gosnmp.Integer, Const(1))
	}
	for k, first := range []int{26, 39} {
		s := Swing{Depth: 0.6, Period: 11 * time.Minute, Seed: seed + uint64(k)}
		rate := t.rate
		if k == 1 {
			if rate = t.sent; rate == 0 {
				rate = t.rate / 2
			}
		}
		start := uint64(max(rate, t.rate) * t.since.Seconds() * (0.6 + 0.6*unit(seed+10+uint64(k))))
		carried := Counter64(rate, start, s)
		packets := part(gosnmp.Counter32, carried, func(n float64) float64 { return math.Mod(n/620, 1<<32) })
		wraps := part(gosnmp.Counter32, carried, func(n float64) float64 { return n / (1 << 32) })
		for _, c := range []int{first, first + 3} { // on the wire, then after decompression
			o.add(col(c), gosnmp.Counter32, Counter(rate, start, s))
			o.add(col(c+1), gosnmp.Counter64, carried)
			o.add(col(c+2), gosnmp.Counter32, wraps)
		}
		o.add(col(first+6), gosnmp.Counter32, packets)
		o.add(col(first+7), gosnmp.Counter32, Const(uint32(3*(1-k)))) // dropped
		at := first + 8
		if k == 0 {
			o.add(col(at), gosnmp.Counter32, Const(uint32(2))) // replays
			at++
		}
		o.add(col(at), gosnmp.Counter32, packets) // authenticated
		o.add(col(at+1), gosnmp.Counter32, Const(uint32(0)))
		o.add(col(at+2), gosnmp.Counter32, packets) // decrypted or encrypted
		o.add(col(at+3), gosnmp.Counter32, Const(uint32(0)))
	}
	o.add(col(51), gosnmp.Integer, Const(1)) // active

	side := func(at func(int) string, first int, p netip.Prefix, protocol int) {
		kind, end := 3, netip.AddrFrom4(mask4(p.Bits())) // ipSubnet, with its mask
		if p.IsSingleIP() {
			kind, end = 1, p.Addr()
		}
		o.add(at(first), gosnmp.OctetString, Const(""))
		o.add(at(first+1), gosnmp.Integer, Const(kind))
		o.add(at(first+2), gosnmp.OctetString, octets(p.Masked().Addr()))
		o.add(at(first+3), gosnmp.OctetString, octets(end))
		o.add(at(first+4), gosnmp.Integer, Const(protocol))
		o.add(at(first+5), gosnmp.Integer, Const(0))
	}
	for i, n := range t.networks {
		at := func(c int) string { return fmt.Sprintf(phase2+"3.1.%d.%d.%d", c, t.index, i+1) }
		side(at, 2, n.local, n.protocol)
		side(at, 8, n.remote, n.protocol)
	}
	for i := range 2 * pairs {
		at := func(c int) string { return fmt.Sprintf(phase2+"4.1.%d.%d.%d", c, t.index, i+1) }
		ago, status := i/2, 1
		if ago > 0 {
			status = 2 // expiring: the keys before the present ones
		}
		o.add(at(2), gosnmp.Integer, Const(1+i%2)) // in, out
		o.add(at(3), gosnmp.Gauge32, derived{typ: gosnmp.Gauge32, f: func(c clock) any {
			keys := uint64((t.since.Seconds() + elapsed(c)) / ipsecLife)
			// Below 256 the numbers are IANA's.
			return uint32(mix(seed+uint64(i%2)+2*(keys-uint64(ago)))>>32) | 1<<12
		}})
		o.add(at(4), gosnmp.Integer, Const(2)) // esp
		o.add(at(5), gosnmp.Integer, Const(status))
	}
}

// mask4 is the IPv4 mask of a length.
func mask4(bits int) [4]byte {
	m := uint32(math.MaxUint32) << (32 - bits)
	return [4]byte{byte(m >> 24), byte(m >> 16), byte(m >> 8), byte(m)}
}

// addFortinetIPSec gives a FortiGate its site-to-site tunnels, one phase 1 with
// two phase 2 and one that is down, and a router that dialled in.
func addFortinetIPSec(o *objects, id Identity, wan netip.Addr, lan netip.Prefix) {
	const vpn = "1.3.6.1.4.1.12356.101.12."
	seed := id.Seed
	last := func(p netip.Prefix) string { return hostIn(p, (1<<(32-p.Bits()))-1).String() }
	first := func(p netip.Prefix) string { return p.Masked().Addr().String() }
	// left is what remains of the present keys.
	left := func(life int) Reading {
		return derived{typ: gosnmp.Gauge32, f: func(c clock) any {
			return uint32(life - int(elapsed(c)+unit(seed+32200)*float64(life))%life)
		}}
	}
	type phase2 struct {
		tunnel, phase2 int
		name, part     string
		remote         netip.Addr
		local, far     netip.Prefix
		up             bool
		rate, sent     float64
	}
	tunnels := []phase2{
		{1, 1, "to-hq", "to-hq-p2", isrWAN, lan, hqNet, true, 180_000, 72_000},
		{1, 2, "to-hq", "to-hq-dmz", isrWAN, dmzNet, hqNet, true, 36_000, 14_400},
		{2, 1, "to-store-12", "to-store-12-p2", storeGateway, lan, storeNet, false, 0, 0},
	}
	if own, none := id.tunnels(); !none {
		if tunnels = nil; len(own) == 0 {
			o.add(vpn+"1.1.0", gosnmp.Integer, Const(0)) // fgVpnTunnelUpCount
			return
		}
		lan = sitePrefix(id.Site)
		for i, t := range own {
			tunnels = append(tunnels, phase2{i + 1, 1, t.Name, t.Name + "-p2", t.Remote, t.Local, t.Far, t.Up, t.In, t.Out})
		}
	}
	up := 0
	for i, t := range tunnels {
		col := func(c int) string { return fmt.Sprintf(vpn+"2.2.1.%d.%d.%d", c, t.tunnel, t.phase2) } // fgVpnTunTable
		n := 60 + uint64(i)*4
		s := Swing{Depth: 0.6, Period: 11 * time.Minute, Seed: seed + 32000 + n}
		status := 1 // down
		var in, out, keys Reading = Const(uint64(0)), Const(uint64(0)), Const(uint32(0))
		if t.up {
			up++
			status = 2
			in = Counter64(t.rate, uint64(1e8*unit(seed+32100+n)), s)
			out = Counter64(t.sent, uint64(1e8*unit(seed+32101+n)), s)
			keys = left(43_200)
		}
		o.add(col(2), gosnmp.OctetString, Const(t.name))
		o.add(col(3), gosnmp.OctetString, Const(t.part))
		o.add(col(4), gosnmp.IPAddress, Const(t.remote.String()))
		o.add(col(5), gosnmp.Integer, Const(500))
		o.add(col(6), gosnmp.IPAddress, Const(wan.String()))
		o.add(col(7), gosnmp.Integer, Const(500))
		o.add(col(8), gosnmp.IPAddress, Const(first(t.local)))
		o.add(col(9), gosnmp.IPAddress, Const(last(t.local)))
		o.add(col(10), gosnmp.Integer, Const(0))
		o.add(col(11), gosnmp.IPAddress, Const(first(t.far)))
		o.add(col(12), gosnmp.IPAddress, Const(last(t.far)))
		o.add(col(13), gosnmp.Integer, Const(0))
		o.add(col(14), gosnmp.Integer, Const(0))
		o.add(col(15), gosnmp.Gauge32, Const(uint32(43_200)))
		o.add(col(16), gosnmp.Gauge32, Const(uint32(0)))
		o.add(col(17), gosnmp.Gauge32, keys)
		o.add(col(18), gosnmp.Counter64, in)
		o.add(col(19), gosnmp.Counter64, out)
		o.add(col(20), gosnmp.Integer, Const(status))
		o.add(col(21), gosnmp.Integer, Const(1)) // VDOM root
	}
	dial := func(c int) string { return fmt.Sprintf(vpn+"2.1.1.%d.1", c) } // fgVpnDialupTable
	s := Swing{Depth: 0.6, Period: 7 * time.Minute, Seed: seed + 32300}
	o.add(dial(2), gosnmp.IPAddress, Const("192.0.2.61"))
	o.add(dial(3), gosnmp.Integer, Const(43_200))
	o.add(dial(4), gosnmp.Integer, part(gosnmp.Integer, left(43_200), func(n float64) float64 { return n }))
	o.add(dial(5), gosnmp.IPAddress, Const("10.61.0.0"))
	o.add(dial(6), gosnmp.IPAddress, Const("255.255.255.0"))
	o.add(dial(7), gosnmp.IPAddress, Const(first(lan)))
	o.add(dial(8), gosnmp.Integer, Const(1))
	o.add(dial(9), gosnmp.Counter64, Counter64(5_000, uint64(4e7*unit(seed+32301)), s))
	o.add(dial(10), gosnmp.Counter64, Counter64(14_000, uint64(9e7*unit(seed+32302)), s))
	o.add(vpn+"1.1.0", gosnmp.Integer, Const(up+1)) // fgVpnTunnelUpCount
}
