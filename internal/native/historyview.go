package native

import (
	"image"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// historyPageView is HistoryPanel.svelte: the title and its actions, the
// selection's or the comparison's bar, the filters, the sort, a page of the
// history, and the pages.
func (u *ui) historyPageView(gtx C) D {
	u.historyUpdate(gtx)
	p := &u.history
	shown := p.filtered()
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.historyHeader), gap}
	if p.diffMode {
		parts = append(parts, layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "square", 13, u.th.C.Muted) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(1, u.th.Label(12, u.th.C.Muted, u.tr.T("history.diffHint")).Wrapped(2).Layout),
			)
		}), gap)
	}
	if p.selectMode {
		parts = append(parts, layout.Rigid(u.historyBulkBar), gap)
	}
	parts = append(parts,
		layout.Rigid(func(gtx C) D { return u.historyFilters(gtx, len(shown)) }), gap,
		layout.Rigid(u.sortBar), gap,
		layout.Flexed(1, func(gtx C) D { return u.historyList(gtx, shown) }),
	)
	if pages(len(shown)) > 1 {
		parts = append(parts, gap, layout.Rigid(func(gtx C) D { return u.pager(gtx, len(shown)) }))
	}
	dims := layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
	})
	if p.diff != nil {
		u.diffDialog(gtx)
	}
	if p.export != nil {
		u.historyExportDialog(gtx)
	}
	if p.clearAsked {
		u.clearHistoryDialog(gtx)
	}
	return dims
}

// historyHeader is .header: how many entries there are, and the actions.
func (u *ui) historyHeader(gtx C) D {
	p := &u.history
	th, tr := u.th, u.tr
	sel, diff := tr.T("history.selectMode"), tr.T("history.diffMode")
	if p.selectMode {
		sel = tr.T("history.exitSelect")
	}
	if p.diffMode {
		diff = tr.T("history.exitDiff")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, th.Label(17, th.C.Text, tr.T("history.title", "count", len(p.entries))).Bold().Layout),
		layout.Rigid(th.Button(&p.selectBtn, kit.Tertiary, sel).WithIcon("check-square").On(p.selectMode).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&p.diffBtn, kit.Tertiary, diff).On(p.diffMode).Layout),
		layout.Rigid(func(gtx C) D {
			if !p.diffMode || p.diffA == nil || p.diffB == nil {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, th.Button(&p.compareBtn, kit.Primary, tr.T("history.compare")).Layout)
		}),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&p.exportBtn, kit.Tertiary, tr.T("common.export")).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(u.forRole(&p.clearBtn, accounts.Admin, th.Button(&p.clearBtn, kit.Danger, tr.T("history.clearAll")))),
	)
}

// historyBulkBar is .bulk-bar: what is selected, and what can be done to it.
func (u *ui) historyBulkBar(gtx C) D {
	p := &u.history
	th, tr := u.th, u.tr
	c := th.C
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		remove := th.Button(&p.deleteSel, kit.Danger, tr.T("history.deleteSelected")).WithIcon("trash-2").Smaller().Off(len(p.selected) == 0)
		forget := remove.Layout
		if !u.mayForgetAll() {
			forget = u.notFor(&p.deleteSel, tr.T("native.history.ownOnly"), remove.Off(true).Layout)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Label(13, c.Text, tr.T("history.selectedCount", "count", len(p.selected))).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(th.Button(&p.selectAll, kit.Ghost, tr.T("history.selectAll")).Smaller().Layout),
			layout.Rigid(th.Button(&p.selectNone, kit.Ghost, tr.T("history.clearSelection")).Smaller().Off(len(p.selected) == 0).Layout),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(th.Button(&p.exportSel, kit.Tertiary, tr.T("history.exportSelected")).WithIcon("download").Smaller().Off(len(p.selected) == 0).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(forget),
		)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.1), r, gtx.Dp(4))
	kit.Outline(gtx, kit.Mix(c.Accent, c.Bg, 0.5), r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// historyFilters is .filters: the search, the operation, the status, and
// how many entries they leave.
func (u *ui) historyFilters(gtx C, n int) D {
	p := &u.history
	th, tr := u.th, u.tr
	ops := append([]string{tr.T("history.all")}, historyOps...)
	return u.rows(gtx, 8,
		th.Field(&p.search, tr.T("history.searchPlaceholder")).WithIcon("search").Layout,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return u.inline(gtx, tr.T("history.operationFilter"), th.Select(&p.opSel, ops...).Wide(150).Layout)
				}),
				layout.Rigid(layout.Spacer{Width: 16}.Layout),
				layout.Rigid(func(gtx C) D {
					return u.inline(gtx, tr.T("history.statusFilter"),
						th.Select(&p.statusSel, tr.T("history.all"), tr.T("common.success"), tr.T("common.error")).Wide(150).Layout)
				}),
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Label(12, th.C.Muted, tr.T("history.nResults", "count", n)).Layout),
			)
		},
	)
}

// sortBar is .sort-bar: the field sorted by, its direction marked.
func (u *ui) sortBar(gtx C) D {
	p := &u.history
	th, tr := u.th, u.tr
	items := []func(C) D{th.Label(12, th.C.Muted, tr.T("history.sortBy")).Layout}
	for i, s := range historySorts {
		on := p.sortKey == s.key || p.sortKey == "" && s.key == "timestamp"
		items = append(items, func(gtx C) D {
			b := th.Button(&p.sorts[i], kit.Ghost, tr.T(s.label)).Smaller().On(on)
			if on {
				glyph := "chevron-down"
				if p.sortAsc {
					glyph = "chevron-up"
				}
				b = b.WithIcon(glyph)
			}
			return b.Layout(gtx)
		})
	}
	return kit.Flow(gtx, 6, items...)
}

// historyList is .history-container: a page of the entries, or why there
// are none.
func (u *ui) historyList(gtx C, shown []*histEntry) D {
	p := &u.history
	th, tr := u.th, u.tr
	c := th.C
	if len(shown) == 0 {
		key := "history.empty"
		if strings.TrimSpace(p.search.Text()) != "" || p.opSel.Selected != 0 || p.statusSel.Selected != 0 {
			key = "history.noMatchFilter"
		}
		if p.loading {
			key = "common.loading"
		}
		return th.Card(gtx, 24, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, tr.T(key)).Layout)
		})
	}
	from := min(p.page*historyPageSize, len(shown))
	page := shown[from:min(from+historyPageSize, len(shown))]
	p.list.Axis = layout.Vertical
	r := image.Rectangle{Max: gtx.Constraints.Max}
	kit.Fill(gtx, c.Card, r, gtx.Dp(4))
	th.Rows(gtx, &p.list, len(page), func(i int) event.Tag { return &page[i].head }, func(gtx C, i int) D {
		return u.entryView(gtx, page[i])
	})
	kit.Outline(gtx, c.Border, r, gtx.Dp(4), gtx.Dp(1))
	return D{Size: r.Max}
}

// pager is .history-pagination.
func (u *ui) pager(gtx C, n int) D {
	p := &u.history
	th, tr := u.th, u.tr
	return layout.Center.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return th.Tip(new(kit.Tip), tr.T("common.previous")).Layout(gtx, th.IconButton(&p.prev, "chevron-left").Off(p.page == 0).Layout)
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(th.Label(13, th.C.TextLight, count(p.page+1)+" / "+count(pages(n))).Layout),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(th.IconButton(&p.next, "chevron-right").Off(p.page >= pages(n)-1).Layout),
		)
	})
}

// opIcons are getOperationIcon's.
var opIcons = map[string]string{
	"GET": "download", "SET": "upload", "GETNEXT": "arrow-right-to-line", "GETBULK": "layers", "WALK": "footprints",
}

// entryView is HistoryEntry.svelte: its header, and its details once open.
func (u *ui) entryView(gtx C, e *histEntry) D {
	p := &u.history
	th, tr := u.th, u.tr
	c := th.C
	opCol := u.opColour(e.op)
	name, _ := u.historyName(e.oid)
	badge, state, badgeTip := u.valueBadge(e)
	selected := p.selectMode && p.selected[e.id]
	picked := ""
	if p.diffMode {
		switch e {
		case p.diffA:
			picked = "A"
		case p.diffB:
			picked = "B"
		}
	}
	header := func(gtx C) D {
		head := func(gtx C, w layout.Widget) D { return th.Folding(gtx, &e.head, e.open, w) }
		if p.selectMode || p.diffMode {
			head = func(gtx C, w layout.Widget) D {
				return th.Ticked(gtx, &e.head, selected || picked != "", "", func(gtx C) D { return e.head.Layout(gtx, w) })
			}
		}
		return head(gtx, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 12, Right: 8, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				children := []layout.FlexChild{}
				switch {
				case p.selectMode:
					children = append(children, layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return u.tickMark(gtx, selected) })
					}))
				case p.diffMode:
					children = append(children, layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D { return u.diffMark(gtx, picked, e.diffable()) })
					}))
				}
				chevron := "chevron-right"
				if e.open {
					chevron = "chevron-down"
				}
				fixed := func(w unit.Dp, wg layout.Widget) layout.FlexChild {
					return layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = 0, gtx.Dp(w)
						dims := layout.Inset{Right: 8}.Layout(gtx, wg)
						dims.Size.X = gtx.Constraints.Max.X
						return dims
					})
				}
				children = append(children,
					fixed(20, func(gtx C) D { return icon.Layout(gtx, chevron, 13, c.Muted) }),
					fixed(22, func(gtx C) D { return icon.Layout(gtx, cmpOr(opIcons[e.op], "file"), 14, opCol) }),
					fixed(84, func(gtx C) D { return u.opBadge(gtx, e.op, c.Cell) }),
					fixed(150, th.Label(12, c.Muted, eventTime(e.ts)).Layout),
					layout.Flexed(1, func(gtx C) D {
						// Its whole column, whatever the name's length, or what
						// follows moves from one entry to the next.
						w := gtx.Constraints.Max.X
						gtx.Constraints.Min.X = 0
						dims := layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
							return th.Tip(&e.nameTip, e.oid).Layout(gtx, th.Code(12, c.Name, name).Layout)
						})
						dims.Size.X = w
						return dims
					}),
					// The badge is centred in a column of its own, wider than
					// the name's, as .entry-header's grid gives it: the columns
					// after it then line up from one entry to the next.
					layout.Flexed(1.6, func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Constraints.Max.X
						return layout.Inset{Right: 10}.Layout(gtx, func(gtx C) D {
							return layout.Center.Layout(gtx, func(gtx C) D {
								return th.Tip(&e.badgeTip, badgeTip).Layout(gtx, func(gtx C) D { return u.valuePill(gtx, badge, state) })
							})
						})
					}),
					only(u.team.now.Joined, fixed(100, th.Label(12, c.TextLight, u.person(e.by)).Layout)),
					fixed(90, th.Label(12, c.Muted, tr.T("app.status.targets", "count", len(e.targets))).Layout),
					fixed(70, th.Label(12, c.Muted, durationText(e.duration)).Layout),
					fixed(26, func(gtx C) D {
						if e.success {
							return icon.Layout(gtx, "check", 15, c.Good)
						}
						return icon.Layout(gtx, "x", 15, c.Bad)
					}),
					layout.Rigid(func(gtx C) D {
						if !u.mayForget(e) {
							return D{Size: image.Pt(gtx.Dp(smallIconSize), 0)}
						}
						return th.Tip(&e.delTip, tr.T("history.deleteEntry")).Layout(gtx, func(gtx C) D {
							return u.smallIcon(gtx, &e.del, "trash-2", c.Muted)
						})
					}),
				)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			})
			call := m.Stop()
			r := image.Rectangle{Max: dims.Size}
			bg := c.Cell
			switch {
			case selected || picked != "":
				bg = kit.Mix(c.Accent, c.Cell, 0.14)
			case p.flash == e.id && gtx.Now.Before(p.flashUntil):
				left := float64(p.flashUntil.Sub(gtx.Now)) / float64(flashFor)
				bg = kit.Mix(c.Accent, c.Cell, 0.3*left)
				gtx.Execute(op.InvalidateCmd{})
			}
			kit.Fill(gtx, bg, r, 0)
			if e.head.Hovered() {
				kit.Fill(gtx, c.Hover(), r, 0)
			}
			call.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			return dims
		})
	}
	rows := []layout.FlexChild{layout.Rigid(header)}
	if e.open {
		rows = append(rows, layout.Rigid(func(gtx C) D { return u.entryDetails(gtx, e) }))
	}
	m := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	call := m.Stop()
	call.Add(gtx.Ops)
	kit.Fill(gtx, opCol, image.Rect(0, 0, gtx.Dp(3), dims.Size.Y), 0)
	kit.Fill(gtx, c.Border, image.Rect(0, dims.Size.Y-gtx.Dp(1), dims.Size.X, dims.Size.Y), 0)
	return dims
}

// valuePill is .value-badge: the value or the count in the accent, an error
// in red, nothing muted, each bordered as the stylesheet borders it.
func (u *ui) valuePill(gtx C, text string, state kit.State) D {
	c := u.th.C
	col := c.Kind(state)
	tint := kit.Mix(col, c.Cell, 0.14)
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, u.th.Code(12, c.OnTint(col, tint), text).Layout)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, tint, r, gtx.Dp(4))
	kit.Outline(gtx, kit.Mix(col, c.Cell, 0.4), r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// tickMark is .select-checkbox.
func (u *ui) tickMark(gtx C, on bool) D {
	c := u.th.C
	s := gtx.Dp(18)
	r := image.Rect(0, 0, s, s)
	if on {
		kit.Fill(gtx, c.Fill, r, gtx.Dp(4))
		defer op.Offset(image.Pt(gtx.Dp(2), gtx.Dp(2))).Push(gtx.Ops).Pop()
		icon.Layout(gtx, "check", 14, c.OnFill)
	} else {
		kit.Outline(gtx, c.Muted, r, gtx.Dp(4), gtx.Dp(2))
	}
	return D{Size: image.Pt(s, s)}
}

// diffMark is .diff-checkbox: A or B once picked, faint where the entry
// cannot be compared.
func (u *ui) diffMark(gtx C, picked string, ok bool) D {
	c := u.th.C
	s := gtx.Dp(20)
	r := image.Rect(0, 0, s, s)
	edge := c.Muted
	if !ok {
		edge = kit.Mix(c.Muted, c.Cell, 0.35)
	}
	if picked != "" {
		kit.Fill(gtx, c.Fill, r, gtx.Dp(4))
		return layout.Stack{Alignment: layout.Center}.Layout(gtx,
			layout.Expanded(func(gtx C) D { return D{Size: image.Pt(s, s)} }),
			layout.Stacked(u.th.Label(12, c.OnFill, picked).Bold().Layout),
		)
	}
	kit.Outline(gtx, edge, r, gtx.Dp(4), gtx.Dp(2))
	return D{Size: image.Pt(s, s)}
}

// entryDetails is .entry-details: what was asked, of whom, and what came
// back, as Operations draws it.
func (u *ui) entryDetails(gtx C, e *histEntry) D {
	th, tr := u.th, u.tr
	c := th.C
	name, _ := u.historyName(e.oid)
	labels := u.traps.labels
	var shown, titles []string
	for _, t := range e.targets {
		shown = append(shown, u.anon.shownTarget(labels, t))
		titles = append(titles, u.anon.shownAddr(t))
	}
	rows := []layout.Widget{
		u.field(tr.T("nodeDetails.name"), th.Code(13, c.Name, name).Layout, nil),
		u.field(tr.T("nodeDetails.oid"), th.Code(13, c.Text, e.oid).Layout, &e.copyOID),
		u.field(tr.T("history.targets")+":", func(gtx C) D {
			return th.Tip(&e.targetsTip, strings.Join(titles, ", ")).Layout(gtx,
				th.Code(13, c.Text, strings.Join(shown, ", ")).Wrapped(4).Layout)
		}, nil),
		u.field(tr.T("common.version")+":", th.Label(13, c.Text, e.version).Layout, nil),
	}
	if e.op == "SET" {
		rows = append(rows,
			u.field(tr.T("common.value")+":", th.Code(13, c.Text, e.value).Wrapped(6).Layout, &e.copyValue),
			u.field(tr.T("common.type")+":", th.Label(13, c.Text, e.valueType).Layout, nil))
	}
	if e.op == "WALK" && e.total > 0 {
		rows = append(rows, u.field(tr.T("common.results")+":", th.Label(13, c.Text, count(e.total)).Layout, nil))
	}
	if e.err != "" {
		rows = append(rows, u.field(tr.T("history.error")+":", th.Label(13, c.Bad, e.err).Wrapped(6).Layout, nil))
	}
	if e.shown != nil {
		for _, card := range e.shown.cards {
			rows = append(rows, func(gtx C) D { return u.resultCardView(gtx, card) })
		}
	} else if e.reading {
		rows = append(rows, th.Label(13, c.Muted, tr.T("common.loading")).Layout)
	}
	return layout.Inset{Left: 32, Right: 16, Top: 8, Bottom: 14}.Layout(gtx, func(gtx C) D {
		return u.rows(gtx, 8, rows...)
	})
}

// clearHistoryDialog asks before the whole history goes.
func (u *ui) clearHistoryDialog(gtx C) {
	p := &u.history
	th, tr := u.th, u.tr
	th.Dialog(&p.clearDlg, tr.T("history.clearAll")).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, tr.T("history.clearConfirm")).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&p.clearNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&p.clearYes, kit.Danger, tr.T("history.clearAll")).WithIcon("trash-2").Layout),
			)
		})
}
