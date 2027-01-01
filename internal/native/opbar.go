package native

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/snmp"
)

// The Operations tab is two lines and what was read (design/operations-tab.md). The first
// asks: the operation, the OID, the button. The second says what is on screen and how it is
// shown. What else there is to choose or to do is behind the small button at the end of
// each, in a panel, and the data has the rest of the height.

// opPanel is one of the panels.
type opPanel int

const (
	panelAsk     opPanel = iota // what the operation asks for besides its OID, and the queries
	panelSaved                  // the queries saved
	panelRecent                 // what was asked last
	panelRead                   // what is done with what was read
	panelDevices                // the devices a walk was asked of
)

// opBar is what the page keeps of its two lines.
type opBar struct {
	ask, read, again         widget.Clickable
	askTip, readTip, tipOnce kit.Tip
	pop                      kit.Popover
	which                    opPanel
	// What leads from one panel to another.
	toSaved, toRecent, back widget.Clickable
	// device is whose answer is on screen, table which table of it, views how.
	device, table kit.Select
	devices       answerList
	views         kit.Choice
	transpose     widget.Clickable
	foldAll, open widget.Clickable
	newRow        widget.Clickable
	inHistory     widget.Clickable
	askAgent      widget.Clickable
	why           widget.Clickable
	fileTip       kit.Tip
	refreshTip    kit.Tip
	// sheet is the menu of the instance on screen.
	sheet, zeros widget.Clickable
	menu         kit.Menu
	// lines are where the two were drawn, for the panels to open under them.
	lines [2]image.Rectangle
	// body scrolls what does not scroll by itself.
	body widget.List
}

func (b *opBar) shows(which opPanel) bool { return b.pop.IsOpen() && b.which == which }

// toggle opens a panel, or closes it when it is the one open. of are those opened by the
// same button.
func (b *opBar) toggle(which opPanel, of ...opPanel) {
	if b.pop.IsOpen() && (b.which == which || slices.Contains(of, b.which)) {
		b.pop.Close()
		return
	}
	b.show(which)
}

func (b *opBar) show(which opPanel) {
	b.which = which
	b.pop.Open()
}

// done says that c was pressed in a panel, which closes on it.
func (b *opBar) done(gtx C, c *widget.Clickable) bool {
	if !c.Clicked(gtx) {
		return false
	}
	b.pop.Close()
	return true
}

// opAcross is what of several devices is on screen.
type opAcross int

const (
	acrossOne    opAcross = iota // one of them
	acrossEach                   // a line a device: a GET's, a SET's
	acrossMatrix                 // each in a column
	acrossDelta                  // and how far apart they are
	acrossPicked                 // those of a walk that are ticked, compared
)

// lookable is what can be looked at of what was read, the first being what is.
func (s *opShown) lookable() []opAcross {
	out := []opAcross{acrossOne}
	if len(s.cards) < 2 {
		return out
	}
	if multi(s.kind) {
		if len(s.pickedAt()) > 1 {
			out = append(out, acrossPicked)
		}
		return out
	}
	out = []opAcross{acrossEach}
	if s.mx != nil {
		out = append(out, acrossMatrix)
	}
	if s.cmp != nil {
		out = append(out, acrossDelta)
	}
	return out
}

// lookAcross has them looked at in that way when they can be.
func (s *opShown) lookAcross(want opAcross) {
	can := s.lookable()
	s.across = can[0]
	if slices.Contains(can, want) {
		s.across = want
	}
}

// card is the answer on screen: the device's looked at, or the first that answered.
func (s *opShown) card() *resultCard {
	if s == nil || len(s.cards) == 0 {
		return nil
	}
	if s.at < 0 || s.at >= len(s.cards) {
		s.at = 0
	}
	return s.cards[s.at]
}

// firstThatAnswered is the one a result opens on.
func (s *opShown) firstThatAnswered() int {
	return max(0, slices.IndexFunc(s.cards, func(c *resultCard) bool { return c.res.Error == "" }))
}

// lookAs has what was read again be looked at as it was: the device, the table, the
// instance.
func (s *opShown) lookAs(was *opShown) {
	if was == nil || was.kind != s.kind || was.op.OID != s.op.OID {
		return
	}
	s.lookAcross(was.across)
	old := was.card()
	if old == nil {
		return
	}
	if i := slices.IndexFunc(s.cards, func(c *resultCard) bool { return c.res.Target == old.res.Target }); i >= 0 {
		s.at = i
	}
	if was.table == nil {
		return
	}
	for _, t := range s.tables {
		if t.oid() == was.table.oid() {
			s.look(t)
			s.alone = was.alone && s.hasAlone()
			if at, ok := old.inst.chosen(); ok {
				c := s.card()
				c.inst.make(s, c)
				c.inst.list.Select(at.instance)
			}
			return
		}
	}
}

// opBarUpdate reads the two lines and what their panels hold.
func (u *ui) opBarUpdate(gtx C, f frame) {
	o := &u.ops
	b := &o.bar
	b.pop.Update(gtx)
	if b.ask.Clicked(gtx) {
		b.toggle(panelAsk, panelSaved, panelRecent)
	}
	if b.read.Clicked(gtx) {
		b.toggle(panelRead)
	}
	if b.toSaved.Clicked(gtx) {
		b.show(panelSaved)
	}
	if b.toRecent.Clicked(gtx) {
		b.show(panelRecent)
	}
	if b.back.Clicked(gtx) {
		b.show(panelAsk)
	}
	if b.done(gtx, &o.open) {
		u.openWalk()
	}
	s := o.shown
	c := s.card()
	if c == nil {
		if b.which == panelRead || b.which == panelDevices {
			b.pop.Close()
		}
		return
	}
	if multi(s.kind) {
		u.answersUpdate(gtx, s)
		c = s.card()
	} else if list := s.entries(); len(list) > 1 && b.device.Update(gtx, len(list)) {
		e := list[b.device.Selected]
		s.across, s.at, o.across = e.across, e.at, e.across
		c = s.card()
	}
	if n := s.tableEntries(); n > 0 && b.table.Update(gtx, n) {
		if list, _ := s.tablesListed(); b.table.Selected < len(list) {
			s.look(list[b.table.Selected])
		} else {
			s.alone = true
		}
	}
	if b.views.Update(gtx) {
		u.show(resultsViews[b.views.Selected])
	}
	if b.again.Clicked(gtx) && u.mayAskAgain(s) {
		if s.refreshable() {
			s.refresh.once = true
			u.refresh(s)
		} else {
			u.send(s.kind, s.op)
		}
		return
	}
	if b.transpose.Clicked(gtx) {
		u.setTransposed(!o.transposed)
	}
	o.zeros.Update(gtx)
	o.grouped.Update(gtx)
	if b.zeros.Clicked(gtx) {
		o.zeros.Value = !o.zeros.Value
	}
	if b.done(gtx, &b.foldAll) {
		c.raws.foldEvery(true)
	}
	if b.done(gtx, &b.open) {
		c.raws.foldEvery(false)
	}
	if b.done(gtx, &b.newRow) && s.table != nil && u.mayWriteRows() {
		u.startNewRow(s.table, c.res.Target)
	}
	if b.done(gtx, &c.save) {
		u.saveWalk(c)
	}
	if b.done(gtx, &b.askAgent) {
		u.askAboutResult(c)
	}
	if b.done(gtx, &b.inHistory) && s.ran.Entry != "" {
		u.revealEntry(s.ran.Entry)
		u.tab.Selected = indexOf(tabHistory)
	}
	if b.why.Clicked(gtx) && f.started {
		u.whySilent(c.res.Target)
	}
}

// deviceEntry is an entry of the list of the devices: one of them, or what is said of all.
type deviceEntry struct {
	across opAcross
	at     int
}

// entries are what that list offers: each device of a walk, then all of them together.
func (s *opShown) entries() []deviceEntry {
	var out []deviceEntry
	for _, a := range s.lookable() {
		if a != acrossOne {
			out = append(out, deviceEntry{a, s.at})
			continue
		}
		for i := range s.cards {
			out = append(out, deviceEntry{a, i})
		}
	}
	return out
}

// entryNames says each, and which is on screen.
func (u *ui) entryNames(s *opShown) (names []string, at int) {
	tr := u.tr
	for i, e := range s.entries() {
		if e.across == s.across && e.at == s.at {
			at = i
		}
		switch e.across {
		case acrossOne:
			c := s.cards[e.at]
			many := count(len(c.walked))
			if c.res.Error != "" {
				many = tr.T("native.results.silent")
			}
			names = append(names, u.anon.shownAs(c.res.Target, c.label)+"  ·  "+many)
		case acrossEach:
			names = append(names, tr.T("native.results.everyDevice", "count", len(s.cards)))
		case acrossMatrix:
			names = append(names, tr.T("native.results.sideBySide"))
		case acrossDelta:
			names = append(names, tr.T("native.results.differences"))
		}
	}
	return names, at
}

// tableEntries is how many entries the list of the tables has, 0 for no list: one table
// alone has nothing to be chosen among.
func (s *opShown) tableEntries() int {
	if s.across != acrossOne && s.across != acrossPicked || s.table == nil {
		return 0
	}
	list, _ := s.tablesListed()
	if s.hasAlone() {
		return len(list) + 1
	}
	return len(list)
}

// mayAskAgain says that what is on screen can be read once more.
func (u *ui) mayAskAgain(s *opShown) bool {
	return s.file == "" && s.op.Kind != "" && s.kind != opSet && !s.refresh.running && !u.ops.busy && !u.away()
}

// The first line.

// askLine is the query: the operation, the OID, the instance of a column, the button that
// sends it, and what opens the rest; on two lines where there is not room for one.
func (u *ui) askLine(gtx C, f frame) D {
	o := &u.ops
	th, tr := u.th, u.tr
	k := o.tab.Selected
	ops := th.Segmented(&o.tab, tr.T("operations.get"), tr.T("operations.set"), tr.T("operations.getNext"),
		tr.T("operations.getBulk"), tr.T("operations.walk")).Filled(u.opFill(opKinds[k])).Called(tr.T("native.heard.operation")).Layout
	gap := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	rest := []layout.FlexChild{layout.Flexed(1, u.oidEntry(k))}
	if u.asksInstance() {
		rest = append(rest, gap, layout.Rigid(func(gtx C) D {
			return th.Tip(&o.instTip, tr.T("operations.instanceHint")).Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.results.instance")).Layout),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Field(&o.instance, "0").Code().Tall().Wide(76).Layout))
			})
		}))
	}
	rest = append(rest, gap, layout.Rigid(u.runButton(f)), layout.Rigid(layout.Spacer{Width: 4}.Layout), layout.Rigid(func(gtx C) D {
		set := u.unusual()
		return th.Tip(&o.bar.askTip, strings.Join(append([]string{tr.T("native.operations.options")}, set...), "\n")).Layout(gtx,
			th.IconButton(&o.bar.ask, "sliders-horizontal").Telling(len(set) > 0).On(o.bar.shows(panelAsk) || o.bar.shows(panelSaved) || o.bar.shows(panelRecent)).Layout)
	}))
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < oneLine {
		return u.rows(gtx, 8, ops, func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, rest...) })
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, append([]layout.FlexChild{layout.Rigid(ops), gap}, rest...)...)
}

// unusual is what the panel of the options changes of the operation chosen: nothing that is
// put away there acts on a request unsaid.
func (u *ui) unusual() []string {
	o := &u.ops
	tr := u.tr
	var set []string
	add := func(on bool, name, value string) {
		if on {
			set = append(set, strings.TrimSuffix(name+": "+value, ": "))
		}
	}
	switch o.tab.Selected {
	case opGetBulk:
		most, none := strings.TrimSpace(o.maxRep.Text()), strings.TrimSpace(o.nonRep.Text())
		add(most != usualMaxRep, tr.T("native.operations.perRequest"), most)
		add(none != usualNonRep && !o.toEnd.Value, tr.T("native.operations.nonRepeaters"), none)
		add(o.toEnd.Value, tr.T("native.operations.toEnd"), "")
	case opWalk:
		most := strings.TrimSpace(o.walkRep.Text())
		add(most != "", tr.T("native.operations.perRequest"), most)
	}
	return set
}

// asksInstance says that the object is a column of a table, whose instance is typed apart.
func (u *ui) asksInstance() bool {
	o := &u.ops
	k := o.tab.Selected
	return o.node != nil && o.node.MibType == "Column" && (k == opGet && !o.several() || k == opSet)
}

// askNotes is what must be seen under the query: a SET's value, and why it is not to be
// sent.
func (u *ui) askNotes(f frame) []layout.Widget {
	o := &u.ops
	th, tr := u.th, u.tr
	warn := func(text string) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "triangle-alert", 14, th.C.Warn) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Flexed(1, th.Label(13, th.C.Warn, text).Wrapped(3).Layout),
			)
		}
	}
	switch k := o.tab.Selected; k {
	case opSet:
		if !u.maySet(o.node) {
			return []layout.Widget{warn(u.say(u.setRefusal()))}
		}
		if note := u.setNote(); note != nil {
			return []layout.Widget{u.setLine, note}
		}
		return []layout.Widget{u.setLine}
	case opGetBulk:
		if f.head.version == "v1" {
			return []layout.Widget{warn(tr.T("operations.getBulkV1Warning"))}
		}
		if !o.bulkFields() {
			return []layout.Widget{warn(tr.T("native.operations.wrongOption"))}
		}
	case opWalk:
		if _, ok := optional(&o.walkRep, maxRepLimit); !ok {
			return []layout.Widget{warn(tr.T("native.operations.wrongOption"))}
		}
	}
	return nil
}

// askRows is what the operation asks for besides its OID, then the queries.
func (u *ui) askRows() []layout.Widget {
	o := &u.ops
	b := &o.bar
	th, tr := u.th, u.tr
	k := o.tab.Selected
	named := func(label string, w layout.Widget) layout.Widget {
		return kit.PanelPart(func(gtx C) D {
			return layout.Inset{Top: 2, Bottom: 4}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(13, th.C.Text, label).Wrapped(2).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(w))
			})
		})
	}
	hint := func(text string) layout.Widget {
		return kit.PanelPart(func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, th.Label(12, th.C.Muted, text).Wrapped(5).Layout)
		})
	}
	rows := []layout.Widget{th.PanelTitle(tr.T("native.operations.forThis", "operation", opKinds[k]))}
	head := len(rows)
	switch k {
	case opGet:
		rows = append(rows,
			th.Entry(&o.autoGet, "zap", tr.T("operations.autoGet")).Saying(tr.T("native.operations.autoGetHint")).Switched(o.autoGet.Value).Layout,
			th.Entry(&o.autoFill, "pencil", tr.T("operations.autoFillSet")).Saying(tr.T("native.operations.autoFillHint")).Switched(o.autoFill.Value).Layout)
	case opGetNext:
		rows = append(rows, hint(tr.T("operations.getNextHint")))
	case opGetBulk:
		_, okMax := number(&o.maxRep, maxRepLimit)
		_, okNon := number(&o.nonRep, nonRepLimit)
		rows = append(rows,
			named(tr.T("native.operations.perRequest"), th.Field(&o.maxRep, "").Code().Wide(80).Wrong(!okMax).Layout),
			named(tr.T("native.operations.nonRepeaters"), th.Field(&o.nonRep, "").Code().Wide(80).Wrong(!okNon && !o.toEnd.Value).Off(o.toEnd.Value).Layout),
			th.Entry(&o.toEnd, "", tr.T("native.operations.toEnd")).Saying(tr.T("native.operations.toEndHint")).Switched(o.toEnd.Value).Layout)
	case opWalk:
		_, ok := optional(&o.walkRep, maxRepLimit)
		rows = append(rows,
			named(tr.T("native.operations.perRequest"), th.Field(&o.walkRep, tr.T("native.operations.auto")).Code().Wide(80).Wrong(!ok).Layout),
			hint(tr.T("native.operations.walkRepetitionsHint")))
	}
	if len(rows) == head {
		rows = nil // a SET has everything on the page
	} else {
		rows = append(rows, th.PanelRule)
	}
	q := &o.queries
	rows = append(rows, th.PanelTitle(tr.T("native.operations.queries")),
		th.Entry(&b.toSaved, "star", tr.T("savedQueries.title")).Ending(th.Label(12, th.C.Muted, strconv.Itoa(len(q.list))).Layout).Off(len(q.list) == 0).Layout)
	if q.naming {
		rows = append(rows, kit.PanelPart(func(gtx C) D {
			return layout.Inset{Top: 2, Bottom: 6}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Field(&q.name, tr.T("savedQueries.namePlaceholder")).Layout),
					layout.Rigid(layout.Spacer{Width: 6}.Layout),
					layout.Rigid(th.Button(&q.save, kit.Primary, tr.T("common.save")).Smaller().Layout),
					layout.Rigid(u.called("common.cancel", th.IconButton(&q.cancel, "x").Smaller().Layout)))
			})
		}))
	} else {
		rows = append(rows, th.Entry(&q.add, "plus", tr.T("native.operations.saveQuery")).Off(strings.TrimSpace(o.oid[k].Text()) == "").Layout)
	}
	return append(rows,
		th.Entry(&b.toRecent, "history", tr.T("recentHistory.title")).Ending(th.Label(12, th.C.Muted, strconv.Itoa(len(o.recent.rows))).Layout).Off(len(o.recent.rows) == 0).Layout,
		th.Entry(&o.open, "folder-open", tr.T("native.operations.openRecorded")).Off(o.busy).Layout)
}

// backTo is the head of a panel opened from the first: its name, and the way back.
func (u *ui) backTo(name string) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(u.th.IconButton(&u.ops.bar.back, "chevron-left").Smaller().Layout),
			layout.Flexed(1, u.th.PanelTitle(name)))
	}
}

// savedRows are the queries saved, each loaded by a press.
func (u *ui) savedRows() []layout.Widget {
	rows := []layout.Widget{u.backTo(u.tr.T("savedQueries.title"))}
	for i := range min(len(u.ops.queries.list), len(u.ops.queries.rows)) {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D { return u.queryRowView(gtx, i) })
		})
	}
	return rows
}

// recentRows are what was asked last, each opened in the History tab by a press.
func (u *ui) recentPanel() []layout.Widget {
	h := &u.ops.recent
	rows := []layout.Widget{u.backTo(u.tr.T("recentHistory.title"))}
	for _, r := range h.rows {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D {
				return u.th.Tip(&r.tip, u.tr.T("recentHistory.clickToView")).Layout(gtx, func(gtx C) D { return u.recentRowView(gtx, r) })
			})
		})
	}
	return append(rows, u.th.Entry(&h.viewAll, "arrow-right-to-line", u.tr.T("recentHistory.viewAll")).Layout)
}

// The second line.

// readLine is what is on screen: whose, which table of it, how it is shown, one sentence
// of figures, then what reads it once more and the rest.
func (u *ui) readLine(gtx C) D {
	o := &u.ops
	b := &o.bar
	th, tr := u.th, u.tr
	s := o.shown
	c := s.card()
	narrow := gtx.Metric.PxToDp(gtx.Constraints.Max.X) < oneLine
	var picks []func(C) D
	if multi(s.kind) {
		if len(s.cards) > 1 {
			picks = append(picks, u.deviceField(s))
		}
	} else if names, at := u.entryNames(s); len(names) > 1 {
		if !b.device.Open() {
			b.device.Selected = at
		}
		picks = append(picks, th.Select(&b.device, names...).Tall().Wide(210).Called(tr.T("native.routes.device")).Layout)
	}
	if n := s.tableEntries(); n > 0 {
		list, partly := s.tablesListed()
		if !b.table.Open() {
			b.table.Selected = len(list)
			if !s.alone {
				b.table.Selected = slices.Index(list, s.table)
			}
		}
		names := make([]string, 0, n)
		for _, t := range list {
			names = append(names, t.info.Name+"  ·  "+s.rowsOfTable(t))
		}
		if len(names) < n {
			alone := tr.T("native.results.alone")
			if s.across == acrossOne {
				alone += "  ·  " + count(len(c.alone))
			}
			names = append(names, alone)
		}
		field := th.Select(&b.table, names...).Tall().Wide(220).Called(tr.T("native.results.table"))
		if partly >= 0 {
			if partly > 0 {
				field = field.Under(0, tr.T("native.compare.onAll"))
			}
			field = field.Under(partly, tr.T("native.compare.onSome"))
		}
		picks = append(picks, field.Layout)
	}
	if s.table != nil && (s.across == acrossPicked || s.across == acrossOne && c.res.Error == "") {
		b.views.Selected = slices.Index(resultsViews[:], s.view)
		picks = append(picks, th.Segmented(&b.views, tr.T("native.results.instances"), tr.T("native.results.table"), tr.T("native.results.raw")).
			WithIcons("list-filter", "table", "scroll-text").Called(tr.T("native.heard.views")).Layout)
	}
	said := func(gtx C) D {
		w := th.Label(13, th.C.Muted, u.readSaid(s)).Layout
		if s.file != "" {
			return th.Tip(&b.fileTip, tr.T("native.operations.fileHint")).Layout(gtx, w)
		}
		return w(gtx)
	}
	line := []layout.FlexChild{}
	if !narrow {
		for _, p := range picks {
			line = append(line, layout.Rigid(p), layout.Rigid(layout.Spacer{Width: 8}.Layout))
		}
	}
	line = append(line, layout.Rigid(layout.Spacer{Width: 4}.Layout), layout.Flexed(1, said), layout.Rigid(layout.Spacer{Width: 8}.Layout))
	if s.file == "" && s.kind != opSet {
		line = append(line, layout.Rigid(func(gtx C) D {
			return th.Tip(&b.tipOnce, tr.T("native.operations.again")).Layout(gtx,
				th.IconButton(&b.again, "refresh-cw").On(s.refresh.period > 0).Off(!u.mayAskAgain(s)).Layout)
		}))
	}
	line = append(line, layout.Rigid(func(gtx C) D {
		return th.Tip(&b.readTip, tr.T("native.operations.actions")).Layout(gtx, th.IconButton(&b.read, "ellipsis").On(b.shows(panelRead)).Layout)
	}))
	one := func(gtx C) D { return layout.Flex{Alignment: layout.Middle}.Layout(gtx, line...) }
	if narrow && len(picks) > 0 {
		return u.rows(gtx, 8, func(gtx C) D { return kit.Flow(gtx, 8, picks...) }, one)
	}
	return one(gtx)
}

// readSaid is the sentence of that line.
func (u *ui) readSaid(s *opShown) string {
	tr := u.tr
	c := s.card()
	var said []string
	add := func(text string) { said = append(said, text) }
	if s.across == acrossPicked {
		u.comparedSaid(s, add)
	} else if s.across != acrossOne {
		answered := 0
		for _, c := range s.cards {
			if c.res.Error == "" {
				answered++
			}
		}
		if s.across != acrossEach {
			add(tr.T("native.results.everyDevice", "count", len(s.cards)))
		}
		switch s.across {
		case acrossMatrix:
			add(tr.T("native.results.values", "count", len(s.mx.oids)))
		case acrossDelta:
			add(tr.T("native.results.values", "count", len(s.cmp.rows)))
		}
		if answered < len(s.cards) {
			add(tr.T("native.results.answered", "count", answered, "total", len(s.cards)))
		}
	} else {
		if len(s.cards) == 1 {
			add(u.anon.shownAs(c.res.Target, c.label))
		}
		if c.res.Error == "" && c.walk {
			add(tr.T("native.results.values", "count", len(c.walked)))
		}
		if c.res.Partial != "" {
			add(tr.T("native.operations.incomplete"))
		}
		if c.res.ResponseTimeMs > 0 {
			add(count(int(c.res.ResponseTimeMs)) + " ms")
		}
	}
	if s.file != "" {
		add(tr.T("native.operations.fromFile"))
	}
	if r := &s.refresh; r.period > 0 && !r.at.IsZero() {
		add(tr.T("native.operations.readAt", "time", r.at.Format("15:04:05")))
	}
	return strings.Join(said, "  ·  ")
}

// readNotes is what must be seen of it before the data: a walk that did not end, a device
// that missed the last reading.
func (u *ui) readNotes(s *opShown) []layout.Widget {
	th, tr := u.th, u.tr
	c := s.card()
	var rows []layout.Widget
	if s.ran.Cut() {
		rows = append(rows, u.cutView)
	}
	if s.across == acrossOne && c.missed != "" {
		rows = append(rows, th.Label(13, th.C.Warn, tr.T("native.operations.missed", "error", c.missed)).Wrapped(3).Layout)
	}
	return rows
}

// readRows is what is done with what was read.
func (u *ui) readRows() []layout.Widget {
	o := &u.ops
	b, x := &o.bar, &o.exports
	th, tr := u.th, u.tr
	s := o.shown
	c := s.card()
	if c == nil {
		return nil
	}
	var rows []layout.Widget
	part := func(title string, of ...layout.Widget) {
		if len(of) == 0 {
			return
		}
		if len(rows) > 0 {
			rows = append(rows, th.PanelRule)
		}
		if title != "" {
			rows = append(rows, th.PanelTitle(title))
		}
		rows = append(rows, of...)
	}
	var shown []layout.Widget
	if s.across == acrossOne && s.table != nil && c.res.Error == "" {
		switch {
		case s.view == viewRaw:
			shown = append(shown, th.Entry(&o.grouped, "layers", tr.T("native.results.grouped")).Switched(o.grouped.Value).Layout)
			if o.grouped.Value {
				shown = append(shown,
					th.Entry(&b.foldAll, "chevrons-down-up", tr.T("native.results.foldAll")).Layout,
					th.Entry(&b.open, "chevrons-up-down", tr.T("native.results.openAll")).Layout)
			}
		case s.alone:
		case s.view == viewInstance:
			shown = append(shown, th.Entry(&o.zeros, "eye", tr.T("native.results.zeros")).Switched(o.zeros.Value).Layout)
		default:
			shown = append(shown, th.Entry(&b.transpose, "table", tr.T("results.transpose")).Saying(tr.T("results.transposeHint")).Switched(o.transposed).Layout)
		}
		if s.view != viewRaw && !s.alone && u.mayWriteRows() {
			shown = append(shown, th.Entry(&b.newRow, "plus", tr.T("results.newRowIn", "table", s.table.info.Name)).Off(o.busy).Layout)
		}
	}
	if s.across == acrossPicked && s.table != nil && !s.alone && s.view == viewInstance {
		shown = append(shown, th.Entry(&o.byIndex, "key-round", tr.T("native.compare.byIndex")).Saying(tr.T("native.compare.byIndexHint")).Switched(o.byIndex.Value).Layout)
	}
	part("", shown...)
	export := []layout.Widget{
		th.Entry(&x.csv, "download", tr.T("native.results.allCsv")).Layout,
		th.Entry(&x.text, "download", tr.T("native.results.allText")).Layout,
	}
	switch s.across {
	case acrossMatrix:
		export = append(export, th.Entry(&s.mx.export, "table", tr.T("native.results.comparisonCsv")).Layout)
	case acrossDelta:
		export = append(export, th.Entry(&s.cmp.export, "table", tr.T("native.results.comparisonCsv")).Layout)
	case acrossPicked:
		export = append(export, th.Entry(&x.comparedCSV, "table", tr.T("native.results.comparisonCsv")).Layout)
	}
	if s.tableCard() != nil {
		export = append(export,
			th.Entry(&x.tableCSV, "table", tr.T("native.results.tableCsv")).Layout,
			th.Entry(&x.word, "copy", tr.T("results.copyForWord")).Layout)
	}
	if s.across == acrossOne && s.file == "" && c.savable() {
		export = append(export, th.Entry(&c.save, "file", tr.T("native.operations.saveWalk")+"…").Layout)
	}
	part(tr.T("common.export"), export...)
	if s.refreshable() {
		words := append([]string{tr.T("native.operations.never")}, durations(refreshPeriods[1:])...)
		part("", kit.PanelPart(func(gtx C) D {
			return th.Tip(&b.refreshTip, tr.T("native.operations.refreshHint")).Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(13, th.C.Text, tr.T("native.operations.refreshEvery")).Layout),
					layout.Rigid(th.Select(&s.refresh.every, words...).Wide(96).Layout))
			})
		}))
	}
	var more []layout.Widget
	if u.m.assist.found && s.across == acrossOne {
		more = append(more, th.Entry(&b.askAgent, "message-square", tr.T("native.assistant.ask")).Layout)
	}
	if s.ran.Entry != "" {
		more = append(more, th.Entry(&b.inHistory, "history", tr.T("native.operations.inHistory")).Layout)
	}
	part("", more...)
	return rows
}

// opPanels draws the panel that is open, under the line its button is on.
func (u *ui) opPanels(gtx C, full image.Point) {
	b := &u.ops.bar
	if !b.pop.IsOpen() {
		return
	}
	line, wide := b.lines[0], unit.Dp(340)
	var rows []layout.Widget
	switch b.which {
	case panelSaved:
		rows, wide = u.savedRows(), 460
	case panelRecent:
		rows, wide = u.recentPanel(), 640
	case panelDevices:
		if o := &u.ops; o.shown != nil && multi(o.shown.kind) {
			rows, wide, line = u.answerRows(o.shown), 400, b.lines[1]
		}
	case panelRead:
		rows, wide, line = u.readRows(), 310, b.lines[1]
	default:
		rows = u.askRows()
	}
	under, x := line.Max.Y+gtx.Dp(4), full.X
	if b.which == panelDevices {
		x = 0 // under its field, which begins the line
	}
	gtx.Constraints = layout.Constraints{Max: full}
	u.th.Popover(&b.pop, wide).Under(line).High(max(full.Y-under, gtx.Dp(200))).Layout(gtx, image.Pt(x, under), rows...)
}

// What was read.

// scrolled is what has no list of its own, in one.
func (u *ui) scrolled(gtx C, w layout.Widget) D { return u.scrolledIn(gtx, &u.ops.bar.body, w) }

func (u *ui) scrolledIn(gtx C, list *widget.List, w layout.Widget) D {
	list.Axis = layout.Vertical
	return material.List(u.th.Material(), list).Layout(gtx, 1, func(gtx C, _ int) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return w(gtx)
	})
}

// readBody is what was read, over the height that is left.
func (u *ui) readBody(gtx C, f frame) D {
	o := &u.ops
	s := o.shown
	switch {
	case o.live != nil && o.live.seen != nil:
		return u.scrolled(gtx, u.liveView)
	case o.busy && s.card() == nil:
		return D{Size: gtx.Constraints.Max}
	case s.card() == nil:
		return u.scrolled(gtx, u.recentView)
	}
	c := s.card()
	switch s.across {
	case acrossEach:
		return u.eachView(gtx, s)
	case acrossPicked:
		return u.comparedView(gtx, s)
	case acrossMatrix:
		return u.th.Table(&s.mx.table, s.mx.model(u.th, u.tr, &u.anon)).Layout(gtx)
	case acrossDelta:
		return u.th.Table(&s.cmp.table, s.cmp.model(u.th, u.tr, &u.anon)).Layout(gtx)
	}
	switch {
	case c.res.Error != "":
		return u.scrolled(gtx, func(gtx C) D { return u.noAnswer(gtx, c, f) })
	case !c.walk:
		return u.scrolled(gtx, u.readFields(c))
	case s.table == nil, s.view == viewRaw:
		return u.underSearch(gtx, &c.table, u.walkModel(c), u.tr.T("results.filterPlaceholder"))
	case s.alone:
		return u.aloneView(gtx, c)
	case s.view == viewInstance:
		return u.instanceView(gtx, c)
	}
	return u.tableView(gtx, c)
}

// underSearch is a table under its search, over the height there is.
func (u *ui) underSearch(gtx C, of *kit.Table, m kit.TableModel, placeholder string) D {
	table := u.th.Table(of, m)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return table.SearchField(gtx, placeholder) }),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, table.Layout))
}

// noAnswer is why a device gave nothing, and the way to what looks for the reason.
func (u *ui) noAnswer(gtx C, c *resultCard, f frame) D {
	th, tr := u.th, u.tr
	glyph, col, said := "circle-x", th.C.Bad, u.whyCut(c.kind, c.res.Error)
	if c.res.Error == snmp.Stopped {
		glyph, col = "square", th.C.Warn
	}
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, glyph, 18, col) }),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, th.Label(15, col, said).Wrapped(8).Layout))
	}}
	if c.res.Error != snmp.Stopped && u.ops.shown.file == "" && u.isTarget(gtx, c.res.Target) {
		rows = append(rows, func(gtx C) D {
			return layout.W.Layout(gtx, u.forRole(&u.ops.bar.why, accounts.Operator,
				th.Button(&u.ops.bar.why, kit.Secondary, tr.T("native.snmpdiag.why")).WithIcon("stethoscope").Off(!f.started)))
		})
	}
	return layout.Inset{Top: 14, Bottom: 14}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 14, rows...) })
}

// isTarget says that an address is in the list.
func (u *ui) isTarget(gtx C, address string) bool {
	return slices.ContainsFunc(u.networkBook(gtx).List, func(t app.Target) bool { return t.Address == address })
}

// operationsPage is the Operations tab.
func (u *ui) operationsPage(gtx C, f frame) D {
	o := &u.ops
	b := &o.bar
	u.follow(u.mib.sel)
	u.operationsUpdate(gtx, f)
	return layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 10}.Layout(gtx, func(gtx C) D {
		full := gtx.Constraints.Max
		// Past the least the data may have, in a window too low for all of it, the page
		// scrolls.
		o.page.Axis = layout.Vertical
		page := material.List(u.th.Material(), &o.page)
		page.AnchorStrategy = material.Overlay
		return page.Layout(gtx, 1, func(gtx C, _ int) D {
			y := 0
			put := func(gap unit.Dp, room image.Point, w layout.Widget) image.Rectangle {
				defer op.Offset(image.Pt(0, y)).Push(gtx.Ops).Pop()
				g := gtx
				g.Constraints = layout.Constraints{Min: image.Pt(full.X, room.Y), Max: image.Pt(full.X, max(room.Y, full.Y))}
				if room.Y > 0 {
					g.Constraints = layout.Exact(room)
				}
				r := image.Rectangle{Min: image.Pt(0, y), Max: image.Pt(full.X, y+w(g).Size.Y)}
				if r.Dy() > 0 {
					y = r.Max.Y + gtx.Dp(gap)
				}
				return r
			}
			b.lines[0] = put(10, image.Point{}, func(gtx C) D { return u.askLine(gtx, f) })
			for _, w := range u.askNotes(f) {
				put(10, image.Point{}, w)
			}
			b.lines[1] = image.Rectangle{}
			if s := o.shown; s.card() != nil && (o.live == nil || o.live.seen == nil) {
				b.lines[1] = put(10, image.Point{}, u.readLine)
				for _, w := range u.readNotes(s) {
					put(10, image.Point{}, w)
				}
			}
			put(0, image.Pt(full.X, max(full.Y-y, gtx.Dp(leastBody))), func(gtx C) D { return u.readBody(gtx, f) })
			u.opPanels(gtx, full)
			return D{Size: image.Pt(full.X, y)}
		})
	})
}

// leastBody is the least height of what was read, in dp.
const leastBody = 240
