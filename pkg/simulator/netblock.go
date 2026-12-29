package simulator

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// customNetwork gives the device an address, drawn from its own identity so that
// two devices of the model have two, and with it the standard MIBs of a host's
// network: IP-MIB and the others of the stack. Cabled on the bench, it is given
// the bench's.
type customNetwork struct {
	// Interface is the index of the one that has the address, and Host which
	// machine of its network it is: one of 20 to 219 when it does not say.
	Interface int  `json:"interface"`
	Host      int  `json:"host"`
	Machines  *int `json:"machines"`
	// Address is one every such device has, instead, and VLAN one the bench has: the
	// device is the way out of that VLAN.
	Address netip.Prefix `json:"address"`
	VLAN    int          `json:"vlan"`
	// Addresses are those it has besides, Gateway where it sends the rest, the
	// first machine of its network unless it says.
	Addresses []customAddress `json:"addresses"`
	Gateway   machine         `json:"gateway"`
	// Router is one that forwards, and Routes what it knows beyond its networks.
	Router        bool               `json:"router"`
	Routes        []customRoute      `json:"routes"`
	TTL           int                `json:"ttl"`
	PacketsPerSec float64            `json:"packetsPerSec"`
	TCP           []customPort       `json:"tcp"`
	UDP           []customPort       `json:"udp"`
	Connections   []customConnection `json:"connections"`
	// CDP is a device that speaks Cisco's discovery protocol besides LLDP, and Kind
	// what it says there that it is.
	CDP  bool              `json:"cdp"`
	Kind oneOrMany[string] `json:"kind"`
	// CIDR is an agent that has the newer tables of routes and neighbours too, which
	// hold IPv6.
	CIDR bool `json:"inetTables"`

	// open says which of the connections there are, nil for one that always is.
	open []*formula
}

// customPort is a port something listens on, for as long as While is not 0.
type customPort struct {
	Port  uint16 `json:"port"`
	While string `json:"while"`
	open  *formula
}

func (p *customPort) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &p.Port) == nil {
		return nil
	}
	type plain customPort
	if err := decodeStrict(b, (*plain)(p)); err != nil {
		return fmt.Errorf("%s is neither a port nor a \"port\" with its \"while\": %w", clipped(b), err)
	}
	return nil
}

// listening are those of ports something listens on, with the device set as at says.
func listening(ports []customPort, at *liveView) (out []uint16) {
	for _, p := range ports {
		if p.open == nil || p.open.at(at, 1) != 0 {
			out = append(out, p.Port)
		}
	}
	return out
}

// customAddress is another address of the device, as "192.0.2.2/30".
type customAddress struct {
	Interface int          `json:"interface"`
	Address   netip.Prefix `json:"address"`
	VLAN      int          `json:"vlan"`
	Machines  int          `json:"machines"`
	// Provider is the one its provider gave it, which is its site's where it is of
	// a network made at once.
	Provider bool `json:"provider"`
}

type customRoute struct {
	To  netip.Prefix `json:"to"`
	Via machine      `json:"via"`
}

// customConnection is a TCP connection there is: to a port of the device, from
// another machine. While is a formula: it is there only while it is not 0.
type customConnection struct {
	Port     uint16  `json:"port"`
	Peer     machine `json:"peer"`
	PeerPort uint16  `json:"peerPort"`
	While    string  `json:"while"`
}

// machine is a machine of the device's network by its number there, or any by its
// address.
type machine struct {
	host int
	addr netip.Addr
}

func (m *machine) UnmarshalJSON(b []byte) error {
	if n, err := strconv.Atoi(string(b)); err == nil {
		if n < 1 || n > 254 {
			return errors.New("a machine of the device's network is 1 to 254")
		}
		*m = machine{host: n}
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("a machine is its number in the device's network, or its address in quotes")
	}
	a, err := netip.ParseAddr(s)
	if err != nil || !a.Is4() {
		return fmt.Errorf("%q is not an IPv4 address", s)
	}
	*m = machine{addr: a}
	return nil
}

// in is its address, lan being the device's network.
func (m machine) in(lan netip.Prefix) netip.Addr {
	if m.addr.IsValid() {
		return m.addr
	}
	return hostIn(lan, max(m.host, 1))
}

// maxCustomPorts bounds the ports a device listens on.
const maxCustomPorts = 64

func (n *customNetwork) check(b *box, m *liveModel) error {
	if n == nil {
		return nil
	}
	known := func(index int) bool {
		return slices.ContainsFunc(b.ifs, func(c boxInterface) bool {
			return slices.ContainsFunc(m.always(c.each), func(at spot) bool { return c.index.fill(at) == strconv.Itoa(index) })
		})
	}
	switch {
	case !known(n.Interface):
		return fmt.Errorf("network: \"interface\" is the index of an interface every such device has, not %d", n.Interface)
	case !(n.PacketsPerSec >= 0 && n.PacketsPerSec <= 1e6):
		return errors.New("network: \"packetsPerSec\" is 0 to 1000000")
	case n.Host < 0 || n.Host > 254:
		return errors.New("network: \"host\" is 1 to 254")
	case n.Host != 0 && (n.VLAN != 0 || n.Address.IsValid()) || n.VLAN != 0 && n.Address.IsValid():
		return errors.New("network: one of \"host\", \"address\" and \"vlan\" says which address it has")
	case n.Address.IsValid() && !n.Address.Addr().Is4():
		return errors.New("network: \"address\" is an IPv4 address and its length, as 192.168.88.1/24")
	case n.VLAN < 0 || n.VLAN > 4094:
		return errors.New("network: a \"vlan\" is 1 to 4094")
	case n.Machines != nil && (*n.Machines < 0 || *n.Machines > maxCustomPorts):
		return fmt.Errorf("network: \"machines\" is 0 to %d", maxCustomPorts)
	case n.TTL < 0 || n.TTL > 255:
		return errors.New("network: \"ttl\" is 1 to 255")
	case len(n.TCP) > maxCustomPorts || len(n.UDP) > maxCustomPorts:
		return fmt.Errorf("network: at most %d ports", maxCustomPorts)
	case len(n.Addresses) > maxCustomPorts || len(n.Routes) > maxCustomPorts || len(n.Connections) > maxCustomPorts:
		return fmt.Errorf("network: at most %d addresses, routes and connections", maxCustomPorts)
	case len(n.Routes) > 0 && !n.Router:
		return errors.New("network: \"routes\" are of a \"router\"")
	}
	for _, ports := range [][]customPort{n.TCP, n.UDP} {
		given := map[uint16]bool{0: true}
		for i := range ports {
			p := &ports[i]
			if given[p.Port] {
				return errors.New("network: a port is 1 to 65535, and given once")
			}
			given[p.Port] = true
			if p.While == "" {
				continue
			}
			var err error
			if p.open, err = m.presence(p.While, -1); err != nil {
				return fmt.Errorf("network: port %d: %w", p.Port, err)
			}
		}
	}
	own, vlans, provided := map[netip.Addr]bool{}, map[int]bool{n.VLAN: true}, false
	for i, a := range n.Addresses {
		if a.VLAN != 0 && known(a.Interface) {
			if a.VLAN < 1 || a.VLAN > 4094 || vlans[a.VLAN] || a.Address.IsValid() || a.Provider {
				return fmt.Errorf("network: addresses[%d]: a \"vlan\" is 1 to 4094, given once and in the place of an \"address\"", i)
			}
			vlans[a.VLAN] = true
			continue
		}
		switch {
		case a.Provider && provided:
			return errors.New("network: one address is the \"provider\"'s")
		case !known(a.Interface):
			return fmt.Errorf("network: addresses[%d]: \"interface\" is the index of an interface every such device has, not %d", i, a.Interface)
		case !a.Address.IsValid() || !a.Address.Addr().Is4():
			return fmt.Errorf("network: addresses[%d]: \"address\" is an IPv4 address and its length, as 192.0.2.2/30", i)
		case own[a.Address.Addr()]:
			return fmt.Errorf("network: addresses[%d]: %s is given twice", i, a.Address.Addr())
		case a.Machines < 0 || a.Machines > maxCustomPorts:
			return fmt.Errorf("network: addresses[%d]: \"machines\" is 0 to %d", i, maxCustomPorts)
		}
		own[a.Address.Addr()], provided = true, provided || a.Provider
	}
	for i, r := range n.Routes {
		if !r.To.IsValid() || !r.To.Addr().Is4() || r.To != r.To.Masked() || r.To.Bits() == 0 {
			return fmt.Errorf("network: routes[%d]: \"to\" is an IPv4 network, as 10.10.0.0/16", i)
		}
	}
	for i, c := range n.Connections {
		if c.Port == 0 {
			return fmt.Errorf("network: connections[%d]: \"port\" is the device's, 1 to 65535", i)
		}
		var open *formula
		if c.While != "" {
			var err error
			if open, err = m.presence(c.While, -1); err != nil {
				return fmt.Errorf("network: connections[%d]: %w", i, err)
			}
		}
		n.open = append(n.open, open)
	}
	for _, k := range n.Kind {
		if _, ok := neighbourKinds[k]; !ok {
			return fmt.Errorf("network: a \"kind\" is one of %s, not %q", strings.Join(sortedKeys(neighbourKinds), ", "), k)
		}
	}
	return nil
}

// stack is what the block says, for the device id is, set as at says.
func (n *customNetwork) stack(id Identity, ifs []iface, at *liveView) (s stack, lan netip.Prefix) {
	main := addrIn(lanPrefix(id.Seed), cmp.Or(n.Host, 20+int(id.Seed%200)))
	switch {
	case n.VLAN != 0:
		main = addrIn(benchPrefix(id.Site, n.VLAN), 1)
	case n.Address.IsValid():
		main = n.Address
	}
	lan = main.Masked()
	machines := 2
	if n.Machines != nil {
		machines = *n.Machines
	}
	s = stack{seed: id.Seed, ifs: ifs, gateway: n.Gateway.in(lan), router: n.Router, ttl: n.TTL, pps: cmp.Or(n.PacketsPerSec, 20),
		addrs:  []ifAddr{{ifIndex: n.Interface, prefix: main, neighbours: machines}},
		listen: listening(n.TCP, at), udp: listening(n.UDP, at), inetRoutes: n.CIDR, physicalARP: n.CIDR}
	six := func(index, vlan int) {
		if n.CIDR && vlan != 0 {
			s.addrs6 = append(s.addrs6, ifAddr{ifIndex: index, prefix: netip.PrefixFrom(host6In(benchPrefix6(id.Site, vlan), 1), 64)})
		}
	}
	six(n.Interface, n.VLAN)
	for _, a := range n.Addresses {
		at := a.Address
		if a.VLAN != 0 {
			at = addrIn(benchPrefix(id.Site, a.VLAN), 1)
			six(a.Interface, a.VLAN)
		}
		if a.Provider {
			at = id.wanOf(at)
			s.gateway = at.Addr().Prev()
		}
		s.addrs = append(s.addrs, ifAddr{ifIndex: a.Interface, prefix: at, neighbours: a.Machines})
	}
	for _, r := range n.Routes {
		via := r.Via.in(lan)
		s.routes = append(s.routes, route{dest: r.To, nextHop: via, ifIndex: s.ifIndexFor(via), proto: protoStatic, metric: 1})
	}
	for i, ses := range n.sessions(id, lan, s.addrs[0].prefix.Addr()) {
		if n.open[i] != nil && n.open[i].at(at, 1) == 0 {
			continue
		}
		s.sessions = append(s.sessions, ses)
	}
	return s, lan
}

// sessions is every connection of the block, whether it is open now or not: a port
// drawn for one is the next that is free when another has it, since two connections
// between the same two ports are one, and it does not move when that other one closes.
func (n *customNetwork) sessions(id Identity, lan netip.Prefix, own netip.Addr) []session {
	out := make([]session, 0, len(n.Connections))
	for i, c := range n.Connections {
		peer := c.Peer.in(lan)
		if peer == own {
			peer = peer.Next() // the number the device was given itself
		}
		ses := session{local: c.Port, peer: netip.AddrPortFrom(peer, c.PeerPort)}
		for drawn := mix(id.Seed + uint64(90000+i)); c.PeerPort == 0; drawn++ {
			ses.peer = netip.AddrPortFrom(peer, uint16(49152+drawn%16000))
			if !slices.Contains(out, ses) {
				break
			}
		}
		out = append(out, ses)
	}
	return out
}

// providerOf is the address of the provider's end of the line of the device id is,
// none for one that has no such line.
func (n *customNetwork) providerOf(id Identity) netip.Addr {
	if w := n.wan(id); w.IsValid() {
		return w.Addr().Prev()
	}
	return netip.Addr{}
}

// wan is the address its provider gave it.
func (n *customNetwork) wan(id Identity) netip.Prefix {
	if n != nil {
		for _, a := range n.Addresses {
			if a.Provider {
				return id.wanOf(a.Address)
			}
		}
	}
	return netip.Prefix{}
}

// caps is what the device says it is, over LLDP and CDP.
func (n *customNetwork) caps(bridge bool) (out byte) {
	for _, k := range n.Kind {
		out |= neighbourKinds[k]
	}
	switch {
	case out != 0:
	case bridge && n.Router:
		out = capBridge | capRouter
	case n.Router:
		out = capRouter
	case bridge:
		out = capBridge
	default:
		out = capStation
	}
	return out
}
