package kit

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
)

// Cells is the state of small squares in lines, each pressed by itself: the days of a month, the
// ports on the front of a switch. They are one stop of the keyboard, and the arrows go inside.
type Cells struct {
	// Pointers, as a Choice's: the address of each is its tag.
	clicks []*widget.Clickable
	laid   int
}

// Cell is one of them. One that has nothing is a hole in the grid.
type Cell struct {
	Label string
	// Name is what it is called, when its label does not say it alone.
	Name string
	On   bool
	// Ringed is told apart without being chosen, as today is; Marked is another than it was;
	// Faint belongs beside the others.
	Ringed, Marked, Faint bool
}

func (c *Cells) click(i int) *widget.Clickable {
	for len(c.clicks) <= i {
		c.clicks = append(c.clicks, new(widget.Clickable))
	}
	return c.clicks[i]
}

// At is the clickable of cell i, for a test that presses it as a person does.
func (c *Cells) At(i int) *widget.Clickable { return c.click(i) }

// Update is the cell that was pressed since the last frame.
func (c *Cells) Update(gtx C) (at int, ok bool) {
	for i := range c.laid {
		if c.clicks[i].Clicked(gtx) {
			at, ok = i, true
		}
	}
	return at, ok
}

// CellsStyle draws them, across of them on a line.
type CellsStyle struct {
	th     *Theme
	c      *Cells
	cells  []Cell
	across int
	ticks  bool
	name   string
	High   unit.Dp
	Gap    unit.Dp
}

func (th *Theme) Cells(c *Cells, across int, cells []Cell) CellsStyle {
	return CellsStyle{th: th, c: c, cells: cells, across: across, High: 30, Gap: 3}
}

// Ticked has each of them on or off whatever the others are: ports, and not days. Those that are
// off have a ground of their own then.
func (s CellsStyle) Ticked() CellsStyle { s.ticks = true; return s }

// Called is what they are of, for a screen reader.
func (s CellsStyle) Called(name string) CellsStyle { s.name = name; return s }

func (s CellsStyle) Layout(gtx C) D {
	s.c.laid = len(s.cells)
	if len(s.cells) == 0 {
		return D{}
	}
	g := keyGroup{tags: make([]event.Tag, len(s.cells)), across: s.across}
	stop := -1
	for i, cell := range s.cells {
		g.tags[i] = s.c.click(i)
		if cell.On && stop < 0 {
			stop = i
		} else if cell.Ringed && stop < 0 {
			g.stop = i
		}
	}
	if stop >= 0 {
		g.stop = stop
	}
	s.th.keyboard.groups = append(s.th.keyboard.groups, g)
	return s.th.As(gtx, a11y.Said{Role: a11y.List, Key: s.c, Name: s.name}, s.laid)
}

func (s CellsStyle) laid(gtx C) D {
	gap := gtx.Dp(s.Gap)
	w, h := max(1, (gtx.Constraints.Max.X-gap*(s.across-1))/s.across), gtx.Dp(s.High)
	for i, cell := range s.cells {
		if cell == (Cell{}) {
			continue // the arrows step over what is not drawn
		}
		at := op.Offset(image.Pt(i%s.across*(w+gap), i/s.across*(h+gap))).Push(gtx.Ops)
		g := gtx
		g.Constraints = layout.Exact(image.Pt(w, h))
		click := s.c.click(i)
		s.th.saying(g, func() a11y.Said {
			said := a11y.Said{Role: a11y.Option, Key: click, Name: cell.Name, State: a11y.Selects | a11y.Selected.When(cell.On) | active(gtx.Focused(click))}
			if s.ticks {
				said.Role, said.State = a11y.Checkbox, a11y.Ticks|a11y.Ticked.When(cell.On)|active(gtx.Focused(click))
			}
			return said
		}, func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D { return s.cell(gtx, cell, click) })
		})
		at.Pop()
	}
	lines := (len(s.cells) + s.across - 1) / s.across
	return D{Size: image.Pt(gtx.Constraints.Max.X, lines*h+(lines-1)*gap)}
}

func (s CellsStyle) cell(gtx C, cell Cell, click *widget.Clickable) D {
	c, size := s.th.C, gtx.Constraints.Max
	r, radius, ink := image.Rectangle{Max: size}, gtx.Dp(5), c.Text
	switch {
	case cell.On:
		Fill(gtx, c.Fill, r, radius)
		ink = c.OnFill
	case s.ticks:
		Fill(gtx, c.Cell, r, radius)
	case cell.Faint:
		ink = c.Muted
	}
	if click.Hovered() {
		Fill(gtx, Wash(ink, 0.12), r, radius)
	}
	if cell.Ringed && !cell.On {
		Outline(gtx, c.Accent, r, radius, gtx.Dp(1))
	}
	if cell.Marked {
		Outline(gtx, c.Warn, r, radius, gtx.Dp(2))
	}
	if gtx.Focused(click) {
		FocusRing(gtx, s.th, size, radius)
	}
	layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return s.th.Label(13, ink, cell.Label).Layout(gtx)
	})
	pointer.CursorPointer.Add(gtx.Ops)
	return D{Size: size}
}
