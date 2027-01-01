package a11y

import (
	"image"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
)

// frame draws what w does in a window of its own, and gives the router that has it.
func frame(t *testing.T, draw ...func(layout.Context)) (*input.Router, input.Source) {
	t.Helper()
	var r input.Router
	src := r.Source()
	for _, w := range draw {
		gtx := layout.Context{Ops: new(op.Ops), Source: src, Constraints: layout.Exact(image.Pt(400, 300))}
		gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = 1, 1
		w(gtx)
		r.Frame(gtx.Ops)
	}
	return &r, src
}

func at(gtx layout.Context, x, y, w, h int, in func(layout.Context)) {
	defer op.Offset(image.Pt(x, y)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(w, h))
	in(gtx)
}

func pressed(c *widget.Clickable, text string) func(layout.Context) {
	return func(gtx layout.Context) {
		c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
			semantic.LabelOp(text).Add(gtx.Ops)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
	}
}

// What is read of Gio by the names it has there is still there. This fails on a Gio that
// moved it, and then nothing would be said and Tab would go behind a dialog again, without
// an error: router.go is what to look at.
func TestGiosRouterIsReadWhereItIs(t *testing.T) {
	var one, two, over widget.Clickable
	part := new(int)
	r, src := frame(t, func(gtx layout.Context) {
		at(gtx, 0, 0, 100, 20, pressed(&one, "one"))
		at(gtx, 0, 30, 100, 20, pressed(&two, "two"))
		area := clip.Rect{Max: image.Pt(200, 200)}.Push(gtx.Ops)
		event.Op(gtx.Ops, part)
		at(gtx, 0, 60, 100, 20, pressed(&over, "over"))
		area.Pop()
	})
	if Router(src) != r {
		t.Fatal("the router behind a source is no longer its field r")
	}
	order, known := Order(src, nil)
	if !known || len(order) != 3 || order[0] != event.Tag(&one) || order[1] != event.Tag(&two) {
		t.Errorf("the keyboard goes through %v, known %v", order, known)
	}
	if in, known := Order(src, part); !known || len(in) != 1 || in[0] != event.Tag(&over) {
		t.Errorf("in a part, it goes through %v, known %v", in, known)
	}
	if _, known := Order(src, new(int)); known {
		t.Error("a part that is not drawn is known")
	}
	page := new(Reader).Read(r, src, nil, "a window", image.Pt(400, 300))
	if page == nil {
		t.Fatal("nothing is read")
	}
	var names []string
	page.Each(func(n *Node) {
		if n.Role == Button {
			names = append(names, n.Name)
			n.Press()
		}
	})
	if len(names) != 3 || names[0] != "one" || names[2] != "over" {
		t.Errorf("the buttons are %q", names)
	}
	if gtx := (layout.Context{Ops: new(op.Ops), Source: src}); !one.Clicked(gtx) || !over.Clicked(gtx) {
		t.Error("pressed for a reader, they were not clicked")
	}
}

// A thing keeps its number from one frame to the next, wherever it goes, and what the
// keyboard is on is found.
func TestAThingKeepsItsNumber(t *testing.T) {
	var one, two widget.Clickable
	var r input.Router
	src := r.Source()
	var rd Reader
	draw := func(first, second *widget.Clickable) *Page {
		gtx := layout.Context{Ops: new(op.Ops), Source: src, Constraints: layout.Exact(image.Pt(400, 300))}
		names := map[*widget.Clickable]string{&one: "one", &two: "two"}
		at(gtx, 0, 0, 100, 20, pressed(first, names[first]))
		at(gtx, 0, 30, 100, 20, pressed(second, names[second]))
		r.Frame(gtx.Ops)
		return rd.Read(&r, src, nil, "a window", image.Pt(400, 300))
	}
	numbers := func(p *Page) map[string]uint32 {
		out := map[string]uint32{}
		p.Each(func(n *Node) { out[n.Name] = n.ID })
		return out
	}
	was := numbers(draw(&one, &two))
	src.Execute(key.FocusCmd{Tag: &two})
	page := draw(&two, &one)
	if is := numbers(page); is["one"] != was["one"] || is["two"] != was["two"] || is["one"] == is["two"] {
		t.Errorf("numbered %v, then %v", was, is)
	}
	if page.Focus.Name != "two" {
		t.Errorf("the keyboard is on %q", page.Focus.Name)
	}
	if n := page.Node(was["one"]); n == nil || n.Name != "one" {
		t.Errorf("number %d is %v", was["one"], n)
	}
}
