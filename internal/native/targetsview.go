package native

import (
	"image"
	"image/color"
	"maps"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The widths of the window's columns, and of the window under which each gives
// way, in dp.
const (
	targetsSide = 200
	targetsPane = 340
	// The two sides are as wide as they are made, within these bounds and what
	// leaves the table targetsTable.
	minTargetsSide = 150
	maxTargetsSide = 420
	minTargetsPane = 280
	maxTargetsPane = 720
	targetsTable   = 420
	// targetsThree is the narrowest window with its three columns: under it
	// the left one is a list to pull down. Under targetsTwo the panel covers
	// the table.
	targetsThree = 1060
	targetsTwo   = 760
)

// targetsOverlay reads and draws the Targets window, and the question it asks
// over itself before deleting.
func (u *ui) targetsOverlay(gtx C, f frame) {
	d := &u.targets
	u.updateTargets(gtx, f)
	if !d.open {
		return
	}
	u.th.Dialog(&d.dlg, u.tr.T("native.targets.title")).WithIcon("target").Large().
		WithHead(func(gtx C) D { return u.targetsHead(gtx, f) }).
		Layout(gtx, func(gtx C) D { return u.targetsBody(gtx, f) }, nil)
	u.th.Menu(&d.menu, u.targetMenuItems(f)).Layout(gtx)
	if d.question != nil {
		u.questionDialog(gtx)
	}
}

// targetsHead is the title bar beside the title: how many there are, the
// search, and what is done to the list.
func (u *ui) targetsHead(gtx C, f frame) D {
	d := &u.targets
	th, tr := u.th, u.tr
	width := gtx.Metric.PxToDp(gtx.Constraints.Max.X)
	count := tr.T("native.targets.count", "count", len(d.book.List), "on", d.tally.on)
	model := u.targetModel()
	search := func(gtx C) D {
		return th.Table(&d.table, model).SearchField(gtx, tr.T("native.targets.search"))
	}
	testing := u.tests.total > 0
	button := func(i int, click *widget.Clickable, least accounts.Role, kind kit.ButtonKind, glyph, label string, off bool) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
				b := th.IconButton(click, glyph).Off(off)
				if width >= 820 {
					b = th.Button(click, kind, label).WithIcon(glyph).Off(off)
				}
				if width >= 820 || !u.may(least) {
					return u.forRole(click, least, b)(gtx)
				}
				return th.Tip(&d.headTips[i], label).Layout(gtx, b.Layout)
			})
		}
	}
	children := []layout.FlexChild{
		layout.Flexed(1, func(gtx C) D {
			if width < 520 {
				return D{}
			}
			return th.Label(13, th.C.Muted, count).Layout(gtx)
		}),
		layout.Rigid(func(gtx C) D {
			// The buttons come first: what they leave is the search's.
			w := unit.Dp(300)
			if width < 820 {
				w = max(90, min(w, width-128-(max(0, min(140, width-400)))))
			}
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(w))
			return search(gtx)
		}),
		layout.Rigid(button(0, &d.importBtn, accounts.Admin, kit.Secondary, "clipboard-list", tr.T("targets.import.button"), d.add.opening)),
		layout.Rigid(button(1, &d.testAll, accounts.Reader, kit.Secondary, "plug", tr.T("targets.testAll"), testing || d.tally.on == 0 || !f.started)),
		layout.Rigid(button(2, &d.addBtn, accounts.Admin, kit.Primary, "plus", tr.T("common.add"), false)),
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// targetsBody is the window under its title: its columns, or those there is
// room for.
func (u *ui) targetsBody(gtx C, f frame) D {
	d := &u.targets
	size := gtx.Constraints.Max
	width := gtx.Metric.PxToDp(size.X)
	d.over = width < targetsTwo
	three := width >= targetsThree
	line := layout.Rigid(func(gtx C) D {
		r := image.Rect(0, 0, gtx.Dp(1), size.Y)
		paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect(r).Op())
		return D{Size: r.Max}
	})
	pane := func(gtx C) D { return u.targetPane(gtx, f) }
	if d.over && (d.showing || d.adding) {
		return pane(gtx)
	}
	// What the window has for each side, the other being as it is: a window
	// made smaller takes from them, and gives it back.
	var left, right int
	if !d.over {
		room := size.X - gtx.Dp(targetsTable)
		if three {
			room -= d.left.widthIn(gtx, targetsSide, gtx.Dp(maxTargetsSide))
		}
		room = max(gtx.Dp(minTargetsPane), room)
		d.right.update(gtx, targetsPane, minTargetsPane, maxTargetsPane, gtx.Metric.PxToDp(room), true)
		right = d.right.widthIn(gtx, targetsPane, room)
	}
	if three {
		room := max(gtx.Dp(minTargetsSide), size.X-gtx.Dp(targetsTable)-right)
		d.left.update(gtx, targetsSide, minTargetsSide, maxTargetsSide, gtx.Metric.PxToDp(room), false)
		left = d.left.widthIn(gtx, targetsSide, room)
	}
	var children []layout.FlexChild
	if three {
		children = append(children, layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(left, size.Y))
			return u.targetLists(gtx)
		}), line)
	}
	children = append(children, layout.Flexed(1, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return u.targetTable(gtx, !three)
	}))
	if !d.over {
		children = append(children, line, layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(right, size.Y))
			return pane(gtx)
		}))
	}
	dims := layout.Flex{}.Layout(gtx, children...)
	if three {
		d.left.between(gtx, u.th, left, size.Y, left)
	}
	if !d.over {
		d.right.between(gtx, u.th, size.X-right-gtx.Dp(1), size.Y, right)
	}
	return dims
}

// targetPane is the panel on the right: the targets being added, those ticked,
// or the one open.
func (u *ui) targetPane(gtx C, f frame) D {
	d := &u.targets
	if d.adding {
		return u.addingView(gtx, f)
	}
	if d.several() {
		return u.bulkView(gtx, f)
	}
	return u.detailView(gtx, f)
}

// paneLayout is a panel: what it holds, scrolling, over what it ends with.
func (u *ui) paneLayout(gtx C, list *widget.List, rows []layout.Widget, footer layout.Widget) D {
	list.Axis = layout.Vertical
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			body := material.List(u.th.Material(), list)
			body.AnchorStrategy = material.Overlay
			return body.Layout(gtx, len(rows), func(gtx C, i int) D {
				in := layout.Inset{Left: 16, Right: 16}
				if i == 0 {
					in.Top = 14
				}
				if i == len(rows)-1 {
					in.Bottom = 16
				}
				return in.Layout(gtx, rows[i])
			})
		}),
		layout.Rigid(func(gtx C) D {
			if footer == nil {
				return D{}
			}
			w := gtx.Constraints.Max.X
			paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Max: image.Pt(w, gtx.Dp(1))}.Op())
			dims := layout.Inset{Left: 16, Right: 16, Top: 12, Bottom: 12}.Layout(gtx, footer)
			dims.Size.X = w
			return dims
		}),
	)
}

// spaced is w with room over it.
func spaced(top unit.Dp, w layout.Widget) layout.Widget {
	return func(gtx C) D { return layout.Inset{Top: top}.Layout(gtx, w) }
}

// paneTitle is a panel's title, what is put at its end after it.
func (u *ui) paneTitle(text string, end layout.Widget) layout.Widget {
	d := &u.targets
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if !d.over || d.adding {
					return D{}
				}
				return layout.Inset{Right: 6}.Layout(gtx, u.th.IconButton(&d.back, "chevron-left").Layout)
			}),
			layout.Flexed(1, u.th.Label(17, u.th.C.Text, text).Bold().Layout),
			layout.Rigid(func(gtx C) D {
				if end == nil {
					return D{}
				}
				return end(gtx)
			}),
		)
	}
}

// paneSection names a part of a panel, by its icon and its title.
func (u *ui) paneSection(glyph, text string, end layout.Widget) layout.Widget {
	return spaced(20, func(gtx C) D {
		return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 15, u.th.C.Accent) }),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, u.th.Label(13, u.th.C.Text, text).Bold().Layout),
				layout.Rigid(func(gtx C) D {
					if end == nil {
						return D{}
					}
					return end(gtx)
				}),
			)
		})
	})
}

// named is a field of a panel under its name, small.
func (u *ui) named(label string, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.th.Label(12, u.th.C.Dimmed, label).Layout),
			layout.Rigid(layout.Spacer{Height: 5}.Layout),
			layout.Rigid(w),
		)
	}
}

// abreast lays fields side by side, each as wide.
func abreast(gap unit.Dp, cells ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		var children []layout.FlexChild
		for i, w := range cells {
			if i > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Width: gap}.Layout))
			}
			children = append(children, layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				if w == nil {
					return D{Size: gtx.Constraints.Min}
				}
				return w(gtx)
			}))
		}
		return layout.Flex{}.Layout(gtx, children...)
	}
}

// removable is a chip that a press on its × takes away.
func (u *ui) removable(gtx C, click *widget.Clickable, label string) D {
	c := u.th.C
	return boxed(gtx, c.Bg, c.Border, 13, func(gtx C) D {
		return layout.Inset{Left: 10, Right: 5, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(220))
					return u.th.Label(12, c.Text, label).Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: 3}.Layout),
				layout.Rigid(func(gtx C) D {
					return u.th.Named(gtx, u.tr.T("native.heard.remove", "name", label), func(gtx C) D { return u.smallIcon(gtx, click, "x", c.Muted) })
				}),
			)
		})
	})
}

// targetMark is a target's state as a mark, which says it by its shape as well
// as by its colour: a disc when it answers, a cross when it does not, a ring
// when it was never asked, a dash when it is switched off.
func (u *ui) targetMark(gtx C, s targetState) D {
	c := u.th.C
	side := gtx.Dp(12)
	box := image.Pt(side, side)
	switch s {
	case targetAnswers:
		r := image.Rectangle{Max: box}.Inset(gtx.Dp(1))
		kit.Fill(gtx, c.Good, r, r.Dx()/2)
	case targetSilent:
		icon.Layout(gtx, "x", 12, c.Bad)
	case targetUntested:
		r := image.Rectangle{Max: box}.Inset(gtx.Dp(2))
		kit.Outline(gtx, c.Muted, r, r.Dx()/2, gtx.Dp(2))
	case targetAsked:
		icon.Layout(gtx, "loader-circle", 12, c.Muted)
	case targetBarred:
		icon.Layout(gtx, "lock", 12, c.Warn)
	case targetOff:
		h := gtx.Dp(2)
		r := image.Rect(gtx.Dp(1), (side-h)/2, side-gtx.Dp(1), (side-h)/2+h)
		paint.FillShape(gtx.Ops, c.Muted, clip.Rect(r).Op())
	}
	return D{Size: box}
}

// targetLists is the left column: the groups, the states there are targets in,
// and the sites once one is named.
func (u *ui) targetLists(gtx C) D {
	d := &u.targets
	c, tr := u.th.C, u.tr
	glyph := func(name string) func(C, bool) D {
		return func(gtx C, on bool) D {
			col := c.Muted
			if on {
				col = c.Accent
			}
			return icon.Layout(gtx, name, 15, col)
		}
	}
	mark := func(s targetState) func(C, bool) D {
		return func(gtx C, _ bool) D { return u.targetMark(gtx, s) }
	}
	title := func(text string, end layout.Widget) layout.Widget {
		return func(gtx C) D {
			return u.tall(gtx, 30, layout.Inset{Left: 10, Right: 2}, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, u.th.Label(12, c.Dimmed, text).Bold().Layout),
					layout.Rigid(func(gtx C) D {
						if end == nil {
							return D{}
						}
						return end(gtx)
					}))
			})
		}
	}
	rows := []layout.Widget{
		title(tr.T("native.targets.groups"), func(gtx C) D {
			if !u.may(accounts.Operator) {
				return D{}
			}
			return u.th.Tip(&d.groupTips[0], tr.T("targets.groups.addGroup")).Layout(gtx, u.th.IconButton(&d.newGroup, "plus").On(d.naming).Layout)
		}),
		u.scopeLine(targetScope{}, tr.T("targets.groups.all"), len(d.book.List), glyph("target")),
	}
	for _, g := range d.book.Groups {
		if d.renaming == g.ID {
			rows = append(rows, u.groupNameField)
			continue
		}
		rows = append(rows, u.scopeLine(targetScope{scopeGroup, g.ID}, g.Name, d.tally.groups[g.ID], glyph("folder")))
	}
	if d.naming {
		rows = append(rows, u.groupNameField)
	}
	rows = append(rows, spaced(12, title(tr.T("native.targets.states"), nil)))
	for _, s := range []struct {
		kind  scopeKind
		state targetState
		n     int
	}{{scopeSilent, targetSilent, d.tally.silent}, {scopeUntested, targetUntested, d.tally.untested}, {scopeOff, targetOff, d.tally.off}} {
		rows = append(rows, u.scopeLine(targetScope{kind: s.kind}, u.scopeName(targetScope{kind: s.kind}), s.n, mark(s.state)))
	}
	if d.tally.barred > 0 {
		rows = append(rows, u.scopeLine(targetScope{kind: scopeBarred}, u.scopeName(targetScope{kind: scopeBarred}), d.tally.barred, mark(targetBarred)))
	}
	if d.tally.placed(len(d.book.List)) {
		rows = append(rows, spaced(12, title(tr.T("native.targets.sites"), nil)))
		for i, s := range d.tally.sites {
			rows = append(rows, u.scopeLine(targetScope{scopeSite, s.name}, u.siteName(i, s.name), s.n, glyph("map-pin")))
		}
		if d.tally.unplaced > 0 {
			rows = append(rows, u.scopeLine(targetScope{kind: scopeUnplaced}, tr.T("native.targets.toPlace"), d.tally.unplaced, glyph("circle-dot")))
		}
	}
	list := material.List(u.th.Material(), &d.side)
	list.AnchorStrategy = material.Overlay
	return list.Layout(gtx, len(rows), func(gtx C, i int) D {
		in := layout.Inset{Left: 10, Right: 10}
		if i == 0 {
			in.Top = 10
		}
		if i == len(rows)-1 {
			in.Bottom = 10
		}
		return in.Layout(gtx, rows[i])
	})
}

// siteName is a site as it is shown: its place in the list in Anonymous Mode,
// where a site says as much as an address.
func (u *ui) siteName(i int, name string) string {
	if u.anon.on {
		return u.tr.T("native.targets.siteNumber", "n", i+1)
	}
	return name
}

// scopeName is what the table shows, in words.
func (u *ui) scopeName(s targetScope) string {
	d, tr := &u.targets, u.tr
	switch s.kind {
	case scopeGroup:
		for _, g := range d.book.Groups {
			if g.ID == s.id {
				return g.Name
			}
		}
	case scopeSilent:
		return tr.T("native.targets.silent")
	case scopeUntested:
		return tr.T("native.targets.untested")
	case scopeOff:
		return tr.T("native.targets.off")
	case scopeBarred:
		return tr.T("native.versions.scope")
	case scopeSite:
		for i, site := range d.tally.sites {
			if site.name == s.id {
				return u.siteName(i, site.name)
			}
		}
	case scopeUnplaced:
		return tr.T("native.targets.toPlace")
	}
	return tr.T("targets.groups.all")
}

// scopeLine is a line of the left column: what it is, its name, how many it
// holds; and on a group of the operator's shown, its name to change and
// itself to delete.
func (u *ui) scopeLine(s targetScope, name string, n int, mark func(C, bool) D) layout.Widget {
	d := &u.targets
	if d.lines == nil {
		d.lines = map[targetScope]*widget.Clickable{}
	}
	click := d.lines[s]
	if click == nil {
		click = new(widget.Clickable)
		d.lines[s] = click
	}
	on := d.scope == s
	own := on && s.kind == scopeGroup && s.id != "default" && u.may(accounts.Operator)
	return func(gtx C) D {
		c := u.th.C
		m := op.Record(gtx.Ops)
		dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return u.th.Among(gtx, &d.lines, click, "", on, func(gtx C) D {
					fg := c.TextLight
					if on {
						fg = c.Text
					}
					label := u.th.Label(13, fg, name)
					if on {
						label = label.Bold()
					}
					d := u.tall(gtx, 32, layout.Inset{Left: 10, Right: 10}, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Min.X = gtx.Dp(15)
								return layout.Center.Layout(gtx, func(gtx C) D { return mark(gtx, on) })
							}),
							layout.Rigid(layout.Spacer{Width: 9}.Layout),
							layout.Flexed(1, label.Layout),
							layout.Rigid(func(gtx C) D {
								if own {
									return D{}
								}
								return layout.Inset{Left: 6}.Layout(gtx, u.th.Label(12, c.Muted, strconv.Itoa(n)).Medium().Layout)
							}),
						)
					})
					pointer.CursorPointer.Add(gtx.Ops)
					return d
				})
			}),
			layout.Rigid(func(gtx C) D {
				if !own {
					return D{}
				}
				return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return u.th.Tip(&d.groupTips[1], u.tr.T("native.targets.renameGroup")).Layout(gtx, func(gtx C) D {
								return u.smallIcon(gtx, &d.editGroup, "pencil", c.Muted)
							})
						}),
						layout.Rigid(func(gtx C) D {
							return u.th.Tip(&d.groupTips[2], u.tr.T("native.targets.dropGroup")).Layout(gtx, func(gtx C) D {
								return u.smallIcon(gtx, &d.dropGroup, "trash-2", c.Muted)
							})
						}),
						layout.Rigid(layout.Spacer{Width: 5}.Layout),
						layout.Rigid(u.th.Label(12, c.Muted, strconv.Itoa(n)).Medium().Layout),
						layout.Rigid(layout.Spacer{Width: 4}.Layout),
					)
				})
			}),
		)
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		switch {
		case on:
			kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.2), r, gtx.Dp(5))
		case click.Hovered():
			kit.Fill(gtx, c.Hover(), r, gtx.Dp(5))
		}
		call.Add(gtx.Ops)
		if gtx.Focused(click) {
			kit.FocusRing(gtx, u.th, dims.Size, gtx.Dp(5))
		}
		return dims
	}
}

// tall lays w in the middle of a line of that height, across the whole width.
func (u *ui) tall(gtx C, height unit.Dp, in layout.Inset, w layout.Widget) D {
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, gtx.Dp(height))
	return layout.W.Layout(gtx, func(gtx C) D {
		return in.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
			return w(gtx)
		})
	})
}

// groupNameField is where a group is named, in its place in the list.
func (u *ui) groupNameField(gtx C) D {
	d := &u.targets
	return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.th.Field(&d.groupName, u.tr.T("targets.groups.namePlaceholder")).Layout),
			layout.Rigid(u.th.IconButton(&d.groupOK, "check").Off(strings.TrimSpace(d.groupName.Text()) == "").Layout),
		)
	})
}

// targetTable is the middle of the window: the left column as a list to pull
// down when there is no room for it, the table, and a line under it.
func (u *ui) targetTable(gtx C, pull bool) D {
	d := &u.targets
	th, tr := u.th, u.tr
	if room := int(gtx.Metric.PxToDp(gtx.Constraints.Max.X)); room != d.room ||
		!d.table.Resizing() && !maps.Equal(d.fitted, d.table.Widths()) {
		d.chooseColumns(room)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if !pull {
				return D{}
			}
			return layout.Inset{Left: 12, Right: 12, Top: 10, Bottom: 10}.Layout(gtx, u.scopeSelect)
		}),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			// The title bar's search field has found the rows already.
			if d.table.Shown() == 0 {
				text := tr.T("native.targets.noneHere")
				switch {
				case len(d.book.List) > 0:
				case u.may(accounts.Admin):
					text = tr.T("native.targets.none")
				default:
					text = tr.T("native.team.noTarget")
				}
				return layout.Center.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(360))
					return th.Label(13, th.C.Muted, text).Wrapped(4).Layout(gtx)
				})
			}
			dims := th.Table(&d.table, u.targetModel()).Layout(gtx)
			u.columnsButton(gtx, dims.Size)
			return dims
		}),
		layout.Rigid(u.targetStatus),
	)
}

// scopeSelect is the left column in a narrow window.
func (u *ui) scopeSelect(gtx C) D {
	d := &u.targets
	d.offered = append(d.offered[:0], targetScope{})
	names := []string{u.scopeName(targetScope{}) + " · " + strconv.Itoa(len(d.book.List))}
	put := func(s targetScope, n int) {
		d.offered = append(d.offered, s)
		names = append(names, u.scopeName(s)+" · "+strconv.Itoa(n))
	}
	for _, g := range d.book.Groups {
		put(targetScope{scopeGroup, g.ID}, d.tally.groups[g.ID])
	}
	put(targetScope{kind: scopeSilent}, d.tally.silent)
	put(targetScope{kind: scopeUntested}, d.tally.untested)
	put(targetScope{kind: scopeOff}, d.tally.off)
	if d.tally.barred > 0 {
		put(targetScope{kind: scopeBarred}, d.tally.barred)
	}
	for _, s := range d.tally.sites {
		put(targetScope{scopeSite, s.name}, s.n)
	}
	if d.tally.placed(len(d.book.List)) && d.tally.unplaced > 0 {
		put(targetScope{kind: scopeUnplaced}, d.tally.unplaced)
	}
	if !d.scopes.Open() {
		d.scopes.Selected = 0
		for i, s := range d.offered {
			if s == d.scope {
				d.scopes.Selected = i
			}
		}
	}
	return u.th.Select(&d.scopes, names...).Wide(320).Called(u.tr.T("native.dash.only")).Layout(gtx)
}

// targetStatus is the line under the table: what is under way, what is chosen,
// or what the table answers to.
func (u *ui) targetStatus(gtx C) D {
	d := &u.targets
	th, tr := u.th, u.tr
	all, ticks := len(d.book.List), len(d.chosen())
	text := ""
	switch {
	case u.tests.total > 1:
		text = tr.T("native.targets.testing", "done", u.tests.done, "total", u.tests.total)
	case all == 0:
	case ticks > 0:
		text = tr.T("native.targets.statusChosen", "count", ticks, "total", all)
	case d.adding:
		text = tr.T("native.targets.statusAdding", "count", all)
	case len(d.rows) < all || d.table.Search.Len() > 0:
		text = tr.T("native.targets.statusSome", "count", min(len(d.rows), d.table.Shown()), "total", all)
	default:
		text = tr.T("native.targets.statusAll", "count", all)
	}
	line := gtx.Dp(1)
	paint.FillShape(gtx.Ops, th.C.Border, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, line)}.Op())
	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Label(12, th.C.Muted, text).Wrapped(2).Layout),
			only(d.table.Shown() > 0, layout.Rigid(th.Button(&d.csv, kit.Tertiary, "CSV").WithIcon("download").Smaller().Layout)),
			layout.Rigid(func(gtx C) D {
				if !d.over || ticks == 0 {
					return D{}
				}
				return th.Button(&d.openPane, kit.Secondary, tr.T("native.targets.editChosen", "count", ticks)).Smaller().Layout(gtx)
			}),
		)
	})
}

// stateText is a target's state in a word: how long it took to answer, when it
// did.
func (u *ui) stateText(t app.Target) string {
	tr := u.tr
	switch u.stateOf(t) {
	case targetOff:
		return tr.T("native.targets.stateOff")
	case targetUntested:
		return tr.T("native.targets.stateNever")
	case targetSilent:
		return tr.T("native.targets.stateSilent")
	case targetAsked:
		return tr.T("native.targets.stateAsked")
	case targetBarred:
		return tr.T("native.versions.state")
	}
	return tookText(u.checkOf(t.Address).Took)
}

func tookText(d time.Duration) string { return strconv.FormatInt(max(1, d.Milliseconds()), 10) + " ms" }

// accessText is what a target is asked with, by its name.
func (u *ui) accessText(a app.TargetAccess) string {
	name := a.Name
	switch a.Ref {
	case "default":
		name = u.tr.T("native.targets.default")
	case "":
		name = u.tr.T("native.targets.own")
	}
	return name + " · " + a.Version
}

// placeText is a place in a line: the site and the two closest things known
// of it, or the whole of it.
func (u *ui) placeText(p app.TargetPlace, whole bool) string {
	tr := u.tr
	// A number alone does not say what it numbers.
	say := func(label, v string) string {
		if v == "" || strings.IndexFunc(v, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return v
		}
		return label + " " + v
	}
	unit := p.Unit
	if unit != "" && unit[0] >= '0' && unit[0] <= '9' {
		unit = "U" + unit
	}
	var in []string
	for _, s := range []string{
		say(tr.T("native.targets.building"), p.Building), say(tr.T("native.targets.floor"), p.Floor),
		say(tr.T("native.targets.room"), p.Room), say(tr.T("native.targets.rack"), p.Rack), unit,
	} {
		if s != "" {
			in = append(in, s)
		}
	}
	if !whole && len(in) > 2 {
		in = in[len(in)-2:]
	}
	if p.Site != "" {
		in = append([]string{say(tr.T("native.targets.site"), p.Site)}, in...)
	}
	return strings.Join(in, " · ")
}

// targetModel is the table's.
func (u *ui) targetModel() kit.TableModel {
	d := &u.targets
	head := func(c int) kit.TableColumn {
		out := kit.TableColumn{ID: targetColumnIDs[c], Title: u.columnTitle(c), Width: unit.Dp(targetColumns[c])}
		switch c {
		case colTick:
			out.Tick, out.NoSort = true, true
		case colName:
			out.Grow = 1
		case colAddress:
			out.Mono, out.Grow = true, 0.6
		case colPlace:
			out.Grow = 2.4
		case colAsset:
			out.Grow, out.Mono = 0.5, true
		case colGroup, colVendor, colModel:
			out.Grow = 0.5
		case colAccess:
			out.Grow = 0.6
		}
		return out
	}
	m := kit.TableModel{Rows: len(d.rows), Version: d.version, Key: func(row int) any { return d.rows[row].Address }}
	for _, c := range d.cols {
		m.Columns = append(m.Columns, head(c))
	}
	if n := len(m.Columns); n > 0 {
		m.Columns[n-1].Width += columnsCorner // the button's, over its header
	}
	m.Blank = func(row, col int) bool { return u.targetText(d.rows[row], d.cols[col]) == "" }
	m.Text = func(row, col int) string { return u.targetText(d.rows[row], d.cols[col]) }
	m.SortKey = func(row, col int) string {
		t := d.rows[row]
		switch c := d.cols[col]; c {
		case colState:
			s := u.stateOf(t)
			return strconv.Itoa(int(s)) + " " + strconv.FormatInt(u.checkOf(t.Address).Took.Milliseconds(), 10)
		case colAddress:
			return addressOrder(t.Address)
		case colPlace, colAsset, colName, colGroup, colAccess:
			return strings.ToLower(u.targetText(t, c))
		default:
			return u.factKey(t, c)
		}
	}
	m.Also = func(row int) []string {
		// What Anonymous Mode hides is not found either.
		if u.anon.on {
			return nil
		}
		t := d.rows[row]
		p := d.book.Place(t.Address)
		c := u.checkOf(t.Address)
		return []string{t.Label, t.Address, u.groupName(t.Address), u.placeText(p, true), d.book.Asset(t.Address), p.Notes, c.Name}
	}
	m.Cell = func(gtx C, row, col int) D { return u.targetCell(gtx, d.rows[row], d.cols[col]) }
	return m
}

func (u *ui) groupName(address string) string {
	d := &u.targets
	id := d.book.GroupOf(address)
	for _, g := range d.book.Groups {
		if g.ID == id {
			return g.Name
		}
	}
	return ""
}

func (u *ui) targetText(t app.Target, c int) string {
	d := &u.targets
	switch c {
	case colState:
		return u.stateText(t)
	case colName:
		if u.anon.on {
			return u.anon.shownAddr(t.Address)
		}
		return t.Label
	case colAddress:
		return u.anon.shownAddr(t.Address)
	case colPlace:
		return u.anon.shownSecret(u.placeText(d.book.Place(t.Address), false))
	case colAsset:
		return u.anon.shownSecret(d.book.Asset(t.Address))
	case colGroup:
		return u.groupName(t.Address)
	case colAccess:
		return u.accessText(d.book.Access(t.Address))
	}
	return u.factText(t, c)
}

// targetCell draws a cell of the table; a target switched off is dimmed.
func (u *ui) targetCell(gtx C, t app.Target, col int) D {
	c, th := u.th.C, u.th
	text := u.targetText(t, col)
	fg := func(on color.NRGBA) color.NRGBA {
		if !t.Enabled {
			return c.Muted
		}
		return on
	}
	switch col {
	case colState:
		s := u.stateOf(t)
		ink := c.TextLight
		switch s {
		case targetSilent:
			ink = c.Bad
		case targetBarred:
			ink = c.Warn
		case targetOff, targetAsked, targetUntested:
			ink = c.Muted
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.targetMark(gtx, s) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Label(13, ink, text).Layout),
			layout.Rigid(func(gtx C) D { return u.maintenanceMark(gtx, "targets", t.Address) }),
		)
	case colName:
		return th.Label(13, fg(c.Text), text).Bold().Layout(gtx)
	case colAddress, colAsset:
		return th.Code(13, fg(c.TextLight), text).Layout(gtx)
	case colPlace:
		if text == "" {
			return th.Label(13, c.Muted, u.tr.T("native.targets.unplaced")).Layout(gtx)
		}
	case colKind, colAlerts:
		return u.factCell(gtx, t.Address, col, fg(c.TextLight), text)
	}
	return th.Label(13, fg(c.TextLight), text).Layout(gtx)
}

// questionDialog asks before deleting a group or targets.
func (u *ui) questionDialog(gtx C) {
	d := &u.targets
	th, tr := u.th, u.tr
	text := tr.T("targets.groups.deleteConfirm")
	switch n := len(d.question.doomed); {
	case n == 1:
		text = tr.T("native.targets.deleteOne", "name", u.shownName(d.question.doomed[0]))
	case n > 1:
		text = tr.T("native.targets.deleteSeveral", "count", n)
	}
	th.Dialog(&d.questionDlg, tr.T("common.confirm")).WithIcon("trash-2").Wide(440).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, text).Wrapped(5).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.no, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&d.yes, kit.Danger, tr.T("common.delete")).WithIcon("trash-2").Layout),
			)
		})
}

// shownName is a target as it is called: its name, else its address; in
// Anonymous Mode the address's own.
func (u *ui) shownName(address string) string {
	t, _ := u.targets.find(address)
	return u.anon.shownAs(address, cmpOr(t.Label, address))
}
