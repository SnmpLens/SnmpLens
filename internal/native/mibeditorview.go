package native

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"

	"gioui.org/gesture"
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
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
)

// updateMibEditor reads what the last frame's input asked of the editor, before
// anything of it is laid out.
func (u *ui) updateMibEditor(gtx C) {
	e := &u.editor
	u.startEditor()
	if e.loadSeen != u.mib.loads {
		u.editorFollowLoad()
	}
	if e.refresh.Clicked(gtx) {
		u.editorRefreshFiles()
	}
	if e.external.Clicked(gtx) {
		u.editorOpenExternal()
	}
	if e.onlyClick.Clicked(gtx) {
		e.onlyProblems = !e.onlyProblems
	}
	// An open menu reads the arrows and Return before the row that has the
	// keyboard: Return would open the file under it.
	if e.fa.menu.IsOpen() {
		e.fa.menu.Update(gtx, u.fileMenuItems(e.fa.menuItems))
	}
	// The text's menu reads them before the list as well, which keeps the
	// keyboard after a right-click in the text, and before the text itself.
	u.updateTextMenu(gtx)
	shown := shownFiles(e.files, e.filter.Text(), e.onlyProblems, e.verdicts())
	names := make([]string, len(shown))
	for i, f := range shown {
		names[i] = f.Name
	}
	u.updateFileRows(gtx, names)
	if r := e.fa.toCopy; r != nil {
		e.fa.toCopy = nil
		u.copyAs(gtx, r[0], r[1])
	}
	if e.outlineHead.Clicked(gtx) {
		e.outlineOpen = !e.outlineOpen
	}
	if e.src == nil {
		return
	}
	if len(e.afterLayout) > 0 {
		if e.surface.fresh {
			// Drawn in this frame: the next one runs them.
			gtx.Execute(op.InvalidateCmd{})
		} else {
			run := e.afterLayout
			e.afterLayout = nil
			for _, f := range run {
				f()
			}
		}
	}
	items := filterOutline(e.an.Outline, e.outlineFilter.Text())
	for i, c := range e.outlineRows {
		if c.Clicked(gtx) && i < len(items) {
			u.editorJump(items[i].Line, items[i].Column)
		}
	}

	if e.surface.update(gtx) {
		u.editorChanged()
	}
	u.askedOfText()
	u.updateSearch(gtx)
	if e.surface.save {
		e.surface.save = false
		if !e.saving && (e.dirty() || e.src.External) {
			u.editorSave(false)
		}
	}
	if e.undo.Clicked(gtx) && e.surface.undo() {
		u.editorChanged()
	}
	if e.redo.Clicked(gtx) && e.surface.redo() {
		u.editorChanged()
	}
	if e.askFile.Clicked(gtx) {
		u.askAboutMib("", 0, nil)
	}
	if e.insert.Clicked(gtx) {
		e.snippetMenu.Open(u.th)
	}
	if e.symbols.Clicked(gtx) {
		e.symbolsOpen = !e.symbolsOpen
		if e.symbolsOpen {
			gtx.Execute(key.FocusCmd{Tag: &e.symbolFilter})
		}
	}
	for name, c := range e.symbolRows {
		if c.Clicked(gtx) {
			e.symbolsOpen = false
			u.editorInsert(name)
		}
	}
	if e.restore.Clicked(gtx) {
		u.editorRestoreBundled()
	}
	if e.revert.Clicked(gtx) {
		u.editorRevert()
	}
	if e.save.Clicked(gtx) && !e.saving && (e.dirty() || e.src.External) {
		u.editorSave(false)
	}
	if e.encoding.Update(gtx, len(e.encodings)) && e.encoding.Selected < len(e.encodings) {
		u.editorChangeEncoding(e.encodings[e.encoding.Selected])
	}
	if e.fixImports.Clicked(gtx) {
		u.editorFixImports()
	}
	if e.repair.Clicked(gtx) {
		u.editorRepair()
	}
	u.updateProblemTable(gtx)
	if e.focus {
		e.focus = false
		gtx.Execute(key.FocusCmd{Tag: e.surface.ed})
	}
}

// editorPage is the Editor view: the files beside the file open.
func (u *ui) editorPage(gtx C, views layout.Widget) D {
	u.updateMibEditor(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(views),
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(240), gtx.Dp(240)
					return u.editorRail(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, u.editorMain),
			)
		}),
	)
}

// editorRail is the filter, the files and the outline.
func (u *ui) editorRail(gtx C) D {
	e := &u.editor
	th, tr := u.th, u.tr
	verdicts := e.verdicts()
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, th.Field(&e.filter, tr.T("mibEditor.filter")).WithIcon("search").Layout),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.IconButton(&e.refresh, "refresh-cw").Layout),
			)
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return th.Button(&e.external, kit.Secondary, tr.T("mibEditor.openExternal")).WithIcon("folder-open").Smaller().Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D { return u.onlyProblemsToggle(gtx, verdicts) }),
		layout.Flexed(1, func(gtx C) D { return u.editorFiles(gtx, verdicts) }),
	}
	if e.src != nil {
		children = append(children, layout.Rigid(layout.Spacer{Height: 8}.Layout))
		if e.outlineOpen {
			children = append(children, layout.Flexed(1, u.editorOutline))
		} else {
			children = append(children, layout.Rigid(u.editorOutline))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// onlyProblemsToggle is FileList's: shown once a file has something to look
// at, with how many at each level.
func (u *ui) onlyProblemsToggle(gtx C, verdicts map[string]fileVerdict) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	counts := countFileVerdicts(verdicts)
	if counts["failed"]+counts["error"]+counts["warning"] == 0 && !e.onlyProblems {
		return D{}
	}
	label := tr.T("mibEditor.files.onlyProblems")
	if e.onlyProblems {
		label = tr.T("mibEditor.files.showAll")
	}
	return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
		return e.onlyClick.Layout(gtx, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Top: 4, Bottom: 4, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
				parts := []layout.FlexChild{
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "list-filter", 13, c.TextLight) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, th.Label(12, c.Text, label).Layout),
				}
				for _, level := range []string{"failed", "error", "warning"} {
					if n := counts[level]; n > 0 {
						col := verdictColour(c, level)
						parts = append(parts,
							layout.Rigid(layout.Spacer{Width: 6}.Layout),
							layout.Rigid(func(gtx C) D { return icon.Layout(gtx, verdictIcons[level], 12, col) }),
							layout.Rigid(layout.Spacer{Width: 2}.Layout),
							layout.Rigid(th.Label(12, col, fmt.Sprint(n)).Layout))
					}
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
			})
			call := m.Stop()
			r := image.Rectangle{Max: dims.Size}
			if e.onlyProblems {
				kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.15), r, gtx.Dp(4))
			}
			call.Add(gtx.Ops)
			edge := c.Border
			if e.onlyClick.Hovered() || e.onlyProblems {
				edge = c.Accent
			}
			kit.Outline(gtx, edge, r, gtx.Dp(4), gtx.Dp(1))
			pointer.CursorPointer.Add(gtx.Ops)
			return dims
		})
	})
}

// editorFiles is the file list: each file's mark, its name, and the tag of a
// bundled one, changed or not.
func (u *ui) editorFiles(gtx C, verdicts map[string]fileVerdict) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	shown := shownFiles(e.files, e.filter.Text(), e.onlyProblems, verdicts)
	if len(shown) == 0 {
		word := tr.T("mibEditor.noFiles")
		if e.onlyProblems {
			word = tr.T("mibEditor.files.noProblems")
		}
		return layout.Inset{Top: 8, Left: 4}.Layout(gtx, th.Label(12, c.Muted, word).Layout)
	}
	open := e.openName()
	// The whole list takes a right-click on its empty space: the list's
	// menu.
	gtx.Constraints.Min = gtx.Constraints.Max
	return fileRowArea(gtx, &e.fa.listTag, func(gtx C) D {
		th.Rows(gtx, &e.fileList, len(shown), func(i int) event.Tag { return clickOf(e.fileRows, shown[i].Name) }, func(gtx C, i int) D {
			f := shown[i]
			return fileRowArea(gtx, e.fa.rowTag(f.Name), func(gtx C) D { return u.fileRow(gtx, f, f.Name == open, verdicts[f.Name]) })
		})
		return D{Size: gtx.Constraints.Max}
	})
}

// fileSaid is a file with what its signs mean, for whoever does not see them.
func (u *ui) fileSaid(f mib.FileInfo, v fileVerdict) string {
	said := f.Name
	if isProblem(v.level) {
		said += ", " + u.tr.T(verdictKey+v.level, "count", v.count)
	}
	switch {
	case f.Bundled && f.Modified:
		said += ", " + u.tr.T("mibEditor.bundledModified")
	case f.Bundled:
		said += ", " + u.tr.T("mibEditor.bundled")
	}
	return said
}

// fileRow is one file of the list: its mark, its name, the tag of a bundled
// one, changed or not; marked when it is one of several selected.
func (u *ui) fileRow(gtx C, f mib.FileInfo, active bool, v fileVerdict) D {
	e := &u.editor
	th := u.th
	c := th.C
	click := clickOf(e.fileRows, f.Name)
	marked := len(e.fa.selected) > 1 && slices.Contains(e.fa.selected, f.Name)
	dims := u.railRowMarked(gtx, click, u.fileSaid(f, v), active, marked, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				sz := image.Pt(gtx.Dp(14), gtx.Dp(14))
				if isProblem(v.level) {
					icon.Layout(gtx, verdictIcons[v.level], 12, verdictColour(c, v.level))
				}
				return D{Size: sz}
			}),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Flexed(1, th.Code(12, c.Text, f.Name).Layout),
			layout.Rigid(func(gtx C) D {
				if !f.Bundled {
					return D{}
				}
				mark, col := "◆", c.Muted
				if f.Modified {
					mark, col = "±", c.Warn
				}
				return th.Label(11, col, mark).Layout(gtx)
			}),
		)
	})
	e.fa.rowHeight = dims.Size.Y
	return dims
}

// railRow is a row of the rail: pressed to act, marked when it is the one
// open, washed when the pointer is over it.
func (u *ui) railRow(gtx C, click *widget.Clickable, w layout.Widget) D {
	return click.Layout(gtx, func(gtx C) D { return u.railRowLaid(gtx, click, false, false, w) })
}

// railRowMarked is a railRow that may be one of several selected, outlined
// apart from the one open, as .file.selected.
func (u *ui) railRowMarked(gtx C, click *widget.Clickable, name string, active, marked bool, w layout.Widget) D {
	return u.th.Among(gtx, nil, click, name, active || marked, func(gtx C) D { return u.railRowLaid(gtx, click, active, marked, w) })
}

func (u *ui) railRowLaid(gtx C, click *widget.Clickable, active, marked bool, w layout.Widget) D {
	c := u.th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 3, Bottom: 3, Left: 6, Right: 6}.Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	switch {
	case active:
		kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.18), r, gtx.Dp(4))
	case marked:
		kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.08), r, gtx.Dp(4))
	case click.Hovered():
		kit.Fill(gtx, kit.Mix(c.Text, c.Bg, 0.06), r, gtx.Dp(4))
	}
	call.Add(gtx.Ops)
	if marked {
		kit.Outline(gtx, kit.Mix(c.Accent, c.Bg, 0.5), r, gtx.Dp(4), gtx.Dp(1))
	}
	if gtx.Focused(click) {
		kit.Outline(gtx, c.Accent, r, gtx.Dp(4), gtx.Dp(1))
	}
	pointer.CursorPointer.Add(gtx.Ops)
	return dims
}

// editorOutline is Outline.svelte: what the buffer defines, to jump to.
func (u *ui) editorOutline(gtx C) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	head := func(gtx C) D {
		return th.Folding(gtx, &e.outlineHead, e.outlineOpen, func(gtx C) D {
			pointer.CursorPointer.Add(gtx.Ops)
			glyph := "chevron-right"
			if e.outlineOpen {
				glyph = "chevron-down"
			}
			return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 12, c.TextLight) }),
					layout.Rigid(layout.Spacer{Width: 4}.Layout),
					layout.Rigid(th.Label(12, c.Text, tr.T("mibEditor.outline")).Bold().Layout),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Label(11, c.Muted, fmt.Sprint(len(e.an.Outline))).Layout),
				)
			})
		})
	}
	if !e.outlineOpen {
		return head(gtx)
	}
	items := filterOutline(e.an.Outline, e.outlineFilter.Text())
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(head),
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Rigid(th.Field(&e.outlineFilter, tr.T("mibEditor.outlineFilter")).Layout),
		layout.Rigid(layout.Spacer{Height: 4}.Layout),
		layout.Flexed(1, func(gtx C) D {
			switch {
			case len(e.an.Outline) == 0:
				return th.Label(12, c.Muted, tr.T("mibEditor.outlineEmpty")).Layout(gtx)
			case len(items) == 0:
				return th.Label(12, c.Muted, tr.T("mibEditor.outlineNoMatch")).Layout(gtx)
			}
			return th.Rows(gtx, &e.outlineList, len(items), func(i int) event.Tag { return clickOf(e.outlineRows, i) }, func(gtx C, i int) D {
				it, click := items[i], clickOf(e.outlineRows, i)
				return u.railRow(gtx, click, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(16)
							return th.Code(11, c.Accent, outlineBadge(it.Kind)).Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: 4}.Layout),
						layout.Flexed(1, func(gtx C) D {
							return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
								layout.Rigid(th.Code(12, c.Text, it.Name).Layout),
								layout.Rigid(layout.Spacer{Width: 6}.Layout),
								layout.Flexed(1, th.Code(11, c.Muted, it.Syntax).Layout),
							)
						}),
					)
				})
			})
		}),
	)
}

// editorMain is the file open: the toolbar, the banners, the surface, the
// status, the fixes offered and the problems.
func (u *ui) editorMain(gtx C) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	// problemsMaxHeight: the column less what the editor keeps.
	e.table.limit = gtx.Constraints.Max.Y - gtx.Dp(180)
	if e.src == nil {
		return layout.Center.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "book-marked", 28, c.Muted) }),
				layout.Rigid(layout.Spacer{Height: 8}.Layout),
				layout.Rigid(th.Label(13, c.Muted, tr.T("mibEditor.placeholder")).Layout),
			)
		})
	}
	s := e.src
	children := []layout.FlexChild{layout.Rigid(u.editorToolbar)}
	if e.symbolsOpen {
		children = append(children, layout.Rigid(u.symbolPicker))
	}
	banner := func(text string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
				return u.editorBand(gtx, c.Warn, "triangle-alert", text, nil, "")
			})
		})
	}
	switch barred := u.mibsBarred() != ""; {
	case barred:
		children = append(children, banner(tr.T("native.files.readOnly")))
	case s.Bundled:
		children = append(children, banner(tr.T("mibEditor.bundledWarning")))
	}
	if s.External && u.mibsBarred() == "" {
		children = append(children, banner(tr.T("mibEditor.externalWarning", "name", s.Name)))
	}
	if s.Encoding != "" && s.Encoding != "utf-8" {
		children = append(children, banner(tr.T("mibEditor.encodingWarning", "encoding", encodingLabel(s.Encoding))))
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			r := image.Rectangle{Max: gtx.Constraints.Max}
			kit.Fill(gtx, c.Bg, r, 0)
			dims := layout.UniformInset(1).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.searchPanels),
					layout.Flexed(1, func(gtx C) D { return e.surface.layout(gtx, th, e.openName()) }),
				)
			})
			kit.Outline(gtx, c.Border, r, gtx.Dp(4), gtx.Dp(1))
			return dims
		}),
		layout.Rigid(u.editorStatus),
	)
	if len(e.an.Missing) > 0 {
		var names []string
		for _, m := range e.an.Missing[:min(4, len(e.an.Missing))] {
			names = append(names, m.Symbol)
		}
		text := tr.T("mibEditor.missingImports", "count", len(e.an.Missing), "symbols", strings.Join(names, ", "))
		children = append(children, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
				return u.editorBand(gtx, c.Bad, "circle-alert", text, &e.fixImports, tr.T("mibEditor.fixImports"))
			})
		}))
	}
	repairable := 0
	for _, d := range e.an.Diagnostics {
		if repairableRules[d.Code] {
			repairable++
		}
	}
	if repairable > 0 {
		text := tr.T("mibEditor.repairable", "count", repairable)
		children = append(children, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
				return u.editorBand(gtx, c.Warn, "triangle-alert", text, &e.repair, tr.T("mibEditor.repair"))
			})
		}))
	}
	if len(e.an.Diagnostics) > 0 {
		children = append(children, layout.Rigid(u.problemTableView))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// editorBand is a .banner or a .fixbar: a line led by its glyph, with the
// fix offered at its end.
func (u *ui) editorBand(gtx C, col color.NRGBA, glyph, text string, click *widget.Clickable, action string) D {
	th := u.th
	c := th.C
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		parts := []layout.FlexChild{
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 13, col) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, th.Label(12, c.Text, text).Wrapped(4).Layout),
		}
		if click != nil {
			parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(th.Button(click, kit.Secondary, action).Smaller().Layout))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(col, c.Bg, 0.12), r, gtx.Dp(4))
	call.Add(gtx.Ops)
	return dims
}

// editorToolbar is the file's name and chips, then undo, redo, the inserts
// and what saves or throws away.
func (u *ui) editorToolbar(gtx C) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	s := e.src
	title := func(gtx C) D {
		parts := []func(C) D{th.Code(13, c.Text, s.Name).Bold().Layout}
		if s.External {
			parts = append(parts, func(gtx C) D { return th.Tag(gtx, c.Accent, tr.T("mibEditor.external")) })
		}
		if s.Bundled {
			parts = append(parts, func(gtx C) D { return th.Tag(gtx, c.Warn, tr.T("mibEditor.bundled")) })
		}
		if e.dirty() {
			parts = append(parts, func(gtx C) D { return th.Tag(gtx, c.Favourite, tr.T("mibEditor.unsaved")) })
		}
		return kit.Flow(gtx, 6, parts...)
	}
	saveIcon := "download"
	if e.saving {
		saveIcon = "loader-circle"
	}
	actions := []func(C) D{
		th.IconButton(&e.undo, "undo-2").Off(!e.surface.canUndo()).Layout,
		th.IconButton(&e.redo, "redo-2").Off(!e.surface.canRedo()).Layout,
		th.Button(&e.insert, kit.Secondary, tr.T("mibEditor.insert")).WithIcon("file-plus").Smaller().Layout,
		th.Button(&e.symbols, kit.Secondary, tr.T("mibEditor.symbols")).WithIcon("book-marked").Smaller().On(e.symbolsOpen).Layout,
	}
	if u.m.assist.found {
		actions = append(actions, func(gtx C) D {
			return th.Tip(&e.askFileTip, tr.T("native.assistant.ask")).Layout(gtx, th.IconButton(&e.askFile, "message-square").Layout)
		})
	}
	if s.Bundled {
		actions = append(actions, u.forMibs(&e.restore, th.Button(&e.restore, kit.Secondary, tr.T("mibEditor.restore")).Smaller()))
	}
	actions = append(actions,
		th.Button(&e.revert, kit.Secondary, tr.T("mibEditor.revert")).Smaller().Off(!e.dirty()).Layout,
		u.forMibs(&e.save, th.Button(&e.save, kit.Primary, tr.T("common.save")).WithIcon(saveIcon).Smaller().Off(e.saving || !(e.dirty() || s.External))),
	)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, title),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, actions...) }),
	)
}

// symbolPicker is the Symbols menu, under the toolbar: a name of the loaded
// MIBs, written at the caret.
func (u *ui) symbolPicker(gtx C) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	q := e.symbolFilter.Text()
	found := matchingSymbols(e.catalogue, q)
	return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
		return th.Card(gtx, 8, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(th.Field(&e.symbolFilter, tr.T("mibEditor.symbolSearch")).WithIcon("search").Layout),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				layout.Rigid(func(gtx C) D {
					switch {
					case len([]rune(q)) < 2:
						return th.Label(12, c.Muted, tr.T("mibEditor.symbolHint", "count", len(e.catalogue.Symbols))).Layout(gtx)
					case len(found) == 0:
						return th.Label(12, c.Muted, tr.T("mibEditor.symbolNone")).Layout(gtx)
					}
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(220))
					return th.Rows(gtx, &e.symbolList, len(found), func(i int) event.Tag { return clickOf(e.symbolRows, found[i].Name) }, func(gtx C, i int) D {
						sy := found[i]
						return u.railRow(gtx, clickOf(e.symbolRows, sy.Name), func(gtx C) D {
							return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
								layout.Rigid(th.Code(12, c.Text, sy.Name).Layout),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Flexed(1, th.Label(11, c.Muted, sy.Module).Layout),
							)
						})
					})
				}),
			)
		})
	})
}

// editorStatus is the status bar: the lines, the line ending, the encoding
// read in, and what the analysis says.
func (u *ui) editorStatus(gtx C) D {
	e := &u.editor
	th, tr := u.th, u.tr
	c := th.C
	listed := e.listed()
	errs, warns := 0, 0
	for _, d := range listed {
		switch d.Severity {
		case "error":
			errs++
		case "warning":
			warns++
		}
	}
	eol := "LF"
	if e.src.Eol == "crlf" {
		eol = "CRLF"
	}
	var labels []string
	for _, enc := range e.encodings {
		labels = append(labels, encodingLabel(enc))
	}
	pill := func(gtx C) D {
		switch {
		case e.checking:
			return th.Tag(gtx, c.Muted, tr.T("mibEditor.checking"))
		case errs > 0:
			return th.Tag(gtx, c.Bad, tr.T("mibEditor.errorCount", "count", errs))
		case warns > 0:
			return th.Tag(gtx, c.Warn, tr.T("mibEditor.warnCount", "count", warns))
		}
		return th.Tag(gtx, c.Good, tr.T("mibEditor.parses"))
	}
	return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Label(12, c.Muted, tr.T("mibEditor.lines", "count", strings.Count(e.buffer, "\n")+1)).Layout),
			layout.Rigid(layout.Spacer{Width: 14}.Layout),
			layout.Rigid(th.Label(12, c.Muted, eol).Layout),
			layout.Rigid(layout.Spacer{Width: 14}.Layout),
			layout.Rigid(th.Select(&e.encoding, labels...).Wide(150).Called(tr.T("mibEditor.encodingLabel")).Layout),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(pill),
		)
	})
}

// updateProblemTable reads the table's clicks.
func (u *ui) updateProblemTable(gtx C) {
	e := &u.editor
	t := &e.table
	listed := e.listed()
	for _, col := range problemColumns {
		if clickOf(t.heads, col).Clicked(gtx) {
			if t.sortKey == col {
				t.sortDesc = !t.sortDesc
			} else {
				t.sortKey, t.sortDesc = col, false
			}
		}
	}
	for _, sev := range problemSeverities {
		if clickOf(t.sevs, sev).Clicked(gtx) {
			t.hidden[sev] = !t.hidden[sev]
		}
	}
	for _, f := range fixAllCodes(listed) {
		if clickOf(t.fixAll, f.code).Clicked(gtx) {
			u.editorQuickFix(f.code, nil)
		}
	}
	for _, code := range e.muted {
		if clickOf(t.unmute, code).Clicked(gtx) {
			u.unmuteRule(code)
		}
	}
	shown := e.shownProblems()
	if t.copy.Clicked(gtx) && len(shown) > 0 {
		label := u.tr.T("mibEditor.problemTable.copiedLabel", "count", len(shown))
		u.copyAs(gtx, problemsText(e.src.Name, label, shown, u.severityWord), label)
	}
	for i := range min(len(shown), len(t.jump)) {
		d := shown[i]
		if t.jump[i].Clicked(gtx) {
			u.editorJump(d.Line, d.Column)
		}
		if t.fix[i].Clicked(gtx) {
			u.editorQuickFix(d.Code, []string{d.Symbol})
		}
		if t.mute[i].Clicked(gtx) {
			u.muteRule(d.Code)
		}
	}
}

// shownProblems is the table's rows: the severities shown, sorted.
func (e *mibEditor) shownProblems() []mib.Diagnostic {
	visible := map[string]bool{}
	for _, sev := range problemSeverities {
		visible[sev] = !e.table.hidden[sev]
	}
	return sortProblems(filterProblems(e.listed(), visible), e.table.sortKey, e.table.sortDesc)
}

// problemTableView is ProblemTable.svelte: the severity filter, the fixes for
// every finding of a rule, the copy, the muted rules, and the rows.
func (u *ui) problemTableView(gtx C) D {
	e := &u.editor
	t := &e.table
	th, tr := u.th, u.tr
	c := th.C
	listed := e.listed()
	counts := countBySeverity(listed)
	shown := e.shownProblems()
	for len(t.jump) < len(shown) {
		t.jump, t.fix, t.mute = append(t.jump, widget.Clickable{}), append(t.fix, widget.Clickable{}), append(t.mute, widget.Clickable{})
	}
	var bar []func(C) D
	for _, sev := range problemSeverities {
		label := fmt.Sprintf("%s %d", u.severityWord(sev), counts[sev])
		bar = append(bar, th.Button(clickOf(t.sevs, sev), kit.Secondary, label).Smaller().On(!t.hidden[sev]).Off(counts[sev] == 0).Layout)
	}
	for _, f := range fixAllCodes(listed) {
		bar = append(bar, th.Button(clickOf(t.fixAll, f.code), kit.Secondary,
			tr.T("mibEditor.problemTable.fixAll", "count", f.count, "code", f.code)).WithIcon("zap").Smaller().Layout)
	}
	bar = append(bar, th.Button(&t.copy, kit.Ghost, tr.T("mibEditor.problemTable.copy")).WithIcon("clipboard-list").Smaller().Off(len(shown) == 0).Layout)

	children := []layout.FlexChild{
		layout.Rigid(u.problemsGrip),
		layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 6, bar...) }),
	}
	if len(e.muted) > 0 {
		children = append(children, layout.Rigid(func(gtx C) D {
			parts := []func(C) D{
				func(gtx C) D { return icon.Layout(gtx, "eye-off", 12, c.Muted) },
				th.Label(12, c.Muted, tr.T("mibEditor.problemTable.muted", "count", len(e.an.Diagnostics)-len(listed))).Layout,
			}
			for _, code := range e.muted {
				parts = append(parts, th.Button(clickOf(t.unmute, code), kit.Ghost, code).WithIcon("x").Smaller().Layout)
			}
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 6, parts...) })
		}))
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Height: 6}.Layout),
		layout.Rigid(u.problemHead),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = u.problemsHeight(gtx)
			gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			t.drawnAt = gtx.Constraints.Max.Y
			if len(shown) == 0 {
				return layout.Inset{Top: 8, Left: 8}.Layout(gtx, th.Label(12, c.Muted, tr.T("mibEditor.problemTable.none")).Layout)
			}
			return th.Rows(gtx, &t.list, len(shown), func(i int) event.Tag { return &t.jump[i] }, func(gtx C, i int) D {
				return u.problemRow(gtx, i, shown[i])
			})
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// problemWidths are the table's columns but the message, which takes the
// rest.
var problemWidths = map[string]unit.Dp{"severity": 84, "line": 64, "code": 130, "actions": 56}

func (u *ui) problemCells(gtx C, cell func(col string) layout.Widget) D {
	var children []layout.FlexChild
	for _, col := range append(problemColumns, "actions") {
		w := cell(col)
		if col == "message" {
			children = append(children, layout.Flexed(1, w))
			continue
		}
		width := problemWidths[col]
		children = append(children, layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(width), gtx.Dp(width)
			return w(gtx)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

// problemHead is the table's head: each column sorts it.
func (u *ui) problemHead(gtx C) D {
	e := &u.editor
	t := &e.table
	th := u.th
	c := th.C
	return layout.Inset{Bottom: 4, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
		return u.problemCells(gtx, func(col string) layout.Widget {
			if col == "actions" {
				return func(gtx C) D { return D{Size: gtx.Constraints.Min} }
			}
			return func(gtx C) D {
				click := clickOf(t.heads, col)
				return click.Layout(gtx, func(gtx C) D {
					pointer.CursorPointer.Add(gtx.Ops)
					col2 := c.Muted
					if click.Hovered() || t.sortKey == col {
						col2 = c.Text
					}
					parts := []layout.FlexChild{layout.Rigid(th.Label(11, col2, u.problemColumnTitle(col)).Bold().Layout)}
					if t.sortKey == col {
						glyph := "chevron-up"
						if t.sortDesc {
							glyph = "chevron-down"
						}
						parts = append(parts, layout.Rigid(layout.Spacer{Width: 2}.Layout),
							layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 12, col2) }))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
				})
			}
		})
	})
}

// problemRow is one finding: pressed, the caret goes to it; its fix and its
// mute at its end.
func (u *ui) problemRow(gtx C, i int, d mib.Diagnostic) D {
	e := &u.editor
	t := &e.table
	th := u.th
	c := th.C
	sevCol := c.Muted
	switch d.Severity {
	case "error":
		sevCol = c.Bad
	case "warning":
		sevCol = c.Warn
	}
	return u.railRow(gtx, &t.jump[i], func(gtx C) D {
		return layout.Inset{Left: 2, Right: 2}.Layout(gtx, func(gtx C) D {
			return u.problemCells(gtx, func(col string) layout.Widget {
				switch col {
				case "severity":
					return th.Label(12, sevCol, u.severityWord(d.Severity)).Bold().Layout
				case "line":
					return th.Code(12, c.Muted, problemPosition(d)).Layout
				case "message":
					return th.Label(12, c.Text, d.Message).Wrapped(3).Layout
				case "code":
					return th.Code(11, c.Muted, d.Code).Layout
				}
				return func(gtx C) D {
					var acts []layout.FlexChild
					if fixable(d.Code) && d.Symbol != "" {
						acts = append(acts, layout.Rigid(u.called("mibEditor.problemTable.fix", th.IconButton(&t.fix[i], "zap").Layout)))
					}
					if mib.Mutable(d.Code) && d.Severity != "error" {
						acts = append(acts, layout.Rigid(u.th.Is(a11y.Said{Name: u.tr.T("mibEditor.problemTable.mute", "code", d.Code)}, th.IconButton(&t.mute[i], "eye-off").Layout)))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, acts...)
				}
			})
		})
	})
}

func fixable(code string) bool { return mib.QuickFixable[code] }

// editorOverlays are the editor's question and the snippets' menu, over the
// whole window: the Library asks the question too, before it opens a file.
func (u *ui) editorOverlays(gtx C) {
	e := &u.editor
	u.fileActionOverlays(gtx)
	if q := e.asking; q != nil {
		if e.askNo.Clicked(gtx) || e.askDlg.Dismissed(gtx) {
			e.asking = nil
			if q.no != nil {
				q.no()
			}
		}
		if e.askYes.Clicked(gtx) {
			e.asking = nil
			q.then()
		}
	}
	if q := e.asking; q != nil {
		th := u.th
		kind := kit.Primary
		if q.danger {
			kind = kit.Danger
		}
		th.Dialog(&e.askDlg, q.title).WithIcon("triangle-alert").Wide(460).Fitted().Layout(gtx,
			func(gtx C) D {
				text := q.text
				if q.say != nil {
					text = q.say()
				}
				return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, text).Wrapped(6).Layout)
			},
			func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
					layout.Rigid(th.Button(&e.askNo, kit.Secondary, u.tr.T("common.cancel")).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(th.Button(&e.askYes, kind, q.yes).Layout),
				)
			})
	}
	if e.started {
		var items []kit.MenuItem
		for _, s := range smiSnippets {
			items = append(items, kit.MenuItem{Label: u.snippetLabel(s.Key)})
		}
		u.th.Menu(&e.snippetMenu, items).Layout(gtx)
		if i, ok := e.snippetMenu.Chosen(); ok && i < len(smiSnippets) {
			u.editorInsert(snippetText(smiSnippets[i]))
		}
		if e.surface != nil {
			u.textMenuOverlay(gtx)
		}
	}
}

// escapeEditor is Escape for the editor: the question first, then the
// symbols.
func (u *ui) escapeEditor() bool {
	e := &u.editor
	switch {
	case e.asking != nil:
		q := e.asking
		e.asking = nil
		if q.no != nil {
			q.no()
		}
		return true
	case u.escapeFileActions():
		return true
	case e.symbolsOpen:
		e.symbolsOpen = false
		return true
	case e.search.goingTo:
		e.search.goingTo = false
		e.focus = true
		return true
	case e.search.open:
		u.closeSearch()
		return true
	case e.surface != nil && e.surface.occurrence != "":
		e.surface.unmark()
		return true
	}
	return false
}

// severityWord is a severity in the window's language, one the table does
// not know read as info.
func (u *ui) severityWord(sev string) string {
	switch normalSeverity(sev) {
	case "error":
		return u.tr.T("mibEditor.problemTable.sev.error")
	case "warning":
		return u.tr.T("mibEditor.problemTable.sev.warning")
	}
	return u.tr.T("mibEditor.problemTable.sev.info")
}

func (u *ui) problemColumnTitle(col string) string {
	switch col {
	case "severity":
		return u.tr.T("mibEditor.problemTable.col.severity")
	case "line":
		return u.tr.T("mibEditor.problemTable.col.line")
	case "message":
		return u.tr.T("mibEditor.problemTable.col.message")
	case "code":
		return u.tr.T("mibEditor.problemTable.col.code")
	}
	return col
}

// snippetLabel names a snippet: the key the webview builds, written whole.
func (u *ui) snippetLabel(key string) string {
	switch key {
	case "objectType":
		return u.tr.T("mibEditor.snippet.objectType")
	case "moduleIdentity":
		return u.tr.T("mibEditor.snippet.moduleIdentity")
	case "textualConvention":
		return u.tr.T("mibEditor.snippet.textualConvention")
	case "table":
		return u.tr.T("mibEditor.snippet.table")
	case "imports":
		return u.tr.T("mibEditor.snippet.imports")
	case "module":
		return u.tr.T("mibEditor.snippet.module")
	}
	return key
}

// The problem table's height, ProblemTable.svelte's: at least problemsMin,
// at most what leaves the editor its share, 180 until it is moved.
const (
	problemsMin     unit.Dp = 72
	problemsDefault unit.Dp = 180
)

// problemsHeight is the rows' height in pixels.
func (u *ui) problemsHeight(gtx C) int {
	t := &u.editor.table
	h := t.height
	if h == 0 {
		h = problemsDefault
	}
	return gtx.Dp(u.clampProblems(gtx, h))
}

func (u *ui) clampProblems(gtx C, h unit.Dp) unit.Dp {
	t := &u.editor.table
	most := max(problemsMin, unit.Dp(float32(t.limit)/gtx.Metric.PxPerDp))
	return min(most, max(problemsMin, h))
}

// problemsGrip is .problems-resize: dragged, or moved by the arrows once it
// has the focus (Shift for bigger steps), to give the table more of the
// height and the editor less.
//
// The grip moves up as the table grows, and a pointer's position comes in
// the grip's coordinates as it was last drawn: the height is the one drawn
// plus how far above where it took the grip the pointer is now.
func (u *ui) problemsGrip(gtx C) D {
	t := &u.editor.table
	c := u.th.C
	cur := unit.Dp(float32(t.drawnAt) / gtx.Metric.PxPerDp)
	if t.drawnAt == 0 {
		cur = problemsDefault
	}
	for {
		ev, ok := t.resize.Update(gtx.Metric, gtx.Source, gesture.Vertical)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			t.grab = ev.Position.Y
			gtx.Execute(key.FocusCmd{Tag: &t.resize})
		case pointer.Drag:
			t.height = u.clampProblems(gtx, cur+unit.Dp((t.grab-ev.Position.Y)/gtx.Metric.PxPerDp))
		}
	}
	for {
		ev, ok := gtx.Event(
			key.FocusFilter{Target: &t.resize},
			key.Filter{Focus: &t.resize, Name: key.NameUpArrow, Optional: key.ModShift},
			key.Filter{Focus: &t.resize, Name: key.NameDownArrow, Optional: key.ModShift},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		step := unit.Dp(20)
		if e.Modifiers.Contain(key.ModShift) {
			step = 80
		}
		if e.Name == key.NameDownArrow {
			step = -step
		}
		cur = u.clampProblems(gtx, cur+step)
		t.height = cur
	}
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(8))
	u.th.Grip(gtx, &t.resize, "move-vertical", float64(problemsMin), float64(u.clampProblems(gtx, 1<<20)), float64(cur), image.Rectangle{Max: size}, func() {
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		t.resize.Add(gtx.Ops)
		event.Op(gtx.Ops, &t.resize)
		pointer.CursorRowResize.Add(gtx.Ops)
	})
	// .grip: 36 by 3, the border's colour, the accent's while it is held,
	// pointed at or focused.
	col := c.Border
	if t.resize.Dragging() || gtx.Focused(&t.resize) {
		col = c.Accent
	}
	x := (size.X - gtx.Dp(36)) / 2
	kit.Fill(gtx, col, image.Rect(x, (size.Y-gtx.Dp(3))/2, x+gtx.Dp(36), (size.Y+gtx.Dp(3))/2), gtx.Dp(2))
	return D{Size: size}
}
