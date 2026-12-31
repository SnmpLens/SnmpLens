package native

import (
	"cmp"
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/storage"
)

// The panel about the target that is open: what it is called and where it
// answers, what it is asked with, where it is, its dashboards. What is typed is
// written when its field is left or Enter is pressed, and before anything that
// opens another target or closes the window.

// The fields of a place, in the order they are shown.
const (
	placeSite = iota
	placeBuilding
	placeFloor
	placeRoom
	placeRack
	placeUnit
	placeNotes
	placeFields
)

// placeParts are the fields of a place, by the same order.
func placeParts(p *app.TargetPlace) [placeFields]*string {
	return [placeFields]*string{&p.Site, &p.Building, &p.Floor, &p.Room, &p.Rack, &p.Unit, &p.Notes}
}

// placeForm is where a target is, being typed: for one, for several, for those
// about to be added.
type placeForm struct {
	eds [placeFields]widget.Editor
	// at is the field the values offered are for, and offered those there are
	// a chip for.
	at    int
	chips map[string]*widget.Clickable
	// book are the targets whose places are offered, those of the Targets window when it
	// is nil, and more the places somebody wrote elsewhere.
	book *app.TargetBook
	more []app.TargetPlace
}

func (f *placeForm) place() app.TargetPlace {
	var p app.TargetPlace
	for i, s := range placeParts(&p) {
		*s = strings.TrimSpace(f.eds[i].Text())
	}
	return p
}

func (f *placeForm) set(p app.TargetPlace) {
	for i, s := range placeParts(&p) {
		putText(&f.eds[i], *s)
	}
}

// putText gives a field a text, which leaves the caret where it is when the field
// holds it already.
func putText(ed *widget.Editor, text string) {
	if ed.Text() != text {
		ed.SetText(text)
	}
}

// offering says whether one of the values offered has the focus: pressing one
// takes it from the field, which is then not left.
func (f *placeForm) offering(gtx C) bool {
	for _, c := range f.chips {
		if gtx.Focused(c) {
			return true
		}
	}
	return false
}

// update reads the fields and the values offered, and says whether one of them
// was taken or Enter was pressed.
func (f *placeForm) update(gtx C) bool {
	done := false
	for i := range f.eds {
		// Enter is a line of its own in the notes.
		f.eds[i].SingleLine, f.eds[i].Submit = i != placeNotes, i != placeNotes
		done = submitted(gtx, &f.eds[i]) || done
		if gtx.Focused(&f.eds[i]) {
			f.at = i
		}
	}
	for v, c := range f.chips {
		if c.Clicked(gtx) {
			f.eds[f.at].SetText(v)
			f.eds[f.at].SetCaret(f.eds[f.at].Len(), 0)
			gtx.Execute(key.FocusCmd{Tag: &f.eds[f.at]})
			done = true
		}
	}
	return done
}

// placesLike are the values other targets have in a field, those most written
// first: at the site typed when one is, holding what is typed so far.
func (d *targetsDialog) placesLike(f *placeForm, field int) []string {
	const most = 6
	typed := f.place()
	want := strings.ToLower(*placeParts(&typed)[field])
	count := map[string]int{}
	like := func(p app.TargetPlace) {
		if field != placeSite && typed.Site != "" && !strings.EqualFold(p.Site, typed.Site) {
			return
		}
		if v := *placeParts(&p)[field]; v != "" && strings.Contains(strings.ToLower(v), want) {
			count[v]++
		}
	}
	book := cmp.Or(f.book, d.book)
	for _, t := range book.List {
		like(book.Place(t.Address))
	}
	for _, p := range f.more {
		like(p)
	}
	// What is typed in full has nothing to be completed with.
	for v := range count {
		if strings.EqualFold(v, want) {
			return nil
		}
	}
	out := make([]string, 0, len(count))
	for v := range count {
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(count[b]-count[a], kit.NaturalCompare(a, b))
	})
	return out[:min(most, len(out))]
}

// placeName is a field's name.
func (u *ui) placeName(field int) string {
	tr := u.tr
	return [placeFields]string{
		tr.T("native.targets.site"), tr.T("native.targets.building"), tr.T("native.targets.floor"), tr.T("native.targets.room"),
		tr.T("native.targets.rack"), tr.T("native.targets.unit"), tr.T("native.targets.notes"),
	}[field]
}

// assetView draws what a device is called in a register of assets, beside another field
// or alone.
func (u *ui) assetView(ed *widget.Editor, beside layout.Widget) layout.Widget {
	cell := u.named(u.tr.T("native.targets.asset"), func(gtx C) D {
		u.anon.anonMask(ed)
		return u.th.Field(ed, "").Code().Fixed(!u.may(accounts.Operator)).Layout(gtx)
	})
	if beside != nil {
		return abreast(10, beside, cell)
	}
	return abreast(10, cell, nil)
}

// placeView draws fields of a place two to a line, the values other targets
// have under the line of the one being typed in.
func (u *ui) placeView(f *placeForm, empty string, fields ...int) layout.Widget {
	d := &u.targets
	fixed := !u.may(accounts.Operator)
	cell := func(i int) layout.Widget {
		return u.named(u.placeName(i), func(gtx C) D {
			u.anon.anonMask(&f.eds[i])
			field := u.th.Field(&f.eds[i], empty)
			switch i {
			case placeUnit:
				field = field.Code()
			case placeNotes:
				field = field.Rows(2)
			}
			return field.Fixed(fixed).Layout(gtx)
		})
	}
	return func(gtx C) D {
		typing := -1
		if gtx.Focused(&f.eds[f.at]) || f.offering(gtx) {
			typing = f.at
		}
		var rows []layout.Widget
		for i := 0; i < len(fields); {
			line := fields[i:min(i+2, len(fields))]
			if line[0] == placeNotes {
				line = line[:1]
			}
			i += len(line)
			switch {
			case line[0] == placeNotes:
				rows = append(rows, cell(placeNotes))
			case len(line) == 2:
				rows = append(rows, abreast(10, cell(line[0]), cell(line[1])))
			default:
				rows = append(rows, abreast(10, cell(line[0]), nil))
			}
			// A rack's units are not another target's, nor its notes; and
			// nothing is offered of what Anonymous Mode hides.
			if !slices.Contains(line, typing) || typing >= placeUnit || u.anon.on || fixed {
				continue
			}
			var chips []func(C) D
			for _, v := range d.placesLike(f, typing) {
				click := clickAt(&f.chips, v)
				chips = append(chips, func(gtx C) D { return u.chip(gtx, click, v, false, u.th.C.Accent, false, nil) })
			}
			if len(chips) > 0 {
				rows = append(rows, func(gtx C) D { return kit.Flow(gtx, 6, chips...) })
			}
		}
		return u.rows(gtx, 10, rows...)
	}
}

// targetDetail is the panel of one target.
type targetDetail struct {
	// of is the target the fields are filled from.
	of            string
	name, address widget.Editor
	place         placeForm
	// asset is what it is called in the register of assets of whoever looks after it.
	asset widget.Editor
	// typing says that one of the fields has the focus: what it holds is
	// written when it no longer has.
	typing bool

	enabled       widget.Bool
	group, access kit.Select

	sheet, isolate, test, change, copyPlace, del widget.Clickable
	// why asks why it did not answer.
	why     widget.Clickable
	copyTip kit.Tip
	// picking says that a preset to bind is being chosen.
	bindOpen, bind widget.Clickable
	bindTip        kit.Tip
	picking        bool
	preset         kit.Select
	boards         map[string]*widget.Clickable

	list widget.List
}

// fields are those written when they are left.
func (p *targetDetail) fields() []*widget.Editor {
	out := []*widget.Editor{&p.name, &p.address, &p.asset}
	for i := range p.place.eds {
		out = append(out, &p.place.eds[i])
	}
	return out
}

// load fills the panel with a target as it is written, but for a field being
// typed in.
func (p *targetDetail) load(b *app.TargetBook, address string) {
	if p.of != address {
		p.of, p.typing = address, false
		p.fill(b)
		p.list.Position = layout.Position{}
		return
	}
	if !p.typing {
		p.fill(b)
	}
}

// fill gives each field what is written, one that holds it already keeping its
// caret.
func (p *targetDetail) fill(b *app.TargetBook) {
	t := app.Target{}
	for _, one := range b.List {
		if one.Address == p.of {
			t = one
		}
	}
	for _, ed := range []*widget.Editor{&p.name, &p.address, &p.asset} {
		ed.SingleLine, ed.Submit = true, true
	}
	putText(&p.name, t.Label)
	putText(&p.address, t.Address)
	putText(&p.asset, b.Asset(p.of))
	p.place.set(b.Place(p.of))
	p.enabled.Value = t.Enabled
}

// revert gives the field being typed in what is written again, and says
// whether there was anything to give back.
func (p *targetDetail) revert(b *app.TargetBook) bool {
	if p.of == "" || !p.typing || !p.differs(b) {
		return false
	}
	p.typing = false
	p.fill(b)
	return true
}

// differs says whether what is typed is not what is written.
func (p *targetDetail) differs(b *app.TargetBook) bool {
	for _, t := range b.List {
		if t.Address == p.of {
			return strings.TrimSpace(p.name.Text()) != t.Label || strings.TrimSpace(p.address.Text()) != t.Address || p.place.place() != b.Place(p.of) ||
				strings.TrimSpace(p.asset.Text()) != b.Asset(p.of)
		}
	}
	return false
}

// updateTargetFields writes the fields that were left since the last frame, and
// those Enter was pressed in.
func (u *ui) updateTargetFields(gtx C) {
	p := &u.targets.one
	enter := submitted(gtx, &p.name, &p.address, &p.asset)
	enter = p.place.update(gtx) || enter
	typing := p.place.offering(gtx)
	for _, ed := range p.fields() {
		typing = typing || gtx.Focused(ed)
	}
	if enter || p.typing && !typing {
		u.keepTarget()
	}
	p.typing = typing
}

// keepTarget writes what was typed of the target that is open. An address the
// list holds already, or that nothing could be asked at, is said, and the one
// it had comes back.
func (u *ui) keepTarget() {
	d := &u.targets
	p := &d.one
	if p.of == "" || !p.differs(d.book) {
		return
	}
	of, name, place, asset, to := p.of, p.name.Text(), p.place.place(), strings.TrimSpace(p.asset.Text()), strings.TrimSpace(p.address.Text())
	t, _ := d.find(of)
	if strings.TrimSpace(name) != t.Label || place != d.book.Place(of) || asset != d.book.Asset(of) {
		_ = u.changeTargets(func(b *app.TargetBook) error {
			b.SetLabel(of, name)
			b.SetPlace(of, place)
			b.SetAsset(of, asset)
			return nil
		})
	}
	switch {
	case to == "" || to == of:
	case !app.ValidTargetAddress(to):
		u.m.tell(message{key: "native.targets.badAddress", args: []any{"address", to}}, kit.StateBad)
	default:
		if u.changeTargets(func(b *app.TargetBook) error { return b.Rename(of, to) }) == nil {
			u.targetRenamed(of, to)
		}
	}
	p.fill(d.book)
}

// identityNames are what a target may be asked with: the defaults, then each
// profile.
func (u *ui) identityNames(first string) []string {
	names := []string{first}
	for _, p := range u.targets.book.Profiles {
		names = append(names, p.Name+" · "+p.Version)
	}
	return names
}

// updateDetail reads the panel of the target that is open.
func (u *ui) updateDetail(gtx C, f frame) {
	d := &u.targets
	p := &d.one
	t, ok := d.find(d.at)
	if !ok || p.of != d.at {
		return
	}
	of := t.Address
	if p.enabled.Update(gtx) {
		on := p.enabled.Value
		_ = u.changeTargets(func(b *app.TargetBook) error { b.SetEnabled(of, on); return nil })
	}
	if p.group.Update(gtx, len(d.book.Groups)) {
		g := d.book.Groups[p.group.Selected].ID
		_ = u.changeTargets(func(b *app.TargetBook) error { b.Move(of, g); return nil })
	}
	if d.overridesFor == "" && p.access.Update(gtx, len(d.book.Profiles)+2) {
		u.chooseAccess(t, p.access.Selected)
	}
	if p.change.Clicked(gtx) {
		u.openOverrides(t, -1)
	}
	u.updateOverrides(gtx)
	if p.sheet.Clicked(gtx) && f.started {
		u.keepTarget()
		u.openSheet(p.of, "")
	}
	if p.isolate.Clicked(gtx) {
		u.keepTarget()
		u.isolateFrom(p.of)
		return
	}
	if p.test.Clicked(gtx) && f.started && t.Enabled {
		u.keepTarget()
		u.testTargets(p.of)
	}
	if p.why.Clicked(gtx) && f.started {
		u.closeTargets()
		u.whySilent(p.of)
		return
	}
	if c := u.checkOf(of); p.copyPlace.Clicked(gtx) && c.Location != "" {
		u.copyAs(gtx, c.Location, u.tr.T("native.targets.place"))
	}
	if p.bindOpen.Clicked(gtx) {
		p.picking = !p.picking
		p.preset.Selected = 0
	}
	if p.bind.Clicked(gtx) && f.started {
		if i := p.preset.Selected - 1; i >= 0 && i < len(d.presets) {
			u.bindPresets(presetBinding{d.presets[i].File, of})
			p.picking = false
		}
	}
	for id, c := range p.boards {
		if c.Clicked(gtx) {
			for _, b := range f.boards {
				if slices.ContainsFunc(b.sessions, func(s storage.Session) bool { return s.ID == id }) {
					u.closeTargets()
					u.dash.sel, u.tab.Selected = b.key, indexOf(tabDashboard)
					return
				}
			}
		}
	}
	if p.del.Clicked(gtx) {
		d.question = &targetQuestion{doomed: []string{of}}
	}
}

// chooseAccess gives a target the identifiers picked: the defaults (0), a
// profile, or its own (the last). Its own being lost by it, or to be typed, the
// form opens on the choice and its Save decides.
func (u *ui) chooseAccess(t app.Target, picked int) {
	d := &u.targets
	if picked > len(d.book.Profiles) || d.book.OwnIdentifiers(t.Address) {
		u.openOverrides(t, picked)
		return
	}
	id := ""
	if picked > 0 {
		id = d.book.Profiles[picked-1].ID
	}
	if u.changeTargets(func(b *app.TargetBook) error {
		return b.Change(app.TargetsChange{Profile: &id}, t.Address)
	}) == nil {
		u.forgetChecks(t.Address)
	}
}

// accessChoice is where a target's identifiers are in the list of them.
func (d *targetsDialog) accessChoice(a app.TargetAccess) int {
	switch a.Ref {
	case "default":
		return 0
	case "":
		return len(d.book.Profiles) + 1
	}
	return 1 + slices.IndexFunc(d.book.Profiles, func(p app.ProfileRef) bool { return p.ID == a.Ref })
}

// detailView is the panel of the target that is open.
func (u *ui) detailView(gtx C, f frame) D {
	d := &u.targets
	p := &d.one
	th, tr := u.th, u.tr
	c := th.C
	t, ok := d.find(d.at)
	if !ok { // nothing is in the list, which says so
		return D{Size: gtx.Constraints.Max}
	}
	u.anon.anonMask(&p.name, &p.address)
	state := u.stateOf(t)
	names, admin := u.may(accounts.Operator), u.may(accounts.Admin)
	rows := []layout.Widget{
		u.paneTitle(u.shownName(t.Address), func(gtx C) D {
			return layout.Inset{Left: 8}.Layout(gtx, th.Checkbox(&p.enabled, tr.T("native.targets.active")).Layout)
		}),
		spaced(8, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(spaced(2, func(gtx C) D { return u.targetMark(gtx, state) })),
				layout.Rigid(layout.Spacer{Width: 7}.Layout),
				layout.Flexed(1, th.Label(13, c.Dimmed, u.testLine(t)).Wrapped(3).Layout),
			)
		}),
		func(gtx C) D {
			lines := []layout.Widget{}
			for _, s := range u.toldLines(t.Address) {
				lines = append(lines, spaced(3, th.Label(12, c.Muted, s).Wrapped(2).Layout))
			}
			return u.rows(gtx, 0, lines...)
		},
		spaced(12, func(gtx C) D {
			var does []func(C) D
			if state == targetSilent {
				does = append(does, u.forRole(&p.why, accounts.Operator, th.Button(&p.why, kit.Primary, tr.T("native.snmpdiag.why")).WithIcon("stethoscope").Smaller().Off(!f.started)))
			}
			return kit.Flow(gtx, 8, append(does,
				th.Button(&p.sheet, kit.Secondary, tr.T("native.targets.sheet")).WithIcon(sheetIcon).Smaller().Off(!f.started).Layout,
				th.Button(&p.isolate, kit.Secondary, tr.T("native.isolate.it")).WithIcon("target").Smaller().Layout,
				th.Button(&p.test, kit.Secondary, tr.T("common.test")).WithIcon("plug").Smaller().Off(!f.started || !t.Enabled || state == targetAsked || state == targetBarred).Layout,
			)...)
		}),
		u.paneSection("tag", tr.T("native.targets.identity"), nil),
		abreast(10,
			u.named(tr.T("common.name"), th.Field(&p.name, tr.T("native.targets.optional")).Fixed(!names).Layout),
			u.named(tr.T("native.targets.address"), func(gtx C) D {
				at := strings.TrimSpace(p.address.Text())
				return th.Field(&p.address, "").Code().Fixed(!admin).Wrong(at == "" || at != t.Address && !app.ValidTargetAddress(at)).Layout(gtx)
			}),
		),
	}
	if len(d.book.Groups) > 1 {
		groups := make([]string, len(d.book.Groups))
		for i, g := range d.book.Groups {
			groups[i] = g.Name
		}
		if !p.group.Open() {
			p.group.Selected = max(0, slices.IndexFunc(d.book.Groups, func(g app.TargetGroup) bool { return g.ID == d.book.GroupOf(t.Address) }))
		}
		in := th.Select(&p.group, groups...)
		rows = append(rows, spaced(10, u.named(tr.T("native.targets.group"), u.held(&p.group, accounts.Operator, in.Layout, in.Off(true).Layout))))
	}
	rows = append(rows, u.paneSection("key-round", tr.T("native.targets.access"), nil))
	if d.overridesFor == t.Address {
		rows = append(rows, u.overridesView)
	} else {
		a := d.book.Access(t.Address)
		if !p.access.Open() {
			p.access.Selected = d.accessChoice(a)
		}
		as := th.Select(&p.access, append(u.identityNames(tr.T("profiles.useDefault")), tr.T("profiles.custom"))...)
		rows = append(rows,
			u.named(tr.T("profiles.identifiers"), u.held(&p.access, accounts.Admin, as.Layout, as.Off(true).Layout)),
			spaced(8, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(12, c.Muted, tr.T("native.targets.transport", "port", strconv.Itoa(a.Port), "timeout", a.Timeout, "retries", a.Retries)).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					only(admin, layout.Rigid(func(gtx C) D { return u.link(gtx, &p.change, "", tr.T("common.edit")) })),
				)
			}))
	}
	rows = append(rows,
		u.paneSection("map-pin", tr.T("native.targets.place"), nil),
		u.placeView(&p.place, "", placeSite, placeBuilding, placeFloor, placeRoom, placeRack, placeUnit),
		u.assetView(&p.asset, nil),
		spaced(10, u.placeView(&p.place, "", placeNotes)),
	)
	if says := u.checkOf(t.Address).Location; says != "" {
		rows = append(rows, func(gtx C) D { return u.deviceSays(gtx, says) })
	}
	rows = append(rows, u.boardRows(t, f)...)
	return u.paneLayout(gtx, &p.list, rows, func(gtx C) D {
		return layout.Flex{}.Layout(gtx, layout.Rigid(u.forRole(&p.del, accounts.Admin, th.Button(&p.del, kit.Danger, tr.T("common.delete")).WithIcon("trash-2").Smaller())))
	})
}

// testLine is what the last test of a target gave, in a sentence.
func (u *ui) testLine(t app.Target) string {
	tr := u.tr
	c := u.checkOf(t.Address)
	at := c.At.Local().Format("15:04")
	switch u.stateOf(t) {
	case targetOff:
		return tr.T("native.targets.lineOff")
	case targetUntested:
		return tr.T("native.targets.lineNever")
	case targetAsked:
		return tr.T("native.targets.lineAsked")
	case targetBarred:
		return tr.T("native.versions.target", "version", "SNMP"+u.heldVersion(t.Address))
	case targetSilent:
		return tr.T("native.targets.lineSilent", "time", at, "error", u.whyNot(c.Error))
	}
	return tr.T("native.targets.lineAnswers", "took", tookText(c.Took), "time", at)
}

// deviceSays is the location the device declares, apart from the one kept
// here: it is often years old, and it is not ours to write.
func (u *ui) deviceSays(gtx C, says string) D {
	p := &u.targets.one
	c, tr := u.th.C, u.tr
	return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 10, Right: 6, Top: 7, Bottom: 7}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.th.Label(12, c.TextLight, tr.T("native.targets.deviceSays", "location", u.anon.shownSecret(says))).Wrapped(3).Layout),
				layout.Rigid(func(gtx C) D {
					if u.anon.on {
						return D{}
					}
					return u.th.Tip(&p.copyTip, tr.T("common.copy")).Layout(gtx, func(gtx C) D { return u.smallIcon(gtx, &p.copyPlace, "copy", c.Muted) })
				}),
			)
		})
		call := m.Stop()
		dashes(gtx, c.BorderHover, dims.Size)
		call.Add(gtx.Ops)
		return dims
	})
}

// dashes draws a dashed border: something said, not something to fill in.
func dashes(gtx C, ink color.NRGBA, size image.Point) {
	on, step, w := gtx.Dp(4), gtx.Dp(7), gtx.Dp(1)
	for x := 0; x < size.X; x += step {
		for _, y := range []int{0, size.Y - w} {
			paint.FillShape(gtx.Ops, ink, clip.Rect(image.Rect(x, y, min(x+on, size.X), y+w)).Op())
		}
	}
	for y := 0; y < size.Y; y += step {
		for _, x := range []int{0, size.X - w} {
			paint.FillShape(gtx.Ops, ink, clip.Rect(image.Rect(x, y, x+w, min(y+on, size.Y))).Op())
		}
	}
}

// boardRows are the dashboards of a target, each a press away, and one more to
// bind.
func (u *ui) boardRows(t app.Target, f frame) []layout.Widget {
	d := &u.targets
	p := &d.one
	th, tr := u.th, u.tr
	c := th.C
	rows := []layout.Widget{u.paneSection("layers", tr.T("native.targets.boards"), func(gtx C) D {
		b := th.IconButton(&p.bindOpen, "plus").On(p.picking).Off(!f.started)
		if !u.may(accounts.Operator) {
			return u.forRole(&p.bindOpen, accounts.Operator, b)(gtx)
		}
		return th.Tip(&p.bindTip, tr.T("native.models.bindTip")).Layout(gtx, b.Layout)
	})}
	if p.picking {
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				if len(d.presets) == 0 {
					return th.Label(12, c.Muted, tr.T("native.models.noneThere")).Wrapped(2).Layout(gtx)
				}
				names := []string{tr.T("native.models.pickNone")}
				for _, one := range d.presets {
					names = append(names, presetLabel(one))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Select(&p.preset, names...).Layout),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Rigid(th.Button(&p.bind, kit.Primary, tr.T("targets.presetBind")).Smaller().Off(p.preset.Selected == 0 || d.binding).Layout),
				)
			})
		})
	}
	n := 0
	for _, s := range f.sessions {
		if !slices.Contains(s.Targets, t.Address) {
			continue
		}
		n++
		click := clickAt(&p.boards, s.ID)
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Bottom: 6}.Layout(gtx, func(gtx C) D { return u.boardLine(gtx, click, s, f.running[s.ID]) })
		})
	}
	if n == 0 && !p.picking {
		text := tr.T("native.targets.noBoard")
		if d.binding {
			text = tr.T("common.working")
		}
		rows = append(rows, th.Label(12, c.Muted, text).Wrapped(2).Layout)
	}
	return rows
}

// boardLine is a dashboard of the target, which a press opens.
func (u *ui) boardLine(gtx C, click *widget.Clickable, s storage.Session, running bool) D {
	c := u.th.C
	return click.Layout(gtx, func(gtx C) D {
		edge, ink := c.Border, c.Muted
		if click.Hovered() {
			edge = c.BorderHover
		}
		if running {
			ink = c.Good
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return boxed(gtx, c.Bg, edge, 4, func(gtx C) D {
			return layout.Inset{Left: 10, Right: 8, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "activity", 14, ink) }),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, u.th.Label(13, c.Text, cmpOr(s.Preset.Name, s.Preset.File)).Layout),
					layout.Rigid(func(gtx C) D { return icon.Layout(gtx, "chevron-right", 14, c.Muted) }),
				)
			})
		})
	})
}
