package simulator

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"time"

	"github.com/gosnmp/gosnmp"
)

// The tunnels block: the IPsec tunnels a router or a firewall has with other sites, as
// its make's own MIB says them. A device of a network made at once has those the bench
// gives it instead (tunnels.go), and the block says how.

type customTunnels struct {
	// MIB is the make's.
	MIB string `json:"mib"`
	// While is a formula: they are all down while it is 0, the line they go over
	// being cut.
	While  string         `json:"while"`
	List   []customTunnel `json:"list"`
	Dialup *customDialup  `json:"dialup"`
}

// customTunnel is one, with the device at Peer.
type customTunnel struct {
	Name string     `json:"name"`
	Peer netip.Addr `json:"peer"`
	Up   whether    `json:"up"`
	// Hours is for how long it had been there when the device started.
	Hours    float64         `json:"hours"`
	Networks []customCarried `json:"networks"`
	// Encryption and Group are the numbers the MIB has for the algorithm and for the
	// Diffie-Hellman group.
	Encryption int `json:"encryption"`
	Group      int `json:"group"`
	// Transport is one between the two devices themselves, with the Protocol it
	// carries; Rekeying has the keys before the present ones still there; Orphan is
	// one whose IKE session has ended.
	Transport bool `json:"transport"`
	Protocol  int  `json:"protocol"`
	Rekeying  bool `json:"rekeying"`
	Orphan    bool `json:"orphan"`
}

// customCarried is two networks a tunnel joins: the device's own when Local does not
// say.
type customCarried struct {
	Name            string       `json:"name"`
	Local           netip.Prefix `json:"local"`
	Remote          netip.Prefix `json:"remote"`
	InOctetsPerSec  float64      `json:"inOctetsPerSec"`
	OutOctetsPerSec float64      `json:"outOctetsPerSec"`
}

// customDialup is a device that dials in, its address given by nobody in advance.
type customDialup struct {
	Peer            netip.Addr   `json:"peer"`
	Network         netip.Prefix `json:"network"`
	InOctetsPerSec  float64      `json:"inOctetsPerSec"`
	OutOctetsPerSec float64      `json:"outOctetsPerSec"`
}

// The MIBs a tunnel is said in.
const (
	tunnelsCisco    = "cisco"    // CISCO-IPSEC-FLOW-MONITOR-MIB, which lists what is up
	tunnelsFortinet = "fortinet" // FORTINET-FORTIGATE-MIB, which lists them all
)

const maxTunnels, maxCarried = 32, 8

type tunnels struct {
	customTunnels
	open switched
	up   []switched
	wan  *customNetwork
}

func (m *liveModel) compileTunnels(in *customTunnels, n *customNetwork) (*tunnels, error) {
	if in == nil {
		return nil, nil
	}
	switch {
	case n == nil || !n.Router:
		return nil, errors.New("tunnels: they are of a \"network\" that is a \"router\"'s")
	case in.MIB != tunnelsCisco && in.MIB != tunnelsFortinet:
		return nil, fmt.Errorf("tunnels: \"mib\" is %q or %q, not %q", tunnelsCisco, tunnelsFortinet, in.MIB)
	case len(in.List) > maxTunnels:
		return nil, fmt.Errorf("tunnels: at most %d", maxTunnels)
	}
	out := &tunnels{customTunnels: *in, open: switched{is: true}, wan: n}
	var err error
	if in.While != "" {
		if out.open, err = m.following(whether{formula: in.While}); err != nil {
			return nil, fmt.Errorf("tunnels: %w", err)
		}
	}
	rate := func(rates ...float64) bool {
		for _, r := range rates {
			if !(r >= 0 && r <= maxCustomRate) {
				return false
			}
		}
		return true
	}
	four := func(p netip.Prefix) bool { return p.IsValid() && p.Addr().Is4() && p == p.Masked() }
	for i, t := range in.List {
		at := fmt.Sprintf("tunnels: list[%d]", i)
		switch {
		case t.Name == "" || len(t.Name) > 35:
			return nil, fmt.Errorf("%s: a \"name\" is 1 to 35 octets", at)
		case !t.Peer.Is4():
			return nil, fmt.Errorf("%s: \"peer\" is the IPv4 address of the other end", at)
		case !(t.Hours >= 0 && t.Hours <= 5000):
			return nil, fmt.Errorf("%s: \"hours\" is 0 to 5000", at)
		case t.Encryption < 0 || t.Encryption > 255 || t.Group < 0 || t.Group > 255 || t.Protocol < 0 || t.Protocol > 255:
			return nil, fmt.Errorf("%s: \"encryption\", \"group\" and \"protocol\" are 0 to 255", at)
		case t.Transport == (len(t.Networks) > 0 && t.Networks[0].Remote.IsValid()) || len(t.Networks) > maxCarried:
			return nil, fmt.Errorf("%s: a tunnel has 1 to %d \"networks\", with their \"remote\" unless it is a \"transport\"", at, maxCarried)
		}
		for _, c := range t.Networks {
			if c.Local.IsValid() && !four(c.Local) || !t.Transport && !four(c.Remote) {
				return nil, fmt.Errorf("%s: \"local\" and \"remote\" are IPv4 networks, as 10.0.0.0/16", at)
			}
			if !rate(c.InOctetsPerSec, c.OutOctetsPerSec) {
				return nil, fmt.Errorf("%s: a rate is 0 to %g per second", at, float64(maxCustomRate))
			}
		}
		up, err := m.following(t.Up)
		if err != nil {
			return nil, fmt.Errorf("%s: \"up\": %w", at, err)
		}
		out.up = append(out.up, up)
	}
	if d := in.Dialup; d != nil && (in.MIB != tunnelsFortinet || !d.Peer.Is4() || !four(d.Network) || !rate(d.InOctetsPerSec, d.OutOctetsPerSec)) {
		return nil, fmt.Errorf("tunnels: a \"dialup\" has a \"peer\" and a \"network\", and is of a \"mib\": %q", tunnelsFortinet)
	}
	return out, nil
}

// tunnel is one as the device has it now.
type tunnel struct {
	name    string
	remote  netip.Addr
	up      bool
	since   aged
	carried []customCarried
	is      customTunnel
}

// own are the tunnels of the device id is, whose network is lan, and wan the address
// they leave from.
func (t *tunnels) own(id Identity, lan netip.Prefix, at *liveView) (out []tunnel, wan netip.Addr) {
	wan = lan.Addr()
	if a := t.wan.wan(id); a.IsValid() {
		wan = a.Addr()
	}
	open := t.open.at(at)
	if bench, none := id.tunnels(); !none {
		for _, b := range bench {
			out = append(out, tunnel{name: b.Name, remote: b.Remote, up: b.Up && open,
				since:   aged{before: time.Duration(2+unit(b.Seed+2)*300) * time.Hour, by: []*formula{t.open.by}},
				is:      customTunnel{Encryption: 6, Group: 6},
				carried: []customCarried{{Name: b.Name + "-p2", Local: b.Local, Remote: b.Far, InOctetsPerSec: b.In, OutOctetsPerSec: b.Out}}})
		}
		return out, wan
	}
	for i, c := range t.List {
		n := tunnel{name: c.Name, remote: c.Peer, up: open && t.up[i].at(at), is: c,
			since: aged{before: time.Duration(c.Hours * float64(time.Hour)), by: []*formula{t.open.by, t.up[i].by}}}
		for k, x := range c.Networks {
			if !x.Local.IsValid() {
				x.Local = lan
			}
			x.Name = cmp.Or(x.Name, c.Name+"-p2")
			if k > 0 && c.Networks[k].Name == "" {
				x.Name += "-" + strconv.Itoa(k+1)
			}
			n.carried = append(n.carried, x)
		}
		out = append(out, n)
	}
	return out, wan
}

// interfaces are those the tunnels of the bench are on a FortiGate, which the routes
// there go by.
func (t *tunnels) interfaces(id Identity, ifs []iface, at *liveView) (out []iface) {
	if t == nil || t.MIB != tunnelsFortinet {
		return nil
	}
	first := 20
	for _, f := range ifs {
		first = max(first, f.index+1)
	}
	bench, _ := id.tunnels()
	for i, b := range bench {
		out = append(out, iface{index: first + i, descr: b.Name, ifType: ifTypeTunnel, mtu: 1420, up: b.Up && t.open.at(at), inRate: b.In, outRate: b.Out})
	}
	return out
}

func (t *tunnels) add(o *objects, id Identity, lan netip.Prefix, at *liveView) {
	if t == nil {
		return
	}
	own, wan := t.own(id, lan, at)
	if t.MIB == tunnelsCisco {
		addCiscoIPSec(o, id.Seed, wan, own)
		return
	}
	if _, none := id.tunnels(); !none {
		lan = sitePrefix(id.Site)
	}
	dialup := t.Dialup
	if len(own) == 0 {
		dialup = nil
	}
	addFortinetIPSec(o, id.Seed, wan, lan, own, dialup)
}

const (
	ikeLife   = 86_400
	ipsecLife = 3_600
)

// octets is an address as CISCO-IPSEC-TC's IPSIpAddress writes it.
func octets(a netip.Addr) Reading { return Const(string(a.AsSlice())) }

// active is a TimeInterval, the hundredths of a second something has been there.
func (a aged) active() Reading {
	return derived{typ: gosnmp.Integer, f: func(c clock) any { return int(min(a.at(c)*100, math.MaxInt32)) }}
}

// renewed counts how many times something that lasts life seconds was made
// again.
func (a aged) renewed(life float64) Reading {
	return derived{typ: gosnmp.Counter32, f: func(c clock) any { return uint32(a.at(c) / life) }}
}

// part is one count worked out from another.
func part(t gosnmp.Asn1BER, of Reading, f func(float64) float64) Reading {
	return derived{typ: t, f: func(c clock) any { return as(t, math.Floor(f(number(of, c)))) }}
}

// addCiscoIPSec gives a router its IKE SAs and the tunnels under them. As the MIB has
// it, only what is up is listed.
func addCiscoIPSec(o *objects, seed uint64, wan netip.Addr, own []tunnel) {
	const flow = "1.3.6.1.4.1.9.9.171.1."
	ikes, active := 0, 0
	for i, t := range own {
		if !t.up {
			continue
		}
		active++
		ike := 1001 + i
		if t.is.Orphan {
			ike = 990 - i
		}
		addCiscoTunnel(o, seed+42000+100*uint64(i), wan, 2001+i, ike, t)
		if t.is.Orphan {
			continue
		}
		ikes++
		col := func(c int) string { return fmt.Sprintf(flow+"2.3.1.%d.%d", c, ike) }
		s := Swing{Depth: 0.3, Period: 20 * time.Minute, Seed: seed + 41000 + uint64(i)}
		in, out := Counter(3, 40_000, s), Counter(3, 39_000, s)
		o.add(col(2), gosnmp.Integer, Const(1)) // ipAddrPeer
		o.add(col(3), gosnmp.OctetString, Const(wan.String()))
		o.add(col(4), gosnmp.OctetString, octets(wan))
		o.add(col(5), gosnmp.OctetString, Const(""))
		o.add(col(6), gosnmp.Integer, Const(1))
		o.add(col(7), gosnmp.OctetString, Const(t.remote.String()))
		o.add(col(8), gosnmp.OctetString, octets(t.remote))
		o.add(col(9), gosnmp.OctetString, Const(""))
		o.add(col(10), gosnmp.Integer, Const(1)) // main
		o.add(col(11), gosnmp.Integer, Const(6))
		o.add(col(12), gosnmp.Integer, Const(cmp.Or(t.is.Encryption, 6)))
		o.add(col(13), gosnmp.Integer, Const(3)) // sha
		o.add(col(14), gosnmp.Integer, Const(2)) // preSharedKey
		o.add(col(15), gosnmp.Integer, Const(ikeLife))
		o.add(col(16), gosnmp.Integer, t.since.active())
		o.add(col(17), gosnmp.Integer, Const(ikeLife*95/100))
		o.add(col(18), gosnmp.Counter32, t.since.renewed(ikeLife))
		o.add(col(19), gosnmp.Counter32, in)
		o.add(col(20), gosnmp.Counter32, part(gosnmp.Counter32, in, func(n float64) float64 { return n / 90 }))
		o.add(col(21), gosnmp.Counter32, Const(uint32(0)))
		o.add(col(27), gosnmp.Counter32, out)
		o.add(col(28), gosnmp.Counter32, part(gosnmp.Counter32, out, func(n float64) float64 { return n / 90 }))
		o.add(col(29), gosnmp.Counter32, Const(uint32(0)))
		o.add(col(35), gosnmp.Integer, Const(1)) // active
	}
	o.add(flow+"2.1.1.0", gosnmp.Gauge32, Const(uint32(ikes)))   // cikeGlobalActiveTunnels
	o.add(flow+"3.1.1.0", gosnmp.Gauge32, Const(uint32(active))) // cipSecGlobalActiveTunnels
}

// addCiscoTunnel is one, under its IKE SA or going on without it until its own keys end.
func addCiscoTunnel(o *objects, seed uint64, wan netip.Addr, index, ike int, t tunnel) {
	const phase2 = "1.3.6.1.4.1.9.9.171.1.3."
	col := func(c int) string { return fmt.Sprintf(phase2+"2.1.%d.%d", c, index) }
	mode := 1 // tunnel
	if t.is.Transport {
		mode = 2
	}
	pairs := 1
	if t.is.Rekeying {
		pairs = 2
	}
	o.add(col(2), gosnmp.Integer, Const(ike))
	alive := 1
	if t.is.Orphan {
		alive = 2 // false: its IKE SA ended
	}
	o.add(col(3), gosnmp.Integer, Const(alive))
	o.add(col(4), gosnmp.OctetString, octets(wan))
	o.add(col(5), gosnmp.OctetString, octets(t.remote))
	o.add(col(6), gosnmp.Integer, Const(1)) // ike
	o.add(col(7), gosnmp.Integer, Const(mode))
	o.add(col(8), gosnmp.Integer, Const(4_608_000)) // kilobytes
	o.add(col(9), gosnmp.Integer, Const(ipsecLife))
	o.add(col(10), gosnmp.Integer, t.since.active())
	o.add(col(11), gosnmp.Integer, Const(4_608_000*95/100))
	o.add(col(12), gosnmp.Integer, Const(ipsecLife*95/100))
	o.add(col(13), gosnmp.Counter32, t.since.renewed(ipsecLife))
	o.add(col(14), gosnmp.Counter32, t.since.renewed(ipsecLife))
	o.add(col(15), gosnmp.Gauge32, Const(uint32(2*pairs)))
	for _, first := range []int{16, 21} { // in, then out
		o.add(col(first), gosnmp.Integer, Const(cmp.Or(t.is.Group, 6)))
		o.add(col(first+1), gosnmp.Integer, Const(cmp.Or(t.is.Encryption, 6)))
		o.add(col(first+2), gosnmp.Integer, Const(1)) // no AH
		o.add(col(first+3), gosnmp.Integer, Const(3)) // hmacSha
		o.add(col(first+4), gosnmp.Integer, Const(1))
	}
	var rates [2]float64
	for _, n := range t.carried {
		rates[0] += n.InOctetsPerSec
		rates[1] += n.OutOctetsPerSec
	}
	for k, first := range []int{26, 39} {
		s := Swing{Depth: 0.6, Period: 11 * time.Minute, Seed: seed + uint64(k)}
		rate := rates[k]
		start := uint64(max(rate, rates[0]) * t.since.before.Seconds() * (0.6 + 0.6*unit(seed+10+uint64(k))))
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
	for i, n := range t.carried {
		at := func(c int) string { return fmt.Sprintf(phase2+"3.1.%d.%d.%d", c, index, i+1) }
		if t.is.Transport {
			n.Local, n.Remote = netip.PrefixFrom(wan, 32), netip.PrefixFrom(t.remote, 32)
		}
		side(at, 2, n.Local, t.is.Protocol)
		side(at, 8, n.Remote, t.is.Protocol)
	}
	for i := range 2 * pairs {
		at := func(c int) string { return fmt.Sprintf(phase2+"4.1.%d.%d.%d", c, index, i+1) }
		ago, status := i/2, 1
		if ago > 0 {
			status = 2 // expiring: the keys before the present ones
		}
		o.add(at(2), gosnmp.Integer, Const(1+i%2)) // in, out
		o.add(at(3), gosnmp.Gauge32, derived{typ: gosnmp.Gauge32, f: func(c clock) any {
			keys := uint64(t.since.at(c) / ipsecLife)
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

// addFortinetIPSec gives a FortiGate its site-to-site tunnels, one phase 1 with a
// phase 2 for each pair of networks, up or down, and the router that dialled in.
func addFortinetIPSec(o *objects, seed uint64, wan netip.Addr, lan netip.Prefix, own []tunnel, dialup *customDialup) {
	const vpn = "1.3.6.1.4.1.12356.101.12."
	last := func(p netip.Prefix) string { return hostIn(p, (1<<(32-p.Bits()))-1).String() }
	first := func(p netip.Prefix) string { return p.Masked().Addr().String() }
	// left is what remains of the present keys.
	left := func(life int) Reading {
		return derived{typ: gosnmp.Gauge32, f: func(c clock) any {
			return uint32(life - int(elapsed(c)+unit(seed+32200)*float64(life))%life)
		}}
	}
	up, i := 0, 0
	each := func(tunnel, phase2 int, t tunnel, c customCarried) {
		col := func(c int) string { return fmt.Sprintf(vpn+"2.2.1.%d.%d.%d", c, tunnel, phase2) } // fgVpnTunTable
		n := 60 + uint64(i)*4
		i++
		s := Swing{Depth: 0.6, Period: 11 * time.Minute, Seed: seed + 32000 + n}
		status := 1 // down
		var in, out, keys Reading = Const(uint64(0)), Const(uint64(0)), Const(uint32(0))
		if t.up {
			up++
			status = 2
			in = Counter64(c.InOctetsPerSec, uint64(1e8*unit(seed+32100+n)), s)
			out = Counter64(c.OutOctetsPerSec, uint64(1e8*unit(seed+32101+n)), s)
			keys = left(43_200)
		}
		o.add(col(2), gosnmp.OctetString, Const(t.name))
		o.add(col(3), gosnmp.OctetString, Const(c.Name))
		o.add(col(4), gosnmp.IPAddress, Const(t.remote.String()))
		o.add(col(5), gosnmp.Integer, Const(500))
		o.add(col(6), gosnmp.IPAddress, Const(wan.String()))
		o.add(col(7), gosnmp.Integer, Const(500))
		o.add(col(8), gosnmp.IPAddress, Const(first(c.Local)))
		o.add(col(9), gosnmp.IPAddress, Const(last(c.Local)))
		o.add(col(10), gosnmp.Integer, Const(0))
		o.add(col(11), gosnmp.IPAddress, Const(first(c.Remote)))
		o.add(col(12), gosnmp.IPAddress, Const(last(c.Remote)))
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
	for k, t := range own {
		for j, c := range t.carried {
			each(k+1, j+1, t, c)
		}
	}
	if dialup == nil {
		o.add(vpn+"1.1.0", gosnmp.Integer, Const(up)) // fgVpnTunnelUpCount
		return
	}
	dial := func(c int) string { return fmt.Sprintf(vpn+"2.1.1.%d.1", c) } // fgVpnDialupTable
	s := Swing{Depth: 0.6, Period: 7 * time.Minute, Seed: seed + 32300}
	o.add(dial(2), gosnmp.IPAddress, Const(dialup.Peer.String()))
	o.add(dial(3), gosnmp.Integer, Const(43_200))
	o.add(dial(4), gosnmp.Integer, part(gosnmp.Integer, left(43_200), func(n float64) float64 { return n }))
	o.add(dial(5), gosnmp.IPAddress, Const(first(dialup.Network)))
	o.add(dial(6), gosnmp.IPAddress, Const(maskOf(dialup.Network.Bits())))
	o.add(dial(7), gosnmp.IPAddress, Const(first(lan)))
	o.add(dial(8), gosnmp.Integer, Const(1))
	o.add(dial(9), gosnmp.Counter64, Counter64(dialup.InOctetsPerSec, uint64(4e7*unit(seed+32301)), s))
	o.add(dial(10), gosnmp.Counter64, Counter64(dialup.OutOctetsPerSec, uint64(9e7*unit(seed+32302)), s))
	o.add(vpn+"1.1.0", gosnmp.Integer, Const(up+1)) // fgVpnTunnelUpCount
}
