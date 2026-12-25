package native

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/pkg/layers"
)

// Every view that comes with SnmpLens is what it says once it is asked for, and it is
// the one marked.
func TestAViewIsWhatItSays(t *testing.T) {
	s, p := openSites(t)
	s.push(&p.views.toggle)
	s.frame()
	s.wants("Views", "Overview", "Redundancy", "Keep this view…")
	for _, v := range readyViews {
		s.push(&p.views.row(v.ready).open)
		// Brought into the canvas too, once what its layers add is known.
		s.settle(v.ready, func() bool {
			return !p.stale && p.layers.stop == nil && p.flow.stop == nil && !p.views.refit && !p.toFit
		})
		m := p.shown()
		if m.Core != v.Core || m.Group != v.Group || m.Joined != v.Joined || m.Traffic != v.Traffic || len(m.Layers) != len(v.Layers) {
			t.Errorf("%s: %+v", v.ready, p.viewNow())
		}
		for _, o := range readyViews {
			if on := o.is(p.viewNow()); on != (o.ready == v.ready) {
				t.Errorf("%s is shown, and %s is marked: %v", v.ready, o.ready, on)
			}
		}
		if name, hint := s.u.viewWords(v.ready); name == v.ready || hint == "" {
			t.Errorf("%s has no words", v.ready)
		}
	}
}

// What a person arranged stays where they put it when a view is asked for that they
// had already looked at.
func TestAViewKeepsThePlaces(t *testing.T) {
	s, p := openSites(t)
	open := func(id string) {
		p.look(readyViews[slices.IndexFunc(readyViews, func(v mapView) bool { return v.ready == id })])
		s.settle(id, func() bool { return !p.stale && p.layers.stop == nil })
		s.frame()
	}
	open("infra")
	if p.shown().Shape != shapeTree {
		t.Errorf("never looked at, the infrastructure is laid out as %q", p.shown().Shape)
	}
	p.shape.Selected = slices.Index(mapShapes, shapeRing)
	p.layAnew()
	s.frame()
	s.frame()
	id := p.graph.Nodes[0].ID
	p.shown().Spots[id] = mapSpot{X: 123, Y: 77, Hand: true}
	open("sites")
	open("infra")
	if got := p.shown(); got.Shape != shapeRing || got.Spots[id] != (mapSpot{X: 123, Y: 77, Hand: true}) {
		t.Errorf("laid out as %q, %v", got.Shape, got.Spots[id])
	}
}

// A person keeps what is shown under a name, and finds it again: its layers, its shape
// and whether the groups are folded.
func TestAViewIsKept(t *testing.T) {
	s, p := openSites(t)
	w := &p.views
	s.push(&w.toggle)
	s.gather(p, bySite)
	p.shape.Selected = slices.Index(mapShapes, shapeStar)
	p.layAnew()
	p.setLayer(layers.Links, true)
	s.settle("the links", func() bool { return !p.stale && p.layers.stop == nil })
	p.fold(true, p.foldWhich(true, false)...)
	s.frame()
	s.push(&w.add)
	s.frame()
	s.wants("Site · Groups folded · Cabling")
	w.name.SetText("  Monday’s round ")
	s.frame()
	s.push(&w.save)
	if len(p.doc.Views) != 1 {
		t.Fatalf("kept: %+v", p.doc.Views)
	}
	v := p.doc.Views[0]
	if v.Name != "Monday’s round" || v.Group != bySite || v.Shape != shapeStar || v.Folds != foldsAll || !slices.Equal(v.Layers, []string{layers.Links}) {
		t.Errorf("kept as %+v", v)
	}
	s.frame()
	s.wants("Monday’s round", "Site · Groups folded · Cabling")

	p.look(readyViews[0])
	s.settle("the overview", func() bool { return !p.stale && p.layers.stop == nil })
	if len(p.shown().Layers) != 0 || v.is(p.viewNow()) {
		t.Errorf("still there: %+v", p.viewNow())
	}
	p.showView(false, bySite)
	s.frame()
	p.fold(false, p.foldWhich(false, false)...)
	s.frame()
	s.push(&w.row("own Monday’s round").open)
	s.settle("the view", func() bool { return !p.stale && p.layers.stop == nil && p.views.folds == foldsAsIs })
	s.frame()
	if !v.is(p.viewNow()) || len(p.folds) == 0 {
		t.Errorf("found again as %+v, %d folded", p.viewNow(), len(p.folds))
	}

	// Kept again under its name it is replaced, whatever its capitals.
	p.setLayer(layers.Links, false)
	s.push(&w.add)
	w.name.SetText("monday’s ROUND")
	s.frame()
	s.wants("Replace it")
	p.keepView()
	if len(p.doc.Views) != 1 || len(p.doc.Views[0].Layers) != 0 {
		t.Errorf("replaced: %+v", p.doc.Views)
	}
	w.name.SetText("Another")
	p.keepView()
	s.frame()

	// Renamed, but never as another one.
	s.push(&w.row("own Another").rename)
	w.name.SetText("Monday’s round")
	p.keepView()
	if p.doc.Views[1].Name != "Another" {
		t.Errorf("two of one name: %+v", p.doc.Views)
	}
	w.name.SetText("Tuesday’s")
	p.keepView()
	if p.doc.Views[1].Name != "Tuesday’s" || w.renaming != "" {
		t.Errorf("renamed: %+v", p.doc.Views)
	}
	s.frame()
	s.push(&w.row("own Tuesday’s").remove)
	if len(p.doc.Views) != 1 {
		t.Errorf("removed: %+v", p.doc.Views)
	}
	s.settle("the document", func() bool { v := s.kept().Views; return len(v) == 1 && v[0].Name == "monday’s ROUND" })
}

// A document somebody else wrote gives no view there is not.
func TestTheViewsOfADocumentAreHeldToWhatThereIs(t *testing.T) {
	d := readNetMaps(`{"maps":[],"views":[{"name":" A ","group":"site","shape":"cube","layers":["vpn","nothing","vpn"],"folds":"half"},
		{"name":"a"},{"name":""},{"name":"b","group":"moon"}]}`)
	if len(d.Views) != 1 {
		t.Fatalf("%+v", d.Views)
	}
	if v := d.Views[0]; v.Name != "A" || v.Shape != shapeOrganic || v.Folds != foldsAsIs || !slices.Equal(v.Layers, []string{layers.VPN}) {
		t.Errorf("%+v", v)
	}
	many := ""
	for i := range maxViews + 10 {
		many += `{"name":"v` + string(rune('A'+i%26)) + strings.Repeat("i", i/26) + `"},`
	}
	if d := readNetMaps(`{"maps":[],"views":[` + strings.TrimSuffix(many, ",") + `]}`); len(d.Views) != maxViews {
		t.Errorf("%d views", len(d.Views))
	}
}
