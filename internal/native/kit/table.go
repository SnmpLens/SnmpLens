package kit

import (
	"image"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
)

// TableColumn is one column of a Table.
type TableColumn struct {
	Title string
	// Width is the narrowest the column is drawn; Grow is its share of the
	// width left over when the columns are narrower than the table. Wider
	// than the table, they scroll across.
	Width unit.Dp
	Grow  float32
	// End aligns the column's title right, over figures.
	End bool
	// Sort makes its header sort the table.
	Sort bool
}

// TableEventKind is what happened in a Table.
type TableEventKind int

const (
	TableClick  TableEventKind = iota // a row pressed: the selection changed
	TableDouble                       // pressed twice
	TableMenu                         // pressed with the secondary button: its cell's menu
	TableSorted                       // a header pressed: Table.Sort says how it sorts now
	TableKey                          // Return, Delete or Ctrl+C with the table focused
)

// TableEvent says what happened and where: Row is the index of the row in the
// order drawn, Col the column, -1 where neither applies.
type TableEvent struct {
	Kind TableEventKind
	Row  int
	Col  int
	Name key.Name
}

// TableSort is how a table is sorted: by which column, which way. It is the
// page that sorts its rows; the table says when the header asked.
type TableSort struct {
	On   bool
	Col  int
	Desc bool
}

// Table is the state of a table drawn for thousands of rows: only the rows on
// screen are laid out. What the rows are and what is drawn in a cell is the
// page's; the table keeps the selection by the rows' keys — so that it
// survives a sort — and says what was done to which row.
type Table struct {
	Sort TableSort

	list    widget.List
	rows    map[any]*tableRow
	laid    []laidRow
	headers []widget.Clickable
	// edges are where each column starts and the last ends, unscrolled.
	edges   []int
	scrollX int
	hscroll int // the tag the wheel's sideways moves are read on
	hbar    widget.Scrollbar
	// n and keyOf are the rows of the last frame.
	n     int
	keyOf func(int) any
	page  int // rows on screen, for Page Up and Page Down

	selected       map[any]bool
	cursor, anchor any
}

type tableRow struct {
	click widget.Clickable
	menu  int
}

type laidRow struct {
	key any
	i   int
}

func (t *Table) row(key any) *tableRow {
	if t.rows == nil {
		t.rows = map[any]*tableRow{}
	}
	r := t.rows[key]
	if r == nil {
		r = new(tableRow)
		t.rows[key] = r
	}
	return r
}

func (t *Table) header(i int) *widget.Clickable {
	for len(t.headers) <= i {
		t.headers = append(t.headers, widget.Clickable{})
	}
	return &t.headers[i]
}

// Selected says whether the row of that key is selected.
func (t *Table) Selected(key any) bool { return t.selected[key] }

// Selection is the selected rows' indices, in the order drawn.
func (t *Table) Selection() []int {
	var out []int
	if len(t.selected) == 0 || t.keyOf == nil {
		return out
	}
	for i := 0; i < t.n; i++ {
		if t.selected[t.keyOf(i)] {
			out = append(out, i)
		}
	}
	return out
}

// Cursor is the index of the row the keys move from, -1 for none.
func (t *Table) Cursor() int { return t.index(t.cursor) }

// Select makes the rows of these keys the selection, the first the cursor.
func (t *Table) Select(keys ...any) {
	t.selected = map[any]bool{}
	t.cursor, t.anchor = nil, nil
	for _, k := range keys {
		t.selected[k] = true
	}
	if len(keys) > 0 {
		t.cursor, t.anchor = keys[0], keys[0]
	}
}

// Forget drops the selection and what is kept of each row: for rows
// replaced whole.
func (t *Table) Forget() {
	t.rows, t.laid, t.selected = nil, nil, nil
	t.cursor, t.anchor = nil, nil
	t.list.Position = layout.Position{}
	t.scrollX = 0
}

// Focus gives the table the keys, as a press on a row does.
func (t *Table) Focus(gtx C) { gtx.Execute(key.FocusCmd{Tag: t}) }

// Show scrolls the list so that row i is on screen.
func (t *Table) Show(i int) {
	p := &t.list.Position
	switch {
	case i < p.First:
		t.list.ScrollTo(i)
	case p.Count > 1 && i >= p.First+p.Count-1:
		p.First, p.Offset = i-p.Count+2, 0
	}
}

func (t *Table) index(k any) int {
	if k == nil || t.keyOf == nil {
		return -1
	}
	for i := 0; i < t.n; i++ {
		if t.keyOf(i) == k {
			return i
		}
	}
	return -1
}

// pick changes the selection as a press with mods does on row i: alone, the
// row; with Ctrl, the row added or taken away; with Shift, the rows from the
// anchor to it.
func (t *Table) pick(i int, mods key.Modifiers) {
	if t.selected == nil {
		t.selected = map[any]bool{}
	}
	k := t.keyOf(i)
	switch {
	case mods.Contain(key.ModShift) && t.anchor != nil:
		a := t.index(t.anchor)
		if a < 0 {
			a = i
		}
		t.selected = map[any]bool{}
		for j := min(a, i); j <= max(a, i); j++ {
			t.selected[t.keyOf(j)] = true
		}
		t.cursor = k
		return
	case mods.Contain(key.ModShortcut):
		if t.selected[k] {
			delete(t.selected, k)
		} else {
			t.selected[k] = true
		}
	default:
		t.selected = map[any]bool{k: true}
	}
	t.cursor, t.anchor = k, k
}

// column is the column at x, in the row's coordinates.
func (t *Table) column(x int) int {
	x += t.scrollX
	for c := 0; c+1 < len(t.edges); c++ {
		if x < t.edges[c+1] {
			return c
		}
	}
	return len(t.edges) - 2
}

// Update reads what was done since the last frame.
func (t *Table) Update(gtx C) []TableEvent {
	var out []TableEvent
	for c := range t.headers {
		if t.headers[c].Clicked(gtx) {
			if t.Sort.On && t.Sort.Col == c {
				t.Sort.Desc = !t.Sort.Desc
			} else {
				t.Sort = TableSort{On: true, Col: c}
			}
			out = append(out, TableEvent{Kind: TableSorted, Row: -1, Col: c})
		}
	}
	for _, l := range t.laid {
		r := t.rows[l.key]
		if r == nil || l.i >= t.n {
			continue
		}
		for {
			c, ok := r.click.Update(gtx)
			if !ok {
				break
			}
			gtx.Execute(key.FocusCmd{Tag: t})
			col := 0
			if h := r.click.History(); len(h) > 0 {
				col = t.column(h[len(h)-1].Position.X)
			}
			kind := TableClick
			if c.NumClicks > 1 {
				kind = TableDouble
			} else {
				t.pick(l.i, c.Modifiers)
			}
			out = append(out, TableEvent{Kind: kind, Row: l.i, Col: col})
		}
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &r.menu, Kinds: pointer.Press})
			if !ok {
				break
			}
			e, ok := ev.(pointer.Event)
			if !ok || e.Buttons != pointer.ButtonSecondary {
				continue
			}
			gtx.Execute(key.FocusCmd{Tag: t})
			// A menu is about the selection, which takes the row first
			// when it is not in it.
			if !t.selected[l.key] {
				t.pick(l.i, 0)
			}
			out = append(out, TableEvent{Kind: TableMenu, Row: l.i, Col: t.column(int(e.Position.X))})
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &t.hscroll, Kinds: pointer.Scroll, ScrollX: pointer.ScrollRange{Min: -math.MaxInt32, Max: math.MaxInt32}})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			t.scrollX += int(e.Scroll.X)
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: t},
			key.Filter{Focus: t, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameHome, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameEnd, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NamePageUp, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NamePageDown, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameReturn},
			key.Filter{Focus: t, Name: key.NameEnter},
			key.Filter{Focus: t, Name: key.NameDeleteForward},
			key.Filter{Focus: t, Required: key.ModShortcut, Name: "A"},
			key.Filter{Focus: t, Required: key.ModShortcut, Name: "C"},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press || t.n == 0 || t.keyOf == nil {
			continue
		}
		switch e.Name {
		case key.NameReturn, key.NameEnter, key.NameDeleteForward, "C":
			out = append(out, TableEvent{Kind: TableKey, Row: t.Cursor(), Col: -1, Name: e.Name})
		case "A":
			t.selected = map[any]bool{}
			for i := 0; i < t.n; i++ {
				t.selected[t.keyOf(i)] = true
			}
		default:
			t.move(e.Name, e.Modifiers)
		}
	}
	return out
}

// move moves the cursor as a key does, the selection with it.
func (t *Table) move(name key.Name, mods key.Modifiers) {
	i := t.Cursor()
	page := max(1, t.page-1)
	switch name {
	case key.NameUpArrow:
		i--
	case key.NameDownArrow:
		i++
	case key.NameHome:
		i = 0
	case key.NameEnd:
		i = t.n - 1
	case key.NamePageUp:
		i -= page
	case key.NamePageDown:
		i += page
	}
	if t.Cursor() < 0 && name != key.NameEnd {
		i = 0
	}
	i = max(0, min(t.n-1, i))
	t.pick(i, mods&key.ModShift)
	t.Show(i)
}

// TableStyle draws a Table.
type TableStyle struct {
	th      *Theme
	t       *Table
	Columns []TableColumn
}

func (th *Theme) Table(t *Table, columns []TableColumn) TableStyle {
	return TableStyle{th: th, t: t, Columns: columns}
}

// Layout draws n rows, under the headers: key says what row i is, the same
// across frames, and cell draws row i's cell in column c.
func (s TableStyle) Layout(gtx C, n int, keyOf func(int) any, cell func(gtx C, row, col int) D) D {
	t, c := s.t, s.th.C
	t.n, t.keyOf = n, keyOf
	t.laid = t.laid[:0]
	t.list.Axis = layout.Vertical
	width := gtx.Constraints.Max.X
	s.place(gtx, width)
	content := t.edges[len(t.edges)-1]
	// The scrollbar's drag, a fraction of the whole width.
	t.scrollX += int(t.hbar.ScrollDistance() * float32(content))
	t.scrollX = max(0, min(t.scrollX, content-width))
	gtx.Constraints.Min = gtx.Constraints.Max

	// The whole area is the table's, so that it can take the focus and the
	// wheel's sideways moves.
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, t)
	event.Op(gtx.Ops, &t.hscroll)
	area.Pop()
	if gtx.Focused(t) {
		defer func() { FocusRing(gtx, s.th, gtx.Constraints.Max, gtx.Dp(4)) }()
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(s.headers),
		layout.Flexed(1, func(gtx C) D {
			dims := material.List(s.th.mat, &t.list).Layout(gtx, n, func(gtx C, i int) D {
				return s.row(gtx, i, keyOf(i), cell)
			})
			t.page = t.list.Position.Count
			// What is kept of the rows scrolled past goes, now and then.
			if len(t.rows) > 4*len(t.laid)+256 {
				kept := make(map[any]*tableRow, len(t.laid))
				for _, l := range t.laid {
					kept[l.key] = t.rows[l.key]
				}
				t.rows = kept
			}
			return dims
		}),
		layout.Rigid(func(gtx C) D {
			if content <= width {
				return D{}
			}
			start := float32(t.scrollX) / float32(content)
			end := float32(t.scrollX+width) / float32(content)
			sb := material.Scrollbar(s.th.mat, &t.hbar)
			sb.Indicator.Color, sb.Indicator.HoverColor = c.Border, c.BorderHover
			return sb.Layout(gtx, layout.Horizontal, start, end)
		}),
	)
}

// place works out where each column starts: at its width, the width left
// shared by the columns that grow.
func (s TableStyle) place(gtx C, width int) {
	t := s.t
	t.edges = append(t.edges[:0], 0)
	total, grow := 0, float32(0)
	for _, col := range s.Columns {
		total += gtx.Dp(col.Width)
		grow += col.Grow
	}
	spare := max(0, width-total)
	x, given := 0, 0
	for i, col := range s.Columns {
		w := gtx.Dp(col.Width)
		if grow > 0 && spare > 0 {
			extra := int(float32(spare) * col.Grow / grow)
			if i == len(s.Columns)-1 {
				extra = spare - given
			}
			given += extra
			w += extra
		}
		x += w
		t.edges = append(t.edges, x)
	}
	if grow == 0 && x < width {
		t.edges[len(t.edges)-1] = width
	}
}

func (s TableStyle) headers(gtx C) D {
	t, c := s.t, s.th.C
	size := unit.Sp(s.th.TextSize - 2)
	width := gtx.Constraints.Max.X
	// The headers are as tall as the tallest of them.
	height := 0
	calls := make([]op.CallOp, len(s.Columns))
	for i, col := range s.Columns {
		w := t.edges[i+1] - t.edges[i]
		g := gtx
		g.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y)}
		title := func(gtx C) D {
			return layout.Inset{Left: 8, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				align := text.Start
				if col.End {
					align = text.End
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, s.th.Label(size, c.TextLight, col.Title).Bold().Aligned(align).Layout),
					layout.Rigid(func(gtx C) D {
						if !t.Sort.On || t.Sort.Col != i {
							return D{}
						}
						glyph := "chevron-up"
						if t.Sort.Desc {
							glyph = "chevron-down"
						}
						return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 12, c.Accent) })
					}),
				)
			})
		}
		m := op.Record(gtx.Ops)
		var dims D
		if col.Sort {
			dims = t.header(i).Layout(g, func(gtx C) D {
				d := title(gtx)
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			})
		} else {
			// A header that sorts nothing takes no click.
			dims = title(g)
		}
		calls[i] = m.Stop()
		height = max(height, dims.Size.Y)
	}
	whole := image.Pt(width, height+gtx.Dp(1))
	defer clip.Rect{Max: whole}.Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: whole}.Op())
	for i := range s.Columns {
		st := op.Offset(image.Pt(t.edges[i]-t.scrollX, 0)).Push(gtx.Ops)
		calls[i].Add(gtx.Ops)
		st.Pop()
	}
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, height), Max: whole}.Op())
	return D{Size: whole}
}

func (s TableStyle) row(gtx C, i int, k any, cell func(gtx C, row, col int) D) D {
	t, c := s.t, s.th.C
	st := t.row(k)
	t.laid = append(t.laid, laidRow{key: k, i: i})
	width := gtx.Constraints.Max.X
	return st.click.Layout(gtx, func(gtx C) D {
		height := 0
		calls := make([]op.CallOp, len(s.Columns))
		for col := range s.Columns {
			w := t.edges[col+1] - t.edges[col]
			g := gtx
			g.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y)}
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 8, Right: 8, Top: 5, Bottom: 5}.Layout(g, func(gtx C) D {
				return cell(gtx, i, col)
			})
			calls[col] = m.Stop()
			height = max(height, dims.Size.Y)
		}
		size := image.Pt(width, height+gtx.Dp(1))
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		switch {
		case t.selected[k]:
			paint.FillShape(gtx.Ops, Wash(c.Accent, 0.16), clip.Rect{Max: size}.Op())
			paint.FillShape(gtx.Ops, c.Accent, clip.Rect{Max: image.Pt(gtx.Dp(2), height)}.Op())
		case st.click.Hovered():
			paint.FillShape(gtx.Ops, c.Hover(), clip.Rect{Max: size}.Op())
		}
		for col := range s.Columns {
			x := t.edges[col] - t.scrollX
			w := t.edges[col+1] - t.edges[col]
			if x >= width || x+w <= 0 {
				continue
			}
			cl := clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+w, height)}.Push(gtx.Ops)
			off := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
			calls[col].Add(gtx.Ops)
			off.Pop()
			cl.Pop()
		}
		paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, height), Max: size}.Op())
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &st.menu)
		area.Pop()
		return D{Size: size}
	})
}
