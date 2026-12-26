package kit

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The components are driven here as the window drives them, through Gio's
// router with no window and no GPU: a frame is laid out, events are queued,
// and the next frame reads them.

type harness struct {
	r   input.Router
	gtx layout.Context
	th  *Theme
}

func newHarness(width int) *harness {
	h := &harness{th: NewTheme()}
	h.gtx = layout.Context{
		Ops:         new(op.Ops),
		Source:      h.r.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Constraints{Max: image.Pt(width, 600)},
	}
	return h
}

// frame lays w out and hands the frame to the router.
func (h *harness) frame(w layout.Widget) D {
	h.gtx.Reset()
	h.gtx.Constraints = layout.Constraints{Max: image.Pt(h.gtx.Constraints.Max.X, 600)}
	dims := w(h.gtx)
	h.r.Frame(h.gtx.Ops)
	return dims
}

func (h *harness) click(at image.Point) {
	p := f32.Pt(float32(at.X), float32(at.Y))
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
	)
}

func TestAButtonIsClickedAndADisabledOneIsNot(t *testing.T) {
	h := newHarness(400)
	var click widget.Clickable
	dims := h.frame(h.th.Button(&click, Primary, "Walk").WithIcon("play").Layout)
	if dims.Size.X < 40 || dims.Size.Y < 20 {
		t.Fatalf("a button of %v", dims.Size)
	}
	h.click(image.Pt(dims.Size.X/2, dims.Size.Y/2))
	if !click.Clicked(h.gtx) {
		t.Error("a click on the button was not read")
	}
	h.frame(h.th.Button(&click, Primary, "Walk").Off(true).Layout)
	h.click(image.Pt(dims.Size.X/2, dims.Size.Y/2))
	if click.Clicked(h.gtx) {
		t.Error("a disabled button was clicked")
	}
}

// The keyboard reaches a button too: Tab moves the focus, Return presses.
func TestAButtonIsPressedFromTheKeyboard(t *testing.T) {
	h := newHarness(400)
	var a, b widget.Clickable
	row := func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(h.th.Button(&a, Secondary, "One").Layout),
			layout.Rigid(h.th.Button(&b, Secondary, "Two").Layout),
		)
	}
	h.frame(row)
	h.gtx.Execute(key.FocusCmd{Tag: &b})
	h.frame(row)
	if !h.gtx.Focused(&b) {
		t.Fatal("the second button did not take the focus")
	}
	h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release})
	if !b.Clicked(h.gtx) || a.Clicked(h.gtx) {
		t.Error("Return pressed a button other than the focused one")
	}
}

// With little room it is its names, and with less they are nearer: it is not cut.
func TestASegmentedControlFitsItsRoom(t *testing.T) {
	h := newHarness(1000)
	var c Choice
	seg := h.th.Segmented(&c, "Connection", "Accounts", "Directory").WithIcons("server", "key-round", "users")
	width := func(room int) (w int) {
		h.frame(func(gtx C) D {
			gtx.Constraints = layout.Constraints{Max: image.Pt(room, 100)}
			d := seg.Layout(gtx)
			w = d.Size.X
			return d
		})
		return w
	}
	whole := width(1000)
	if got := width(whole); got != whole {
		t.Errorf("%d wide in its own width, %d", got, whole)
	}
	names := width(whole - 1)
	if names >= whole {
		t.Errorf("%d wide with less room than %d", names, whole)
	}
	if near := width(names - 1); near >= names {
		t.Errorf("%d wide with less room than %d", near, names)
	}
}

func TestASegmentedControlSaysWhatWasChosen(t *testing.T) {
	h := newHarness(400)
	var c Choice
	seg := h.th.Segmented(&c, "v1", "v2c", "v3")
	dims := h.frame(seg.Layout)
	if c.Update(h.gtx) {
		t.Error("a change before anything was clicked")
	}
	// The last option is at the right end.
	h.click(image.Pt(dims.Size.X-6, dims.Size.Y/2))
	if !c.Update(h.gtx) || c.Selected != 2 {
		t.Errorf("chose %d, want 2", c.Selected)
	}
	h.frame(seg.Layout)
	h.click(image.Pt(dims.Size.X-6, dims.Size.Y/2))
	if c.Update(h.gtx) {
		t.Error("choosing what was chosen is a change")
	}
}

// The tabs wrap onto a second row where the window is too narrow, as the
// webview's do, rather than running off its edge.
func TestTabsWrapWhenTheWindowIsNarrow(t *testing.T) {
	tabs := []Tab{
		{Label: "SNMP Operations", Hint: "1"}, {Label: "Traps", Badge: "3", Live: true, Hint: "2"},
		{Label: "History", Hint: "3"}, {Label: "Monitor", Hint: "4"}, {Label: "Dashboard", Hint: "8"},
		{Label: "Network", Hint: "5"}, {Label: "Events", Badge: "12", BadgeState: StateBad, Hint: "6"},
		{Label: "MIB", Icon: "book-marked", Hint: "7"},
	}
	var c Choice
	wide := newHarness(2000)
	one := wide.frame(wide.th.Tabs(&c, tabs).Layout)
	narrow := newHarness(500)
	two := narrow.frame(narrow.th.Tabs(&c, tabs).Layout)
	if two.Size.Y < 2*one.Size.Y-2 {
		t.Errorf("%d high in 500 px against %d in 2000: the tabs did not wrap", two.Size.Y, one.Size.Y)
	}
	if two.Size.X != 500 {
		t.Errorf("the tabs took %d of 500", two.Size.X)
	}
}

func TestAFieldTakesWhatIsTyped(t *testing.T) {
	h := newHarness(400)
	var ed widget.Editor
	field := h.th.Field(&ed, "OID").Code().WithIcon("search").Layout
	h.frame(field)
	h.gtx.Execute(key.FocusCmd{Tag: &ed})
	h.frame(field)
	h.r.Queue(key.EditEvent{Text: "1.3.6.1.2.1.1.1.0"})
	h.frame(field)
	if got := ed.Text(); got != "1.3.6.1.2.1.1.1.0" {
		t.Errorf("the field holds %q", got)
	}
	if !ed.SingleLine {
		t.Error("a field is one line")
	}
}

func TestACheckboxIsTickedAndUnticked(t *testing.T) {
	h := newHarness(400)
	var b widget.Bool
	box := h.th.Checkbox(&b, "Accept traps from this user").Layout
	dims := h.frame(box)
	h.click(image.Pt(8, dims.Size.Y/2))
	h.frame(box)
	if !b.Value {
		t.Fatal("a click did not tick the box")
	}
	h.click(image.Pt(8, dims.Size.Y/2))
	h.frame(box)
	if b.Value {
		t.Error("a second click did not untick it")
	}
}

// A checkbox that is off is not ticked by a click.
func TestADisabledCheckboxIgnoresAClick(t *testing.T) {
	h := newHarness(400)
	var b widget.Bool
	box := h.th.Checkbox(&b, "Start minimised to the tray").Off(true).Layout
	dims := h.frame(box)
	h.click(image.Pt(8, dims.Size.Y/2))
	h.frame(box)
	if b.Value {
		t.Error("a click ticked a box that is off")
	}
}

// A badge is never narrower than it is tall: a sliver is not a pill.
func TestABadgeIsNeverNarrowerThanTall(t *testing.T) {
	h := newHarness(400)
	dims := h.frame(h.th.Badge("1").Layout)
	if dims.Size.X < dims.Size.Y {
		t.Errorf("a badge of %v", dims.Size)
	}
	wide := h.frame(h.th.Badge("128").Layout)
	if wide.Size.X <= wide.Size.Y {
		t.Errorf("a badge of three figures of %v", wide.Size)
	}
}

// The dark theme's text is light and the light theme's dark: SetDark changes
// every colour a component reads, not the background alone.
func TestTheThemeSwitches(t *testing.T) {
	th := NewTheme()
	dark := th.C
	th.SetDark(false)
	if th.C.Dark || th.C.Text == dark.Text || th.C.Bg == dark.Bg || th.C.Fill == dark.Fill {
		t.Error("SetDark(false) kept dark colours")
	}
	if th.Material().Palette.Bg != th.C.Bg {
		t.Error("Gio's material theme was not given the light colours")
	}
}

// What is off takes nothing, neither from the pointer nor from the keyboard, though the
// page reads it at each frame with a context of its own, as every page does.
func TestWhatIsOffTakesNothing(t *testing.T) {
	var button, line widget.Clickable
	var box widget.Bool
	var option Choice
	var list Select
	var ed widget.Editor
	for _, c := range []struct {
		name  string
		draw  func(th *Theme, off bool) layout.Widget
		read  func(gtx C) bool
		focus event.Tag
	}{
		{"a button", func(th *Theme, off bool) layout.Widget { return th.Button(&button, Primary, "Walk").Off(off).Layout },
			func(gtx C) bool { return button.Clicked(gtx) }, &button},
		{"a line of a panel", func(th *Theme, off bool) layout.Widget { return th.Entry(&line, "eye", "A line").Off(off).Layout },
			func(gtx C) bool { return line.Clicked(gtx) }, &line},
		{"a checkbox", func(th *Theme, off bool) layout.Widget { return th.Checkbox(&box, "SHA").Off(off).Layout },
			func(gtx C) bool { return box.Update(gtx) }, &box},
		{"a segmented control", func(th *Theme, off bool) layout.Widget { return th.Segmented(&option, "v1", "v2c").Off(off).Layout },
			func(gtx C) bool { return option.Update(gtx) }, option.click(1)},
		{"a list", func(th *Theme, off bool) layout.Widget { return th.Select(&list, "MD5", "SHA").Off(off).Layout },
			func(gtx C) bool { list.Update(gtx, 2); was := list.open; list.open = false; return was }, &list.button},
		{"a field", func(th *Theme, off bool) layout.Widget { return th.Field(&ed, "").Off(off).Layout },
			func(gtx C) bool {
				for {
					if _, ok := ed.Update(gtx); !ok {
						break
					}
				}
				typed := ed.Text() != ""
				ed.SetText("")
				return typed
			}, &ed},
	} {
		for _, off := range []bool{true, false} {
			h := newHarness(400)
			took := false
			frame := func() image.Point {
				return h.frame(func(gtx C) D {
					took = c.read(gtx) || took
					return c.draw(h.th, off)(gtx)
				}).Size
			}
			frame()
			size := frame()
			h.click(image.Pt(size.X*3/4, size.Y/2))
			frame()
			frame()
			h.r.Queue(key.EditEvent{Text: "typed"}) // a press gives a field the keyboard
			frame()
			frame()
			if took == off {
				t.Errorf("%s, off %v, took a press: %v", c.name, off, took)
			}
			took = false
			h.gtx.Execute(key.FocusCmd{Tag: c.focus})
			frame()
			h.r.Queue(key.Event{Name: key.NameReturn, State: key.Press}, key.Event{Name: key.NameReturn, State: key.Release}, key.EditEvent{Text: "typed"})
			frame()
			frame()
			if took && off {
				t.Errorf("%s that is off took a key", c.name)
			}
		}
	}
}

// A field that is not theirs to change is read and copied from.
func TestAFixedFieldIsReadOnly(t *testing.T) {
	h := newHarness(400)
	var ed widget.Editor
	ed.SetText("core-sw-01")
	fixed := h.th.Field(&ed, "").Fixed(true).Layout
	h.frame(fixed)
	h.gtx.Execute(key.FocusCmd{Tag: &ed})
	h.frame(fixed)
	h.r.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 10}, Text: "gone"})
	h.frame(fixed)
	if ed.Text() != "core-sw-01" {
		t.Errorf("a fixed field took %q", ed.Text())
	}
	if !h.gtx.Focused(&ed) {
		t.Error("nothing can be copied from it")
	}
	h.frame(h.th.Field(&ed, "").Fixed(false).Layout)
	if ed.ReadOnly {
		t.Error("it stays fixed")
	}
}
