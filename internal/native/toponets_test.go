package native

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

const (
	backbone = "10.0.0.0/24"
	floor    = "10.0.7.0/24"
)

// aRoutedNetwork is aNetwork with its masks, the phone at an address of its
// own network, and an access point that does not answer.
func aRoutedNetwork() []topology.Sighting {
	seen := aNetwork()
	seen[0].Networks, seen[0].Routes = []string{"10.0.0.1/24", "10.0.7.1/24"}, true
	seen[1].Networks = []string{"10.0.0.5/24"}
	seen[1].Neighbours[1].Address = "10.0.7.20"
	seen[1].Neighbours = append(seen[1].Neighbours,
		topology.Heard{On: "Gi0/3", Neighbour: portmap.Neighbour{Name: "ap-07", Address: "10.0.7.30", Port: "eth0", Protocol: "lldp", Kind: "ap"}})
	return append(seen,
		topology.Sighting{Address: "10.0.7.20", Name: "phone & co", Kind: "phone", Networks: []string{"10.0.7.20/24"}},
		topology.Sighting{Address: "10.0.7.30", Name: "ap-07", Kind: "ap"})
}

func openNetworks(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	s.app.seen = aRoutedNetwork()
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) == 3 && !p.stale })
	s.frame()
	return s, p
}

// Each device is in the network its address says, circled and named by its
// prefix until somebody gives it a name, which every map then shows and which
// finds its devices.
func TestTheNetworksOfAMapAreNamed(t *testing.T) {
	s, p := openNetworks(t)
	if len(p.groups) != 2 || p.groupOf[coreNode] != backbone || p.groupOf[accessNode] != backbone || p.groupOf[phoneNode] != floor {
		t.Fatalf("networks %+v", p.groupOf)
	}
	s.wants(backbone, floor)

	// A click on its name describes it.
	corner, probe := s.canvas()
	tag := func(prefix string) f32.Point {
		for _, tag := range p.tags {
			if tag.key == prefix {
				return corner.Add(f32.Pt(float32(tag.box.Min.X+tag.box.Max.X)/2, float32(tag.box.Min.Y+tag.box.Max.Y)/2))
			}
		}
		t.Fatalf("no name drawn for %s", prefix)
		return f32.Point{}
	}
	at := tag(floor)
	s.click(int(at.X), int(at.Y))
	s.frame()
	if p.net != floor {
		t.Fatalf("a click on the name chose %q", p.net)
	}
	s.wants("2 devices", "Routed by", "core", "10.0.7.20")
	p.netName.SetText("  Floor 7 ")
	s.frame()
	s.frame()
	s.wants("Floor 7")
	if got := s.kept().Names; len(got) != 1 || got[floor] != "Floor 7" {
		t.Errorf("names kept: %v", got)
	}

	// Dragged by its name, its devices go with it, and what is linked to it a
	// part of the way.
	from, was, core := tag(floor), *p.pos[phoneNode], *p.pos[coreNode]
	step := float32(30)
	if was.X > p.w/2 {
		step = -step
	}
	for i, kind := range []pointer.Kind{pointer.Press, pointer.Move, pointer.Release} {
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(f32.Pt(step*float32(min(i, 1)), 0))})
	}
	s.frame()
	s.frame()
	if math.Abs(p.pos[phoneNode].X-was.X-float64(step/p.fit)) > 0.01 || math.Hypot(p.pos[coreNode].X-core.X, p.pos[coreNode].Y-core.Y) > math.Abs(float64(step/p.fit)) ||
		!p.shown().Spots[phoneNode].Hand || p.shown().Spots[coreNode].Hand {
		t.Errorf("dragged by its name: %+v from %+v, the core at %+v", p.pos[phoneNode], was, p.pos[coreNode])
	}

	// A press between its devices chooses it too, one beside lets go.
	s.click(int(probe.X), int(probe.Y))
	if p.net != "" {
		t.Errorf("a press beside kept %q", p.net)
	}
	q := p.pos[phoneNode]
	inside := corner.Add(f32.Pt(p.origin.X+p.fit*float32(q.X), p.origin.Y+p.fit*float32(q.Y-30)))
	s.click(int(inside.X), int(inside.Y))
	if p.net != floor {
		t.Errorf("a press inside chose %q", p.net)
	}

	// What finds more of it.
	s.frame()
	s.push(&p.search)
	if s.u.network.view != netDiscovery || s.u.network.cidr.Text() != floor {
		t.Errorf("discovery opened at %q", s.u.network.cidr.Text())
	}
	s.u.network.view = netTopology
	s.frame()
	s.push(&p.scan)
	if s.u.network.view != netIPScan || s.u.network.ips.addresses.Text() != floor {
		t.Errorf("the IP scanner opened at %q", s.u.network.ips.addresses.Text())
	}
	s.u.network.view = netTopology

	svg := s.u.svgOf(s.u.th.C, "")
	if strings.Count(svg, "<polygon") != 2 || !strings.Contains(svg, "Floor 7</tspan> "+floor) {
		t.Errorf("exported:\n%s", svg)
	}

	// Anonymous, neither its name nor its addresses.
	s.u.anon.on = true
	s.frame()
	for _, said := range []string{"Floor 7", floor, "10.0.7"} {
		if strings.Contains(s.drawn(), said) || strings.Contains(s.u.svgOf(s.u.th.C, ""), said) {
			t.Errorf("Anonymous Mode says %q", said)
		}
	}
	s.u.anon.on = false

	// Not wanted: the devices alone, where they are.
	p.net = ""
	put := *p.pos[phoneNode]
	p.showView(false, byNothing)
	s.frame()
	if strings.Contains(s.drawn(), "Floor 7") || len(p.areas(time.Now())) > 0 || *p.pos[phoneNode] != put {
		t.Errorf("the networks hidden: the phone at %+v, was at %+v", *p.pos[phoneNode], put)
	}
}

// What is typed finds the devices by name, address or network; Return goes
// from one to the next and Escape lets go.
// The names of many networks in a small room do not cover each other, and the one
// chosen is always there.
func TestTheNamesOfNetworksDoNotMeet(t *testing.T) {
	s, p := openNetworks(t)
	var seen []topology.Sighting
	for n := range 30 {
		for i := range 3 {
			at := fmt.Sprintf("10.9.%d.%d", n, i+1)
			seen = append(seen, topology.Sighting{Address: at, Name: fmt.Sprintf("d-%d-%d", n, i), Networks: []string{at + "/24"}})
			s.app.book.List = append(s.app.book.List, app.Target{Address: at, Enabled: true})
		}
	}
	s.app.seen = append(s.app.seen, seen...)
	s.u.network.bookAt = time.Time{}
	s.frame()
	s.push(&p.refresh)
	s.settle("the networks", func() bool { return p.reading == nil && len(p.groups) >= 30 && !p.stale })
	p.net = "10.9.17.0/24"
	s.frame()
	s.frame()
	if len(p.tags) == 0 || !slices.ContainsFunc(p.tags, func(x netTag) bool { return x.key == p.net }) {
		t.Fatalf("%d names, that of the network chosen missing", len(p.tags))
	}
	for i, a := range p.tags {
		for _, b := range p.tags[i+1:] {
			if a.box.Overlaps(b.box) {
				t.Errorf("%s and %s meet: %v, %v", a.key, b.key, a.box, b.box)
			}
		}
	}
}

func TestADeviceIsFoundOnTheMap(t *testing.T) {
	s, p := openNetworks(t)
	p.doc.Names = map[string]string{floor: "Seventh floor"}
	for text, want := range map[string][]string{
		"PHONE": {phoneNode}, "10.0.0.5": {accessNode}, "seventh": {phoneNode, "n:ap-07"}, "192.168.9": {coreNode}, "nothing": {},
	} {
		p.find.SetText(text)
		_, got := s.u.lookedFor()
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%q finds %q, want %q", text, got, want)
		}
	}
	p.find.SetText("seventh")
	s.frame()
	if _, found := s.u.lookedFor(); len(found) != 2 {
		t.Errorf("found %v", found)
	}
	s.gtx.Execute(key.FocusCmd{Tag: &p.find})
	s.frame()
	s.press(key.NameReturn, 0)
	first := p.selected
	s.press(key.NameReturn, 0)
	if first == "" || p.selected == first || p.groupOf[p.selected] != floor {
		t.Errorf("Return went to %q, then to %q", first, p.selected)
	}
	s.press(key.NameEscape, 0)
	if p.find.Text() != "" {
		t.Errorf("after Escape: %q", p.find.Text())
	}
}

// From the map itself the neighbours are followed one hop further; one that
// does not answer is not asked again until the person asks.
func TestNeighboursAreFollowedFromTheMap(t *testing.T) {
	s, p := openNetworks(t)
	s.wants("Follow 2 neighbours")
	s.app.answersAs(map[string]string{"10.0.7.30": "request timeout"}, nil)
	last := func(n int) string {
		t.Helper()
		s.settle(fmt.Sprintf("round %d of %q", n, s.app.netCalls()), func() bool { return len(s.app.netCalls()) == n && p.reading == nil && !p.stale })
		return s.app.netCalls()[n-1]
	}
	s.push(&p.follow)
	if got := last(2); got != "map 10.0.0.1,10.0.0.5 h links" || p.shown().Depth != 1 {
		t.Errorf("followed: %q, %d hops", got, p.shown().Depth)
	}
	s.frame()
	p.selected = "n:ap-07"
	s.frame()
	s.wants("1 followed without an answer", "Asked, and did not answer: request timeout")
	if strings.Contains(s.drawn(), "Follow ") {
		t.Error("nobody is left to follow, and the map offers to")
	}
	if p.states()["d:10.0.7.20"] != mapAnswers {
		t.Errorf("the phone followed: %v", p.states())
	}
	p.every.Choose(1)
	p.walked["1"], p.ended["1"] = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	s.frame()
	if got := last(3); !strings.HasSuffix(got, " h links but 10.0.7.30") {
		t.Errorf("by itself: %q", got)
	}
	p.every.Choose(0)
	s.frame()
	s.fromPanel(p, panelMore, &p.setup)
	p.depth.Choose(everyHop)
	s.frame()
	s.wants("As far as they go", "At most 500 devices.")
	s.push(&p.refresh)
	if got := last(4); !strings.HasSuffix(got, " all links") {
		t.Errorf("asked by the person: %q", got)
	}
}

// What changes is seen changing, for less than two seconds, and nothing is
// drawn again after that.
func TestAMapMoves(t *testing.T) {
	s, p := openMap(t)
	p.doc.Still = false
	s.frame()
	was := *p.pos[coreNode]
	s.app.seen = aRoutedNetwork()
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) == 3 && !p.stale && len(p.motion.born) > 0 })
	m := &p.motion
	if at := m.at(coreNode, m.began); math.Hypot(at.X-was.X, at.Y-was.Y) > p.w || at == *p.pos[coreNode] {
		t.Errorf("the core leaves from %+v, was at %+v, goes to %+v", at, was, *p.pos[coreNode])
	}
	if m.at(coreNode, m.began.Add(mapMoves)) != *p.pos[coreNode] {
		t.Error("it does not get there")
	}
	born := m.born[phoneNode]
	if m.there(phoneNode, born) != 0 || m.there(phoneNode, born.Add(mapAppears)) != 1 || m.there(coreNode, born) != 1 {
		t.Errorf("the phone appears from %v to %v", m.there(phoneNode, born), m.there(phoneNode, born.Add(mapAppears)))
	}
	if _, ok := m.pulses[coreNode]; !ok {
		t.Error("the core was read, and is not marked")
	}
	if left := time.Until(m.until); left > 2*time.Second {
		t.Errorf("moving for %v", left)
	}
	s.frame()
	if _, again := s.r.WakeupTime(); !again {
		t.Error("nothing asks for the next frame")
	}
	time.Sleep(time.Until(m.until))
	s.frame()
	s.r.WakeupTime() // what is under the devices is painted at the next one
	s.frame()
	if at, again := s.r.WakeupTime(); again && time.Until(at) < 50*time.Millisecond {
		t.Errorf("drawn again in %v, though nothing moves", time.Until(at))
	}

	// One is gone: it fades where it was.
	place := *p.pos[phoneNode]
	s.app.seen = aNetwork()[:1]
	s.app.answersAs(map[string]string{"10.0.0.5": "x"}, nil)
	alone := *p.seen["10.0.0.5"]
	alone.Neighbours = nil
	p.seen["10.0.0.5"] = &alone
	p.stale = true
	s.frame()
	if len(m.gone) != 2 || !slices.ContainsFunc(m.gone, func(g goneDevice) bool { return math.Hypot(g.at.X-place.X, g.at.Y-place.Y) < 10 }) ||
		m.fading(m.left) != 1 || m.fading(m.left.Add(mapFades)) != 0 {
		t.Errorf("gone from %+v: %+v", place, m.gone)
	}

	// Without animation, at once.
	p.doc.Still = true
	s.fromPanel(p, panelLook, &p.relayout)
	if len(m.from)+len(m.born)+len(m.gone) != 0 {
		t.Errorf("still, and moving: %+v", m)
	}
}

// A device nobody names is linked to the port its switch has learnt it on,
// said to be supposed, and the tables are read no more often than they need.
func TestALinkIsSupposedFromTheSwitchesTables(t *testing.T) {
	s, p := openMap(t)
	alone := aRoutedNetwork()
	for i := range alone {
		alone[i].Neighbours = nil
		if alone[i].Address == "10.0.0.5" {
			alone[i].Behind = &topology.Behind{Switch: "10.0.0.1", Port: "Gi1/0/7", On: "eth0"}
		} else {
			alone[i].Stations = 12
		}
	}
	s.app.seen = alone
	read := func(what string, asked bool) {
		t.Helper()
		before := p.round
		if asked {
			s.push(&p.refresh)
		}
		s.settle(what, func() bool { return p.round > before && p.reading == nil && !p.stale })
		s.frame()
	}
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) == 1 && !p.stale })
	s.frame()
	if l := p.graph.Links[0]; !l.Supposed || l.A != coreNode || l.B != accessNode || s.app.tables != 1 {
		t.Fatalf("%+v, the tables asked for %d times", l, s.app.tables)
	}
	p.openPanel(panelLayers)
	s.frame()
	s.wants("supposed from the MAC tables")
	if strings.Contains(s.drawn(), "reported by one end only") {
		t.Error("a supposed link is said to be reported")
	}
	p.selected = accessNode
	s.frame()
	s.wants("Gi1/0/7", "Supposed: its MAC address is the only one the switch has learnt on this port.")
	if svg := s.u.svgOf(s.u.th.C, ""); !strings.Contains(svg, `stroke-dasharray="1.5 5"`) || !strings.Contains(svg, "(MAC)") {
		t.Errorf("exported:\n%s", svg)
	}

	// The neighbours read again, and not the tables: the device stays there.
	p.every.Selected = 1
	p.walked["1"], p.ended["1"] = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	read("the neighbours alone", false)
	if s.app.tables != 1 || len(p.graph.Links) != 1 {
		t.Errorf("the tables asked for %d times, %d links", s.app.tables, len(p.graph.Links))
	}
	p.tabled["1"], p.walked["1"], p.ended["1"] = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	read("the tables, an hour later", false)
	if s.app.tables != 2 {
		t.Errorf("the tables asked for %d times, an hour later", s.app.tables)
	}

	// Its switch does not say any more, then says it has not learnt it.
	forget := func(stations int) {
		s.app.netMu.Lock()
		defer s.app.netMu.Unlock()
		for i := range s.app.seen {
			s.app.seen[i].Behind, s.app.seen[i].Stations = nil, stations
		}
	}
	p.every.Selected = 0
	forget(0)
	read("a switch whose table was not read", true)
	if len(p.graph.Links) != 1 {
		t.Error("the place is lost because the switch's table was not read")
	}
	forget(12)
	read("a switch that has not learnt it", true)
	if len(p.graph.Links) != 0 {
		t.Errorf("still there: %+v", p.graph.Links)
	}

	// Not wanted: neither read nor drawn.
	s.app.netMu.Lock()
	s.app.seen = alone
	s.app.netMu.Unlock()
	again := *p.seen["10.0.0.5"] // another in its place, as the page does: they may be being written
	again.Behind = &topology.Behind{Switch: "10.0.0.1", Port: "Gi1/0/7"}
	p.seen["10.0.0.5"] = &again
	s.fromPanel(p, panelMore, &p.setup)
	s.tick(&p.tables)
	s.frame()
	asked := s.app.tables
	read("without the tables", true)
	if !s.kept().Maps[0].Told || s.app.tables != asked || len(p.graph.Links) != 0 {
		t.Errorf("kept %v, asked %d times more, %+v", s.kept().Maps[0].Told, s.app.tables-asked, p.graph.Links)
	}
}
