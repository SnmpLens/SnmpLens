package vpn

import (
	"net/netip"

	"SnmpLens/pkg/netaddr"
)

// FORTINET-FORTIGATE-MIB: a table of the tunnels configured, up or down, and one
// of those dialled into the device. It has neither the IKE SAs nor the SPIs, so
// none are made up. Each table has a newer form (May 2020) whose addresses are of
// either family.

var upDown = []string{"down", "up"}

// fortinetTunnel is the columns of one of the two forms of the tunnels' table.
type fortinetTunnel struct {
	key                                                string
	phase1, phase2, remote, remotePort                 int
	local, localPort                                   int
	srcFrom, srcTo, srcPort, dstFrom, dstTo, dstPort   int
	protocol, seconds, bytes, timeout, in, out, status int
	domain                                             int
}

var (
	fortinetTunnel1 = fortinetTunnel{key: "fgVpnTunTable.", phase1: 2, phase2: 3, remote: 4, remotePort: 5, local: 6, localPort: 7,
		srcFrom: 8, srcTo: 9, srcPort: 10, dstFrom: 11, dstTo: 12, dstPort: 13, protocol: 14, seconds: 15, bytes: 16, timeout: 17,
		in: 18, out: 19, status: 20, domain: 21}
	fortinetTunnel2 = fortinetTunnel{key: "fgVpn2TunTable.", phase1: 2, phase2: 3, remote: 5, remotePort: 6, local: 8, localPort: 9,
		srcFrom: 11, srcTo: 13, srcPort: 14, dstFrom: 16, dstTo: 18, dstPort: 19, protocol: 20, seconds: 21, bytes: 22, timeout: 23,
		in: 24, out: 25, status: 26, domain: 27}
)

func (c fortinetTunnel) columns() []int {
	return []int{c.phase1, c.phase2, c.remote, c.remotePort, c.local, c.localPort, c.srcFrom, c.srcTo, c.srcPort, c.dstFrom, c.dstTo, c.dstPort,
		c.protocol, c.seconds, c.bytes, c.timeout, c.in, c.out, c.status, c.domain}
}

func (c fortinetTunnel) brief() []int {
	return []int{c.phase1, c.phase2, c.remote, c.local, c.srcFrom, c.srcTo, c.dstFrom, c.dstTo, c.protocol, c.in, c.out, c.status}
}

func readFortinetTunnel(c fortinetTunnel) func(*Table, row) bool {
	return func(t *Table, r row) bool {
		// One number before February 2021, the phase 2's beside it since.
		if n := len(r.arcs()); n != 1 && n != 2 {
			return false
		}
		e := Entry{Kind: Tunnel, Key: c.key + r.Instance, ID: r.Instance, Local: r.peer(c.local), Remote: r.peer(c.remote), Active: -1,
			LocalPort: r.port(c.localPort), RemotePort: r.port(c.remotePort), Status: r.word(c.status, upDown), In: r.count(c.in), Out: r.count(c.out)}
		e.Name, _ = r.text(c.phase1)
		e.Part, _ = r.text(c.phase2)
		switch e.Status.N {
		case 1:
			e.State = Down
		case 2:
			e.State = Up
		}
		if s := (Selector{Local: Range{r.address(c.srcFrom), r.address(c.srcTo)}, Remote: Range{r.address(c.dstFrom), r.address(c.dstTo)}}); s.Local.From.IsValid() || s.Remote.From.IsValid() {
			s.Protocol, s.LocalPort, s.RemotePort = r.port(c.protocol), r.port(c.srcPort), r.port(c.dstPort)
			e.Selectors = []Selector{s}
		}
		e.Facts = []Fact{r.counted(Lifetime, c.seconds, 1), r.counted(LifeSize, c.bytes, 1), r.counted(Timeout, c.timeout, 1), r.counted(Domain, c.domain, 1)}
		t.add(e)
		return true
	}
}

// readFortinetDialup reads a peer that dialled in. The networks are named from
// the peer's side: the source is its own, given with a mask, and the destination
// the device's, an address with no length.
func readFortinetDialup(t *Table, r row) bool {
	if len(r.arcs()) != 1 {
		return false
	}
	local := r.address(7)
	t.add(r.dialup("fgVpnDialupTable.", r.peer(2), Range{local, local}, masked(r.address(5), r.address(6)), 9, 10,
		r.counted(Lifetime, 3, 1), r.counted(NextKeys, 4, 1), r.counted(Domain, 8, 1)))
	return true
}

func readFortinetDialup2(t *Table, r row) bool {
	if len(r.arcs()) != 1 {
		return false
	}
	e := r.dialup("fgVpn2DialupTable.", r.peer(3), Range{r.address(11), r.address(13)}, Range{r.address(7), r.address(9)}, 14, 15,
		r.counted(Lifetime, 4, 1), r.counted(NextKeys, 5, 1), r.counted(Domain, 17, 1))
	e.Name, _ = r.text(16)
	t.add(e)
	return true
}

// dialup is a tunnel somebody opened. The table has no status: a row is there
// while its peer is connected, and that is all it says.
func (r row) dialup(key string, remote netip.Addr, local, far Range, in, out int, facts ...Fact) Entry {
	e := Entry{Kind: Tunnel, Dialup: true, Key: key + r.Instance, ID: r.Instance, Remote: remote, Active: -1, In: r.count(in), Out: r.count(out), Facts: facts}
	if local.From.IsValid() || far.From.IsValid() {
		e.Selectors = []Selector{{Local: local, Remote: far}}
	}
	return e
}

func readVirtualDomain(t *Table, r row) bool {
	at := r.arcs()
	name, ok := r.text(2)
	if len(at) != 1 || !ok {
		return false
	}
	if t.vdoms == nil {
		t.vdoms = map[int64]string{}
	}
	t.vdoms[int64(at[0])] = name
	return true
}

// port is a port or a protocol, 0 for any and for one that is not given.
func (r row) port(column int) int {
	n, _ := r.number(column)
	return int(n)
}

// masked is the network an address is in by a mask. What is no mask is the end
// of a range: a device may write either. A mask of zeros beside an address is one
// that was not given, and not every address there is.
func masked(a, mask netip.Addr) Range {
	if !a.IsValid() || a.BitLen() != mask.BitLen() || mask.IsUnspecified() && !a.IsUnspecified() {
		return Range{a, a}
	}
	if bits, ok := maskBits(mask); ok {
		p := netip.PrefixFrom(a, bits).Masked()
		return Range{p.Addr(), netaddr.LastOf(p)}
	}
	return Range{a, mask}
}

// maskBits is the length a mask is the mask of.
func maskBits(mask netip.Addr) (int, bool) {
	bits, ended := 0, false
	for _, b := range mask.AsSlice() {
		for i := 7; i >= 0; i-- {
			switch on := b>>i&1 == 1; {
			case on && ended:
				return 0, false
			case on:
				bits++
			default:
				ended = true
			}
		}
	}
	return bits, true
}
