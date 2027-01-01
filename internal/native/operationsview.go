package native

import (
	"image"
	"io"
	"slices"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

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
	u.pencilsUpdate(gtx)
	u.queriesUpdate(gtx)
	u.recentUpdate(gtx)
	o.tab.Update(gtx)
	k := o.tab.Selected
	u.hintsUpdate(gtx)
	u.th.Offers(gtx, &u.ops.hints.offer, u.hintSaid(), u.ops.hints.shows)
	typed := false
	for i := range o.oid {
		for {
			ev, ok := o.oid[i].Update(gtx)
			if !ok {
				break
			}
			if i != k {
				continue
			}
			switch ev.(type) {
			case widget.ChangeEvent:
				typed = true
			case widget.SubmitEvent:
				if o.hints.shut(); u.canRun(f) {
					u.runOrAsk(k, f.head.version)
				}
			}
		}
	}
	if text := o.oid[k].Text(); typed && gtx.Focused(&o.oid[k]) && text != o.filled[k] && text != o.hints.put {
		// Typed, and not written there by SnmpLens. Once every event is read: the caret is
		// moved by the one after the text's.
		u.propose(&o.oid[k])
	}
	for {
		ev, ok := o.instance.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok && u.asksInstance() {
			u.instanceChanged()
			if u.canRun(f) {
				u.runOrAsk(k, f.head.version)
			}
		}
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
	o.toEnd.Update(gtx)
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
	u.opBarUpdate(gtx, f)
	if o.shown == nil {
		return
	}
	u.refreshUpdate(gtx)
	u.renameResults()
	u.compareUpdate(gtx)
	u.opExportsUpdate(gtx)
	s := o.shown
	for _, c := range s.cards {
		if c.copyOID.Clicked(gtx) && c.res.Result != nil {
			u.copyAs(gtx, c.res.Result.Oid, u.tr.T("common.oid"))
		}
		if c.copyValue.Clicked(gtx) && c.res.Result != nil {
			u.copyAs(gtx, rawText(c.res.Result.Value), u.tr.T("common.value"))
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
	}
	c := s.card()
	switch {
	case c == nil:
	case s.across == acrossEach:
		u.eachUpdate(gtx, s)
	case s.across == acrossPicked:
		u.comparedUpdate(gtx, s)
	case s.across != acrossOne || !c.walk:
	case s.table != nil && s.view != viewRaw:
		u.tableUpdate(gtx, s.at, c)
	default:
		for _, ev := range c.table.Update(gtx) {
			at := u.varbindAt(c, ev.Row)
			if ev.Kind == kit.TableClick && at < 0 && u.byInstance(c) {
				c.raws.fold(ev.Row)
			}
			u.varbindDone(gtx, s.at, c, ev, at, func() string { return c.table.Copy(u.walkModel(c)) })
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

// opPlaceholder is an OID of the kind operation k takes.
func (u *ui) opPlaceholder(k int) string {
	either := func(oid, name string) string { return u.tr.T("native.operations.oidOrName", "oid", oid, "name", name) }
	switch k {
	case opGet:
		return u.tr.T("native.operations.oidsPlaceholder")
	case opSet:
		return either("1.3.6.1.2.1.1.5.0", "sysName")
	case opGetNext:
		return either("1.3.6.1.2.1.1.1.0", "sysDescr")
	}
	return either("1.3.6.1.2.1.2.2", "ifTable")
}

// runButton sends the operation, and stops it once it is seen to last.
func (u *ui) runButton(f frame) layout.Widget {
	o := &u.ops
	th, tr := u.th, u.tr
	if o.live != nil && o.live.seen != nil && o.live.asking() {
		return th.Button(&o.run, kit.Danger, tr.T("common.stop")).WithIcon("square").Tall().Off(o.live.stopping).Layout
	}
	label, glyph := tr.T("native.operations.run"), "play"
	if o.busy {
		label, glyph = tr.T("common.working"), "loader-circle"
	}
	return th.Button(&o.run, kit.Primary, label).WithIcon(glyph).Tall().Off(!u.canRun(f)).Layout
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

// resultCardView is one target's answer as the History tab shows it: the target and how long it took,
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
				layout.Flexed(1, th.Label(13, th.C.Bad, u.whyCut(c.kind, c.res.Error)).Wrapped(6).Layout),
			)
		})
	case c.walk:
		rows = append(rows, u.walkSummary(c), func(gtx C) D { return u.walkTable(gtx, c) })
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
				return u.writable(gtx, c, r.Oid, func() { u.writeVarbind(c, 0) }, func(gtx C) D {
					return u.marked(gtx, c.changed[r.Oid], th.Code(13, th.C.Text, c.value).Wrapped(20).Layout)
				})
			}, &c.copyValue),
		)
	}
}

// walkSummary is the walk's base OID and how many varbinds came back. Several
// OIDs read at once have no base.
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
		)
	}
}

// walkTable is a walk's varbinds: searched, sorted, their columns moved,
// copied; a double click or Return loads a row's OID into GET.
func (u *ui) walkTable(gtx C, c *resultCard) D {
	return u.varbindTable(gtx, &c.table, u.walkModel(c))
}

// varbindTable is some of them, in a table with its search.
func (u *ui) varbindTable(gtx C, of *kit.Table, m kit.TableModel) D {
	table := u.th.Table(of, m)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return table.SearchField(gtx, u.tr.T("results.filterPlaceholder")) }),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Rigid(func(gtx C) D {
			// Its header and a line a varbind, as the kit draws them in
			// monospace, up to a screenful; past that it scrolls.
			h := min(table.High(gtx, m.Rows)+gtx.Dp(2), gtx.Dp(420))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
			return table.Layout(gtx)
		}),
	)
}

// varbindDone does what was asked of the varbind at, in whatever table it is listed: into
// GET, its menu, or the rows copied. Below zero it is of none.
func (u *ui) varbindDone(gtx C, ci int, c *resultCard, ev kit.TableEvent, at int, copied func() string) {
	o := &u.ops
	switch {
	case ev.Kind == kit.TableKey && ev.Name == "C":
		u.copyAs(gtx, copied(), u.tr.T("results.title"))
	case at < 0:
	case ev.Kind == kit.TableMenu:
		o.menuCard, o.menuRow = ci, at
		o.menu.Open(u.th)
	case ev.Kind == kit.TableDouble, ev.Kind == kit.TableKey && (ev.Name == key.NameReturn || ev.Name == key.NameEnter):
		u.writeOrUse(c, at)
	}
}

// byInstance says that the card's varbinds are drawn an instance at a time.
func (u *ui) byInstance(c *resultCard) bool {
	s := u.ops.shown
	return !c.plain && s != nil && s.table != nil && slices.Contains(s.cards, c)
}

// varbindAt is the varbind on row of the card's table, -1 for a title.
func (u *ui) varbindAt(c *resultCard, row int) int {
	if u.byInstance(c) {
		row = c.raws.at(row)
	}
	if row >= len(c.walked) {
		return -1
	}
	return row
}

// walkModel is the varbinds as they are drawn, an instance at a time or in one list.
func (u *ui) walkModel(c *resultCard) kit.TableModel {
	m := u.varbindModel(c)
	if u.byInstance(c) {
		c.raws.make(u, u.ops.shown, c)
		return c.raws.grouped(u, c, m)
	}
	return m
}

// varbindModel is the varbinds in the order they came.
func (u *ui) varbindModel(c *resultCard) kit.TableModel {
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
			return u.findable(gtx, c, r.oid, name)
		case 1:
			return th.Code(size, th.C.Muted, r.oid).Layout(gtx)
		case 2:
			return th.Label(size, th.C.TextLight, r.typ).Layout(gtx)
		}
		if r.typ == "Error" {
			return th.Label(size, th.C.Bad, r.value).Layout(gtx)
		}
		return u.writable(gtx, c, r.oid, func() { u.writeVarbind(c, row) }, func(gtx C) D {
			return u.marked(gtx, c.changed[r.oid], th.Code(size, th.C.Text, r.value).Layout)
		})
	}
	return m
}

// findable is an object the loaded MIBs name short of one, with the finder beside it, as
// the webview's .btn-find-mib.
func (u *ui) findable(gtx C, c *resultCard, oid string, name layout.Widget) D {
	if c.finds == nil {
		c.finds = map[string]*widget.Clickable{}
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, name),
		layout.Rigid(u.called("mibFinder.findIts", u.th.IconButton(clickOf(c.finds, oid), "package").Smaller().Layout)),
	)
}

// opMenuItems is a walk row's menu.
func (u *ui) opMenuItems() []kit.MenuItem {
	tr := u.tr
	items := []kit.MenuItem{
		{Label: tr.T("native.write.menu"), Icon: "pencil", Off: !u.mayWriteRow()},
		{Line: true},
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
	if tabs[u.tab.Selected].id != tabOperations || o.shown == nil {
		o.writing.pop.Close()
	}
	u.writingView(gtx)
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
		u.writeVarbind(c, o.menuRow)
	case 2:
		u.useOID(r.oid)
	case 3:
		u.addToGet(r.oid, cmpOr(r.name, r.oid))
	case 5:
		u.copyAs(gtx, r.oid, u.tr.T("common.oid"))
	case 6:
		u.copyAs(gtx, r.raw, u.tr.T("common.value"))
	case 8:
		u.askAboutRow(c, r)
	}
}
