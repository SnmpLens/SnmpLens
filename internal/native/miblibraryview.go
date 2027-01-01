package native

import (
	"image"
	"strconv"
	"strings"

	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// The MIB tab (MibTabPanel.svelte): the Library or the Editor, and the
// Library drawn as MibLibraryPanel.svelte draws it — the search and its
// scope, the states, the list of modules beside the module shown.

// libSplit is the width below which the list and the module are drawn one
// above the other: the grid's two minimums and its gap.
const libSplit = 620

func (u *ui) mibTabPage(gtx C) D {
	u.updateLibrary(gtx)
	p := &u.lib
	th, tr := u.th, u.tr
	views := func(gtx C) D {
		return th.Segmented(&p.views, tr.T("mibLibrary.viewLibrary"), tr.T("mibLibrary.viewEditor")).WithIcons("layers", "pencil").Called(tr.T("native.heard.views")).Layout(gtx)
	}
	dims := layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		if p.editor {
			return u.editorPage(gtx, views)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(views),
					layout.Flexed(1, layout.Spacer{Width: 8}.Layout),
					layout.Rigid(func(gtx C) D {
						return th.Tip(&u.imp.libraryTip, tr.T("mibImport.hint")).Layout(gtx, u.importButton(&u.imp.library, kit.Secondary))
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(u.libraryToolbar),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Rigid(u.libraryStates),
			layout.Rigid(u.libraryHints),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(1, u.libraryBody),
		)
	})
	u.libraryOverlays(gtx)
	return dims
}

// libraryOverlays are the Library's dialogs, over the whole window.
func (u *ui) libraryOverlays(gtx C) {
	p := &u.lib
	if p.confirm != nil {
		u.switchOffDialog(gtx)
	}
	u.fetchReportOverlay(gtx)
	if d := &p.detail; d.diagram.big != nil {
		row, info := u.shownModule()
		if row == nil {
			d.diagram.big = nil
			return
		}
		u.diagramOverlay(gtx, &d.diagram, d.graph, row.Module, detailImports(row, info, d), detailStatus(row))
	}
}

func (u *ui) switchOffDialog(gtx C) {
	p := &u.lib
	th, tr := u.th, u.tr
	th.Dialog(&p.confirmDlg, tr.T("mibLibrary.switchOff")).WithIcon("eye-off").Wide(520).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(13, th.C.Text, tr.T("mibLibrary.switchOffConfirm",
				"count", len(p.confirmIn), "modules", strings.Join(p.confirmIn, ", "))).Wrapped(12).Layout)
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&p.confirmNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(&p.confirmYes, kit.Danger, tr.T("mibLibrary.switchOff")).Layout),
			)
		})
}

// libraryToolbar is the search, the vendor, the scope and the source.
func (u *ui) libraryToolbar(gtx C) D {
	p := &u.lib
	th, tr := u.th, u.tr
	c := th.C
	busy := p.searching || u.mib.loading || p.fetching != ""
	children := []layout.FlexChild{
		layout.Flexed(1, th.Field(&p.text, tr.T("mibLibrary.searchPlaceholder")).WithIcon("search").Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Field(&p.vendor, tr.T("mibLibrary.vendorPlaceholder")).Wide(180).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Segmented(&p.scope, tr.T("mibLibrary.scope.library"), tr.T("mibLibrary.scope.sources")).WithIcons("", "package").Called(tr.T("native.dash.only")).Layout),
	}
	if p.sourcesOn {
		shown := p.shownSources(u.app.MibSources())
		if len(shown) > 1 {
			names := []string{tr.T("mibLibrary.scope.everySource")}
			p.sourceIDs = []string{""}
			for _, s := range shown {
				names = append(names, s.Name)
				p.sourceIDs = append(p.sourceIDs, s.ID)
			}
			children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Select(&p.source, names...).Wide(170).Called(tr.T("mibLibrary.scope.source")).Layout))
		}
	}
	if busy {
		children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "loader-circle", 15, c.Muted) }))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// libraryStates are the state chips, each with its count: a state with no
// module is not offered unless it is the one chosen.
func (u *ui) libraryStates(gtx C) D {
	p := &u.lib
	th, tr := u.th, u.tr
	c := th.C
	count := func(n int) layout.Widget { return th.Label(11, c.Muted, strconv.Itoa(n)).Layout }
	ws := []func(C) D{func(gtx C) D {
		return u.chip(gtx, clickOf(p.chips, ""), tr.T("mibLibrary.allStates"), p.state == "", c.Accent, false, count(totalOf(p.counts)))
	}}
	for _, s := range libStates {
		if p.counts[s] == 0 && p.state != s {
			continue
		}
		col := libStateColour(c, s)
		ws = append(ws, func(gtx C) D {
			return u.chip(gtx, clickOf(p.chips, s), tr.T(libStateKey+s), p.state == s, col, true, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, libStateIcons[s], 12, col) }),
					layout.Rigid(layout.Spacer{Width: 4}.Layout),
					layout.Rigid(count(p.counts[s])),
				)
			})
		})
	}
	return kit.Flow(gtx, 6, ws...)
}

// libraryHints are the lines under the states: an OID searched, the sources
// asked, a fetch running, the names being read.
func (u *ui) libraryHints(gtx C) D {
	p := &u.lib
	th, tr := u.th, u.tr
	c := th.C
	hint := func(s string) func(C) D {
		return func(gtx C) D { return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, c.Muted, s).Wrapped(3).Layout) }
	}
	var ws []func(C) D
	if p.oid != "" {
		ws = append(ws, hint(tr.T("mibLibrary.oidQuery", "oid", p.oid)))
	}
	if p.sourcesOn && !p.searching && p.failure == "" {
		if p.asked == 0 {
			ws = append(ws, func(gtx C) D {
				return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Label(12, c.Warn, tr.T("mibLibrary.scope.noneAsked")).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx C) D { return u.link(gtx, &p.settings, "", tr.T("mibFinder.openSettings")) }),
					)
				})
			})
		} else {
			ws = append(ws, hint(tr.T("mibLibrary.scope.asked", "count", p.asked, "date", firstN(p.indexBuilt, 10))))
		}
	}
	if p.fetching != "" {
		ws = append(ws, hint(tr.T("mibLibrary.fetch.running", "module", p.fetching)))
	}
	if p.symbols == "reading" {
		ws = append(ws, hint(tr.T("mibLibrary.symbols.reading")))
	}
	return u.stack(gtx, 0, ws)
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// libraryBody is the list beside the module, or above it when the page is
// narrow.
func (u *ui) libraryBody(gtx C) D {
	list := func(gtx C) D { return u.libraryPane(gtx, u.libraryList) }
	detail := func(gtx C) D { return u.libraryPane(gtx, u.libraryDetail) }
	if gtx.Constraints.Max.X < gtx.Dp(libSplit) {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Flexed(2, list),
			layout.Rigid(layout.Spacer{Height: 8}.Layout),
			layout.Flexed(3, detail),
		)
	}
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(2, list),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Flexed(3, detail),
	)
}

// libraryPane is .list-pane and .detail-pane: a framed card the size it is
// given.
func (u *ui) libraryPane(gtx C, w layout.Widget) D {
	c := u.th.C
	gtx.Constraints.Min = gtx.Constraints.Max
	r := image.Rectangle{Max: gtx.Constraints.Max}
	kit.Fill(gtx, c.Card, r, gtx.Dp(6))
	st := clip.Rect(r).Push(gtx.Ops)
	w(gtx)
	st.Pop()
	kit.Corners(gtx, c.Bg, r, gtx.Dp(6))
	kit.Outline(gtx, c.Border, r, gtx.Dp(6), gtx.Dp(1))
	return D{Size: r.Max}
}

// libraryList is the list pane: its head, the selection's actions, then the
// modules.
func (u *ui) libraryList(gtx C) D {
	p := &u.lib
	th, tr := u.th, u.tr
	c := th.C
	chosen := selectedRows(p.rows, p.selected)
	acts := actionsFor(chosen)
	busy := u.mib.loading
	head := func(gtx C) D {
		return u.bordered(gtx, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						all := len(p.rows) > 0 && len(chosen) == len(p.rows)
						return p.all.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return u.tickMark(gtx, all) }),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Rigid(th.Label(12, c.Muted, tr.T("mibLibrary.selectAll")).Layout),
							)
						})
					}),
					layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
					layout.Rigid(th.Label(12, c.Muted, tr.T("mibLibrary.count", "shown", len(p.rows), "total", p.total)).Layout),
				)
			})
		})
	}
	var parts []func(C) D
	parts = append(parts, head)
	if len(chosen) > 0 {
		parts = append(parts, func(gtx C) D {
			return u.bordered(gtx, func(gtx C) D {
				m := op.Record(gtx.Ops)
				dims := layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					ws := []func(C) D{th.Label(12, c.Text, tr.T("mibLibrary.selected", "count", len(chosen))).Layout}
					if n := len(acts.fetch); n > 0 {
						ws = append(ws, u.forMibs(&p.fetchSel, th.Button(&p.fetchSel, kit.Primary, tr.T("mibLibrary.fetch.action")+" ("+strconv.Itoa(n)+")").WithIcon("download").Smaller().Off(p.fetching != "" || busy)))
					}
					if n := len(acts.switchOn); n > 0 {
						ws = append(ws, u.forMibs(&p.onSel, th.Button(&p.onSel, kit.Primary, tr.T("mibLibrary.switchOn")+" ("+strconv.Itoa(n)+")").Smaller().Off(busy)))
					}
					if n := len(acts.switchOff); n > 0 {
						ws = append(ws, u.forMibs(&p.offSel, th.Button(&p.offSel, kit.Secondary, tr.T("mibLibrary.switchOff")+" ("+strconv.Itoa(n)+")").Smaller().Off(busy)))
					}
					if len(acts.exportable) > 0 {
						ws = append(ws, th.Button(&p.exportSel, kit.Secondary, tr.T("mibLibrary.exportDeps")).WithIcon("download").Smaller().Layout)
					}
					ws = append(ws, th.Button(&p.clearSel, kit.Tertiary, tr.T("mibLibrary.clearSelection")).Smaller().Layout)
					return kit.Flow(gtx, 6, ws...)
				})
				call := m.Stop()
				kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.1), image.Rectangle{Max: dims.Size}, 0)
				call.Add(gtx.Ops)
				return dims
			})
		})
	}
	if p.failure != "" {
		parts = append(parts, func(gtx C) D {
			return layout.UniformInset(10).Layout(gtx, th.Label(13, c.Bad, tr.T("mibLibrary.searchFailed", "error", p.failure)).Wrapped(4).Layout)
		})
	} else if len(p.rows) == 0 && !p.searching {
		filtered := p.text.Text() != "" || p.vendor.Text() != "" || p.state != ""
		parts = append(parts, func(gtx C) D {
			return layout.UniformInset(14).Layout(gtx, func(gtx C) D {
				if filtered {
					return th.Label(13, c.Muted, tr.T("mibLibrary.empty")).Wrapped(4).Layout(gtx)
				}
				return u.rows(gtx, 10,
					th.Label(13, c.Muted, tr.T("mibImport.emptyLibrary")).Wrapped(4).Layout,
					u.importButton(&u.imp.empty, kit.Primary))
			})
		})
		if offers := lackingOffers(p.offered(), p.sources, p.offers); len(offers) > 0 {
			parts = append(parts, func(gtx C) D {
				return layout.Inset{Left: 10, Right: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
					var ws []func(C) D
					for _, o := range offers {
						label := tr.T("mibLibrary.symbols.download", "name", o.name)
						if o.mb > 0 {
							label = tr.T("mibLibrary.symbols.downloadSized", "name", o.name, "mb", o.mb)
						}
						glyph := "download"
						if p.downloading == o.id {
							glyph = "loader-circle"
						}
						ws = append(ws, th.Button(clickOf(p.download, o.id), kit.Secondary, label).WithIcon(glyph).Smaller().Off(p.downloading != "").Layout)
					}
					return u.rows(gtx, 6,
						th.Label(12, c.Muted, tr.T("mibLibrary.symbols.lacking")).Wrapped(4).Layout,
						func(gtx C) D { return kit.Flow(gtx, 6, ws...) })
				})
			})
		}
	}
	rows := p.rows
	more := len(p.rows) < p.total
	n := len(parts) + len(rows)
	if more {
		n++
	}
	return th.Rows(gtx, &p.list, n, func(i int) event.Tag {
		switch {
		case i < len(parts):
			return nil
		case i < len(parts)+len(rows):
			return clickOf(p.pick, rows[i-len(parts)].Module)
		}
		return &p.more
	}, func(gtx C, i int) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		switch {
		case i < len(parts):
			return parts[i](gtx)
		case i < len(parts)+len(rows):
			return u.libraryRow(gtx, rows[i-len(parts)])
		}
		return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
			return layout.Center.Layout(gtx, th.Button(&p.more, kit.Secondary, tr.T("mibLibrary.more")).Smaller().Off(p.searching).Layout)
		})
	})
}

// bordered draws w with a rule under it.
func (u *ui) bordered(gtx C, w layout.Widget) D {
	dims := w(gtx)
	kit.Fill(gtx, u.th.C.Border, image.Rect(0, dims.Size.Y-gtx.Dp(1), dims.Size.X, dims.Size.Y), 0)
	return dims
}

// libraryRow is one module of the list: its tick, its state, its name and
// what it was found by, its file, and its source, vendor and importers.
func (u *ui) libraryRow(gtx C, r app.MibLibraryRow) D {
	p := &u.lib
	c := u.th.C
	current := r.Module == p.current
	ticked := false
	for _, m := range p.selected {
		ticked = ticked || m == r.Module
	}
	pick := clickOf(p.pick, r.Module)
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.tick(gtx, clickOf(p.tick, r.Module), ticked, r.Module) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return u.th.Among(gtx, nil, pick, "", current, func(gtx C) D {
					return layout.Inset{Top: 6, Bottom: 6, Right: 10}.Layout(gtx, func(gtx C) D {
						return u.libraryRowMain(gtx, r)
					})
				})
			}),
		)
	})
	call := m.Stop()
	rect := image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}
	switch {
	case current:
		kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.18), rect, 0)
	case ticked:
		kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.1), rect, 0)
	case pick.Hovered():
		kit.Fill(gtx, c.Hover(), rect, 0)
	}
	call.Add(gtx.Ops)
	kit.Fill(gtx, c.Border, image.Rect(0, rect.Max.Y-gtx.Dp(1), rect.Max.X, rect.Max.Y), 0)
	return D{Size: rect.Max}
}

func (u *ui) libraryRowMain(gtx C, r app.MibLibraryRow) D {
	th, tr := u.th, u.tr
	c := th.C
	col := libStateColour(c, r.State)
	names := func(gtx C) D {
		module := th.Code(13, c.Text, r.Module).Layout
		if r.Symbol == nil {
			return module(gtx)
		}
		s := r.Symbol
		return u.rows(gtx, 2, module, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "tag", 11, c.Muted) }),
				layout.Rigid(layout.Spacer{Width: 5}.Layout),
				layout.Rigid(th.Code(12, c.Text, s.Name).Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(1, th.Code(12, c.Muted, s.OID).Layout),
				layout.Rigid(func(gtx C) D {
					if s.More == 0 {
						return D{}
					}
					return layout.Inset{Left: 6}.Layout(gtx, th.Label(11, c.Muted, tr.T("mibLibrary.symbols.more", "count", s.More)).Layout)
				}),
			)
		})
	}
	var meta []func(C) D
	if r.State == libIndex && len(r.Copies) > 0 {
		meta = append(meta, th.Label(11, c.Muted, r.Copies[0].SourceName).Layout)
	}
	if r.Vendor != "" {
		meta = append(meta, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(140))
			return th.Label(11, c.Muted, r.Vendor).Layout(gtx)
		})
	}
	if r.ImportedBy > 0 {
		meta = append(meta, th.Label(11, c.Muted, tr.T("mibLibrary.importedByCount", "count", r.ImportedBy)).Layout)
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return icon.Layout(gtx, libStateIcons[r.State], 14, col) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
	}
	if r.Symbol != nil {
		children = append(children, layout.Flexed(1, names))
	} else {
		children = append(children, layout.Rigid(names))
		if f := shownFile(r); f != "" {
			children = append(children, layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Label(12, c.Muted, f).Layout))
		} else {
			children = append(children, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }))
		}
	}
	children = append(children, layout.Rigid(func(gtx C) D {
		if len(meta) == 0 {
			return D{}
		}
		return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
			fc := make([]layout.FlexChild, 0, 2*len(meta))
			for i, w := range meta {
				if i > 0 {
					fc = append(fc, layout.Rigid(layout.Spacer{Width: 8}.Layout))
				}
				fc = append(fc, layout.Rigid(w))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, fc...)
		})
	}))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// libraryDetail is the detail pane: the module chosen, or the invitation to
// choose one.
func (u *ui) libraryDetail(gtx C) D {
	p := &u.lib
	th, tr := u.th, u.tr
	p.detail.list.Axis = layout.Vertical
	if p.current == "" {
		return layout.UniformInset(14).Layout(gtx, th.Label(13, th.C.Muted, tr.T("mibLibrary.choose")).Wrapped(4).Layout)
	}
	return material.List(th.Material(), &p.detail.list).Layout(gtx, 1, func(gtx C, _ int) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.UniformInset(14).Layout(gtx, u.moduleDetailView)
	})
}
