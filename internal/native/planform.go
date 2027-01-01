package native

import (
	"image"
	"slices"
	"strconv"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/topology"
)

// What a plan says of one of its devices, of a cable or of a group, beside the sheet. What
// is typed is written as it is, and what is typed in one field is one change to go back on.

type planForm struct {
	// of is what the fields were filled from, and dev or cab what it was then or has been
	// made since: when the plan says something else, somebody went back on a change.
	of    string
	dev   planDevice
	cab   planCable
	focus bool // the name is to be typed, over the one it was given

	name, vendor, model, address, subnet, vlan, asset widget.Editor
	aPort, bPort, notes, cableID, cableType           widget.Editor
	place                                             placeForm
	kind, group, media                                kit.Select
	there                                             widget.Bool

	close, copy, remove, create, open, plain widget.Clickable
}

// typed are the fields a person writes in: which of them has the focus says what a change
// is of.
func (f *planForm) typed() []*widget.Editor {
	out := []*widget.Editor{&f.name, &f.vendor, &f.model, &f.address, &f.subnet, &f.vlan, &f.asset, &f.aPort, &f.bPort, &f.notes, &f.cableID, &f.cableType}
	for i := range f.place.eds {
		out = append(out, &f.place.eds[i])
	}
	return out
}

// typing is what is being typed in, "" when it is no field.
func (f *planForm) typing(gtx C) string {
	for i, ed := range f.typed() {
		if gtx.Focused(ed) {
			return f.of + " " + strconv.Itoa(i)
		}
	}
	return ""
}

func (f *planForm) fillDevice(d *planDevice) {
	for _, t := range []struct {
		ed   *widget.Editor
		text string
	}{{&f.name, d.Name}, {&f.vendor, d.Vendor}, {&f.model, d.Model}, {&f.address, d.Address}, {&f.subnet, d.Subnet}, {&f.vlan, d.VLAN}, {&f.asset, d.Asset}} {
		putText(t.ed, t.text)
	}
	f.place.set(d.Place)
	f.kind.Selected = max(0, slices.Index(planKinds, d.Kind))
	f.there.Value = d.There
	f.of, f.dev = d.ID, *d
}

func (f *planForm) fillCable(c *planCable) {
	putText(&f.aPort, c.APort)
	putText(&f.bPort, c.BPort)
	putText(&f.notes, c.Notes)
	putText(&f.cableID, c.CableID)
	putText(&f.cableType, c.CableType)
	f.media.Selected = max(0, slices.Index(planMedia, c.Media))
	f.there.Value = c.There
	f.of, f.cab = c.ID, *c
}

// planFormUpdate reads what is described beside the sheet.
func (u *ui) planFormUpdate(gtx C) {
	p := &u.network.topo
	f := &p.plan.form
	u.planFormUndo(gtx)
	if f.close.Clicked(gtx) {
		p.choose(chosen{})
	}
	n := p.shown().Plan
	d, c := n.device(p.selected), n.cable(p.cableOf(p.link))
	was := f.of
	switch {
	case d != nil:
		if f.of != d.ID || f.dev != *d {
			f.fillDevice(d)
		}
	case c != nil:
		if f.of != c.ID || f.cab != *c {
			f.fillCable(c)
		}
	default:
		*f = planForm{}
		return
	}
	if was != f.of {
		p.details.ScrollTo(0)
	}
	f.place.book, f.place.more = u.network.book, f.place.more[:0]
	for i := range n.Devices {
		if o := &n.Devices[i]; o.ID != f.of {
			f.place.more = append(f.place.more, o.Place)
		}
	}
	for _, ed := range f.typed()[:8] {
		ed.SingleLine, ed.Submit = true, true
	}
	if f.focus {
		f.focus = false
		if d != nil {
			gtx.Execute(key.FocusCmd{Tag: &f.name})
			f.name.SetCaret(f.name.Len(), 0)
		}
	}
	if f.place.update(gtx) && !f.place.offering(gtx) || submitted(gtx, f.typed()[:8]...) {
		gtx.Execute(key.FocusCmd{Tag: p}) // done: the keys are the sheet's again
	}
	remove := f.remove.Clicked(gtx)
	if !u.mayPlan() {
		return
	}
	if remove {
		p.takeOff(p.chosenNow())
		return
	}
	if d != nil {
		u.deviceFormUpdate(gtx, d)
	} else {
		u.cableFormUpdate(gtx, c)
	}
}

// planFormUndo has the keys that undo be the plan's in its fields too. A field's own would
// begin with what filled it: right after a device was put, it took its name and left it.
func (u *ui) planFormUndo(gtx C) {
	p := &u.network.topo
	if !u.mayPlan() {
		return
	}
	for _, ed := range p.plan.form.typed() {
		if !gtx.Focused(ed) {
			continue
		}
		for {
			ev, ok := gtx.Event(key.Filter{Focus: ed, Name: "Z", Required: key.ModShortcut, Optional: key.ModShift}, key.Filter{Focus: ed, Name: "Y", Required: key.ModShortcut})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				p.stepPlan(e.Name == "Y" || e.Modifiers.Contain(key.ModShift))
			}
		}
		if !p.described() {
			gtx.Execute(key.FocusCmd{Tag: p})
		}
		return
	}
}

func (u *ui) deviceFormUpdate(gtx C, d *planDevice) {
	p := &u.network.topo
	f := &p.plan.form
	id, next := d.ID, *d
	if f.kind.Update(gtx, len(planKinds)) {
		next.Kind = planKinds[f.kind.Selected]
	}
	groups := u.planGroups()
	if f.group.Update(gtx, len(groups)) {
		next.Group = groups[f.group.Selected].ID
	}
	if f.there.Update(gtx) {
		next.There = f.there.Value
	}
	if d.Refers() {
		next.Place.Notes = f.place.place().Notes
	} else {
		next.Name, next.Vendor, next.Model = f.name.Text(), f.vendor.Text(), f.model.Text()
		next.Subnet, next.VLAN, next.Asset, next.Place = f.subnet.Text(), f.vlan.Text(), f.asset.Text(), f.place.place()
		if !d.Created {
			next.Address = f.address.Text()
		}
	}
	if next = next.Tidy(); next != *d {
		f.dev = next
		p.editPlan(f.typing(gtx), func(m *netMap) { *m.Plan.device(id) = next })
	}
	switch {
	case f.copy.Clicked(gtx):
		u.copyDevice(id)
	case f.create.Clicked(gtx):
		u.openCreate([]string{id})
	case f.open.Clicked(gtx) && p.listed(d):
		u.openTargetOf(d.Target)
	case f.plain.Clicked(gtx):
		// Its target is gone, or was not the one: what is drawn stays.
		name := p.planName(d)
		p.editPlan("", func(m *netMap) {
			d := m.Plan.device(id)
			d.Name, d.Address, d.Target, d.Created = app.PlanText(name), d.Target, "", false
		})
	}
}

func (u *ui) cableFormUpdate(gtx C, c *planCable) {
	p := &u.network.topo
	f := &p.plan.form
	id, next := c.ID, *c
	if f.media.Update(gtx, len(planMedia)) {
		next.Media = planMedia[f.media.Selected]
	}
	if f.there.Update(gtx) {
		next.There = f.there.Value
	}
	offered := p.cables.offered(gtx)
	if offered != "" {
		f.cableType.SetText(offered)
	}
	next.APort, next.BPort, next.Notes = f.aPort.Text(), f.bPort.Text(), f.notes.Text()
	next.SayOf(app.CableNote{Type: f.cableType.Text(), ID: f.cableID.Text()})
	// A type says what the cable is made of, unless it is written over what was said.
	if _, is := topology.CableType(next.CableType); is != nil && is.Medium != "" && next.CableType != c.CableType && (offered != "" || next.Media == "") {
		next.Media = string(is.Medium)
		f.media.Selected = slices.Index(planMedia, next.Media)
	}
	if next = next.Tidy(); next != *c {
		f.cab = next
		p.editPlan(f.typing(gtx), func(m *netMap) { *m.Plan.cable(id) = next })
	}
}

// openTargetOf opens the Targets window on a target.
func (u *ui) openTargetOf(address string) {
	u.openTargets(u.snapshotStarted())
	u.openTarget(address)
}

// planGroups are the groups a target can be made in, the first for none that is said.
func (u *ui) planGroups() []app.TargetGroup {
	return append([]app.TargetGroup{{Name: "—"}}, u.network.book.Groups...)
}

// planTitle is what is described: its mark, its name and how it is on the plan, and what
// puts it away.
func (u *ui) planTitle(state mapState, glyph, title, under string) layout.Widget {
	th := u.th
	c := th.C
	ring, inside := ringColours(state, c)
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				s := gtx.Dp(30)
				r := image.Rectangle{Max: image.Pt(s, s)}
				kit.Fill(gtx, inside, r, s/2)
				kit.Outline(gtx, ring, r, s/2, gtx.Dp(1))
				defer op.Offset(image.Pt((s-gtx.Dp(16))/2, (s-gtx.Dp(16))/2)).Push(gtx.Ops).Pop()
				icon.Layout(gtx, glyph, 16, c.Text)
				return D{Size: image.Pt(s, s)}
			}),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(14, c.Text, title).Bold().Wrapped(2).Layout),
					layout.Rigid(th.Label(12, c.Muted, under).Wrapped(2).Layout))
			}),
			layout.Rigid(th.IconButton(&u.network.topo.plan.form.close, "x").Smaller().Layout))
	}
}

// planStateWord is how a device is on a plan.
func (u *ui) planStateWord(state mapState) string {
	switch state {
	case mapExisting:
		return u.tr.T("native.plan.state.existing")
	case mapCreated:
		return u.tr.T("native.plan.state.created")
	}
	return u.tr.T("native.plan.state.planned")
}

// planRows are what is described beside the sheet.
func (u *ui) planRows() []layout.Widget {
	p := &u.network.topo
	n := p.shown().Plan
	if d := n.device(p.selected); d != nil {
		return u.planDeviceRows(d)
	}
	if c := n.cable(p.cableOf(p.link)); c != nil {
		return u.planCableRows(c)
	}
	if p.net != "" {
		return u.planGroupRows(p.net)
	}
	if p.board == boardBeside {
		return u.besideRows()
	}
	return u.boardWeakRows()
}

func (u *ui) planDeviceRows(d *planDevice) []layout.Widget {
	p := &u.network.topo
	f := &p.plan.form
	th, tr := u.th, u.tr
	c := th.C
	state, fixed := p.planState(d), !u.mayPlan()
	u.anon.anonMask(&f.name, &f.address, &f.subnet)
	field := func(label string, ed *widget.Editor, code bool) layout.Widget {
		return u.named(label, func(gtx C) D {
			x := th.Field(ed, "").Fixed(fixed)
			if code {
				x = x.Code()
			}
			return x.Layout(gtx)
		})
	}
	kinds := make([]string, len(planKinds))
	for i, k := range planKinds {
		kinds[i] = u.planKindWord(k)
	}
	kind := u.named(tr.T("native.plan.col.kind"), th.Select(&f.kind, kinds...).Off(fixed).Layout)
	word := u.planStateWord(state)
	if d.There && d.Target == "" {
		word = tr.T("native.plan.state.there")
	}
	rows := []layout.Widget{u.planTitle(p.planMark(d), topoKindIcon(d.Kind), p.nameOf(p.byID[d.ID], &u.anon), word)}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	flow := func(of ...func(C) D) layout.Widget { return func(gtx C) D { return kit.Flow(gtx, 8, of...) } }
	button := func(click *widget.Clickable, kind kit.ButtonKind, label, glyph string) kit.ButtonStyle {
		return th.Button(click, kind, label).WithIcon(glyph).Smaller()
	}
	if p.beside() != nil {
		says, state := u.besideDevice(d)
		for _, s := range says {
			add(8, func(gtx C) D { return u.statedLines(gtx, state, s) })
		}
	}
	if d.Refers() {
		add(12, u.planTargetNow(d))
		add(10, kind)
		add(10, u.placeView(&f.place, "", placeNotes))
		of := []func(C) D{button(&f.open, kit.Secondary, tr.T("native.plan.openTarget"), "target").Off(!p.listed(d)).Layout}
		if !fixed {
			if !p.listed(d) {
				of = append(of, button(&f.plain, kit.Tertiary, tr.T("native.plan.asPlanned"), "pencil").Layout)
			}
			of = append(of, button(&f.remove, kit.Tertiary, tr.T("native.plan.takeOff"), "trash-2").Layout)
		}
		add(12, flow(of...))
		return rows
	}
	groups := u.planGroups()
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = g.Name
	}
	if !f.group.Open() {
		f.group.Selected = max(0, slices.IndexFunc(groups, func(g app.TargetGroup) bool { return g.ID == d.Group }))
	}
	add(12, field(tr.T("native.plan.col.name"), &f.name, false))
	add(10, kind)
	add(10, u.placeView(&f.place, "", placeSite, placeBuilding, placeFloor, placeRoom, placeRack, placeUnit))
	add(10, u.named(tr.T("native.targets.group"), th.Select(&f.group, names...).Off(fixed).Layout))
	add(10, abreast(10, field(tr.T("native.plan.col.vendor"), &f.vendor, false), field(tr.T("native.plan.col.model"), &f.model, false)))
	add(10, abreast(10, u.named(tr.T("native.plan.col.address"), func(gtx C) D {
		text := d.Address
		return th.Field(&f.address, "").Code().Fixed(fixed || d.Created).Wrong(text != "" && !app.ValidTargetAddress(text)).Layout(gtx)
	}), field(tr.T("native.plan.col.subnet"), &f.subnet, true)))
	add(10, u.assetView(&f.asset, field(tr.T("native.plan.col.vlan"), &f.vlan, true)))
	add(10, u.placeView(&f.place, "", placeNotes))
	if !d.Created {
		add(10, th.Checkbox(&f.there, tr.T("native.plan.already")).Off(fixed).Layout)
		add(4, th.Label(12, c.Muted, tr.T("native.plan.alreadyHint")).Wrapped(4).Layout)
	}
	var of []func(C) D
	switch {
	case d.Created && p.listed(d):
		of = append(of, button(&f.open, kit.Secondary, tr.T("native.plan.openTarget"), "target").Layout)
	case d.Created:
		add(10, u.note(tr.T("native.plan.targetGone"), true))
		if !fixed {
			of = append(of, button(&f.plain, kit.Secondary, tr.T("native.plan.asPlanned"), "pencil").Layout)
		}
	default:
		of = append(of, u.forRole(&f.create, accounts.Admin, button(&f.create, kit.Secondary, tr.T("native.plan.createOne"), "target")))
	}
	if !fixed {
		of = append(of, button(&f.copy, kit.Tertiary, tr.T("native.plan.duplicate"), "copy").Layout,
			button(&f.remove, kit.Tertiary, tr.T("native.plan.takeOff"), "trash-2").Layout)
	}
	add(12, flow(of...))
	return rows
}

// planTargetNow is what the list says now of the target a device refers to: it is read
// there and changed there.
func (u *ui) planTargetNow(d *planDevice) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	if !p.listed(d) {
		return u.note(tr.T("native.plan.targetGone"), true)
	}
	lines := []layout.FlexChild{layout.Rigid(th.Code(13, c.Text, u.anon.shownAddr(d.Target)).Layout)}
	at := p.book.places[d.Target]
	if where := joinWords([]string{at.Site, at.Building, at.Floor, at.Room, at.Rack, at.Unit}); where != "" && !u.anon.on {
		lines = append(lines, layout.Rigid(layout.Spacer{Height: 4}.Layout), layout.Rigid(th.Label(13, c.TextLight, where).Wrapped(3).Layout))
	}
	if g := p.book.names[p.book.in[d.Target]]; g != "" {
		lines = append(lines, layout.Rigid(layout.Spacer{Height: 4}.Layout), layout.Rigid(th.Label(13, c.TextLight, tr.T("native.targets.group")+" · "+g).Wrapped(2).Layout))
	}
	lines = append(lines, layout.Rigid(layout.Spacer{Height: 6}.Layout), layout.Rigid(th.Label(12, c.Muted, tr.T("native.plan.existingHint")).Wrapped(4).Layout))
	return func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...) }
}

func (u *ui) mediaWords() []string {
	tr := u.tr
	words := map[string]string{"": tr.T("native.plan.media.unsaid"), string(layers.Copper): tr.T("native.plan.media.copper"),
		string(layers.Fibre): tr.T("native.plan.media.fibre"), mediumRadio: tr.T("native.plan.media.wireless")}
	out := make([]string, len(planMedia))
	for i, m := range planMedia {
		out[i] = words[m]
	}
	return out
}

func (u *ui) planCableRows(cable *planCable) []layout.Widget {
	p := &u.network.topo
	f := &p.plan.form
	th, tr := u.th, u.tr
	fixed := !u.mayPlan()
	state, word := mapPlanned, tr.T("native.plan.cable.planned")
	if cable.There {
		state, word = mapExisting, tr.T("native.plan.cable.there")
	}
	rows := []layout.Widget{u.planTitle(state, "cable", tr.T("native.plan.tool.cable"), word)}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	if p.beside() != nil {
		says, state := u.besideCable(cable)
		add(8, func(gtx C) D { return u.statedLines(gtx, state, says) })
		if p.beside().cableOf(cable.ID).State == topology.CableOtherPorts && !fixed {
			add(8, th.Button(&p.plan.beside.take, kit.Secondary, tr.T("native.plan.beside.take")).WithIcon("check").Smaller().Layout)
		}
	}
	end := func(id string, ed *widget.Editor) {
		add(10, u.mapDeviceRow(id))
		add(4, u.named(tr.T("native.plan.col.port"), th.Field(ed, "").Code().Fixed(fixed).Layout))
	}
	end(cable.A, &f.aPort)
	end(cable.B, &f.bPort)
	add(10, func(gtx C) D { return th.Rule(gtx) })
	u.anon.anonMask(&f.cableID)
	add(10, u.named(tr.T("native.cable.id"), th.Field(&f.cableID, "").Code().Fixed(fixed).Layout))
	add(10, abreast(10, u.named(tr.T("native.plan.col.media"), th.Select(&f.media, u.mediaWords()...).Off(fixed).Layout),
		u.named(tr.T("native.cable.type"), th.Field(&f.cableType, "").Fixed(fixed).Layout)))
	if cable.Media != mediumRadio && !fixed {
		rows = append(rows, func(gtx C) D {
			if !gtx.Focused(&f.cableType) && !p.cables.offering(gtx) {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, u.typeOffers(layers.Medium(cable.Media), cable.CableType))
		})
	}
	for _, why := range u.cableAgainst(p.readCables().said[cableKey(cable.ID)]) {
		add(6, func(gtx C) D { return u.statedLines(gtx, kit.StateWarn, why) })
	}
	f.notes.SingleLine, f.notes.Submit = false, false
	u.anon.anonMask(&f.notes)
	add(10, u.named(tr.T("native.targets.notes"), th.Field(&f.notes, "").Rows(2).Fixed(fixed).Layout))
	add(10, th.Checkbox(&f.there, tr.T("native.plan.already")).Off(fixed).Layout)
	if !fixed {
		add(12, th.Button(&f.remove, kit.Tertiary, tr.T("native.plan.takeOff")).WithIcon("trash-2").Smaller().Layout)
	}
	return rows
}

// planGroupRows are the devices an outline is around, with what makes their targets.
func (u *ui) planGroupRows(key string) []layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	by, _ := cutKey(key)
	glyph := gatherIcon(by)
	rows := []layout.Widget{func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, u.groupTitleRow(key, glyph)),
			layout.Rigid(th.IconButton(&p.plan.form.close, "x").Smaller().Layout))
	}}
	add := func(space unit.Dp, w layout.Widget) {
		rows = append(rows, layout.Spacer{Height: space}.Layout, w)
	}
	o := p.groupAt[key]
	if o == nil {
		add(8, th.Label(12, c.Muted, tr.T("native.map.groupEmpty")).Wrapped(3).Layout)
		return rows
	}
	if by == byNetwork && !u.anon.on {
		add(10, th.Field(&p.netName, tr.T("native.map.netName")).WithIcon("tag").Fixed(!u.mayPlan()).Layout)
	}
	add(10, func(gtx C) D {
		return kit.Flow(gtx, 8,
			th.Button(&p.goTo, kit.Tertiary, tr.T("native.map.showIt")).WithIcon("maximize").Smaller().Layout,
			u.forRole(&p.plan.create, accounts.Admin, th.Button(&p.plan.create, kit.Tertiary, tr.T("native.plan.createTargets")).WithIcon("target").Smaller().Off(len(u.toCreateOf(p.nodesOf(key))) == 0)))
	})
	add(10, func(gtx C) D { return th.Rule(gtx) })
	add(6, th.Label(12, c.Muted, tr.T("native.map.netDevices", "count", len(p.nodesOf(key)))).Layout)
	for _, id := range p.nodesOf(key) {
		add(2, u.mapDeviceRow(id))
	}
	return rows
}

// planMenu offers what can be done on a plan with what was pressed.
func (u *ui) planMenu(about chosen) {
	p := &u.network.topo
	m, tr := &p.menu, u.tr
	n, may := p.shown().Plan, u.mayPlan()
	d, c := n.device(about.node), n.cable(p.cableOf(about.link))
	hint := func(key string) {
		m.items[len(m.items)-1].Hint = key
	}
	switch {
	case d != nil:
		id := d.ID
		m.add(topoKindIcon(d.Kind), p.nameOf(p.byID[id], &u.anon), nil)
		m.rule()
		m.add("target", tr.T("native.map.centre"), func(gtx C) { p.flyToDevice(gtx.Now, id) })
		if d.Target != "" && p.listed(d) {
			at := d.Target
			m.add("target", tr.T("native.plan.openTarget"), func(C) { u.openTargetOf(at) })
		} else if may && d.Target == "" && u.may(accounts.Admin) {
			m.add("target", tr.T("native.plan.createOne"), func(C) { u.openCreate([]string{id}) })
		}
		m.add("circle-x", tr.T("native.map.ifItStops"), func(C) { p.fell(id) })
		if may {
			m.rule()
			m.add("cable", tr.T("native.plan.cableFrom"), func(gtx C) {
				p.plan.letGo()
				p.plan.tool, p.plan.from = toolCable, id
				gtx.Execute(key.FocusCmd{Tag: p})
			})
			m.add("copy", tr.T("native.plan.duplicate"), func(C) { u.copyDevice(id) })
			hint("Ctrl+D")
			m.add("trash-2", tr.T("native.plan.takeOff"), func(C) { p.takeOff(about) })
			hint("Del")
		}
	case c != nil:
		m.add("cable", p.label(c.A, &u.anon)+" — "+p.label(c.B, &u.anon), nil)
		if may {
			m.rule()
			m.add("trash-2", tr.T("native.plan.takeOff"), func(C) { p.takeOff(about) })
			hint("Del")
		}
	case about.net != "":
		ids := p.nodesOf(about.net)
		name, own := u.groupWords(about.net)
		if name == "" {
			name = own
		}
		m.add("layers", name, nil)
		m.rule()
		m.add("maximize", tr.T("native.map.showIt"), func(gtx C) { p.flyToGroup(gtx.Now, about.net) })
		if u.may(accounts.Admin) && len(u.toCreateOf(ids)) > 0 {
			m.add("target", tr.T("native.plan.createTargets"), func(C) { u.openCreate(ids) })
		}
	default:
		at := p.placeAt(p.unitAt(p.plan.pressed))
		if may {
			for _, kind := range stripKinds {
				m.add(topoKindIcon(kind), tr.T("native.plan.add", "kind", u.planKindWord(kind)), func(C) { u.placeDevice(kind, at) })
			}
			m.add("target", tr.T("native.plan.addExisting"), func(C) { u.openPick(at) })
			m.rule()
		}
		m.add("maximize", tr.T("native.map.whole"), func(gtx C) { p.fitWhole(gtx.Now) })
		m.add("circle-alert", tr.T("native.map.weak"), func(C) { p.openBoard(boardWeak) })
		m.add("download", tr.T("native.map.export.menu"), func(C) { u.openExport() })
	}
}

// planUnder is the second line under each device's name, its address and what it is, and
// where they are written: the ports are written beside.
func (u *ui) planUnder(gtx C, at func(topoPoint) f32.Point, unit float32, over map[string]lit, shown func(string) float64) (draw op.CallOp, boxes []image.Rectangle) {
	p := &u.network.topo
	c := u.th.C
	if 10*unit < float32(gtx.Sp(6)) {
		return draw, nil // nobody could read it
	}
	whole := op.Record(gtx.Ops)
	defer func() { draw = whole.Stop() }()
	lgtx := gtx
	lgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	seen := layout.FPt(gtx.Constraints.Max)
	n := p.shown().Plan
	for i := range n.Devices {
		d := &n.Devices[i]
		if p.pos[d.ID] == nil {
			continue
		}
		o := at(p.motion.at(d.ID, gtx.Now))
		if room := 80 * unit; o.X < -room || o.Y < -room || o.X > seen.X+room || o.Y > seen.Y+room {
			continue
		}
		text := u.planSays(d, p.planState(d))
		if text == "" {
			continue
		}
		k := shown(d.ID) * p.motion.there(d.ID, gtx.Now)
		m := op.Record(gtx.Ops)
		dims := u.th.Label(unit2sp(gtx, 10*unit), faded(c.Muted, k), text).Layout(lgtx)
		call := m.Stop()
		top := o.Y + p.drawnRadius(d.ID, unit) + (nameUnder+5)*unit
		if _, ok := over[d.ID]; ok {
			size := min(max(12.5*unit, float32(gtx.Sp(12))), float32(gtx.Sp(24)))
			top = o.Y + p.drawnRadius(d.ID, unit) + 2*p.around(unit) + 1.7*size
		}
		x, y := int(o.X)-dims.Size.X/2, int(top)
		pad := int(2 * unit)
		box := image.Rect(x-pad, y, x+dims.Size.X+pad, y+dims.Size.Y)
		kit.Fill(gtx, faded(kit.Wash(c.Bg, 0.85), k), box, 0)
		boxes = append(boxes, box)
		off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		off.Pop()
	}
	return draw, boxes
}
