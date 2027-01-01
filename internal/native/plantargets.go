package native

import (
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
)

// Making targets of the devices of a plan, once they are there. Nothing is written before
// it is confirmed, no device is asked anything, and nothing is watched after: they are
// targets as if each had been typed in the Targets window, and the plan says which is
// which.

type planTargets struct {
	shown  bool
	dlg    kit.Dialog
	rows   []*planTargetRow
	list   widget.List
	access kit.Select // the identifiers, the default ones first
	group  kit.Select // each its own first, then the groups
	every  widget.Bool
	ok, no widget.Clickable
}

type planTargetRow struct {
	id      string
	on      widget.Bool
	address widget.Editor
	link    widget.Clickable
}

// toCreateOf are, among some devices of the plan shown, those that are no target yet;
// toCreate those of the whole plan.
func (u *ui) toCreateOf(ids []string) []string {
	n := u.network.topo.shown().Plan
	var out []string
	for _, id := range ids {
		if d := n.device(id); d != nil && d.Target == "" {
			out = append(out, id)
		}
	}
	return out
}

func (u *ui) toCreate() []string {
	n := u.network.topo.shown().Plan
	if n == nil {
		return nil
	}
	ids := make([]string, len(n.Devices))
	for i := range n.Devices {
		ids[i] = n.Devices[i].ID
	}
	return u.toCreateOf(ids)
}

// openCreate shows the devices that are no target yet, those given ticked, or all that can
// be when none is.
func (u *ui) openCreate(ids []string) {
	p := &u.network.topo
	if !p.planned() || !u.may(accounts.Admin) {
		return
	}
	t := &p.plan.making
	*t = planTargets{shown: true}
	t.list.Axis = layout.Vertical
	for _, id := range u.toCreate() {
		if ids != nil && !slices.Contains(ids, id) {
			continue
		}
		d := p.shown().Plan.device(id)
		r := &planTargetRow{id: id}
		r.on.Value = true
		r.address.SingleLine = true
		r.address.SetText(d.Address)
		t.rows = append(t.rows, r)
	}
}

// refusal is why a row cannot be made a target, empty when it can; known says that its
// address is one already.
func (u *ui) rowRefusal(r *planTargetRow) (why string, known bool) {
	t := &u.network.topo.plan.making
	tr := u.tr
	at := strings.TrimSpace(r.address.Text())
	switch {
	case at == "":
		return tr.T("native.plan.create.noAddress"), false
	case !app.ValidTargetAddress(at):
		return tr.T("native.plan.create.badAddress"), false
	case slices.ContainsFunc(u.network.book.List, func(o app.Target) bool { return o.Address == at }):
		return tr.T("native.plan.create.known"), true
	}
	for _, o := range t.rows {
		if o == r {
			return "", false
		}
		if o.on.Value && strings.TrimSpace(o.address.Text()) == at {
			return tr.T("native.plan.create.twice"), false
		}
	}
	return "", false
}

func (u *ui) createDialog(gtx C) {
	p := &u.network.topo
	t := &p.plan.making
	th, tr := u.th, u.tr
	c := th.C
	book := u.network.book
	if t.no.Clicked(gtx) || t.dlg.Dismissed(gtx) || !p.planned() {
		t.shown = false
		return
	}
	// Somebody may have taken one off the plan meanwhile.
	t.rows = slices.DeleteFunc(t.rows, func(r *planTargetRow) bool { return p.shown().Plan.device(r.id) == nil })
	if t.every.Update(gtx) {
		for _, r := range t.rows {
			r.on.Value = t.every.Value
		}
	}
	for _, r := range t.rows {
		if r.link.Clicked(gtx) {
			at := strings.TrimSpace(r.address.Text())
			p.editPlan("", func(m *netMap) {
				d := m.Plan.device(r.id)
				d.Target, d.Created, d.There = at, false, false
			})
			t.rows = slices.DeleteFunc(slices.Clone(t.rows), func(o *planTargetRow) bool { return o == r })
			break
		}
	}
	var ready []*planTargetRow
	all := len(t.rows) > 0
	for _, r := range t.rows {
		why, _ := u.rowRefusal(r)
		if why == "" && r.on.Value {
			ready = append(ready, r)
		}
		all = all && r.on.Value
	}
	t.every.Value = all
	if t.ok.Clicked(gtx) && len(ready) > 0 {
		if u.makeTargets(ready) {
			t.shown = false
		}
		return
	}

	access := []string{tr.T("profiles.useDefault")}
	for _, x := range book.Profiles {
		access = append(access, x.Name+" · "+x.Version)
	}
	groups := []string{tr.T("native.plan.create.ownGroup")}
	for _, g := range book.Groups {
		groups = append(groups, g.Name)
	}
	t.access.Update(gtx, len(access))
	t.group.Update(gtx, len(groups))
	head := []layout.Widget{
		th.Label(13, c.TextLight, tr.T("native.plan.create.hint")).Wrapped(4).Layout,
		abreast(12, u.named(tr.T("profiles.identifiers"), th.Select(&t.access, access...).Layout), u.named(tr.T("native.targets.group"), th.Select(&t.group, groups...).Layout)),
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Checkbox(&t.every, tr.T("native.plan.create.all")).Layout),
				layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Rigid(th.Label(13, c.Muted, tr.T("native.plan.create.ready", "count", len(ready), "total", len(t.rows))).Layout))
		},
	}
	parts := head
	for _, r := range t.rows {
		parts = append(parts, u.createRow(r))
	}
	if len(t.rows) == 0 {
		parts = append(parts, th.Label(13, c.Text, tr.T("native.plan.create.none")).Wrapped(3).Layout)
	}
	th.Dialog(&t.dlg, tr.T("native.plan.create.title")).WithIcon("target").Wide(860).Fitted().Layout(gtx,
		func(gtx C) D { return trialColumn(gtx, th, &t.list, parts) },
		u.dialogEnd(tr.T("native.plan.create.note"), &t.no, th.Button(&t.ok, kit.Primary, tr.T("native.plan.create.do", "count", len(ready))).WithIcon("check").Off(len(ready) == 0)))
}

// createRow is a device to be made a target: its name and where it is, its address, which
// can be typed here, and what is missing.
func (u *ui) createRow(r *planTargetRow) layout.Widget {
	p := &u.network.topo
	th, tr := u.th, u.tr
	c := th.C
	d := p.shown().Plan.device(r.id)
	why, known := u.rowRefusal(r)
	u.anon.anonMask(&r.address)
	at := d.Place
	where := joinWords([]string{at.Site, at.Building, at.Floor, at.Room, at.Rack, at.Unit})
	if u.anon.on {
		where = ""
	}
	return func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Checkbox(&r.on, "").Called(u.anon.shownHost(p.planName(d))).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, topoKindIcon(d.Kind), 16, c.Muted) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(13, c.Text, u.anon.shownHost(p.planName(d))).Layout),
					layout.Rigid(func(gtx C) D {
						if where == "" {
							return D{}
						}
						return th.Label(12, c.Muted, where).Layout(gtx)
					}))
			}),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Field(&r.address, "10.0.0.1").Code().Wide(190).Wrong(why != "" && r.on.Value && !known && r.address.Len() > 0).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(func(gtx C) D {
				w := min(gtx.Dp(210), gtx.Constraints.Max.X)
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = w, w
				if known {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(12, c.TextLight, why).Wrapped(2).Layout),
						layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(th.Button(&r.link, kit.Tertiary, tr.T("native.plan.create.link")).Smaller().Layout))
				}
				if why == "" {
					return th.Label(12, c.Muted, tr.T("native.plan.create.fine")).Layout(gtx)
				}
				return th.Label(12, c.Warn, why).Wrapped(2).Layout(gtx)
			}))
	}
}

// makeTargets adds the targets, and has the plan say which device each is.
func (u *ui) makeTargets(rows []*planTargetRow) bool {
	p := &u.network.topo
	t := &p.plan.making
	m := p.shown()
	profile := ""
	if i := t.access.Selected - 1; i >= 0 && i < len(u.network.book.Profiles) {
		profile = u.network.book.Profiles[i].ID
	}
	type made struct{ id, address string }
	var done []made
	err := u.changeTargets(func(b *app.TargetBook) error {
		b.From, done = app.FromPlan, done[:0]
		for _, r := range rows {
			d := m.Plan.device(r.id)
			if d == nil {
				continue
			}
			group := d.Group
			if i := t.group.Selected - 1; i >= 0 && i < len(u.network.book.Groups) {
				group = u.network.book.Groups[i].ID
			}
			if !slices.ContainsFunc(b.Groups, func(g app.TargetGroup) bool { return g.ID == group }) {
				group = ""
			}
			at := strings.TrimSpace(r.address.Text())
			if b.Add(at, d.Name, group, profile) != nil {
				continue // somebody has just added it
			}
			b.SetPlace(at, d.Place)
			b.SetAsset(at, d.Asset)
			done = append(done, made{r.id, at})
		}
		return nil
	})
	if err != nil {
		return false
	}
	for _, x := range done {
		d := m.Plan.device(x.id)
		d.Target, d.Address, d.Created, d.There = x.address, x.address, true, false
	}
	isNew := func(id string) bool { return slices.ContainsFunc(done, func(x made) bool { return x.id == id }) }
	for i := range m.Plan.Cables {
		// What was written of the cables that go to them is of the ports they are in, unless
		// something is said of those already.
		c := &m.Plan.Cables[i]
		if !isNew(c.A) && !isNew(c.B) || c.Said() == (app.CableNote{}) || !u.mayCables() {
			continue
		}
		var ends []app.CableEnd
		for _, end := range [2][2]string{{c.A, c.APort}, {c.B, c.BPort}} {
			if d := m.Plan.device(end[0]); d != nil && d.Target != "" && end[1] != "" {
				ends = append(ends, app.CableEnd{Address: d.Target, Port: end[1]})
			}
		}
		if len(ends) > 0 && p.doc.Cables.Of(ends...) == (app.CableNote{}) {
			u.sayCable(c.Said(), ends...)
		}
	}
	// The targets are there whatever is undone on the plan.
	p.plan.forget(m.ID)
	p.stale = true
	p.touch(0)
	u.network.bookAt = time.Time{}
	u.m.tell(message{key: "native.plan.create.done", args: []any{"count", len(done)}}, kit.StateGood)
	return true
}
