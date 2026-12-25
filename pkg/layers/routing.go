package layers

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/portmap"
)

// What a router says of the others: who it exchanges routes with, by OSPF, BGP or
// EIGRP, and the addresses it shares with another by HSRP or VRRP.

// Routing is what a device says of it.
type Routing struct {
	// Router is what OSPF knows it as, or BGP when it has no OSPF, and AS its own
	// autonomous system's number.
	Router   string    `json:"id,omitempty"`
	AS       int       `json:"as,omitempty"`
	Sessions []Session `json:"s,omitempty"`
	Shared   []Shared  `json:"v,omitempty"`
}

// The protocols, as they are kept.
const (
	OSPF  = "ospf"
	BGP   = "bgp"
	EIGRP = "eigrp"
	HSRP  = "hsrp"
	VRRP  = "vrrp"
)

// Standing is how a session is.
type Standing int

const (
	// SessionUp exchanges routes, and SessionAside does not though all is well:
	// two OSPF routers of a network that both leave it to a third.
	SessionUp Standing = iota
	SessionAside
	// SessionForming is on its way, or stuck there.
	SessionForming
	SessionDown
	// SessionOff was closed by a person.
	SessionOff
)

// Session is one with another router.
type Session struct {
	Protocol string `json:"p"`
	// With is the other's address, and Router what it says it is known as.
	With   netip.Addr `json:"w"`
	Router string     `json:"r,omitempty"`
	// AS is the other's for BGP, both of theirs for EIGRP. Area is OSPF's.
	AS    int      `json:"as,omitempty"`
	Area  string   `json:"a,omitempty"`
	State string   `json:"t,omitempty"` // in the protocol's own word
	Is    Standing `json:"h,omitempty"`
	// Since is when it came to be so, and Why the last thing that ended it.
	Since time.Time `json:"u,omitzero"`
	Why   string    `json:"y,omitempty"`
	// Gone is when it was no longer listed: OSPF and EIGRP list those they have.
	Gone time.Time `json:"g,omitzero"`
}

// Role is what a router does for an address it shares.
type Role int

const (
	RoleUntold Role = iota
	// RoleActive answers for it, and RoleStandby is there to.
	RoleActive
	RoleStandby
	// RoleListening is neither, and RoleOff takes no part: its port is down.
	RoleListening
	RoleOff
)

// Shared is an address several routers have, which one of them answers for.
type Shared struct {
	Protocol string     `json:"p"`
	Group    int        `json:"g"`
	Address  netip.Addr `json:"a"`
	Role     Role       `json:"r,omitempty"`
	Priority int        `json:"q,omitempty"`
	// Alone is an active one that hears no other: HSRP says so.
	Alone bool `json:"o,omitempty"`
}

const (
	ospfRouterID    = "1.3.6.1.2.1.14.1.1"
	ospfIfArea      = "1.3.6.1.2.1.14.7.1.3"
	ospfNbrAddr     = "1.3.6.1.2.1.14.10.1.1"
	ospfNbrRouter   = "1.3.6.1.2.1.14.10.1.3"
	ospfNbrState    = "1.3.6.1.2.1.14.10.1.6"
	ipNetMask       = "1.3.6.1.2.1.4.20.1.3"
	bgpLocalAS      = "1.3.6.1.2.1.15.2"
	bgpIdentifier   = "1.3.6.1.2.1.15.4"
	bgpPeerID       = "1.3.6.1.2.1.15.3.1.1"
	bgpPeerState    = "1.3.6.1.2.1.15.3.1.2"
	bgpPeerAdmin    = "1.3.6.1.2.1.15.3.1.3"
	bgpPeerAS       = "1.3.6.1.2.1.15.3.1.9"
	bgpPeerError    = "1.3.6.1.2.1.15.3.1.14"
	bgpPeerSince    = "1.3.6.1.2.1.15.3.1.16"
	cbgpPeer2State  = "1.3.6.1.4.1.9.9.187.1.2.5.1.3"
	cbgpPeer2AS     = "1.3.6.1.4.1.9.9.187.1.2.5.1.11"
	eigrpPeerAddr   = "1.3.6.1.4.1.9.9.449.1.4.1.1.3"
	hsrpPriority    = "1.3.6.1.4.1.9.9.106.1.2.1.1.3"
	hsrpAddress     = "1.3.6.1.4.1.9.9.106.1.2.1.1.11"
	hsrpStandby     = "1.3.6.1.4.1.9.9.106.1.2.1.1.14"
	hsrpState       = "1.3.6.1.4.1.9.9.106.1.2.1.1.15"
	vrrpState       = "1.3.6.1.2.1.68.1.3.1.3"
	vrrpPriority    = "1.3.6.1.2.1.68.1.3.1.5"
	vrrpAddresses   = "1.3.6.1.2.1.68.1.4.1.2"
	vrrpv3State     = "1.3.6.1.2.1.207.1.1.1.1.6"
	vrrpv3Priority  = "1.3.6.1.2.1.207.1.1.1.1.7"
	vrrpv3Addresses = "1.3.6.1.2.1.207.1.1.2.1.2"
)

// RoutingRoots are the columns ReadRouting reads.
var RoutingRoots = []string{ospfRouterID, ospfIfArea, ospfNbrAddr, ospfNbrRouter, ospfNbrState, ipNetMask,
	bgpLocalAS, bgpIdentifier, bgpPeerID, bgpPeerState, bgpPeerAdmin, bgpPeerAS, bgpPeerError, bgpPeerSince, cbgpPeer2State, cbgpPeer2AS,
	eigrpPeerAddr, hsrpPriority, hsrpAddress, hsrpStandby, hsrpState, vrrpState, vrrpPriority, vrrpAddresses, vrrpv3State, vrrpv3Priority, vrrpv3Addresses}

const (
	maxSessions = 512
	maxShared   = 512
	// goneKept is how long a session that is no longer listed is remembered.
	goneKept = 7 * 24 * time.Hour
)

var ospfStates = []string{"", "Down", "Attempt", "Init", "2-Way", "ExStart", "Exchange", "Loading", "Full"}

var bgpStates = []string{"", "Idle", "Connect", "Active", "OpenSent", "OpenConfirm", "Established"}

// bgpErrors are the first octets of a NOTIFICATION, as RFC 4271 names them.
var bgpErrors = []string{"", "Message Header Error", "OPEN Message Error", "UPDATE Message Error", "Hold Timer Expired", "Finite State Machine Error", "Cease"}

func named(words []string, i int) string {
	if i < 0 || i >= len(words) {
		return ""
	}
	return words[i]
}

// ReadRouting reads a walk of RoutingRoots, now being when it was made.
func ReadRouting(w portmap.Walk, now time.Time) *Routing {
	r := &Routing{}
	var bgpID string
	for _, p := range w {
		switch strings.TrimPrefix(p.Name, ".") {
		case ospfRouterID + ".0":
			r.Router = known(address(p.Value))
		case bgpIdentifier + ".0":
			bgpID = known(address(p.Value))
		case bgpLocalAS + ".0":
			r.AS = number(p.Value)
		}
	}
	r.Router = cmp.Or(r.Router, bgpID)
	r.ospf(w)
	r.bgp(w, now)
	// The instance is the VPN, the AS and a number of its own.
	column(w, eigrpPeerAddr, func(instance string, v any) {
		if a := address(v); a.IsValid() {
			as := 0
			if parts := strings.Split(instance, "."); len(parts) == 3 {
				as, _ = strconv.Atoi(parts[1])
			}
			r.Sessions = append(r.Sessions, Session{Protocol: EIGRP, With: a, AS: as})
		}
	})
	if len(r.Sessions) > maxSessions {
		r.Sessions = r.Sessions[:maxSessions]
	}
	r.hsrp(w)
	r.vrrp(w)
	if len(r.Shared) > maxShared {
		r.Shared = r.Shared[:maxShared]
	}
	if len(r.Sessions) == 0 {
		r.AS = 0 // 0 is what a device without BGP says too
	}
	return r
}

func (r *Routing) ospf(w portmap.Walk) {
	// A neighbour is of the area of the interface that is on its network.
	mask := map[netip.Addr]int{}
	column(w, ipNetMask, func(instance string, v any) {
		a, m := addressOf(instance), address(v)
		if a.IsValid() && m.Is4() {
			mask[a] = maskBits(m)
		}
	})
	type on struct {
		net  netip.Prefix
		area string
	}
	var areas []on
	var only []string
	column(w, ospfIfArea, func(instance string, v any) {
		at, area := addressOf(instance), address(v)
		if !area.IsValid() {
			return
		}
		if !slices.Contains(only, area.String()) {
			only = append(only, area.String())
		}
		if bits, ok := mask[at]; ok {
			areas = append(areas, on{netip.PrefixFrom(at, bits).Masked(), area.String()})
		}
	})
	routers, with := map[string]string{}, map[string]netip.Addr{}
	column(w, ospfNbrRouter, func(instance string, v any) { routers[instance] = known(address(v)) })
	column(w, ospfNbrAddr, func(instance string, v any) { with[instance] = address(v) })
	column(w, ospfNbrState, func(instance string, v any) {
		n := number(v)
		s := Session{Protocol: OSPF, Router: routers[instance], State: named(ospfStates, n)}
		if s.With = with[instance]; !s.With.IsValid() {
			s.With = addressOf(instance)
		}
		if !s.With.IsValid() {
			return
		}
		switch n {
		case 8:
		case 4:
			s.Is = SessionAside
		case 1:
			s.Is = SessionDown
		default:
			s.Is = SessionForming
		}
		if i := slices.IndexFunc(areas, func(o on) bool { return o.net.Contains(s.With) }); i >= 0 {
			s.Area = areas[i].area
		} else if len(only) == 1 {
			s.Area = only[0]
		}
		r.Sessions = append(r.Sessions, s)
	})
}

func (r *Routing) bgp(w portmap.Walk, now time.Time) {
	at := map[string]int{}
	peer := func(a netip.Addr, state int) *Session {
		s := Session{Protocol: BGP, With: a, State: named(bgpStates, state)}
		switch state {
		case 6:
		case 4, 5:
			s.Is = SessionForming
		default:
			s.Is = SessionDown
		}
		at[a.String()] = len(r.Sessions)
		r.Sessions = append(r.Sessions, s)
		return &r.Sessions[len(r.Sessions)-1]
	}
	column(w, bgpPeerState, func(instance string, v any) {
		if a := addressOf(instance); a.IsValid() {
			peer(a, number(v))
		}
	})
	of := func(root string, f func(s *Session, v any)) {
		column(w, root, func(instance string, v any) {
			if i, ok := at[instance]; ok {
				f(&r.Sessions[i], v)
			}
		})
	}
	of(bgpPeerID, func(s *Session, v any) { s.Router = known(address(v)) })
	of(bgpPeerAS, func(s *Session, v any) { s.AS = number(v) })
	of(bgpPeerError, func(s *Session, v any) {
		if b, _ := v.([]byte); len(b) == 2 {
			s.Why = named(bgpErrors, int(b[0]))
		}
	})
	of(bgpPeerSince, func(s *Session, v any) {
		// Zero is a peer that never was established.
		if n := number(v); n > 0 {
			s.Since = now.Add(-time.Duration(n) * time.Second).Truncate(time.Second)
		}
	})
	of(bgpPeerAdmin, func(s *Session, v any) {
		if number(v) == 1 && s.Is != SessionUp {
			s.Is = SessionOff
		}
	})
	// A Cisco has those over IPv6 in a table of its own, with the others again.
	column(w, cbgpPeer2State, func(instance string, v any) {
		a := typedAddress(instance)
		if _, there := at[a.String()]; a.IsValid() && !there {
			peer(a, number(v))
		}
	})
	column(w, cbgpPeer2AS, func(instance string, v any) {
		if i, ok := at[typedAddress(instance).String()]; ok && r.Sessions[i].AS == 0 {
			r.Sessions[i].AS = number(v)
		}
	})
}

func (r *Routing) hsrp(w portmap.Walk) {
	at := map[string]int{}
	column(w, hsrpAddress, func(instance string, v any) {
		a := address(v)
		if !a.IsValid() || a.IsUnspecified() {
			return
		}
		at[instance] = len(r.Shared)
		r.Shared = append(r.Shared, Shared{Protocol: HSRP, Group: lastArc(instance), Address: a})
	})
	of := func(root string, f func(s *Shared, v any)) {
		column(w, root, func(instance string, v any) {
			if i, ok := at[instance]; ok {
				f(&r.Shared[i], v)
			}
		})
	}
	of(hsrpPriority, func(s *Shared, v any) { s.Priority = number(v) })
	of(hsrpState, func(s *Shared, v any) {
		s.Role = map[int]Role{1: RoleOff, 2: RoleListening, 3: RoleListening, 4: RoleListening, 5: RoleStandby, 6: RoleActive}[number(v)]
	})
	of(hsrpStandby, func(s *Shared, v any) {
		a := address(v)
		s.Alone = s.Role == RoleActive && a.IsValid() && a.IsUnspecified()
	})
}

func (r *Routing) vrrp(w portmap.Walk) {
	roles := map[int]Role{1: RoleOff, 2: RoleStandby, 3: RoleActive}
	// Version 2 is by interface and group; version 3 has the kind of address too.
	for _, v := range []struct {
		state, priority, addresses string
		read                       func(instance string) (row string, a netip.Addr)
	}{
		{vrrpState, vrrpPriority, vrrpAddresses, func(i string) (string, netip.Addr) {
			row, rest := arcs(i, 2)
			return row, addressOf(rest)
		}},
		{vrrpv3State, vrrpv3Priority, vrrpv3Addresses, func(i string) (string, netip.Addr) {
			row, rest := arcs(i, 3)
			_, kind := arcs(i, 2)
			kind, _, _ = strings.Cut(kind, ".")
			return row, typedAddress(kind + "." + rest)
		}},
	} {
		state, priority := map[string]int{}, map[string]int{}
		column(w, v.state, func(i string, x any) { state[i] = number(x) })
		column(w, v.priority, func(i string, x any) { priority[i] = number(x) })
		column(w, v.addresses, func(i string, _ any) {
			row, a := v.read(i)
			if _, ok := state[row]; !ok || !a.IsValid() {
				return
			}
			_, group := arcs(row, 1)
			group, _, _ = strings.Cut(group, ".")
			n, _ := strconv.Atoi(group)
			s := Shared{Protocol: VRRP, Group: n, Address: a, Role: roles[state[row]], Priority: priority[row]}
			// An agent that has both versions says it twice.
			if !slices.ContainsFunc(r.Shared, func(o Shared) bool { return o.Protocol == VRRP && o.Address == a && o.Group == n }) {
				r.Shared = append(r.Shared, s)
			}
		})
	}
}

// Remember keeps the sessions that were listed before and no longer are: OSPF and
// EIGRP take one that falls out of their table.
func (r *Routing) Remember(before *Routing, now time.Time) {
	if before == nil {
		return
	}
	for _, s := range before.Sessions {
		if s.Protocol == BGP || len(r.Sessions) == maxSessions ||
			slices.ContainsFunc(r.Sessions, func(o Session) bool { return o.Protocol == s.Protocol && o.With == s.With }) {
			continue
		}
		if s.Gone.IsZero() {
			if s.Is == SessionAside {
				continue // it was none
			}
			s.Gone, s.Since, s.Is, s.State = now, now, SessionDown, ""
		}
		if now.Sub(s.Gone) < goneKept {
			r.Sessions = append(r.Sessions, s)
		}
	}
}

// arcs cuts an instance after its first n numbers.
func arcs(instance string, n int) (first, rest string) {
	parts := strings.SplitN(instance, ".", n+1)
	if len(parts) <= n {
		return instance, ""
	}
	return strings.Join(parts[:n], "."), parts[n]
}

// addressOf is the IPv4 address an instance begins with.
func addressOf(instance string) netip.Addr {
	first, _ := arcs(instance, 4)
	a, _ := netip.ParseAddr(first)
	return a
}

// typedAddress is an address as an index gives it: its kind, how many octets it
// has, and those.
func typedAddress(instance string) netip.Addr {
	parts := strings.Split(instance, ".")
	if len(parts) < 2 {
		return netip.Addr{}
	}
	n, _ := strconv.Atoi(parts[1])
	if (n != 4 && n != 16) || len(parts) < 2+n {
		return netip.Addr{}
	}
	b := make([]byte, n)
	for i := range b {
		o, err := strconv.ParseUint(parts[2+i], 10, 8)
		if err != nil {
			return netip.Addr{}
		}
		b[i] = byte(o)
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

// address is the value of an object that is one, as text or in octets.
func address(v any) netip.Addr {
	switch x := v.(type) {
	case string:
		a, _ := netip.ParseAddr(x)
		return a
	case []byte:
		a, _ := netip.AddrFromSlice(x)
		return a.Unmap()
	}
	return netip.Addr{}
}

// known is an address as text, "" for the one that is none.
func known(a netip.Addr) string {
	if !a.IsValid() || a.IsUnspecified() {
		return ""
	}
	return a.String()
}

func maskBits(m netip.Addr) int {
	n := 0
	for _, b := range m.As4() {
		for ; b&0x80 != 0; b <<= 1 {
			n++
		}
	}
	return n
}
