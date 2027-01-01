package kit

import (
	"image"
	"image/color"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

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

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
)

// TableColumn is one column of a Table.
type TableColumn struct {
	Title string
	// ID is what the width a person gave the column is kept under; empty, its
	// title is.
	ID string
	// Width is the narrowest the column is drawn; Grow is its share of the
	// width left over when the columns are narrower than the table. Wider
	// than the table, they scroll across.
	Width unit.Dp
	Grow  float32
	// End aligns the column right, its title and its figures; a transposed
	// table, whose columns are rows, keeps them left.
	End bool
	// Mono draws the column's text in the monospace: an OID, a value.
	Mono bool
	// NoSort keeps its header from sorting the table.
	NoSort bool
	// Tick makes it the column of boxes that chooses several rows: a press on
	// one ticks its row, on the header's every row shown. It stays where it is,
	// and is left out of a copy.
	Tick bool
}

// TableModel is what a Table shows: Rows rows of Columns, row i known as
// Key(i) across frames, and the text of each cell, which is what the search
// finds, the sort orders and a copy writes.
type TableModel struct {
	Columns []TableColumn
	Rows    int
	// Version is changed by the page whenever what the rows hold changes
	// without their number changing: the rows shown are found and sorted
	// again then, and only then.
	Version int
	Key     func(row int) any
	Text    func(row, col int) string
	// SortKey, when set, is what a column is sorted by where it is not its
	// text: a raw number shown with separators, a duration.
	SortKey func(row, col int) string
	// Blank, when set, says which cells say nothing: their rows are last whichever way
	// the column is sorted.
	Blank func(row, col int) bool
	// Cell draws a cell; nil draws its text.
	Cell func(gtx C, row, col int) D
	// Also, when set, is text of a row that no cell shows and the search
	// finds all the same: a full OID, the raw value behind a formatted one.
	Also func(row int) []string
	// Tint, when set, washes a row in a colour of its own: what a
	// comparison found in it. Selected or hovered, the row says so over it.
	Tint func(row int) (color.NRGBA, bool)
	// Across, when set, says which rows are drawn across the whole table, by
	// Heading, rather than a cell a column: the title of those that follow, up to
	// the next one. Such a row stays where it is when the others are sorted, each
	// lot apart, and goes when the search keeps none of its own; it is never
	// selected, ticked nor copied, and pressed it says so and nothing more. Not for
	// a transposed table.
	Across  func(row int) bool
	Heading func(gtx C, row int) D
	// Open, when set, says of a row across that pressing it opens or closes what
	// follows it, and whether it is open: the arrows stop on it then, where Return
	// presses it, and Left and Right close and open it.
	Open func(row int) (open, folds bool)
	// Titled, when set, has the columns' titles drawn under that row across, and not
	// over the whole table: where only what follows it has columns.
	Titled func(row int) bool
}

// TableEventKind is what happened in a Table.
type TableEventKind int

const (
	TableClick      TableEventKind = iota // a row pressed: the selection changed
	TableDouble                           // pressed twice
	TableMenu                             // pressed with the secondary button: its cell's menu
	TableSorted                           // a header pressed: Table.Sort says how it sorts now
	TableMoved                            // a column dragged to another place
	TableHeaderMenu                       // a header pressed with the secondary button: its menu
	TableKey                              // Return, Delete or Ctrl+C with the table focused
)

// TableEvent says what happened and where: Row is the row of the model, Col
// the column of the model, -1 where neither applies.
type TableEvent struct {
	Kind TableEventKind
	Row  int
	Col  int
	Name key.Name
}

// TableSort is how a table is sorted: by which column of the model, which
// way.
type TableSort struct {
	On   bool
	Col  int
	Desc bool
}

// Table is the state of a table of data drawn for thousands of rows: only
// what is on screen is laid out. It finds what its search asks for, sorts by
// a header, keeps the columns in the order they were dragged into and as wide as
// they were made, and is drawn transposed — one row per column, one column per row — for a table of
// many columns and few rows. The selection is kept by the rows' keys, so that
// it survives a sort or a search; what is done to which row is said in the
// model's own numbering.
type Table struct {
	Sort       TableSort
	Transposed bool
	// Search is what the search field holds: a regular expression, or the
	// words as typed when it is not one, as the webview reads its filter.
	Search widget.Editor

	used time.Time // by a key
	th   *Theme    // of the last frame
	// cell is the cell of the cursor's line that Left and Right went to, counted from 1,
	// for a screen reader: 0 is the line whole.
	cell  int
	cols  []TableColumn
	order []int
	view  []int
	made  viewOf
	keyOf func(int) any
	// across is the model's: which rows are drawn across.
	across func(int) bool
	open   func(int) (open, folds bool)

	list    widget.List
	rows    map[any]*tableRow
	laid    []laidRow
	headers map[int]*tableHeader
	clear   widget.Clickable
	// edges are where each column shown starts and the last ends,
	// unscrolled; transposed, head is the width of the first column, the
	// columns' titles, and entry that of each row of the model.
	edges   []int
	head    int
	entry   int
	scrollX int
	width   int
	hscroll int // the tag the wheel's sideways moves are read on
	hbar    widget.Scrollbar
	page    int // lines on screen, for Page Up and Page Down

	// widths is the width given to each column by the line at the end of its
	// header, by the column's ID; size is the one being set (tablewidth.go).
	widths map[string]unit.Dp
	size   resizing
	// read says that the page has read this frame's events itself.
	read bool
	// follow keeps the end in view.
	follow bool

	drag struct {
		on     bool
		col    int // the column of the model dragged
		from   int // where it was pressed, in the table
		x      int // where it is now
		moving bool
	}

	selected map[any]bool
	// ticked says that the rows selected were chosen by their boxes, or with
	// Ctrl or Shift, and not merely the one a press opened: a press on a box
	// then starts from nothing, and does not take the row that was open along.
	ticked         bool
	cursor, anchor any
	lastClick      int // the entry a transposed line was last pressed on
}

type viewOf struct {
	rows, version int
	query         string
	sort          TableSort
	made          bool
}

type tableRow struct {
	click widget.Clickable
	menu  int
}

type tableHeader struct {
	click widget.Clickable
	drag  int
	// line is the tag of the line at the header's end, and over whether the
	// pointer is on it.
	line int
	over bool
}

// laidRow is a line of the screen: a row of the model shown at place i, or
// transposed, column i of the model.
type laidRow struct {
	key any
	i   int
}

// columnLine keys the lines of a transposed table, apart from the rows'.
type columnLine int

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

func (t *Table) header(col int) *tableHeader {
	if t.headers == nil {
		t.headers = map[int]*tableHeader{}
	}
	h := t.headers[col]
	if h == nil {
		h = new(tableHeader)
		t.headers[col] = h
	}
	return h
}

// Follow keeps the newest rows in view as they are added at the end, unless
// the list was scrolled away from them: a log, a ping.
func (t *Table) Follow(on bool) { t.follow = on }

// keepEnd holds the list to its end once its rows are more than the height there is: a list
// that is held to it while they all fit has the first of them hang from the bottom. It is
// told by the rows laid out last.
func (t *Table) keepEnd(height int) {
	full := t.follow && t.list.Position.Length > height
	if full && !t.list.ScrollToEnd {
		t.list.Position.BeforeEnd = false
	}
	t.list.ScrollToEnd = full
}

// Order is the columns of the model in the order they are shown.
func (t *Table) Order() []int { return slices.Clone(t.order) }

// SetOrder shows the columns in this order: what a page kept of a previous
// one. An order that is not one of every column is ignored.
func (t *Table) SetOrder(order []int) {
	o := slices.Clone(order)
	slices.Sort(o)
	for i, c := range o {
		if c != i {
			return
		}
	}
	t.order = slices.Clone(order)
}

// MoveColumn moves column col of the model to place to among those shown,
// as dragging its header does.
func (t *Table) MoveColumn(col, to int) {
	from := slices.Index(t.order, col)
	if from < 0 || to < 0 || to >= len(t.order) || from == to {
		return
	}
	t.order = slices.Delete(t.order, from, from+1)
	t.order = slices.Insert(t.order, to, col)
}

// Place is where column col of the model is shown, from 0.
func (t *Table) Place(col int) int { return slices.Index(t.order, col) }

// ResetColumns shows the columns in the model's order again, each as wide as
// the model says.
func (t *Table) ResetColumns() {
	t.widths = nil
	for i := range t.order {
		t.order[i] = i
	}
}

// Rows are the rows shown, in the order shown; nil before the table is
// first drawn.
func (t *Table) Rows() []int { return slices.Clone(t.view) }

// Shown is how many rows the search keeps.
func (t *Table) Shown() int { return len(t.view) }

// Selected says whether the row of that key is selected.
func (t *Table) Selected(key any) bool { return t.selected[key] }

// Selection is the rows of the model selected, in the order shown.
func (t *Table) Selection() []int {
	var out []int
	if len(t.selected) == 0 || t.keyOf == nil {
		return out
	}
	for _, r := range t.view {
		if t.selected[t.keyOf(r)] {
			out = append(out, r)
		}
	}
	return out
}

// Cursor is the row of the model the keys move from, -1 for none.
func (t *Table) Cursor() int {
	if p := t.place(t.cursor); p >= 0 && !t.apart(p) {
		return t.view[p]
	}
	return -1
}

// Ticked says whether the row of that key is chosen by its box.
func (t *Table) Ticked(key any) bool { return t.ticked && t.selected[key] }

// Ticks is how many rows are ticked, whether the search shows them or not.
func (t *Table) Ticks() int {
	if !t.ticked {
		return 0
	}
	return len(t.selected)
}

// Tick ticks the rows of these keys, beside those that are.
func (t *Table) Tick(keys ...any) {
	if !t.ticked || t.selected == nil {
		t.selected = map[any]bool{}
	}
	for _, k := range keys {
		t.selected[k], t.ticked = true, true
	}
}

// Untick takes rows out of those ticked. The last one taken out stays the one
// pressed, so that a row is always open.
func (t *Table) Untick(keys ...any) {
	if !t.ticked {
		return
	}
	for _, k := range keys {
		delete(t.selected, k)
	}
	if len(t.selected) == 0 {
		t.Release()
	}
}

// Release unticks every row; the cursor's stays the one pressed.
func (t *Table) Release() {
	t.ticked, t.selected = false, map[any]bool{}
	if t.cursor != nil {
		t.selected[t.cursor] = true
	}
}

// apart says that what is shown at p is drawn across the table, and is no row to
// choose.
func (t *Table) apart(p int) bool { return t.across != nil && t.across(t.view[p]) }

// folds says whether the row shown at p is one across that opens and closes, and how it is.
func (t *Table) folds(p int) (open, folds bool) {
	if t.open == nil || !t.apart(p) {
		return false, false
	}
	return t.open(t.view[p])
}

// stops says whether the arrows stop on the row shown at p.
func (t *Table) stops(p int) bool {
	_, folds := t.folds(p)
	return folds || !t.apart(p)
}

// ticks says whether the table has a column of boxes.
func (t *Table) ticks() bool {
	return slices.ContainsFunc(t.cols, func(c TableColumn) bool { return c.Tick })
}

// tick is a press on the box of the row shown at p: with Shift, every row from
// the last one ticked to it.
func (t *Table) tick(p int, mods key.Modifiers) {
	k := t.keyOf(t.view[p])
	from := t.place(t.anchor)
	switch {
	case mods.Contain(key.ModShift) && t.ticked && from >= 0:
		for j := min(from, p); j <= max(from, p); j++ {
			if !t.apart(j) {
				t.selected[t.keyOf(t.view[j])] = true
			}
		}
		t.cursor = k
		return
	case t.Ticked(k):
		t.cursor, t.anchor = k, k
		t.Untick(k)
	default:
		t.Tick(k)
	}
	t.cursor, t.anchor = k, k
}

// allTicked is what the header's box says of the rows shown.
func (t *Table) allTicked() boxState {
	n, all := 0, 0
	for p, r := range t.view {
		if t.apart(p) {
			continue
		}
		all++
		if t.Ticked(t.keyOf(r)) {
			n++
		}
	}
	switch {
	case n == 0:
		return boxEmpty
	case n == all:
		return boxTicked
	}
	return boxSome
}

// tickAll ticks every row shown, or unticks them when they all are.
func (t *Table) tickAll() {
	keys := make([]any, 0, len(t.view))
	for p, r := range t.view {
		if !t.apart(p) {
			keys = append(keys, t.keyOf(r))
		}
	}
	if t.allTicked() == boxTicked {
		t.Untick(keys...)
		return
	}
	t.Tick(keys...)
}

// Select makes the rows of these keys the selection, the first the cursor.
func (t *Table) Select(keys ...any) {
	t.selected, t.ticked = map[any]bool{}, false
	t.cursor, t.anchor = nil, nil
	for _, k := range keys {
		t.selected[k] = true
	}
	if len(keys) > 0 {
		t.cursor, t.anchor = keys[0], keys[0]
	}
}

// Forget drops the selection and what is kept of each row: for rows
// replaced whole. The sort, the search, the order of the columns and the
// transposition stay.
func (t *Table) Forget() {
	t.rows, t.laid, t.selected, t.ticked = nil, nil, nil, false
	t.cursor, t.anchor = nil, nil
	t.list.Position = layout.Position{}
	t.scrollX = 0
	t.made = viewOf{}
}

// GoTo puts the keys on the row of that key, and chooses nothing.
func (t *Table) GoTo(key any) { t.cursor = key }

// Focus gives the table the keys, as a press on a row does.
func (t *Table) Focus(gtx C) { gtx.Execute(key.FocusCmd{Tag: t}) }

// Show scrolls so that the row shown at place p is on screen.
func (t *Table) Show(p int) {
	if t.Transposed {
		x := p * t.entry
		switch {
		case x < t.scrollX:
			t.scrollX = x
		case x+t.entry > t.scrollX+t.width-t.head:
			t.scrollX = x + t.entry - (t.width - t.head)
		}
		return
	}
	pos := &t.list.Position
	switch {
	case p < pos.First:
		t.list.ScrollTo(p)
	case pos.Count > 1 && p >= pos.First+pos.Count-1:
		pos.First, pos.Offset = p-pos.Count+2, 0
	}
}

// place is where the row of key k is among those shown, -1 when it is not.
func (t *Table) place(k any) int {
	if k == nil || t.keyOf == nil {
		return -1
	}
	for p, r := range t.view {
		if t.keyOf(r) == k {
			return p
		}
	}
	return -1
}

// pick changes the selection as a press with mods does on the row shown at
// p: alone, the row; with Ctrl, the row added or taken away; with Shift, the
// rows from the anchor to it.
func (t *Table) pick(p int, mods key.Modifiers) {
	if t.selected == nil {
		t.selected = map[any]bool{}
	}
	k := t.keyOf(t.view[p])
	switch {
	case t.apart(p): // gone to, and chosen by nobody
		if t.cursor = k; !t.ticked {
			t.selected = map[any]bool{}
		}
		return
	case mods.Contain(key.ModShift) && t.anchor != nil:
		a := t.place(t.anchor)
		if a < 0 {
			a = p
		}
		t.selected = map[any]bool{}
		for j := min(a, p); j <= max(a, p); j++ {
			if !t.apart(j) {
				t.selected[t.keyOf(t.view[j])] = true
			}
		}
		t.cursor, t.ticked = k, t.ticks() && len(t.selected) > 1
		return
	case mods.Contain(key.ModShortcut):
		if t.selected[k] {
			delete(t.selected, k)
		} else {
			t.selected[k] = true
		}
		t.ticked = t.ticks()
		if t.ticked && len(t.selected) == 0 {
			t.selected[k], t.ticked = true, false
		}
	default:
		t.selected, t.ticked = map[any]bool{k: true}, false
	}
	t.cursor, t.anchor = k, k
}

// at is what is under x, in a line's coordinates: a column of the model, or
// transposed, the place of an entry; -1 for nothing.
func (t *Table) at(x int) int {
	if t.Transposed {
		x -= t.head
		if x < 0 || t.entry == 0 {
			return -1
		}
		p := (x + t.scrollX) / t.entry
		if p >= len(t.view) {
			return -1
		}
		return p
	}
	x += t.scrollX
	for c := 0; c+1 < len(t.edges) && c < len(t.order); c++ {
		if x < t.edges[c+1] {
			return t.order[c]
		}
	}
	if len(t.order) == 0 {
		return -1
	}
	return t.order[len(t.order)-1]
}

// Update reads what was done since the last frame. A page that has nothing to
// do about it need not call it: the table reads it when it is drawn.
func (t *Table) Update(gtx C) []TableEvent {
	t.read = true
	var out []TableEvent
	for col, h := range t.headers {
		t.updateWidth(gtx, col, h)
		if t.column(col).Tick {
			if h.click.Clicked(gtx) && len(t.view) > 0 {
				gtx.Execute(key.FocusCmd{Tag: t})
				t.tickAll()
				out = append(out, TableEvent{Kind: TableClick, Row: -1, Col: col})
			}
			continue
		}
		moved := false
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &h.drag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
			if !ok {
				break
			}
			e, ok := ev.(pointer.Event)
			if !ok {
				continue
			}
			x := t.headerX(col) + int(e.Position.X)
			switch e.Kind {
			case pointer.Press:
				if e.Buttons == pointer.ButtonSecondary {
					gtx.Execute(key.FocusCmd{Tag: t})
					out = append(out, TableEvent{Kind: TableHeaderMenu, Row: -1, Col: col})
					continue
				}
				if !t.Transposed {
					t.drag.on, t.drag.col, t.drag.from, t.drag.x, t.drag.moving = true, col, x, x, false
				}
			case pointer.Drag:
				if t.drag.on && t.drag.col == col {
					t.drag.x = x
					t.drag.moving = t.drag.moving || abs(x-t.drag.from) > gtx.Dp(6)
				}
			case pointer.Release:
				if t.drag.on && t.drag.col == col && t.drag.moving {
					moved = true
					if to := t.dropAt(x); to >= 0 && to != t.Place(col) {
						t.MoveColumn(col, to)
						out = append(out, TableEvent{Kind: TableMoved, Row: -1, Col: col})
					}
				}
				t.drag.on = false
			default:
				t.drag.on = false
			}
		}
		if h.click.Clicked(gtx) && !moved && !t.column(col).NoSort {
			if t.Sort.On && t.Sort.Col == col {
				t.Sort.Desc = !t.Sort.Desc
			} else {
				t.Sort = TableSort{On: true, Col: col}
			}
			out = append(out, TableEvent{Kind: TableSorted, Row: -1, Col: col})
		}
	}
	for _, l := range t.laid {
		r := t.rows[l.key]
		if r == nil {
			continue
		}
		for {
			c, ok := r.click.Update(gtx)
			if !ok {
				break
			}
			gtx.Execute(key.FocusCmd{Tag: t})
			x := -1
			if h := r.click.History(); len(h) > 0 {
				x = h[len(h)-1].Position.X
			}
			p, col := l.i, -1
			if t.Transposed {
				p, col = t.at(x), l.i
			} else if x >= 0 {
				col = t.at(x)
			}
			if p < 0 || p >= len(t.view) {
				continue
			}
			if t.apart(p) {
				out = append(out, TableEvent{Kind: TableClick, Row: t.view[p], Col: -1})
				continue
			}
			kind := TableClick
			if t.column(col).Tick && !t.Transposed {
				// Two boxes pressed quickly are two boxes, not a double press.
				t.tick(p, c.Modifiers)
			} else if c.NumClicks > 1 && (!t.Transposed || p == t.lastClick) {
				kind = TableDouble
			} else {
				t.pick(p, c.Modifiers)
			}
			t.lastClick = p
			out = append(out, TableEvent{Kind: kind, Row: t.view[p], Col: col})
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
			p, col := l.i, t.at(int(e.Position.X))
			if t.Transposed {
				p, col = col, l.i
			}
			if p < 0 || p >= len(t.view) || t.apart(p) {
				continue
			}
			// A menu is about the selection, which takes the row first
			// when it is not in it.
			if !t.selected[t.keyOf(t.view[p])] {
				t.pick(p, 0)
			}
			out = append(out, TableEvent{Kind: TableMenu, Row: t.view[p], Col: col})
		}
	}
	if t.clear.Clicked(gtx) {
		t.Search.SetText("")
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
	// From what the lines are searched by to the lines, as in a list of suggestions.
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &t.Search, Name: key.NameDownArrow})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && len(t.view) > 0 && t.keyOf != nil {
			gtx.Execute(key.FocusCmd{Tag: t})
			if t.place(t.cursor) < 0 {
				t.move(key.NameHome, 0)
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: t},
			key.Filter{Focus: t, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameDownArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameLeftArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameRightArrow, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameHome, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameEnd, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NamePageUp, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NamePageDown, Optional: key.ModShift},
			key.Filter{Focus: t, Name: key.NameReturn},
			key.Filter{Focus: t, Name: key.NameEnter},
			key.Filter{Focus: t, Name: key.NameDeleteForward},
			key.Filter{Focus: t, Required: key.ModShortcut, Name: "A"},
			key.Filter{Focus: t, Required: key.ModShortcut, Name: "C"},
			key.Filter{Focus: t, Name: key.NameSpace},
			menuKey(t),
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if ok {
			t.used = gtx.Now
		}
		if !ok || e.State != key.Press || len(t.view) == 0 || t.keyOf == nil {
			continue
		}
		if p := t.place(t.cursor); p >= 0 && t.apart(p) {
			open, folds := t.folds(p)
			switch e.Name {
			case key.NameReturn, key.NameEnter, key.NameSpace, key.NameLeftArrow, key.NameRightArrow:
				if folds && !(e.Name == key.NameLeftArrow && !open) && !(e.Name == key.NameRightArrow && open) {
					out = append(out, TableEvent{Kind: TableClick, Row: t.view[p], Col: -1})
				}
				continue
			case key.NameF10, key.NameDeleteForward:
				continue
			}
		}
		switch e.Name {
		case key.NameF10:
			if p := t.place(t.cursor); p >= 0 {
				t.th.pressUnder(gtx, &t.row(t.cursor).click)
				out = append(out, TableEvent{Kind: TableMenu, Row: t.view[p], Col: t.about()})
			}
		case key.NameReturn, key.NameEnter, key.NameDeleteForward, "C":
			out = append(out, TableEvent{Kind: TableKey, Row: t.Cursor(), Col: -1, Name: e.Name})
		case key.NameSpace:
			if p := t.place(t.cursor); p >= 0 && t.ticks() {
				t.tick(p, 0)
				out = append(out, TableEvent{Kind: TableClick, Row: t.view[p], Col: -1})
			}
		case "A":
			t.selected, t.ticked = map[any]bool{}, t.ticks()
			for p, r := range t.view {
				if !t.apart(p) {
					t.selected[t.keyOf(r)] = true
				}
			}
		case key.NameLeftArrow, key.NameRightArrow:
			if t.Transposed || !t.th.Hears() {
				t.move(e.Name, e.Modifiers)
			} else {
				t.sideways(e.Name)
			}
		default:
			t.move(e.Name, e.Modifiers)
		}
	}
	return out
}

func (t *Table) column(col int) TableColumn {
	if col >= 0 && col < len(t.cols) {
		return t.cols[col]
	}
	return TableColumn{}
}

// headerX is where the header of column col starts, in the table, scrolled.
func (t *Table) headerX(col int) int {
	p := t.Place(col)
	if t.Transposed || p < 0 || p >= len(t.edges) {
		return 0
	}
	return t.edges[p] - t.scrollX
}

// dropAt is the place a column dropped at x, in the table, goes to: before
// the first column whose middle is to the right of x, or last.
func (t *Table) dropAt(x int) int {
	x += t.scrollX
	from := t.Place(t.drag.col)
	for p := 0; p+1 < len(t.edges); p++ {
		if t.column(t.order[p]).Tick {
			continue // the boxes stay first
		}
		if x < (t.edges[p]+t.edges[p+1])/2 {
			if from >= 0 && from < p {
				return p - 1
			}
			return p
		}
	}
	return len(t.order) - 1
}

// move moves the cursor as a key does, the selection with it: the arrows of
// either way step through the rows, which run across a transposed table.
func (t *Table) move(name key.Name, mods key.Modifiers) {
	p := t.place(t.cursor)
	page, step := max(1, t.page-1), 1
	switch name {
	case key.NameUpArrow, key.NameLeftArrow:
		p, step = p-1, -1
	case key.NameDownArrow, key.NameRightArrow:
		p++
	case key.NameHome:
		p = 0
	case key.NameEnd:
		p, step = len(t.view)-1, -1
	case key.NamePageUp:
		p, step = p-page, -1
	case key.NamePageDown:
		p += page
	}
	if t.place(t.cursor) < 0 && name != key.NameEnd {
		p, step = 0, 1
	}
	p = t.beside(max(0, min(len(t.view)-1, p)), step)
	if p < 0 {
		return
	}
	t.pick(p, mods&key.ModShift)
	t.Show(p)
	if p > 0 && t.apart(p-1) {
		t.Show(p - 1) // with its title
	}
}

// sideways goes from cell to cell of the cursor's line, and back to the line whole.
func (t *Table) sideways(name key.Name) {
	if t.place(t.cursor) < 0 {
		t.move(key.NameHome, 0)
		return
	}
	step := 1
	if name == key.NameLeftArrow {
		step = -1
	}
	// The boxes are stepped over: the line says whether it is ticked, and Space ticks it.
	for to := t.cell + step; to >= 0 && to <= len(t.order); to += step {
		if to == 0 || !t.column(t.order[to-1]).Tick {
			t.cell = to
			break
		}
	}
	if t.cell == 0 || t.cell >= len(t.edges) {
		return
	}
	// A cell that is read is on screen, for whoever looks over their shoulder.
	from, to := t.edges[t.cell-1], t.edges[t.cell]
	t.scrollX = max(min(t.scrollX, from), to-t.width)
}

// about is the column a menu opened from the keyboard is about.
func (t *Table) about() int {
	if t.cell > 0 && t.cell <= len(t.order) {
		return t.order[t.cell-1]
	}
	for _, col := range t.order {
		if !t.column(col).Tick {
			return col
		}
	}
	return 0
}

// beside is the row that may be chosen the nearest to p, first the way step goes; -1
// when there is none.
func (t *Table) beside(p, step int) int {
	for _, way := range []int{step, -step} {
		for q := p; q >= 0 && q < len(t.view); q += way {
			if t.stops(q) {
				return q
			}
		}
	}
	return -1
}

// matcher is how the webview reads its filter: a regular expression without
// regard to case, or the words as typed when they are not one; nil for
// nothing typed.
func matcher(query string) func(string) bool {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if re, err := regexp.Compile("(?i)" + q); err == nil {
		return re.MatchString
	}
	lower := strings.ToLower(q)
	return func(s string) bool { return strings.Contains(strings.ToLower(s), lower) }
}

// refresh finds the rows the search keeps and sorts them, when what they
// were made from changed.
func (t *Table) refresh(m TableModel) {
	now := viewOf{rows: m.Rows, version: m.Version, query: t.Search.Text(), sort: t.Sort, made: true}
	if now == t.made {
		return
	}
	t.made = now
	t.view = t.view[:0]
	match := matcher(now.query)
	title := -1 // the row across whose own have not been found yet
	for r := 0; r < m.Rows; r++ {
		if match != nil && m.Across != nil && m.Across(r) {
			title = r
			continue
		}
		if match == nil || t.matches(m, r, match) {
			if title >= 0 {
				t.view, title = append(t.view, title), -1
			}
			t.view = append(t.view, r)
		}
	}
	if !t.Sort.On || t.Sort.Col < 0 || t.Sort.Col >= len(m.Columns) {
		return
	}
	col, desc := t.Sort.Col, t.Sort.Desc
	sortKey := m.Text
	if m.SortKey != nil {
		sortKey = m.SortKey
	}
	keys, blank := make(map[int]string, len(t.view)), map[int]bool{}
	for _, r := range t.view {
		if keys[r] = sortKey(r, col); m.Blank != nil && m.Blank(r, col) {
			blank[r] = true
		}
	}
	for _, lot := range t.lots() {
		slices.SortStableFunc(lot, func(a, b int) int {
			if blank[a] || blank[b] {
				return cmpInt(btoi(blank[a]), btoi(blank[b]))
			}
			c := NaturalCompare(keys[a], keys[b])
			if desc {
				return -c
			}
			return c
		})
	}
}

// lots are the rows shown between two drawn across, each sorted apart.
func (t *Table) lots() [][]int {
	if t.across == nil {
		return [][]int{t.view}
	}
	var out [][]int
	from := 0
	for p := range t.view {
		if t.apart(p) {
			out, from = append(out, t.view[from:p]), p+1
		}
	}
	return append(out, t.view[from:])
}

func (t *Table) matches(m TableModel, r int, match func(string) bool) bool {
	for c := range m.Columns {
		if match(m.Text(r, c)) {
			return true
		}
	}
	if m.Also != nil {
		return slices.ContainsFunc(m.Also(r), match)
	}
	return false
}

// NaturalCompare orders two texts as the webview's sort does: as numbers
// when both are, otherwise with their runs of digits read as numbers —
// "ifIndex.9" before "ifIndex.10", an OID arc by arc — and without regard to
// case.
func NaturalCompare(a, b string) int {
	if x, err := strconv.ParseFloat(strings.TrimSpace(a), 64); err == nil {
		if y, err := strconv.ParseFloat(strings.TrimSpace(b), 64); err == nil {
			switch {
			case x < y:
				return -1
			case x > y:
				return 1
			}
			return 0
		}
	}
	ra, rb := []rune(a), []rune(b)
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		if unicode.IsDigit(ra[i]) && unicode.IsDigit(rb[j]) {
			si, sj := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na := strings.TrimLeft(string(ra[si:i]), "0")
			nb := strings.TrimLeft(string(rb[sj:j]), "0")
			if len(na) != len(nb) {
				return cmpInt(len(na), len(nb))
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		ca, cb := unicode.ToLower(ra[i]), unicode.ToLower(rb[j])
		if ca != cb {
			return cmpInt(int(ca), int(cb))
		}
		i++
		j++
	}
	if c := cmpInt(len(ra)-i, len(rb)-j); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Grid is the rows as text, the titles first, the columns in the order
// shown — and turned round when the table is drawn transposed, so that a
// copy or a file says what the screen says. Rows nil is every row shown.
func (t *Table) Grid(m TableModel, rows []int) [][]string {
	if rows == nil {
		rows = t.view
	}
	order := slices.Clone(t.order)
	if len(order) != len(m.Columns) {
		order = make([]int, len(m.Columns))
		for i := range order {
			order[i] = i
		}
	}
	order = slices.DeleteFunc(order, func(c int) bool { return m.Columns[c].Tick })
	head := make([]string, len(order))
	for i, c := range order {
		head[i] = m.Columns[c].Title
	}
	grid := [][]string{head}
	for _, r := range rows {
		if m.Across != nil && m.Across(r) {
			continue
		}
		line := make([]string, len(order))
		for i, c := range order {
			line[i] = m.Text(r, c)
		}
		grid = append(grid, line)
	}
	if !t.Transposed {
		return grid
	}
	turned := make([][]string, len(order))
	for i := range turned {
		turned[i] = make([]string, len(grid))
		for j := range grid {
			turned[i][j] = grid[j][i]
		}
	}
	return turned
}

// Copy is the selection — every row shown when nothing is selected — as
// tab-separated lines, what a spreadsheet takes.
func (t *Table) Copy(m TableModel) string {
	rows := t.Selection()
	if len(rows) == 0 {
		rows = t.view
	}
	var b strings.Builder
	for _, line := range t.Grid(m, rows) {
		b.WriteString(strings.Join(line, "\t"))
		b.WriteByte('\n')
	}
	return b.String()
}

// TableStyle draws a Table.
type TableStyle struct {
	th *Theme
	t  *Table
	m  TableModel
}

// Table is t drawn over m. The rows shown are found and sorted here, so the
// search field and the table agree within a frame.
func (th *Theme) Table(t *Table, m TableModel) TableStyle {
	if len(t.order) != len(m.Columns) {
		t.order = make([]int, len(m.Columns))
		for i := range t.order {
			t.order[i] = i
		}
	}
	t.cols, t.keyOf, t.across, t.open = m.Columns, m.Key, m.Across, m.Open
	t.refresh(m)
	return TableStyle{th: th, t: t, m: m}
}

// SearchField is the table's search: what is typed, and once something is,
// how many rows of how many it keeps and a button to clear it.
func (s TableStyle) SearchField(gtx C, placeholder string) D {
	t, c := s.t, s.th.C
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, s.th.Field(&t.Search, placeholder).WithIcon("search").Layout),
		layout.Rigid(func(gtx C) D {
			if strings.TrimSpace(t.Search.Text()) == "" {
				return D{}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Left: 8, Right: 4}.Layout(gtx,
						s.th.Label(unit.Sp(s.th.TextSize-2), c.Muted, strconv.Itoa(len(t.view))+" / "+strconv.Itoa(s.m.Rows)).Layout)
				}),
				layout.Rigid(s.th.IconButton(&t.clear, "x").Layout),
			)
		}),
	)
}

// Layout draws the headers and the lines on screen.
func (s TableStyle) Layout(gtx C) D {
	t := s.t
	t.th = s.th
	heads := make([]event.Tag, 0, len(t.order))
	for _, col := range t.order {
		heads = append(heads, &t.header(col).click)
	}
	s.th.together(heads)
	return s.th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Table, Key: s.t, Takes: s.t, State: active(gtx.Focused(s.t))}
	}, s.laid)
}

func (s TableStyle) laid(gtx C) D {
	t, c := s.t, s.th.C
	s.th.Use(t.used)
	if !t.read {
		t.Update(gtx)
		t.refresh(s.m)
	}
	t.read = false
	t.laid = t.laid[:0]
	t.list.Axis = layout.Vertical
	width := gtx.Constraints.Max.X
	t.width = width
	s.place(gtx, width)
	content, view := t.edges[len(t.edges)-1], width
	if t.Transposed {
		content, view = len(t.view)*t.entry, width-t.head
	}
	// The scrollbar's drag, a fraction of the whole width.
	t.scrollX += int(t.hbar.ScrollDistance() * float32(content))
	t.scrollX = max(0, min(t.scrollX, content-view))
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
		layout.Rigid(func(gtx C) D {
			if s.m.Titled != nil {
				return D{}
			}
			return s.headers(gtx)
		}),
		layout.Flexed(1, func(gtx C) D {
			n := len(t.view)
			if t.Transposed {
				n = max(0, len(t.order)-1)
			}
			// The scroll bar is drawn over the lines rather than beside them:
			// beside, it took its width from the lines and not from the
			// headers, and the last column was cut by it.
			height := gtx.Constraints.Max.Y
			t.keepEnd(height)
			body := material.List(s.th.mat, &t.list)
			body.AnchorStrategy = material.Overlay
			dims := body.Layout(gtx, n, func(gtx C, i int) D {
				if t.Transposed {
					col := t.order[i+1]
					return s.line(gtx, laidRow{key: columnLine(col), i: col})
				}
				l := laidRow{key: t.keyOf(t.view[i]), i: i}
				if t.apart(i) {
					return s.heading(gtx, l)
				}
				return s.line(gtx, l)
			})
			t.page = t.list.Position.Count
			if t.follow && !t.list.ScrollToEnd && t.list.Position.Length > height {
				gtx.Execute(op.InvalidateCmd{})
			}
			// What is kept of the lines scrolled past goes, now and then.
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
			if content <= view {
				return D{}
			}
			start := float32(t.scrollX) / float32(content)
			end := float32(t.scrollX+view) / float32(content)
			sb := material.Scrollbar(s.th.mat, &t.hbar)
			sb.Indicator.Color, sb.Indicator.HoverColor = c.Border, c.BorderHover
			return layout.Inset{Left: unit.Dp(gtx.Metric.PxToDp(t.head))}.Layout(gtx, func(gtx C) D {
				return sb.Layout(gtx, layout.Horizontal, start, end)
			})
		}),
	)
}

// place works out where each column shown starts: at the width it was given, or
// its own, the width left shared by the columns that grow and were given none. Transposed, the first column, the
// columns' titles, is 140 dp, and each entry as wide as the widest column.
func (s TableStyle) place(gtx C, width int) {
	t := s.t
	t.edges = append(t.edges[:0], 0)
	if t.Transposed {
		t.head, t.entry = gtx.Dp(140), gtx.Dp(120)
		for _, col := range s.m.Columns {
			t.entry = max(t.entry, gtx.Dp(col.Width))
		}
		t.entry = min(t.entry, gtx.Dp(320))
		t.edges = append(t.edges, t.head)
		return
	}
	t.head = 0
	total, grow := 0, float32(0)
	for _, c := range t.order {
		if w, set := t.widthOf(c); set {
			total += gtx.Dp(w)
			continue
		}
		total += gtx.Dp(s.m.Columns[c].Width)
		grow += s.m.Columns[c].Grow
	}
	if n := len(t.order); n > 0 && s.m.Columns[t.order[n-1]].End && (t.list.Position.First > 0 || t.list.Position.BeforeEnd) {
		// The scroll bar is over the end of the lines, where these figures are.
		width -= gtx.Dp(10)
	}
	spare := max(0, width-total)
	x, given := 0, 0
	for _, c := range t.order {
		col := s.m.Columns[c]
		w := gtx.Dp(col.Width)
		if made, set := t.widthOf(c); set {
			w = gtx.Dp(made)
		} else if spare > 0 && col.Grow > 0 {
			extra := min(int(float32(spare)*col.Grow/grow), spare-given)
			given += extra
			w += extra
		}
		x += w
		t.edges = append(t.edges, x)
	}
	if given < spare && grow > 0 {
		// What rounding left goes to the last column that grows.
		for p := len(t.order) - 1; p >= 0; p-- {
			if _, set := t.widthOf(t.order[p]); !set && s.m.Columns[t.order[p]].Grow > 0 {
				for q := p + 1; q < len(t.edges); q++ {
					t.edges[q] += spare - given
				}
				break
			}
		}
	}
	if grow == 0 && x < width {
		t.edges[len(t.edges)-1] = width
	}
}

// text draws a cell's text, or what the page draws there, at the side its
// column is read from.
func (s TableStyle) text(gtx C, row, col int) D {
	if !s.m.Columns[col].End || s.t.Transposed {
		return s.content(gtx, row, col)
	}
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.E.Layout(gtx, func(gtx C) D { return s.content(gtx, row, col) })
}

func (s TableStyle) content(gtx C, row, col int) D {
	return s.th.saying(gtx, func() a11y.Said { return s.cellSaid(gtx, row, col) },
		func(gtx C) D { return s.held(gtx, row, col) })
}

func (s TableStyle) held(gtx C, row, col int) D {
	if s.m.Columns[col].Tick {
		k := s.m.Key(row)
		state := boxEmpty
		if s.t.Ticked(k) {
			state = boxTicked
		}
		return s.th.box(gtx, state, s.t.row(k).click.Hovered())
	}
	if s.m.Cell != nil {
		return s.m.Cell(gtx, row, col)
	}
	size := unit.Sp(s.th.TextSize - 1)
	if s.m.Columns[col].Mono {
		return s.th.Code(size, s.th.C.Text, s.m.Text(row, col)).Layout(gtx)
	}
	return s.th.Label(size, s.th.C.Text, s.m.Text(row, col)).Layout(gtx)
}

// title is a header's title and, when the table is sorted by its column,
// which way.
func (s TableStyle) title(gtx C, col int) D {
	t, c := s.t, s.th.C
	size := unit.Sp(s.th.TextSize - 2)
	return layout.Inset{Left: 8, Right: 8, Top: s.th.Pad(6), Bottom: s.th.Pad(6)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		align := text.Start
		if s.m.Columns[col].End && !t.Transposed {
			align = text.End
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, s.th.Label(size, c.TextLight, s.m.Columns[col].Title).Bold().Aligned(align).Layout),
			layout.Rigid(func(gtx C) D {
				if !t.Sort.On || t.Sort.Col != col {
					return D{}
				}
				glyph := map[[2]bool]string{
					{false, false}: "chevron-up", {false, true}: "chevron-down",
					{true, false}: "chevron-left", {true, true}: "chevron-right",
				}[[2]bool{t.Transposed, t.Sort.Desc}]
				return layout.Inset{Left: 4}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 12, c.Accent) })
			}),
		)
	})
}

// header is a column's title as a header: pressed it sorts, unless its
// column does not; dragged it moves; pressed with the secondary button it
// asks for its menu.
func (s TableStyle) header(gtx C, col int) D {
	return s.th.saying(gtx, func() a11y.Said { return s.headerSaid(col) }, func(gtx C) D { return s.headed(gtx, col) })
}

func (s TableStyle) headed(gtx C, col int) D {
	h := s.t.header(col)
	if s.m.Columns[col].Tick {
		return h.click.Layout(gtx, func(gtx C) D {
			d := layout.Inset{Left: 8, Right: 8, Top: s.th.Pad(6), Bottom: s.th.Pad(6)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return s.th.box(gtx, s.t.allTicked(), h.click.Hovered())
			})
			d.Size.X = gtx.Constraints.Max.X
			pointer.CursorPointer.Add(gtx.Ops)
			return d
		})
	}
	m := op.Record(gtx.Ops)
	var dims D
	if s.m.Columns[col].NoSort {
		dims = s.title(gtx, col)
	} else {
		dims = h.click.Layout(gtx, func(gtx C) D {
			d := s.title(gtx, col)
			pointer.CursorPointer.Add(gtx.Ops)
			return d
		})
	}
	call := m.Stop()
	// The drag's area holds the button, so that both see the pointer.
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &h.drag)
	call.Add(gtx.Ops)
	area.Pop()
	return dims
}

// laidCell is a cell laid out and not yet drawn: where it goes, scrolled.
type laidCell struct {
	p, x, w int
	call    op.CallOp
}

// across lays out the cells of a line that are on screen, place by place:
// at gives where a place starts, unscrolled, and how wide it is, from the
// line's x from; draw lays it out. It returns them and the line's height.
func (s TableStyle) across(gtx C, places, from int, at func(p int) (int, int), draw func(gtx C, p int) D) ([]laidCell, int) {
	width := gtx.Constraints.Max.X
	var cells []laidCell
	height := 0
	for p := range places {
		x0, w := at(p)
		x := from + x0 - s.t.scrollX
		if x >= width || x+w <= from {
			continue
		}
		g := gtx
		g.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y)}
		m := op.Record(gtx.Ops)
		dims := draw(g, p)
		cells = append(cells, laidCell{p: p, x: x, w: w, call: m.Stop()})
		height = max(height, dims.Size.Y)
	}
	return cells, height
}

// draw draws the cells laid out, each clipped to its place and right of the
// first column a transposed table keeps still.
func (s TableStyle) draw(gtx C, cells []laidCell, height int) {
	for _, l := range cells {
		cl := clip.Rect{Min: image.Pt(max(l.x, s.t.head), 0), Max: image.Pt(l.x+l.w, height)}.Push(gtx.Ops)
		off := op.Offset(image.Pt(l.x, 0)).Push(gtx.Ops)
		l.call.Add(gtx.Ops)
		off.Pop()
		cl.Pop()
	}
}

// still lays out what a transposed table keeps still on the left of a line:
// the first column, w drawn in it.
func (s TableStyle) still(gtx C, w layout.Widget) (op.CallOp, int) {
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(s.t.head, 0), Max: image.Pt(s.t.head, gtx.Constraints.Max.Y)}
	m := op.Record(gtx.Ops)
	d := w(g)
	return m.Stop(), d.Size.Y
}

// entries is the places of a transposed table's entries, each as wide.
func (s TableStyle) entries(p int) (int, int) { return p * s.t.entry, s.t.entry }

// columnsAt is the places of a table's columns.
func (s TableStyle) columnsAt(p int) (int, int) { return s.t.edges[p], s.t.edges[p+1] - s.t.edges[p] }

func (s TableStyle) headers(gtx C) D {
	t, c := s.t, s.th.C
	width := gtx.Constraints.Max.X
	var cells []laidCell
	var height int
	var lead op.CallOp
	if t.Transposed {
		// The first column's title in the corner; above each entry, its
		// text in that column, which names it.
		first := t.order[0]
		var h int
		lead, h = s.still(gtx, func(gtx C) D { return s.header(gtx, first) })
		cells, height = s.across(gtx, len(t.view), t.head, s.entries, func(gtx C, p int) D {
			return layout.Inset{Left: 8, Right: 8, Top: s.th.Pad(6), Bottom: s.th.Pad(6)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return s.th.Code(unit.Sp(s.th.TextSize-2), c.TextLight, s.m.Text(t.view[p], first)).Bold().Layout(gtx)
			})
		})
		height = max(height, h)
	} else {
		cells, height = s.across(gtx, len(t.order), 0, s.columnsAt, func(gtx C, p int) D { return s.header(gtx, t.order[p]) })
	}
	whole := image.Pt(width, height+gtx.Dp(1))
	defer clip.Rect{Max: whole}.Push(gtx.Ops).Pop()
	paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: whole}.Op())
	s.draw(gtx, cells, height)
	if t.Transposed {
		lead.Add(gtx.Ops)
		paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(t.head-gtx.Dp(1), 0), Max: image.Pt(t.head, height)}.Op())
	}
	// Where a column dragged would go.
	if t.drag.on && t.drag.moving && !t.Transposed {
		to, from := t.dropAt(t.drag.x), t.Place(t.drag.col)
		edge := to
		if to > from {
			edge = to + 1
		}
		if edge >= 0 && edge < len(t.edges) {
			x := t.edges[edge] - t.scrollX
			paint.FillShape(gtx.Ops, c.Accent, clip.Rect{Min: image.Pt(x-gtx.Dp(1), 0), Max: image.Pt(x+gtx.Dp(2), height)}.Op())
		}
	}
	paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, height), Max: whole}.Op())
	s.lines(gtx, height)
	return D{Size: whole}
}

// heading is a row drawn across, and the columns' titles when they are its own.
func (s TableStyle) heading(gtx C, l laidRow) D {
	t, c := s.t, s.th.C
	st, row := t.row(l.key), t.view[l.i]
	s.th.inner(&st.click)
	t.laid = append(t.laid, l)
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	title := s.th.Is(s.headingSaid(gtx, l), func(gtx C) D {
		return st.click.Layout(gtx, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := s.m.Heading(gtx, row)
			call := m.Stop()
			size := image.Pt(gtx.Constraints.Max.X, dims.Size.Y+gtx.Dp(1))
			defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
			paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: size}.Op())
			if st.click.Hovered() || t.cursor == l.key && gtx.Focused(t) {
				paint.FillShape(gtx.Ops, c.Hover(), clip.Rect{Max: size}.Op())
			}
			call.Add(gtx.Ops)
			paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, dims.Size.Y), Max: size}.Op())
			return D{Size: size}
		})
	})
	if s.m.Titled == nil || !s.m.Titled(row) {
		return title(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(title), layout.Rigid(s.headers))
}

// line is a line of the screen: a row of the model, or transposed, a column
// of the model across every entry.
func (s TableStyle) line(gtx C, l laidRow) D {
	return s.th.saying(gtx, func() a11y.Said { return s.lineSaid(gtx, l) }, func(gtx C) D { return s.lined(gtx, l) })
}

func (s TableStyle) lined(gtx C, l laidRow) D {
	t, c := s.t, s.th.C
	st := t.row(l.key)
	s.th.inner(&st.click)
	t.laid = append(t.laid, l)
	width := gtx.Constraints.Max.X
	return st.click.Layout(gtx, func(gtx C) D {
		var cells []laidCell
		var height int
		var lead op.CallOp
		pad := func(w layout.Widget) layout.Widget {
			return func(gtx C) D {
				return layout.Inset{Left: 8, Right: 8, Top: s.th.Pad(5), Bottom: s.th.Pad(5)}.Layout(gtx, w)
			}
		}
		if t.Transposed {
			col := l.i
			var h int
			lead, h = s.still(gtx, func(gtx C) D { return s.header(gtx, col) })
			cells, height = s.across(gtx, len(t.view), t.head, s.entries, func(gtx C, p int) D {
				return pad(func(gtx C) D { return s.text(gtx, t.view[p], col) })(gtx)
			})
			height = max(height, h)
		} else {
			r := t.view[l.i]
			cells, height = s.across(gtx, len(t.order), 0, s.columnsAt, func(gtx C, p int) D {
				return pad(func(gtx C) D { return s.text(gtx, r, t.order[p]) })(gtx)
			})
		}
		size := image.Pt(width, height+gtx.Dp(1))
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		wash := Wash(c.Accent, 0.16)
		if s.m.Tint != nil {
			if t.Transposed {
				for _, cell := range cells {
					if tint, ok := s.m.Tint(t.view[cell.p]); ok {
						paint.FillShape(gtx.Ops, tint, clip.Rect{Min: image.Pt(max(cell.x, t.head), 0), Max: image.Pt(cell.x+cell.w, size.Y)}.Op())
					}
				}
			} else if tint, ok := s.m.Tint(t.view[l.i]); ok {
				paint.FillShape(gtx.Ops, tint, clip.Rect{Max: size}.Op())
			}
		}
		switch {
		case t.Transposed:
			// The entries selected are columns here.
			for _, cell := range cells {
				if t.selected[t.keyOf(t.view[cell.p])] {
					paint.FillShape(gtx.Ops, wash, clip.Rect{Min: image.Pt(max(cell.x, t.head), 0), Max: image.Pt(cell.x+cell.w, size.Y)}.Op())
				}
			}
		case t.selected[l.key]:
			paint.FillShape(gtx.Ops, wash, clip.Rect{Max: size}.Op())
			paint.FillShape(gtx.Ops, c.Accent, clip.Rect{Max: image.Pt(gtx.Dp(2), height)}.Op())
		case st.click.Hovered():
			paint.FillShape(gtx.Ops, c.Hover(), clip.Rect{Max: size}.Op())
		}
		// The row's menu holds the cells rather than lying over them: Gio
		// gives a press to the topmost area and those around it, and a
		// button in a cell would never see the pointer.
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &st.menu)
		s.draw(gtx, cells, height)
		if t.Transposed {
			paint.FillShape(gtx.Ops, c.Cell, clip.Rect{Max: image.Pt(t.head, height)}.Op())
			lead.Add(gtx.Ops)
			paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(t.head-gtx.Dp(1), 0), Max: image.Pt(t.head, height)}.Op())
		}
		paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, height), Max: size}.Op())
		return D{Size: size}
	})
}
