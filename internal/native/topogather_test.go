package native

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// openSites is the floor of openFloor, on two sites: what is on sw-b is in Lyon, and
// the server says nothing of where it is.
func openSites(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openFloor(t, floorVLANs)
	for i, at := range []string{"Paris, rack 1", "Paris, floor 2", "Lyon, floor 1", "", "Paris, rack 1"} {
		s.app.seen[i].Location = at
	}
	s.size.Y = 2200 // the whole of a panel
	s.push(&p.refresh)
	s.settle("where they are", func() bool { return p.reading == nil && !p.stale && p.all.Nodes[0].Location != "" })
	return s, p
}

// gather has the map gathered by something, as the choice in the bar does.
func (s *shell) gather(p *topoPage, by string) {
	s.t.Helper()
	p.by.Selected = slices.Index(mapGatherings, by)
	p.showView(p.shown().Core, by)
	s.settle("gathered by "+by, func() bool { return !p.stale && p.layers.stop == nil })
	s.frame()
	s.frame()
}

// outlines are the groups of the map as they are written on it, with how many
// devices each has.
func (s *shell) outlines(p *topoPage) string {
	var out []string
	for _, o := range p.groups {
		out = append(out, fmt.Sprintf("%s %d", s.u.groupTitle(o.key), len(o.nodes)))
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// A map is gathered by one thing at a time, each with the places it was left with.
func TestAMapIsGatheredByWhatIsChosen(t *testing.T) {
	s, p := openSites(t)
	s.app.book.Groups = []app.TargetGroup{{ID: "a", Name: "Site A"}, {ID: "b", Name: "Lab"}}
	s.app.book.Assignments = map[string]string{"10.0.0.1": "a", "10.0.0.2": "a", "10.0.0.3": "b", "10.0.0.4": "b", "10.0.0.5": "a"}
	s.wants("IP network", "10.0.0.0/24")
	network := *p.pos[floorCore]
	asked := len(s.app.netCalls())
	for _, c := range []struct{ by, want string }{
		{bySite, "Lyon 2, Paris 3"},
		{byRole, "Access switches 2, Backbone switches 1, Routers and firewalls 1, Servers and computers 1"},
		{byTargets, "Lab 2, Site A 3"},
		{bySwitch, "sw-b 2"},
		{byNothing, ""},
	} {
		s.gather(p, c.by)
		if c.by == byTargets {
			s.u.network.bookAt = time.Time{}
			s.settle("the groups", func() bool { return len(p.groups) == 2 && !p.stale })
		}
		if got := s.outlines(p); got != c.want {
			t.Errorf("by %q: %s, not %s", c.by, got, c.want)
		}
		if n := len(p.areas(time.Now())); n != len(p.groups) {
			t.Errorf("by %q: %d outlines for %d groups", c.by, n, len(p.groups))
		}
	}
	if got := len(s.app.netCalls()); got != asked {
		t.Errorf("%d questions asked for the sake of the drawing", got-asked)
	}
	s.gather(p, byNetwork)
	if *p.pos[floorCore] != network {
		t.Errorf("the core was at %v and is at %v", network, *p.pos[floorCore])
	}
	if d := s.kept().Maps[0]; d.Group != byNetwork || len(d.Others) != 5 || len(d.Others["site"].Spots) != 5 {
		t.Errorf("kept %q, %v", d.Group, d.Others)
	}
}

// The VLANs are asked for when the devices are gathered by them, and are not drawn
// for that.
func TestAMapIsGatheredByVLAN(t *testing.T) {
	s, p := openSites(t)
	s.gather(p, byVLAN)
	s.settle("the VLANs", func() bool { return len(p.groups) > 0 && !p.stale })
	if len(p.groups) != 1 || !slices.Equal(p.groups[0].nodes, []string{floorServer}) || !strings.HasPrefix(s.u.groupTitle(p.groups[0].key), "VLAN ") {
		t.Fatalf("%+v", p.groups)
	}
	for _, l := range p.graph.Links {
		if l.VLANs != nil {
			t.Errorf("%s — %s is drawn with its VLANs", l.A, l.B)
		}
	}
	if p.shown().layer(layers.Vlans) || len(p.vlans) > 0 {
		t.Error("the layer was put on")
	}
	s.fromPanel(p, panelLook, &p.coreOnly)
	s.settle("the infrastructure", func() bool { return p.shown().Core && !p.stale })
	s.frame()
	s.wants("is folded into the switches here")
}

// Where a device is can be written once and for all, on the targets nobody had.
func TestASiteIsNamedAndWrittenOnItsTargets(t *testing.T) {
	s, p := openSites(t)
	s.app.book.SetPlace("10.0.0.5", app.TargetPlace{Site: "Paris", Rack: "3"})
	s.gather(p, bySite)
	s.u.network.bookAt = time.Time{}
	s.settle("the targets", func() bool { return p.book.sites["10.0.0.5"] != "" && !p.stale })
	paris := mapKey(bySite, "paris")
	p.chooseGroup(paris)
	s.frame()
	s.frame()
	s.wants("1 by the location you wrote", "2 by what the device says", "3 devices", "10.0.0.0/24")
	s.push(&p.siteWrite)
	s.settle("the sites", func() bool { return len(p.book.sites) == 3 && !p.stale })
	if at := s.app.book.Place("10.0.0.5"); at.Site != "Paris" || at.Rack != "3" {
		t.Errorf("what was written is %+v", at)
	}
	if at := s.app.book.Place("10.0.0.2"); at.Site != "Paris" {
		t.Errorf("sw-a is at %+v", at)
	}
	if at := s.app.book.Place("10.0.0.3"); at.Site != "" {
		t.Errorf("sw-b is at %+v", at)
	}
	s.frame()
	if p.net != paris || strings.Contains(s.drawn(), "Write “Paris”") {
		t.Errorf("%q is chosen, and the button is there: %v", p.net, strings.Contains(s.drawn(), "Write “Paris”"))
	}

	// The search knows the sites, by what the devices say and by what is written.
	for text, want := range map[string][]string{"paris": {floorCore, floorA, floorRouter}, "floor 1": {floorB}, "LYON": {floorB, floorServer}} {
		p.find.SetText(text)
		if _, got := s.u.lookedFor(); len(got) != len(want) || slices.ContainsFunc(want, func(id string) bool { return !slices.Contains(got, id) }) {
			t.Errorf("%q finds %v", text, got)
		}
	}
	p.find.SetText("")

	// Under a name of one's own, it is that one which is written.
	lyon := mapKey(bySite, "lyon")
	p.chooseGroup(lyon)
	s.frame()
	p.netName.SetText("Lyon Part-Dieu")
	s.frame()
	s.frame()
	s.wants("Lyon Part-Dieu", "1 by what the device says", "1 by what it is linked to")
	s.push(&p.siteWrite)
	s.settle("the site", func() bool { return p.groupAt[mapKey(bySite, "lyon part dieu")] != nil && !p.stale })
	if at := s.app.book.Place("10.0.0.3"); at.Site != "Lyon Part-Dieu" || s.app.book.Place("10.0.0.4").Site != at.Site || s.kept().Names[lyon] != "" {
		t.Errorf("sw-b is at %+v, names %v", at, s.kept().Names)
	}
}

// A device written to be elsewhere leaves the outline it was in, unless somebody
// has put it where it is.
func TestADeviceGoesToItsNewSite(t *testing.T) {
	s, p := openLarge(t)
	for i := range s.app.seen {
		s.app.seen[i].Location = "Paris"
	}
	s.app.seen[len(s.app.seen)-1].Location = "Lyon"
	s.push(&p.refresh)
	s.settle("the map", func() bool {
		return p.reading == nil && !p.stale && slices.ContainsFunc(p.all.Nodes, func(n topology.Node) bool { return n.Location == "Lyon" })
	})
	s.gather(p, bySite)
	last := func(back int) string { return p.asIs(s.app.seen[len(s.app.seen)-back].Address) }
	moved, held := last(2), last(3)
	p.moveTo(held, *p.pos[held])
	was, stays, other := *p.pos[moved], *p.pos[held], *p.pos[last(5)]
	s.app.seen[len(s.app.seen)-2].Location, s.app.seen[len(s.app.seen)-3].Location = "Lyon", "Lyon"
	s.push(&p.refresh)
	s.settle("the move", func() bool { return p.reading == nil && !p.stale && len(p.groupAt[mapKey(bySite, "lyon")].nodes) == 3 })
	s.frame()
	if *p.pos[moved] == was || *p.pos[held] != stays || *p.pos[last(5)] != other {
		t.Errorf("%v to %v; held %v to %v; another %v to %v", was, *p.pos[moved], stays, *p.pos[held], other, *p.pos[last(5)])
	}
}

// asIs is the node of a device by its address.
func (p *topoPage) asIs(address string) string {
	for id, at := range p.asked {
		if slices.Contains(at, address) {
			return id
		}
	}
	return ""
}

// The networks are a layer when the outlines are something else's: a halo, a list,
// and all of one shown at once.
func TestTheNetworksAreALayer(t *testing.T) {
	s, p := openSites(t)
	p.openPanel(panelLayers)
	s.frame()
	if strings.Contains(s.drawn(), "Halo:") || slices.ContainsFunc(p.shown().offered(), func(y mapLayer) bool { return y.id == layerNets }) {
		t.Error("the networks are offered twice")
	}
	s.gather(p, bySite)
	asked := len(s.app.netCalls())
	s.tick(p.layers.on[layerNets])
	s.settle("the networks", func() bool { return !p.stale })
	s.frame()
	s.wants("Halo: its IP network")
	p.openBoard(boardLayers)
	s.frame()
	s.wants("10.0.0.0/24")
	if len(s.app.netCalls()) != asked {
		t.Error("something was asked for them")
	}
	if _, ok := p.haloOf(floorServer, s.u.th.C); !ok {
		t.Error("the server has none")
	}
	if svg := s.u.svgOf(s.u.th.C, ""); strings.Count(svg, "<title>10.0.0.0/24</title>") != 5 || !strings.Contains(svg, ">Paris</text>") {
		t.Errorf("%d halos in the file", strings.Count(svg, "<title>10.0.0.0/24</title>"))
	}
	p.spotRow(layerNets + " 10.0.0.0/24")
	s.frame()
	if p.lit == nil || len(p.lit.nodes) != 5 {
		t.Errorf("%+v is lit", p.lit)
	}

	// Anonymous, no place is said, and which are together still is.
	s.u.anon.on = true
	s.frame()
	if d := s.drawn(); strings.Contains(d, "Paris") || strings.Contains(d, "Lyon") || !strings.Contains(d, "Group 1") {
		t.Errorf("drawn: %s", d)
	}
	if svg := s.u.svgOf(s.u.th.C, ""); strings.Contains(svg, "Paris") || strings.Contains(svg, "10.0.0.0") {
		t.Error("the file says where")
	}
	s.u.anon.on = false

	// Back to the networks, they are no layer any more.
	s.gather(p, byNetwork)
	if _, ok := p.haloOf(floorServer, s.u.th.C); ok || strings.Contains(s.drawn(), "Halo:") {
		t.Error("the halo stays with the outlines")
	}
}

// What nothing says how to gather is said so.
func TestAMapThatCannotBeGathered(t *testing.T) {
	s, p := openFloor(t, floorVLANs)
	s.app.layered = func(string) app.LayerReading { return app.LayerReading{At: time.Now()} }
	s.gather(p, byVLAN)
	s.settle("nothing", func() bool { return !p.layers.read[layerOf{p.shown().ID, layers.Vlans}].IsZero() && !p.stale })
	s.frame()
	s.wants("Nothing says yet how to group these devices this way")
}

// What hangs from one device is around it, whatever their number, and nothing is
// closer than its name allows.
func TestALargeSiteIsLaidOutInFans(t *testing.T) {
	var g topology.Graph
	add := func(id, on string) {
		g.Nodes = append(g.Nodes, topology.Node{ID: id})
		if on != "" {
			g.Links = append(g.Links, topology.Link{A: id, B: on})
		}
	}
	add("core", "")
	for sw := range 4 {
		hub := fmt.Sprint("sw", sw)
		add(hub, "core")
		for i := range []int{3, 9, 24, 48}[sw] {
			add(fmt.Sprint(hub, "-", i), hub)
		}
	}
	at := fans(g, false)
	if len(at) != len(g.Nodes) {
		t.Fatalf("%d of %d placed", len(at), len(g.Nodes))
	}
	apart := func(a, b string) float64 { return math.Hypot(at[a].X-at[b].X, at[a].Y-at[b].Y) }
	for i, a := range g.Nodes {
		for _, b := range g.Nodes[i+1:] {
			if d := apart(a.ID, b.ID); d < 0.85*spotRoom {
				t.Errorf("%s and %s are %.0f apart", a.ID, b.ID, d)
			}
		}
	}
	reach := map[string]float64{}
	for _, l := range g.Links {
		if strings.Contains(l.A, "-") {
			reach[l.B] = max(reach[l.B], apart(l.A, l.B))
		}
	}
	for hub, r := range reach {
		for _, l := range g.Links {
			if strings.Contains(l.A, "-") && l.B != hub && apart(l.A, hub) < r {
				t.Errorf("%s is among those of %s", l.A, hub)
			}
		}
	}
	if fans(topology.Graph{Nodes: g.Nodes[:10], Links: g.Links[:9]}, false) != nil {
		t.Error("a few are left to the forces between them")
	}
}
