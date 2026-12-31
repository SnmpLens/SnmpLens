package native

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// drawnIDs are the devices drawn, in the order of their names.
func (p *topoPage) drawnIDs() []string {
	var out []string
	for _, n := range p.graph.Nodes {
		out = append(out, n.ID)
	}
	slices.Sort(out)
	return out
}

// What is behind a switch is made a map of its own: its places are its own, what
// is plugged into the switch since is on it, and it asks its own devices alone.
// The way back is a button, a key and the name of the map it comes from, and both
// are as they were left.
func TestAPartOfAMapIsAMap(t *testing.T) {
	s, p := openLarge(t)
	const sw = "d:10.2.1.10"
	whole := p.shown()
	behind := slices.Sorted(slices.Values(p.tree.under(sw)))
	all := len(p.graph.Nodes)
	if len(behind) != 10 {
		t.Fatalf("behind the switch: %v", behind)
	}
	shape := p.fromEachOther(behind)
	p.isolate(isolation{kind: aloneBehind, id: sw})
	s.frame()
	s.wants("Keep as a map")
	s.push(&p.keep)
	s.frame()
	m := p.shown()
	if m == whole || m.Part == nil || *m.Part != (childPart{Of: whole.ID, Kind: partBehind, ID: sw, Up: "d:10.2.1.1", Called: "sw-2-0"}) {
		t.Fatalf("the map shown is %+v", m)
	}
	if got := p.drawnIDs(); !slices.Equal(got, behind) || len(p.graph.Links) != 9 {
		t.Fatalf("it has %v by %d links", got, len(p.graph.Links))
	}
	if !samePlaces(shape, p.fromEachOther(behind)) {
		t.Errorf("its devices were laid out again")
	}
	s.wants("Behind sw-2-0", "Back to Network")
	if p.ended[m.ID].IsZero() || p.stateOf(p.byID[sw]) != mapAnswers {
		t.Errorf("what was read of the whole is not known of it")
	}

	// Its places are not those of the whole.
	at := whole.Spots[sw]
	p.moveTo(sw, topoPoint{p.pos[sw].X + 40, p.pos[sw].Y})
	s.frame()
	if whole.Spots[sw] != at {
		t.Errorf("moved here, the switch moved on the whole")
	}

	// It asks those that are on it.
	before := len(s.app.netCalls())
	s.push(&p.refresh)
	s.settle("the round", func() bool { return p.reading == nil && !p.stale })
	calls := s.app.netCalls()[before:]
	if len(calls) != 1 || strings.Count(calls[0], ",") != 9 || !strings.Contains(calls[0], sw[2:]) || strings.Contains(calls[0], "10.1.1.1") {
		t.Errorf("asked %q", calls)
	}
	if len(whole.Followed) == 0 || len(m.Followed) != 0 {
		t.Errorf("%d devices followed from the whole, %d from the part", len(whole.Followed), len(m.Followed))
	}

	// The way back, and there again.
	s.press(key.NameLeftArrow, key.ModAlt)
	s.frame()
	if p.shown() != whole || len(p.graph.Nodes) != all || whole.Spots[sw] != at {
		t.Fatalf("back on %+v with %d devices", p.shown().Name, len(p.graph.Nodes))
	}
	s.u.openMapMenu(chosen{node: sw})
	if got := menuLabels(&p.menu); !slices.Contains(got, "Open its map") || slices.Contains(got, "Make a map of it") {
		t.Errorf("the menu of the switch: %q", got)
	}
	s.chooseEntry("Open its map")
	s.frame()
	if p.shown() != m || len(p.doc.Maps) != 2 {
		t.Fatalf("%d maps, %q shown", len(p.doc.Maps), s.u.mapName(p.shown()))
	}
	s.push(&p.back)
	s.frame()

	// A device is plugged in behind the switch: the whole is read, and it is there.
	seen := slices.Clone(s.app.seen)
	i := slices.IndexFunc(seen, func(g topology.Sighting) bool { return g.Address == sw[2:] })
	last := slices.IndexFunc(seen, func(g topology.Sighting) bool { return g.Address == "10.2.20.20" })
	fresh := seen[last]
	fresh.Address, fresh.Name, fresh.Chassis, fresh.Networks = "10.2.20.99", "phone-new", "c-new", []string{"10.2.20.99/24"}
	heard := seen[i].Neighbours[1]
	heard.On, heard.Index, heard.Name, heard.Chassis, heard.Address = "Fa0/48", 48, fresh.Name, fresh.Chassis, fresh.Address
	seen[i].Neighbours = append(slices.Clone(seen[i].Neighbours), heard)
	s.app.netMu.Lock()
	s.app.seen = append(seen, fresh)
	s.app.netMu.Unlock()
	s.push(&p.refresh)
	s.settle("the new one", func() bool { return p.reading == nil && !p.stale && p.byID["d:10.2.20.99"] != nil })
	p.showMap(m)
	s.frame()
	if got := p.drawnIDs(); len(got) != 11 || !slices.Contains(got, "d:10.2.20.99") {
		t.Errorf("the part has %v", got)
	}

	// It is kept, and read again.
	kept := s.kept()
	if len(kept.Maps) != 2 || kept.Shown != m.ID || kept.Maps[1].Part == nil || *kept.Maps[1].Part != *m.Part {
		t.Errorf("kept %+v", kept.Maps)
	}

	// A part of the part, and all of them gone with the whole.
	s.fromPanel(p, panelMore, &p.setup)
	s.push(&p.add)
	other := p.shown()
	p.showMap(m)
	s.frame()
	s.u.openPart(p.partFor(partLinks, "d:10.2.20.20"))
	s.frame()
	if got := p.drawnIDs(); !slices.Equal(got, []string{sw, "d:10.2.20.20"}) || len(p.lineage(p.shown())) != 3 {
		t.Errorf("the links of a telephone: %v", got)
	}
	s.wants("Links of phone-2-0-0", "Back to Behind sw-2-0")
	p.showMap(whole)
	s.frame()
	s.push(&p.remove)
	s.frame()
	s.wants("Delete “Network”, and the 2 maps made from it, with the places of their devices?")
	s.push(&p.yes)
	s.frame()
	if len(p.doc.Maps) != 1 || p.shown() != other {
		t.Errorf("%d maps left", len(p.doc.Maps))
	}
}

// A site is made a map of its own, gathered by its networks: who is in it is what
// is said of the site, whatever the map it comes from is gathered by meanwhile.
func TestASiteIsAMap(t *testing.T) {
	s, p := openSites(t)
	s.gather(p, bySite)
	key := mapKey(bySite, topology.SiteKey("Lyon"))
	if p.groupAt[key] == nil {
		t.Fatalf("the sites are %s", s.outlines(p))
	}
	of := p.shown()
	in := p.within(&isolation{kind: aloneNet, id: key, of: p.groupOf})
	p.choose(chosen{net: key})
	s.frame()
	s.push(&p.toOwn)
	s.frame()
	m := p.shown()
	if m.Part == nil || m.Part.Kind != partGroup || m.Group != byNetwork || s.u.mapName(m) != "Lyon" {
		t.Fatalf("the map is %+v", m)
	}
	want := func(when string, in map[string]bool) {
		t.Helper()
		got := p.drawnIDs()
		if len(got) != len(in) || slices.ContainsFunc(got, func(id string) bool { return !in[id] }) {
			t.Errorf("%s: %v, want %v", when, got, in)
		}
	}
	want("made", in)
	p.showMap(of)
	s.gather(p, byRole)
	p.showMap(m)
	s.frame()
	want("with the whole gathered by role", in)

	// Every device leaves for Paris.
	s.app.netMu.Lock()
	for i := range s.app.seen {
		s.app.seen[i].Location = "Paris"
	}
	s.app.netMu.Unlock()
	s.push(&p.refresh)
	s.settle("nobody there", func() bool { return p.reading == nil && !p.stale && len(p.all.Nodes) == 0 })
	s.frame()
	s.wants("What this map shows is no longer on “Network”.", "Back to Network")
	s.push(&p.back)
	s.frame()
	if p.shown() != of {
		t.Errorf("no way back")
	}
}

// What a device of a part cuts off is counted on all the network: the core of one
// network has the others hang from it, and none of them is on its map.
func TestAPartKnowsWhatTheWholeDependsOn(t *testing.T) {
	s, p := openLarge(t)
	const top = "d:10.1.1.1"
	of := p.shown()
	s.u.openPart(p.partFor(partGroup, p.groupOf[top]))
	s.frame()
	if p.shown() == of || p.byID[top] == nil || p.byID["d:10.2.1.10"] != nil {
		t.Fatalf("the part has %v", p.drawnIDs())
	}
	s.fromPanel(p, panelStudy, &p.weakest)
	s.frame()
	if len(p.weak) == 0 || p.weak[0].ID != top {
		t.Fatalf("weak points: %+v", p.weak)
	}
	for _, w := range p.weak {
		if p.byID[w.ID] == nil {
			t.Errorf("%s is listed, and is not on the map", w.ID)
		}
	}
	s.wants("cuts off 92 devices", "11 of them switches or routers")
	s.push(p.weakRows[top])
	s.frame()
	here := 0
	for id := range p.cut {
		if p.byID[id] != nil {
			here++
		}
	}
	said := s.u.tr.T("native.map.cutHere", "count", here)
	s.wants("92 devices are cut off · 11 of them switches or routers · " + said)
	if _, about := s.u.exportTitle(); !strings.Contains(about, said) {
		t.Errorf("the export says %q", about)
	}
	if got := strings.Join(s.u.deviceAsked(top), "\n"); !strings.Contains(got, "when it stops, 92 others are cut off") || strings.Contains(got, "d:10.") {
		t.Errorf("the assistant is told %q", got)
	}
	if got := strings.Join(s.u.wholeAsked(), "\n"); !strings.Contains(got, ": 92") {
		t.Errorf("of the map, %q", got)
	}

	// On the whole map, nothing is said of a map.
	p.showMap(of)
	s.frame()
	p.fell(top)
	s.frame()
	if text, any := s.u.fallWords(); !any || strings.Contains(text, "on this map") {
		t.Errorf("on the whole, %q", text)
	}
}

// Every kind of group makes a map, of the very devices it has with those they are
// linked to.
func TestEveryGroupMakesAMap(t *testing.T) {
	s, p := openSites(t)
	of := p.shown()
	made := 0
	for _, by := range mapGatherings {
		if by == byNothing || by == byTargets {
			continue
		}
		p.showMap(of)
		s.gather(p, by)
		for _, o := range slices.Clone(p.groups) {
			in := p.within(&isolation{kind: aloneNet, id: o.key, of: p.groupOf})
			title := s.u.groupTitle(o.key)
			s.u.openPart(p.partFor(partGroup, o.key))
			s.frame()
			if got := p.drawnIDs(); len(got) != len(in) || slices.ContainsFunc(got, func(id string) bool { return !in[id] }) {
				t.Errorf("%s %q: %v, want %v", by, title, got, in)
			}
			if name := s.u.mapName(p.shown()); name != title {
				t.Errorf("the map of %q is called %q", title, name)
			}
			made++
			p.showMap(of)
			s.frame()
		}
	}
	if made < 8 {
		t.Errorf("%d maps made", made)
	}
}

// What the layers add to a part is what is said to it: a tunnel of its router with
// the router of another site, and no tunnel between two others.
func TestAPartHasItsLayers(t *testing.T) {
	s, p := openTunnels(t)
	s.u.openPart(p.partFor(partBehind, "d:10.1.0.1"))
	s.frame()
	if got := p.drawnIDs(); !slices.Contains(got, "d:10.1.0.2") || len(got) > 2 {
		t.Fatalf("the part has %v", got)
	}
	p.setLayer(layers.VPN, true)
	s.settle("the tunnels", func() bool { return p.layers.stop == nil && !p.stale && len(p.tunnels()) > 0 })
	for ends := range p.tunnels() {
		if !strings.Contains(ends, "d:10.1.0.1") {
			t.Errorf("a tunnel of others: %s", ends)
		}
	}
	for _, n := range p.graph.Nodes {
		if d := n.ID; !p.part[d] && !slices.ContainsFunc(p.graph.Links, func(l topology.Link) bool { return l.Tunnel != nil && (l.A == d || l.B == d) }) {
			t.Errorf("%s is no end of a tunnel", d)
		}
	}
}

// A map that comes to be read from the other end still has the same devices behind
// a switch.
func TestWhatIsBehindStays(t *testing.T) {
	chain := func(names ...string) (g topology.Graph) {
		for i, n := range names {
			g.Nodes = append(g.Nodes, topology.Node{ID: n, Kind: "switch", Managed: true})
			if i > 0 {
				g.Links = append(g.Links, topology.Link{A: names[i-1], B: n, APort: "1", BPort: "2"})
			}
		}
		return g
	}
	p := &topoPage{}
	p.doc.Maps = []*netMap{{ID: "1"}, {ID: "2", Part: &childPart{Of: "1", Kind: partBehind, ID: "d", Up: "c"}}}
	for _, names := range [][]string{{"a", "b", "c", "d", "e"}, {"c", "d", "e", "f", "g", "h", "i"}} {
		g := chain(names...)
		in := p.partOf(p.doc.Maps[1], g, nil, nil)
		var want []string
		for _, n := range names {
			if n >= "d" {
				want = append(want, n)
			}
		}
		got := []string{}
		for id := range in {
			got = append(got, id)
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("behind d of %v: %v", names, got)
		}
		if len(g.Links) != len(names)-1 {
			t.Errorf("the map it comes from was changed")
		}
	}
}

// What a document says that no map can be is left out: a part of a map that is not
// there, of itself, or of a kind there is not.
func TestPartsOfNothingAreLeftOut(t *testing.T) {
	doc := netMaps{Maps: []*netMap{{ID: "1"}, {ID: "2", Part: &childPart{Of: "1", Kind: partBehind, ID: "x"}},
		{ID: "3", Part: &childPart{Of: "2", Kind: partGroup, ID: "y", Called: strings.Repeat("é", 200)}},
		{ID: "4", Part: &childPart{Of: "9", Kind: partBehind, ID: "x"}}, {ID: "5", Part: &childPart{Of: "4", Kind: partBehind, ID: "x"}},
		{ID: "6", Part: &childPart{Of: "7", Kind: partBehind, ID: "x"}}, {ID: "7", Part: &childPart{Of: "6", Kind: partBehind, ID: "x"}},
		{ID: "8", Part: &childPart{Of: "1", Kind: "other", ID: "x"}}, {ID: "10", Part: &childPart{Of: "1", Kind: partLinks}}}}
	for i := range maxParts + 3 {
		of := "1"
		if i > 0 {
			of = fmt.Sprint(99 + i)
		}
		doc.Maps = append(doc.Maps, &netMap{ID: fmt.Sprint(100 + i), Part: &childPart{Of: of, Kind: partBehind, ID: "x"}})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range readNetMaps(string(raw)).Maps {
		got = append(got, m.ID)
		if m.Part != nil && len([]rune(m.Part.Called)) > maxMapName {
			t.Errorf("called %d letters", len([]rune(m.Part.Called)))
		}
	}
	if want := []string{"1", "2", "3", "100", "101", "102", "103", "104", "105", "106", "107"}; !slices.Equal(got, want) {
		t.Errorf("the maps are %v, want %v", got, want)
	}
	if d := readNetMaps(`{"maps":[{"id":"1","part":{"of":"1","kind":"behind","id":"x"}}]}`); len(d.Maps) != 1 || d.Maps[0].Part != nil {
		t.Errorf("no map is left: %+v", d.Maps[0])
	}
}

// A part laid out as it was seen has its places inside a drawing no smaller than
// what shows it.
func TestAPartHasRoom(t *testing.T) {
	_, p := openLarge(t)
	w, h, spots := p.spotsOf(p.within(&isolation{kind: aloneLinks, id: "d:10.2.1.10"}))
	if w < 600 || h < 400 || len(spots) != 11 {
		t.Fatalf("%d places in %.0f by %.0f", len(spots), w, h)
	}
	for id, s := range spots {
		if s.X < 0 || s.X > w || s.Y < 0 || s.Y > h || s.Hand || math.IsNaN(s.X) {
			t.Errorf("%s at %+v", id, s)
		}
	}
	if w, _, spots := p.spotsOf(map[string]bool{"d:nobody": true}); w != 0 || spots != nil {
		t.Errorf("places for nobody")
	}
}
