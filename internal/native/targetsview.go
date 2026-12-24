package native

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// targetsOverlay reads and draws the Targets dialog, and the dialog it opened
// over it: the import or the question asked before deleting.
func (u *ui) targetsOverlay(gtx C, f frame) {
	d := &u.targets
	u.updateTargets(gtx, f)
	if !d.open {
		return
	}
	title := u.tr.T("targets.title", "count", len(d.book.List))
	u.th.Dialog(&d.dlg, title).WithIcon("target").Wide(680).Fitted().Layout(gtx, func(gtx C) D {
		return layout.UniformInset(16).Layout(gtx, func(gtx C) D { return u.targetsBody(gtx, f) })
	}, nil)
	if d.importing {
		u.importDialog(gtx)
	}
	if d.question != noQuestion {
		u.questionDialog(gtx)
	}
}

func (u *ui) targetsBody(gtx C, f frame) D {
	d := &u.targets
	children := []layout.FlexChild{
		layout.Rigid(u.groupTabs),
	}
	if d.naming || d.renaming != "" {
		children = append(children, layout.Rigid(u.groupForm))
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
		layout.Rigid(func(gtx C) D { return u.targetActions(gtx, f) }),
	)
	if d.adding {
		children = append(children,
			layout.Rigid(layout.Spacer{Height: 10}.Layout),
			layout.Rigid(func(gtx C) D { return u.addForm(gtx, f) }))
	}
	children = append(children,
		layout.Rigid(layout.Spacer{Height: 10}.Layout),
		layout.Rigid(func(gtx C) D { return u.targetList(gtx, f) }))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// groupTabs is .group-tabs: All, each group with its count and, but for
// Default, its ×, and + to make one; a line under them.
func (u *ui) groupTabs(gtx C) D {
	d := &u.targets
	tabs := []func(C) D{
		func(gtx C) D {
			return u.groupTab(gtx, &d.all, nil, u.tr.T("targets.groups.all"), len(d.book.List), d.group == "")
		},
	}
	for _, g := range d.book.Groups {
		t := d.tab(g.ID)
		var del *widget.Clickable
		if g.ID != "default" {
			del = &t.del
		}
		tabs = append(tabs, func(gtx C) D { return u.groupTab(gtx, &t.click, del, g.Name, d.countIn(g.ID), d.group == g.ID) })
	}
	tabs = append(tabs, func(gtx C) D { return u.groupTab(gtx, &d.newGroup, nil, "+", -1, d.naming) })
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 4, tabs...) })
	call := m.Stop()
	dims.Size.X = gtx.Constraints.Max.X
	call.Add(gtx.Ops)
	line := gtx.Dp(1)
	paint.FillShape(gtx.Ops, u.th.C.Border, clip.Rect{Min: image.Pt(0, dims.Size.Y-line), Max: dims.Size}.Op())
	return dims
}

// groupTab is one .group-tab: its name and count, filled in the accent while
// it is the one shown; count < 0 is the + tab, whose border is dashed in the
// webview and plain here.
func (u *ui) groupTab(gtx C, click, del *widget.Clickable, name string, count int, active bool) D {
	c := u.th.C
	fg := c.Muted
	if active {
		fg = c.OnFill
	} else if click.Hovered() || (del != nil && del.Hovered()) {
		fg = c.Text
	}
	m := op.Record(gtx.Ops)
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return click.Layout(gtx, func(gtx C) D {
				right := unit.Dp(12)
				if del != nil {
					right = 4
				}
				d := layout.Inset{Left: 12, Right: right, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(u.th.Label(12, fg, name).Medium().Layout),
						layout.Rigid(func(gtx C) D {
							if count < 0 {
								return D{}
							}
							return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
								m := op.Record(gtx.Ops)
								d := layout.Inset{Left: 5, Right: 5}.Layout(gtx, u.th.Label(10, fg, strconv.Itoa(count)).Layout)
								call := m.Stop()
								kit.Fill(gtx, kit.Wash(blackOrWhite(c.Dark), 0.12), image.Rectangle{Max: d.Size}, d.Size.Y/2)
								call.Add(gtx.Ops)
								return d
							})
						}),
					)
				})
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			})
		}),
		layout.Rigid(func(gtx C) D {
			if del == nil {
				return D{}
			}
			return del.Layout(gtx, func(gtx C) D {
				d := layout.Inset{Left: 2, Right: 8, Top: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
					return icon.Layout(gtx, "x", 12, fg)
				})
				pointer.CursorPointer.Add(gtx.Ops)
				return d
			})
		}),
	)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	switch {
	case active:
		kit.Fill(gtx, c.Fill, r, gtx.Dp(4))
	case click.Hovered() || (del != nil && del.Hovered()):
		kit.Fill(gtx, c.Hover(), r, gtx.Dp(4))
	}
	if !active {
		kit.Outline(gtx, c.Border, r, gtx.Dp(4), gtx.Dp(1))
	}
	call.Add(gtx.Ops)
	return dims
}

// groupForm is .group-add-form, for a new group or one renamed.
func (u *ui) groupForm(gtx C) D {
	d := &u.targets
	ed, ok, cancel, label := &d.groupName, &d.groupOK, &d.groupCancel, u.tr.T("common.add")
	if d.renaming != "" {
		ed, ok, cancel, label = &d.rename, &d.renameOK, &d.renameCancel, u.tr.T("common.save")
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.UniformInset(8).Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.th.Field(ed, u.tr.T("targets.groups.namePlaceholder")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(u.th.Button(ok, kit.Primary, label).Smaller().Off(strings.TrimSpace(ed.Text()) == "").Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(u.th.Button(cancel, kit.Tertiary, u.tr.T("common.cancel")).Smaller().Layout),
			)
		})
		call := m.Stop()
		kit.Fill(gtx, u.th.C.Bg, image.Rectangle{Max: dims.Size}, gtx.Dp(4))
		call.Add(gtx.Ops)
		return dims
	})
}

// targetActions is .target-actions, on the right: Test all, Import, Delete
// all, and Add, which closes the form it opened.
func (u *ui) targetActions(gtx C, f frame) D {
	d := &u.targets
	enabled := 0
	for _, t := range d.book.List {
		if t.Enabled {
			enabled++
		}
	}
	add := u.th.Button(&d.addBtn, kit.Primary, u.tr.T("targets.addButton")).Smaller()
	if d.adding {
		add = u.th.Button(&d.addBtn, kit.Primary, "").WithIcon("x").Smaller()
	}
	// A group's, switched together: it is set aside in one go.
	shown := d.shown()
	all := u.tr.T("native.targets.allOff")
	if !slices.ContainsFunc(shown, func(t app.Target) bool { return t.Enabled }) {
		all = u.tr.T("native.targets.allOn")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if d.group == "" || len(shown) < 2 {
				return D{}
			}
			return u.th.Button(&d.switchShown, kit.Tertiary, all).Smaller().Layout(gtx)
		}),
		layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
		layout.Rigid(u.th.Button(&d.testAll, kit.Tertiary, u.tr.T("targets.testAll")).WithIcon("plug").Smaller().Off(enabled == 0 || !f.started).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(u.th.Button(&d.importBtn, kit.Tertiary, u.tr.T("targets.import.button")).WithIcon("clipboard-list").Smaller().Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(u.th.Button(&d.deleteShown, kit.Danger, u.tr.T("targets.deleteAll")).WithIcon("trash-2").Smaller().Off(len(d.shown()) == 0).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(add.Layout),
	)
}

// addForm is .add-form: the address, Detect, the label, the identifiers, the
// preset, Add; then what Detect found.
func (u *ui) addForm(gtx C, f frame) D {
	d := &u.targets
	th, tr := u.th, u.tr
	address := strings.TrimSpace(d.address.Text())
	cells := []func(C) D{
		th.Field(&d.address, tr.T("targets.addressPlaceholder")).Code().Wide(210).Layout,
		func(gtx C) D {
			label := tr.T("targets.presetDetect")
			if d.identifying {
				label = tr.T("common.working")
			}
			return th.Button(&d.detect, kit.Tertiary, label).Smaller().Off(address == "" || d.identifying || !f.started).Layout(gtx)
		},
		th.Field(&d.label, tr.T("targets.labelPlaceholder")).Wide(170).Layout,
	}
	if len(d.book.Profiles) > 0 {
		names := []string{tr.T("profiles.useDefault")}
		for _, p := range d.book.Profiles {
			names = append(names, p.Name+" · "+p.Version)
		}
		cells = append(cells, th.Select(&d.profile, names...).Wide(200).Layout)
	}
	if len(d.presets) > 0 {
		names := []string{tr.T("targets.presetPick")}
		for _, p := range d.presets {
			names = append(names, presetLabel(p))
		}
		cells = append(cells, th.Select(&d.preset, names...).Wide(220).Layout)
	} else {
		cells = append(cells, func(gtx C) D {
			return layout.Inset{Top: 7}.Layout(gtx, th.Label(12, th.C.Muted, tr.T("targets.presetNone")).Layout)
		})
	}
	cells = append(cells, func(gtx C) D {
		label := tr.T("common.add")
		if d.binding {
			label = tr.T("common.working")
		}
		return th.Button(&d.add, kit.Primary, label).Smaller().Off(address == "" || d.binding).Layout(gtx)
	})
	m := op.Record(gtx.Ops)
	dims := layout.UniformInset(10).Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 8, cells...) }),
			layout.Rigid(func(gtx C) D {
				id := d.identity
				if id == nil {
					return D{}
				}
				text, col := identityText(id, tr, u.anon.on), th.C.Muted
				if id.Error != "" {
					text, col = id.Error, th.C.Bad
				}
				return layout.Inset{Top: 8}.Layout(gtx, th.Label(12, col, text).Wrapped(3).Layout)
			}),
		)
	})
	call := m.Stop()
	dims.Size.X = gtx.Constraints.Max.X
	kit.Fill(gtx, u.th.C.Bg, image.Rectangle{Max: dims.Size}, gtx.Dp(4))
	call.Add(gtx.Ops)
	return dims
}

// identityText is what Detect found: the vendor and the description, then how
// many presets claim the device. In Anonymous Mode it says the equipment was
// identified and no more: the sysObjectID names a make and a model as
// plainly as sysDescr does.
func identityText(id *app.DeviceIdentity, tr interface {
	T(key string, args ...any) string
}, anon bool) string {
	var parts []string
	switch {
	case anon:
		parts = append(parts, tr.T("targets.presetDeviceMasked"))
	case id.SysDescr != "":
		parts = append(parts, id.Vendor, id.SysDescr)
	default:
		parts = append(parts, id.Vendor, id.SysObjectID)
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	matched := tr.T("targets.presetNoMatch")
	if id.Matched > 0 {
		matched = tr.T("targets.presetMatched", "count", id.Matched)
	}
	// A description is prose over several lines; one is enough here.
	return strings.Join(strings.Fields(strings.Join(parts, " — ")), " ") + "  " + matched
}

// targetList is .target-list: a row per target of the tab shown, its preset
// line under it when open, or what to do when there is none.
func (u *ui) targetList(gtx C, f frame) D {
	d := &u.targets
	shown := d.shown()
	if len(shown) == 0 {
		return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, u.th.Label(13, u.th.C.Muted, u.tr.T("targets.empty")).Wrapped(3).Layout)
		})
	}
	return material.List(u.th.Material(), &d.list).Layout(gtx, len(shown), func(gtx C, i int) D {
		t := shown[i]
		return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return u.targetRowView(gtx, f, t) }),
				layout.Rigid(func(gtx C) D {
					if d.presetFor != t.Address {
						return D{}
					}
					return u.presetLine(gtx, f)
				}),
				layout.Rigid(func(gtx C) D {
					if d.overridesFor != t.Address {
						return D{}
					}
					return u.overridesView(gtx)
				}),
			)
		})
	})
}

// targetRowView is .target-item: on or off, the address and its badges, the
// label, the test's mark, the group, and the row's buttons; dimmed while off.
func (u *ui) targetRowView(gtx C, f frame, t app.Target) D {
	d := &u.targets
	c, th := u.th.C, u.th
	r := d.row(t.Address)
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 10, Right: 6, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		var dim paint.OpacityStack
		if !t.Enabled {
			dim = paint.PushOpacity(gtx.Ops, 0.5)
		}
		children := []layout.FlexChild{
			layout.Rigid(th.Checkbox(&r.enabled, "").Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
		}
		if d.editing == t.Address {
			children = append(children,
				layout.Rigid(th.Field(&d.editAddress, "").Code().Wide(200).Layout),
				layout.Rigid(th.IconButton(&d.editOK, "check").Layout),
				layout.Rigid(th.IconButton(&d.editCancel, "x").Layout),
			)
		} else {
			children = append(children, layout.Rigid(func(gtx C) D { return u.targetAddress(gtx, t) }))
		}
		children = append(children,
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Field(&r.label, u.tr.T("targets.labelPlaceholder")).Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx C) D { return u.testMark(gtx, d.status[t.Address]) }),
		)
		if len(d.book.Groups) > 1 {
			names := make([]string, len(d.book.Groups))
			for i, g := range d.book.Groups {
				names[i] = g.Name
			}
			children = append(children,
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(th.Select(&r.group, names...).Wide(110).Layout))
		}
		running := d.status[t.Address] == testRunning
		children = append(children,
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			layout.Rigid(func(gtx C) D {
				return th.Tip(&r.sheetTip, u.tr.T("native.sheet.open")).Layout(gtx, th.IconButton(&r.sheet, sheetIcon).Off(!f.started).Layout)
			}),
			layout.Rigid(th.IconButton(&r.edit, "pencil").Off(d.editing == t.Address).Layout),
			layout.Rigid(th.IconButton(&r.preset, "layers").On(d.presetFor == t.Address).Layout),
			layout.Rigid(th.IconButton(&r.overrides, "sliders-horizontal").On(d.overridesFor == t.Address).Layout),
			layout.Rigid(th.IconButton(&r.test, "plug").Off(running || !t.Enabled || !f.started).Layout),
			layout.Rigid(th.IconButton(&r.del, "trash-2").Layout),
		)
		dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		if !t.Enabled {
			dim.Pop()
		}
		return dims
	})
	call := m.Stop()
	rect := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Bg, rect, gtx.Dp(4))
	kit.Outline(gtx, c.Border, rect, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// targetAddress is the address in the monospace, muted while the target is
// off, with a badge for its overrides and one for its profile.
func (u *ui) targetAddress(gtx C, t app.Target) D {
	d := &u.targets
	c := u.th.C
	col := c.Text
	if !t.Enabled {
		col = c.Muted
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(220))
			return u.th.Code(13, col, u.anon.shownAddr(t.Address)).Medium().Layout(gtx)
		}),
		layout.Rigid(func(gtx C) D {
			if !d.book.HasOverrides(t.Address) {
				return D{}
			}
			return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "sliders-horizontal", 11, c.Accent) })
		}),
		layout.Rigid(func(gtx C) D {
			if d.profileName(t.Address) == "" {
				return D{}
			}
			return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "key-round", 11, c.Accent) })
		}),
	)
}

// testMark is .target-status: the test running, passed or failed.
func (u *ui) testMark(gtx C, s testState) D {
	c := u.th.C
	size := image.Pt(gtx.Dp(24), gtx.Dp(16))
	glyph, col := "", c.Muted
	switch s {
	case testRunning:
		glyph = "loader-circle"
	case testPassed:
		glyph, col = "circle-check", c.Good
	case testFailed:
		glyph, col = "circle-x", c.Bad
	}
	if glyph != "" {
		defer op.Offset(image.Pt((size.X-gtx.Dp(15))/2, 0)).Push(gtx.Ops).Pop()
		icon.Layout(gtx, glyph, 15, col)
	}
	return D{Size: size}
}

// presetLine is .preset-row: the presets that can be bound and Bind, or that
// there is none; then what is bound to this target already.
func (u *ui) presetLine(gtx C, f frame) D {
	d := &u.targets
	th, tr := u.th, u.tr
	return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 10, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
			var cells []func(C) D
			if len(d.presets) == 0 {
				cells = append(cells, th.Label(12, th.C.Muted, tr.T("targets.presetNone")).Layout)
			} else {
				names := []string{tr.T("targets.presetPick")}
				for _, p := range d.presets {
					names = append(names, presetLabel(p))
				}
				label := tr.T("targets.presetBind")
				if d.rowBinding {
					label = tr.T("common.working")
				}
				cells = append(cells,
					th.Select(&d.rowPreset, names...).Wide(260).Layout,
					th.Button(&d.rowBind, kit.Primary, label).Smaller().Off(d.rowPreset.Selected == 0 || d.rowBinding || !f.started).Layout,
				)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return kit.Flow(gtx, 8, cells...) }),
				layout.Rigid(func(gtx C) D {
					if len(d.bound) == 0 {
						return D{}
					}
					note := tr.T("targets.presetAlreadyBound", "names", strings.Join(d.bound, ", "))
					return layout.Inset{Top: 6}.Layout(gtx, th.Label(12, th.C.Muted, note).Wrapped(3).Layout)
				}),
			)
		})
		call := m.Stop()
		dims.Size.X = gtx.Constraints.Max.X
		kit.Fill(gtx, th.C.Bg, image.Rectangle{Max: dims.Size}, gtx.Dp(4))
		call.Add(gtx.Ops)
		return dims
	})
}

// importDialog is the import's own modal: the hint, a list to paste, Import.
func (u *ui) importDialog(gtx C) {
	d := &u.targets
	th, tr := u.th, u.tr
	th.Dialog(&d.importDlg, tr.T("targets.import.title")).WithIcon("clipboard-list").Wide(520).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, th.C.Muted, tr.T("targets.import.hint")).Wrapped(4).Layout),
					layout.Rigid(layout.Spacer{Height: 12}.Layout),
					layout.Rigid(th.Field(&d.importText, tr.T("targets.import.placeholder")).Code().Rows(8).Layout),
				)
			})
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(th.Button(&d.importCancel, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&d.importOK, kit.Primary, tr.T("targets.import.button")).
					Off(strings.TrimSpace(d.importText.Text()) == "").Layout),
			)
		})
}

// questionDialog asks before deleting a group or every target shown, as the
// webview's confirm() does.
func (u *ui) questionDialog(gtx C) {
	d := &u.targets
	th, tr := u.th, u.tr
	text := tr.T("targets.groups.deleteConfirm")
	if d.question == askDeleteShown {
		text = tr.T("targets.deleteAllConfirm", "count", d.questionCount)
	}
	th.Dialog(&d.questionDlg, tr.T("common.confirm")).WithIcon("trash-2").Wide(440).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, text).Wrapped(4).Layout)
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
