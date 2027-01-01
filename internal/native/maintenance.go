package native

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
)

// The maintenances are in the Events tab (design/maintenance.md): what is in progress over
// the journal, and all of them in its place. Wherever a device is listed, a wrench says that
// it is in one.

// maintenanceSource is what keeps them: the supervision this window has, or its server's.
type maintenanceSource interface {
	Maintenances(f maintenance.Filter) (maintenance.Page, error)
	SaveMaintenance(w maintenance.Window) (maintenance.Window, error)
	EndMaintenance(number int64) error
	ExtendMaintenance(number int64, until time.Time) error
	DeleteMaintenance(number int64) error
	Outage(ctx context.Context, addresses []string) (app.Outage, error)
}

const maintenanceIcon = "wrench"

// maintenancePage is what the window knows of them.
type maintenancePage struct {
	// of is the server they are of, "" for this computer.
	of string
	// known says that they were read, and earlier that the server is of a version that has
	// none.
	known, earlier bool
	stale, asking  bool
	asked          time.Time
	page           maintenance.Page
	limit          int // how many of those that are over are read
	rev            int
	// until says until when each device is in one, by its address.
	until map[string]inMaintenance

	toAll, banner, extend, end widget.Clickable
	bannerTip                  kit.Tip
	marks                      map[string]*kit.Tip

	all  *maintenanceList
	form *maintenanceForm
	// waits is the form put aside while the map shows what stops with its devices.
	waits  *maintenanceForm
	longer *maintenanceLonger
	remove *maintenanceRemoval
}

// inMaintenance is until when a device is in one, and whether it is no more than cut off.
type inMaintenance struct {
	until time.Time
	cut   bool
}

// maintenanceRemoval asks before one is deleted.
type maintenanceRemoval struct {
	of      maintenance.Window
	dlg     kit.Dialog
	yes, no widget.Clickable
}

// again has them read as soon as it can be.
func (p *maintenancePage) again() { p.stale, p.asked = true, time.Time{} }

// maintenanceFollow reads them again once one began, ended or was changed, by whomever.
// Whatever is shown says which devices are in one, so they are read out of the Events tab
// too.
func (u *ui) maintenanceFollow(gtx C) {
	p := &u.maint
	if of := u.team.now.Address; p.marks == nil || p.of != of {
		*p = maintenancePage{of: of, stale: true, limit: maintenancesRead, until: map[string]inMaintenance{}, marks: map[string]*kit.Tip{}}
	}
	if !p.stale || p.asking || p.earlier || u.away() {
		return
	}
	if wait := eventsPause - gtx.Now.Sub(p.asked); wait > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		return
	}
	p.stale, p.asking, p.asked = false, true, gtx.Now
	f := maintenance.Filter{Limit: p.limit}
	var shown maintenanceKey
	var held events.Filter
	if l := p.all; l != nil && l.shown.window > 0 {
		shown = l.shown
		if r := l.of(p, shown); r.run != nil {
			held = heldBy(r.run, maintenanceAlerts)
			if !r.run.Over {
				f.Left = r.run.Window
			}
		}
	}
	src, of := maintenanceSource(u.app), p.of
	journal := eventsSource(u.app)
	go func() {
		page, err := src.Maintenances(f)
		var alerts events.Page
		if err == nil && held.Maintenance > 0 {
			alerts, _ = journal.EventsQuery(held) // the rest is shown without them
		}
		u.m.post(func() {
			if p.of != of {
				return
			}
			p.asking = false
			if p.earlier = team.Earlier.Is(err); p.earlier {
				return
			}
			if err != nil {
				if p.all != nil {
					u.failed(err)
				}
				return
			}
			p.take(page)
			if l := p.all; l != nil && l.shown == shown {
				l.alerts = alerts
			}
		})
	}()
}

func (p *maintenancePage) take(page maintenance.Page) {
	p.page, p.known = page, true
	p.rev++
	p.until = map[string]inMaintenance{}
	for _, r := range page.Now {
		for _, d := range r.Devices {
			// One that is worked on is said to be so, whatever else cuts it off.
			in, cut := p.until[d.Address], d.Why == maintenance.Cut
			if in.until.IsZero() || in.cut && !cut || in.cut == cut && r.End.After(in.until) {
				p.until[d.Address] = inMaintenance{r.End, cut}
			}
		}
	}
}

// toMaintenances does something to them away from the window, then reads them again: then is
// what is left to do once it is known how it went.
func (u *ui) toMaintenances(do func(maintenanceSource) error, then func(error)) {
	p := &u.maint
	src, of := maintenanceSource(u.app), p.of
	go func() {
		err := do(src)
		u.m.post(func() {
			if p.of != of {
				return
			}
			p.again()
			if then != nil {
				then(err)
			} else if err != nil {
				u.failed(err)
			}
		})
	}()
}

// canMaintain says that whoever is here may plan one now.
func (u *ui) canMaintain() bool {
	return u.may(accounts.Operator) && !u.away() && u.maint.known && !u.maint.earlier
}

// --- What is said of them ---

// maintained is what a device of one is called: as it is now, or as it was when it was a
// target.
func (u *ui) maintained(d maintenance.Device) string {
	name := u.deviceName(d.Address)
	if name == d.Address && d.Name != "" { // and it is not masked
		return d.Name
	}
	return name
}

// maintainedAll names the first devices of one, and says how many others there are.
func (u *ui) maintainedAll(list []maintenance.Device, others, most int) string {
	names := make([]string, 0, most)
	// Those that are worked on before those that are cut off.
	list = slices.SortedStableFunc(slices.Values(list), func(a, b maintenance.Device) int { return strings.Compare(a.Why, b.Why) })
	for _, d := range list[:min(most, len(list))] {
		names = append(names, u.maintained(d))
	}
	said := strings.Join(names, ", ")
	if more := len(list) + others - len(names); more > 0 {
		said = u.tr.T("native.maint.andMore", "names", said, "count", more)
	}
	return said
}

// clockTime is a time as somebody says it: the hour today, else the day of the week with it.
func (u *ui) clockTime(t, now time.Time) string {
	if t, now = t.Local(), now.Local(); t.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return t.Format("15:04")
	}
	return u.weekDay(t, now) + " " + t.Format("15:04")
}

// weekDay is a day with its name, and its year when it is far enough to be mistaken.
func (u *ui) weekDay(t, now time.Time) string {
	format := "02/01"
	if away := t.Sub(now); away > 180*24*time.Hour || away < -180*24*time.Hour {
		format = "02/01/2006"
	}
	return u.dayName((int(t.Weekday())+6)%7+1) + " " + t.Format(format)
}

// dayName is a day of the week, 1 for Monday.
func (u *ui) dayName(day int) string {
	names := strings.Fields(u.tr.T("native.simpilot.weekdays"))
	if day < 1 || day > len(names) {
		return ""
	}
	return names[day-1]
}

// spanTime is from when to when.
func (u *ui) spanTime(s maintenance.Span, now time.Time) string {
	from, to := s.From.Local(), s.To.Local()
	if from.Format(time.DateOnly) == to.Format(time.DateOnly) || to.Sub(from) < 12*time.Hour {
		return u.weekDay(from, now) + " " + from.Format("15:04") + " – " + to.Format("15:04")
	}
	return u.weekDay(from, now) + " " + from.Format("15:04") + " – " + u.weekDay(to, now) + " " + to.Format("15:04")
}

// againText is how one comes again, in a word or two.
func (u *ui) againText(w maintenance.Window) string {
	tr := u.tr
	switch w.Again {
	case maintenance.Daily:
		return tr.T("native.maint.daily")
	case maintenance.Weekly:
		names := make([]string, len(w.Days))
		for i, d := range w.Days {
			names[i] = u.dayName(d)
		}
		return tr.T("native.maint.weeklyOn", "days", strings.Join(names, ", "))
	case maintenance.Monthly:
		if w.Last {
			return tr.T("native.maint.monthlyLast")
		}
		return tr.T("native.maint.monthlyOn", "day", strconv.Itoa(w.Start.In(zoneOf(w.Zone)).Day()))
	}
	return tr.T("native.maint.once")
}

// zoneOf is the zone the hours of one are of, this computer's when it is not known.
func zoneOf(name string) *time.Location {
	if z, err := time.LoadLocation(name); name != "" && err == nil {
		return z
	}
	return time.Local
}

// maintenanceReason is why, as drawn.
func (u *ui) maintenanceReason(s string) string { return u.anon.shownText(s) }

// heldBy are the alerts one kept from being sent, the newest first.
func heldBy(r *maintenance.Run, most int) events.Filter {
	// A time with its fraction of a second is written before the second it is in.
	return events.Filter{Maintenance: r.Window, From: r.Start.Add(-time.Second).UTC().Format(time.RFC3339), To: r.End.UTC().Format(time.RFC3339), Limit: most}
}

// --- What is drawn elsewhere ---

// wrenchTag is a wrench in a small box, with a word or none.
func (u *ui) wrenchTag(gtx C, word string) D {
	c := u.th.C
	tint := kit.Mix(c.Accent, c.Card, 0.16)
	gtx.Constraints.Min = image.Point{}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 5, Right: 5, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return icon.Layout(gtx, maintenanceIcon, 12, c.Accent) }),
			only(word != "", layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 4}.Layout(gtx, u.th.Label(11, c.OnTint(c.Accent, tint), word).Medium().Layout)
			})))
	})
	call := m.Stop()
	kit.Fill(gtx, tint, image.Rectangle{Max: dims.Size}, gtx.Dp(4))
	call.Add(gtx.Ops)
	return dims
}

// maintenanceMark is the wrench beside a device that is in one, with until when under the
// pointer. where is the list it is in: each has its own.
func (u *ui) maintenanceMark(gtx C, where, address string) D {
	p := &u.maint
	in, is := p.until[address]
	if !is {
		return D{}
	}
	said := "native.maint.inUntil"
	if in.cut {
		said = "native.outage.cutUntil"
	}
	key := where + " " + address
	if p.marks[key] == nil {
		p.marks[key] = &kit.Tip{}
	}
	gtx.Constraints.Min = image.Point{}
	return layout.Inset{Left: 7}.Layout(gtx, func(gtx C) D {
		return u.th.Tip(p.marks[key], u.tr.T(said, "time", u.clockTime(in.until, gtx.Now))).Layout(gtx,
			func(gtx C) D { return u.wrenchTag(gtx, "") })
	})
}

// maintenanceBanner is what is in progress, over the journal: which devices, until when and
// why, or how many of them.
func (u *ui) maintenanceBanner(gtx C) D {
	p := &u.maint
	th, tr := u.th, u.tr
	c := th.C
	now := p.page.Now
	first := now[0]
	who := u.maintainedAll(first.Devices, first.Others, 3)
	what := tr.T("native.maint.until.why", "time", u.clockTime(first.End, gtx.Now), "why", u.maintenanceReason(first.Reason))
	if len(now) > 1 {
		who = tr.T("native.maint.several", "count", len(now))
		what = tr.T("native.maint.firstOver", "time", u.clockTime(first.End, gtx.Now), "why", u.maintenanceReason(first.Reason))
	}
	may := u.canMaintain() && len(now) == 1 && first.Others == 0
	return u.tinted(gtx, c.Accent, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				return p.banner.Layout(gtx, func(gtx C) D {
					return th.Tip(&p.bannerTip, tr.T("native.maint.open")).Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return icon.Layout(gtx, maintenanceIcon, 14, c.Accent) }),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Max.X = gtx.Constraints.Max.X * 3 / 5
								return th.Label(13, c.Text, who).Bold().Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Flexed(1, th.Label(13, c.TextLight, what).Layout))
					})
				})
			}),
			only(may, layout.Rigid(th.Button(&p.extend, kit.Tertiary, tr.T("native.maint.extend")).Smaller().Layout)),
			only(may, layout.Rigid(layout.Spacer{Width: 6}.Layout)),
			only(may, layout.Rigid(th.Button(&p.end, kit.Tertiary, tr.T("native.maint.end")).Smaller().Layout)))
	})
}

// notSentTag says that a rule would have sent an event, had its device not been in one.
func (u *ui) notSentTag(gtx C, t *kit.Tip, e events.Event) D {
	if !e.Withheld {
		return D{}
	}
	return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return u.th.Tip(t, u.tr.T("native.maint.notSentWhy")).Layout(gtx,
			func(gtx C) D { return u.wrenchTag(gtx, u.tr.T("native.maint.notSent")) })
	})
}

// --- What is pressed ---

// modal says that a dialog of theirs is over the window.
func (p *maintenancePage) modal() bool { return p.form != nil || p.longer != nil || p.remove != nil }

func (p *maintenancePage) escape() {
	switch {
	case p.remove != nil:
		p.remove = nil
	case p.longer != nil:
		p.longer = nil
	case p.form != nil && !p.form.busy:
		p.form = nil
	}
}

// maintenanceUpdate reads what was pressed of them in the Events tab.
func (u *ui) maintenanceUpdate(gtx C) {
	p := &u.maint
	if p.toAll.Clicked(gtx) {
		u.allMaintenances()
	}
	if len(p.page.Now) > 0 || p.all != nil {
		u.targetsNow(gtx) // which names them
	}
	if len(p.page.Now) > 0 {
		first := p.page.Now[0]
		switch {
		case p.banner.Clicked(gtx):
			u.allMaintenances()
			if len(p.page.Now) == 1 {
				u.showMaintenance(maintenanceRun(first))
			}
		case p.extend.Clicked(gtx):
			u.extendMaintenance(first)
		case p.end.Clicked(gtx):
			u.endMaintenance(first.Window)
		}
	}
	u.maintenanceListUpdate(gtx)
}

func (u *ui) endMaintenance(number int64) {
	u.toMaintenances(func(s maintenanceSource) error { return s.EndMaintenance(number) }, func(err error) {
		if err != nil {
			u.failed(err)
			return
		}
		u.m.tell(message{key: "native.maint.ended"}, kit.StateGood)
	})
}

// maintenanceOverlay draws their dialogs. It is the shell that does: they are asked for from
// the targets, the Monitoring page and the map as well.
func (u *ui) maintenanceOverlay(gtx C) {
	p := &u.maint
	th, tr := u.th, u.tr
	if l := p.all; l != nil && l.menu.IsOpen() {
		th.Menu(&l.menu, u.maintenanceItems()).Layout(gtx)
	}
	u.maintenanceBack()
	if p.form != nil {
		u.maintenanceFormUpdate(gtx)
	}
	if p.form != nil {
		u.maintenanceFormView(gtx)
	}
	if p.longer != nil {
		u.maintenanceLongerView(gtx)
	}
	r := p.remove
	if r == nil {
		return
	}
	switch {
	case r.dlg.Dismissed(gtx) || r.no.Clicked(gtx):
		p.remove = nil
		return
	case r.yes.Clicked(gtx):
		p.remove = nil
		number := r.of.Number
		u.toMaintenances(func(s maintenanceSource) error { return s.DeleteMaintenance(number) }, nil)
		return
	}
	th.Dialog(&r.dlg, tr.T("native.maint.removeTitle")).WithIcon("trash-2").Wide(480).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(13, th.C.Text, tr.T("native.maint.removeAsk", "why", u.maintenanceReason(r.of.Reason))).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return u.dialogButtons(gtx, th.Button(&r.no, kit.Secondary, tr.T("common.cancel")), th.Button(&r.yes, kit.Danger, tr.T("common.delete")))
		})
}
