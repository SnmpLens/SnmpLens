package native

import (
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/topology"
)

// aLargeNetwork is sites of a core, three switches and what is on them, each
// kind in a network of its own.
func aLargeNetwork(sites, each int) []topology.Sighting {
	var out []topology.Sighting
	add := func(name, kind, addr string) int {
		out = append(out, topology.Sighting{Address: addr, Name: name, Kind: kind, Chassis: "c-" + name, Networks: []string{addr + "/24"}})
		return len(out) - 1
	}
	link := func(a, b int, pa, pb string) {
		hear := func(a, b int, on, port string) {
			out[a].Neighbours = append(out[a].Neighbours, topology.Heard{On: on, Index: len(out[a].Neighbours) + 1, Neighbour: portmap.Neighbour{
				Name: out[b].Name, Chassis: out[b].Chassis, Address: out[b].Address, Port: port, Protocol: "lldp", Kind: out[b].Kind}})
		}
		hear(a, b, pa, pb)
		hear(b, a, pb, pa)
	}
	for site := 1; site <= sites; site++ {
		core := add(fmt.Sprintf("core-%d", site), "switch", fmt.Sprintf("10.%d.1.1", site))
		if site > 1 {
			link(0, core, fmt.Sprintf("Te1/%d", site), "Te1/1")
		}
		for k := range 3 {
			sw := add(fmt.Sprintf("sw-%d-%d", site, k), "switch", fmt.Sprintf("10.%d.1.%d", site, 10+k))
			link(core, sw, fmt.Sprintf("Gi1/%d", 10+k), "Gi0/1")
			for d := range each {
				kind := []string{"phone", "ap", "host"}[d%3]
				link(sw, add(fmt.Sprintf("%s-%d-%d-%d", kind, site, k, d), kind, fmt.Sprintf("10.%d.%d.%d", site, 10*(d%3+2), 20+20*k+d)), fmt.Sprintf("Fa0/%d", d+2), "eth0")
			}
		}
	}
	return out
}

func openLarge(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s, p := openMap(t)
	s.app.seen = aLargeNetwork(4, 9)
	p.shown().Depth = everyHop
	p.depth.Selected = everyHop
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.reading == nil && len(p.graph.Links) > 100 && !p.stale })
	s.frame()
	return s, p
}

// apart says how much the outlines of the networks are over each other.
func apart(p *topoPage) (worst float64) {
	p.grab("", p.groups[0].key, true)
	s := p.sway
	p.sway = nil
	s.close = map[[2]int]float64{}
	s.pairs(func(_, _ int, over, _, _ float64) { worst = max(worst, over) })
	return worst
}

// A network dragged takes the others along that are linked to it and has the
// rest make room; let go of, all of it settles, none over another, and stays
// where it is.
func TestANetworkIsDraggedAmongTheOthers(t *testing.T) {
	s, p := openLarge(t)
	const net, tied = "10.2.1.0/24", "10.2.20.0/24"
	if p.areas(time.Now()); p.groupAt[net] == nil || p.groupAt[tied] == nil {
		t.Fatalf("networks %+v", p.groupAt)
	}
	middle := func(prefix string) topoPoint {
		for _, a := range p.areas(time.Now()) {
			if a.group.key == prefix {
				return a.middle()
			}
		}
		t.Fatalf("no %s", prefix)
		return topoPoint{}
	}
	head, _ := s.canvas()
	on := func(q topoPoint) f32.Point {
		return head.Add(f32.Pt(p.origin.X+p.fit*float32(q.X), p.origin.Y+p.fit*float32(q.Y)))
	}
	// Taken between its devices, not by its name.
	was, tiedWas := middle(net), middle(tied)
	from := topoPoint{was.X + 40, was.Y + 40}
	if p.nodeAt(from) != "" || p.netUnder(from, time.Now()) != net {
		t.Fatalf("%+v is not in the network, beside its devices", from)
	}
	to := topoPoint{p.w - 200, p.h / 2} // away from what is linked to it
	if tiedWas.X > p.w/2 {
		to.X = 200
	}
	press := func(kind pointer.Kind, q topoPoint) {
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: on(q)})
		s.frame()
	}
	p.doc.Still = false
	press(pointer.Press, from)
	for i := 1; i <= 12; i++ {
		press(pointer.Move, topoPoint{from.X + (to.X-from.X)*float64(i)/12, from.Y + (to.Y-from.Y)*float64(i)/12})
		time.Sleep(10 * time.Millisecond)
	}
	if p.sway == nil || !p.sway.held {
		t.Fatal("nothing is held")
	}
	if _, again := s.r.WakeupTime(); !again {
		t.Error("nothing asks for the next frame")
	}
	press(pointer.Release, to)
	for end := time.Now().Add(30 * time.Second); p.sway != nil && time.Now().Before(end); {
		s.frame()
		time.Sleep(5 * time.Millisecond)
	}
	if p.sway != nil {
		t.Fatal("it never settles")
	}
	now, tiedNow := middle(net), middle(tied)
	if math.Hypot(now.X-was.X-(to.X-from.X), now.Y-was.Y-(to.Y-from.Y)) > 80 {
		t.Errorf("dragged from %+v to %+v, asked to go by %+v", was, now, topoPoint{to.X - from.X, to.Y - from.Y})
	}
	if math.Hypot(tiedNow.X-now.X, tiedNow.Y-now.Y) >= math.Hypot(tiedWas.X-now.X, tiedWas.Y-now.Y) {
		t.Errorf("what is linked to it has not followed: %+v, was %+v", tiedNow, tiedWas)
	}
	if over := apart(p); over > 12 {
		t.Errorf("networks are %.0f over each other", over)
	}
	kept := s.kept().Maps[0].Spots
	hands := 0
	for id, q := range p.pos {
		if k := kept[id]; math.Abs(k.X-q.X)+math.Abs(k.Y-q.Y) > 0.01 {
			t.Errorf("%s is at %+v, kept at %+v", id, *q, k)
		}
		if q.X < 0 || q.Y < 0 || q.X > p.w || q.Y > p.h {
			t.Errorf("%s is off the drawing: %+v", id, *q)
		}
		if kept[id].Hand {
			hands++
		}
	}
	if hands != len(p.groupAt[net].nodes) {
		t.Errorf("%d devices put by hand, the network has %d", hands, len(p.groupAt[net].nodes))
	}
}

// Without animation it is all done at once, and a device moves the others of
// its network alone.
func TestADeviceIsDraggedAmongItsNetwork(t *testing.T) {
	s, p := openLarge(t)
	id, other := "", ""
	for n, net := range p.groupOf {
		if net == "10.3.20.0/24" {
			if id == "" {
				id = n
			} else {
				other = n
			}
		}
	}
	far := map[string]topoPoint{}
	for n, q := range p.pos {
		if p.groupOf[n] != p.groupOf[id] {
			far[n] = *q
		}
	}
	p.grab(id, "", true)
	at := *p.pos[other]
	p.sway.move(at.X+1, at.Y)
	p.sway.held = false
	s.frame()
	if p.sway != nil {
		t.Fatal("still, and moving")
	}
	if q := *p.pos[id]; math.Hypot(q.X-at.X-1, q.Y-at.Y) > 1 {
		t.Errorf("put at %+v, it is at %+v", at, q)
	}
	if q := *p.pos[other]; math.Hypot(q.X-p.pos[id].X, q.Y-p.pos[id].Y) < 60 {
		t.Errorf("the one that was there made no room: %+v", q)
	}
	for n, was := range far {
		if q := *p.pos[n]; math.Hypot(q.X-was.X, q.Y-was.Y) > 40 {
			t.Errorf("%s of another network went from %+v to %+v", n, was, q)
		}
	}
}

// The other button moves the map even over a network, and keeps what is
// chosen.
func TestTheOtherButtonMovesTheMap(t *testing.T) {
	s, p := openLarge(t)
	p.chooseGroup("10.2.1.0/24")
	s.frame()
	head, _ := s.canvas()
	p.chooseGroup("10.2.1.0/24")
	s.frame()
	q := p.pos["d:10.3.1.1"]
	from := head.Add(f32.Pt(p.origin.X+p.fit*float32(q.X), p.origin.Y+p.fit*float32(q.Y)))
	was, place := p.view, *q
	for i, kind := range []pointer.Kind{pointer.Press, pointer.Move, pointer.Release} {
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: from.Add(f32.Pt(float32(30*min(i, 1)), 0))})
		s.frame()
	}
	if p.view.x <= was.x || *p.pos["d:10.3.1.1"] != place || p.net != "10.2.1.0/24" {
		t.Errorf("the view went from %+v to %+v, the device from %+v to %+v, %q chosen", was, p.view, place, *p.pos["d:10.3.1.1"], p.net)
	}
}

// A shape lays the map out, is kept with it, and is undone as laying out again
// is; one a document invents is none.
func TestAMapIsGivenAShape(t *testing.T) {
	s, p := openLarge(t)
	was := *p.pos[coreOf(1)]
	p.shape.Selected = 2
	s.fromPanel(p, panelLook, &p.relayout)
	s.frame()
	head, below := p.pos[coreOf(1)], p.pos[coreOf(3)]
	if p.shown().Shape != shapeTree || head.Y >= below.Y {
		t.Errorf("shape %q, the first core at %+v, another at %+v", p.shown().Shape, *head, *below)
	}
	if got := s.kept().Maps[0].Shape; got != shapeTree {
		t.Errorf("kept as %q", got)
	}
	s.fromPanel(p, panelLook, &p.undo)
	s.frame()
	if p.shown().Shape != shapeOrganic || p.shape.Selected != 0 || *p.pos[coreOf(1)] != was {
		t.Errorf("undone: %q, the core at %+v, was %+v", p.shown().Shape, *p.pos[coreOf(1)], was)
	}
	if d := readNetMaps(`{"maps":[{"id":"a","shape":"spiral"},{"id":"b","shape":"ring","joined":true}]}`); d.Maps[0].Shape != shapeOrganic || d.Maps[1].Shape != shapeRing || !d.Maps[1].Joined {
		t.Errorf("%+v %+v", d.Maps[0], d.Maps[1])
	}
}

func coreOf(site int) string { return fmt.Sprintf("d:10.%d.1.1", site) }

// The links between two networks are drawn as one when asked, with how many
// there are; it is clicked for what they are, and the file has it.
func TestLinksAreJoined(t *testing.T) {
	s, p := openLarge(t)
	if len(p.threads) != 0 {
		t.Fatal("joined before it is asked")
	}
	s.fromPanel(p, panelLook, &p.join)
	s.frame()
	if len(p.threads) != 3*4+3 || !s.kept().Maps[0].Joined {
		t.Fatalf("%d lines, kept %v", len(p.threads), s.kept().Maps[0].Joined)
	}
	inside := 0
	for i, l := range p.graph.Links {
		if p.threaded[i] == (p.groupOf[l.A] == p.groupOf[l.B]) {
			t.Errorf("%+v is in a line: %v", l, p.threaded[i])
		}
		if !p.threaded[i] {
			inside++
		}
	}
	if inside != 3*4 {
		t.Errorf("%d links within a network", inside)
	}
	head, _ := s.canvas()
	var hit threadHit
	for _, h := range p.hits {
		if strings.Contains(h.key, "10.2.1.0/24") && strings.Contains(h.key, "10.2.20.0/24") {
			hit = h
		}
	}
	if hit.box.Empty() {
		t.Fatal("its count is not drawn")
	}
	at := hit.box.Min.Add(hit.box.Max).Div(2).Add(head.Round())
	s.click(at.X, at.Y)
	s.frame()
	if p.threadNow() == nil || p.thread != hit.key {
		t.Fatalf("clicked at %v: %q", at, p.thread)
	}
	s.wants("9 links between", "10.2.1.0/24", "10.2.20.0/24", "sw-2-0", "phone-2-0-0", "Fa0/2")
	svg := s.u.svgOf(s.u.th.C, "")
	if strings.Count(svg, "<polyline") != len(p.threads) || strings.Count(svg, "</title></line>") != inside || !strings.Contains(svg, ">9</text>") {
		t.Errorf("exported with %d lines and %d links", strings.Count(svg, "<polyline"), strings.Count(svg, "</title></line>"))
	}
	s.u.anon.on = true
	s.frame()
	for _, said := range []string{"sw-2-0", "10.2.1"} {
		if strings.Contains(s.drawn(), said) || strings.Contains(s.u.svgOf(s.u.th.C, ""), said) {
			t.Errorf("Anonymous Mode says %q", said)
		}
	}
	s.u.anon.on = false
	s.click(int(head.X)+12, int(head.Y)+12)
	s.frame()
	if p.thread != "" || p.described() {
		t.Errorf("a press beside kept %q", p.thread)
	}
	// Nothing to join between networks that are not drawn.
	p.showView(false, byNothing)
	s.frame()
	if len(p.threads) != 0 {
		t.Error("joined without the networks")
	}
}

// Several links in one line say which are lost, and that some are is a warning.
func TestAJoinedLinkSaysWhatIsLost(t *testing.T) {
	of := map[string]string{"a": "A", "a2": "A", "b": "B", "b2": "B"}
	links := []topology.Link{{A: "a", B: "b", Both: true}, {A: "b2", B: "a2", Both: true, Lost: true}, {A: "a", B: "a2"}, {A: "c", B: "a"}, {A: "c", B: "d"}}
	got := threadsOf(links, of)
	if len(got) != 2 || len(got[0].links) != 2 || got[0].lost != 1 || got[0].style.Lost || len(got[1].links) != 1 {
		t.Fatalf("%+v", got)
	}
	s := newShell(t, 1200)
	c := s.u.th.C
	if col, dash, _ := threadStyle(&got[0], c); col != c.Warn || dash != 0 {
		t.Errorf("some of it lost: %v, dash %v", col, dash)
	}
	links[0].Lost = true
	all := threadsOf(links, of)
	if col, dash, _ := threadStyle(&all[0], c); col != c.Bad || dash == 0 {
		t.Errorf("all of it lost: %v, dash %v", col, dash)
	}
}

// A line goes round a network it is not of, and comes no nearer to the edge of
// the drawing than that.
func TestAJoinedLinkGoesRound(t *testing.T) {
	area := func(name string, x, y float64) mapArea {
		return mapArea{group: &mapGroup{key: name}, pad: 40, there: 1,
			corners: outline([]topoPoint{{x - 50, y - 50}, {x + 50, y - 50}, {x + 50, y + 50}, {x - 50, y + 50}})}
	}
	areas := map[string]mapArea{"A": area("A", 200, 400), "B": area("B", 800, 400)}
	link := &mapThread{a: threadEnd{net: "A"}, b: threadEnd{net: "B"}}
	a, b, size := topoPoint{200, 400}, topoPoint{800, 400}, topoPoint{1000, 800}
	if bend := bendOf(link, areas, a, b, size, 1); bend != 0 {
		t.Errorf("nothing in between, and it bends by %v", bend)
	}
	if line := threadLine(link, areas, a, b, 0); math.Abs(line[0].X-290) > 1 || math.Abs(line[1].X-710) > 1 {
		t.Errorf("not from edge to edge: %+v", line)
	}
	areas["C"] = area("C", 500, 400)
	for _, side := range []float64{1, -1} {
		bend := bendOf(link, areas, a, b, size, side)
		if bend*side <= 0 {
			t.Errorf("to the side of %v it bends by %v", side, bend)
		}
		for _, q := range threadLine(link, areas, a, b, bend) {
			if within(q, areas["C"].corners, areas["C"].pad) {
				t.Errorf("over what is in between at %+v", q)
			}
		}
	}
	// With no room on one side, it goes by the other.
	if up, down := bendOf(link, areas, a, b, topoPoint{1000, 500}, 1), bendOf(link, areas, a, b, topoPoint{1000, 500}, -1); up != down {
		t.Errorf("off the drawing: %v and %v", up, down)
	}
}

// What a device looks like is drawn once, however many there are, and what is
// not drawn any more is let go of.
func TestDevicesThatLookAlikeShareAPicture(t *testing.T) {
	s, p := openLarge(t)
	// Those of this frame: the ones before had the map appear, each a little less faint.
	kept := map[topoLook]*topoPicture{}
	for look, pic := range p.looks.of {
		if pic.used == p.looks.frame {
			kept[look] = pic
		}
	}
	if n := len(kept); n == 0 || n > 10 {
		t.Errorf("%d pictures for %d devices", n, len(p.graph.Nodes))
	}
	s.frame()
	for look, pic := range kept {
		if p.looks.of[look] != pic {
			t.Errorf("%+v was drawn again", look)
		}
	}
	c := s.u.th.C
	for i := range topoKept * 6 {
		p.looks.draw(s.gtx, f32.Pt(50, 50), shapeDisc, 8+float32(i)/20, 2, 0, 0, "phone", c.Good, c.Card, c.Text, 1)
	}
	p.looks.next()
	p.looks.next()
	if n := len(p.looks.of); n > topoKept {
		t.Errorf("%d pictures kept", n)
	}
}

// Lines are drawn together by their colour, and what is out of sight is not.
func TestLinesAreDrawnTogether(t *testing.T) {
	s := newShell(t, 1200)
	c := s.u.th.C
	lines := topoLines{seen: f32.Pt(800, 600)}
	lines.add(f32.Pt(10, 10), f32.Pt(700, 500), 2, c.Good, 0, 0)
	lines.add(f32.Pt(10, 500), f32.Pt(700, 10), 2, c.Good, 0, 0)
	lines.add(f32.Pt(10, 300), f32.Pt(700, 300), 2, c.Bad, 4, 4)
	lines.add(f32.Pt(-500, -10), f32.Pt(700, -20), 2, c.Warn, 0, 0)
	if len(lines.order) != 2 || len(lines.of[c.Warn]) != 0 {
		t.Errorf("colours %v", lines.order)
	}
	for _, col := range lines.order {
		for _, r := range lines.of[col] {
			size := image.Rectangle{Min: r.a.Round(), Max: r.b.Round()}.Canon().Size()
			if min(size.X, size.Y) > linePiece+1 {
				t.Errorf("a piece of %v", size)
			}
		}
	}
	if n := len(lines.of[c.Bad]); n < 80 || n > 90 {
		t.Errorf("%d dashes", n)
	}
}

// What somebody placed by hand stays there: it is what is dropped over it that is put
// beside, a device or a whole network, and what goes by moves it for that time alone.
func TestWhatIsPlacedByHandStays(t *testing.T) {
	s, p := openLarge(t)
	nodes := p.groups[0].nodes
	placed, dropped := nodes[0], nodes[1]
	at := topoPoint{p.pos[placed].X + 40, p.pos[placed].Y + 30}
	p.moveTo(placed, at)
	p.doc.Still = false
	s.frame()
	drop := func(id, net string, to topoPoint) {
		t.Helper()
		p.grab(id, net, true)
		p.sway.move(to.X, to.Y)
		s.settle("it is pushed by what is held over it", func() bool {
			q := *p.pos[placed]
			return math.Hypot(q.X-at.X, q.Y-at.Y) > 1
		})
		p.sway.held = false
		s.settle("all at rest", func() bool { return p.sway == nil })
		if q := *p.pos[placed]; math.Hypot(q.X-at.X, q.Y-at.Y) > 0.5 {
			t.Errorf("placed at %+v, it is at %+v", at, q)
		}
	}
	drop(dropped, "", topoPoint{at.X + 5, at.Y + 5})
	if q := *p.pos[dropped]; math.Hypot(q.X-at.X, q.Y-at.Y) < 60 {
		t.Errorf("dropped on it, the other is over it at %+v", q)
	}
	if !p.shown().Spots[placed].Hand || !p.shown().Spots[dropped].Hand {
		t.Error("neither is known to have been placed by hand")
	}
	other := p.groups[1]
	drop("", other.key, at)
	for _, id := range other.nodes {
		if q := *p.pos[id]; math.Hypot(q.X-at.X, q.Y-at.Y) < 40 {
			t.Errorf("%s of the network dropped there is over it", id)
		}
	}
}
