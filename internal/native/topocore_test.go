package native

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/widget"

	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/topology"
	"SnmpLens/pkg/traffic"
)

// onCanvas is where a place of the drawing is in the window.
func (p *topoPage) onCanvas(head f32.Point, x, y float64) f32.Point {
	return head.Add(f32.Pt(p.origin.X+p.fit*float32(p.view.x+x*p.view.scale), p.origin.Y+p.fit*float32(p.view.y+y*p.view.scale)))
}

func (s *shell) rightClick(at f32.Point) {
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		s.r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at})
		s.frame()
	}
}

// choose picks an entry of the map's menu by the keyboard.
func (s *shell) chooseEntry(label string) {
	s.t.Helper()
	m := &s.u.network.topo.menu
	for range m.items {
		s.press(key.NameDownArrow, 0)
		if i := m.Hot(); i >= 0 && strings.HasPrefix(m.items[i].Label, label) {
			s.press(key.NameReturn, 0)
			s.frame()
			s.frame()
			return
		}
	}
	s.t.Fatalf("no %q in the menu: %+v", label, m.items)
}

// A button that has the keyboard, of the page or of the bar above it, is not pressed by the
// Return that chooses in the menu.
func TestTheMenuOfTheMapHasItsKeysFirst(t *testing.T) {
	s, p := openLarge(t)
	for name, b := range map[string]*widget.Clickable{"the page's": &s.u.network.list.opener, "the bar's": &s.u.hdr.targets} {
		p.only = nil
		s.frame()
		if !s.shows(b) {
			t.Fatalf("%s button has not the keyboard", name)
		}
		s.u.openMapMenu(chosen{node: "d:10.2.1.10"})
		s.frame()
		s.chooseEntry("Only what it is linked to")
		if p.only == nil || s.u.network.list.open || s.u.targets.open {
			t.Errorf("%s button: isolated %v, the list of tools open %v, the targets open %v", name, p.only != nil, s.u.network.list.open, s.u.targets.open)
		}
	}
}

func menuLabels(m *mapMenu) (out []string) {
	for _, it := range m.items {
		if !it.Line {
			out = append(out, it.Label)
		}
	}
	return out
}

// The infrastructure is the switches and the routers alone, each with how many
// devices it holds; it keeps places of its own, and the whole map finds its own
// again.
func TestTheInfrastructureAlone(t *testing.T) {
	s, p := openLarge(t)
	whole, all := len(p.graph.Nodes), p.all
	was := *p.pos["d:10.2.1.1"]
	s.fromPanel(p, panelLook, &p.coreOnly)
	s.frame()
	if len(p.all.Nodes) != whole || len(p.graph.Nodes) >= whole/2 {
		t.Fatalf("%d drawn of %d", len(p.graph.Nodes), len(p.all.Nodes))
	}
	for _, n := range p.graph.Nodes {
		if !p.core[n.ID] && len(topoLinksOf(all, n.ID)) > 0 {
			t.Errorf("%s is drawn, a %s", n.Name, n.Kind)
		}
	}
	const sw = "d:10.2.1.10"
	if len(p.holds[sw]) != 9 {
		t.Errorf("sw-2-0 holds %v", p.holds[sw])
	}
	s.wants("+9", "sw-2-0", "shown")
	if d := s.kept().Maps[0]; !d.Core || d.Others[viewKey(false, byNetwork)] == nil || len(d.Others[viewKey(false, byNetwork)].Spots) != whole {
		t.Errorf("kept %+v", d)
	}
	svg := s.u.svgOf(s.u.th.C, "")
	if !strings.Contains(svg, ">+9<") || !strings.Contains(svg, `rect x="`) || strings.Contains(svg, "phone-2-0-0") {
		t.Error("the file is not what the canvas shows")
	}
	// What is held is found where it is held.
	p.find.SetText("phone-2-0-0")
	s.frame()
	if _, found := s.u.lookedFor(); len(found) != 1 || p.drawnAs(found[0]) != sw {
		t.Errorf("found %v", found)
	}
	p.find.SetText("")
	// The devices of one, among the others.
	s.u.openMapMenu(chosen{node: sw})
	s.frame()
	s.chooseEntry("Show its 9 devices")
	if len(p.holds[sw]) != 0 || p.pos[p.held[sw]] != nil || len(p.holds["d:10.2.1.11"]) != 9 {
		t.Errorf("unfolded: %v", p.holds)
	}
	for _, l := range topoLinksOf(p.all, sw) {
		if p.pos[l.other] == nil {
			t.Errorf("%s is not drawn", l.other)
		}
	}
	s.u.openMapMenu(chosen{node: sw})
	s.frame()
	s.chooseEntry("Hide its devices")
	if len(p.holds[sw]) != 9 {
		t.Errorf("folded again: %v", p.holds[sw])
	}
	s.fromPanel(p, panelLook, &p.coreOnly)
	s.frame()
	if len(p.graph.Nodes) != whole || *p.pos["d:10.2.1.1"] != was {
		t.Errorf("%d drawn of %d, the core at %+v, was %+v", len(p.graph.Nodes), whole, *p.pos["d:10.2.1.1"], was)
	}
}

// A right click offers what can be done with what it is on, and moves nothing;
// a part of the map is seen alone with every place kept, until Escape.
func TestTheMapsMenu(t *testing.T) {
	s, p := openLarge(t)
	head, probe := s.canvas()
	whole, was := len(p.graph.Nodes), *p.pos["d:10.2.1.1"]
	view := p.view
	s.rightClick(p.onCanvas(head, was.X, was.Y))
	if !p.menu.IsOpen() || p.view != view || p.menu.items[0].Label != "core-2" || !p.menu.items[0].Off {
		t.Fatalf("open %v, %v, the view %+v", p.menu.IsOpen(), menuLabels(&p.menu), p.view)
	}
	s.wants("Only what is behind it (30)", "What is lost if it stops?", "Ping it")
	s.press(key.NameEscape, 0)
	if p.menu.IsOpen() || p.only != nil {
		t.Error("Escape did not close the menu, or did more")
	}
	s.rightClick(p.onCanvas(head, was.X, was.Y))
	s.chooseEntry("Only what is behind it")
	if len(p.graph.Nodes) != 31 || len(p.graph.Links) != 30 || *p.pos["d:10.2.1.1"] != was {
		t.Fatalf("%d devices and %d links, the core at %+v", len(p.graph.Nodes), len(p.graph.Links), *p.pos["d:10.2.1.1"])
	}
	s.wants("Only core-2: 31 devices", "Show all")
	if m := s.kept().Maps[0]; len(m.Spots) < whole {
		t.Errorf("%d places kept of %d", len(m.Spots), whole)
	}
	s.press(key.NameEscape, 0)
	s.frame()
	if p.only != nil || len(p.graph.Nodes) != whole {
		t.Errorf("Escape left %d devices of %d", len(p.graph.Nodes), whole)
	}

	// The background is about the map, a network about itself.
	s.rightClick(probe)
	if got := menuLabels(&p.menu); !slices.Contains(got, "Weak points") || slices.Contains(got, "Centre on it") {
		t.Errorf("over nothing: %v", got)
	}
	p.menu.Close()
	s.u.openMapMenu(chosen{net: "10.2.20.0/24"})
	s.frame()
	s.chooseEntry("Show it alone")
	for _, n := range p.graph.Nodes {
		if p.groupOf[n.ID] != "10.2.20.0/24" && !p.core[n.ID] {
			t.Errorf("%s is drawn", n.Name)
		}
	}
	s.push(&p.barClose)
	s.frame()

	// A link is chosen by a click, and said beside the map.
	a, b := p.pos["d:10.2.1.1"], p.pos["d:10.1.1.1"]
	key := p.linkUnder(s.gtx, p.fit*float32(p.view.scale), topoPoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2})
	l := p.graph.Links[p.linkAt[key]]
	if got := []string{l.A, l.B}; !slices.Contains(got, "d:10.2.1.1") {
		t.Fatalf("under the pointer: %v", got)
	}
	p.choose(chosen{link: key})
	s.frame()
	s.wants("Link", "Te1/2", "Turn on Traffic", "Real speed")
	s.push(&p.flow.alone)
	s.frame()
	if len(p.graph.Nodes) != 2 || len(p.graph.Links) != 1 {
		t.Errorf("a link alone: %d devices, %d links", len(p.graph.Nodes), len(p.graph.Links))
	}
	// Laid out again, it is the whole map that is.
	s.fromPanel(p, panelLook, &p.relayout)
	s.frame()
	if p.only != nil || len(p.graph.Nodes) != whole || len(p.shown().Spots) != whole {
		t.Errorf("%d devices, %d places", len(p.graph.Nodes), len(p.shown().Spots))
	}
}

// What is cut off is what no other way leads to: nothing on a ring, and a link
// that is lost is no way.
func TestWhatIsLostWithADevice(t *testing.T) {
	link := func(a, b string) topology.Link { return topology.Link{A: a, B: b, Both: true} }
	g := &topology.Graph{Links: []topology.Link{link("a", "b"), link("b", "c"), link("c", "a"), link("c", "d"), link("d", "e"), link("d", "f"), link("e", "a")}}
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		g.Nodes = append(g.Nodes, topology.Node{ID: id})
	}
	cut := func(id string) []string {
		out := topology.CutsOf(g).Without(id)
		slices.Sort(out)
		return out
	}
	if got := cut("c"); len(got) != 0 {
		t.Errorf("on a ring, c cuts off %v", got)
	}
	if got := cut("d"); !slices.Equal(got, []string{"f"}) {
		t.Errorf("d cuts off %v", got)
	}
	g.Links[6].Lost = true
	if got := cut("c"); !slices.Equal(got, []string{"d", "e", "f"}) && !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("c cuts off %v", got)
	}
	core := map[string]bool{"d": true}
	if got := topology.WeakPoints(g, core); len(got) != 2 || got[0].Cut < got[1].Cut {
		t.Errorf("weak points %+v", got)
	}

	s, p := openLarge(t)
	s.fromPanel(p, panelStudy, &p.weakest)
	s.frame()
	if len(p.weak) == 0 || p.weak[0].ID != "d:10.1.1.1" {
		t.Fatalf("weak points: %+v", p.weak)
	}
	s.wants("cuts off 92 devices", "11 of them switches or routers")
	s.push(p.weakRows["d:10.2.1.1"])
	s.frame()
	if !slices.Equal(p.falls, []string{"d:10.2.1.1"}) || len(p.cut) != 30 {
		t.Errorf("%q falls, %d with it", p.falls, len(p.cut))
	}
	s.wants("If core-2 stops, 30 devices are cut off")
	if svg := s.u.svgOf(s.u.th.C, ""); strings.Count(svg, `opacity="0.3"`) < len(p.graph.Nodes)-31 {
		t.Error("in the file, what stays does not stand back")
	}
	s.press(key.NameEscape, 0)
	if p.falls != nil || p.board != boardWeak {
		t.Errorf("%q still falls, the list %v", p.falls, p.board)
	}
}

// The links are read as a road map: each way in its own colour, the lights
// closer and slower as it fills, and what is lost is said before what is full.
func TestLoadIsReadAsARoadMap(t *testing.T) {
	s, p := openLarge(t)
	c := s.u.th.C
	for _, of := range []struct {
		use, drops float64
		same       float64
	}{{10, 0, 0}, {60, 0, busyUse}, {85, 0, fullUse}, {10, 5, fullUse}} {
		if got := loadColour(of.use, of.drops, c); got != loadColour(of.same, 0, c) {
			t.Errorf("%v %% and %v lost: %v", of.use, of.drops, got)
		}
	}
	freeEvery, freeSpeed := pace(2, 1e6)
	fullEvery, fullSpeed := pace(95, 9e8)
	if fullEvery > freeEvery/3 || fullSpeed > freeSpeed/2 || fullSpeed <= 0 {
		t.Errorf("free %v at %v, full %v at %v", freeEvery, freeSpeed, fullEvery, fullSpeed)
	}

	const core, sw = "10.2.1.1", "10.2.1.10"
	of := func(a, b string) int {
		return slices.IndexFunc(p.graph.Links, func(l topology.Link) bool { return l.A == "d:"+a && l.B == "d:"+b || l.A == "d:"+b && l.B == "d:"+a })
	}
	uplink, losing := of(core, sw), of("10.2.1.1", "10.2.1.11")
	port := func(i int, node string) (string, int) {
		if l := p.graph.Links[i]; l.A == "d:"+node {
			return l.APort, l.AIndex
		}
		return p.graph.Links[i].BPort, p.graph.Links[i].BIndex
	}
	name, index := port(uplink, sw)
	_, drops := port(losing, "10.2.1.11")
	lose := counting(func(device string, i int) (float64, float64) {
		if device == sw && i == index {
			return 90.55e6, 10e6
		}
		return 2e6, 1e6
	})
	at := 0.0
	s.app.counted = func(ports map[string][]int, before map[string]*traffic.Reading) map[string]*traffic.Reading {
		out := lose(ports, before)
		at++
		if r := out["10.2.1.11"]; r != nil {
			out["10.2.1.11"] = traffic.Read(droppingRows(r, drops, at*70), r.At, before["10.2.1.11"])
		}
		return out
	}
	s.fromPanel(p, panelLayers, &p.flow.toggle)
	s.settle("the first reading", func() bool { return p.flow.stop == nil && len(p.flow.readings) > 0 })
	p.flow.next = time.Time{}
	s.settle("the rates", func() bool { return p.flow.stop == nil && p.ratesNow()[uplink].known })
	s.frame()
	if r := p.ratesNow()[losing]; math.Abs(r.drops()-7) > 0.01 || !r.full() {
		t.Errorf("lost: %v", r.drops())
	}
	s.wants("1 link drops packets")
	s.panelWants(p, panelStudy, "Hot spots")
	if got := p.hottest(3, func(topology.Link) bool { return true }); len(got) != 3 || got[0] != losing || got[1] != uplink {
		t.Errorf("the hottest: %v, not %d then %d", got, losing, uplink)
	}
	s.fromPanel(p, panelStudy, &p.flow.hot)
	s.frame()
	s.wants("7 packets dropped/s", "peak 9.1 % at")

	// Behind a port of 1 Gbit/s, 100 Mbit/s: it is nearly full, and watched so.
	l := p.graph.Links[uplink]
	s.push(p.flow.hotRows[linkKey(l)])
	s.frame()
	if p.link != linkKey(l) {
		t.Fatalf("chosen: %q", p.link)
	}
	p.flow.speeds[0].SetText("100")
	p.flow.speeds[1].SetText("100")
	s.frame()
	s.frame()
	if r := p.ratesNow()[uplink]; !r.given || math.Abs(r.use()-90.55) > 0.1 || !r.full() {
		t.Errorf("of its real speed: %+v", r)
	}
	s.wants("(90.5 %)")
	if d := s.kept(); d.Speeds[core+"|"+func() string { n, _ := port(uplink, core); return n }()] != (mapSpeed{100, 100}) && d.Speeds[sw+"|"+name] != (mapSpeed{100, 100}) {
		t.Errorf("kept %+v", d.Speeds)
	}
	s.push(&p.flow.watch)
	s.frame()
	d := s.u.network.traffic.watch
	if d == nil || d.of != sw {
		t.Fatalf("watched: %+v", d)
	}
	values, bands := s.u.watchValues(d)
	real := 0
	for _, v := range values {
		if _, err := calc.Parse(v.Formula); err != nil {
			t.Error(err)
		}
		if strings.HasSuffix(v.Formula, "/ 100000000 * 100") && bands[v.Key] != nil {
			real++
		}
	}
	if real != 2 {
		t.Errorf("%d of the real speed: %+v", real, values)
	}
	s.press(key.NameEscape, 0)
	if s.u.network.traffic.watch != nil {
		t.Error("Escape left the dialog")
	}
	p.flow.speeds[0].SetText("a lot")
	s.frame()
	s.wants("A number of megabits per second is expected.")
	p.flow.speeds[0].SetText("")
	p.flow.speeds[1].SetText("")
	s.frame()
	if len(p.doc.Speeds) != 0 {
		t.Errorf("still given: %+v", p.doc.Speeds)
	}
}

// droppingRows are a reading's rows again, one of its ports having thrown
// packets away.
func droppingRows(r *traffic.Reading, index int, dropped float64) []traffic.Row {
	num := func(v float64) traffic.Cell { return traffic.Cell{Num: &v} }
	var rows []traffic.Row
	for _, p := range r.Ports {
		row := traffic.Row{Index: p.Index, Cells: map[string]traffic.Cell{
			"1.3.6.1.2.1.31.1.1.1.1": {Text: p.Name}, "1.3.6.1.2.1.31.1.1.1.15": num(1000),
			"1.3.6.1.2.1.31.1.1.1.6": num(1e6), "1.3.6.1.2.1.31.1.1.1.10": num(1e6), "1.3.6.1.2.1.2.2.1.13": num(0), "1.3.6.1.2.1.2.2.1.19": num(0)}}
		if p.Index == index {
			row.Cells["1.3.6.1.2.1.2.2.1.19"] = num(dropped)
		}
		rows = append(rows, row)
	}
	return rows
}

// A document from elsewhere gives no speed that is not one, nor a place out of
// its drawing.
func TestWhatADocumentSaysOfTheViewsIsHeldToBounds(t *testing.T) {
	d := readNetMaps(`{"speeds":{"a|1":{"out":100},"b|1":{"out":-5},"c|1":{"in":1e12},"d|1":{}},
		"maps":[{"id":"1","core":true,"others":{"network":{"w":1000,"h":500,"shape":"spiral","spots":{"x":{"x":5000,"y":-2}}},"planet":{"w":1000,"h":500},"site":null}},
		{"id":"2","group":"planet","others":{"site core":{"w":1e99,"h":2,"spots":{"x":{"x":1,"y":1}}}}}]}`)
	if len(d.Speeds) != 1 || d.Speeds["a|1"].Out != 100 {
		t.Errorf("speeds %+v", d.Speeds)
	}
	o, second := d.Maps[0].Others["network"], d.Maps[1]
	if len(d.Maps[0].Others) != 1 || o.Shape != shapeOrganic || o.Spots["x"].X != 1000 || o.Spots["x"].Y != 0 ||
		second.Group != byNetwork || len(second.Others["site core"].Spots) != 0 {
		t.Errorf("%+v, %+v", o, second)
	}
}

// What a shape is filled as and what is drawn round it are one shape.
func TestAShapeIsFilledToItsLine(t *testing.T) {
	for shape := shapeDisc; shape <= shapeDiamond; shape++ {
		for _, q := range shapeLine(shape, f32.Point{}, 20) {
			if off := inShape(shape, q, 20); math.Abs(float64(off)) > 0.6 {
				t.Errorf("shape %d: %v is %v inside", shape, q, off)
			}
		}
		if inShape(shape, f32.Point{}, 20) <= 0 || inShape(shape, f32.Pt(40, 40), 20) >= 0 {
			t.Errorf("shape %d: its middle, or what is far from it", shape)
		}
	}
}
