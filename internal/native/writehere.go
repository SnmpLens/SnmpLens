package native

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
)

// A value is written where it is read: what may be is marked with the pencil the MIB tree
// has for it, and a small panel asks for the new one beside the old. It goes to the one
// device whose value it is, and what is said of that thing is read again. The panel says
// what is about to be written and where, which is all a confirmation would.

// writing is that panel.
type writing struct {
	pop kit.Popover
	at  image.Point
	to  *writePlace
	// value is what is typed, few one of a few named values and many one of more.
	value        widget.Editor
	few          kit.Choice
	many         kit.Select
	send, cancel widget.Clickable
	focusing     bool
	err          string
	// may remembers which objects can be written, by their OID, for one load of the MIBs.
	may   map[string]bool
	loads int
	// pencils are the ones drawn, by the device and the OID whole, and frame counts them.
	pencils map[string]*pencil
	frame   int
}

// pencil is one drawn, and what it asks.
type pencil struct {
	click widget.Clickable
	ask   func()
	drawn int // the last frame it was in
}

// writePlace is a value that may be written.
type writePlace struct {
	card      *resultCard
	oid, inst string
	info      mib.ObjectInfo
	// of is what the device calls the thing it is said of, now and raw the value.
	of, now, raw string
	// names are what it may be, when the MIB lists them.
	names []enumOption
	// again reads what may have changed with it.
	again func()
	busy  bool // sent, and not answered yet
}

// typable says that the values of that object can be typed: a number, a name of a list, a
// text. What is octets is not, a list of ports or an address of a card.
func typable(o mib.ObjectInfo) bool {
	switch o.WireType {
	case "", "Opaque":
		return false
	case "OctetString":
		s := strings.ToLower(o.Syntax)
		return !strings.HasPrefix(s, "bits") && !slices.Contains([]string{"macaddress", "physaddress", "portlist", "dateandtime"}, s)
	}
	return true
}

// writableObject says that the loaded MIBs let that object be written.
func writableObject(o mib.ObjectInfo) bool {
	return (o.Kind == "Column" || o.Kind == "Scalar") && strings.Contains(strings.ToLower(o.Access), "write") && o.Instance != ""
}

// mayWriteAt says that the value at that OID can be written from here.
func (u *ui) mayWriteAt(c *resultCard, oid string) bool {
	o := &u.ops
	w := &o.writing
	if o.shown == nil || o.shown.file != "" || c.plain || c.res.Error != "" || !u.team.now.MayWrite() || u.away() {
		return false
	}
	if w.may == nil || w.loads != u.mib.loads {
		w.may, w.loads = map[string]bool{}, u.mib.loads
	}
	oid = strings.TrimPrefix(oid, ".")
	may, known := w.may[oid]
	if !known {
		info, err := u.app.DescribeObject(oid)
		may = err == nil && writableObject(info) && typable(info)
		w.may[oid] = may
	}
	return may && !c.octets[oid]
}

// writable is a value with the pencil before it when it may be written, which asks for the
// new one.
func (u *ui) writable(gtx C, c *resultCard, oid string, ask func(), value layout.Widget) D {
	if !u.mayWriteAt(c, oid) {
		return value(gtx)
	}
	w := &u.ops.writing
	if w.pencils == nil {
		w.pencils = map[string]*pencil{}
	}
	k := c.res.Target + " " + oid
	p := w.pencils[k]
	if p == nil {
		p = new(pencil)
		w.pencils[k] = p
	}
	p.ask, p.drawn = ask, w.frame
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 5}.Layout(gtx, func(gtx C) D {
				return u.th.Pictured(gtx, "pencil", &p.click, func(gtx C) D {
					return p.click.Layout(gtx, func(gtx C) D {
						ink := u.th.C.Hue(kit.HueGreen)
						if p.click.Hovered() {
							ink = u.th.C.Accent
						}
						pointer.CursorPointer.Add(gtx.Ops)
						return layout.UniformInset(2).Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "pencil", 12, ink) })
					})
				})
			})
		}),
		layout.Rigid(value))
}

// pencilsUpdate reads those drawn.
func (u *ui) pencilsUpdate(gtx C) {
	w := &u.ops.writing
	for k, p := range w.pencils {
		if p.click.Clicked(gtx) {
			p.ask()
		}
		if p.drawn < w.frame-1 {
			delete(w.pencils, k) // a table of thousands of rows was scrolled past it
		}
	}
	w.frame++
}

// writeCell asks for the new value of what a table has on a row, under a column.
func (u *ui) writeCell(c *resultCard, t *opTable, row, col int) {
	cell, ok := c.cellIn(t, row, col)
	if !ok {
		return
	}
	s, r := u.ops.shown, c.pivots[t.oid()][row]
	of, _ := t.indexSays(r)
	if s.table != nil && t.kin == s.table.kin {
		c.inst.make(s, c)
		if at, ok := c.inst.at[r.instance]; ok {
			of = c.inst.rows[at].name
		}
	}
	u.openWriting(c, cell.oid, of, cell.value, cell.raw, func() {
		if c := s.answerOf(c.res.Target); c != nil {
			u.reask(c, c.oidsOfInstance(s, t, r.instance))
		}
	})
}

// writeVarbind asks for the new value of varbind i.
func (u *ui) writeVarbind(c *resultCard, i int) {
	s, w := u.ops.shown, c.walked[i]
	oid := strings.TrimPrefix(w.oid, ".")
	for _, t := range s.tables {
		for col := range t.info.Columns {
			inst, ok := strings.CutPrefix(oid, strings.TrimPrefix(t.info.Columns[col].Oid, ".")+".")
			if !ok {
				continue
			}
			if row := slices.IndexFunc(c.pivots[t.oid()], func(r conceptRow) bool { return r.instance == inst }); row >= 0 {
				u.writeCell(c, t, row, col)
				return
			}
		}
	}
	u.openWriting(c, w.oid, "", w.value, w.raw, func() {
		if _, several := varbindsOf(c.res.Result); several {
			if c := s.answerOf(c.res.Target); c != nil {
				u.reask(c, []string{oid})
			}
		} else if s == u.ops.shown && s.refreshable() && !s.refresh.running {
			s.refresh.once = true
			u.refresh(s)
		}
	})
}

// answerOf is what a device answered, as it is now: a table that is read again has another.
func (s *opShown) answerOf(target string) *resultCard {
	if i := slices.IndexFunc(s.cards, func(c *resultCard) bool { return c.res.Target == target }); i >= 0 {
		return s.cards[i]
	}
	return nil
}

// openWriting asks for the new value of what is at that OID.
func (u *ui) openWriting(c *resultCard, oid, of, now, raw string, again func()) {
	w := &u.ops.writing
	info, err := u.app.DescribeObject(strings.TrimPrefix(oid, "."))
	if err != nil || !u.mayWriteAt(c, oid) {
		return
	}
	p := &writePlace{card: c, oid: strings.TrimPrefix(oid, "."), inst: info.Instance, info: info, of: of, now: now, raw: raw, again: again}
	if info.WireType == "Integer" {
		p.names = enumsOf(&mib.Node{EnumValues: info.EnumValues})
		slices.SortFunc(p.names, func(a, b enumOption) int { return int(a.value - b.value) })
	}
	if info.Syntax == "RowStatus" {
		// Of a row there is, only these two; it goes by its own menu, which asks first.
		p.names = slices.DeleteFunc(p.names, func(e enumOption) bool { return e.value != 1 && e.value != 2 })
	}
	*w = writing{to: p, at: u.th.PressedAt().Add(image.Pt(-20, 14)), focusing: true, pencils: w.pencils, frame: w.frame, may: w.may, loads: w.loads}
	w.value.SingleLine, w.value.Submit = true, true
	if numeric(info.WireType) {
		w.value.Filter = "-0123456789"
	}
	w.value.SetText(raw)
	w.value.SetCaret(len([]rune(raw)), 0)
	at := slices.IndexFunc(p.names, func(e enumOption) bool { return strconv.FormatInt(e.value, 10) == raw })
	w.few.Selected, w.many.Selected = at, at
	w.pop.Open()
}

// fewNames is how many named values are laid side by side, and how long they may be then.
const fewNames, fewLong = 4, 40

func (p *writePlace) side() bool {
	long := 0
	for _, e := range p.names {
		long += len(e.name) + 3
	}
	return len(p.names) <= fewNames && long <= fewLong
}

// asked is the value asked for and how it is said, and whether it is another than the one
// there is.
func (w *writing) asked() (value, said string, other bool) {
	p := w.to
	if len(p.names) == 0 {
		v := w.value.Text()
		return v, v, v != p.raw
	}
	at := w.many.Selected
	if p.side() {
		at = w.few.Selected
	}
	if at < 0 || at >= len(p.names) {
		return "", "", false
	}
	e := p.names[at]
	value = strconv.FormatInt(e.value, 10)
	return value, e.name + "(" + value + ")", value != p.raw
}

// write sends it, to that device alone.
func (u *ui) write() {
	w := &u.ops.writing
	p := w.to
	value, said, other := w.asked()
	if p.busy || !other || !u.team.now.MayWrite() {
		return
	}
	if err := snmp.CheckSetValue(snmp.SetVar{Oid: p.oid, Value: value, Type: p.info.WireType}); err != nil {
		w.err = err.Error()
		return
	}
	p.busy, w.err = true, ""
	src, device := u.app, u.anon.shownAs(p.card.res.Target, p.card.label)
	op := app.Operation{Kind: app.OpSet, Targets: []string{p.card.res.Target}, OID: p.oid, Value: value, ValueType: p.info.WireType}
	go func() {
		ran, err := src.RunOperation(op, app.NewOpRun())
		why := ""
		switch {
		case err != nil:
			why = u.reason(err)
		case len(ran.Results) == 0 || ran.Results[0] == nil:
			why = u.tr.T("common.noResults")
		default:
			why = u.refusalSaid(ran.Results[0].Error)
		}
		u.m.post(func() {
			w := &u.ops.writing
			p.busy = false
			switch here := w.to == p; {
			case why != "" && here:
				w.err = why
				return
			case why != "":
				// Closed meanwhile: how it went is still to be said.
				u.m.tell(message{key: "native.write.failed", args: []any{"name", p.info.Name, "device", device, "error", why}}, kit.StateBad)
				return
			case here:
				w.pop.Close()
			}
			done := message{key: "native.write.done", args: []any{"name", p.info.Name, "of", p.of, "device", device, "value", said}}
			if p.of == "" {
				done = message{key: "native.write.doneAlone", args: []any{"name", p.info.Name, "device", device, "value", said}}
			}
			u.m.tell(done, kit.StateGood)
			if p.again != nil {
				p.again()
			}
		})
		u.loadRecent()
	}()
}

// refusalSaid is why a SET was not done, in words: the device's reason is one of the few
// the protocol has, which stays at the end for whoever looks it up.
func (u *ui) refusalSaid(why string) string {
	tr := u.tr
	status, refused := snmp.SetRefusal(why)
	if !refused {
		if unasked(why) {
			return u.whyNot(why)
		}
		if strings.Contains(why, "timeout") {
			// It may have been taken, and its answer lost.
			return tr.T("native.write.silent")
		}
		return why
	}
	said := ""
	switch status {
	case "NoAccess", "AuthorizationError":
		said = tr.T("native.write.noRight")
	case "NoSuchName":
		said = tr.T("native.write.noSuchName")
	case "NotWritable", "ReadOnly":
		said = tr.T("native.write.notWritable")
	case "WrongLength":
		said = tr.T("native.write.wrongLength")
	case "WrongValue", "WrongType", "WrongEncoding", "BadValue":
		said = tr.T("native.write.wrongValue")
	case "InconsistentValue", "InconsistentName", "NoCreation":
		said = tr.T("native.write.notNow")
	default:
		said = tr.T("native.write.itFailed")
	}
	return said + " (" + status + ")"
}

// writingUpdate reads the panel.
func (u *ui) writingUpdate(gtx C) {
	w := &u.ops.writing
	if w.to == nil {
		return
	}
	w.pop.Update(gtx)
	if w.cancel.Clicked(gtx) {
		w.pop.Close()
	}
	for {
		ev, ok := w.value.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			w.err = ""
		case widget.SubmitEvent:
			u.write()
		}
	}
	if w.few.Update(gtx) || w.many.Update(gtx, len(w.to.names)) {
		w.err = ""
	}
	if w.send.Clicked(gtx) {
		u.write()
	}
	if !w.pop.IsOpen() {
		w.to = nil
	}
}

// writingView draws it over the window, beside what was pressed.
func (u *ui) writingView(gtx C) {
	u.writingUpdate(gtx)
	w := &u.ops.writing
	p := w.to
	if p == nil {
		return
	}
	th, tr := u.th, u.tr
	if w.focusing && len(p.names) == 0 {
		gtx.Execute(key.FocusCmd{Tag: &w.value})
	}
	w.focusing = false
	_, _, other := w.asked()
	var field layout.Widget
	switch {
	case len(p.names) == 0:
		field = th.Field(&w.value, "").Code().Tall().Layout
	case p.side():
		names := make([]string, len(p.names))
		for i, e := range p.names {
			names[i] = e.name
		}
		field = func(gtx C) D { return layout.W.Layout(gtx, th.Segmented(&w.few, names...).Layout) }
	default:
		names := make([]string, len(p.names))
		for i, e := range p.names {
			names[i] = e.name + " (" + strconv.FormatInt(e.value, 10) + ")"
		}
		field = th.Select(&w.many, names...).Tall().Layout
	}
	device := u.anon.shownAs(p.card.res.Target, p.card.label)
	rows := []layout.Widget{
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(th.Label(15, th.C.Text, p.info.Name).Bold().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, th.Label(13, th.C.Muted, strings.Trim(p.of+"  ·  "+device, " ·")).Layout))
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.write.now")).Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, th.Code(13, th.C.TextLight, cmpOr(p.now, "—")).Layout))
		},
		field,
	}
	if w.err != "" {
		rows = append(rows, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 1, Right: 6}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "circle-x", 13, th.C.Bad) })
				}),
				layout.Flexed(1, th.Label(13, th.C.Bad, w.err).Wrapped(5).Layout))
		})
	}
	label, glyph := tr.T("native.write.send"), "pencil"
	if p.busy {
		label, glyph = tr.T("common.working"), "loader-circle"
	}
	rows = append(rows, dialogButtons(
		th.Button(&w.cancel, kit.Ghost, tr.T("common.cancel")).Smaller().Layout,
		th.Button(&w.send, kit.Primary, label).WithIcon(glyph).Smaller().Off(!other || p.busy).Layout))
	gtx.Constraints.Min = image.Point{}
	th.Popover(&w.pop, 360).Within().Layout(gtx, w.at, kit.PanelPart(func(gtx C) D {
		return layout.Inset{Top: 4, Bottom: 2}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 10, rows...) })
	}))
}

// writeOrUse is what a varbind pressed twice does: what may be written is asked for its
// new value, what is only read goes into GET.
func (u *ui) writeOrUse(c *resultCard, i int) {
	if w := c.walked[i]; u.mayWriteAt(c, w.oid) {
		u.writeVarbind(c, i)
	} else {
		u.useOID(w.oid)
	}
}

// writeOrUseCell is the same of a table's cell.
func (u *ui) writeOrUseCell(c *resultCard, t *opTable, row, col int, cell conceptCell) {
	if u.mayWriteAt(c, cell.oid) {
		u.writeCell(c, t, row, col-len(t.indexTitles("")))
	} else {
		u.useOID(cell.oid)
	}
}

// mayWriteRow is mayWriteAt of the varbind the menu is of.
func (u *ui) mayWriteRow() bool {
	o := &u.ops
	if o.shown == nil || o.menuCard >= len(o.shown.cards) {
		return false
	}
	c := o.shown.cards[o.menuCard]
	return o.menuRow >= 0 && o.menuRow < len(c.walked) && u.mayWriteAt(c, c.walked[o.menuRow].oid)
}
