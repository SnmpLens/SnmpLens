package native

import (
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/topology"
)

// openRacks is the floor of openFloor in one site: the core over the server in the
// rack 1 of a room, the router in the next, a switch on the first floor and one
// that says only its site.
func openRacks(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openFloor(t, floorVLANs)
	for i, at := range []string{"Paris, server room, rack 1, U40", "Paris, floor 1, room 12", "Paris", "Paris, rack 1, U12", "Paris, server room, rack 2, U3"} {
		s.app.netMu.Lock()
		s.app.seen[i].Location = at
		s.app.netMu.Unlock()
	}
	s.push(&p.refresh)
	s.settle("where they are", func() bool { return p.reading == nil && !p.stale })
	s.size.Y = 2200
	s.frame()
	return s, p
}

func (s *shell) titles(p *topoPage) string {
	var out []string
	for _, o := range p.groups {
		out = append(out, s.u.groupTitle(o.key))
	}
	return strings.Join(out, ", ")
}

// A site is gathered by floor, by room and by rack, whose titles say what tells
// them from each other and nothing that is the same for all.
func TestAMapIsGatheredByPlace(t *testing.T) {
	s, p := openRacks(t)
	for _, c := range []struct{ by, want string }{
		{byFloor, "Floor 1, Floor not said"},
		{byRoom, "Floor 1 · Room 12, server room, Room not said"},
		{byRack, "Floor 1 · Rack not said, server room · Rack 1, server room · Rack 2, Rack not said"},
	} {
		s.gather(p, c.by)
		if got := s.titles(p); got != c.want {
			t.Errorf("by %s: %s, not %s", c.by, got, c.want)
		}
	}
	// The core is over the server, and stays so.
	core, srv := *p.pos[floorCore], *p.pos[floorServer]
	if core.X != srv.X || srv.Y-core.Y != rowHeight {
		t.Errorf("the core is at %v and the server at %v", core, srv)
	}
	p.choose(chosen{node: floorCore})
	s.frame()
	s.wants("server room · Rack 1", "Position in the rack: 40", "From what the device says of where it is.")
	p.find.SetText("rack 2")
	if _, got := s.u.lookedFor(); !slices.Equal(got, []string{floorRouter}) {
		t.Errorf("rack 2 has %v", got)
	}
	p.find.SetText("")

	// Whoever is shown the map is not told where things are.
	s.u.anon.on = true
	s.frame()
	if drawn := s.drawn(); strings.Contains(drawn, "server room") || strings.Contains(drawn, "rack: 40") {
		t.Error("the place is shown")
	}
}

// What nobody says is written on the targets, in the window that is for it; what is
// written there is the map's at once.
func TestAPlaceIsWrittenOnTheTargets(t *testing.T) {
	s, p := openRacks(t)
	s.gather(p, byFloor)
	unsaid := p.groups[1]
	p.chooseGroup(unsaid.key)
	s.frame()
	s.frame()
	s.wants("Nothing says it of these devices", "Write it on 4 targets")
	s.push(&p.siteWrite)
	s.settle("the targets", func() bool { return s.u.targets.open })
	s.frame()
	d := &s.u.targets
	if n := d.table.Ticks(); n != 4 || !d.several() {
		t.Fatalf("%d targets are ticked", n)
	}
	d.many.place.eds[placeFloor].SetText("Ground floor")
	s.push(&d.many.apply)
	s.settle("the floors", func() bool { return s.app.book.Place("10.0.0.1").Floor == "Ground floor" })
	s.u.closeTargets()
	s.u.network.bookAt = time.Time{}
	s.settle("the map", func() bool { return !p.stale && len(p.groups) == 2 && !p.groups[1].guessed })
	if got := s.titles(p); got != "Floor 1, Ground floor" {
		t.Errorf("gathered as %s", got)
	}
	if how := p.sites[floorCore].How; how != topology.SiteWritten {
		t.Errorf("known by %d", how)
	}
}

// The map of a site opens on its floors, that of a floor on its rooms, and that of
// a rack as it is; where nothing tells the devices from each other, their networks do.
func TestAPlaceOpensOnWhatIsInIt(t *testing.T) {
	s, p := openRacks(t)
	of := p.shown()
	for _, c := range []struct{ by, group, want string }{
		{bySite, "Paris", byFloor}, {byFloor, "Floor not said", byRoom}, {byFloor, "Floor 1", byNetwork}, {byRoom, "server room", byRack},
		{byRack, "server room · Rack 1", byRack},
	} {
		p.showMap(of)
		s.gather(p, c.by)
		i := slices.IndexFunc(p.groups, func(o mapGroup) bool { return s.u.groupTitle(o.key) == c.group })
		if i < 0 {
			t.Fatalf("no %q in %s", c.group, s.titles(p))
		}
		want := slices.Sorted(maps.Keys(p.within(&isolation{kind: aloneNet, id: p.groups[i].key, of: p.groupOf})))
		s.u.openPart(p.partFor(partGroup, p.groups[i].key))
		s.frame()
		if got := slices.Sorted(slices.Values(p.drawnIDs())); p.shown().Group != c.want || !slices.Equal(got, want) {
			t.Errorf("%s: by %q with %v, not by %q with %v", c.group, p.shown().Group, got, c.want, want)
		}
	}
}

// A map where nothing says any floor says so.
func TestNoFloorIsSaid(t *testing.T) {
	s, p := openFloor(t, floorVLANs)
	s.gather(p, byFloor)
	s.wants("Nothing says yet how to group these devices this way")
}

// A full rack is in columns read from the top, which no turn of the layout undoes.
func TestARackIsStacked(t *testing.T) {
	var g topology.Graph
	of, racked := map[string]string{}, map[string]int{}
	for i := range 20 {
		id := string(rune('a' + i))
		g.Nodes = append(g.Nodes, topology.Node{ID: id})
		of[id], racked[id] = "@rack 1", 20-i
		g.Links = append(g.Links, topology.Link{A: "core", B: id})
	}
	g.Nodes = append(g.Nodes, topology.Node{ID: "core"})
	for _, shape := range []string{shapeOrganic, shapeTree, shapeStar, shapeRing} {
		l := layOutNetworks(g, linkedTo(g), of, shape, nil, racked, 1300, 700)
		top := l.places["t"]
		for id, n := range racked {
			at := l.places[id]
			dx, dy := at.X-top.X, at.Y-top.Y
			if wantX, wantY := float64((n-1)/7)*rowStep, float64((n-1)%7)*rowHeight; math.Abs(dx-wantX) > 1e-6 || math.Abs(dy-wantY) > 1e-6 {
				t.Errorf("%q: %s, %d from the top, is %v,%v from the first", shape, id, n, dx, dy)
			}
		}
	}
}

// What a target's place is reaches the map whole.
func TestAWrittenPlaceIsWhole(t *testing.T) {
	at := app.TargetPlace{Site: "a", Building: "b", Floor: "c", Room: "d", Rack: "e", Unit: "f", Notes: "g"}
	if got := writtenPlace(at); got != (topology.Place{Site: "a", Building: "b", Floor: "c", Room: "d", Rack: "e", Unit: "f"}) {
		t.Errorf("%+v", got)
	}
}
