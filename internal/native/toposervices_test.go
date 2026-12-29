package native

import (
	"net/netip"
	"strings"
	"testing"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// floorServices is the server giving the time and the names, and listening for no
// log; sw-b was never told that the time server was replaced.
func floorServices(device string) layers.Said {
	at := netip.MustParseAddr
	srv := at("10.0.0.4")
	s := &layers.Services{Asks: []layers.Ask{
		{Kind: layers.Time, Server: srv, Port: 123, Is: layers.AnswerYes, Used: true},
		{Kind: layers.Names, Server: srv, Port: 53},
		{Kind: layers.Traps, Server: at("10.0.0.77"), Port: 162}}, Clock: layers.ClockSet, Stratum: 3}
	switch device {
	case "10.0.0.3":
		s.Asks[0] = layers.Ask{Kind: layers.Time, Server: at("192.0.2.123"), Name: "old-time", Port: 123, Is: layers.AnswerNo}
		s.Asks = append(s.Asks, layers.Ask{Kind: layers.Logs, Server: srv, Port: 514})
		s.Clock, s.Stratum = layers.ClockAdrift, 0
	case "10.0.0.4":
		s = &layers.Services{UDP: []int{53, 123}, Gives: []layers.Give{{Kind: layers.Names, Port: 53}, {Kind: layers.Directory, Port: 389}}}
	case "10.0.0.5":
		s = &layers.Services{}
	}
	return layers.Said{Services: s}
}

// What a server gives is written over it, and who asks it is drawn for the one
// service or the one device that is chosen.
func TestTheServicesLayer(t *testing.T) {
	s, p := openFloor(t, floorServices)
	s.size.Y = 2200
	c := s.u.th.C
	devices, cables := len(p.graph.Nodes), len(p.graph.Links)
	s.withLayer(p, layers.Served)
	s.settle("which addresses are this computer's", func() bool { return len(p.own) > 0 && !p.stale })
	s.frame()
	if len(p.graph.Nodes) != devices+2 || len(p.graph.Links) != cables || len(p.askedLines()) != 0 {
		t.Fatalf("%d devices, %d links", len(p.graph.Nodes), len(p.graph.Links))
	}
	s.wants("5 devices", "NTP · srv", "NTP · old-time", "SNMP traps · This computer", "Syslog · srv", "answers none of them", "1 device whose clock nobody sets",
		"LDAP · srv", "listened for; nobody was seen to ask it", "1 device without a service it asks", "NTP · DNS", "NTP: no answer", "clock not set", "no Syslog")
	badges := func(id string) string {
		var out []string
		for _, b := range s.u.badgesOf(p.byID[id]) {
			out = append(out, b.text)
		}
		return strings.Join(out, "|")
	}
	if got := badges(floorB); got != "clock not set|no Syslog" {
		t.Errorf("over sw-b: %s", got)
	}
	if badges(floorA) != "" || badges(floorRouter) != "" {
		t.Error("something is said of those that ask, and get it")
	}

	s.push(p.layers.rows["services dns "+floorServer])
	s.frame()
	lines := p.askedLines()
	if len(lines) != 3 || lines[0].to != floorServer || lines[0].wrong || p.lit == nil || !p.lit.nodes[floorB] || p.lit.nodes[floorRouter] {
		t.Fatalf("lit: %+v, %+v", lines, p.lit)
	}
	if badges(floorServer) != "DNS · 3" || badges(floorB) != "" {
		t.Errorf("over them: %s, %s", badges(floorServer), badges(floorB))
	}
	s.wants("DNS of srv: 3 devices ask it")
	if svg := s.u.svgOf(c, ""); strings.Count(svg, "<polyline") != 3 || !strings.Contains(svg, "sw-b → srv (DNS)") {
		t.Error("the file does not say it")
	}
	s.push(&p.barClose)
	s.frame()
	if p.lit != nil || len(p.askedLines()) != 0 {
		t.Error("it is still drawn")
	}

	p.choose(chosen{node: floorB})
	s.frame()
	lines = p.askedLines()
	wrong := 0
	for _, l := range lines {
		if col, dash, _ := askedStyle(&l, c); l.wrong != (col == c.Bad && dash > 0) {
			t.Errorf("%+v is drawn %v", l, col)
		} else if l.wrong {
			wrong++
		}
	}
	if len(lines) != 4 || wrong != 2 {
		t.Errorf("of sw-b: %+v", lines)
	}
	s.wants("It asks:", "NTP → old-time", "does not answer", "Syslog → srv", "nobody listens on port 514", "clock not set")
	p.choose(chosen{node: floorA})
	s.frame()
	s.wants("its clock follows it", "3 steps from a reference")
	p.choose(chosen{node: floorServer})
	s.frame()
	s.wants("It gives:", "nobody listens on port 514")

	for i := range p.graph.Nodes {
		n := &p.graph.Nodes[i]
		if n.Kind != topology.KindServer && n.Kind != topology.KindSelf {
			continue
		}
		p.choose(chosen{node: n.ID})
		s.frame()
		if n.Kind == topology.KindSelf {
			s.wants("This computer", "SnmpLens runs on it", "SNMP traps")
		} else {
			s.wants("Server outside the map", "192.0.2.123")
		}
	}
	s.u.anon.on = true
	s.frame()
	if said := s.drawn() + s.u.svgOf(c, ""); strings.Contains(said, "192.0.2.123") || strings.Contains(said, "old-time") {
		t.Error("a server is shown in Anonymous Mode")
	}
}
