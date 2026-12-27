package native

import (
	"image"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
)

// textAt is where a text of the last frame is in the window: the one drawn
// last, over the others.
func (s *shell) textAt(text string) image.Rectangle {
	s.t.Helper()
	var at image.Rectangle
	for _, n := range s.r.AppendSemantics(nil) {
		if n.Desc.Label == text {
			at = n.Desc.Bounds
		}
	}
	if at.Empty() {
		s.t.Fatalf("%q is not drawn", text)
	}
	return at
}

// The menu opens where the pointer is, wherever the page is in the window, and
// what is clicked in it is what is drawn there.
func TestTheMapsMenuOpensUnderThePointer(t *testing.T) {
	s, p := openLarge(t)
	s.unfoldTree()  // so that the page is not in the corner of the window
	s.size.Y += 400 // with room under the lowest of them for the whole of it
	s.frame()
	head, _ := s.canvas()
	if head.X < 100 || head.Y < 100 {
		t.Fatalf("the map is at %v: nothing would be seen of a menu placed in the page", head)
	}
	for _, id := range []string{"d:10.2.1.1", "d:10.1.1.1"} {
		q := p.pos[id]
		at := p.onCanvas(head, q.X, q.Y)
		s.rightClick(at)
		first := s.textAt("Centre on it")
		if dx, dy := first.Min.X-int(at.X), first.Min.Y-int(at.Y); dx < 0 || dx > 60 || dy < 0 || dy > 70 {
			t.Errorf("pressed at %v, the menu's first entry is at %v", at, first)
		}
		s.click(first.Min.X+5, first.Min.Y+5)
		s.frame()
		if p.menu.IsOpen() || p.marks.gone.node != id {
			t.Errorf("a click on Centre on it: open %v, gone to %+v", p.menu.IsOpen(), p.marks.gone)
		}
		p.view, p.motion.flight, p.marks = topoView{scale: 1}, nil, mapMarks{}
		s.frame()
	}
	// Another page of the tab has no menu left over it.
	s.u.openMapMenu(chosen{})
	s.u.network.view = netPing
	s.frame()
	if p.menu.IsOpen() {
		t.Error("the menu is still open over another page")
	}
}

// What the map goes to is shown for a moment, the others standing back, and is
// then as it was; a row the pointer is on lights what it is about.
func TestWhatTheMapGoesToIsShown(t *testing.T) {
	s, p := openLarge(t)
	s.fromPanel(p, panelStudy, &p.weakest)
	s.frame()
	row := s.textAt("core-2")
	s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(row.Min.X+4), float32(row.Min.Y+4))})
	s.frame()
	s.frame()
	const core = "d:10.2.1.1"
	if p.marks.pointed.node != core || !p.litNow(time.Now())[core].own {
		t.Errorf("pointed at %+v", p.marks.pointed)
	}
	s.click(row.Min.X+4, row.Min.Y+4)
	s.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(5, 5)})
	s.frame()
	s.frame()
	if p.marks.pointed != (chosen{}) || p.marks.gone.node != core {
		t.Fatalf("pointed at %+v, gone to %+v", p.marks.pointed, p.marks.gone)
	}
	p.fell("")
	since := p.marks.since
	at := func(after time.Duration) (float64, float64) {
		return p.marks.beacon(since.Add(after)), p.standsBack(since.Add(after))("d:10.3.1.1")
	}
	if lit, others := at(time.Second); lit != 1 || math.Abs(others-0.4) > 1e-9 || p.standsBack(since.Add(time.Second))(core) != 1 {
		t.Errorf("after a second: lit %v, the others %v", lit, others)
	}
	if lit, others := at(beaconLasts); lit != 0 || others != 1 {
		t.Errorf("once over: lit %v, the others %v", lit, others)
	}
	if len(p.waves(since.Add(time.Second))) != 0 {
		t.Error("rings run on a map that is held still")
	}
	p.doc.Still = false
	if len(p.waves(since.Add(700*time.Millisecond))) == 0 || len(p.waves(since.Add(beaconLasts))) != 0 {
		t.Error("the rings do not leave, or do not end")
	}
	p.doc.Still = true
	p.marks.since = since.Add(-beaconLasts)
	s.frame()
	if p.marks.gone != (chosen{}) || len(p.litNow(time.Now())) != 0 {
		t.Errorf("still shown: %+v", p.marks)
	}

	// A link lights its two ends, a device what it is; one that is held in the
	// infrastructure is lit where it is held.
	a, b := p.pos["d:10.2.1.1"], p.pos["d:10.1.1.1"]
	key := p.linkUnder(s.gtx, p.fit*float32(p.view.scale), topoPoint{(a.X + b.X) / 2, (a.Y + b.Y) / 2})
	p.choose(chosen{link: key})
	if lits := p.litNow(time.Now()); len(lits) != 2 || lits[core].own {
		t.Errorf("a link lights %+v", lits)
	}
	phone := p.graph.Nodes[len(p.graph.Nodes)-1].ID
	s.fromPanel(p, panelLook, &p.coreOnly)
	s.frame()
	p.choose(chosen{node: phone})
	if lits := p.litNow(time.Now()); len(lits) != 1 || !lits[p.held[phone]].own {
		t.Errorf("%s, held by %s, lights %+v", phone, p.held[phone], lits)
	}
}
