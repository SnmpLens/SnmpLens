package kit

import (
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
)

// TreeRow is one line of a Tree, as TreeNode.svelte draws it: indented by its
// depth, a chevron when it has children, an icon and a name — in the compact
// view, the names of the single children it stands for before it, dimmed.
type TreeRow struct {
	// Key is what the row is, the same across frames; its events carry it.
	Key      any
	Depth    int
	Branch   bool
	Open     bool
	Selected bool
	Icon     string
	Hue      Hue // the icon's colour, while the row is not the one chosen
	// Path is what the compact view folds into the row ahead of Label.
	Path    string
	Label   string
	Hint    string // after the label, muted: how many children
	Snippet string // under the label: what a search matched
}

// TreeEventKind is what happened to a row, or which key the tree was given.
type TreeEventKind int

const (
	TreeClick  TreeEventKind = iota // pressed: the row is chosen and opened or closed
	TreeDouble                      // pressed twice
	TreeMenu                        // pressed with the secondary button
	TreeKey                         // a key, with the tree focused: Name says which
)

type TreeEvent struct {
	Key  any
	Kind TreeEventKind
	Name key.Name
}

// Tree is the state of a tree drawn as a list of its visible rows: only the
// rows on screen are laid out, so a tree of tens of thousands of nodes costs
// what a screenful does. What a row is and whether it is open is the page's;
// the tree says what was done to which row.
type Tree struct {
	list widget.List
	rows map[any]*treeRow
	laid []any
	used time.Time // by a key
	// th and chosen are those of the last frame: what a key asks for is about them.
	th     *Theme
	chosen any
}

type treeRow struct {
	click widget.Clickable
	menu  int // the tag a secondary press is read on
}

// TreeIndent is how far a level is set in.
const TreeIndent = unit.Dp(18)

func (t *Tree) row(key any) *treeRow {
	if t.rows == nil {
		t.rows = map[any]*treeRow{}
	}
	r := t.rows[key]
	if r == nil {
		r = new(treeRow)
		t.rows[key] = r
	}
	return r
}

// Forget drops what the tree keeps of each row: for a tree replaced whole.
func (t *Tree) Forget() {
	t.rows, t.laid = nil, nil
	t.list.Position = layout.Position{}
}

// Update reads what was done since the last frame: the rows pressed, and the
// keys given to the tree once a row has given it the focus.
func (t *Tree) Update(gtx C) []TreeEvent {
	var out []TreeEvent
	for _, k := range t.laid {
		r := t.rows[k]
		for {
			c, ok := r.click.Update(gtx)
			if !ok {
				break
			}
			gtx.Execute(key.FocusCmd{Tag: t})
			kind := TreeClick
			if c.NumClicks > 1 {
				kind = TreeDouble
			}
			out = append(out, TreeEvent{Key: k, Kind: kind})
		}
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &r.menu, Kinds: pointer.Press})
			if !ok {
				break
			}
			if e, ok := ev.(pointer.Event); ok && e.Buttons == pointer.ButtonSecondary {
				out = append(out, TreeEvent{Key: k, Kind: TreeMenu})
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: t},
			key.Filter{Focus: t, Name: key.NameUpArrow},
			key.Filter{Focus: t, Name: key.NameDownArrow},
			key.Filter{Focus: t, Name: key.NameLeftArrow},
			key.Filter{Focus: t, Name: key.NameRightArrow},
			key.Filter{Focus: t, Name: key.NameReturn},
			key.Filter{Focus: t, Name: key.NameEnter},
			key.Filter{Focus: t, Name: key.NameHome},
			key.Filter{Focus: t, Name: key.NameEnd},
			key.Filter{Focus: t, Name: "/", Optional: key.ModShift}, // a French keyboard's
			key.Filter{Focus: t, Name: "?", Optional: key.ModShift},
			menuKey(t),
		)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			t.used = gtx.Now
			if e.Name == key.NameF10 {
				if t.chosen != nil {
					t.th.pressUnder(gtx, &t.row(t.chosen).click)
					out = append(out, TreeEvent{Key: t.chosen, Kind: TreeMenu})
				}
				continue
			}
			out = append(out, TreeEvent{Kind: TreeKey, Name: e.Name})
		}
	}
	return out
}

// Focus gives the tree the keys, as a click on a row does.
func (t *Tree) Focus(gtx C) { gtx.Execute(key.FocusCmd{Tag: t}) }

// Show scrolls the list so that row i is on screen.
// Drawn says how many rows there is room for is known.
func (t *Tree) Drawn() bool { return t.list.Position.Count > 0 }

func (t *Tree) Show(i int) {
	p := &t.list.Position
	switch {
	case i < p.First:
		t.list.ScrollTo(i)
	case p.Count > 1 && i >= p.First+p.Count-1:
		p.First, p.Offset = i-p.Count+2, 0
	}
}

// TreeStyle draws a Tree's rows.
type TreeStyle struct {
	called string
	th     *Theme
	t      *Tree
	Rows   []TreeRow
}

func (th *Theme) Tree(t *Tree, rows []TreeRow) TreeStyle {
	return TreeStyle{th: th, t: t, Rows: rows}
}

func (s TreeStyle) Called(name string) TreeStyle { s.called = name; return s }

func (s TreeStyle) Layout(gtx C) D {
	return s.th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Tree, Key: s.t, Takes: s.t, Name: s.called, State: active(gtx.Focused(s.t))}
	}, s.laid)
}

func (s TreeStyle) laid(gtx C) D {
	t := s.t
	s.th.Use(t.used)
	t.laid, t.th, t.chosen = t.laid[:0], s.th, nil
	for _, r := range s.Rows {
		if r.Selected {
			t.chosen = r.Key
			break
		}
	}
	t.list.Axis = layout.Vertical
	// The whole area is the tree's, so that it can take the focus.
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, t)
	area.Pop()
	dims := material.List(s.th.mat, &t.list).Layout(gtx, len(s.Rows), func(gtx C, i int) D {
		return s.row(gtx, i, s.Rows[i])
	})
	// What is kept of the rows scrolled past goes, now and then: a tree of
	// tens of thousands of nodes is scrolled through.
	if len(t.rows) > 4*len(t.laid)+256 {
		kept := make(map[any]*treeRow, len(t.laid))
		for _, k := range t.laid {
			kept[k] = t.rows[k]
		}
		t.rows = kept
	}
	return dims
}

// place is where a line is among those that hang from the same one.
func (s TreeStyle) place(i int) a11y.Place {
	depth, p := s.Rows[i].Depth, a11y.Place{At: 1, Level: s.Rows[i].Depth + 1}
	for j := i - 1; j >= 0 && s.Rows[j].Depth >= depth; j-- {
		if s.Rows[j].Depth == depth {
			p.At++
		}
	}
	p.Of = p.At
	for j := i + 1; j < len(s.Rows) && s.Rows[j].Depth >= depth; j++ {
		if s.Rows[j].Depth == depth {
			p.Of++
		}
	}
	return p
}

func (s TreeStyle) row(gtx C, i int, r TreeRow) D {
	return s.th.saying(gtx, func() a11y.Said {
		about := strings.Join(strings.Fields(r.Hint+" "+strings.TrimSuffix(r.Path, ".")+" "+r.Snippet), " ")
		return a11y.Said{Role: a11y.TreeItem, Key: s.t.row(r.Key), Takes: s.t, Name: r.Label, About: about,
			State: a11y.Selects | a11y.Selected.When(r.Selected) | a11y.Opens.When(r.Branch) | a11y.Open.When(r.Branch && r.Open) | active(r.Selected && gtx.Focused(s.t)),
			Place: s.place(i)}
	}, func(gtx C) D { return s.laidRow(gtx, r) })
}

func (s TreeStyle) laidRow(gtx C, r TreeRow) D {
	c := s.th.C
	st := s.t.row(r.Key)
	s.th.inner(&st.click)
	s.t.laid = append(s.t.laid, r.Key)
	indent := gtx.Dp(TreeIndent) * r.Depth
	return st.click.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		text, dim, hue := c.Text, c.Muted, c.Hue(r.Hue)
		if r.Selected {
			text, dim, hue = c.OnFill, Wash(c.OnFill, 0.72), c.OnFill
		}
		size := unit.Sp(s.th.TextSize - 1)
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: unit.Dp(gtx.Metric.PxToDp(indent)) + 5, Right: 6, Top: s.th.Pad(3), Bottom: s.th.Pad(3)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							side := gtx.Dp(14)
							if r.Branch {
								glyph := "chevron-right"
								if r.Open {
									glyph = "chevron-down"
								}
								return icon.Layout(gtx, glyph, 14, dim)
							}
							// A leaf: a dot where a chevron would be.
							d := gtx.Dp(4)
							o := image.Pt((side-d)/2, (side-d)/2)
							paint.FillShape(gtx.Ops, dim, clip.Ellipse{Min: o, Max: o.Add(image.Pt(d, d))}.Op(gtx.Ops))
							return D{Size: image.Pt(side, side)}
						}),
						layout.Rigid(layout.Spacer{Width: 5}.Layout),
						layout.Rigid(func(gtx C) D { return icon.Layout(gtx, r.Icon, 15, hue) }),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Flexed(1, func(gtx C) D { return s.name(gtx, r, size, text, dim) }),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if r.Snippet == "" {
						return D{}
					}
					return layout.Inset{Left: 40, Top: 1}.Layout(gtx, s.th.Label(size-2, dim, r.Snippet).Layout)
				}),
			)
		})
		call := m.Stop()
		box := image.Rect(indent, 0, dims.Size.X, dims.Size.Y)
		switch {
		case r.Selected:
			Fill(gtx, c.Fill, box, gtx.Dp(4))
		case st.click.Hovered():
			Fill(gtx, c.Hover(), box, gtx.Dp(4))
		}
		// The line down each level, as .tree-children's border.
		for d := 0; d < r.Depth; d++ {
			x := gtx.Dp(TreeIndent)*d + gtx.Dp(12)
			paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(x, 0), Max: image.Pt(x+gtx.Dp(1), dims.Size.Y)}.Op())
		}
		call.Add(gtx.Ops)
		area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &st.menu)
		area.Pop()
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// name is the row's words: in the compact view, the path it folds dimmed
// and cut short first, so that the name it ends on is always whole.
func (s TreeStyle) name(gtx C, r TreeRow, size unit.Sp, text, dim color.NRGBA) D {
	// A Flexed child is given its exact width: measured at it, the name
	// would leave the path nothing.
	gtx.Constraints.Min.X = 0
	m := op.Record(gtx.Ops)
	end := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(s.th.Label(size, text, r.Label).Medium().Layout),
		layout.Rigid(func(gtx C) D {
			if r.Hint == "" {
				return D{}
			}
			return layout.Inset{Left: 6}.Layout(gtx, s.th.Label(size-1, dim, r.Hint).Layout)
		}),
	)
	call := m.Stop()
	x := 0
	if r.Path != "" {
		g := gtx
		g.Constraints.Min.X = 0
		g.Constraints.Max.X = max(0, gtx.Constraints.Max.X-end.Size.X)
		x = s.th.Label(size, dim, r.Path).Layout(g).Size.X
	}
	defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return D{Size: image.Pt(x+end.Size.X, end.Size.Y), Baseline: end.Baseline}
}
