package native

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"

	"SnmpLens/pkg/layers"
)

// One panel at a time: its button opens it and closes it, another's takes its place, and
// what is chosen in one leaves it open, to choose something else.
func TestTheBarHasOnePanelAtATime(t *testing.T) {
	s, p := openSites(t)
	s.push(&p.bar.opens[panelLook])
	s.wants("Group by", "Shape", "Infrastructure alone", "Fold the groups")
	s.push(&p.coreOnly)
	if !p.shown().Core || !p.panelOpen(panelLook) {
		t.Errorf("the infrastructure alone: %v, the panel open: %v", p.shown().Core, p.panelOpen(panelLook))
	}
	s.push(&p.bar.opens[panelLayers])
	if !p.panelOpen(panelLayers) || strings.Contains(s.drawn(), "Infrastructure alone") {
		t.Error("the other panel does not take its place")
	}
	s.push(&p.bar.opens[panelLayers])
	if p.bar.pop.IsOpen() {
		t.Error("its button does not close it")
	}
	// Escape closes the panel before it gives back what an isolation hides.
	p.isolate(isolation{kind: aloneLinks, id: p.graph.Nodes[0].ID})
	s.frame()
	p.openPanel(panelStudy)
	s.frame()
	s.press(key.NameEscape, 0)
	if p.bar.pop.IsOpen() || p.only == nil {
		t.Errorf("the panel open: %v, alone: %v", p.bar.pop.IsOpen(), p.only != nil)
	}
	// What opens a list beside the map closes it.
	p.openPanel(panelStudy)
	s.frame()
	s.push(&p.weakest)
	s.frame()
	if p.bar.pop.IsOpen() || p.board != boardWeak {
		t.Errorf("the panel open: %v, the list %v", p.bar.pop.IsOpen(), p.board)
	}
}

// A name being given to a view is let go of by Escape, and the panel stays.
func TestANameIsLetGoOfBeforeThePanel(t *testing.T) {
	s, p := openSites(t)
	p.openPanel(panelLook)
	s.frame()
	s.push(&p.views.add)
	s.frame()
	if !p.views.adding {
		t.Fatal("no name is asked for")
	}
	s.press(key.NameEscape, 0)
	if p.views.adding || !p.panelOpen(panelLook) {
		t.Errorf("still named: %v, the panel open: %v", p.views.adding, p.panelOpen(panelLook))
	}
	s.press(key.NameEscape, 0)
	if p.bar.pop.IsOpen() {
		t.Error("the panel is still open")
	}
}

// The groups are folded together and opened together.
func TestTheGroupsAreFoldedFromThePanel(t *testing.T) {
	s, p := openSites(t)
	s.gather(p, bySite)
	s.fromPanel(p, panelLook, &p.bar.foldAll)
	s.frame()
	if len(p.folds) == 0 || len(p.foldWhich(true, false)) != 0 {
		t.Fatalf("%d folded, %v are not", len(p.folds), p.foldWhich(true, false))
	}
	s.fromPanel(p, panelLook, &p.bar.foldAll)
	if s.frame(); len(p.folds) != 0 {
		t.Errorf("%d still folded", len(p.folds))
	}
}

// What is wrong is said under the map, before what matters less, and opens the list of
// what found it.
func TestTheLineUnderTheMapOpensWhatIsWrong(t *testing.T) {
	s, p := openTunnels(t)
	s.layerOn(p)
	p.openBoard(boardNone)
	s.frame()
	s.wants("1 VPN down")
	s.push(p.bar.wrong[layers.VPN])
	if p.board != boardLayers || p.layers.folded[layers.VPN] || !p.layers.folded[layers.Links] {
		t.Errorf("list %v, folded %v", p.board, p.layers.folded)
	}
	p.openBoard(boardNone)
	p.answers[p.targets[0]] = "request timeout"
	s.frame()
	said := s.drawn()
	order := []int{strings.Index(said, "1 not answering"), strings.Index(said, "1 VPN down"), strings.Index(said, "remote users")}
	if order[0] < 0 || order[1] < order[0] {
		t.Errorf("said in the order %v", order)
	}

	// Its place is the same whatever it says, and however narrow.
	for _, width := range []int{1700, 1100, 760} {
		s.size.X = width
		s.frame()
		g := s.gtx
		g.Constraints.Max = image.Pt(width, 400)
		if d := s.u.mapStatus(g); d.Size != image.Pt(width, 30) {
			t.Errorf("%d wide, the line is %v", width, d.Size)
		}
	}
}

// The bar is one line for as long as it can be, leaving out what is said elsewhere.
func TestTheBarIsOneLine(t *testing.T) {
	s, _ := openSites(t)
	was := 1 << 20
	for _, width := range []int{1400, 1000, 800, 700, 560} {
		g := s.gtx
		g.Constraints.Max = image.Pt(width, 800)
		d := s.u.mapToolbar(g)
		if d.Size.X != width || width >= 700 && d.Size.Y != 34 || d.Size.Y > 78 {
			t.Errorf("%d wide, the bar is %v", width, d.Size)
		}
		s.u.network.topo.bar.pop.Close()
		b := s.u.panelButtons(barFits[min(slices.Index([]int{1400, 1000, 800, 700, 560}, width), len(barFits)-1)])
		if w := b[panelLook].Width(g); w > was {
			t.Errorf("%d wide, the button is wider: %d after %d", width, w, was)
		} else {
			was = w
		}
	}
}

// The hot spots are about the traffic: asked for, it is read.
func TestTheHotSpotsReadTheTraffic(t *testing.T) {
	s, p := openLarge(t)
	s.app.counted = counting(func(string, int) (float64, float64) { return 1e6, 1e6 })
	s.fromPanel(p, panelStudy, &p.flow.hot)
	if !p.shown().Traffic || p.board != boardLoad {
		t.Errorf("read: %v, the list %v", p.shown().Traffic, p.board)
	}
}
