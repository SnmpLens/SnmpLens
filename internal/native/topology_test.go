package native

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/portmap"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/topology"
)

const (
	coreNode   = "d:10.0.0.1"
	accessNode = "d:10.0.0.5"
	phoneNode  = "n:00:11:22:33:44:aa"
)

// aNetwork is a core and an access switch that hear each other, a phone behind
// the second.
func aNetwork() []topology.Sighting {
	return []topology.Sighting{
		{Address: "10.0.0.1", Name: "core-sw-01", Kind: "switch", ObjectID: "1.3.6.1.4.1.9.1.1208", Addresses: []string{"192.168.9.1"},
			Neighbours: []topology.Heard{{On: "Gi1/0/1", Neighbour: portmap.Neighbour{Name: "access-01", Port: "Gi0/1", Protocol: "lldp", Kind: "switch"}}}},
		{Address: "10.0.0.5", Name: "access-01", Kind: "switch", Neighbours: []topology.Heard{
			{On: "Gi0/1", Neighbour: portmap.Neighbour{Name: "core-sw-01", Port: "Gi1/0/1", Protocol: "lldp", Kind: "switch"}},
			{On: "Gi0/2", Neighbour: portmap.Neighbour{Name: "phone & co", Chassis: "00:11:22:33:44:aa", Port: "Port 1", Protocol: "lldp", Kind: "phone"}},
		}},
	}
}

func openMap(t *testing.T) (*shell, *topoPage) {
	t.Helper()
	s := openNetwork(t, netTopology)
	s.size.Y = 1000
	s.app.seen = aNetwork()
	s.u.adoptDocuments(map[string]string{})
	p := &s.u.network.topo
	s.settle("the documents", func() bool { return p.adopted && p.pos != nil })
	// What is drawn is where it is, at every frame; the motion has a test.
	p.doc.Still, p.fresh = true, true
	s.frame()
	return s, p
}

func (p *topoPage) states() map[string]mapState {
	out := map[string]mapState{}
	for i := range p.graph.Nodes {
		out[p.graph.Nodes[i].ID] = p.stateOf(&p.graph.Nodes[i])
	}
	return out
}

// canvas is where the map's canvas is in the window, and a place beside the
// devices, a press at which said it.
func (s *shell) canvas() (corner, probe f32.Point) {
	s.t.Helper()
	p := &s.u.network.topo
	probe = f32.Pt(float32(s.size.X)-60, float32(s.size.Y)-200)
	s.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: probe})
	s.frame()
	if p.drag == nil || p.drag.node != "" {
		s.t.Fatalf("a press beside the devices: %+v", p.drag)
	}
	local := f32.Pt(p.origin.X+p.fit*float32(p.drag.from.X), p.origin.Y+p.fit*float32(p.drag.from.Y))
	s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: probe})
	s.frame()
	return probe.Sub(local), probe
}

func (s *shell) kept() netMaps {
	s.t.Helper()
	p := &s.u.network.topo
	s.settle("the maps written", func() bool { return p.dirtyAt.IsZero() && !p.seenDirty && !p.saving })
	return readNetMaps(s.app.stateOf(mapsKey))
}

// Every target is on the map before anything is asked, and nothing is asked
// until it is told to. A device clicked is described, one dragged is kept where
// it was put, the wheel zooms about the pointer, a press beside the devices
// lets go of the one chosen, and the SVG is what the canvas shows.
func TestANetworkIsMapped(t *testing.T) {
	s, p := openMap(t)
	if len(p.graph.Nodes) != 2 || p.states()[coreNode] != mapUnasked || len(s.app.netCalls()) != 0 {
		t.Fatalf("before anything is read: %+v, asked %q", p.states(), s.app.netCalls())
	}
	s.wants("core", "10.0.0.5", "Not read yet: Refresh asks the devices.")
	s.push(&p.setup)
	p.depth.Choose(2)
	s.frame()
	s.push(&p.refresh)
	s.settle("the map", func() bool { return len(p.graph.Links) == 2 })
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "map 10.0.0.1,10.0.0.5 hh links" {
		t.Errorf("asked %q", got)
	}
	s.push(&p.setup)
	want := map[string]mapState{coreNode: mapAnswers, accessNode: mapAnswers, phoneNode: mapHeard}
	if got := p.states(); len(got) != 3 || got[coreNode] != want[coreNode] || got[accessNode] != want[accessNode] || got[phoneNode] != want[phoneNode] {
		t.Errorf("states %v, want %v", got, want)
	}
	// The target's label, then what the device calls itself.
	s.wants("core", "access-01", "phone & co", "2 answering", "1 only named by a neighbour")
	for id, q := range p.pos {
		if q.X < 60 || q.X > p.w-60 || q.Y < 40 || q.Y > p.h-40 {
			t.Errorf("%s is drawn off the page: %+v in %vx%v", id, q, p.w, p.h)
		}
	}

	corner, probe := s.canvas()
	at := func(id string) f32.Point {
		q := p.pos[id]
		return corner.Add(f32.Pt(p.origin.X+p.fit*float32(p.view.x+q.X*p.view.scale), p.origin.Y+p.fit*float32(p.view.y+q.Y*p.view.scale)))
	}

	pt := at(phoneNode)
	s.click(int(pt.X), int(pt.Y))
	if p.selected != phoneNode {
		t.Fatalf("a click on the phone chose %q", p.selected)
	}
	if l := topoLinksOf(p.graph, phoneNode); len(l) != 1 || l[0].other != accessNode || l[0].port != "Port 1" || l[0].remotePort != "Gi0/2" {
		t.Errorf("the phone's links: %+v", l)
	}

	// Dragged, the core moves with the pointer and is not chosen; it is kept
	// there.
	from, was := at(coreNode), *p.pos[coreNode]
	step := float32(40)
	if was.X > p.w/2 {
		step = -step
	}
	s.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(f32.Pt(step, 0))},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(f32.Pt(step, 0))},
	)
	s.frame()
	s.frame()
	if moved := p.pos[coreNode].X - was.X; math.Abs(moved-float64(step/p.fit)) > 0.01 || p.selected != phoneNode {
		t.Errorf("dragged %v px: moved %v units, chosen %q", step, moved, p.selected)
	}
	if got := s.kept().Maps[0].Spots[coreNode]; got.X != p.pos[coreNode].X || got.Alone {
		t.Errorf("kept at %+v, put at %+v", got, p.pos[coreNode])
	}

	// The wheel zooms about the pointer: the device under it stays there.
	under := at(accessNode)
	s.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: under, Scroll: f32.Pt(0, -10)})
	s.frame()
	if math.Abs(p.view.scale-1.1) > 1e-9 || at(accessNode).Sub(under).X > 0.01 || at(accessNode).Sub(under).Y > 0.01 {
		t.Errorf("zoomed in a notch: scale %v, the device moved from %v to %v", p.view.scale, under, at(accessNode))
	}

	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "m.svg")}
	s.u.files = fd
	s.push(&p.svg)
	s.settle("the SVG", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	b, _ := os.ReadFile(fd.path)
	svg := string(b)
	if fd.asked[0].DefaultFilename != "network-map.svg" || !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg"`) ||
		strings.Count(svg, `<rect x="-`) != 2 || strings.Count(svg, `<circle r="`) != 2 /* the one chosen has a ring */ || strings.Count(svg, `stroke-dasharray="5 4"`) != 1 ||
		!strings.Contains(svg, "<title>access-01 Gi0/2 — phone &amp; co Port 1 (LLDP)</title>") ||
		!strings.Contains(svg, `scale(1.1)`) || !strings.Contains(svg, ">phone &amp; co</text>") {
		t.Errorf("exported %q:\n%s", fd.asked[0].DefaultFilename, svg)
	}

	// A press beside the devices lets go of the one chosen. Laid out again,
	// the places given by hand go, and come back when it is undone.
	s.click(int(probe.X), int(probe.Y))
	if p.selected != "" {
		t.Errorf("a press beside the devices kept %q", p.selected)
	}
	put := *p.pos[coreNode]
	s.push(&p.relayout)
	if *p.pos[coreNode] == put {
		t.Error("laid out again, and the core stayed where it was put")
	}
	s.push(&p.undo)
	if *p.pos[coreNode] != put || p.before != nil {
		t.Errorf("undone: at %+v, was put at %+v", *p.pos[coreNode], put)
	}

	// Anonymous, the map names nobody.
	s.u.anon.on = true
	p.selected = coreNode
	s.frame()
	for _, name := range []string{"core-sw-01", "access-01", "10.0.0.1", "Cisco"} {
		if strings.Contains(s.drawn(), name) {
			t.Errorf("Anonymous Mode shows %q", name)
		}
	}
	if svg := p.svgOf(s.u.th.C, &s.u.anon, ""); strings.Contains(svg, "access-01") {
		t.Error("Anonymous Mode exports a name")
	}
}

// Asked again at the period chosen, a period after the last answer: the links
// at the first round and when a device stopped or came back, the state alone
// otherwise. A device that stops answering stays, with its links and why.
func TestAMapIsReadAgain(t *testing.T) {
	s, p := openMap(t)
	calls := func(n int) []string {
		t.Helper()
		s.settle("a round", func() bool { return len(s.app.netCalls()) == n && p.reading == nil && !p.stale })
		return s.app.netCalls()
	}
	again := func() {
		p.ended["1"] = time.Now().Add(-time.Hour)
		s.frame()
	}
	p.every.Choose(1)
	s.frame()
	if got := calls(1); got[0] != "map 10.0.0.1,10.0.0.5  links" {
		t.Fatalf("the first round: %q", got)
	}
	if s.kept().Every != 30 {
		t.Errorf("the period kept: %d s", s.kept().Every)
	}
	s.frame()
	if n := len(s.app.netCalls()); n != 1 {
		t.Fatalf("%d rounds before the period passed", n)
	}
	again()
	if got := calls(2); got[1] != "map 10.0.0.1,10.0.0.5 " {
		t.Errorf("the second round: %q", got[1])
	}
	place := *p.pos[accessNode]
	s.app.answersAs(map[string]string{"10.0.0.5": "request timeout"}, nil)
	again()
	calls(3)
	if got := p.states(); got[accessNode] != mapSilent || got[coreNode] != mapAnswers {
		t.Fatalf("one stopped answering: %v", got)
	}
	lost := 0
	for _, l := range p.graph.Links {
		if l.Lost {
			lost++
		}
	}
	if len(p.graph.Links) != 2 || lost != 1 || *p.pos[accessNode] != place {
		t.Errorf("%d links, %d lost, moved from %v to %v", len(p.graph.Links), lost, place, *p.pos[accessNode])
	}
	p.selected = accessNode
	s.frame()
	s.wants("access-01", "Does not answer", "request timeout", "Last answer:", "1 not answering", "lost link")

	again()
	if got := calls(4); got[3] != "map 10.0.0.1,10.0.0.5  links" {
		t.Errorf("after a device stopped, its neighbours are not read again: %q", got[3])
	}
	if p.states()[accessNode] != mapSilent || p.byID[phoneNode] == nil {
		t.Error("once walked again, what is behind the silent switch is gone")
	}
	s.app.answersAs(nil, nil)
	again()
	calls(5)
	if p.states()[accessNode] != mapAnswers {
		t.Error("it answers again and is not shown to")
	}

	// Another window: the map as it was left, and nothing said to answer.
	s.kept()
	docs := map[string]string{mapsKey: s.app.stateOf(mapsKey), mapSeenKey: s.app.stateOf(mapSeenKey)}
	o := openNetwork(t, netTopology)
	o.app.netErr = errors.New("no network")
	o.u.adoptDocuments(docs)
	q := &o.u.network.topo
	o.settle("the documents", func() bool { return q.adopted && q.pos != nil && len(q.graph.Links) == 2 })
	if q.every.Selected != 1 || q.states()[accessNode] != mapUnasked || *q.pos[accessNode] != place {
		t.Errorf("opened again: period %d, %v, at %v", q.every.Selected, q.states(), *q.pos[accessNode])
	}
	// A round that fails is said, and tried a period later, not at once.
	o.settle("the failure", func() bool { return slices.Contains(o.said, "no network") })
	o.frame()
	if n := len(o.app.netCalls()); n != 1 {
		t.Errorf("%d rounds after one that failed", n)
	}
}

// What is wrong with a device is counted on it whichever address it was
// journalled under, listed when it is chosen, and acknowledged as far as it
// was read.
func TestAMapShowsWhatIsNotAcknowledged(t *testing.T) {
	s, p := openMap(t)
	trap := storage.Alert{Count: 3, Event: events.Event{ID: "e1", Ts: "2026-01-01T10:00:00Z", Category: events.CategoryTrap,
		Severity: "minor", Source: "192.168.9.1", Summary: "Fan failure"}}
	port := storage.Alert{Count: 1, Event: events.Event{ID: "e2", Ts: "2026-01-01T09:00:00Z", Category: events.CategoryTrap, Severity: "minor",
		Source: "192.168.9.1", OID: ".1.3.6.1.4.1.9.9.43.2.0.1", Params: map[string]any{"ifIndex": "12"}, Summary: "Trap from 192.168.9.1"}}
	s.app.answersAs(nil, map[string]storage.SourceAlerts{"192.168.9.1": {Total: 7, Newest: []storage.Alert{trap, port}}})
	s.push(&p.refresh)
	s.settle("the map", func() bool { return len(p.graph.Links) == 2 && !p.stale })
	p.alertsNext = time.Time{}
	s.settle("the alerts", func() bool { return p.states()[coreNode] == mapAlerted })
	p.selected = coreNode
	s.frame()
	s.wants("1 with alerts", "7 alerts to acknowledge", "Fan failure ×3", "1.3.6.1.4.1.9.9.43.2.0.1 (ifIndex 12)", "Acknowledge all")
	s.push(&p.ack)
	s.settle("acknowledged", func() bool { return p.states()[coreNode] == mapAnswers })
	if got := s.app.netCalls(); got[len(got)-1] != "acknowledge 10.0.0.1,192.168.9.1 2026-01-01T10:00:00Z" {
		t.Errorf("asked %q", got)
	}

	// Something is journalled: asked again, though the map is not.
	s.app.answersAs(nil, map[string]storage.SourceAlerts{"10.0.0.5": {Total: 1, Newest: []storage.Alert{trap}}})
	p.alertsNext = time.Time{}
	s.u.eventsArrived(s.gtx, []events.Event{trap.Event})
	s.settle("the new alert", func() bool { return p.states()[accessNode] == mapAlerted })
}

// Several maps, each with its devices, its places and its background.
func TestThereAreSeveralMaps(t *testing.T) {
	s, p := openMap(t)
	s.app.picture = "rack.png"
	s.push(&p.setup)
	s.settle("the pictures", func() bool { return slices.Contains(p.pictures, "rack.png") })
	first := p.shown().ID
	s.push(&p.add)
	m := p.shown()
	s.wants("Not read yet: Refresh asks the devices.")
	if m.ID == first || m.Name != "Map 2" || !p.open {
		t.Fatalf("a new map: %+v", m)
	}
	p.name.SetText("Rack A")
	s.push(p.seeds.chips["10.0.0.1"])
	if !m.Some || !slices.Equal(m.Devices, []string{"10.0.0.5"}) || len(p.graph.Nodes) != 1 {
		t.Errorf("one device: %+v, %d drawn", m, len(p.graph.Nodes))
	}
	p.picture.Choose(1 + slices.Index(p.pictures, "rack.png"))
	s.settle("the background", func() bool { return p.h > 0 && math.Abs(p.w/p.h-2) < 1e-6 })
	kept := s.kept()
	if len(kept.Maps) != 2 || kept.Shown != m.ID || kept.Maps[1].Name != "Rack A" || kept.Maps[1].Picture != "rack.png" ||
		!slices.Equal(kept.Maps[1].Devices, []string{"10.0.0.5"}) || kept.Maps[0].Some {
		raw, _ := json.Marshal(kept)
		t.Errorf("kept %s", raw)
	}
	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "m.svg")}
	s.u.files = fd
	s.push(&p.svg)
	s.settle("the SVG", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	if b, _ := os.ReadFile(fd.path); fd.asked[0].DefaultFilename != "Rack-A.svg" || !strings.Contains(string(b), `<image href="data:image/png;base64,`) {
		t.Errorf("exported %q:\n%.300s", fd.asked[0].DefaultFilename, b)
	}

	// All ticked again is every target, one added later too.
	s.push(p.seeds.chips["10.0.0.1"])
	if m.Some || m.Devices != nil {
		t.Errorf("every device: %+v", m)
	}
	s.app.mu.Lock()
	s.app.book = &app.TargetBook{List: append(slices.Clone(s.app.book.List), app.Target{Address: "10.0.0.7", Enabled: true})}
	s.app.mu.Unlock()
	s.u.network.bookAt = time.Time{}
	s.frame()
	s.frame()
	if p.byID["d:10.0.0.7"] == nil || p.pos["d:10.0.0.7"] == nil {
		t.Error("a target added since is not on the map")
	}

	// Deleted once it is confirmed; the last one stays.
	s.push(&p.remove)
	s.push(&p.no)
	if len(p.doc.Maps) != 2 {
		t.Fatal("deleted though it was not confirmed")
	}
	s.push(&p.remove)
	s.push(&p.yes)
	if len(p.doc.Maps) != 1 || p.shown().ID != first {
		t.Errorf("deleted: %+v", p.doc)
	}
	s.push(&p.remove)
	if p.removing {
		t.Error("the last map can be deleted")
	}
}

func TestADocumentOfMapsIsReadWithinBounds(t *testing.T) {
	d := readNetMaps(`{"every":7,"shown":"x","maps":[null,{"id":""},{"id":"a","depth":9,"w":1e9,"h":5,"spots":{"d:1":{"x":1,"y":1}}},
		{"id":"a"},{"id":"b","w":800,"h":600,"spots":{"d:1":{"x":-5,"y":9000}}}]}`)
	if d.Every != 0 || len(d.Maps) != 2 || d.Maps[0].Depth != everyHop || d.Maps[0].W != 0 || d.Maps[0].Spots != nil ||
		d.Maps[1].Spots["d:1"] != (mapSpot{X: 0, Y: 600}) {
		t.Errorf("%+v %+v %+v", d, d.Maps[0], d.Maps[1])
	}
	for _, raw := range []string{"", "nonsense", "[]", `{"maps":null}`} {
		if d := readNetMaps(raw); len(d.Maps) != 1 || d.Maps[0].ID == "" {
			t.Errorf("%q: %+v", raw, d)
		}
	}
	if s := readMapSeen(`{"10.0.0.1":null,"10.0.0.2":{"address":"other","name":"n"}}`); len(s) != 1 || s["10.0.0.2"].Address != "10.0.0.2" {
		t.Errorf("%+v", s)
	}
}

// A map of hundreds of devices is drawn without the names nobody could read,
// and with them once it is zoomed into; what is wrong is marked all the same.
func TestALargeMapIsReadable(t *testing.T) {
	s, p := openMap(t)
	book, seen := &app.TargetBook{List: []app.Target{{Address: "10.0.0.1", Enabled: true}, {Address: "10.0.0.5", Enabled: true}}}, []topology.Sighting{}
	s.u.network.bookAt = time.Now()
	for i := range 400 {
		a := fmt.Sprintf("10.1.%d.%d", i/250, i%250+1)
		book.List = append(book.List, app.Target{Address: a, Enabled: true})
		seen = append(seen, topology.Sighting{Address: a, Name: fmt.Sprintf("sw-%03d", i), Kind: "switch"})
	}
	s.app.mu.Lock()
	s.app.book = book
	s.app.mu.Unlock()
	s.app.netMu.Lock()
	s.app.seen, s.app.silent = seen, map[string]string{"10.1.0.7": "request timeout"}
	s.app.netMu.Unlock()
	s.u.network.bookAt = time.Time{}
	// Two devices, one put by hand; then hundreds: the drawing makes room, and
	// what was on it stays arranged as it was.
	p.moveTo(coreNode, topoPoint{200, 200})
	p.moveTo(accessNode, topoPoint{320, 260})
	was := p.w
	s.settle("the devices", func() bool { return len(p.graph.Nodes) == 402 })
	s.frame()
	if p.w < 3*was || p.pos[accessNode].X-p.pos[coreNode].X != 120 || p.pos[accessNode].Y-p.pos[coreNode].Y != 60 {
		t.Errorf("%v wide, was %v; the two at %+v and %+v", p.w, was, *p.pos[coreNode], *p.pos[accessNode])
	}
	taken := map[string]string{}
	for id, q := range p.pos {
		cell := fmt.Sprint(int(q.X/50), int(q.Y/50))
		if other := taken[cell]; other != "" {
			t.Fatalf("%s and %s are on top of each other", id, other)
		}
		taken[cell] = id
	}
	s.push(&p.refresh)
	s.settle("the map", func() bool { return p.states()["d:10.1.0.7"] == mapSilent && p.states()["d:10.1.0.1"] == mapAnswers })
	if d := s.drawn(); strings.Contains(d, "sw-001") || !strings.Contains(d, "!") {
		t.Error("the names of four hundred devices are drawn, or what is wrong is not marked")
	}
	p.view.scale = 4
	q := p.pos["d:10.1.0.2"]
	p.view.x, p.view.y = p.w/2-4*q.X, p.h/2-4*q.Y
	s.frame()
	if d := s.drawn(); !strings.Contains(d, "sw-001") || strings.Contains(d, "sw-399") {
		t.Error("zoomed into, a device is not named, or those out of sight are drawn")
	}
}
