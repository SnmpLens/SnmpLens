package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/layers"
)

// attachedHas says what of the map is attached, under which name.
func (s *shell) attachedHas(what, label string, want ...string) {
	s.t.Helper()
	a := s.u.m.assist.attached
	if a == nil || a.label != label {
		s.t.Fatalf("%s: %+v, want %q", what, a, label)
	}
	for _, w := range want {
		if !strings.Contains(a.text, w) {
			s.t.Errorf("%s: %q is not in %q", what, w, a.text)
		}
	}
}

func TestTheAssistantIsAskedAboutTheMap(t *testing.T) {
	s, p := openFloor(t, floorVLANs)
	s.allowed().withAgent()
	p.setLayer(layers.Vlans, true)
	s.settle("the VLANs", func() bool {
		return !p.stale && p.layers.stop == nil && !p.layers.read[layerOf{p.shown().ID, layers.Vlans}].IsZero()
	})
	sw := p.namedDevice("sw-a")
	if sw == "" || p.namedDevice("SW-A") != sw || p.namedDevice("10.0.0.2") != sw || p.namedDevice("nobody") != "" || p.namedDevice(" ") != "" {
		t.Fatalf("sw-a is %q", sw)
	}

	head, _ := s.canvas()
	at := p.pos[sw]
	s.rightClick(p.onCanvas(head, at.X, at.Y))
	s.chooseEntry("Ask the assistant")
	s.settle("the panel", func() bool { return s.u.m.assist.open })
	s.attachedHas("a device", "sw-a", "device: sw-a (10.0.0.2)", "state: answers", "its links:", " <-> ", "named by LLDP", "VLAN")

	s.u.askAboutMap(chosen{link: linkKey(p.graph.Links[0])})
	l := p.graph.Links[0]
	s.attachedHas("a link", p.label(l.A, &s.u.anon)+" — "+p.label(l.B, &s.u.anon), "a link:", p.realName(l.A), p.realName(l.B))

	s.u.askAboutMap(chosen{net: p.groups[0].key})
	s.attachedHas("a network", s.u.groupTitle(p.groups[0].key), "a group of the map: 10.0.0.0/24", "5 devices:", "srv (10.0.0.4), host")

	s.u.m.assist.question.SetText("")
	s.u.askAboutMap(chosen{})
	s.attachedHas("the map", s.u.mapName(p.shown()), "5 devices", "devices that cut others off")
	if q := s.u.m.assist.question.Text(); !strings.HasPrefix(q, "Review this network") {
		t.Errorf("the question is %q", q)
	}

	// Masked, the panel names nobody, and what is sent is what the device is.
	s.u.anon.on = true
	s.u.askAboutMap(chosen{node: sw})
	if a := s.u.m.assist.attached; strings.Contains(a.label, "sw-a") || !strings.Contains(a.text, "sw-a") {
		t.Errorf("masked: %+v", a)
	}
}

func TestTheAssistantIsAskedAboutAPath(t *testing.T) {
	s, p := openPaths(t)
	s.allowed().withAgent()
	s.size.Y = 2000 // the whole of a panel
	p.trace.open = true
	s.frame()
	s.path(p, "access-01", "10.0.7.20")
	p.selected = ""
	s.frame()
	s.push(&p.ask)
	s.attachedHas("a path", "access-01 → 10.0.7.20", "to: 10.0.7.20", "on access-01 (10.0.0.5):", "route 0.0.0.0/0 by 10.0.0.1", "goes to core")
}

func TestTheMapOffersNoAssistantThatIsNotThere(t *testing.T) {
	s, p := openMap(t)
	s.app.noAgent = true
	s.u.m.assist.there = false
	s.u.openMapMenu(chosen{node: coreNode})
	if slices.ContainsFunc(menuLabels(&p.menu), func(l string) bool { return strings.HasPrefix(l, "Ask") }) || len(s.u.askChip()) != 0 {
		t.Errorf("offered: %q", menuLabels(&p.menu))
	}
}

// A view the assistant proposes is what the person sees once they press Show it, from
// whatever tab, and nothing changes before.
func TestAProposedViewIsShownOnTheMap(t *testing.T) {
	s, p := openSites(t)
	s.allowed()
	s.u.tab.Selected = indexOf(tabTraps)
	s.frame()
	a := s.openAssistant()
	before := p.shown().Group

	pr := s.proposed(a, agent.ToolProposeView, agent.MapViewProposal{View: "sites", Device: "srv", Summary: "Where the server is"}, false)
	if pr.state != proposalOffered || p.shown().Group != before {
		t.Fatalf("shown before it was accepted: %+v", pr)
	}
	s.wants("View of the map: ", "Goes to srv", "Where the server is")
	s.push(&pr.apply)
	s.settle("the view", func() bool { return pr.state == proposalApplied && !p.stale && p.selected != "" })
	if tabs[s.u.tab.Selected].id != tabNetwork || s.u.network.view != netTopology || p.shown().Group != bySite || p.selected != p.namedDevice("srv") {
		t.Errorf("shows %q, chosen %q", p.shown().Group, p.selected)
	}
	if q := s.lastAsked(a, "and now?"); !strings.Contains(q, "the view of the map proposed") {
		t.Errorf("told %q", q)
	}

	// Settings of its own; a device that is not there is said, and the rest shown.
	pr = s.proposed(a, agent.ToolProposeView, agent.MapViewProposal{Group: "network", Layers: []string{"links", "traffic"}, Device: "nobody"}, false)
	s.push(&pr.apply)
	s.settle("the second", func() bool { return pr.state == proposalApplied && !p.stale })
	if m := p.shown(); m.Group != byNetwork || !m.Traffic || !slices.Equal(m.Layers, []string{layers.Links}) || !strings.Contains(pr.problem, "nobody") {
		t.Errorf("shows %+v, %q", p.viewNow(), pr.problem)
	}
	pr = s.proposed(a, agent.ToolProposeView, agent.MapViewProposal{Device: "nobody"}, false)
	s.push(&pr.apply)
	s.settle("nothing to show", func() bool { return pr.problem != "" })
	if pr.state != proposalOffered {
		t.Errorf("a device that is not there: %+v", pr)
	}
}

// What the agent may name is what the window has.
func TestTheViewsTheAgentNamesAreTheWindows(t *testing.T) {
	var ready []string
	for _, v := range readyViews {
		ready = append(ready, v.ready)
	}
	groups := slices.Clone(mapGatherings)
	groups[slices.Index(groups, byNetwork)] = "network"
	shapes := slices.Clone(mapShapes)
	shapes[slices.Index(shapes, shapeOrganic)] = "organic"
	drawn := []string{agent.MapTraffic}
	for _, y := range mapLayerList {
		drawn = append(drawn, y.id)
	}
	for _, l := range []struct {
		what         string
		agents, ours []string
	}{{"views", agent.MapViews, ready}, {"groups", agent.MapGroups, groups}, {"shapes", agent.MapShapes, shapes}, {"layers", agent.MapLayers, drawn}} {
		a, o := slices.Sorted(slices.Values(l.agents)), slices.Sorted(slices.Values(l.ours))
		if !slices.Equal(a, o) {
			t.Errorf("%s: the agent has %q, the window %q", l.what, a, o)
		}
	}
}
