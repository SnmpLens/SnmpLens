package kit

import (
	"image"
	"maps"
	"strconv"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// A column's width is set by the line at the end of its header. The columns
// before it stay as they are, those after it share what is left as they always
// do, down to the width each asks for, and past that the table scrolls across:
// the line follows the pointer whatever the other columns are. A double press
// gives the column its own width back.

// The narrowest and the widest a column is made, in dp.
const (
	MinColumnWidth unit.Dp = 40
	MaxColumnWidth unit.Dp = 2000
)

// doublePress is how close two presses are one gesture.
const doublePress = 300 * time.Millisecond

// resizing is a column whose width is being set.
type resizing struct {
	on    bool
	col   int
	from  int // where the pointer took the line, in the table
	width int // how wide the column was then
	moved bool
	// pressed is when the line was last pressed without being moved, on lastCol.
	pressed time.Duration
	lastCol int
	again   bool
}

// Resizing says whether a column's width is being set at the moment.
func (t *Table) Resizing() bool { return t.size.on }

// Widths is the columns whose width was set, by their IDs.
func (t *Table) Widths() map[string]unit.Dp { return maps.Clone(t.widths) }

// SetWidths gives the columns these widths, by their IDs: what a page kept of
// a previous one. One out of bounds is ignored.
func (t *Table) SetWidths(widths map[string]unit.Dp) {
	t.widths = nil
	for id, w := range widths {
		t.setWidth(id, w, false)
	}
}

func (t *Table) setWidth(id string, w unit.Dp, bound bool) {
	if bound {
		w = max(MinColumnWidth, min(MaxColumnWidth, w))
	}
	if w < MinColumnWidth || w > MaxColumnWidth {
		return
	}
	if t.widths == nil {
		t.widths = map[string]unit.Dp{}
	}
	t.widths[id] = w
}

// widthID is what the width of column col is kept under.
func (t *Table) widthID(col int) string {
	c := t.column(col)
	switch {
	case c.ID != "":
		return c.ID
	case c.Title != "":
		return c.Title
	}
	return "#" + strconv.Itoa(col)
}

// widthOf is the width set for column col, and whether one was.
func (t *Table) widthOf(col int) (unit.Dp, bool) {
	if len(t.widths) == 0 {
		return 0, false
	}
	w, ok := t.widths[t.widthID(col)]
	return w, ok
}

// resizes says whether the column at place p has a line to move: the last one
// takes what the others leave, and the boxes are as wide as a box.
func (t *Table) resizes(p int) bool {
	return !t.Transposed && p >= 0 && p < len(t.order)-1 && p+1 < len(t.edges) && !t.column(t.order[p]).Tick
}

// updateWidth reads the line at the end of column col's header.
func (t *Table) updateWidth(gtx C, col int, h *tableHeader) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &h.line,
			Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel | pointer.Enter | pointer.Leave})
		if !ok {
			return
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		s := &t.size
		x := int(e.Position.X)
		switch e.Kind {
		case pointer.Enter:
			h.over = true
		case pointer.Leave:
			h.over = false
		case pointer.Press:
			p := t.Place(col)
			if (e.Buttons != pointer.ButtonPrimary && e.Source != pointer.Touch) || !t.resizes(p) {
				continue
			}
			if s.again && s.lastCol == col && e.Time-s.pressed < doublePress {
				delete(t.widths, t.widthID(col))
				*s = resizing{}
				continue
			}
			*s = resizing{on: true, col: col, from: x, width: t.edges[p+1] - t.edges[p], pressed: e.Time, lastCol: col, again: true}
		case pointer.Drag:
			if !s.on || s.col != col || !s.moved && abs(x-s.from) < gtx.Dp(3) {
				continue
			}
			if !s.moved {
				s.moved, s.again = true, false
				t.hold(gtx, t.Place(col))
			}
			t.setWidth(t.widthID(col), gtx.Metric.PxToDp(s.width+x-s.from), true)
		default:
			s.on = false
			h.over = h.over && e.Kind != pointer.Cancel
		}
	}
}

// hold keeps the columns before place p as wide as they are drawn: one that
// grew would give up some of its width to the column being widened, and move
// the line away from the pointer.
func (t *Table) hold(gtx C, p int) {
	for q := 0; q < p && q+1 < len(t.edges); q++ {
		col := t.order[q]
		if _, set := t.widthOf(col); set || t.column(col).Tick || t.column(col).Grow == 0 {
			continue
		}
		t.setWidth(t.widthID(col), gtx.Metric.PxToDp(t.edges[q+1]-t.edges[q]), true)
	}
}

// lines draws the line at the end of each header, height tall, and takes the
// pointer on it.
func (s TableStyle) lines(gtx C, height int) {
	t, c := s.t, s.th.C
	for p, col := range t.order {
		if !t.resizes(p) {
			continue
		}
		x := t.edges[p+1] - t.scrollX
		if x <= 0 || x >= gtx.Constraints.Max.X {
			continue
		}
		h := t.header(col)
		r, tint := image.Rect(x-gtx.Dp(1), gtx.Dp(6), x, height-gtx.Dp(6)), c.Border
		if h.over || t.size.on && t.size.col == col {
			r, tint = image.Rect(x-gtx.Dp(2), 0, x+gtx.Dp(1), height), c.Accent
		}
		paint.FillShape(gtx.Ops, tint, clip.Rect(r).Op())
		area := clip.Rect{Min: image.Pt(x-gtx.Dp(5), 0), Max: image.Pt(x+gtx.Dp(4), height)}.Push(gtx.Ops)
		event.Op(gtx.Ops, &h.line)
		pointer.CursorColResize.Add(gtx.Ops)
		area.Pop()
	}
}
