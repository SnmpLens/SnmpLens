package native

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/storage"
)

// folded says which groups of the map are drawn as one, by their keys.
func (p *topoPage) folded() (out []string) {
	for _, f := range p.folds {
		out = append(out, f.key)
	}
	slices.Sort(out)
	return out
}

// fromEachOther are the places of some devices, from that of the first.
func (p *topoPage) fromEachOther(ids []string) (out []topoPoint) {
	m := p.shown()
	for _, id := range ids {
		out = append(out, topoPoint{m.Spots[id].X - m.Spots[ids[0]].X, m.Spots[id].Y - m.Spots[ids[0]].Y})
	}
	return out
}

func samePlaces(a, b []topoPoint) bool {
	return slices.EqualFunc(a, b, func(a, b topoPoint) bool { return math.Hypot(a.X-b.X, a.Y-b.Y) < 0.5 })
}

// A group folded is one bubble that stands for all its devices: the links that
// leave them leave it, joined, and what the map knows of them does not change.
// Opened, it is as it was.
func TestAGroupIsFolded(t *testing.T) {
	s, p := openLarge(t)
	const net = "10.2.1.0/24"
	devices, all := len(p.graph.Nodes), len(p.all.Nodes)
	in := slices.Clone(p.groupAt[net].nodes)
	was, laid := p.fromEachOther(in), len(p.shown().Spots)
	leaving := 0
	for _, l := range p.graph.Links {
		if (p.groupOf[l.A] == net) != (p.groupOf[l.B] == net) {
			leaving++
		}
	}
	s.u.openMapMenu(chosen{net: net})
	s.frame()
	s.chooseEntry("Fold this group")
	id := foldID(net)
	if got := p.folded(); len(got) != 1 || got[0] != net || p.pos[id] == nil || p.pos[in[0]] != nil {
		t.Fatalf("folded %v, at %v", got, p.pos[id])
	}
	if len(p.graph.Nodes) != devices-len(in)+1 || len(p.all.Nodes) != all || len(p.folds[id].ids) != len(in) {
		t.Fatalf("%d drawn of %d, %d in it", len(p.graph.Nodes), devices, len(p.folds[id].ids))
	}
	joined := 0
	for _, th := range p.threads {
		if th.a.net != net && th.b.net != net {
			t.Errorf("a thread of nothing folded: %+v", th)
		}
		joined += len(th.links)
	}
	if joined != leaving {
		t.Errorf("%d links leave the bubble, of %d", joined, leaving)
	}
	if p.drawnAs(in[0]) != id || p.nodeAt(*p.pos[id]) != "" || p.netUnder(*p.pos[id], time.Now()) != net {
		t.Errorf("a device of it is drawn as %q; under the pointer, %q and %q", p.drawnAs(in[0]), p.nodeAt(*p.pos[id]), p.netUnder(*p.pos[id], time.Now()))
	}
	if kept := s.kept(); !slices.Equal(kept.Maps[0].Folded, []string{net}) {
		t.Errorf("kept %v", kept.Maps[0].Folded)
	}
	svg := string(s.u.svgOf(s.u.th.C, ""))
	if !strings.Contains(svg, ">"+strconv.Itoa(len(in))+"</text>") || strings.Contains(svg, "NaN") {
		t.Errorf("the SVG does not have the bubble")
	}
	// A search still finds what is in it.
	p.flyToDevice(time.Now(), in[1])
	s.frame()

	// Moved, its devices go with it.
	head, _ := s.canvas()
	from := *p.pos[id]
	press := func(kind pointer.Kind, x, y float64) {
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p.onCanvas(head, x, y)})
		s.frame()
	}
	press(pointer.Press, from.X, from.Y)
	press(pointer.Move, from.X+40, from.Y+30)
	press(pointer.Move, from.X+90, from.Y+60)
	press(pointer.Release, from.X+90, from.Y+60)
	s.frame()
	to := *p.pos[id]
	if math.Hypot(to.X-from.X, to.Y-from.Y) < 60 || !p.shown().Spots[id].Hand {
		t.Fatalf("the bubble went from %v to %v", from, to)
	}
	mid, _ := middleOf(in, p.shown().Spots)
	if math.Hypot(mid.X-to.X, mid.Y-to.Y) > 1 || !samePlaces(was, p.fromEachOther(in)) {
		t.Errorf("its devices are around %v, and it is at %v", mid, to)
	}
	p.choose(chosen{net: net})
	s.press(key.NameF9, 0)
	s.frame()
	if len(p.folds) != 0 || p.pos[id] != nil || len(p.graph.Nodes) != devices || !samePlaces(was, p.fromEachOther(in)) {
		t.Errorf("open: %d drawn of %d, folds %v", len(p.graph.Nodes), devices, p.folded())
	}
	if len(p.shown().Spots) != laid {
		t.Errorf("%d places kept, %d before", len(p.shown().Spots), laid)
	}
	if over := apart(p); over > 1 {
		t.Errorf("open, it is over another by %.1f", over)
	}
}

// Every group is folded and opened at once, or those alone where nothing is
// wrong; laid out folded, each has places for its devices when it is opened.
func TestAllTheGroupsAreFolded(t *testing.T) {
	s, p := openLarge(t)
	const bad, unknown = "10.1.20.0/24", "10.3.1.0/24"
	devices := len(p.graph.Nodes)
	groups := 0
	for _, o := range p.groups {
		if len(o.nodes) >= foldLeast {
			groups++
		}
	}
	ill, never := p.groupAt[bad], p.groupAt[unknown]
	if ill == nil || never == nil {
		t.Fatalf("the networks are %v", s.outlines(p))
	}
	s.alerted(p, map[string]storage.SourceAlerts{ill.nodes[0]: {Total: 3}})
	delete(p.answers, strings.TrimPrefix(never.nodes[0], "d:"))
	p.menu.items, p.menu.acts = nil, nil
	s.u.foldEntries(&p.menu)
	if got := menuLabels(&p.menu); !slices.Equal(got, []string{"Fold all the groups", "Fold the groups where all is well", "Open all the groups"}) {
		t.Fatalf("the menu offers %v", got)
	}
	p.fold(true, p.foldWhich(true, true)...)
	s.frame()
	if got := p.folded(); len(got) == 0 || slices.Contains(got, bad) || slices.Contains(got, unknown) {
		t.Errorf("folded where all is well: %v", got)
	}
	s.press(key.NameF9, key.ModShift)
	s.frame()
	if len(p.folds) != groups {
		t.Fatalf("%d folded of %d", len(p.folds), groups)
	}
	if got := foldMarks(p.countOf(p.folds[foldID(bad)].ids)); len(got) != 1 || got[0].text != "1" || got[0].state != mapAlerted {
		t.Errorf("what is wrong in %s is said %+v", bad, got)
	}
	s.fromPanel(p, panelLook, &p.relayout)
	s.frame()
	s.press(key.NameF9, key.ModShift)
	s.frame()
	if len(p.folds) != 0 || len(p.graph.Nodes) != devices {
		t.Fatalf("open: %d drawn of %d", len(p.graph.Nodes), devices)
	}
	seen := map[topoPoint]string{}
	for id, q := range p.pos {
		if q.X < 0 || q.Y < 0 || q.X > p.w || q.Y > p.h {
			t.Errorf("%s is off the drawing, at %v", id, *q)
		}
		if other := seen[*q]; other != "" {
			t.Errorf("%s is on %s", id, other)
		}
		seen[*q] = id
	}
	if over := apart(p); over > 1 {
		t.Errorf("open, the groups are over each other by %.1f", over)
	}
}

// Clicked twice, a group is folded, then opened; clicked once, it is described.
func TestAGroupClickedTwiceIsFolded(t *testing.T) {
	s, p := openSites(t)
	s.gather(p, bySite)
	i := slices.IndexFunc(p.groups, func(o mapGroup) bool { return len(o.nodes) == 3 })
	paris := p.groups[i].key
	p.tap(paris, time.Second)
	s.frame()
	if p.net != paris || len(p.folds) != 0 {
		t.Fatalf("one click: %q, folded %v", p.net, p.folded())
	}
	p.tap(paris, time.Second+100*time.Millisecond)
	s.frame()
	if !slices.Equal(p.folded(), []string{paris}) {
		t.Fatalf("two clicks: folded %v", p.folded())
	}
	s.wants("Open this group")
	// Gathered by something else, it waits; seen from the sites, it is as it was.
	s.gather(p, byRole)
	if len(p.folds) != 0 {
		t.Errorf("by role, folded %v", p.folded())
	}
	s.gather(p, bySite)
	if !slices.Equal(p.folded(), []string{paris}) {
		t.Errorf("by site again, folded %v", p.folded())
	}
	// Alone, a group is seen open; a device in it says that it is folded.
	p.isolate(isolation{kind: aloneNet, id: paris})
	s.frame()
	if len(p.folds) != 0 || len(p.graph.Nodes) != 4 { // with what it is linked to
		t.Errorf("alone: %d drawn, folded %v", len(p.graph.Nodes), p.folded())
	}
	s.press(key.NameEscape, 0)
	p.choose(chosen{node: floorA})
	s.frame()
	s.wants("Its group is folded: Paris")
	s.push(&p.foldHere)
	s.frame()
	if len(p.folds) != 0 || p.selected != floorA {
		t.Errorf("opened from a device: %v, %q", p.folded(), p.selected)
	}
}

// What is read of the maps is bounded.
func TestFoldedGroupsAreReadBack(t *testing.T) {
	m := readNetMaps(`{"maps":[{"id":"a","name":"A","folded":["@site paris","","` + strings.Repeat("x", maxKey+1) + `"]}]}`)
	if got := m.Maps[0].Folded; !slices.Equal(got, []string{"@site paris"}) {
		t.Errorf("read %v", got)
	}
}
