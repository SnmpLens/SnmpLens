package kit

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// A dialog closes on its × and on the backdrop, and a click inside it is
// its own.
func TestADialogClosesOnItsBackdropAndNotInside(t *testing.T) {
	h := newHarness(1000)
	var d Dialog
	var inside widget.Clickable
	draw := func(gtx C) D {
		return h.th.Dialog(&d, "Settings").WithIcon("settings").Wide(600).Layout(gtx,
			func(gtx C) D { return inside.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Min} }) },
			func(gtx C) D { return D{Size: image.Pt(10, 30)} },
		)
	}
	h.frame(draw)
	// The dialog is 600 wide and 88% of 600 high, centred in 1000x600.
	h.click(image.Pt(500, 300))
	if d.Dismissed(h.gtx) {
		t.Error("a click inside the dialog closed it")
	}
	if !inside.Clicked(h.gtx) {
		t.Error("a click inside the dialog did not reach what is in it")
	}
	h.frame(draw)
	h.click(image.Pt(100, 300))
	if !d.Dismissed(h.gtx) {
		t.Error("a click on the backdrop did not close it")
	}
	h.frame(draw)
	// The × at the header's right end, 20 dp in from the dialog's edge.
	h.click(image.Pt(800-12-16, 36+12))
	if !d.Dismissed(h.gtx) {
		t.Error("the × did not close it")
	}
}

// A select opens on a click, takes the option clicked and closes; a click
// anywhere else closes it without a change.
func TestASelectTakesTheOptionClicked(t *testing.T) {
	h := newHarness(300)
	var s Select
	opts := []string{"English", "Français", "Deutsch"}
	draw := func(gtx C) D {
		return layout.UniformInset(10).Layout(gtx, h.th.Select(&s, opts...).Wide(200).Layout)
	}
	dims := h.frame(draw)
	h.click(image.Pt(50, 20))
	h.frame(draw)
	if !s.Open() {
		t.Fatal("a click did not open the list")
	}
	// The options are under the field, about 28 dp each from its bottom.
	h.click(image.Pt(50, dims.Size.Y+4+28+14))
	h.frame(draw)
	if s.Open() || s.Selected != 1 || !s.Changed() {
		t.Errorf("open %v, chose %d", s.Open(), s.Selected)
	}
	h.click(image.Pt(50, 20))
	h.frame(draw)
	h.click(image.Pt(290, 590))
	h.frame(draw)
	if s.Open() || s.Selected != 1 || s.Changed() {
		t.Errorf("a click outside: open %v, chose %d", s.Open(), s.Selected)
	}
}

// With the focus, the arrows move the choice, never past either end.
func TestASelectFollowsTheArrows(t *testing.T) {
	h := newHarness(300)
	var s Select
	draw := h.th.Select(&s, "v1", "v2c", "v3").Layout
	h.frame(draw)
	h.gtx.Execute(key.FocusCmd{Tag: &s.button})
	h.frame(draw)
	for _, k := range []key.Name{key.NameDownArrow, key.NameDownArrow, key.NameDownArrow, key.NameUpArrow} {
		h.r.Queue(key.Event{Name: k, State: key.Press})
		h.frame(draw)
	}
	if s.Selected != 1 {
		t.Errorf("chose %d after down, down, down, up", s.Selected)
	}
}

// A list that is closed leaves Escape to the dialog it is in, and one that is open takes it.
func TestEscapeClosesTheListThenTheDialog(t *testing.T) {
	h := newHarness(600)
	var s Select
	closed := 0
	draw := func(gtx layout.Context) layout.Dimensions {
		dims := h.th.Select(&s, "this computer's", "a wrong one").Layout(gtx)
		for { // as the window does, once all is drawn
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				return dims
			}
			if e := ev.(key.Event); e.State == key.Press {
				closed++
			}
		}
	}
	h.frame(draw)
	h.gtx.Execute(key.FocusCmd{Tag: &s.button})
	h.frame(draw)
	s.open = true
	h.frame(draw)
	for want := range 2 {
		h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		h.frame(draw)
		if s.open || closed != want {
			t.Fatalf("after Escape %d, the list is open %v and the dialog was closed %d times", want+1, s.open, closed)
		}
	}
}

// The toasts go after five seconds, or when clicked, and never more than six
// are shown.
func TestToastsGoWhenTheirTimeIsUp(t *testing.T) {
	h := newHarness(800)
	var ts Toasts
	now := time.Now()
	for i := 0; i < 8; i++ {
		ts.Add("Saved", StateGood, now)
	}
	if ts.Len() != 6 {
		t.Errorf("%d toasts", ts.Len())
	}
	draw := h.th.Toasts(&ts).Layout
	h.gtx.Now = now.Add(time.Second)
	h.frame(draw)
	// The newest is at the bottom right.
	h.click(image.Pt(770, 600-25))
	h.frame(draw)
	if ts.Len() != 5 {
		t.Errorf("a click left %d toasts", ts.Len())
	}
	h.gtx.Now = now.Add(6 * time.Second)
	h.frame(draw)
	if ts.Len() != 0 {
		t.Errorf("%d toasts after their time", ts.Len())
	}
}

// The settings' sections are chosen by a click.
func TestTheNavTakesTheSectionClicked(t *testing.T) {
	h := newHarness(200)
	var c Choice
	draw := h.th.Nav(&c, []NavItem{{"General", "sliders-horizontal"}, {"MIBs", "book-marked"}, {"SNMP", "globe"}}).Layout
	dims := h.frame(draw)
	h.click(image.Pt(50, dims.Size.Y-20))
	if !c.Update(h.gtx) || c.Selected != 2 {
		t.Errorf("chose %d", c.Selected)
	}
}

// A select near the bottom of the window opens its list over the field, where
// there is room for it; one near the top opens it under the field.
func TestASelectOpensWhereThereIsRoom(t *testing.T) {
	for _, c := range []struct {
		name  string
		top   int
		above bool
	}{{"at the bottom", 560, true}, {"at the top", 10, false}} {
		h := newHarness(300)
		var s Select
		draw := func(gtx C) D {
			defer h.th.Root(gtx).Pop()
			defer op.Offset(image.Pt(10, c.top)).Push(gtx.Ops).Pop()
			return h.th.Select(&s, "English", "Français", "Deutsch").Wide(200).Layout(gtx)
		}
		dims := h.frame(draw)
		h.click(image.Pt(50, c.top+dims.Size.Y/2))
		h.frame(draw)
		if !s.Open() {
			t.Fatalf("%s: a click did not open the list", c.name)
		}
		// The option nearest the field: the last one over it, the first
		// one under it.
		y, want := c.top+dims.Size.Y+4+14, 0
		if c.above {
			y, want = c.top-4-14, 2
		}
		h.click(image.Pt(50, y))
		h.frame(draw)
		if s.Open() || s.Selected != want {
			t.Errorf("%s: open %v, chose %d, want %d", c.name, s.Open(), s.Selected, want)
		}
	}
}

// Escape closes an open list, and reaches what is under it only once the
// list is closed: a dialog's Cancel.
func TestEscapeClosesTheListBeforeTheDialog(t *testing.T) {
	h := newHarness(300)
	var s Select
	escapes := 0
	draw := func(gtx C) D {
		dims := h.th.Select(&s, "v1", "v2c", "v3").Layout(gtx)
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				escapes++
			}
		}
		return dims
	}
	h.frame(draw)
	h.click(image.Pt(20, 10))
	h.frame(draw)
	h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame(draw)
	if s.Open() || escapes != 0 {
		t.Fatalf("open %v, the window read %d escapes", s.Open(), escapes)
	}
	h.frame(draw)
	h.r.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	h.frame(draw)
	if escapes != 1 {
		t.Errorf("the window read %d escapes", escapes)
	}
}
