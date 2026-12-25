package native

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/netaddr"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/vpn"
)

// The bench: a head office and three branches, none cabled to another. The
// firewall of the head office has a tunnel with each, one with a partner nobody
// knows, and three people connected.
const (
	hqNode, lyonNode, brestNode, niceNode = "d:10.0.0.1", "d:10.1.0.1", "d:10.2.0.1", "d:10.3.0.1"
	partnerNode, peopleNode               = "n:192.0.2.80", "n:clients:d:10.0.0.1"
)

func selecting(local, remote string) []vpn.Selector {
	of := func(s string) vpn.Range {
		p := netip.MustParsePrefix(s)
		return vpn.Range{From: p.Addr(), To: netaddr.LastOf(p)}
	}
	return []vpn.Selector{{Local: of(local), Remote: of(remote)}}
}

func lineTo(name, remote string, up bool, networks []vpn.Selector) vpn.Line {
	l := vpn.Line{Name: name, Remote: netip.MustParseAddr(remote), Tunnels: 1, Active: 7200, Selectors: networks}
	if up {
		l.Up = 1
	} else {
		l.Down = 1
	}
	return l
}

// vpnBench is what each firewall says; read again, each has carried more.
func vpnBench(read map[string]int) func(string) app.LayerReading {
	began := time.Now().Add(-time.Hour)
	return func(device string) app.LayerReading {
		n := read[device]
		read[device]++
		r := app.LayerReading{At: began.Add(time.Duration(n) * 10 * time.Second), Said: layers.Said{VPN: &vpn.Summary{}}}
		counted := func(l vpn.Line, in, out uint64) vpn.Line {
			in, out = 1e9+in*uint64(n), 1e9+out*uint64(n)
			l.In, l.Out = &in, &out
			return l
		}
		switch device {
		case "10.0.0.1":
			person := func(name, from, given string) vpn.Line {
				l := lineTo(name, from, true, selecting("0.0.0.0/0", given))
				l.Dialup = true
				return l
			}
			r.VPN = &vpn.Summary{Family: "Fortinet", Lines: []vpn.Line{
				counted(lineTo("to-lyon", "203.0.113.1", true, selecting("10.0.0.0/16", "10.1.0.0/16")), 1e6, 9e6),
				lineTo("to-brest", "203.0.113.2", false, selecting("10.0.0.0/16", "10.2.0.0/16")),
				lineTo("to-nice", "203.0.113.3", false, selecting("10.0.0.0/16", "10.3.0.0/16")),
				lineTo("to-partner", "192.0.2.80", true, selecting("10.0.0.0/16", "172.20.0.0/16")),
				person("remote_0", "192.0.2.101", "10.212.0.1/32"), person("remote_1", "192.0.2.102", "10.212.0.2/32"), person("remote_2", "192.0.2.103", "10.212.0.3/32"),
			}}
		case "10.1.0.1":
			r.VPN = &vpn.Summary{Family: "Cisco", Lines: []vpn.Line{lineTo("", "198.51.100.1", true, selecting("10.1.0.0/16", "10.0.0.0/16"))}}
		case "10.3.0.1":
			r.VPN = &vpn.Summary{Family: "Cisco", Lines: []vpn.Line{lineTo("", "198.51.100.1", true, selecting("10.3.0.0/16", "10.0.0.0/16"))}}
		}
		return r
	}
}

func openTunnels(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	s.size.X = 1900 // what describes a tunnel is not over the others
	var book []app.Target
	var seen []topology.Sighting
	add := func(address, name, kind string, others []string, beside string) {
		book = append(book, app.Target{Address: address, Label: name, Enabled: true})
		g := topology.Sighting{Address: address, Name: name, Kind: kind, Addresses: append([]string{address}, others...), Networks: []string{address + "/24"}}
		if beside != "" {
			g.Neighbours = []topology.Heard{{On: "Gi0/1", Neighbour: portmap.Neighbour{Name: beside, Port: "Gi0/1", Protocol: "lldp", Kind: "switch"}}}
		}
		seen = append(seen, g)
	}
	add("10.0.0.1", "hq-fw", "router", []string{"198.51.100.1"}, "hq-sw")
	add("10.0.0.2", "hq-sw", "switch", nil, "hq-fw")
	add("10.1.0.1", "lyon-rtr", "router", []string{"203.0.113.1"}, "lyon-sw")
	add("10.1.0.2", "lyon-sw", "switch", nil, "lyon-rtr")
	add("10.2.0.1", "brest-rtr", "router", []string{"203.0.113.2"}, "")
	add("10.3.0.1", "nice-rtr", "router", []string{"203.0.113.3"}, "")
	s.app.book = &app.TargetBook{List: book}
	s.app.seen, s.app.layered = seen, vpnBench(map[string]int{})
	s.app.tunnelled = func(context.Context, string, func(int)) (*vpn.Table, error) { return &vpn.Table{}, nil }
	s.u.network.bookAt = time.Time{}
	s.settle("the targets", func() bool { return len(p.targets) == 6 })
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) == 2 && !p.stale })
	s.fromPanel(p, panelLook, &p.relayout)
	s.frame()
	return s, p
}

func (p *topoPage) tunnels() map[string]topology.Link {
	out := map[string]topology.Link{}
	for _, l := range p.graph.Links {
		if l.Tunnel != nil {
			out[l.A+" "+l.B] = l
		}
	}
	return out
}

func (s *shell) layerOn(p *topoPage) { s.withLayer(p, layers.VPN) }

// withLayer switches a layer of the map on, and waits for what it says.
func (s *shell) withLayer(p *topoPage, layer string) {
	s.t.Helper()
	p.openPanel(panelLayers)
	s.frame()
	s.tick(p.layers.on[layer])
	p.openBoard(boardLayers) // what it found
	s.settle("the layer "+layer, func() bool {
		return p.layers.stop == nil && !p.layers.read[layerOf{p.shown().ID, layer}].IsZero() && !p.stale
	})
	s.frame()
}

// Nothing is asked of the devices for a layer that is off. On, the tunnels are
// drawn between the devices that have them, and to what is not on the map.
func TestTheVPNLayerOfAMap(t *testing.T) {
	s, p := openTunnels(t)
	for range 3 {
		s.frame()
	}
	if len(p.tunnels()) != 0 || slices.ContainsFunc(s.app.netCalls(), func(c string) bool { return strings.HasPrefix(c, "layers") }) {
		t.Fatalf("read before it was asked for: %q", s.app.netCalls())
	}
	nodes := len(p.graph.Nodes)
	s.layerOn(p)

	got := p.tunnels()
	for key, want := range map[string]struct {
		h        vpn.Health
		disagree bool
	}{
		hqNode + " " + lyonNode: {vpn.Works, false}, hqNode + " " + brestNode: {vpn.Stopped, false}, hqNode + " " + niceNode: {vpn.Partly, true},
		hqNode + " " + partnerNode: {vpn.Works, false}, hqNode + " " + peopleNode: {vpn.Works, false},
	} {
		if l, ok := got[key]; !ok || l.Tunnel.Health != want.h || l.Tunnel.Disagree != want.disagree || l.Over {
			t.Errorf("%s: %+v", key, l)
		}
	}
	if len(got) != 5 || len(p.graph.Nodes) != nodes+2 {
		t.Errorf("%d tunnels, %d devices more", len(got), len(p.graph.Nodes)-nodes)
	}
	// Every device has a place, those of the map where they were.
	for _, n := range p.graph.Nodes {
		if p.pos[n.ID] == nil {
			t.Errorf("%s has no place", n.ID)
		}
	}
	// What is not a device is not counted as one.
	s.wants("6 devices, 2 links", "1 VPN down", "3 remote users", "192.0.2.80", "hq-fw — brest-rtr")
	s.panelWants(p, panelLayers, "3 VPN tunnels up", "1 VPN up in part", "1 VPN down")
	if n := p.toFollow(); n != 0 {
		t.Errorf("%d neighbours to follow: a gateway is none", n)
	}
	if m := s.kept().Maps[0]; !slices.Equal(m.Layers, []string{layers.VPN}) {
		t.Errorf("kept %+v", m.Layers)
	}

	// The devices that have no such tables are not asked again with the rounds,
	// and are when the person refreshes the map.
	calls := len(s.app.netCalls())
	p.layers.read[layerOf{p.shown().ID, layers.VPN}] = time.Now().Add(-2 * layersEvery)
	s.settle("the next reading", func() bool { return len(s.app.netCalls()) > calls && p.layers.stop == nil })
	if last := s.app.netCalls()[len(s.app.netCalls())-1]; last != "layers of 10.0.0.1,10.1.0.1,10.3.0.1" {
		t.Errorf("with a round: %q", last)
	}
	s.push(&p.refresh)
	s.settle("the map again", func() bool {
		last := s.app.netCalls()[len(s.app.netCalls())-1]
		return p.reading == nil && p.layers.stop == nil && last == "layers of 10.0.0.1,10.0.0.2,10.1.0.1,10.1.0.2,10.2.0.1,10.3.0.1"
	})
	s.frame()

	// Off, nothing of it is left, nor asked.
	calls = len(s.app.netCalls())
	p.openPanel(panelLayers)
	s.frame()
	s.tick(p.layers.on[layers.VPN])
	s.frame()
	s.frame()
	if len(p.tunnels()) != 0 || len(p.graph.Nodes) != nodes || len(s.app.netCalls()) != calls {
		t.Errorf("off: %d tunnels, %d devices, %q", len(p.tunnels()), len(p.graph.Nodes), s.app.netCalls()[calls:])
	}
}

// A tunnel is described by what each of its ends says, and leads to the page
// that has all of it.
func TestATunnelIsDescribed(t *testing.T) {
	s, p := openTunnels(t)
	s.layerOn(p)
	link := func(b string) topology.Link { return p.tunnels()[hqNode+" "+b] }
	s.clickLink(p, link(niceNode))
	s.wants("VPN tunnel", "Up in part", "As hq-fw says it", "As nice-rtr says it", "to-nice", "→ 203.0.113.3", "10.0.0.0/16 ↔ 10.3.0.0/16",
		"One end says it is up, and the other that it is not: what one sends is lost at the other, until the keys are agreed on again.")
	s.push(&p.layers.vpnView)
	if s.u.network.view.Selected != netVPN || !slices.Equal(s.u.network.vpn.pick.list(p.targets), []string{"10.0.0.1", "10.3.0.1"}) {
		t.Errorf("page %d on %q", s.u.network.view.Selected, s.u.network.vpn.pick.list(p.targets))
	}
	s.u.network.view.Selected = netTopology
	s.frame()

	s.clickLink(p, link(brestNode))
	s.wants("Down", "to-brest", "As brest-rtr says it",
		"It says nothing of this tunnel: it is neither a Cisco nor a FortiGate, its SNMP view hides it, or it does not know it.")

	p.choose(chosen{node: peopleNode})
	s.frame()
	s.wants("3 remote users", "Other end of a VPN", "remote_1", "→ 192.0.2.102")
	p.choose(chosen{node: hqNode})
	s.frame()
	s.wants("VPN", "lyon-rtr")

	// In Anonymous Mode, no address and no name of the tunnels.
	s.u.anon.on = true
	p.choose(chosen{link: linkKey(link(niceNode))})
	s.frame()
	for _, secret := range []string{"203.0.113.3", "10.3.0.0", "to-nice", "nice-rtr"} {
		if strings.Contains(s.drawn(), secret) {
			t.Errorf("%s is shown", secret)
		}
	}
	svg := s.u.svgOf(s.u.th.C, "")
	if strings.Contains(svg, "192.0.2.80") || strings.Contains(svg, "to-lyon") {
		t.Error("the file has the names")
	}
	s.u.anon.on = false
	if svg = s.u.svgOf(s.u.th.C, ""); strings.Count(svg, "(VPN)") != 5 || !strings.Contains(svg, "hq-fw — lyon-rtr (VPN) · to-lyon") {
		t.Errorf("%d tunnels in the file", strings.Count(svg, "(VPN)"))
	}
}

func (s *shell) clickLink(p *topoPage, l topology.Link) {
	s.t.Helper()
	p.board = boardNone
	p.choose(chosen{})
	s.frame()
	head, _ := s.canvas()
	a, b := p.pos[l.A], p.pos[l.B]
	// The name of a network may be over the middle of it.
	for _, k := range []float64{0.5, 0.4, 0.6, 0.3} {
		at := p.onCanvas(head, a.X+k*(b.X-a.X), a.Y+k*(b.Y-a.Y))
		s.click(int(at.X), int(at.Y))
		s.frame()
		if p.link == linkKey(l) {
			return
		}
	}
	s.t.Fatalf("no click along %s chose it: %+v", linkKey(l), chosen{node: p.selected, net: p.net, link: p.link})
}

// What a tunnel carries comes from its own counters, seen from either end.
func TestWhatATunnelCarries(t *testing.T) {
	s, p := openTunnels(t)
	s.app.counted = counting(func(string, int) (float64, float64) { return -1, -1 })
	s.layerOn(p)
	s.fromPanel(p, panelLayers, &p.flow.toggle)
	p.layers.read[layerOf{p.shown().ID, layers.VPN}] = time.Now().Add(-time.Hour)
	key := "v:" + hqNode + "|" + lyonNode
	s.settle("the rates", func() bool {
		i, ok := p.linkAt[key]
		return ok && p.ratesNow()[i].known
	})
	r := p.ratesNow()[p.linkAt[key]]
	if there, back := r.bits(); there != 7.2e6 || back != 0.8e6 || r.use() >= 0 {
		t.Errorf("%v there and %v back, use %v", there, back, r.use())
	}
	if hot := p.hottest(10, func(topology.Link) bool { return true }); slices.Contains(hot, p.linkAt[key]) {
		t.Error("a tunnel is among the links that carry the most of their speed")
	}
	p.choose(chosen{link: key})
	s.frame()
	s.wants("7.2 Mbit/s", "800.0 kbit/s")
}

// A path goes through a tunnel where the routes hand the address out of the
// map, and is drawn along it.
func TestAPathThroughATunnelOfTheMap(t *testing.T) {
	s, p := openTunnels(t)
	s.app.ways = map[string][]routes.Route{
		"10.0.0.1": {way("10.0.0.0/24", "", "lan"), way("0.0.0.0/0", "198.51.100.254", "wan")},
		"10.1.0.1": {way("10.1.0.0/24", "", "Gi0/1"), way("0.0.0.0/0", "203.0.113.254", "Gi0/0")},
	}
	s.fromPanel(p, panelStudy, &p.trace.toggle)
	s.path(p, "hq-fw", "10.1.0.77")
	if ends := p.trace.path.Ends(); ends[0].Ways[0].End != routes.Leaves {
		t.Fatalf("without the layer: %+v", ends)
	}
	s.layerOn(p)
	s.path(p, "hq-fw", "10.1.0.77")
	if len(p.trace.path.Hops) != 2 || p.trace.ends[lyonNode] != routes.Delivered || !slices.Contains(p.trace.legs, traceLeg{hqNode, lyonNode, true}) {
		t.Errorf("%+v by %+v", p.trace.path, p.trace.legs)
	}
	s.wants("default → 198.51.100.254 · wan · OSPF · through the VPN tunnel to-lyon")
	// One that is down takes nothing.
	s.path(p, "hq-fw", "10.2.0.77")
	if ends := p.trace.path.Ends(); ends[0].Ways[0].End != routes.Leaves {
		t.Errorf("through a tunnel that is down: %+v", ends)
	}
}

// Beside a cable a tunnel changes nothing of what the map is laid out by, nor
// of who depends on whom.
func TestATunnelOverACableIsNoOtherWay(t *testing.T) {
	g := topology.Graph{Nodes: []topology.Node{{ID: "a", Kind: "router"}, {ID: "b", Kind: "switch"}, {ID: "c", Kind: "router"}, {ID: "d", Kind: "host"}},
		Links: []topology.Link{{A: "a", B: "b", APort: "1"}, {A: "b", B: "c", BPort: "1"}, {A: "c", B: "d"},
			{A: "a", B: "c", Protocol: topology.ProtocolVPN, Over: true, Tunnel: &topology.Tunnel{Health: vpn.Works}}}}
	bare := topology.Graph{Nodes: g.Nodes, Links: g.Links[:3]}
	with, tree := ranksOf(&g)
	without, plain := ranksOf(&bare)
	if !slices.Equal(with[:3], without) || tree.up["c"] != plain.up["c"] {
		t.Errorf("%+v, without it %+v", with, without)
	}
	if got := topology.WeakPoints(&g, nil); len(got) != 2 || got[0].ID != "b" && got[0].ID != "c" {
		t.Errorf("%+v", got)
	}
	g.Links = append(g.Links[:1:1], topology.Link{A: "a", B: "c", Tunnel: &topology.Tunnel{Health: vpn.Works}}, g.Links[2])
	if got := topology.CutsOf(&g).Without("c"); !slices.Equal(got, []string{"d"}) {
		t.Errorf("without c: %v", got)
	}
	g.Links[1].Tunnel.Health = vpn.Stopped
	if got := topology.CutsOf(&g).Without("c"); len(got) != 0 {
		t.Errorf("a tunnel that is down leads nowhere: %v", got)
	}
}

func TestATubeIsTwoLines(t *testing.T) {
	c := kit.NewTheme().C
	lines := topoLines{seen: f32.Pt(400, 400)}
	tube(&lines, &topology.Link{Tunnel: &topology.Tunnel{Health: vpn.Works}}, c, f32.Pt(10, 50), f32.Pt(300, 50), 1, 1, 1)
	if runs := lines.of[vpnColour(c)]; len(runs) < 2 || runs[0].a.Y == runs[len(runs)-1].a.Y {
		t.Errorf("%+v", runs)
	}
	down := topoLines{seen: f32.Pt(400, 400)}
	tube(&down, &topology.Link{Tunnel: &topology.Tunnel{Health: vpn.Stopped}}, c, f32.Pt(10, 50), f32.Pt(300, 50), 1, 1, 1)
	if len(down.order) != 1 || down.order[0] != c.Bad || len(down.of[c.Bad]) < 20 {
		t.Errorf("down: %v, %d dashes", down.order, len(down.of[c.Bad]))
	}
}
