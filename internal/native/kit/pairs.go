package kit

import (
	"image"
	"time"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"SnmpLens/internal/native/a11y"
)

// Pair is a name and what it is worth, on a line of its own.
type Pair struct {
	Key  any
	Name string
	// Value draws what it is worth, at the end of the line.
	Value func(gtx C) D
	// Title makes it the title of those that follow: it runs across, and is not chosen.
	Title bool
}

// Pairs is the state of a sheet of pairs, laid in as many columns as it has room for: one
// is chosen by a press or by the arrows, and its keys are the table's.
type Pairs struct {
	rows   map[any]*treeRow
	laid   []any
	places []pairPlace
	chosen any
	used   time.Time
}

// pairPlace is where a pair was drawn last, for the arrows.
type pairPlace struct {
	key       any
	line, col int
}

// PairWidth is the narrowest a column of pairs is drawn, in dp.
const PairWidth = unit.Dp(240)

func (p *Pairs) row(k any) *treeRow {
	if p.rows == nil {
		p.rows = map[any]*treeRow{}
	}
	r := p.rows[k]
	if r == nil {
		r = new(treeRow)
		p.rows[k] = r
	}
	return r
}

// Chosen is the key of the pair chosen, nil for none.
func (p *Pairs) Chosen() any { return p.chosen }

// Update reads what was done since the last frame: a pair pressed, pressed twice, asked
// for its menu, and the keys, about the pair chosen.
func (p *Pairs) Update(gtx C) []TreeEvent {
	var out []TreeEvent
	for _, k := range p.laid {
		r := p.rows[k]
		for {
			c, ok := r.click.Update(gtx)
			if !ok {
				break
			}
			gtx.Execute(key.FocusCmd{Tag: p})
			p.chosen = k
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
				gtx.Execute(key.FocusCmd{Tag: p})
				p.chosen = k
				out = append(out, TreeEvent{Key: k, Kind: TreeMenu})
			}
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: p},
			key.Filter{Focus: p, Name: key.NameUpArrow},
			key.Filter{Focus: p, Name: key.NameDownArrow},
			key.Filter{Focus: p, Name: key.NameLeftArrow},
			key.Filter{Focus: p, Name: key.NameRightArrow},
			key.Filter{Focus: p, Name: key.NameReturn},
			key.Filter{Focus: p, Name: key.NameEnter},
			key.Filter{Focus: p, Required: key.ModShortcut, Name: "C"},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		p.used = gtx.Now
		switch e.Name {
		case key.NameUpArrow:
			p.move(-1, 0)
		case key.NameDownArrow:
			p.move(1, 0)
		case key.NameLeftArrow:
			p.move(0, -1)
		case key.NameRightArrow:
			p.move(0, 1)
		default:
			if p.chosen != nil {
				out = append(out, TreeEvent{Key: p.chosen, Kind: TreeKey, Name: e.Name})
			}
		}
	}
	return out
}

// move chooses the pair beside the one chosen, titles stepped over.
func (p *Pairs) move(lines, cols int) {
	at := -1
	for i, l := range p.places {
		if l.key == p.chosen {
			at = i
		}
	}
	if at < 0 {
		if len(p.places) > 0 {
			p.chosen = p.places[0].key
		}
		return
	}
	from := p.places[at]
	if cols != 0 {
		if to := at + cols; to >= 0 && to < len(p.places) && p.places[to].line == from.line {
			p.chosen = p.places[to].key
		}
		return
	}
	// The nearest line that way with a pair in that column, or in the last it has.
	line, best := -1, any(nil)
	for i := at; i >= 0 && i < len(p.places); i += lines {
		l := p.places[i]
		if l.line == from.line {
			continue
		}
		if line >= 0 && l.line != line {
			break
		}
		if line = l.line; best == nil || l.col == from.col {
			best = l.key
		}
	}
	if best != nil {
		p.chosen = best
	}
}

// PairsStyle draws a sheet of pairs, as high as it needs.
type PairsStyle struct {
	th    *Theme
	p     *Pairs
	pairs []Pair
}

func (th *Theme) Pairs(p *Pairs, pairs []Pair) PairsStyle {
	return PairsStyle{th: th, p: p, pairs: pairs}
}

func (s PairsStyle) Layout(gtx C) D {
	p, c := s.p, s.th.C
	s.th.Use(p.used)
	p.laid, p.places = p.laid[:0], p.places[:0]
	width := gtx.Constraints.Max.X
	gap := gtx.Dp(26)
	cols := max(1, (width+gap)/(gtx.Dp(PairWidth)+gap))
	wide := (width - gap*(cols-1)) / cols
	focused := gtx.Focused(p)
	m := op.Record(gtx.Ops)
	y, col, line := 0, 0, 0
	height := 0 // the line's
	down := func() {
		if col > 0 {
			y, col, line, height = y+height, 0, line+1, 0
		}
	}
	for i, pair := range s.pairs {
		if pair.Title {
			down()
			if i > 0 {
				y += gtx.Dp(12)
			}
			g := gtx
			g.Constraints.Min = image.Point{}
			o := op.Offset(image.Pt(0, y)).Push(gtx.Ops)
			dims := s.th.Label(12, c.Muted, pair.Name).Bold().Layout(g)
			o.Pop()
			y += dims.Size.Y + gtx.Dp(4)
			continue
		}
		o := op.Offset(image.Pt(col*(wide+gap), y)).Push(gtx.Ops)
		h := s.pair(gtx, pair, wide, focused)
		o.Pop()
		p.laid = append(p.laid, pair.Key)
		p.places = append(p.places, pairPlace{key: pair.Key, line: line, col: col})
		height = max(height, h)
		if col++; col == cols {
			down()
		}
	}
	down()
	call := m.Stop()
	size := image.Pt(width, y)
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, p)
	call.Add(gtx.Ops)
	area.Pop()
	if len(p.rows) > 4*len(p.laid)+256 {
		kept := make(map[any]*treeRow, len(p.laid))
		for _, k := range p.laid {
			kept[k] = p.rows[k]
		}
		p.rows = kept
	}
	return D{Size: size}
}

// pair draws one: its name, then what it is worth, which has what the name leaves.
func (s PairsStyle) pair(gtx C, pair Pair, wide int, focused bool) int {
	c := s.th.C
	st := s.p.row(pair.Key)
	s.th.inner(&st.click)
	gtx.Constraints = layout.Constraints{Min: image.Pt(wide, 0), Max: image.Pt(wide, gtx.Constraints.Max.Y)}
	line := func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 4, Right: 4, Top: 5, Bottom: 5}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Rigid(s.th.Label(13, c.Name, pair.Name).Layout),
				layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Flexed(1, func(gtx C) D {
					return layout.E.Layout(gtx, func(gtx C) D {
						// An area of its own: what is said of a line is said by area, and the
						// value would be taken for the name.
						m := op.Record(gtx.Ops)
						dims := pair.Value(gtx)
						call := m.Stop()
						defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
						call.Add(gtx.Ops)
						return dims
					})
				}),
			)
		})
		call := m.Stop()
		box := image.Rectangle{Max: dims.Size}
		paint.FillShape(gtx.Ops, c.Border, clip.Rect{Max: image.Pt(dims.Size.X, gtx.Dp(1))}.Op())
		if s.p.chosen == pair.Key && focused || st.click.Hovered() {
			Fill(gtx, c.Hover(), box, gtx.Dp(4))
		}
		call.Add(gtx.Ops)
		if s.p.chosen == pair.Key && focused {
			FocusRing(gtx, s.th, dims.Size, gtx.Dp(4))
		}
		area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &st.menu)
		area.Pop()
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	}
	dims := s.th.saying(gtx, func() a11y.Said {
		return a11y.Said{Role: a11y.Row, Key: &st.click, Takes: s.p,
			State: a11y.Selects | a11y.Selected.When(s.p.chosen == pair.Key) | active(s.p.chosen == pair.Key && focused)}
	}, func(gtx C) D { return st.click.Layout(gtx, line) })
	return dims.Size.Y
}
