package topology

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/vpn"
)

func nets(local, remote string) vpn.Selector {
	of := func(s string) vpn.Range {
		p := netip.MustParsePrefix(s)
		return vpn.Range{From: p.Addr(), To: netaddr.LastOf(p)}
	}
	return vpn.Selector{Local: of(local), Remote: of(remote)}
}

// tunnel is a line that is up, with the end given.
func tunnel(remote string, s ...vpn.Selector) vpn.Line {
	l := vpn.Line{Name: "to-" + remote, Tunnels: 1, Up: 1, Active: 60, Selectors: s}
	if a, err := netip.ParseAddr(remote); err == nil {
		l.Remote = a
	}
	return l
}

func down(l vpn.Line) vpn.Line {
	l.Up, l.Down = 0, l.Tunnels
	return l
}

// sites is a map of two sites that no cable joins, and what its firewalls say.
type sites struct {
	g         Graph
	addresses map[string][]string
	said      map[string]*vpn.Summary
}

func twoSites() sites {
	s := sites{addresses: map[string][]string{}, said: map[string]*vpn.Summary{}}
	add := func(id, kind string, addresses ...string) {
		s.g.Nodes = append(s.g.Nodes, Node{ID: id, Name: id + ".example.com", Kind: kind, Managed: true})
		s.addresses[id] = addresses
	}
	add("hq-fw", "router", "127.20.0.1", "10.0.0.1", "198.51.100.1")
	add("hq-sw", "switch", "10.0.0.2")
	add("lyon-fw", "router", "10.1.0.1", "203.0.113.1")
	add("lyon-sw", "switch", "10.1.0.2")
	s.g.Links = []Link{{A: "hq-fw", B: "hq-sw", Protocol: "lldp"}, {A: "lyon-fw", B: "lyon-sw", Protocol: "lldp"}}
	return s
}

func (s *sites) says(id string, lines ...vpn.Line) {
	s.said[id] = &vpn.Summary{Family: "x", Lines: lines}
}

// drawn are the tunnels, each as "a—b".
func (s *sites) drawn(heard bool) map[string]Link {
	AddTunnels(&s.g, s.said, s.addresses, heard)
	out := map[string]Link{}
	for _, l := range s.g.Links {
		if l.Tunnel != nil {
			out[l.A+"—"+l.B] = l
		}
	}
	return out
}

func TestATunnelJoinsTheDevicesThatHaveIt(t *testing.T) {
	s := twoSites()
	s.says("hq-fw", tunnel("203.0.113.1", nets("10.0.0.0/16", "10.1.0.0/16")))
	s.says("lyon-fw", tunnel("198.51.100.1", nets("10.1.0.0/16", "10.0.0.0/16")))
	got := s.drawn(true)
	l, ok := got["hq-fw—lyon-fw"]
	if len(got) != 1 || !ok || !l.Both || l.Lost || l.Over || l.Tunnel.Health != vpn.Works || !l.Passable() {
		t.Fatalf("%+v", got)
	}
	if len(l.Tunnel.AtA) != 1 || len(l.Tunnel.AtB) != 1 || l.Tunnel.AtA[0].Name != "to-203.0.113.1" {
		t.Errorf("%+v", l.Tunnel)
	}
	if len(s.g.Nodes) != 4 {
		t.Errorf("nobody else is at an end: %+v", s.g.Nodes)
	}
}

// Beside a cable, a tunnel is no other way: it goes through the first.
func TestATunnelOverTheCables(t *testing.T) {
	s := twoSites()
	s.g.Links = append(s.g.Links, Link{A: "hq-sw", B: "lyon-sw", Protocol: "cdp"})
	s.says("hq-fw", tunnel("203.0.113.1"))
	if l := s.drawn(true)["hq-fw—lyon-fw"]; !l.Over || l.Passable() || l.Both {
		t.Errorf("%+v", l)
	}
}

// Both firewalls are behind the router of their provider: the address each names
// is not the other's, and its networks are.
func TestATunnelThroughSomebodyElsesAddress(t *testing.T) {
	s := twoSites()
	s.addresses["hq-fw"], s.addresses["lyon-fw"] = []string{"10.0.0.1"}, []string{"10.1.0.1"}
	s.addresses["lyon-sw"] = append(s.addresses["lyon-sw"], "203.0.113.1") // which has the address, and no tunnel
	s.says("hq-fw", tunnel("203.0.113.1", nets("10.0.0.0/16", "10.1.0.0/16")))
	s.says("lyon-fw", tunnel("198.51.100.1", nets("10.1.0.0/16", "10.0.0.0/16")))
	if got := s.drawn(true); len(got) != 1 || !got["hq-fw—lyon-fw"].Both {
		t.Errorf("%+v", got)
	}

	// Two sites with the same networks: which one it is, nobody can say.
	s = twoSites()
	s.addresses["lyon-fw"] = []string{"10.1.0.1"}
	s.says("hq-fw", tunnel("203.0.113.9", nets("10.0.0.0/16", "10.1.0.0/16")))
	for _, id := range []string{"lyon-fw", "lyon-sw"} {
		s.says(id, tunnel("192.0.2.7", nets("10.1.0.0/16", "10.0.0.0/16")))
	}
	if got := s.drawn(false); len(got) != 0 {
		t.Errorf("%+v", got)
	}

	// One that says its tunnel is with another device is not at this one's end.
	s = twoSites()
	s.addresses["lyon-fw"] = []string{"10.1.0.1"}
	s.says("hq-fw", tunnel("203.0.113.9", nets("10.0.0.0/16", "10.1.0.0/16")))
	s.says("lyon-fw", tunnel("10.0.0.2", nets("10.1.0.0/16", "10.0.0.0/16")))
	s.says("hq-sw", tunnel("10.1.0.1"))
	if got := s.drawn(false); len(got) != 1 || got["hq-sw—lyon-fw"].Tunnel == nil {
		t.Errorf("%+v", got)
	}
}

func TestATunnelByItsName(t *testing.T) {
	s := twoSites()
	l := tunnel("192.0.2.77")
	l.RemoteName = "LYON-FW.vpn.example"
	s.says("hq-fw", l)
	if got := s.drawn(true); len(got) != 1 || got["hq-fw—lyon-fw"].Tunnel == nil {
		t.Errorf("%+v", got)
	}
}

// Two devices have the address: the one that has a tunnel with this one is it.
func TestAnAddressOfTwoDevices(t *testing.T) {
	s := twoSites()
	s.addresses["lyon-sw"] = append([]string{"203.0.113.1"}, s.addresses["lyon-sw"]...)
	s.addresses["hq-sw"] = append([]string{"203.0.113.1"}, s.addresses["hq-sw"]...)
	s.says("hq-fw", tunnel("203.0.113.1"))
	s.says("lyon-fw", tunnel("198.51.100.1"))
	if got := s.drawn(true); len(got) != 1 || !got["hq-fw—lyon-fw"].Both {
		t.Errorf("%+v", got)
	}
}

func TestTheOtherEndsNobodyIs(t *testing.T) {
	s := twoSites()
	partner := tunnel("192.0.2.50")
	partner.RemoteName = "partner"
	nameless := tunnel("")
	nameless.Name = "to-nowhere"
	client := func(i int) vpn.Line {
		l := tunnel(fmt.Sprintf("192.0.2.%d", 100+i), nets("0.0.0.0/0", fmt.Sprintf("10.212.0.%d/32", i)))
		l.Dialup = i%2 == 0
		return l
	}
	s.says("hq-fw", partner, client(1), client(2), client(3), nameless)
	s.says("lyon-fw", tunnel("192.0.2.50"))
	got := s.drawn(true)
	if len(got) != 4 || got["hq-fw—n:192.0.2.50"].Tunnel == nil || got["lyon-fw—n:192.0.2.50"].Tunnel == nil {
		t.Fatalf("%v", got)
	}
	of := map[string]Node{}
	for _, n := range s.g.Nodes[4:] {
		of[n.Kind+" "+n.Name] = n
	}
	if n := of["gateway partner"]; n.Address != "192.0.2.50" || n.Managed {
		t.Errorf("%+v", s.g.Nodes)
	}
	if n := of["clients "]; n.Many != 3 || len(got["hq-fw—"+n.ID].Tunnel.AtA) != 3 {
		t.Errorf("%+v", s.g.Nodes)
	}
	if n := of["gateway to-nowhere"]; n.Address != "" {
		t.Errorf("%+v", s.g.Nodes)
	}

	// Nothing is drawn of them where only the devices asked are.
	s = twoSites()
	s.says("hq-fw", partner, client(1))
	if got := s.drawn(false); len(got) != 0 || len(s.g.Nodes) != 4 {
		t.Errorf("%+v", got)
	}

	// Hundreds of them are one.
	s = twoSites()
	var lines []vpn.Line
	for i := range 200 {
		lines = append(lines, tunnel(fmt.Sprintf("192.0.2.%d", i+1)))
	}
	s.says("hq-fw", lines...)
	if got := s.drawn(true); len(got) != 1 || len(s.g.Nodes) != 5 || s.g.Nodes[4].Kind != KindGateways || s.g.Nodes[4].Many != 200 {
		t.Errorf("%d links, %d devices", len(got), len(s.g.Nodes))
	}
}

// A person's computer that is a target is itself, and not one of the people.
func TestSomebodyWhoIsADevice(t *testing.T) {
	s := twoSites()
	l := tunnel("203.0.113.1", nets("0.0.0.0/0", "10.212.0.4/32"))
	l.Dialup = true
	s.says("hq-fw", l)
	if got := s.drawn(true); len(got) != 1 || got["hq-fw—lyon-fw"].Tunnel == nil {
		t.Errorf("%+v", got)
	}
}

func TestHowATunnelIs(t *testing.T) {
	up, fell := tunnel("203.0.113.1"), down(tunnel("203.0.113.1"))
	gone := up
	gone.Gone = time.Now()
	keys := vpn.Line{Remote: up.Remote}
	for name, c := range map[string]struct {
		a, b      []vpn.Line
		silent    string
		want      vpn.Health
		disagree  bool
		lost, way bool
	}{
		"up":                          {a: []vpn.Line{up}, b: []vpn.Line{up}, want: vpn.Works, way: true},
		"down":                        {a: []vpn.Line{fell}, b: []vpn.Line{fell}, want: vpn.Stopped},
		"down and no more listed":     {a: []vpn.Line{fell}, b: []vpn.Line{gone}, want: vpn.Stopped},
		"no more listed":              {a: []vpn.Line{gone}, want: vpn.Unlisted},
		"up for one end alone":        {a: []vpn.Line{up}, b: []vpn.Line{fell}, want: vpn.Partly, disagree: true, way: true},
		"one of two":                  {a: []vpn.Line{up, fell}, want: vpn.Partly, way: true},
		"keys alone":                  {a: []vpn.Line{keys}, want: vpn.Untold, way: true},
		"keys alone at one end":       {a: []vpn.Line{keys}, b: []vpn.Line{fell}, want: vpn.Stopped},
		"one that stopped answering":  {a: []vpn.Line{up}, b: []vpn.Line{fell}, silent: "a", want: vpn.Stopped},
		"both that stopped answering": {a: []vpn.Line{up}, b: []vpn.Line{up}, silent: "ab", want: vpn.Works, lost: true},
	} {
		l := Link{A: "a", B: "b", Tunnel: &Tunnel{AtA: c.a, AtB: c.b}}
		l.settle(map[string]bool{"a": strings.Contains(c.silent, "a"), "b": strings.Contains(c.silent, "b")})
		if l.Tunnel.Health != c.want || l.Tunnel.Disagree != c.disagree || l.Lost != c.lost || l.Passable() != c.way {
			t.Errorf("%s: %+v, %+v", name, l, l.Tunnel)
		}
	}
}

// A gateway of the Internet's is in no network of the map, unless a device of
// it is.
func TestAGatewayIsInNoNetwork(t *testing.T) {
	seen := []Sighting{{Address: "10.0.0.1", Networks: []string{"10.0.0.1/24", "198.51.100.1/28"}}}
	g, at := Draw(seen)
	g.Nodes = append(g.Nodes, Node{ID: "n:192.0.2.50", Kind: KindGateway, Address: "192.0.2.50"}, Node{ID: "n:198.51.100.9", Kind: KindGateway, Address: "198.51.100.9"})
	list, _ := Networks(g, seen, at)
	var of []string
	for _, n := range list {
		of = append(of, n.Prefix)
	}
	slices.Sort(of)
	if !slices.Equal(of, []string{"10.0.0.0/24", "198.51.100.0/28"}) {
		t.Errorf("%v", of)
	}
}
