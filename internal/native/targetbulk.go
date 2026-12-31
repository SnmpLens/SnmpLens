package native

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
)

// The panel about the targets ticked: what is done to all of them, and one form
// in which only what is filled in is written, to every one at once. Nothing is
// written before Apply, unlike the panel of one target: a change of forty is
// not a thing to make by leaving a field.

// chosenShown is how many of the targets ticked are named, each with its ×.
const chosenShown = 24

type targetBulk struct {
	chips                  map[string]*widget.Clickable
	isolate, test, on, off widget.Clickable
	// Each list's first entry leaves things as they are.
	group, access, preset  kit.Select
	port, timeout, retries widget.Editor
	repeats                widget.Editor
	place                  placeForm
	apply, del             widget.Clickable
	list                   widget.List
}

// change is what the form asks for, whether it asks for anything, and whether
// what it holds can be written.
func (p *targetBulk) change(b *app.TargetBook) (c app.TargetsChange, some, ok bool) {
	ok = true
	if i := p.group.Selected - 1; i >= 0 && i < len(b.Groups) {
		c.Group, some = &b.Groups[i].ID, true
	}
	if i := p.access.Selected - 1; i >= 0 && i <= len(b.Profiles) {
		id := ""
		if i > 0 {
			id = b.Profiles[i-1].ID
		}
		c.Profile, some = &id, true
	}
	for _, n := range []struct {
		ed   *widget.Editor
		l    app.Limit
		into **int
	}{{&p.port, app.PortLimit, &c.Port}, {&p.timeout, app.TimeoutLimit, &c.Timeout}, {&p.retries, app.RetriesLimit, &c.Retries},
		{&p.repeats, app.RepetitionsLimit, &c.Repetitions}} {
		if strings.TrimSpace(n.ed.Text()) == "" {
			continue
		}
		v, good := number(n.ed, n.l)
		if !good {
			ok = false
			continue
		}
		*n.into, some = &v, true
	}
	c.Place = p.place.place()
	return c, some || !c.Place.Empty() || p.preset.Selected > 0, ok
}

// updateBulk reads the panel of the targets ticked.
func (u *ui) updateBulk(gtx C, f frame) {
	d := &u.targets
	p := &d.many
	for a, c := range p.chips {
		if c.Clicked(gtx) {
			d.table.Untick(a)
		}
	}
	list := d.chosen()
	at := targetAddresses(list)
	if len(at) < 2 {
		return
	}
	p.place.update(gtx)
	if p.isolate.Clicked(gtx) {
		u.isolateFrom(at...)
		return
	}
	if p.test.Clicked(gtx) && f.started {
		var on []string
		for _, t := range list {
			if t.Enabled {
				on = append(on, t.Address)
			}
		}
		u.testTargets(on...)
	}
	if on := p.on.Clicked(gtx); on || p.off.Clicked(gtx) {
		_ = u.changeTargets(func(b *app.TargetBook) error { b.SetEnabledAll(on, at...); return nil })
	}
	p.group.Update(gtx, len(d.book.Groups)+1)
	p.access.Update(gtx, len(d.book.Profiles)+2)
	p.preset.Update(gtx, len(d.presets)+1)
	if p.apply.Clicked(gtx) {
		u.applyToChosen(at)
	}
	if p.del.Clicked(gtx) {
		d.question = &targetQuestion{doomed: at}
	}
}

// applyToChosen writes what the form holds to every target ticked, then binds
// the preset chosen to each. The form is emptied, and they stay ticked: what
// was done to them may not be the last thing to do.
func (u *ui) applyToChosen(at []string) {
	d := &u.targets
	p := &d.many
	c, some, ok := p.change(d.book)
	if !some || !ok || d.binding {
		return
	}
	if u.changeTargets(func(b *app.TargetBook) error { return b.Change(c, at...) }) != nil {
		return
	}
	if c.Profile != nil || c.Port != nil || c.Timeout != nil || c.Retries != nil || c.Repetitions != nil {
		u.forgetChecks(at...)
	}
	u.m.tell(message{key: "native.targets.changed", args: []any{"count", len(at)}}, kit.StateGood)
	if i := p.preset.Selected - 1; i >= 0 && i < len(d.presets) {
		var list []presetBinding
		for _, a := range at {
			list = append(list, presetBinding{d.presets[i].File, a})
		}
		u.bindPresets(list...)
	}
	*p = targetBulk{}
}

// bulkView is the panel of the targets ticked.
func (u *ui) bulkView(gtx C, f frame) D {
	d := &u.targets
	p := &d.many
	th, tr := u.th, u.tr
	c := th.C
	list := d.chosen()
	n := len(list)
	on := 0
	for _, t := range list {
		if t.Enabled {
			on++
		}
	}
	var chips []func(C) D
	for i, t := range list {
		if i == chosenShown {
			chips = append(chips, func(gtx C) D {
				return layout.Inset{Top: 5}.Layout(gtx, th.Label(12, c.Muted, tr.T("native.targets.more", "count", n-chosenShown)).Layout)
			})
			break
		}
		click := clickAt(&p.chips, t.Address)
		chips = append(chips, func(gtx C) D { return u.removable(gtx, click, u.shownName(t.Address)) })
	}
	same := tr.T("native.targets.unchanged")
	numeric := func(label string, ed *widget.Editor, l app.Limit) layout.Widget {
		return u.named(label, func(gtx C) D {
			_, ok := number(ed, l)
			return th.Field(ed, same).Code().Wrong(!ok && strings.TrimSpace(ed.Text()) != "").Layout(gtx)
		})
	}
	groups := []string{same}
	for _, g := range d.book.Groups {
		groups = append(groups, g.Name)
	}
	names, admin := u.may(accounts.Operator), u.may(accounts.Admin)
	rows := []layout.Widget{
		u.paneTitle(tr.T("native.targets.chosen", "count", n), nil),
		spaced(10, func(gtx C) D { return kit.Flow(gtx, 6, chips...) }),
		spaced(12, func(gtx C) D {
			return kit.Flow(gtx, 8,
				th.Button(&p.isolate, kit.Secondary, tr.T("native.isolate.it")).WithIcon("target").Smaller().Layout,
				th.Button(&p.test, kit.Secondary, tr.T("common.test")).WithIcon("plug").Smaller().Off(!f.started || on == 0).Layout,
				th.Button(&p.on, kit.Secondary, tr.T("common.enable")).WithIcon("check").Smaller().Off(on == n).Layout,
				th.Button(&p.off, kit.Secondary, tr.T("common.disable")).WithIcon("eye-off").Smaller().Off(on == 0).Layout,
			)
		}),
	}
	if !names {
		return u.paneLayout(gtx, &p.list, rows, nil)
	}
	rows = append(rows, spaced(16, th.Label(12, c.Muted, tr.T("native.targets.onlyFilled", "count", n)).Wrapped(4).Layout))
	if len(d.book.Groups) > 1 {
		rows = append(rows,
			u.paneSection("tag", tr.T("native.targets.identity"), nil),
			u.named(tr.T("native.targets.group"), th.Select(&p.group, groups...).Layout))
	}
	access := append([]string{same}, u.identityNames(tr.T("profiles.useDefault"))...)
	presets := []string{tr.T("native.models.pickNone")}
	for _, one := range d.presets {
		presets = append(presets, presetLabel(one))
	}
	if admin {
		rows = append(rows,
			u.paneSection("key-round", tr.T("native.targets.access"), nil),
			u.named(tr.T("profiles.identifiers"), th.Select(&p.access, access...).Layout),
			spaced(10, abreast(10,
				numeric(tr.T("native.targets.port"), &p.port, app.PortLimit),
				numeric(tr.T("native.targets.timeout"), &p.timeout, app.TimeoutLimit),
				numeric(tr.T("native.targets.retries"), &p.retries, app.RetriesLimit),
			)),
			spaced(10, numeric(tr.T("native.targets.walkRepetitions"), &p.repeats, app.RepetitionsLimit)))
	}
	rows = append(rows,
		u.paneSection("map-pin", tr.T("native.targets.place"), nil),
		u.placeView(&p.place, same, placeSite, placeBuilding, placeFloor, placeRoom, placeRack),
		u.paneSection("layers", tr.T("native.targets.boards"), nil),
		u.named(tr.T("native.targets.bindEach"), th.Select(&p.preset, presets...).Layout),
	)
	_, some, ok := p.change(d.book)
	return u.paneLayout(gtx, &p.list, rows, func(gtx C) D {
		return kit.Flow(gtx, unit.Dp(8),
			th.Button(&p.apply, kit.Primary, tr.T("native.targets.apply", "count", n)).WithIcon("check").Smaller().Off(!some || !ok || d.binding).Layout,
			u.forRole(&p.del, accounts.Admin, th.Button(&p.del, kit.Danger, tr.T("native.targets.deleteCount", "count", n)).WithIcon("trash-2").Smaller()),
		)
	})
}
