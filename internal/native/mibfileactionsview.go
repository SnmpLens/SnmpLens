package native

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/kit"
)

// The file list's menu and dialogs, drawn over the window.

// fileRowArea draws a row of the file list inside an area that takes a
// right-click on it: the row's handlers are inside it, so a click still
// reaches them.
func fileRowArea(gtx C, tag event.Tag, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	event.Op(gtx.Ops, tag)
	call.Add(gtx.Ops)
	area.Pop()
	return dims
}

// fileActionOverlays reads and draws the list's dialogs, then its menu, which
// is over everything.
func (u *ui) fileActionOverlays(gtx C) {
	e := &u.editor
	fa := &e.fa
	if !e.started {
		return
	}
	u.diagnosisDialog(gtx)
	u.depsDialogView(gtx)
	u.backupsDialogView(gtx)
	u.diffDialogView(gtx)
	u.nameDialogView(gtx)
	items := u.fileMenuItems(fa.menuItems)
	u.th.Menu(&fa.menu, items).Layout(gtx)
	if i, ok := fa.menu.Chosen(); ok && i < len(fa.menuItems) {
		u.fileAction(fa.menuItems[i].action, fa.menuNames)
	}
}

// closeRow is a dialog's actions: Close at the end.
func (u *ui) closeRow(click *widget.Clickable) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
			layout.Rigid(u.th.Button(click, kit.Secondary, u.tr.T("common.close")).Layout),
		)
	}
}

func (u *ui) hint(text string) layout.Widget {
	return u.th.Label(13, u.th.C.Muted, text).Wrapped(4).Layout
}

// nameDialogView is NameDialog.svelte.
func (u *ui) nameDialogView(gtx C) {
	fa := &u.editor.fa
	d := fa.naming
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	if d.cancel.Clicked(gtx) || d.dlg.Dismissed(gtx) {
		fa.naming = nil
		return
	}
	submitted := d.ok.Clicked(gtx)
	for {
		ev, ok := d.field.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
	if submitted {
		u.submitName()
	}
	if fa.naming == nil {
		return
	}
	title, confirm := tr.T("mibEditor.fileActions.renameTitle", "name", d.name), tr.T("mibEditor.fileActions.renameConfirm")
	if d.duplicate {
		title, confirm = tr.T("mibEditor.fileActions.duplicateTitle", "name", d.name), tr.T("mibEditor.fileActions.duplicateConfirm")
	}
	if !d.focused {
		// The name is typed over at once, as NameDialog focuses it.
		d.focused = true
		gtx.Execute(key.FocusCmd{Tag: &d.field})
	}
	empty := strings.TrimSpace(d.field.Text()) == ""
	th.Dialog(&d.dlg, title).WithIcon("pencil").Wide(420).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				rows := []layout.FlexChild{
					layout.Rigid(th.Label(12, th.C.TextLight, tr.T("mibEditor.fileActions.newName")).Layout),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(th.Field(&d.field, "").Layout),
				}
				if d.err != "" {
					rows = append(rows, layout.Rigid(layout.Spacer{Height: 8}.Layout),
						layout.Rigid(th.Label(12, th.C.Bad, d.err).Wrapped(4).Layout))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.cancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&d.ok, kit.Primary, confirm).Off(d.busy || empty).Layout),
			)
		})
}

// backupsDialogView is BackupsDialog.svelte.
func (u *ui) backupsDialogView(gtx C) {
	fa := &u.editor.fa
	d := fa.backups
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	if d.close.Clicked(gtx) || d.dlg.Dismissed(gtx) {
		fa.backups = nil
		return
	}
	for len(d.compare) < len(d.copies) {
		d.compare, d.restore = append(d.compare, widget.Clickable{}), append(d.restore, widget.Clickable{})
	}
	for i := range d.copies {
		if d.compare[i].Clicked(gtx) {
			u.compareBackup(d.copies[i])
		}
		if d.restore[i].Clicked(gtx) {
			u.restoreBackup(d.copies[i])
		}
	}
	if fa.backups == nil {
		return
	}
	title := tr.T("mibEditor.fileActions.backupsTitle", "name", d.name)
	if d.deleted {
		title = tr.T("mibEditor.fileActions.deletedTitle")
	}
	th.Dialog(&d.dlg, title).WithIcon("history").Wide(560).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				switch {
				case d.loading:
					return u.hint(tr.T("common.loading"))(gtx)
				case len(d.copies) == 0 && d.deleted:
					return u.hint(tr.T("mibEditor.fileActions.deletedEmpty"))(gtx)
				case len(d.copies) == 0 && u.team.now.Joined:
					return u.hint(tr.T("native.files.versionsNone"))(gtx)
				case len(d.copies) == 0:
					return u.hint(tr.T("mibEditor.fileActions.backupsEmpty"))(gtx)
				}
				return material.List(th.Material(), &d.list).Layout(gtx, len(d.copies), func(gtx C, i int) D {
					cp := d.copies[i]
					return layout.Inset{Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
						what := []layout.FlexChild{}
						if d.deleted {
							what = append(what, layout.Rigid(th.Code(13, c.Text, cp.Name).Bold().Layout))
						}
						meta := backupSize(cp.Size)
						if cp.By != "" {
							meta += " · " + u.person(cp.By)
						}
						what = append(what,
							layout.Rigid(th.Label(13, c.Text, u.backupWhen(cp.SavedAt)).Layout),
							layout.Rigid(func(gtx C) D {
								parts := []layout.FlexChild{layout.Rigid(th.Label(11, c.Muted, meta).Layout)}
								if cp.Deleted && !d.deleted {
									parts = append(parts, layout.Rigid(th.Label(11, c.Muted, " · ").Layout),
										layout.Rigid(th.Label(11, c.Warn, tr.T("mibEditor.fileActions.deletedTag")).Layout))
								}
								return layout.Flex{}.Layout(gtx, parts...)
							}))
						row := []layout.FlexChild{
							layout.Flexed(1, func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, what...) }),
						}
						if !d.deleted {
							row = append(row, layout.Rigid(th.Button(&d.compare[i], kit.Secondary, tr.T("mibEditor.fileActions.compare")).WithIcon("layers").Smaller().Layout),
								layout.Rigid(layout.Spacer{Width: 8}.Layout))
						}
						if u.mibsBarred() == "" {
							row = append(row, layout.Rigid(th.Button(&d.restore[i], kit.Primary, tr.T("mibEditor.fileActions.restore")).WithIcon("history").Smaller().Layout))
						}
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
					})
				})
			})
		}, u.closeRow(&d.close))
}

// backupSize is size: kilobytes with one decimal, or bytes.
func backupSize(bytes int64) string {
	if bytes >= 1024 {
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%d B", bytes)
}

// diffDialogView is DiffDialog.svelte: the counts, then the changes with
// their context, a run left out said in a line.
func (u *ui) diffDialogView(gtx C) {
	fa := &u.editor.fa
	d := fa.diff
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	if d.close.Clicked(gtx) || d.dlg.Dismissed(gtx) {
		fa.diff = nil
		return
	}
	th.Dialog(&d.dlg, d.title).WithIcon("layers").Wide(880).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				head := func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(th.Label(12, c.Bad, "− "+d.left).Layout),
						layout.Rigid(layout.Spacer{Width: 16}.Layout),
						layout.Rigid(th.Label(12, c.Good, "+ "+d.right).Layout),
						layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
						layout.Rigid(func(gtx C) D {
							if d.d.tooDifferent {
								return D{}
							}
							return layout.Flex{}.Layout(gtx,
								layout.Rigid(th.Code(12, c.Bad, fmt.Sprintf("−%d", d.d.removed)).Layout),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Rigid(th.Code(12, c.Good, fmt.Sprintf("+%d", d.d.added)).Layout),
							)
						}),
					)
				}
				body := func(gtx C) D {
					switch {
					case d.d.tooDifferent:
						return u.hint(tr.T("mibEditor.fileActions.tooDifferent"))(gtx)
					case len(d.rows) == 0:
						return u.hint(tr.T("mibEditor.fileActions.identical"))(gtx)
					}
					return material.List(th.Material(), &d.list).Layout(gtx, len(d.rows), func(gtx C, i int) D {
						return u.diffLine(gtx, d.rows[i])
					})
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(head),
					layout.Rigid(layout.Spacer{Height: 10}.Layout),
					layout.Flexed(1, body),
				)
			})
		}, u.closeRow(&d.close))
}

func (u *ui) diffLine(gtx C, r lineRow) D {
	th := u.th
	c := th.C
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	if r.kind == "skip" {
		return layout.Inset{Top: 3, Bottom: 3, Left: 8}.Layout(gtx,
			th.Label(11, c.Muted, "⋯ "+u.tr.T("mibEditor.fileActions.unchanged", "count", r.count)).Layout)
	}
	mark, fg := " ", c.Text
	var wash color.NRGBA
	switch r.kind {
	case "del":
		mark, fg, wash = "−", c.Bad, kit.Mix(c.Bad, c.Bg, 0.12)
	case "add":
		mark, fg, wash = "+", c.Good, kit.Mix(c.Good, c.Bg, 0.12)
	}
	num := func(n int) string {
		if n == 0 {
			return ""
		}
		return fmt.Sprint(n)
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(40), gtx.Dp(40)
				return th.Code(11, c.Muted, num(r.a)).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(40), gtx.Dp(40)
				return th.Code(11, c.Muted, num(r.b)).Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(16)
				return th.Code(12, fg, mark).Layout(gtx)
			}),
			layout.Flexed(1, th.Code(12, fg, strings.ReplaceAll(r.text, "\t", "    ")).Layout),
		)
	})
	call := m.Stop()
	if r.kind != "same" {
		kit.Fill(gtx, wash, image.Rectangle{Max: dims.Size}, 0)
	}
	call.Add(gtx.Ops)
	return dims
}

// depsDialogView is DepsDialog.svelte: the tree of what the module imports,
// or what imports it, directly then through those; a module the folder holds
// opens in the editor.
func (u *ui) depsDialogView(gtx C) {
	fa := &u.editor.fa
	d := fa.deps
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	c := th.C
	if d.close.Clicked(gtx) || d.dlg.Dismissed(gtx) {
		fa.deps = nil
		return
	}
	for module, click := range d.opens {
		if click.Clicked(gtx) {
			if file := depFile(d.nodes, module); file != "" {
				fa.deps = nil
				u.editorOpen(file)
				return
			}
		}
	}
	title, glyph := tr.T("mibEditor.fileActions.importsTitle", "module", d.module), "route"
	if d.mode == "importers" {
		title, glyph = tr.T("mibEditor.fileActions.importersTitle", "module", d.module), "layers"
	}
	moduleButton := func(module string) layout.Widget {
		return func(gtx C) D {
			click := clickOf(d.opens, module)
			has := depFile(d.nodes, module) != ""
			col := c.Accent
			if !has {
				col = c.Text
			}
			return click.Layout(gtx, func(gtx C) D {
				if has {
					pointer.CursorPointer.Add(gtx.Ops)
				}
				return th.Code(13, col, module).Layout(gtx)
			})
		}
	}
	state := func(text string, bad bool) layout.FlexChild {
		col := c.Muted
		if bad {
			col = c.Bad
		}
		return layout.Rigid(func(gtx C) D { return layout.Inset{Left: 8}.Layout(gtx, th.Label(11, col, text).Layout) })
	}
	var rows []layout.Widget
	switch {
	case d.loading:
		rows = append(rows, u.hint(tr.T("common.loading")))
	case d.mode == "imports" && len(d.tree) == 0:
		rows = append(rows, u.hint(tr.T("mibEditor.fileActions.importsNone")))
	case d.mode == "imports":
		for _, it := range d.tree {
			rows = append(rows, func(gtx C) D {
				parts := []layout.FlexChild{
					layout.Rigid(layout.Spacer{Width: unit.Dp(16 * (it.depth - 1))}.Layout),
					layout.Rigid(moduleButton(it.module)),
				}
				switch it.status {
				case diagMissing:
					parts = append(parts, state(tr.T("mibEditor.fileActions.depMissing"), true))
				case diagOff:
					parts = append(parts, state(tr.T("mibEditor.fileActions.depNotLoaded"), false))
				case diagBuiltIn:
					parts = append(parts, state(tr.T("mibEditor.fileActions.depBuiltIn"), false))
				}
				if it.cycle {
					parts = append(parts, state(tr.T("mibEditor.fileActions.depCycle"), true))
				}
				if it.repeated {
					parts = append(parts, state(tr.T("mibEditor.fileActions.depRepeated"), false))
				}
				return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
				})
			})
		}
	case len(d.direct) == 0:
		rows = append(rows, u.hint(tr.T("mibEditor.fileActions.importersNone")))
	default:
		rows = append(rows, u.subhead(tr.T("mibEditor.fileActions.directly", "count", len(d.direct))))
		for _, m := range d.direct {
			rows = append(rows, func(gtx C) D { return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, moduleButton(m)) })
		}
		if len(d.indirect) > 0 {
			rows = append(rows, u.subhead(tr.T("mibEditor.fileActions.indirectly", "count", len(d.indirect))))
			for _, m := range d.indirect {
				rows = append(rows, func(gtx C) D { return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, moduleButton(m)) })
			}
		}
	}
	th.Dialog(&d.dlg, title).WithIcon(glyph).Wide(520).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return material.List(th.Material(), &d.list).Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
			})
		}, u.closeRow(&d.close))
}

// diagnosisDialog is the file's diagnosis, MibDiagnosis.svelte in a dialog.
func (u *ui) diagnosisDialog(gtx C) {
	fa := &u.editor.fa
	d := fa.diagnosis
	if d == nil {
		return
	}
	th, tr := u.th, u.tr
	if d.close.Clicked(gtx) || d.dlg.Dismissed(gtx) {
		fa.diagnosis = nil
		return
	}
	th.Dialog(&d.dlg, tr.T("mibEditor.fileActions.diagnosisTitle", "name", d.name)).WithIcon("bug").Wide(640).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				if d.result == nil {
					return u.hint(tr.T("mibEditor.fileActions.diagnosing"))(gtx)
				}
				return u.diagnosis(gtx, &d.view, d.result, d.name, "")
			})
		}, u.closeRow(&d.close))
}
