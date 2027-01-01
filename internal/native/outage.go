package native

import (
	"context"
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/maintenance"
)

// What stops with the devices of a maintenance (design/outage.md): the form asks it of wherever
// the network is known, and says it under them.

// outageView is what the form knows of it.
type outageView struct {
	// chosen are the devices worked on, since when, and asked those the last question was
	// about.
	chosen, asked []string
	since         time.Time
	stop          context.CancelFunc
	// got is the last answer, and about the devices it is of; failed is why there is none.
	got    *app.Outage
	about  []string
	failed error
	// with are the targets that are in the maintenance for no more than being cut off.
	with []string

	add, show, which widget.Clickable
	open             bool
	clicks           map[string]*widget.Clickable
}

const (
	// outagePause is how long after the last device was chosen it is asked what stops with
	// them: whoever ticks five of them asks once.
	outagePause = 150 * time.Millisecond
	// outageOld is how old what is known may be without a word.
	outageOld = 24 * time.Hour
)

// outageFollow asks again when the devices are others, and keeps the last answer alone.
func (u *ui) outageFollow(gtx C, f *maintenanceForm) {
	v := &f.cost
	chosen := slices.Sorted(slices.Values(f.of.devices()))
	if !slices.Equal(chosen, v.chosen) {
		v.chosen, v.since = chosen, gtx.Now
	}
	if len(chosen) == 0 {
		v.letGo()
		v.asked, v.about, v.got, v.failed, v.with = nil, nil, nil, nil, nil
		return
	}
	v.with = slices.DeleteFunc(v.with, func(a string) bool { return slices.Contains(chosen, a) })
	if slices.Equal(v.asked, chosen) {
		return
	}
	if wait := outagePause - gtx.Now.Sub(v.since); wait > 0 && v.asked != nil {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		return
	}
	v.letGo()
	ctx, stop := context.WithCancel(context.Background())
	v.asked, v.stop = chosen, stop
	src := maintenanceSource(u.app)
	go func() {
		got, err := src.Outage(ctx, chosen)
		u.m.post(func() {
			if ctx.Err() != nil {
				return
			}
			stop()
			had := v.got != nil
			if v.about, v.got, v.failed = chosen, &got, err; err != nil {
				v.got = nil
				return
			}
			if had && got.Mapped { // others were chosen meanwhile: it is those that cut something off
				cut := v.targets(true)
				v.with = slices.DeleteFunc(v.with, func(a string) bool { return !slices.Contains(cut, a) })
			}
		})
	}()
}

func (v *outageView) letGo() {
	if v.stop != nil {
		v.stop()
	}
}

// targets are those of the targets the answer is about that are not chosen: those cut off, or
// those that are one of the devices chosen, at another address.
func (v *outageView) targets(cut bool) (out []string) {
	list := v.got.Stopped
	if cut {
		list = v.got.Cut
	}
	for _, d := range list {
		for _, a := range d.Addresses {
			if !slices.Contains(v.chosen, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

// devices are those of the maintenance that it cuts off, as it is kept.
func (v *outageView) devices(was []maintenance.Device) (out []maintenance.Device) {
	for _, a := range v.with {
		d := maintenance.Device{Address: a}
		if i := slices.IndexFunc(was, func(o maintenance.Device) bool { return o.Address == a }); i >= 0 {
			d = was[i]
		}
		d.Why = maintenance.Cut
		out = append(out, d)
	}
	return out
}

// outageUpdate reads what was pressed under the devices.
func (u *ui) outageUpdate(gtx C, f *maintenanceForm) {
	v := &f.cost
	u.outageFollow(gtx, f)
	if v.which.Clicked(gtx) {
		v.open = !v.open
	}
	if len(v.with) > pickedDevices && clickOf(v.ensure(), "").Clicked(gtx) {
		v.with = nil
	}
	v.with = slices.DeleteFunc(v.with, func(a string) bool { return clickOf(v.ensure(), a).Clicked(gtx) })
	if v.add.Clicked(gtx) && v.now() {
		for _, a := range v.targets(false) {
			f.of.chosen = append(f.of.chosen, u.oneDevice(a))
		}
		for _, a := range v.targets(true) {
			if !slices.Contains(v.with, a) {
				v.with = append(v.with, a)
			}
		}
		v.open = false
	}
	if v.show.Clicked(gtx) {
		u.outageOnMap(f)
	}
}

func (v *outageView) ensure() map[string]*widget.Clickable {
	if v.clicks == nil {
		v.clicks = map[string]*widget.Clickable{}
	}
	return v.clicks
}

// now says that the answer is about the devices there are.
func (v *outageView) now() bool { return v.got != nil && slices.Equal(v.about, v.chosen) }

// cutNamed is what a device that is cut off is called.
func (u *ui) cutNamed(d app.OutageDevice) string {
	if len(d.Addresses) > 0 {
		return u.maintained(maintenance.Device{Address: d.Addresses[0], Name: d.Name})
	}
	return u.anon.shownHost(d.Name)
}

// withView are those that are in it because they are cut off, and what that withholds.
func (u *ui) withView(gtx C, v *outageView) D {
	th, tr := u.th, u.tr
	c := th.C
	chip := func(key, label string) func(C) D {
		return func(gtx C) D {
			return u.chip(gtx, clickOf(v.ensure(), key), label, true, color.NRGBA{}, false, func(gtx C) D { return icon.Layout(gtx, "x", 12, c.Accent) })
		}
	}
	var chips []func(C) D
	if len(v.with) > pickedDevices {
		chips = append(chips, chip("", tr.T("native.maint.count", "count", len(v.with))))
	} else {
		for _, a := range v.with {
			chips = append(chips, chip(a, u.deviceName(a)))
		}
	}
	return u.rows(gtx, 6,
		th.Label(12, c.TextLight, tr.T("native.outage.with")).Layout,
		func(gtx C) D { return kit.Flow(gtx, 6, chips...) },
		th.Label(12, c.Muted, tr.T("native.outage.withHint")).Wrapped(3).Layout)
}

// outageUnsure is what is not known of what stops with some devices, and how many of them no
// known link joins to anything.
func (u *ui) outageUnsure(o *app.Outage, now time.Time) (unsure []layout.Widget, alone int) {
	tr := u.tr
	add := func(text string) {
		unsure = append(unsure, u.th.Label(12, u.th.C.Muted, text).Wrapped(4).Layout)
	}
	if n := len(o.Unknown); n > 0 {
		add(tr.T("native.outage.unknown", "count", n))
	}
	var names []string
	for _, d := range o.Stopped {
		if d.Alone {
			names = append(names, u.cutNamed(d))
		}
	}
	if len(names) > 0 {
		add(tr.T("native.outage.alone", "names", u.someOf(names, 3)))
	}
	if o.Apart > 0 {
		add(tr.T("native.outage.apart", "count", o.Apart))
	}
	if !o.At.IsZero() && now.Sub(o.At) > outageOld {
		add(tr.T("native.outage.old", "time", u.weekDay(o.At.Local(), now)))
	}
	return unsure, len(names)
}

// someOf are the first names of a list, and how many more there are.
func (u *ui) someOf(names []string, most int) string {
	said := strings.Join(names[:min(most, len(names))], ", ")
	if more := len(names) - most; more > 0 {
		said = u.tr.T("native.maint.andMore", "names", said, "count", more)
	}
	return said
}

// outageOffered is what a card says of what the devices of a maintenance cut off: those that
// are in it, and those whose alerts are still sent.
func (u *ui) outageOffered(devices []maintenance.Device, o *app.Outage) (lines []layout.Widget) {
	th, tr, c := u.th, u.tr, u.th.C
	_, cut := workedAndCut(devices)
	if len(cut) > 0 {
		lines = append(lines,
			th.Label(12, c.Text, tr.T("native.outage.listed", "what", tr.T("native.outage.with"), "names", u.maintainedAll(cut, 0, maintainedShown))).Wrapped(8).Layout,
			th.Label(12, c.TextLight, tr.T("native.outage.withHint")).Wrapped(4).Layout)
	}
	switch {
	case o == nil:
		return lines
	case !o.Mapped:
		return append(lines, th.Label(12, c.Muted, tr.T("native.outage.unmapped")).Wrapped(4).Layout)
	}
	in := func(a string) bool {
		return slices.ContainsFunc(devices, func(d maintenance.Device) bool { return d.Address == a })
	}
	var names []string
	for _, d := range o.Cut {
		if !slices.ContainsFunc(d.Addresses, in) {
			names = append(names, u.cutNamed(d))
		}
	}
	slices.SortFunc(names, kit.NaturalCompare)
	if left := len(names) + o.Others; left > 0 {
		said := tr.T("native.outage.cut", "count", left)
		if len(names) > 0 {
			said = tr.T("native.outage.listed", "what", said, "names", u.someOf(names, maintainedShown))
		}
		lines = append(lines, th.Label(12, c.Warn, said).Wrapped(8).Layout)
	}
	unsure, _ := u.outageUnsure(o, time.Now())
	return append(lines, unsure...)
}

// outageView is what the form says of it, nil when there is nothing to say.
func (u *ui) outageView(f *maintenanceForm, now time.Time) layout.Widget {
	v := &f.cost
	th, tr := u.th, u.tr
	c := th.C
	quiet := func(text string) layout.Widget { return th.Label(12, c.Muted, text).Wrapped(4).Layout }
	switch {
	case len(v.chosen) == 0:
		return nil
	case v.failed != nil && team.Earlier.Is(v.failed):
		return quiet(tr.T("native.outage.earlier"))
	case v.failed != nil:
		return quiet(tr.T("native.outage.failed", "why", u.reason(v.failed)))
	case v.got == nil:
		return nil // it takes a moment
	case !v.got.Mapped:
		return quiet(tr.T("native.outage.unmapped"))
	}
	// What is cut off and is not in it.
	o := v.got
	var names []string
	devices, core, singly := 0, 0, 0
	for _, d := range o.Cut {
		if d.Singly {
			singly++
		}
		if slices.ContainsFunc(d.Addresses, func(a string) bool { return slices.Contains(v.with, a) || slices.Contains(v.chosen, a) }) {
			continue
		}
		if devices++; d.Core {
			core++
		}
		names = append(names, u.cutNamed(d))
	}
	devices += o.Others
	slices.SortFunc(names, kit.NaturalCompare)
	adds := slices.DeleteFunc(v.targets(true), func(a string) bool { return slices.Contains(v.with, a) })
	same := v.targets(false)

	unsure, alone := u.outageUnsure(o, now)
	which := tr.T("native.outage.which")
	if v.open {
		which = tr.T("native.outage.fold")
	}
	onMap := th.Button(&v.show, kit.Ghost, tr.T("native.outage.onMap")).WithIcon("workflow").Smaller().Layout

	if devices == 0 && len(same) == 0 {
		if len(o.Stopped) == alone {
			return func(gtx C) D { return u.rows(gtx, 6, unsure...) } // nothing at all is known
		}
		glyph, ink, said := "check", c.Good, tr.T("native.outage.none")
		if !o.Sure() {
			glyph, ink, said = "info", c.Muted, tr.T("native.outage.noneKnown")
		}
		line := func(gtx C) D {
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 1, Right: 8}.Layout(gtx, func(gtx C) D { return icon.Layout(gtx, glyph, 15, ink) })
				}),
				layout.Flexed(1, th.Label(13, c.Text, said).Wrapped(2).Layout))
		}
		return func(gtx C) D { return u.rows(gtx, 6, append([]layout.Widget{line}, unsure...)...) }
	}

	var lines []layout.Widget
	if devices > 0 {
		said := tr.T("native.outage.cut", "count", devices)
		if core > 0 {
			said += " · " + tr.T("native.map.cutCore", "count", core)
		}
		lines = append(lines, th.Label(13, c.Text, said).Bold().Wrapped(2).Layout)
		if singly < len(o.Cut) && o.Others == 0 && len(v.with) == 0 {
			lines = append(lines, th.Label(12, c.TextLight, tr.T("native.outage.singly", "count", singly)).Wrapped(3).Layout)
		}
		u.m.mu.Lock()
		watched := watchedNow(u.m.sessions)
		u.m.mu.Unlock()
		n := 0
		for _, a := range adds {
			if watched[a] {
				n++
			}
		}
		switch {
		case n > 0:
			lines = append(lines, th.Label(12, c.TextLight, tr.T("native.outage.alerts", "count", n)).Wrapped(3).Layout)
		case len(adds) == 0 && o.Others == 0:
			lines = append(lines, th.Label(12, c.TextLight, tr.T("native.outage.noTarget", "count", devices)).Wrapped(3).Layout)
		}
		if o.Others > 0 {
			lines = append(lines, th.Label(12, c.TextLight, tr.T("native.outage.notSeen", "count", o.Others)).Wrapped(3).Layout)
		}
	}
	if len(same) > 0 {
		var called []string
		for _, a := range same {
			called = append(called, u.deviceName(a))
		}
		lines = append(lines, th.Label(12, c.Text, tr.T("native.outage.same", "count", len(same), "names", strings.Join(called, ", "))).Wrapped(3).Layout)
	}
	if v.open && len(names) > 0 {
		lines = append(lines, th.Label(12, c.Text, u.someOf(names, 200)).Wrapped(40).Layout)
	}
	tint := c.Warn
	if len(adds)+len(same) == 0 {
		tint = c.Accent
	}
	lines = append(lines, func(gtx C) D {
		var items []func(C) D
		if n := len(adds) + len(same); n > 0 {
			items = append(items, th.Button(&v.add, kit.Secondary, tr.T("native.outage.add", "count", n)).WithIcon("plus").Smaller().Off(!v.now()).Layout)
		}
		if len(names) > 0 {
			items = append(items, th.Button(&v.which, kit.Ghost, which).Smaller().Layout)
		}
		return layout.Inset{Top: 3}.Layout(gtx, func(gtx C) D { return kit.Flow(gtx, 6, append(items, onMap)...) })
	})
	return func(gtx C) D {
		return u.tinted(gtx, tint, func(gtx C) D { return u.rows(gtx, 4, append(lines, unsure...)...) })
	}
}

// outageSays is what the foot of the form adds: whose alerts are withheld besides those of the
// devices worked on.
func (u *ui) outageSays(f *maintenanceForm) string {
	v := &f.cost
	if v.got == nil {
		return ""
	}
	var near []string
	for _, n := range v.got.Near {
		if !slices.Contains(v.chosen, n.Address) && !slices.Contains(v.with, n.Address) {
			near = append(near, u.maintained(maintenance.Device{Address: n.Address, Name: n.Name}))
		}
	}
	if len(near) == 0 {
		return ""
	}
	switch len(near) {
	case 1:
		return u.tr.T("native.outage.near", "name", near[0])
	case 2:
		return u.tr.T("native.outage.nearTwo", "name", near[0], "other", near[1])
	}
	return u.tr.T("native.outage.nearMany", "count", len(near))
}

// --- On the map ---

// outageOnMap shows the devices of the form and what stops with them on the map. The form
// waits, and is there again as soon as that is no longer what the map shows.
func (u *ui) outageOnMap(f *maintenanceForm) {
	u.maint.form, u.maint.waits = nil, f
	u.network.topo.toFall = slices.Clone(f.cost.chosen)
	u.toTopology()
}

// maintenanceBack has the form that waits come back.
func (u *ui) maintenanceBack() {
	p := &u.network.topo
	f := u.maint.waits
	if f == nil || u.maint.form != nil || u.mapShown() && len(p.toFall)+len(p.falls) > 0 {
		return
	}
	p.toFall = nil
	f.cost.asked = nil // the map may have been read meanwhile
	u.maint.form, u.maint.waits = f, nil
}

// fallAsked shows what stops with the devices asked about, on a map that has them.
func (u *ui) fallAsked(now time.Time) {
	p := &u.network.topo
	if len(p.toFall) == 0 || !p.adopted || p.all == nil || p.stale || p.fresh {
		return
	}
	on := func(m *netMap) (n int) {
		devices := p.devicesOf(m)
		for _, a := range p.toFall {
			if slices.Contains(devices, a) {
				n++
			}
		}
		return n
	}
	if root := p.lineage(p.shown())[0]; on(root) < len(p.toFall) {
		best := root
		for i := range p.doc.Maps {
			if m := p.doc.Maps[i]; m.Part == nil && on(m) > on(best) {
				best = m
			}
		}
		if best != root {
			u.jump(best, "")
			return // once it is drawn
		}
	}
	var ids []string
	for id, asked := range p.asked {
		if slices.ContainsFunc(asked, func(a string) bool { return slices.Contains(p.toFall, a) }) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	if len(ids) == 0 || p.shown().Plan != nil {
		u.m.tell(message{key: "native.outage.noMap", args: []any{"count", len(p.toFall)}}, kit.StateWarn)
		p.toFall = nil
		return
	}
	if m := p.nearestWith(ids...); m != p.shown() {
		u.jump(m, "")
		return
	}
	p.toFall, p.only = nil, nil
	p.fell(ids...)
	all := slices.Clone(ids)
	for id := range p.cut {
		all = append(all, id)
	}
	p.flyToDevices(now, all)
}
