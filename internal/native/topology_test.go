package native

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"SnmpLens/pkg/topology"
)

// The map is drawn from the devices chosen to the depth chosen; a device
// clicked is described, one dragged moves without being chosen, the wheel
// zooms about the pointer, a press beside the devices lets go of the one
// chosen, and the SVG is what the canvas shows.
func TestANetworkIsMapped(t *testing.T) {
	s := openNetwork(t, netTopology)
	s.size.Y = 1000
	s.frame()
	p := &s.u.network.topo
	s.app.graph = topology.Graph{
		Nodes: []topology.Node{
			{ID: "core", Name: "core-sw-01", Address: "10.0.0.1", Kind: "switch", Vendor: "Cisco", Managed: true},
			{ID: "a1", Name: "access-01", Kind: "switch", Managed: true},
			{ID: "phone", Name: "phone & co", Kind: "phone"},
		},
		Links: []topology.Link{
			{A: "core", APort: "Gi1/0/1", B: "a1", BPort: "Gi0/1", Protocol: "lldp", Both: true},
			{A: "a1", APort: "Gi0/2", B: "phone", BPort: "Port 1", Protocol: "lldp"},
		},
		Warnings: []string{"10.0.0.5 did not answer"},
	}
	if got := p.seeds.list(p.targets); !slices.Equal(got, []string{"10.0.0.1", "10.0.0.5"}) {
		t.Fatalf("the devices started from by default: %v", got)
	}
	s.push(p.seeds.chips["10.0.0.5"])
	p.depth.Selected = 2
	s.push(&p.draw)
	s.settle("the map", func() bool { return p.graph != nil && p.pos != nil })
	if got := s.app.netCalls(); len(got) != 1 || got[0] != "topology 10.0.0.1 hh" {
		t.Errorf("asked %q", got)
	}
	for id, q := range p.pos {
		if q.X < 60 || q.X > p.w-60 || q.Y < 60 || q.Y > p.h-60 {
			t.Errorf("%s is drawn off the page: %+v in %vx%v", id, q, p.w, p.h)
		}
	}

	// Where the canvas is in the window: a press beside the devices says.
	probe := f32.Pt(float32(s.size.X)-60, float32(s.size.Y)-200)
	s.r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: probe})
	s.frame()
	if p.drag == nil || p.drag.node != "" {
		t.Fatalf("a press beside the devices: %+v", p.drag)
	}
	local := f32.Pt(p.origin.X+p.fit*float32(p.drag.from.X), p.origin.Y+p.fit*float32(p.drag.from.Y))
	corner := probe.Sub(local)
	s.r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: probe})
	s.frame()
	at := func(id string) f32.Point {
		q := p.pos[id]
		return corner.Add(f32.Pt(p.origin.X+p.fit*float32(p.view.x+q.X*p.view.scale), p.origin.Y+p.fit*float32(p.view.y+q.Y*p.view.scale)))
	}

	pt := at("phone")
	s.click(int(pt.X), int(pt.Y))
	if p.selected != "phone" {
		t.Fatalf("a click on the phone chose %q", p.selected)
	}
	if l := topoLinksOf(p.graph, "phone"); len(l) != 1 || l[0].other != "a1" || l[0].port != "Port 1" || l[0].remotePort != "Gi0/2" {
		t.Errorf("the phone's links: %+v", l)
	}

	// Dragged, the core moves with the pointer and is not chosen.
	from, was := at("core"), *p.pos["core"]
	s.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(f32.Pt(40, 0))},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(f32.Pt(40, 0))},
	)
	s.frame()
	s.frame()
	if moved := p.pos["core"].X - was.X; math.Abs(moved-40/float64(p.fit)) > 0.01 || p.selected != "phone" {
		t.Errorf("dragged 40 px: moved %v units, chosen %q", moved, p.selected)
	}

	// The wheel zooms about the pointer: the device under it stays there.
	under := at("a1")
	s.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: under, Scroll: f32.Pt(0, -10)})
	s.frame()
	if math.Abs(p.view.scale-1.1) > 1e-9 || at("a1").Sub(under).X > 0.01 || at("a1").Sub(under).Y > 0.01 {
		t.Errorf("zoomed in a notch: scale %v, the device moved from %v to %v", p.view.scale, under, at("a1"))
	}

	fd := &fakeDialogs{path: filepath.Join(t.TempDir(), "m.svg")}
	s.u.files = fd
	s.push(&p.svg)
	s.settle("the SVG", func() bool { return slices.Contains(s.said, "Saved to "+fd.path) })
	b, _ := os.ReadFile(fd.path)
	svg := string(b)
	if fd.asked[0].DefaultFilename != "network-map.svg" || !strings.HasPrefix(svg, `<svg xmlns="http://www.w3.org/2000/svg"`) ||
		strings.Count(svg, "<circle") != 3 || strings.Count(svg, `stroke-dasharray="5 4"`) != 1 ||
		!strings.Contains(svg, "<title>access-01 Gi0/2 — phone &amp; co Port 1 (LLDP)</title>") ||
		!strings.Contains(svg, `scale(1.1)`) || !strings.Contains(svg, ">phone &amp; co</text>") {
		t.Errorf("exported %q:\n%s", fd.asked[0].DefaultFilename, svg)
	}

	// A press beside the devices lets go of the one chosen; laid out again,
	// the map is drawn unzoomed.
	s.click(int(probe.X), int(probe.Y))
	if p.selected != "" {
		t.Errorf("a press beside the devices kept %q", p.selected)
	}
	s.push(&p.relayout)
	if p.view.scale != 1 || p.view.x != 0 {
		t.Errorf("laid out again: %+v", p.view)
	}
}
