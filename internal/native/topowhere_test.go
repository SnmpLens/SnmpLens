package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/routes"
	"SnmpLens/pkg/topology"
)

// siteMap goes to the map of a site, from the whole one gathered by site.
func (s *shell) siteMap(p *topoPage, site string) *netMap {
	s.t.Helper()
	s.u.openPart(p.partFor(partGroup, mapKey(bySite, topology.SiteKey(site))))
	s.frame()
	s.frame()
	return p.shown()
}

// The panel of a cable says where its two ends are, and leads from the map of one
// site to that of the other, on the device at its end; going back is to the map one
// was on, with the cable still chosen.
func TestACableLeadsToTheOtherSite(t *testing.T) {
	s, p := openSites(t)
	s.app.book.SetPlace("10.0.0.2", app.TargetPlace{Site: "Paris", Floor: "2", Room: "B2", Rack: "3", Unit: "12"})
	s.u.network.bookAt = time.Time{}
	s.gather(p, bySite)
	whole := p.shown()
	lyon := s.siteMap(p, "Lyon")
	var cable *topology.Link
	for i := range p.graph.Links {
		if l := &p.graph.Links[i]; l.A == floorA && l.B == floorB || l.A == floorB && l.B == floorA {
			cable = l
		}
	}
	if cable == nil {
		t.Fatalf("no cable leaves Lyon for sw-a: %+v", p.graph.Links)
	}
	key0 := linkKey(*cable)
	p.choose(chosen{link: key0})
	s.frame()
	s.wants("Paris · Floor 2 · Room B2 · Rack 3 · U12", "Lyon · Floor 1", "Open the map: Paris")

	// There is no map of Paris yet: it is made.
	s.push(p.where.far[floorA])
	s.settle("the map of Paris", func() bool { return p.selected == floorA && p.motion.flight != nil || p.marks.gone.node == floorA })
	paris := p.shown()
	if paris == lyon || paris.Part == nil || paris.Part.Of != whole.ID || !slices.Contains(p.drawnIDs(), floorCore) {
		t.Fatalf("the map shown is %+v, with %v", paris.Part, p.drawnIDs())
	}
	s.wants("Back to Lyon", "sw-a")
	s.push(&p.back)
	s.frame()
	s.frame()
	if p.shown() != lyon || p.link != key0 {
		t.Errorf("back on %q with %+v chosen", s.u.mapName(p.shown()), p.chosenNow())
	}

	// There and back by the same cable is one step: from Lyon one goes up.
	s.push(p.where.far[floorA])
	s.frame()
	if p.shown() != paris || len(p.doc.Maps) != 3 {
		t.Fatalf("on %q of %d maps", s.u.mapName(p.shown()), len(p.doc.Maps))
	}
	s.u.goFar(floorB)
	s.frame()
	s.frame()
	if p.shown() != lyon || p.selected != floorB || len(p.came) != 0 {
		t.Errorf("on %q at %q, come by %v", s.u.mapName(p.shown()), p.selected, p.came)
	}
	s.wants("Back to Network")

	// A part of the map one came to leads to it, and then to where one came from.
	s.u.goFar(floorA)
	s.frame()
	s.u.openPart(p.partFor(partLinks, floorCore))
	s.frame()
	for _, want := range []*netMap{paris, lyon, whole} {
		s.r.Queue(key.Event{Name: key.NameLeftArrow, Modifiers: key.ModAlt, State: key.Press})
		s.frame()
		if p.shown() != want {
			t.Fatalf("back on %q, not %q", s.u.mapName(p.shown()), s.u.mapName(want))
		}
	}
	// Going elsewhere by the list forgets it.
	p.showMap(lyon)
	s.u.goFar(floorA)
	p.showMap(whole)
	p.showMap(paris)
	s.frame()
	if p.backTo() != whole {
		t.Errorf("back leads to %+v", p.backTo())
	}

	// Whoever is not to know the devices is not told where they are.
	p.showMap(lyon)
	s.u.anon.on = true
	p.choose(chosen{link: key0})
	s.frame()
	s.frame()
	if drawn := s.drawn(); strings.Contains(drawn, "Paris") || strings.Contains(drawn, "B2") || !strings.Contains(drawn, "Open its map") {
		t.Errorf("masked, it is drawn: %s", drawn)
	}
}

// From the map of a floor, a cable to another site leads to the map of that site.
func TestACableOfAFloorLeadsToTheSite(t *testing.T) {
	s, p := openSites(t)
	s.gather(p, bySite)
	paris := s.siteMap(p, "Paris")
	s.gather(p, byFloor)
	var floor string
	for _, o := range p.groups {
		if slices.Contains(o.nodes, floorA) {
			floor = o.key
		}
	}
	s.u.openPart(p.partFor(partGroup, floor))
	s.frame()
	if !slices.Contains(p.drawnIDs(), floorB) || p.lineage(p.shown())[1] != paris {
		t.Fatalf("the floor has %v", p.drawnIDs())
	}
	part, _ := p.farPart(floorB)
	if part == nil || part.Of != p.doc.Maps[0].ID || part.ID != mapKey(bySite, topology.SiteKey("Lyon")) {
		t.Errorf("sw-b is on the map %+v", part)
	}
	if part, _ := p.farPart(floorCore); part == nil || part.Of != paris.ID {
		t.Errorf("the core, of the same site, is on the map %+v", part)
	}
	if part, _ := p.farPart(floorA); part != nil {
		t.Errorf("sw-a, of the floor, is on the map %+v", part)
	}
}

// A path to what the map of a site has not is shown on the nearest map with both,
// with the way back; one that only goes through elsewhere says so, and offers it.
func TestAPathLeavesTheMapOfASite(t *testing.T) {
	s, p := openSites(t)
	s.app.ways = map[string][]routes.Route{
		"10.0.0.4": {way("0.0.0.0/0", "10.0.0.5", "eth0")},
		"10.0.0.5": {way("10.0.0.0/24", "", "Vl1")},
		"10.0.0.3": {way("0.0.0.0/0", "10.0.0.5", "Vl1")},
	}
	s.gather(p, bySite)
	whole := p.shown()
	lyon := s.siteMap(p, "Lyon")
	if slices.Contains(p.drawnIDs(), "d:10.0.0.5") {
		t.Fatalf("the router is on the map of Lyon")
	}
	s.fromPanel(p, panelStudy, &p.trace.toggle)
	s.path(p, "srv", "rtr")
	if p.trace.wrong != "" || p.shown() != whole || p.trace.goal != "10.0.0.5" {
		t.Fatalf("%q on %q, to %q", p.trace.wrong, s.u.mapName(p.shown()), p.trace.goal)
	}
	s.wants("Back to Lyon")
	s.push(&p.back)
	s.frame()
	if p.shown() != lyon {
		t.Fatalf("back on %q", s.u.mapName(p.shown()))
	}

	// Both ends are there, and the way is by the router.
	s.path(p, "srv", "10.0.0.3")
	if p.shown() != lyon || !slices.Equal(p.offMap(), []string{"d:10.0.0.5"}) {
		t.Fatalf("on %q, off the map %v", s.u.mapName(p.shown()), p.offMap())
	}
	s.wants("The way goes through 1 device that is not on this map.", "rtr")
	s.push(&p.trace.widen)
	s.frame()
	s.frame()
	if p.shown() != whole || p.trace.path == nil || len(p.offMap()) != 0 || p.views.wayTo {
		t.Errorf("on %q with %+v", s.u.mapName(p.shown()), p.trace.path)
	}
	// What nobody has is still said.
	s.path(p, "srv", "nobody")
	if !strings.Contains(p.trace.wrong, "nobody") {
		t.Errorf("a path to nobody: %q", p.trace.wrong)
	}
}

// What is looked for and is not on the map shown is found on the others, those like
// it first; what is on none is said to be, with its sheet.
func TestADeviceIsLookedForOnEveryMap(t *testing.T) {
	s, p := openSites(t)
	s.gather(p, bySite)
	whole := p.shown()
	paris := s.siteMap(p, "Paris")
	inParis := len(paris.Spots)
	p.showMap(whole)
	s.frame()
	lyon := s.siteMap(p, "Lyon")
	places := len(lyon.Spots)

	p.find.SetText("rtr")
	s.settle("the router", func() bool { return len(p.index.found) == 1 })
	if d := p.index.found[0]; d.id != "d:10.0.0.5" || !slices.Equal(d.maps, []*netMap{paris, whole}) {
		t.Fatalf("found %+v", d)
	}
	s.frame()
	s.wants("Not on this map", "rtr", "Network")
	s.push(p.awayClick(p.index.found[0], paris))
	s.frame()
	s.frame()
	s.frame()
	if p.shown() != paris || p.selected != "d:10.0.0.5" || p.find.Text() != "" {
		t.Errorf("on %q at %q", s.u.mapName(p.shown()), p.selected)
	}
	s.wants("Back to Lyon")
	if len(lyon.Spots) != places || len(paris.Spots) != inParis {
		t.Errorf("Lyon had %d places, and has %d; Paris %d and %d", places, len(lyon.Spots), inParis, len(paris.Spots))
	}

	// One that is here is not said to be elsewhere, and the far end of a cable is of
	// its own map alone.
	p.find.SetText("sw-")
	s.settle("both switches", func() bool { return len(p.index.pages) == 3 && p.index.of.text == "sw-" })
	if len(p.index.found) != 0 {
		t.Errorf("found elsewhere: %+v", p.index.found)
	}

	// Return goes there too.
	p.find.SetText("srv")
	s.settle("the server", func() bool { return len(p.index.found) == 1 })
	if d := p.index.found[0]; !slices.Equal(d.maps, []*netMap{lyon, whole}) {
		t.Fatalf("found %+v", d)
	}
	s.gtx.Execute(key.FocusCmd{Tag: &p.find})
	s.frame()
	s.r.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	s.frame()
	s.frame()
	if p.shown() != lyon || p.selected != floorServer {
		t.Errorf("on %q at %q", s.u.mapName(p.shown()), p.selected)
	}

	// A map of a few devices, and a target on no map.
	p.showMap(whole)
	whole.Some, whole.Devices = true, []string{"10.0.0.1", "10.0.0.2", "10.0.0.3"}
	p.mapChanged(whole)
	s.app.book.List = append(s.app.book.List, app.Target{Address: "10.0.0.99", Label: "spare", Enabled: true})
	s.u.network.bookAt = time.Time{}
	p.find.SetText("spare")
	s.settle("the spare", func() bool { return len(p.index.found) == 1 && len(p.index.found[0].maps) == 0 })
	s.frame()
	s.wants("On no map", "Device sheet")

	s.u.anon.on = true
	p.find.SetText("spare")
	s.frame()
	if len(p.index.found) != 0 {
		t.Errorf("masked, found by its name: %+v", p.index.found)
	}
}
