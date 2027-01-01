package kit

import (
	"image"

	"gioui.org/io/event"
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

// Dialog is the state of a modal dialog: its close button and the backdrop,
// a click on which closes it as the webview's onBackdrop does. Escape is the
// window's to read, since it knows which dialog is on top.
type Dialog struct {
	close, backdrop widget.Clickable
}

// Dismissed says whether the close button or the backdrop was clicked.
func (d *Dialog) Dismissed(gtx C) bool {
	closed := d.close.Clicked(gtx)
	return d.backdrop.Clicked(gtx) || closed
}

// DialogStyle draws a modal dialog as the webview's .modal: a backdrop over
// the window, and centred in it a card with a header (an icon, the title, ×),
// a body and a row of actions on the lighter background.
type DialogStyle struct {
	th    *Theme
	d     *Dialog
	Title string
	Icon  string
	// MaxWidth is the widest the dialog is; it is never wider than 90% of the
	// window, nor taller than 88% of it.
	MaxWidth unit.Dp
	Fit      bool
	// Whole makes it as large as the window but for a margin: a page of its own
	// rather than a question over another.
	Whole bool
	// Head is drawn in the header, between the title and the ×.
	Head layout.Widget
}

// wholeMargin is what a Whole dialog leaves of the window on each side.
const wholeMargin = unit.Dp(24)

func (th *Theme) Dialog(d *Dialog, title string) DialogStyle {
	return DialogStyle{th: th, d: d, Title: title, MaxWidth: 880}
}

func (s DialogStyle) WithIcon(name string) DialogStyle { s.Icon = name; return s }
func (s DialogStyle) Wide(w unit.Dp) DialogStyle       { s.MaxWidth = w; return s }

// Fitted makes the dialog as tall as what it holds, up to 88% of the window:
// a question and its answers, rather than a page.
func (s DialogStyle) Fitted() DialogStyle { s.Fit = true; return s }

// Large makes the dialog a page over the window, leaving a margin around it.
func (s DialogStyle) Large() DialogStyle { s.Whole = true; return s }

// WithHead puts w in the header, after the title.
func (s DialogStyle) WithHead(w layout.Widget) DialogStyle { s.Head = w; return s }

// Layout draws the dialog over the whole of gtx.Constraints.Max. The body is
// given the height the header and the actions leave, exactly, and what it
// holds scrolls inside it; fitted, it takes the height it needs. A dialog
// whose body holds its own actions passes nil for actions, and has no row
// for them.
func (s DialogStyle) Layout(gtx C, body, actions layout.Widget) D {
	s.th.dialogs = append(s.th.dialogs, s.d)
	c := s.th.C
	win := gtx.Constraints.Max
	s.th.Scrim(gtx, &s.d.backdrop, c.Backdrop)

	size := image.Pt(min(gtx.Dp(s.MaxWidth), win.X*9/10), win.Y*88/100)
	if s.Whole {
		m := gtx.Dp(wholeMargin)
		if win.X < gtx.Dp(700) {
			m = gtx.Dp(8)
		}
		size = image.Pt(max(0, win.X-2*m), max(0, win.Y-2*m))
	}
	g := gtx
	g.Constraints = layout.Exact(size)
	if s.Fit {
		g.Constraints.Min.Y = 0
	}
	rec := op.Record(gtx.Ops)
	size.Y = s.card(g, body, actions).Size.Y
	call := rec.Stop()

	defer op.Offset(image.Pt((win.X-size.X)/2, (win.Y-size.Y)/2)).Push(gtx.Ops).Pop()
	radius := gtx.Dp(dialogRound)
	r := image.Rectangle{Max: size}
	// A soft edge under the card, as its box-shadow.
	for i := 1; i <= 4; i++ {
		e := gtx.Dp(unit.Dp(i * 2))
		Fill(gtx, Wash(RGB(0), 0.06), image.Rect(-e/2, -e/4, size.X+e/2, size.Y+e), radius+e)
	}
	// Its corners are round because nothing is drawn in them (Corners).
	Fill(gtx, c.Card, r, radius)
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	// The card takes the pointer: a click in it does not reach the backdrop.
	event.Op(gtx.Ops, s.d)
	s.th.As(gtx, a11y.Said{Role: a11y.Dialog, Key: s.d, Name: s.Title}, func(gtx C) D {
		call.Add(gtx.Ops)
		return D{Size: size}
	})
	return D{Size: win}
}

// dialogRound is the radius of a dialog's corners.
const dialogRound = 8

// title is the dialog's title, and what is drawn beside it. The dialog is called by it, and
// it would be read twice.
func (s DialogStyle) title() layout.FlexChild {
	title := s.th.Is(a11y.Said{Role: a11y.Hidden}, s.th.Label(20, s.th.C.Text, s.Title).Bold().Layout)
	if s.Head == nil {
		return layout.Flexed(1, title)
	}
	return layout.Flexed(1, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(title),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Flexed(1, s.Head),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
		)
	})
}

// card is the dialog's header, body and actions, one above the other.
func (s DialogStyle) card(gtx C, body, actions layout.Widget) D {
	c := s.th.C
	line := gtx.Dp(1)
	foot := func(gtx C) D { return s.foot(gtx, actions) }
	middle := layout.Flexed(1, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return body(gtx)
	})
	if s.Fit {
		// The actions take their room before a body that scrolls takes all there is.
		m := op.Record(gtx.Ops)
		dims := foot(gtx)
		call := m.Stop()
		foot = func(gtx C) D { call.Add(gtx.Ops); return dims }
		middle = layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = max(0, gtx.Constraints.Max.Y-dims.Size.Y)
			return body(gtx)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			dims := layout.Inset{Left: 20, Right: 12, Top: s.th.Pad(12), Bottom: s.th.Pad(12)}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if s.Icon == "" {
							return D{}
						}
						return layout.Inset{Right: 10}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, s.Icon, 20, c.Text) })
					}),
					s.title(),
					layout.Rigid(s.th.IconButton(&s.d.close, "x").Layout),
				)
			})
			paint.FillShape(gtx.Ops, c.Border, clip.Rect{Min: image.Pt(0, dims.Size.Y-line), Max: dims.Size}.Op())
			return dims
		}),
		middle,
		layout.Rigid(foot),
	)
}

// foot is the row of actions.
func (s DialogStyle) foot(gtx C, actions layout.Widget) D {
	if actions == nil {
		return D{}
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 20, Right: 20, Top: s.th.Pad(12), Bottom: s.th.Pad(12)}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return actions(gtx)
	})
	call := m.Stop()
	foot, radius := image.Rectangle{Max: dims.Size}, gtx.Dp(dialogRound)
	cut := clip.Rect(foot).Push(gtx.Ops)
	foot.Min.Y -= radius
	Fill(gtx, s.th.C.Cell, foot, radius)
	cut.Pop()
	paint.FillShape(gtx.Ops, s.th.C.Border, clip.Rect{Max: image.Pt(dims.Size.X, gtx.Dp(1))}.Op())
	call.Add(gtx.Ops)
	return dims
}

// NavItem is one entry of a NavStyle.
type NavItem struct {
	Label string
	Icon  string
}

// NavStyle is the settings' list of sections, SettingsModal.svelte's
// .settings-nav: down the side, or across the top when Across is set (a
// narrow dialog), scrolling sideways when the row is wider than the dialog
// as the webview's does; the chosen one in the accent on its wash.
type NavStyle struct {
	th     *Theme
	choice *Choice
	Items  []NavItem
	Across bool
}

func (th *Theme) Nav(c *Choice, items []NavItem) NavStyle {
	return NavStyle{th: th, choice: c, Items: items}
}

func (n NavStyle) Layout(gtx C) D {
	n.th.group(n.choice, 0, len(n.Items), 0)
	return n.th.As(gtx, a11y.Said{Role: a11y.TabList, Key: n.choice}, n.laid)
}

func (n NavStyle) laid(gtx C) D {
	if n.Across {
		n.choice.row.Axis = layout.Horizontal
		// With a scrollbar under it, as overflow-x gives one: a wheel turns a
		// list down, never across.
		return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
			return material.List(n.th.mat, &n.choice.row).Layout(gtx, len(n.Items), func(gtx C, i int) D {
				return layout.UniformInset(1).Layout(gtx, func(gtx C) D { return n.item(gtx, i, n.Items[i]) })
			})
		})
	}
	children := make([]layout.FlexChild, 0, len(n.Items))
	for i, item := range n.Items {
		children = append(children, layout.Rigid(func(gtx C) D {
			return layout.UniformInset(1).Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return n.item(gtx, i, item)
			})
		}))
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (n NavStyle) item(gtx C, i int, item NavItem) D {
	return n.th.saying(gtx, func() a11y.Said { return n.choice.said(gtx, i, len(n.Items), a11y.Tab, item.Label) },
		func(gtx C) D { return n.one(gtx, i, item) })
}

func (n NavStyle) one(gtx C, i int, item NavItem) D {
	c := n.th.C
	click := n.choice.click(i)
	return click.Layout(gtx, func(gtx C) D {
		on := n.choice.Selected == i
		fg := c.Muted
		if on {
			fg = c.Accent
		} else if click.Hovered() {
			fg = c.Text
		}
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 12, Right: 12, Top: n.th.Pad(9), Bottom: n.th.Pad(9)}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, item.Icon, 15, fg) }),
				layout.Rigid(layout.Spacer{Width: 9}.Layout),
				layout.Rigid(n.th.Label(unit.Sp(n.th.TextSize), fg, item.Label).Medium().Layout),
			)
		})
		call := m.Stop()
		if !n.Across {
			dims.Size.X = max(dims.Size.X, gtx.Constraints.Min.X)
		}
		r := image.Rectangle{Max: dims.Size}
		switch {
		case on:
			Fill(gtx, Wash(c.Accent, 0.1), r, gtx.Dp(5))
		case click.Hovered():
			Fill(gtx, c.Hover(), r, gtx.Dp(5))
		}
		call.Add(gtx.Ops)
		if gtx.Focused(click) {
			FocusRing(gtx, n.th, dims.Size, gtx.Dp(5))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return dims
	})
}

// Section is App.svelte's fieldset: a rounded border with its legend set into
// the top edge, an icon beside it when there is one.
func (th *Theme) Section(gtx C, legend, glyph string, w layout.Widget) D {
	return th.As(gtx, a11y.Said{Role: a11y.Group, Name: legend}, func(gtx C) D { return th.section(gtx, legend, glyph, w) })
}

func (th *Theme) section(gtx C, legend, glyph string, w layout.Widget) D {
	c := th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	// The legend as wide as its words, or its background hides the whole
	// edge.
	lg := gtx
	lg.Constraints.Min = image.Point{}
	lm := op.Record(gtx.Ops)
	ldims := th.As(lg, a11y.Said{Role: a11y.Hidden}, func(gtx C) D {
		return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					if glyph == "" {
						return D{}
					}
					return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 15, c.Text) })
				}),
				layout.Rigid(th.Label(15, c.Text, legend).Medium().Layout),
			)
		})
	})
	legendCall := lm.Stop()
	top := ldims.Size.Y / 2

	bm := op.Record(gtx.Ops)
	bdims := layout.Inset{Left: 18, Right: 18, Top: unit.Dp(gtx.Metric.PxToDp(ldims.Size.Y)) + 6, Bottom: 18}.Layout(gtx, w)
	bodyCall := bm.Stop()

	size := image.Pt(gtx.Constraints.Max.X, bdims.Size.Y)
	Outline(gtx, c.Border, image.Rect(0, top, size.X, size.Y), gtx.Dp(6), gtx.Dp(1))
	// The legend is set into the border: its background hides the line.
	off := op.Offset(image.Pt(gtx.Dp(10), 0)).Push(gtx.Ops)
	paint.FillShape(gtx.Ops, c.Card, clip.Rect{Max: ldims.Size}.Op())
	legendCall.Add(gtx.Ops)
	off.Pop()
	bodyCall.Add(gtx.Ops)
	return D{Size: size}
}
