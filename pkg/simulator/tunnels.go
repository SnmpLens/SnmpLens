package simulator

import (
	"math"
	"net/netip"
	"strconv"
	"strings"
)

// The sites of a generated network may be joined by IPsec tunnels, over each
// one's own way to the Internet: the firewall of the head office has one with the
// router of each site that has any, and the two ends say the same of it.

// What a device is in the VPN of its network (Device.VPN).
const (
	// VPNHub has a tunnel with each of the others.
	VPNHub = "hub"
	// VPNSite has one with the hub, and VPNDown has one that is down.
	VPNSite = "site"
	VPNDown = "down"
)

// BenchTunnel is a tunnel seen from one of its ends.
type BenchTunnel struct {
	// Name is what the device calls it: the site it leads to.
	Name string
	// Remote is the address of the other end, on its way to the Internet.
	Remote netip.Addr
	// Local and Far are the networks on this side and on the other.
	Local, Far netip.Prefix
	Up         bool
	// In and Out are the octets a second it carries.
	In, Out float64
	// Seed is the tunnel's, the same at both ends.
	Seed uint64
}

// benchNet is every site there can be, and sitePrefix one of them.
var benchNet = netip.MustParsePrefix("10.0.0.0/8")

func sitePrefix(site int) netip.Prefix {
	return netip.PrefixFrom(benchPrefix(site, 0).Addr(), 16)
}

// wanPrefix is the way to the Internet of the router of a site: its address, the
// provider's being the one before it.
func wanPrefix(site int) netip.Prefix {
	return netip.PrefixFrom(netip.AddrFrom4([4]byte{198, 18, byte(site), 2}), 30)
}

// wanOf is the address a device has on its way to the Internet: its site's, or
// the one its model has.
func (id Identity) wanOf(own netip.Prefix) netip.Prefix {
	if id.Site > 0 {
		at := wanPrefix(id.Site)
		if id.second() {
			at = netip.PrefixFrom(hostIn(at, 6), at.Bits())
		}
		return at
	}
	return own
}

// second says that a router is there for when the first one of its site is not.
func (id Identity) second() bool {
	return id.Wiring != nil && id.Wiring.Shared != nil && !id.Wiring.Shared.First
}

// ownOf is an address the model gives every device made from it, as this one has
// it: another at each site, and for each of its routers.
func (id Identity) ownOf(a netip.Addr) netip.Addr {
	if id.Site == 0 {
		return a
	}
	b := a.As4()
	b[3] += byte(id.Site)
	if id.second() {
		b[2] ^= 1
	}
	return netip.AddrFrom4(b)
}

// tunnels are those the bench gives a device, and none says that it has those of
// its model: it is of no network.
func (id Identity) tunnels() (own []BenchTunnel, none bool) {
	if id.Wiring == nil || !id.Wiring.Only {
		return nil, true
	}
	return id.Wiring.Tunnels, false
}

// joined are two devices of the bench with a tunnel between them.
type joined struct {
	hub, site string
	up        bool
	// there and back are what the hub calls it, and the site.
	there, back string
}

// tunnels gives each member the tunnels it has, and returns the pairs.
func (p *planner) tunnels(devices []Device) (map[string][]BenchTunnel, []joined) {
	hubs := map[string]Device{}
	for _, d := range devices {
		if d.VPN == VPNHub && p.desc[d.ID] != nil {
			hubs[d.Network] = d
		}
	}
	out := map[string][]BenchTunnel{}
	var pairs []joined
	for _, d := range devices {
		hub, ok := hubs[d.Network]
		if !ok || d.VPN != VPNSite && d.VPN != VPNDown || p.desc[d.ID] == nil {
			continue
		}
		seed := deviceSeed(d.ID)
		in := 20_000 * math.Pow(12, unit(seed+1)) // 160 kbit/s to 1.9 Mbit/s
		out[hub.ID] = append(out[hub.ID], BenchTunnel{Name: hub.tunnelTo(d), Remote: wanPrefix(d.Site).Addr(), Local: benchNet, Far: sitePrefix(d.Site),
			Up: d.VPN == VPNSite, In: in * 0.4, Out: in, Seed: seed})
		out[d.ID] = append(out[d.ID], BenchTunnel{Name: d.tunnelTo(hub), Remote: wanPrefix(hub.Site).Addr(), Local: sitePrefix(d.Site), Far: benchNet,
			Up: d.VPN == VPNSite, In: in, Out: in * 0.4, Seed: seed})
		pairs = append(pairs, joined{hub.ID, d.ID, d.VPN == VPNSite, hub.tunnelTo(d), d.tunnelTo(hub)})
	}
	return out, pairs
}

// tunnelTo is what a device calls its tunnel with another: a FortiGate gives an
// interface fifteen characters at most.
func (d Device) tunnelTo(o Device) string {
	site, _, _ := strings.Cut(o.Location, ",")
	name := "to-" + Slug(site, "site-"+strconv.Itoa(o.Site))
	return name[:min(len(name), 15)]
}
