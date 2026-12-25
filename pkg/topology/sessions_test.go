package topology

import (
	"net/netip"
	"testing"

	"SnmpLens/pkg/layers"
)

func speaks(protocol, with string, is layers.Standing) layers.Session {
	return layers.Session{Protocol: protocol, With: netip.MustParseAddr(with), Is: is}
}

// The two ends of a session are one link, and what is at the end of one with a
// provider is drawn when the devices that were only heard of are.
func TestTheSessionsBetweenRouters(t *testing.T) {
	made := func() (*Graph, map[string]*layers.Routing, map[string][]string) {
		g := &Graph{
			Nodes: []Node{{ID: "core"}, {ID: "fw"}, {ID: "rtr"}, {ID: "far", Address: "10.9.0.1"}, {ID: "old", Silent: true}},
			Links: []Link{{A: "core", B: "fw"}, {A: "core", B: "rtr"}},
		}
		isp := speaks(layers.BGP, "203.0.113.1", layers.SessionUp)
		isp.AS = 64500
		byName := speaks(layers.OSPF, "172.16.0.9", layers.SessionUp)
		byName.Router = "9.9.9.9"
		return g, map[string]*layers.Routing{
			"core": {Sessions: []layers.Session{speaks(layers.OSPF, "10.0.0.254", layers.SessionUp), speaks(layers.OSPF, "10.0.0.253", layers.SessionUp), speaks(layers.OSPF, "10.0.0.8", layers.SessionUp)}},
			"fw":   {Sessions: []layers.Session{speaks(layers.OSPF, "10.0.0.1", layers.SessionUp), speaks(layers.OSPF, "10.0.0.253", layers.SessionAside), isp}},
			"rtr":  {Sessions: []layers.Session{speaks(layers.OSPF, "10.0.0.1", layers.SessionForming), speaks(layers.OSPF, "10.0.0.254", layers.SessionAside), byName}},
			"far":  {Router: "9.9.9.9"},
			"old":  {Sessions: []layers.Session{speaks(layers.OSPF, "10.0.0.1", layers.SessionUp)}},
		}, map[string][]string{"core": {"10.0.0.1"}, "fw": {"10.0.0.254", "203.0.113.2"}, "rtr": {"10.0.0.253"}, "old": {"10.0.0.8"}}
	}
	find := func(g *Graph, a, b string) *Link {
		for i := range g.Links {
			if l := &g.Links[i]; l.Session != nil && (l.A == a && l.B == b || l.A == b && l.B == a) {
				return l
			}
		}
		return nil
	}
	g, said, own := made()
	AddSessions(g, said, own, true)
	if len(g.Links) != 2+5 || len(g.Nodes) != 6 {
		t.Fatalf("%d links, %d devices", len(g.Links), len(g.Nodes))
	}
	peer := g.Nodes[5]
	if peer.Kind != KindPeer || peer.Name != "AS 64500" || peer.Address != "203.0.113.1" {
		t.Errorf("the provider: %+v", peer)
	}
	for _, c := range []struct {
		a, b                       string
		is                         layers.Standing
		both, disagree, over, pass bool
	}{
		{"core", "fw", layers.SessionUp, true, false, true, false},
		{"core", "rtr", layers.SessionForming, true, true, true, false},
		{"fw", peer.ID, layers.SessionUp, false, false, false, true},
		{"rtr", "far", layers.SessionUp, false, false, false, true}, // by what it is known as
		{"core", "old", layers.SessionUp, true, false, false, true}, // the core says so
	} {
		l := find(g, c.a, c.b)
		if l == nil || l.Wired() || l.Lost {
			t.Errorf("%s to %s: %+v", c.a, c.b, l)
			continue
		}
		if l.Session.Is != c.is || l.Both != c.both || l.Session.Disagree != c.disagree || l.Over != c.over || l.Passable() != c.pass {
			t.Errorf("%s to %s: %+v %+v", c.a, c.b, l, l.Session)
		}
	}
	if find(g, "fw", "rtr") != nil {
		t.Error("two that leave it to a third are drawn as if they spoke")
	}

	g, said, own = made()
	said["core"].Sessions = nil
	AddSessions(g, said, own, false)
	if l := find(g, "core", "old"); len(g.Nodes) != 5 || l == nil || !l.Lost || l.Passable() {
		t.Errorf("%d devices, and one that no longer answers: %+v", len(g.Nodes), l)
	}
}

func TestTheAddressesRoutersShare(t *testing.T) {
	has := func(address string, role layers.Role, priority int, alone bool) *layers.Routing {
		return &layers.Routing{Shared: []layers.Shared{{Protocol: layers.HSRP, Group: 1, Address: netip.MustParseAddr(address), Role: role, Priority: priority, Alone: alone}}}
	}
	g := &Graph{Nodes: []Node{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "gone", Silent: true}}, Links: []Link{{A: "a", B: "b"}}}
	got := GatewaysOf(g, map[string]*layers.Routing{"a": has("10.0.0.1", layers.RoleStandby, 90, false), "b": has("10.0.0.1", layers.RoleActive, 110, false),
		"c": has("10.0.0.1", layers.RoleActive, 100, true), "d": has("10.0.0.0", layers.RoleStandby, 100, false), "gone": has("10.0.0.1", layers.RoleActive, 100, false)})
	if len(got) != 3 {
		t.Fatalf("%+v", got) // the same address at two sites is two
	}
	if w := got[1]; len(w.Members) != 2 || w.Members[0].Node != "b" || w.Active() != 1 || w.Alone() {
		t.Errorf("shared by two: %+v", w)
	}
	if w := got[2]; w.Members[0].Node != "c" || !w.Alone() {
		t.Errorf("by one: %+v", w)
	}
	if w := got[0]; w.Active() != 0 {
		t.Errorf("answered by none: %+v", w)
	}
}
