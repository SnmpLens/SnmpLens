package kit

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

// A window is used by whoever moves over it, presses in it or types in it, in it or in the
// one beside it, and by nobody while it is only drawn.
func TestAWindowKnowsWhenItWasUsed(t *testing.T) {
	th := NewTheme()
	twin := th.Twin()
	var r input.Router
	var ops op.Ops
	var ed widget.Editor
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	frame := func(minutes int) {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Source: r.Source(), Now: at.Add(time.Duration(minutes) * time.Minute), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(300, 100))}
		root := th.Root(gtx)
		th.Field(&ed, "").Layout(gtx)
		root.Pop()
		r.Frame(gtx.Ops)
	}
	used := func(what string, minutes int) {
		t.Helper()
		if got := twin.LastUse(); !got.Equal(at.Add(time.Duration(minutes) * time.Minute)) {
			t.Errorf("%s: %v", what, got)
		}
	}
	frame(0)
	frame(1)
	if !th.LastUse().IsZero() {
		t.Errorf("used by being drawn: %v", th.LastUse())
	}
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(290, 95)})
	frame(2)
	used("moved over", 2)
	r.Source().Execute(key.FocusCmd{Tag: &ed})
	frame(3)
	frame(4)
	used("the keyboard given by the program", 2)
	r.Queue(key.EditEvent{Text: "a"})
	frame(5)
	frame(6)
	if got := th.LastUse(); got.Before(at.Add(5 * time.Minute)) {
		t.Errorf("typed in: %v", got)
	}
	last := th.LastUse()
	frame(9)
	if !th.LastUse().Equal(last) {
		t.Error("used again by being drawn")
	}
}
