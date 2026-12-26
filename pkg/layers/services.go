package layers

import (
	"cmp"
	"encoding/binary"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/portmap"
)

// The services a network stands on, and who asks them of whom: the time, names,
// the right to connect, and who is told of what happens. Some are in the
// configuration a device gives; the others are known by the connections it has and
// the ports it listens on, which is not the same thing, and is said.

// The services, as they are kept.
const (
	Time      = "ntp"
	Names     = "dns"
	Radius    = "radius"
	Tacacs    = "tacacs"
	Directory = "ldap"
	Tickets   = "kerberos"
	Traps     = "traps"
	Logs      = "syslog"
	Zabbix    = "zabbix"
)

// ServiceKinds are the services in the order they are shown.
var ServiceKinds = []string{Time, Names, Directory, Tickets, Radius, Tacacs, Zabbix, Traps, Logs}

// Services is what a device says of those it asks and of those it gives.
type Services struct {
	Asks  []Ask  `json:"a,omitempty"`
	Gives []Give `json:"g,omitempty"`
	// Clock is how its own clock is, Stratum how far from a reference.
	Clock   Clock `json:"c,omitempty"`
	Stratum int   `json:"n,omitempty"`
	// UDP are the ports it says it listens on, nil when it says nothing of them.
	UDP []int `json:"u,omitempty"`
}

// Clock is what a device says of its own clock.
type Clock int

const (
	ClockUntold Clock = iota
	ClockSet
	// ClockAdrift follows nobody, though it was given somebody to follow.
	ClockAdrift
)

// Answer is whether a server answers a device that asks it.
type Answer int

const (
	AnswerUntold Answer = iota
	AnswerYes
	AnswerNo
)

// Ask is a service a device asks of a server.
type Ask struct {
	Kind   string     `json:"k"`
	Server netip.Addr `json:"s"`
	Name   string     `json:"n,omitempty"` // the server's, when the device gives it
	Port   int        `json:"p,omitempty"`
	// Seen is known by a connection between the two: nothing says it is configured.
	Seen bool   `json:"v,omitempty"`
	Is   Answer `json:"i,omitempty"`
	// Used is the one it follows, of the servers it has for the time.
	Used    bool `json:"f,omitempty"`
	Stratum int  `json:"t,omitempty"`
	// Offset is how far the clock of a server of the time is ahead of the device's,
	// as the device measures it: nil when it does not say, or was not asked
	// (TimeOffsets), as for a map.
	Offset *time.Duration `json:"-"`
	// Answers and Timeouts are what it has counted of this server since it started.
	Answers  uint64 `json:"y,omitempty"`
	Timeouts uint64 `json:"o,omitempty"`
}

// Give is a service a device gives: it listens for it, or others are connected to
// it for it.
type Give struct {
	Kind string `json:"k"`
	Port int    `json:"p,omitempty"` // it listens on, 0 when it does not say
	// Clients are those connected, Count being how many there are in all.
	Clients []netip.Addr `json:"c,omitempty"`
	Count   int          `json:"n,omitempty"`
}

const (
	ciscoNTPLeap     = "1.3.6.1.4.1.9.9.168.1.1.1"
	ciscoNTPStratum  = "1.3.6.1.4.1.9.9.168.1.1.2"
	ciscoNTPPeer     = "1.3.6.1.4.1.9.9.168.1.1.9"
	ciscoNTPGiven    = "1.3.6.1.4.1.9.9.168.1.2.1.1.2"
	ciscoNTPAddress  = "1.3.6.1.4.1.9.9.168.1.2.1.1.3"
	ciscoNTPDistance = "1.3.6.1.4.1.9.9.168.1.2.1.1.9"
	ciscoNTPReach    = "1.3.6.1.4.1.9.9.168.1.2.1.1.21"
	ciscoNTPOffset   = "1.3.6.1.4.1.9.9.168.1.2.1.1.23"
	ciscoNTPName     = "1.3.6.1.4.1.9.9.168.1.2.1.1.31"
	ntpMode          = "1.3.6.1.2.1.197.1.2.1"
	ntpStratum       = "1.3.6.1.2.1.197.1.2.2"
	ntpUsed          = "1.3.6.1.2.1.197.1.2.3"
	ntpAssocName     = "1.3.6.1.2.1.197.1.3.1.1.2"
	ntpAssocAddress  = "1.3.6.1.2.1.197.1.3.1.1.5"
	ntpAssocOffset   = "1.3.6.1.2.1.197.1.3.1.1.6"
	ntpAssocStratum  = "1.3.6.1.2.1.197.1.3.1.1.7"
	dnsServer        = "1.3.6.1.4.1.9.9.436.1.1.4.1.3"
	radiusServers    = "1.3.6.1.2.1.67.1.2.1.1.3.1"
	radiusServersExt = "1.3.6.1.2.1.67.1.2.1.1.4.1"
	casAddress       = "1.3.6.1.4.1.9.10.56.1.1.2.1.3"
	casPort          = "1.3.6.1.4.1.9.10.56.1.1.2.1.4"
	casState         = "1.3.6.1.4.1.9.10.56.1.2.1.1.25"
	syslogServer     = "1.3.6.1.4.1.9.9.41.1.3.2.1.3"
	targetDomain     = "1.3.6.1.6.3.12.1.2.1.2"
	targetAddress    = "1.3.6.1.6.3.12.1.2.1.3"
	targetStatus     = "1.3.6.1.6.3.12.1.2.1.9"
	tcpState         = "1.3.6.1.2.1.6.13.1.1"
	tcpConnection    = "1.3.6.1.2.1.6.19.1.7"
	tcpListener      = "1.3.6.1.2.1.6.20.1.4"
	udpPort          = "1.3.6.1.2.1.7.5.1.2"
	udpEndpoint      = "1.3.6.1.2.1.7.7.1.8"
)

// ServiceRoots are the columns of what a device was configured with, and
// SocketRoots those of its connections, of which a busy server has thousands.
var (
	ServiceRoots = append(slices.Concat(CiscoTimeRoots, TimeRoots), dnsServer,
		radiusServers+".2", radiusServers+".3", radiusServers+".7", radiusServers+".8", radiusServers+".9", radiusServers+".13",
		radiusServersExt+".3", radiusServersExt+".4", radiusServersExt+".8", radiusServersExt+".9", radiusServersExt+".10", radiusServersExt+".14",
		casAddress, casPort, casState, syslogServer, targetDomain, targetAddress, targetStatus)
	SocketRoots = []string{tcpState, tcpConnection, tcpListener, udpPort, udpEndpoint}

	// CiscoTimeRoots and TimeRoots are those of the time alone, CISCO-NTP-MIB's and
	// NTPv4-MIB's, and TimeOffsets what a device measures of its servers, in each.
	CiscoTimeRoots = []string{ciscoNTPLeap, ciscoNTPStratum, ciscoNTPPeer, ciscoNTPGiven, ciscoNTPAddress, ciscoNTPDistance, ciscoNTPReach, ciscoNTPName}
	TimeRoots      = []string{ntpMode, ntpStratum, ntpUsed, ntpAssocName, ntpAssocAddress, ntpAssocStratum}
	TimeOffsets    = []string{ciscoNTPOffset, ntpAssocOffset}
)

const (
	// MaxSockets is how many rows of a table of connections are read.
	MaxSockets = 4_000
	maxAsks    = 64
	maxClients = 256
	maxUDP     = 256
)

// tcpServices and udpServices are the ports each is given on. The time is not
// there: whoever asks for it listens on its port as well.
var (
	tcpServices = map[int]string{53: Names, 389: Directory, 636: Directory, 3268: Directory, 3269: Directory, 88: Tickets, 49: Tacacs,
		10051: Zabbix, 514: Logs, 601: Logs, 6514: Logs}
	udpServices = map[int]string{53: Names, 88: Tickets, 389: Directory, 162: Traps, 514: Logs, 1812: Radius, 1645: Radius}
)

// zabbixAgent is the port a machine lets a Zabbix server ask it on: the one that
// connects to it is the server.
const zabbixAgent = 10050

// ReadServices reads what a device says of the services it asks and gives.
func ReadServices(w portmap.Walk) *Services {
	s := &Services{}
	s.time(w)
	column(w, dnsServer, func(_ string, v any) { s.ask(Ask{Kind: Names, Server: address(v), Port: 53}) })
	s.radius(w, radiusServers, 2, 3, []int{7, 8, 9}, 13)
	s.radius(w, radiusServersExt, 3, 4, []int{8, 9, 10}, 14)
	s.cisco(w)
	column(w, syslogServer, func(instance string, v any) {
		if number(v) == 1 {
			s.ask(Ask{Kind: Logs, Server: typedAddress(instance), Port: 514})
		}
	})
	s.targets(w)
	s.sockets(w)
	slices.SortFunc(s.Asks, func(a, b Ask) int {
		return cmp.Or(cmp.Compare(slices.Index(ServiceKinds, a.Kind), slices.Index(ServiceKinds, b.Kind)), a.Server.Compare(b.Server))
	})
	if len(s.Asks) > maxAsks {
		s.Asks = s.Asks[:maxAsks]
	}
	return s
}

// ReadTime is ReadServices for the time alone.
func ReadTime(w portmap.Walk) *Services {
	s := &Services{}
	s.time(w)
	slices.SortFunc(s.Asks, func(a, b Ask) int { return a.Server.Compare(b.Server) })
	return s
}

// ask keeps one, or what it adds to the one there is for the same server.
func (s *Services) ask(a Ask) {
	if !a.Server.IsValid() || a.Server.IsUnspecified() || a.Server.IsMulticast() {
		return
	}
	i := slices.IndexFunc(s.Asks, func(b Ask) bool { return b.Kind == a.Kind && b.Server == a.Server })
	if i < 0 {
		s.Asks = append(s.Asks, a)
		return
	}
	b := &s.Asks[i]
	b.Name, b.Port, b.Stratum = cmp.Or(b.Name, a.Name), cmp.Or(b.Port, a.Port), cmp.Or(b.Stratum, a.Stratum)
	b.Seen, b.Used, b.Is = b.Seen && a.Seen, b.Used || a.Used, max(b.Is, a.Is)
	b.Offset = cmp.Or(b.Offset, a.Offset)
	b.Answers, b.Timeouts = max(b.Answers, a.Answers), max(b.Timeouts, a.Timeouts)
}

// referenceClock is an address that stands for a clock of the device itself.
func referenceClock(a netip.Addr) bool { return a.Is4() && a.As4()[0] == 127 }

func (s *Services) time(w portmap.Walk) {
	leap, follows := -1, -1
	column(w, ciscoNTPLeap, func(_ string, v any) { leap = number(v) })
	column(w, ciscoNTPStratum, func(_ string, v any) { s.Stratum = number(v) })
	column(w, ciscoNTPPeer, func(_ string, v any) { follows = number(v) })
	type peer struct {
		Ask
		given, reached bool
		reach          int
	}
	of := map[string]*peer{}
	at := func(instance string) *peer {
		if of[instance] == nil {
			of[instance] = &peer{Ask: Ask{Kind: Time, Port: 123}, given: true}
		}
		return of[instance]
	}
	column(w, ciscoNTPAddress, func(i string, v any) { at(i).Server = address(v) })
	column(w, ciscoNTPGiven, func(i string, v any) { at(i).given = number(v) == 1 })
	column(w, ciscoNTPDistance, func(i string, v any) { at(i).Stratum = number(v) })
	column(w, ciscoNTPReach, func(i string, v any) { at(i).reach, at(i).reached = number(v), true })
	column(w, ciscoNTPOffset, func(i string, v any) {
		if b, ok := v.([]byte); ok && len(b) == 4 { // seconds in 16.16, with a sign
			d := time.Duration(int64(int32(binary.BigEndian.Uint32(b))) * int64(time.Second) >> 16)
			at(i).Offset = &d
		}
	})
	column(w, ciscoNTPName, func(i string, v any) {
		// The name it was given, or the address again: text, or its octets.
		if name := text(v); printable(name) {
			if _, err := netip.ParseAddr(name); err != nil {
				at(i).Name = name
			}
		}
	})
	asked := false
	for _, i := range slices.Sorted(maps.Keys(of)) {
		p := of[i]
		if !p.given || referenceClock(p.Server) {
			continue
		}
		if asked = true; p.reached {
			if p.Is = AnswerNo; p.reach != 0 {
				p.Is = AnswerYes
			} else if p.Offset != nil && *p.Offset == 0 {
				p.Offset = nil // it was never measured
			}
		}
		p.Used = p.Is == AnswerYes && i == strconv.Itoa(follows)
		s.ask(p.Ask)
	}
	switch {
	case leap < 0 && s.Stratum == 0:
	case leap == 3 || s.Stratum >= 16:
		if asked {
			s.Clock = ClockAdrift
		}
	default:
		s.Clock = ClockSet
	}

	// NTPv4-MIB (RFC 5907), which does not say whether a server answers but which
	// one is followed.
	column(w, ntpStratum, func(_ string, v any) { s.Stratum = number(v) })
	column(w, ntpUsed, func(_ string, v any) { follows = number(v) })
	column(w, ntpMode, func(_ string, v any) {
		switch number(v) {
		case 2:
			s.Clock = ClockAdrift
		case 4, 5, 6:
			s.Clock = ClockSet
		}
	})
	names, far, apart := map[string]string{}, map[string]int{}, map[string]*time.Duration{}
	column(w, ntpAssocName, func(i string, v any) { names[i] = text(v) })
	column(w, ntpAssocStratum, func(i string, v any) { far[i] = number(v) })
	column(w, ntpAssocOffset, func(i string, v any) { apart[i] = span(text(v)) })
	column(w, ntpAssocAddress, func(i string, v any) {
		a := Ask{Kind: Time, Server: address(v), Port: 123, Stratum: far[i], Offset: apart[i], Used: i == strconv.Itoa(follows)}
		if _, err := netip.ParseAddr(names[i]); err != nil && printable(names[i]) {
			a.Name = names[i]
		}
		if a.Used {
			a.Is = AnswerYes
		}
		if !referenceClock(a.Server) {
			s.ask(a)
		}
	})
	if s.Stratum >= 16 {
		s.Stratum = 0
	}
}

// span reads a time as NTPv4-MIB writes it, "0.032 ms" or "-1.232 s". One with no
// unit is not read: nothing says what it is in.
func span(s string) *time.Duration {
	at := strings.IndexFunc(s, func(r rune) bool { return !strings.ContainsRune("+-.0123456789", r) })
	if at <= 0 {
		return nil
	}
	n, err := strconv.ParseFloat(s[:at], 64)
	unit := map[string]time.Duration{"s": time.Second, "sec": time.Second, "ms": time.Millisecond, "msec": time.Millisecond,
		"us": time.Microsecond, "µs": time.Microsecond, "usec": time.Microsecond, "ns": time.Nanosecond}[strings.ToLower(strings.TrimSpace(s[at:]))]
	if err != nil || unit == 0 || n < -1e6 || n > 1e6 {
		return nil
	}
	d := time.Duration(n * float64(unit))
	return &d
}

func (s *Services) radius(w portmap.Walk, table string, at, port int, answers []int, timeouts int) {
	of := map[string]*Ask{}
	col := func(c int, f func(a *Ask, v any)) {
		column(w, table+"."+strconv.Itoa(c), func(i string, v any) {
			if of[i] == nil {
				of[i] = &Ask{Kind: Radius}
			}
			f(of[i], v)
		})
	}
	col(at, func(a *Ask, v any) { a.Server = address(v) })
	col(port, func(a *Ask, v any) { a.Port = number(v) })
	for _, c := range answers {
		col(c, func(a *Ask, v any) { a.Answers += uint64(number(v)) })
	}
	col(timeouts, func(a *Ask, v any) { a.Timeouts = uint64(number(v)) })
	for _, i := range slices.Sorted(maps.Keys(of)) {
		if of[i].Answers == 0 && of[i].Timeouts > 0 {
			of[i].Is = AnswerNo // it never did
		}
		s.ask(*of[i])
	}
}

// cisco reads the servers of CISCO-AAA-SERVER-MIB, indexed by their protocol.
func (s *Services) cisco(w portmap.Walk) {
	port, is := map[string]int{}, map[string]Answer{}
	column(w, casPort, func(i string, v any) { port[i] = number(v) })
	column(w, casState, func(i string, v any) {
		switch number(v) {
		case 1:
			is[i] = AnswerYes
		case 2:
			is[i] = AnswerNo
		}
	})
	column(w, casAddress, func(i string, v any) {
		protocol, _, _ := strings.Cut(i, ".")
		if kind := map[string]string{"1": Tacacs, "2": Radius, "3": Directory, "4": Tickets}[protocol]; kind != "" {
			s.ask(Ask{Kind: kind, Server: address(v), Port: port[i], Is: is[i]})
		}
	})
}

// targets reads who is sent the device's notifications (SNMP-TARGET-MIB).
func (s *Services) targets(w portmap.Walk) {
	domain, active := map[string]string{}, map[string]bool{}
	column(w, targetDomain, func(i string, v any) { domain[i] = strings.TrimPrefix(text(v), ".") })
	column(w, targetStatus, func(i string, v any) { active[i] = number(v) == 1 })
	column(w, targetAddress, func(i string, v any) {
		var b []byte
		switch x := v.(type) {
		case []byte:
			b = x
		case string:
			b = []byte(x)
		}
		if !active[i] {
			return
		}
		switch domain[i] {
		case "1.3.6.1.6.1.1", "1.3.6.1.2.1.100.1.1":
			if len(b) == 6 {
				a, _ := netip.AddrFromSlice(b[:4])
				s.ask(Ask{Kind: Traps, Server: a, Port: int(b[4])<<8 | int(b[5])})
			}
		case "1.3.6.1.2.1.100.1.2":
			if len(b) == 18 {
				a, _ := netip.AddrFromSlice(b[:16])
				s.ask(Ask{Kind: Traps, Server: a.Unmap(), Port: int(b[16])<<8 | int(b[17])})
			}
		}
	})
}

// sockets reads what a device listens on, and who is connected to whom.
func (s *Services) sockets(w portmap.Walk) {
	type conn struct {
		near, far netip.AddrPort
	}
	var conns []conn
	gives := map[string]*Give{}
	listens := func(at netip.AddrPort, of map[int]string) {
		port := int(at.Port())
		if kind := of[port]; kind != "" && !at.Addr().IsLoopback() {
			if gives[kind] == nil {
				gives[kind] = &Give{Kind: kind, Port: port}
			}
			// The usual one of its ports, when it listens on several.
			gives[kind].Port = min(gives[kind].Port, port)
		}
	}
	column(w, tcpState, func(i string, v any) {
		near, rest := plainPort(i)
		far, _ := plainPort(rest)
		switch number(v) {
		case 2:
			listens(near, tcpServices)
		case 5, 6, 7, 8, 9, 10, 11: // established, or it was a moment ago
			conns = append(conns, conn{near, far})
		}
	})
	column(w, tcpListener, func(i string, _ any) {
		near, _ := typedPort(i)
		listens(near, tcpServices)
	})
	column(w, tcpConnection, func(i string, v any) {
		near, rest := typedPort(i)
		far, _ := typedPort(rest)
		if n := number(v); n >= 5 && n <= 11 {
			conns = append(conns, conn{near, far})
		}
	})
	udp := func(at netip.AddrPort) {
		if port := int(at.Port()); port != 0 && !at.Addr().IsLoopback() && !slices.Contains(s.UDP, port) && len(s.UDP) < maxUDP {
			s.UDP = append(s.UDP, port)
		}
		listens(at, udpServices)
	}
	column(w, udpPort, func(i string, _ any) {
		at, _ := plainPort(i)
		udp(at)
	})
	column(w, udpEndpoint, func(i string, _ any) {
		at, rest := typedPort(i)
		if far, _ := typedPort(rest); far.Port() == 0 {
			udp(at)
			return
		} else if far.Port() == 123 { // chrony asks from a socket of its own
			conns = append(conns, conn{at, far})
		}
	})
	slices.Sort(s.UDP)

	clients := map[string]map[netip.Addr]bool{}
	from := func(kind string, a netip.Addr) {
		if clients[kind] == nil {
			clients[kind] = map[netip.Addr]bool{}
		}
		clients[kind][a] = true
	}
	for _, c := range conns {
		near, far := int(c.near.Port()), int(c.far.Port())
		who := c.far.Addr()
		if !who.IsValid() || who.IsLoopback() || who.IsUnspecified() || who == c.near.Addr() {
			continue
		}
		switch kind := tcpServices[far]; {
		case near == zabbixAgent:
			s.ask(Ask{Kind: Zabbix, Server: who, Seen: true})
		case far == zabbixAgent:
			from(Zabbix, who)
		case gives[tcpServices[near]] != nil:
			from(tcpServices[near], who)
		case far == 123:
			s.ask(Ask{Kind: Time, Server: who, Port: far, Seen: true})
		case kind == Names && gives[Names] != nil && !who.IsPrivate():
			// It resolves names itself, and asks the whole Internet to.
		case kind != "":
			s.ask(Ask{Kind: kind, Server: who, Port: far, Seen: true})
		}
	}
	for kind, who := range clients {
		g := gives[kind]
		if g == nil {
			g = &Give{Kind: kind}
			gives[kind] = g
		}
		for a := range who {
			g.Clients = append(g.Clients, a)
		}
		slices.SortFunc(g.Clients, netip.Addr.Compare)
		if g.Count = len(g.Clients); g.Count > maxClients {
			g.Clients = g.Clients[:maxClients]
		}
	}
	for _, kind := range ServiceKinds {
		if g := gives[kind]; g != nil {
			s.Gives = append(s.Gives, *g)
		}
	}
}

// Against says whether the servers that are only counted answer now, from what was
// counted before: a server that stopped has its timeouts grow and nothing else.
func (s *Services) Against(before *Services) {
	if before == nil {
		return
	}
	for i := range s.Asks {
		a := &s.Asks[i]
		if a.Kind != Radius {
			continue
		}
		j := slices.IndexFunc(before.Asks, func(b Ask) bool { return b.Kind == a.Kind && b.Server == a.Server })
		if j < 0 {
			continue
		}
		b := &before.Asks[j]
		if a.Answers < b.Answers || a.Timeouts < b.Timeouts {
			continue // it started again
		}
		switch answered, waited := a.Answers > b.Answers, a.Timeouts > b.Timeouts; {
		case answered:
			a.Is = AnswerYes
		case waited:
			a.Is = AnswerNo
		case a.Is == AnswerUntold:
			a.Is = b.Is // nobody asked it anything since
		}
	}
}

// plainPort reads an address and a port written as four arcs and one.
func plainPort(instance string) (at netip.AddrPort, rest string) {
	first, rest := arcs(instance, 4)
	port, rest := arcs(rest, 1)
	a, err := netip.ParseAddr(first)
	n, bad := strconv.ParseUint(port, 10, 16)
	if err != nil || bad != nil {
		return netip.AddrPort{}, ""
	}
	return netip.AddrPortFrom(a, uint16(n)), rest
}

// typedPort reads an address written as its type, its length and its octets, then
// a port. An address of no length is every address of the device.
func typedPort(instance string) (at netip.AddrPort, rest string) {
	_, rest = arcs(instance, 1)
	length, rest := arcs(rest, 1)
	n, err := strconv.Atoi(length)
	if err != nil || n < 0 || n > 20 {
		return netip.AddrPort{}, ""
	}
	octets := ""
	if n > 0 {
		octets, rest = arcs(rest, n)
	}
	port, rest := arcs(rest, 1)
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return netip.AddrPort{}, ""
	}
	a := netip.IPv6Unspecified()
	if n > 0 {
		b := make([]byte, 0, n)
		for part := range strings.SplitSeq(octets, ".") {
			o, err := strconv.ParseUint(part, 10, 8)
			if err != nil {
				return netip.AddrPort{}, ""
			}
			b = append(b, byte(o))
		}
		if len(b) == 8 || len(b) == 20 {
			b = b[:len(b)-4] // with its zone
		}
		var ok bool
		if a, ok = netip.AddrFromSlice(b); !ok {
			return netip.AddrPort{}, ""
		}
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(p)), rest
}

func printable(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e })
}
