package native

import (
	"image"
	"io"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// operationsPage is the Operations tab: the query on one line — the operation,
// the OID, the button —, what else the operation asks for, and what the last
// one found, target by target.
func (u *ui) operationsPage(gtx C, f frame) D {
	o := &u.ops
	u.follow(u.mib.sel)
	u.operationsUpdate(gtx, f)
	th := u.th
	parts := []layout.Widget{func(gtx C) D { return u.queryLine(gtx, f) }, u.queriesView}
	if rows := u.opOptions(f); len(rows) > 0 {
		parts = append(parts, func(gtx C) D { return u.rows(gtx, 10, rows...) })
	}
	if o.live != nil && o.live.seen != nil {
		parts = append(parts, u.liveView)
	}
	if o.shown != nil && len(o.shown.cards) > 0 {
		parts = append(parts, u.resultsHeader)
		if o.shown.file != "" {
			parts = append(parts, u.fileLine)
		}
		if o.shown.ran.Cut() {
			parts = append(parts, u.cutView)
		}
		if o.compareOn && o.shown.cmp != nil {
			parts = append(parts, func(gtx C) D { return u.compareView(gtx, o.shown.cmp) })
		}
		if o.matrixOn && o.shown.mx != nil {
			parts = append(parts, func(gtx C) D { return u.matrixView(gtx, o.shown.mx) })
		} else {
			for _, c := range o.shown.cards {
				parts = append(parts, func(gtx C) D { return u.resultCardView(gtx, c) })
			}
		}
	}
	parts = append(parts, u.recentView)
	o.page.Axis = layout.Vertical
	return layout.Inset{Top: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx C) D {
		return material.List(th.Material(), &o.page).Layout(gtx, len(parts), func(gtx C, i int) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, parts[i])
		})
	})
}

// operationsUpdate reads what was done on the page since the last frame.
func (u *ui) operationsUpdate(gtx C, f frame) {
	o := &u.ops
	// Open, a row's menu reads the arrows and Enter before the table does.
	if o.menu.IsOpen() {
		o.menu.Update(gtx, u.opMenuItems())
	}
	if o.cellMenu.IsOpen() {
		o.cellMenu.Update(gtx, u.cellItems())
	}
	u.queriesUpdate(gtx)
	u.recentUpdate(gtx)
	o.tab.Update(gtx)
	k := o.tab.Selected
	for i := range o.oid {
		for {
			ev, ok := o.oid[i].Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.SubmitEvent); ok && i == k && u.canRun(f) {
				u.runOrAsk(k, f.head.version)
			}
		}
	}
	if o.every.Clicked(gtx) {
		o.only = ""
	}
	u.instanceChanged()
	if o.autoGet.Update(gtx) {
		on, src := o.autoGet.Value, u.app
		go func() {
			if err := src.SetAutoGet(on); err != nil {
				u.failed(err)
			}
		}()
	}
	if o.autoFill.Update(gtx) {
		on, src := o.autoFill.Value, u.app
		go func() {
			if err := src.SetAutoFillSet(on); err != nil {
				u.failed(err)
			}
		}()
	}
	u.setUpdate(gtx)
	if o.run.Clicked(gtx) {
		if o.live != nil && o.live.seen != nil && o.live.asking() {
			u.stopRun()
		} else if u.canRun(f) {
			u.runOrAsk(k, f.head.version)
		}
	}
	u.liveUpdate(gtx)
	u.cutUpdate(gtx)
	if o.open.Clicked(gtx) {
		u.openWalk()
	}
	if o.shown == nil {
		return
	}
	u.refreshUpdate(gtx)
	u.renameResults()
	u.compareUpdate(gtx)
	u.opExportsUpdate(gtx)
	for ci, c := range o.shown.cards {
		if c.copyOID.Clicked(gtx) && c.res.Result != nil {
			u.copyAs(gtx, c.res.Result.Oid, u.tr.T("common.oid"))
		}
		if c.copyValue.Clicked(gtx) && c.res.Result != nil {
			u.copyAs(gtx, rawText(c.res.Result.Value), u.tr.T("common.value"))
		}
		if c.ask.Clicked(gtx) {
			u.askAboutResult(c)
		}
		if c.save.Clicked(gtx) {
			u.saveWalk(c)
		}
		if c.findOID.Clicked(gtx) && c.res.Result != nil {
			u.openFinder(c.res.Result.Oid)
		}
		// The buttons of the rows drawn, which are the only ones made.
		for oid, b := range c.finds {
			if b.Clicked(gtx) {
				u.openFinder(oid)
			}
		}
		if !c.walk {
			continue
		}
		if o.shown.table != nil {
			u.tableUpdate(gtx, ci, c)
			if o.shown.tableView {
				continue
			}
		}
		for _, ev := range c.table.Update(gtx) {
			switch ev.Kind {
			case kit.TableDouble:
				u.useOID(c.walked[ev.Row].oid)
			case kit.TableMenu:
				o.menuCard, o.menuRow = ci, ev.Row
				o.menu.Open(u.th)
			case kit.TableKey:
				switch {
				case ev.Name == "C":
					u.copyAs(gtx, c.table.Copy(c.model(u)), u.tr.T("results.title"))
				case (ev.Name == key.NameReturn || ev.Name == key.NameEnter) && ev.Row >= 0:
					u.useOID(c.walked[ev.Row].oid)
				}
			}
		}
	}
}

// canRun says whether the form can be sent: nothing running, an OID, for
// SET an object that can be written, and for GETBULK a version that has it
// and numbers within their bounds.
func (u *ui) canRun(f frame) bool {
	o := &u.ops
	k := o.tab.Selected
	if o.busy || strings.TrimSpace(o.oid[k].Text()) == "" {
		return false
	}
	switch k {
	case opSet:
		return u.maySet(o.node)
	case opGetBulk:
		return f.head.version != "v1" && o.bulkFields()
	case opWalk:
		_, ok := optional(&o.walkRep, maxRepLimit)
		return ok
	}
	return true
}

// runOrAsk sends operation k, a SET once it is confirmed.
func (u *ui) runOrAsk(k int, version string) {
	if k == opSet {
		u.askSet()
		return
	}
	u.runOperation(k, version)
}

// copyAs puts s on the clipboard and says what was copied, as
// utils/clipboard.js does.
func (u *ui) copyAs(gtx C, s, label string) {
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(s))})
	u.saysHere().Add(u.tr.T("clipboard.copied", "label", label), kit.StateGood, gtx.Now)
}

// oneLine is the width, in dp, from which the query is on one line.
const oneLine = 760

// queryLine is the query: the operation, the OID and the button that sends it,
// on one line, or the operations over the two others where there is not room.
func (u *ui) queryLine(gtx C, f frame) D {
	o := &u.ops
	th, tr := u.th, u.tr
	k := o.tab.Selected
	ops := th.Segmented(&o.tab, tr.T("operations.get"), tr.T("operations.set"), tr.T("operations.getNext"),
		tr.T("operations.getBulk"), tr.T("operations.walk")).Layout
	field := th.Field(&o.oid[k], u.opPlaceholder(k)).Code().Layout
	run := u.runButton(f)
	gap := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < oneLine {
		return u.rows(gtx, 8, ops, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, field), gap, layout.Rigid(run))
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(ops), gap, layout.Flexed(1, field), gap, layout.Rigid(run))
}

// opPlaceholder is an OID of the kind operation k takes.
func (u *ui) opPlaceholder(k int) string {
	switch k {
	case opGet:
		return u.tr.T("native.operations.oidsPlaceholder")
	case opGetBulk:
		return u.tr.T("operations.getBulkOidPlaceholder")
	case opWalk:
		return u.tr.T("operations.walkOidPlaceholder")
	}
	return u.tr.T("operations.oidPlaceholder")
}

// runButton sends the operation, and stops it once it is seen to last.
func (u *ui) runButton(f frame) layout.Widget {
	o := &u.ops
	th, tr := u.th, u.tr
	if o.live != nil && o.live.seen != nil && o.live.asking() {
		return th.Button(&o.run, kit.Danger, tr.T("common.stop")).WithIcon("square").Off(o.live.stopping).Layout
	}
	label, glyph := opRunWords(u, o.tab.Selected)
	if o.busy {
		label, glyph = tr.T("common.working"), "loader-circle"
	}
	return th.Button(&o.run, kit.Primary, label).WithIcon(glyph).Off(!u.canRun(f)).Layout
}

// getChoices are what a GET does by itself.
func (u *ui) getChoices() []func(C) D {
	o := &u.ops
	th, tr := u.th, u.tr
	if o.tab.Selected != opGet {
		return nil
	}
	return []func(C) D{
		func(gtx C) D {
			return th.Tip(&o.autoTip, tr.T("operations.autoGetHint")).Layout(gtx, th.Checkbox(&o.autoGet, tr.T("operations.autoGet")).Layout)
		},
		func(gtx C) D {
			return th.Tip(&o.fillTip, tr.T("operations.autoFillSetHint")).Layout(gtx, th.Checkbox(&o.autoFill, tr.T("operations.autoFillSet")).Layout)
		},
	}
}

// inline is .form-group: the label on the left, at least 90 dp wide, then
// what it names.
func (u *ui) inline(gtx C, label string, w layout.Widget) D {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Dp(90)
			return layout.Inset{Right: 10}.Layout(gtx, u.th.Label(13, u.th.C.TextLight, label).Layout)
		}),
		layout.Flexed(1, w),
	)
}

// opOptions is what the operation chosen asks for beside its OID, and the one
// target it is for.
func (u *ui) opOptions(f frame) []layout.Widget {
	o := &u.ops
	th, tr := u.th, u.tr
	k := o.tab.Selected
	var rows []layout.Widget
	if o.only != "" {
		rows = append(rows, func(gtx C) D {
			return u.inline(gtx, tr.T("common.target"), func(gtx C) D {
				return kit.Flow(gtx, 10, func(gtx C) D { return u.removable(gtx, &o.every, u.anon.shownAs(o.only, o.onlyName)) },
					func(gtx C) D {
						return layout.Inset{Top: 5}.Layout(gtx, th.Label(12, th.C.Muted, tr.T("native.operations.only")).Wrapped(2).Layout)
					})
			})
		})
	}
	switch k {
	case opGet:
		if n := o.node; n != nil && !o.several() && canGet(n.MibType) {
			rows = append(rows, u.instanceRow)
		}
	case opSet:
		rows = append(rows, u.setRows()...)
	case opGetNext:
		rows = append(rows, th.Label(12, th.C.Muted, tr.T("operations.getNextHint")).Wrapped(4).Layout)
	case opGetBulk:
		rows = append(rows, func(gtx C) D {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
			return u.formGrid(gtx,
				u.numberField(tr.T("operations.maxRepetitions"), &o.maxRep, maxRepLimit),
				func(gtx C) D {
					if o.toEnd.Value {
						gtx = gtx.Disabled() // a walk has none
						return u.labelled(gtx, tr.T("operations.nonRepeaters"), th.Field(&o.nonRep, "").Off(true).Layout)
					}
					return u.numberField(tr.T("operations.nonRepeaters"), &o.nonRep, nonRepLimit)(gtx)
				})
		}, func(gtx C) D {
			return th.Tip(&o.endTip, tr.T("native.operations.toEndHint")).Layout(gtx, th.Checkbox(&o.toEnd, tr.T("native.operations.toEnd")).Layout)
		})
		if f.head.version == "v1" {
			rows = append(rows, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, th.C.Warn) }),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Flexed(1, th.Label(12, th.C.Warn, tr.T("operations.getBulkV1Warning")).Wrapped(4).Layout),
				)
			})
		}
	case opWalk:
		rows = append(rows, func(gtx C) D {
			return u.inline(gtx, tr.T("operations.maxRepetitions"), func(gtx C) D {
				_, ok := optional(&o.walkRep, maxRepLimit)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Field(&o.walkRep, tr.T("native.operations.asTheTarget")).Wide(160).Wrong(!ok).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Flexed(1, th.Label(12, th.C.Muted, tr.T("native.operations.walkRepetitionsHint")).Wrapped(4).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(th.Button(&o.open, kit.Secondary, tr.T("native.operations.openFile")).WithIcon("folder-open").Off(o.busy).Layout),
				)
			})
		})
	}
	return rows
}

// opRunWords is the button of operation k, as the webview words it.
func opRunWords(u *ui, k int) (string, string) {
	switch k {
	case opSet:
		return u.tr.T("operations.executeSet"), "upload"
	case opGetNext:
		return u.tr.T("operations.executeGetNext"), "arrow-right-to-line"
	case opGetBulk:
		return u.tr.T("operations.executeGetBulk"), "layers"
	case opWalk:
		return u.tr.T("operations.executeWalk"), "footprints"
	}
	return u.tr.T("operations.executeGet"), "download"
}

// instanceRow is the instance a GET asks for: a column's, typed in, or a
// scalar's .0.
func (u *ui) instanceRow(gtx C) D {
	o := &u.ops
	th, tr := u.th, u.tr
	if o.node == nil || o.several() {
		return D{}
	}
	switch o.node.MibType {
	case "Column":
		return u.inline(gtx, tr.T("operations.instanceLabel"), func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Field(&o.instance, "0").Code().Wide(160).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(12, th.C.Muted, tr.T("operations.instanceHint")).Wrapped(4).Layout),
			)
		})
	case "Scalar":
		return u.inline(gtx, tr.T("operations.instanceLabel"), th.Code(13, th.C.Muted, tr.T("operations.scalarInstance")).Layout)
	}
	return D{}
}

// resultCardView is one target's answer: the target and how long it took,
// then the error, the value read, or the walk's varbinds in a table.
func (u *ui) resultCardView(gtx C, c *resultCard) D {
	th, tr := u.th, u.tr
	state, glyph := kit.StateGood, "circle-check"
	switch {
	case c.res.Error == snmp.Stopped:
		state, glyph = kit.StateWarn, "square"
	case c.res.Error != "":
		state, glyph = kit.StateBad, "circle-x"
	case c.res.Partial != "":
		state, glyph = kit.StateWarn, "triangle-alert"
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 15, th.C.Kind(state)) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(th.Label(14, th.C.Text, u.anon.shownAs(c.res.Target, c.label)).Bold().Layout),
			layout.Rigid(func(gtx C) D {
				if c.res.ResponseTimeMs == 0 {
					return D{}
				}
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
					return th.Tag(gtx, th.C.Muted, count(int(c.res.ResponseTimeMs))+"ms")
				})
			}),
			layout.Rigid(func(gtx C) D {
				if c.res.Partial == "" {
					return D{}
				}
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
					return th.Tag(gtx, th.C.Warn, tr.T("native.operations.incomplete"))
				})
			}),
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(func(gtx C) D { return u.askButton(gtx, &c.ask, &c.askTip) }),
		)
	}}
	if c.missed != "" {
		rows = append(rows, th.Label(13, th.C.Warn, tr.T("native.operations.missed", "error", c.missed)).Wrapped(3).Layout)
	}
	if c.res.Partial != "" {
		rows = append(rows, th.Label(13, th.C.Warn, u.whyCut(opWalk, c.res.Partial)).Wrapped(4).Layout)
	}
	switch {
	case c.res.Error == snmp.Stopped:
		rows = append(rows, th.Label(13, th.C.Warn, u.whyCut(c.kind, c.res.Error)).Wrapped(4).Layout)
	case c.res.Error != "":
		rows = append(rows, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(th.Label(13, th.C.Bad, tr.T("common.error")+": ").Bold().Layout),
				layout.Flexed(1, th.Label(13, th.C.Bad, c.res.Error).Wrapped(6).Layout),
			)
		})
	case c.walk:
		rows = append(rows, u.walkSummary(c))
		tabled := !c.plain && u.ops.shown != nil && u.ops.shown.table != nil
		if tabled {
			rows = append(rows, func(gtx C) D { return u.viewToggle(gtx, c) })
		}
		if tabled && u.ops.shown.tableView {
			rows = append(rows, func(gtx C) D { return u.tableView(gtx, c) })
		} else {
			rows = append(rows, func(gtx C) D { return u.walkTable(gtx, c) })
		}
	case c.res.Result != nil:
		rows = append(rows, u.readFields(c))
	}
	return th.Card(gtx, 14, func(gtx C) D { return u.rows(gtx, 10, rows...) })
}

// field is a result's field: its label in a column of its own, then what
// it holds, and a button to copy it when there is one.
func (u *ui) field(label string, w layout.Widget, copy *widget.Clickable) layout.Widget {
	th := u.th
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Dp(70)
				return th.Label(12, th.C.Muted, label).Bold().Layout(gtx)
			}),
			layout.Flexed(1, w),
			layout.Rigid(func(gtx C) D {
				if copy == nil {
					return D{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, th.IconButton(copy, "copy").Smaller().Layout)
			}),
		)
	}
}

// readFields is what a GET or a GETNEXT read: the OID, its type and the
// name the MIBs give it, the value.
func (u *ui) readFields(c *resultCard) layout.Widget {
	th, tr := u.th, u.tr
	r := c.res.Result
	return func(gtx C) D {
		return u.rows(gtx, 6,
			u.field(tr.T("common.oid"), func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Code(13, th.C.Text, r.Oid).Layout),
					layout.Rigid(func(gtx C) D {
						// Offered where the loaded MIBs name the OID short of
						// an object, as the webview's results offer it.
						if !c.short || c.plain {
							return D{}
						}
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
							return th.Tip(&c.findTip, tr.T("mibFinder.findIts")).Layout(gtx, th.IconButton(&c.findOID, "package").Smaller().Layout)
						})
					}),
				)
			}, &c.copyOID),
			u.field(tr.T("common.type"), func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(th.Label(13, th.C.Text, r.Type).Layout),
					layout.Rigid(func(gtx C) D {
						if c.name == "" {
							return D{}
						}
						return th.Code(13, th.C.Accent, " ("+c.name+")").Layout(gtx)
					}),
				)
			}, nil),
			u.field(tr.T("common.value"), func(gtx C) D {
				return u.marked(gtx, c.changed[r.Oid], th.Code(13, th.C.Text, c.value).Wrapped(20).Layout)
			}, &c.copyValue),
		)
	}
}

// walkSummary is the walk's base OID and how many varbinds came back, and
// the walk saved as a file. Several OIDs read at once have no base.
func (u *ui) walkSummary(c *resultCard) layout.Widget {
	th, tr := u.th, u.tr
	return func(gtx C) D {
		found := layout.Rigid(th.Label(12, th.C.Muted, tr.T("results.resultsFound", "count", len(c.walked))).Layout)
		if c.res.Result.Type == "GetResponse" {
			return layout.Flex{}.Layout(gtx, found)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Label(12, th.C.Muted, tr.T("results.baseOid")).Bold().Layout),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(th.Code(13, th.C.Text, c.res.Result.Oid).Layout),
			layout.Rigid(layout.Spacer{Width: 20}.Layout),
			found,
			layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
			layout.Rigid(func(gtx C) D {
				if !c.savable() {
					return D{}
				}
				return th.Button(&c.save, kit.Tertiary, tr.T("native.operations.saveWalk")).WithIcon("download").Smaller().Layout(gtx)
			}),
		)
	}
}

// walkTable is a walk's varbinds: searched, sorted, their columns moved,
// copied; a double click or Return loads a row's OID into GET.
func (u *ui) walkTable(gtx C, c *resultCard) D {
	th := u.th
	m := c.model(u)
	m.Cell = func(gtx C, row, col int) D {
		r := c.walked[row]
		size := unit.Sp(th.TextSize - 1)
		switch col {
		case 0:
			name := th.Code(size, th.C.Accent, r.name).Layout
			if r.vendor {
				name = th.Label(size, th.C.Muted, r.name).Layout
			}
			if !r.short || c.plain {
				return name(gtx)
			}
			// The finder, offered on a row the loaded MIBs name short of an
			// object, as the webview's .btn-find-mib.
			if c.finds == nil {
				c.finds = map[string]*widget.Clickable{}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, name),
				layout.Rigid(th.IconButton(clickOf(c.finds, r.oid), "package").Smaller().Layout),
			)
		case 1:
			return th.Code(size, th.C.Muted, r.oid).Layout(gtx)
		case 2:
			return th.Label(size, th.C.TextLight, r.typ).Layout(gtx)
		}
		if r.typ == "Error" {
			return th.Label(size, th.C.Bad, r.value).Layout(gtx)
		}
		return u.marked(gtx, c.changed[r.oid], th.Code(size, th.C.Text, r.value).Layout)
	}
	table := th.Table(&c.table, m)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return table.SearchField(gtx, u.tr.T("results.filterPlaceholder")) }),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			// Its header and a line a varbind, as the kit draws them in
			// monospace, up to a screenful; past that it scrolls.
			h := min(gtx.Dp(28)+len(c.walked)*gtx.Dp(29)+gtx.Dp(2), gtx.Dp(420))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
			return table.Layout(gtx)
		}),
	)
}

// opMenuItems is a walk row's menu.
func (u *ui) opMenuItems() []kit.MenuItem {
	tr := u.tr
	items := []kit.MenuItem{
		{Label: tr.T("results.useInGet"), Icon: "download"},
		{Label: tr.T("native.operations.addToGet"), Icon: "plus"},
		{Line: true},
		{Label: tr.T("common.copyOid"), Icon: "copy"},
		{Label: tr.T("common.copyValue"), Icon: "copy"},
	}
	if u.m.assist.found {
		items = append(items, kit.MenuItem{Line: true}, kit.MenuItem{Label: tr.T("native.assistant.ask"), Icon: "message-square"})
	}
	return items
}

// operationsOverlays draws a walk row's menu over the window, and does what
// was chosen in it.
func (u *ui) operationsOverlays(gtx C) {
	o := &u.ops
	if o.set.asking != nil {
		u.confirmUpdate(gtx)
	}
	if o.set.asking != nil {
		u.confirmDialog(gtx)
	}
	u.tableOverlays(gtx)
	if tabs[u.tab.Selected].id != tabOperations || o.shown == nil || o.menuCard >= len(o.shown.cards) {
		o.menu.Close()
		return
	}
	c := o.shown.cards[o.menuCard]
	if o.menuRow < 0 || o.menuRow >= len(c.walked) {
		o.menu.Close()
		return
	}
	u.th.Menu(&o.menu, u.opMenuItems()).Layout(gtx)
	i, ok := o.menu.Chosen()
	if !ok {
		return
	}
	r := c.walked[o.menuRow]
	switch i {
	case 0:
		u.useOID(r.oid)
	case 1:
		u.addToGet(r.oid, cmpOr(r.name, r.oid))
	case 3:
		u.copyAs(gtx, r.oid, u.tr.T("common.oid"))
	case 4:
		u.copyAs(gtx, r.raw, u.tr.T("common.value"))
	case 6:
		u.askAboutRow(c, r)
	}
}
