package native

import (
	"fmt"
	"net/netip"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// floorRouting is the core and the router: they speak OSPF, share an address, and
// the router has two providers, one of which does not answer.
func floorRouting(device string) layers.Said {
	at := netip.MustParseAddr
	switch device {
	case "10.0.0.1":
		return layers.Said{Routing: &layers.Routing{Router: "10.0.0.1",
			Sessions: []layers.Session{{Protocol: layers.OSPF, With: at("10.0.0.5"), Router: "10.255.0.5", Area: "0.0.0.0", State: "Full"},
				{Protocol: layers.OSPF, With: at("10.0.0.3"), Area: "0.0.0.0", State: "2-Way", Is: layers.SessionAside}},
			Shared: []layers.Shared{{Protocol: layers.VRRP, Group: 1, Address: at("10.0.0.254"), Role: layers.RoleStandby, Priority: 100}}}}
	case "10.0.0.5":
		return layers.Said{Routing: &layers.Routing{Router: "10.255.0.5", AS: 65010,
			Sessions: []layers.Session{{Protocol: layers.OSPF, With: at("10.0.0.1"), Router: "10.0.0.1", Area: "0.0.0.0", State: "Full"},
				{Protocol: layers.BGP, With: at("203.0.113.1"), AS: 64500, State: "Established", Since: time.Now().Add(-49 * time.Hour)},
				{Protocol: layers.BGP, With: at("198.51.100.9"), AS: 64501, State: "Active", Is: layers.SessionDown, Why: "Hold Timer Expired"}},
			Shared: []layers.Shared{{Protocol: layers.VRRP, Group: 1, Address: at("10.0.0.254"), Role: layers.RoleActive, Priority: 200}}}}
	}
	return layers.Said{Routing: &layers.Routing{}}
}

// A session is an arc beside the cable, in its protocol's colour, or red and
// dashed when it is down; the providers are drawn, and are no device of the map.
func TestTheRoutingLayer(t *testing.T) {
	s, p := openFloor(t, floorRouting)
	c := s.u.th.C
	devices, cables := len(p.graph.Nodes), len(p.graph.Links)
	s.withLayer(p, layers.Routes)
	if len(p.graph.Nodes) != devices+2 || len(p.graph.Links) != cables+3 {
		t.Fatalf("%d devices, %d links", len(p.graph.Nodes), len(p.graph.Links))
	}
	is := map[string]*topology.Link{}
	for i := range p.graph.Links {
		l := &p.graph.Links[i]
		if l.Session == nil {
			if a, b := p.pos[l.A], p.pos[l.B]; len(p.lineOf(i, *a, *b)) != 2 {
				t.Error("a cable is bent")
			}
			continue
		}
		is[p.label(l.A, &s.u.anon)+p.label(l.B, &s.u.anon)] = l
		a, b := *p.pos[l.A], *p.pos[l.B]
		line := p.lineOf(i, a, b)
		mid := line[len(line)/2]
		if len(line) < 5 || line[0] != a || line[len(line)-1] != b || topoHypot(mid.X-(a.X+b.X)/2, mid.Y-(a.Y+b.Y)/2) < 8 {
			t.Errorf("no arc: %v", line)
		}
		// It is chosen where it is drawn.
		if got := p.linkUnder(s.gtx, p.fit*float32(p.view.scale), mid); got != linkKey(*l) {
			t.Errorf("under its middle: %q", got)
		}
	}
	find := func(names ...string) *topology.Link {
		for label, l := range is {
			if strings.Contains(label, names[0]) && strings.Contains(label, names[1]) {
				return l
			}
		}
		t.Fatalf("no session of %v: %v", names, is)
		return nil
	}
	ospf, up, down := find("core", "rtr"), find("rtr", "AS 64500"), find("rtr", "AS 64501")
	if col, dash, _ := sessionStyle(ospf, c); col != protocolColour(layers.OSPF, c) || dash != 0 || !ospf.Over {
		t.Errorf("OSPF: %v, %v", col, ospf)
	}
	if col, dash, _ := sessionStyle(down, c); col != c.Bad || dash == 0 {
		t.Errorf("one that is down: %v", col)
	}
	s.wants(fmt.Sprintf("%d devices, %d links", devices, cables), "OSPF · area 0", "BGP · AS 64500", "10.0.0.254", "VRRP · rtr answers", "BGP · down: Active",
		"1 session down", "VRRP active", "VRRP standby")
	s.panelWants(p, panelLayers, "OSPF: 1 session", "BGP: 1 session", "1 session down")

	s.push(p.layers.rows["routing ospf 0.0.0.0"])
	s.frame()
	if p.lit == nil || !p.lit.nodes[floorRouter] || p.lit.nodes[floorServer] || p.linkThere(*ospf) != 1 || p.linkThere(*up) == 1 {
		t.Errorf("lit: %+v", p.lit)
	}
	s.wants("OSPF · area 0: 2 devices")
	s.push(&p.barClose)

	p.choose(chosen{link: linkKey(*down)})
	s.frame()
	s.wants("BGP session", "As rtr says it", "→ 198.51.100.9", "AS 64501", "The last one ended with: Hold Timer Expired")
	p.choose(chosen{node: floorRouter})
	s.frame()
	s.wants("router ID 10.255.0.5 · AS 65010", "It answers for 10.0.0.254 (VRRP 1)")
	p.choose(chosen{node: floorCore})
	s.frame()
	s.wants("It is ready to answer for 10.0.0.254 (VRRP 1)", "It leaves 1 other router")
	p.choose(chosen{node: up.A})
	if p.byID[up.A].Kind != topology.KindPeer {
		p.choose(chosen{node: up.B})
	}
	s.frame()
	s.wants("Router outside the map", "203.0.113.1", "since")

	svg := s.u.svgOf(c, "")
	if strings.Count(svg, "<polyline") != 3 || !strings.Contains(svg, "(BGP) · down: Active") || !strings.Contains(svg, "VRRP active") {
		t.Error("the file does not say it")
	}
	s.u.anon.on = true
	s.frame()
	if said := s.drawn() + s.u.svgOf(c, ""); strings.Contains(said, "203.0.113.1") || strings.Contains(said, "10.0.0.254") {
		t.Error("an address is shown in Anonymous Mode")
	}
}

// What is wrong with an address that is shared, and why a session stays where it
// is.
func TestWhatIsSaidOfTheRouting(t *testing.T) {
	s, _ := openFloor(t, floorRouting)
	has := func(role layers.Role, alone bool) topology.Member {
		return topology.Member{Node: floorCore, Shared: layers.Shared{Protocol: layers.HSRP, Role: role, Alone: alone}}
	}
	for _, c := range []struct {
		want string
		of   []topology.Member
	}{
		{"two answer for it", []topology.Member{has(layers.RoleActive, false), has(layers.RoleActive, false)}},
		{"nobody answers for it", []topology.Member{has(layers.RoleStandby, false), has(layers.RoleListening, false)}},
		{"nobody there to take over", []topology.Member{has(layers.RoleActive, true)}},
		{"HSRP · core answers", []topology.Member{has(layers.RoleActive, false)}},
		{"HSRP", []topology.Member{has(layers.RoleStandby, false)}},
	} {
		if got, _ := s.u.sharedState(&topology.Gateway{Protocol: layers.HSRP, Members: c.of}); got != c.want {
			t.Errorf("%q for %q", got, c.want)
		}
	}
	stuck := &topology.Session{Protocol: layers.OSPF, Is: layers.SessionForming, AtA: []layers.Session{{Protocol: layers.OSPF, Is: layers.SessionForming, State: "ExStart"}}}
	if w, _ := s.u.sessionState(stuck); w != "not established: ExStart" || !strings.Contains(s.u.sessionHint(stuck), "MTU") {
		t.Errorf("%q, %q", w, s.u.sessionHint(stuck))
	}
	for area, want := range map[string]string{"0.0.0.0": "0", "0.0.0.7": "7", "10.1.0.0": "10.1.0.0"} {
		if got := areaName(area); got != want {
			t.Errorf("%s is %s", area, got)
		}
	}
}
