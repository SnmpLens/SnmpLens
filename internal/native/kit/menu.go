package kit

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
)

// MenuItem is one entry of a Menu: an action, or a line between two groups.
type MenuItem struct {
	Label string
	Icon  string
	// Off is an action drawn and not offered: a SET on a read-only object.
	Off  bool
	Line bool
	// Hint is the key that does it too, drawn at the end; Why says why an
	// action is off, under it, as ContextMenu.svelte's disabledReason.
	Hint, Why string
}

// Menu is the state of a context menu, ContextMenu.svelte's: opened where the
// pointer pressed, over everything, closed by a choice, a press anywhere
// else or Escape; the arrows and Enter choose from the keyboard.
type Menu struct {
	open    bool
	at      image.Point
	items   []*widget.Clickable // by pointer, as Choice's
	outside int
	hot     int // the item the arrows are on, -1 for none
	chosen  int // the item chosen, plus one: 0, the zero value, is none
}

// Open opens the menu where the pointer last pressed in the window.
func (m *Menu) Open(th *Theme) { m.OpenAt(th.pressAt) }

// Origin is where a widget is in the window, from where its own handler saw
// the pointer in this frame — the root saw it there too. It is what a menu
// opened from the keyboard knows of the widget it is about.
func (th *Theme) Origin(local image.Point) image.Point { return th.pointerAt.Sub(local) }

// Window is the window's size, as Root last laid it out.
func (th *Theme) Window() image.Point { return th.window }

// OpenAt opens the menu at p, in the window's coordinates.
func (m *Menu) OpenAt(p image.Point) {
	m.open, m.at, m.hot, m.chosen = true, p, -1, 0
}

func (m *Menu) IsOpen() bool { return m.open }

// Hot is the item the arrows are on, -1 before they move.
func (m *Menu) Hot() int { return m.hot }
func (m *Menu) Close()   { m.open = false }

// Chosen says which item was chosen since it was last asked; a menu never
// opened has chosen nothing.
func (m *Menu) Chosen() (int, bool) {
	i := m.chosen - 1
	m.chosen = 0
	return i, i >= 0
}

func (m *Menu) item(i int) *widget.Clickable {
	for len(m.items) <= i {
		m.items = append(m.items, new(widget.Clickable))
	}
	return m.items[i]
}

// menuFirst has the menu on screen read its keys before anything of the window does: a key
// goes to the first that asks for it, and what has the keyboard would be given the arrows,
// or be pressed by the Return that chooses in the menu.
func (th *Theme) menuFirst(gtx C) {
	if m := th.menu; m != nil && m.open {
		m.update(gtx, th.menuItems)
	}
	th.menu, th.menuItems = nil, nil
}

// update reads what was chosen, and the keys while the menu is open.
func (m *Menu) update(gtx C, items []MenuItem) {
	choose := func(i int) {
		if i >= 0 && i < len(items) && !items[i].Off && !items[i].Line {
			m.chosen, m.open = i+1, false
		}
	}
	for i := range items {
		if m.item(i).Clicked(gtx) {
			choose(i)
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.outside, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			m.open = false
		}
	}
	// Open, the menu takes these keys whatever has the focus, before the
	// window reads Escape for itself.
	for m.open {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameReturn},
			key.Filter{Name: key.NameEnter},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		step := 0
		switch e.Name {
		case key.NameEscape:
			m.open = false
		case key.NameUpArrow:
			step = -1
		case key.NameDownArrow:
			step = 1
		default:
			choose(m.hot)
		}
		// The next item that can be chosen, the lines and the ones off
		// passed over.
		for n := 0; step != 0 && n < len(items); n++ {
			m.hot += step
			if m.hot < 0 {
				m.hot = len(items) - 1
			} else if m.hot >= len(items) {
				m.hot = 0
			}
			if !items[m.hot].Line && !items[m.hot].Off {
				break
			}
		}
	}
}

// MenuStyle draws a Menu.
type MenuStyle struct {
	th    *Theme
	m     *Menu
	Items []MenuItem
}

func (th *Theme) Menu(m *Menu, items []MenuItem) MenuStyle {
	return MenuStyle{th: th, m: m, Items: items}
}

// Layout draws the open menu. It is laid out last, at the window's origin
// and over all of it: the menu is placed in the window's coordinates, inside
// it whatever room there is on the side it opened towards.
func (s MenuStyle) Layout(gtx C) D {
	m := s.m
	m.update(gtx, s.Items)
	if !m.open {
		return D{}
	}
	s.th.menu, s.th.menuItems = m, s.Items
	c := s.th.C
	win := gtx.Constraints.Max
	far := 1 << 20
	around := clip.Rect{Min: image.Pt(-far, -far), Max: image.Pt(far, far)}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.outside)
	around.Pop()

	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(gtx.Dp(180), 0), Max: image.Pt(min(gtx.Dp(320), win.X), win.Y)}
	rec := op.Record(gtx.Ops)
	dims := layout.UniformInset(4).Layout(g, func(gtx C) D {
		children := make([]layout.FlexChild, len(s.Items))
		for i, it := range s.Items {
			children[i] = layout.Rigid(func(gtx C) D { return s.entry(gtx, i, it) })
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	call := rec.Stop()

	// Beside the pointer, turned back from an edge it would cross.
	p := m.at
	if p.X+dims.Size.X > win.X {
		p.X = max(0, win.X-dims.Size.X-gtx.Dp(4))
	}
	if p.Y+dims.Size.Y > win.Y {
		p.Y = max(0, m.at.Y-dims.Size.Y)
	}
	defer op.Offset(p).Push(gtx.Ops).Pop()
	r := image.Rectangle{Max: dims.Size}
	Fill(gtx, Wash(RGB(0), 0.18), r.Add(image.Pt(0, gtx.Dp(3))), gtx.Dp(6))
	Fill(gtx, c.Card, r, gtx.Dp(6))
	Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	area := clip.Rect(r).Push(gtx.Ops)
	event.Op(gtx.Ops, m)
	area.Pop()
	s.th.As(gtx, a11y.Said{Role: a11y.Menu, Key: m, State: active(m.hot < 0)}, func(gtx C) D {
		call.Add(gtx.Ops)
		return dims
	})
	return D{}
}

func (s MenuStyle) entry(gtx C, i int, it MenuItem) D {
	c := s.th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	if it.Line {
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
			Fill(gtx, c.Border, image.Rectangle{Max: size}, 0)
			return D{Size: size}
		})
	}
	return s.th.saying(gtx, func() a11y.Said {
		out := a11y.Said{Role: a11y.MenuItem, Key: s.m.item(i), Name: it.Label, State: a11y.Off.When(it.Off) | active(s.m.hot == i)}
		if it.Off {
			out.About = it.Why
		}
		return out
	}, func(gtx C) D { return s.line(gtx, i, it) })
}

func (s MenuStyle) line(gtx C, i int, it MenuItem) D {
	c := s.th.C
	click := s.m.item(i)
	s.th.inner(click)
	return click.Layout(gtx, func(gtx C) D {
		fg := c.Text
		if it.Off {
			fg = Wash(c.Muted, 0.6)
		}
		rec := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 10, Right: 12, Top: s.th.Pad(6), Bottom: s.th.Pad(6)}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if it.Icon == "" {
						return D{Size: image.Pt(gtx.Dp(14), 0)}
					}
					return icon.Layout(gtx, it.Icon, 14, fg)
				}),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx C) D {
					if it.Why == "" || !it.Off {
						return s.th.Label(unit.Sp(s.th.TextSize-1), fg, it.Label).Layout(gtx)
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(s.th.Label(unit.Sp(s.th.TextSize-1), fg, it.Label).Layout),
						layout.Rigid(s.th.Label(unit.Sp(s.th.TextSize-3), c.Muted, it.Why).Wrapped(3).Layout),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if it.Hint == "" {
						return D{}
					}
					return layout.Inset{Left: 16}.Layout(gtx, s.th.Label(unit.Sp(s.th.TextSize-3), c.Muted, it.Hint).Layout)
				}),
			)
		})
		call := rec.Stop()
		if !it.Off && (click.Hovered() || s.m.hot == i) {
			Fill(gtx, c.Hover(), image.Rectangle{Max: dims.Size}, gtx.Dp(4))
		}
		call.Add(gtx.Ops)
		if !it.Off {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return dims
	})
}
