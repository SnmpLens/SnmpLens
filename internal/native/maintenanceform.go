package native

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/maintenance"
)

// maintenanceSpans are how long one that begins now may be with one press, and what one in
// progress is made longer by.
var maintenanceSpans = []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour}

// moment is a day and an hour somebody types.
type moment struct{ day, hour widget.Editor }

func (m *moment) set(t time.Time) {
	m.day.SetText(t.Format(dayWritten))
	m.hour.SetText(t.Format(hourWritten))
}

const dayWritten, hourWritten = "02/01/2006", "15:04"

// dayIn reads a day, as the journal writes one or as ISO 8601 does.
func dayIn(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2/1/2006", "2/1/06", "2.1.2006", "2006-1-2"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// hourIn reads an hour.
func hourIn(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"15:04", "15h04", "15h", "15"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// in is the moment, on the clocks of a zone, or what is not one.
func (m *moment) in(z *time.Location) (time.Time, *message) {
	day, ok := dayIn(m.day.Text())
	if !ok {
		return time.Time{}, &message{key: "native.maint.notADay", args: []any{"text", m.day.Text()}}
	}
	return m.on(time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, z))
}

// on is its hour, on the day of another moment.
func (m *moment) on(day time.Time) (time.Time, *message) {
	hour, ok := hourIn(m.hour.Text())
	if !ok {
		return time.Time{}, &message{key: "native.maint.notAnHour", args: []any{"text", m.hour.Text()}}
	}
	return time.Date(day.Year(), day.Month(), day.Day(), hour.Hour(), hour.Minute(), 0, 0, day.Location()), nil
}

// span is how long it is to be: one of those offered, or until a moment.
type spanChoice struct {
	chips [5]widget.Clickable
	at    int
	until moment
}

// update reads the chips. from is what they are counted from.
func (s *spanChoice) update(gtx C, from time.Time) {
	for i := range s.chips {
		if !s.chips[i].Clicked(gtx) {
			continue
		}
		if i == len(maintenanceSpans) && s.at != i {
			s.until.set(from.Add(maintenanceSpans[s.at]).Local())
			gtx.Execute(key.FocusCmd{Tag: &s.until.hour})
		}
		s.at = i
	}
}

func (s *spanChoice) end(from time.Time) (time.Time, *message) {
	if s.at < len(maintenanceSpans) {
		return from.Add(maintenanceSpans[s.at]), nil
	}
	return s.until.in(time.Local)
}

// maintenanceForm is the dialog that plans one, or changes one.
type maintenanceForm struct {
	was maintenance.Window // Number 0 for a new one
	// begun is one that is in progress and has no other time: its hours are what they are.
	begun bool
	// going is one in progress that comes again: what is changed is for the next times.
	going bool

	dlg    kit.Dialog
	list   widget.List
	of     devicePick
	reason widget.Editor
	when   kit.Choice
	span   spanChoice

	from, to moment
	// toMoved says that somebody wrote the day it ends: until then it is the one that
	// follows from its hours.
	toMoved bool
	toWas   string
	again   kit.Select
	days    [7]widget.Clickable
	on      [7]bool
	last    kit.Choice
	zone    string

	cost outageView

	save, no    widget.Clickable
	begunTyping bool
	busy        bool
	problem     string
}

// pickedDevices is how many devices are chips one by one: past it they are one chip.
const pickedDevices = 12

// planMaintenance opens the form on some devices, or on none. later has it be for later.
func (u *ui) planMaintenance(later bool, addresses ...string) {
	var list []maintenance.Device
	for _, a := range addresses {
		list = append(list, maintenance.Device{Address: a})
	}
	f := u.newMaintenanceForm(maintenance.Window{Devices: list, Zone: maintenance.LocalZone()})
	if later {
		f.when.Selected = 1
	}
}

// changeMaintenance opens it on one that is planned, or in progress.
func (u *ui) changeMaintenance(w maintenance.Window) {
	f := u.newMaintenanceForm(w)
	for _, r := range u.maint.page.Now {
		if r.Window == w.Number {
			f.begun, f.going = w.Again == maintenance.Once, w.Again != maintenance.Once
		}
	}
}

// againMaintenance opens it on the like of one, to be planned as another.
func (u *ui) againMaintenance(r maintenanceRow) {
	w := maintenance.Window{Zone: maintenance.LocalZone()}
	if of := u.maint.windowOf(r); of != nil {
		w = of.Window
	} else if r.run != nil {
		w.Reason, w.Devices, w.Start, w.End = r.run.Reason, r.run.Devices, r.run.Start, r.run.Planned
	}
	w.Number, w.Rev, w.Off, w.By, w.MadeAt = 0, 0, false, "", time.Time{}
	if w.Again == maintenance.Once {
		w.Start, w.End = onTheNext(w.Start, w.End, time.Now())
	}
	u.newMaintenanceForm(w).when.Selected = 1
}

// onTheNext gives the hours of one that is over on the first day they are to come.
func onTheNext(from, to, now time.Time) (time.Time, time.Time) {
	from, to = from.Local(), to.Local()
	days := 0
	for !from.AddDate(0, 0, days).After(now) {
		days++
	}
	return from.AddDate(0, 0, days), to.AddDate(0, 0, days)
}

func (u *ui) newMaintenanceForm(w maintenance.Window) *maintenanceForm {
	u.known.book, u.known.bookAt = u.app.Targets(), time.Now() // which names them
	f := &maintenanceForm{was: w, zone: w.Zone}
	f.list.Axis = layout.Vertical
	f.span.at = 1
	for _, ed := range []*widget.Editor{&f.reason, &f.from.day, &f.from.hour, &f.to.day, &f.to.hour, &f.span.until.day, &f.span.until.hour} {
		ed.SingleLine = true
	}
	f.reason.SetText(w.Reason)
	worked := maintenance.Worked(w.Devices)
	for _, d := range w.Devices {
		if d.Why == maintenance.Cut {
			f.cost.with = append(f.cost.with, d.Address)
		}
	}
	if len(worked) > pickedDevices {
		f.of.chosen = []deviceSet{{name: u.tr.T("native.maint.chosen"), devices: worked}}
	} else {
		for _, d := range w.Devices {
			if d.Why == maintenance.Cut {
				continue
			}
			f.of.chosen = append(f.of.chosen, deviceSet{key: "device " + d.Address, name: u.maintained(d), devices: []string{d.Address}, alone: true})
		}
	}
	z := zoneOf(w.Zone)
	from, to := w.Start.In(z), w.End.In(z)
	if w.Start.IsZero() {
		now := time.Now()
		from, _ = onTheNext(time.Date(now.Year(), now.Month(), now.Day(), 22, 0, 0, 0, time.Local), now, now)
		to = from.Add(time.Hour)
	} else {
		f.when.Selected, f.toMoved = 1, w.Again == maintenance.Once
	}
	f.from.set(from)
	f.to.set(to)
	f.toWas = f.to.day.Text()
	f.again.Selected = max(0, slices.Index(maintenance.Agains, w.Again))
	for _, d := range w.Days {
		f.on[d-1] = true
	}
	if w.Last {
		f.last.Selected = 1
	}
	u.maint.form = f
	return f
}

// window is what the form says, and what is not right in it. now is when it is read.
func (f *maintenanceForm) window(now time.Time) (maintenance.Window, *message) {
	w := f.was
	w.Reason, w.Devices = strings.TrimSpace(f.reason.Text()), nil
	for _, a := range f.of.devices() {
		d := maintenance.Device{Address: a}
		if i := slices.IndexFunc(f.was.Devices, func(o maintenance.Device) bool { return o.Address == a }); i >= 0 {
			d = f.was.Devices[i]
		}
		d.Why = "" // it was chosen, whatever it was there for
		w.Devices = append(w.Devices, d)
	}
	w.Devices = append(w.Devices, f.cost.devices(f.was.Devices)...)
	var wrong *message
	switch {
	case f.begun:
	case f.when.Selected == 0:
		w.Again, w.Days, w.Last, w.Start = maintenance.Once, nil, false, now
		w.End, wrong = f.span.end(now)
	default:
		z := zoneOf(f.zone)
		w.Zone, w.Again = f.zone, maintenance.Agains[f.again.Selected]
		if w.Start, wrong = f.from.in(z); wrong != nil {
			return w, wrong
		}
		if w.Again == maintenance.Once {
			w.End, wrong = f.to.in(z)
		} else {
			w.End, wrong = f.to.on(w.Start)
			if wrong == nil && !w.End.After(w.Start) {
				w.End = w.End.AddDate(0, 0, 1) // until the next day
			}
		}
		if wrong != nil {
			return w, wrong
		}
		w.Days, w.Last = nil, f.last.Selected == 1
		for i, on := range f.on {
			if on {
				w.Days = append(w.Days, i+1)
			}
		}
	}
	return w, wrong
}

// firstOf is the next time of a window, from a moment.
func firstOf(w maintenance.Window, now time.Time) (maintenance.Span, bool) {
	if w.Again == maintenance.Once {
		return maintenance.Span{From: w.Start, To: w.End}, true
	}
	return w.Next(now)
}

func (u *ui) maintenanceFormUpdate(gtx C) {
	p := &u.maint
	f := p.form
	u.targetsNow(gtx)
	u.watchPlaces(gtx)
	u.outageUpdate(gtx, f)
	if !f.begunTyping {
		f.begunTyping = true
		gtx.Execute(key.FocusCmd{Tag: &f.reason})
	}
	if !f.busy && (f.dlg.Dismissed(gtx) || f.no.Clicked(gtx)) {
		p.form = nil
		return
	}
	f.when.Update(gtx)
	f.last.Update(gtx)
	f.span.update(gtx, gtx.Now)
	if f.again.Update(gtx, len(maintenance.Agains)) && maintenance.Agains[f.again.Selected] == maintenance.Weekly && f.on == [7]bool{} {
		if day, ok := dayIn(f.from.day.Text()); ok {
			f.on[(int(day.Weekday())+6)%7] = true
		}
	}
	for i := range f.days {
		if f.days[i].Clicked(gtx) {
			f.on[i] = !f.on[i]
		}
	}
	// The day it ends follows the one it begins until somebody writes one.
	f.toMoved = f.toMoved || f.to.day.Text() != f.toWas
	if from, ok := dayIn(f.from.day.Text()); ok && !f.toMoved {
		begins, one := hourIn(f.from.hour.Text())
		ends, two := hourIn(f.to.hour.Text())
		if one && two && !ends.After(begins) {
			from = from.AddDate(0, 0, 1)
		}
		if s := from.Format(dayWritten); one && two && f.to.day.Text() != s {
			f.to.day.SetText(s)
			f.toWas = s
		}
	}
	if !f.save.Clicked(gtx) || f.busy {
		return
	}
	w, wrong := f.window(gtx.Now)
	if wrong != nil {
		return
	}
	f.busy, f.problem = true, ""
	src, of := maintenanceSource(u.app), p.of
	go func() {
		w, err := src.SaveMaintenance(w)
		u.m.post(func() {
			f.busy = false
			if p.of != of {
				return
			}
			p.again()
			if err != nil {
				f.problem = u.maintenanceWrong(err)
				return
			}
			if p.form == f {
				p.form = nil
			}
			u.maintenanceKept(w, f)
		})
	}()
}

// maintenanceKept says what was planned, and shows it when the list is what is shown.
func (u *ui) maintenanceKept(w maintenance.Window, f *maintenanceForm) {
	now := time.Now()
	switch s, comes := firstOf(w, now); {
	case f.begun:
	case comes && s.From.After(now):
		u.m.tell(message{key: "native.maint.done.planned", args: []any{"time", u.spanTime(s, now)}}, kit.StateGood)
	default:
		u.m.tell(message{key: "native.maint.done.now", args: []any{"time", u.clockTime(w.End, now)}}, kit.StateGood)
	}
	if l := u.maint.all; l != nil && f.was.Number == 0 {
		k := maintenanceKey{window: w.Number}
		if !w.Start.After(now) && w.Again == maintenance.Once {
			k.began = w.Start.Unix()
		}
		u.showMaintenance(k)
	}
}

// maintenanceWrong is why one was not kept, with what to do about it when somebody else
// changed it meanwhile.
func (u *ui) maintenanceWrong(err error) string {
	var c interface{ ErrorCode() string }
	if errors.As(err, &c) && c.ErrorCode() == engine.ErrOvertaken.ErrorCode() {
		return u.tr.T("native.maint.overtaken")
	}
	return u.reason(err)
}

// maintenanceHours is when one is, in a sentence or two. soon is one that begins as soon as it
// is planned.
func (u *ui) maintenanceHours(w maintenance.Window, soon bool, now time.Time) []string {
	tr := u.tr
	z := zoneOf(w.Zone)
	begins, ends := w.Start.In(z), w.End.In(z)
	if w.Again == maintenance.Once {
		if soon {
			return []string{tr.T("native.maint.says.now", "time", u.clockTime(w.End, now))}
		}
		return []string{tr.T("native.maint.says.once", "time", u.spanTime(maintenance.Span{From: begins, To: ends}, now), "lasting", lengthShort(w.End.Sub(w.Start)))}
	}
	to := ends.Format(hourWritten)
	if begins.Day() != ends.Day() {
		to = tr.T("native.maint.says.nextDay", "time", to)
	}
	said := []string{tr.T("native.maint.says.again", "again", u.againText(w), "from", begins.Format(hourWritten), "to", to)}
	if s, ok := w.Next(now); ok {
		said = append(said, tr.T("native.maint.says.first", "time", u.weekDay(s.From.In(z), now)))
	}
	if day := begins.Day(); w.Again == maintenance.Monthly && !w.Last && day > 28 {
		said = append(said, tr.T("native.maint.says.skips", "day", strconv.Itoa(day)))
	}
	return said
}

// maintenanceSays is what the form comes to.
func (u *ui) maintenanceSays(f *maintenanceForm, w maintenance.Window, now time.Time) string {
	tr := u.tr
	if f.begun {
		return tr.T("native.maint.says.begun")
	}
	said := u.maintenanceHours(w, f.when.Selected == 0, now)
	if f.when.Selected == 1 && f.zone != "" && f.zone != maintenance.LocalZone() {
		said = append(said, tr.T("native.maint.says.zone", "zone", f.zone))
	}
	if f.going {
		said = append(said, tr.T("native.maint.says.nextOnes"))
	} else {
		said = append(said, tr.T("native.maint.says.meanwhile"))
	}
	if near := u.outageSays(f); near != "" {
		said = append(said, near)
	}
	return strings.Join(said, " ")
}

func (u *ui) momentView(m *moment, day, hour string, withDay bool) layout.Widget {
	th := u.th
	return func(gtx C) D {
		_, okDay := dayIn(m.day.Text())
		_, okHour := hourIn(m.hour.Text())
		return layout.Flex{Alignment: layout.End}.Layout(gtx,
			only(withDay, layout.Rigid(u.fld(day, th.Field(&m.day, "31/12/2026").Wide(120).Wrong(!okDay).Layout, ""))),
			only(withDay, layout.Rigid(layout.Spacer{Width: 8}.Layout)),
			layout.Rigid(u.fld(hour, th.Field(&m.hour, "23:00").Wide(80).Wrong(!okHour).Layout, "")))
	}
}

func (u *ui) maintenanceFormView(gtx C) {
	f := u.maint.form
	th, tr := u.th, u.tr
	c := th.C
	w, wrong := f.window(gtx.Now)
	if wrong == nil {
		if checked, err := w.Check(); err != nil && w.Reason != "" && len(w.Devices) > 0 {
			wrong = &message{text: u.reason(err)}
		} else if err == nil {
			w = checked
		}
	}
	later := f.when.Selected == 1
	rows := []layout.Widget{
		u.fld(tr.T("native.maint.devices"), func(gtx C) D {
			of := []layout.Widget{func(gtx C) D { return u.devicePickView(gtx, &f.of, nil) }}
			if len(f.cost.with) > 0 {
				of = append(of, func(gtx C) D { return u.withView(gtx, &f.cost) })
			}
			if said := u.outageView(f, gtx.Now); said != nil {
				of = append(of, said)
			}
			return u.rows(gtx, 10, of...)
		}, ""),
		u.fld(tr.T("native.maint.reason"), th.Field(&f.reason, tr.T("native.maint.reasonHint")).Layout, ""),
	}
	var when []layout.Widget
	if f.was.Number == 0 && !f.going {
		when = append(when, th.Segmented(&f.when, tr.T("native.maint.now"), tr.T("native.maint.later")).Layout)
	}
	switch {
	case f.begun:
	case !later:
		when = append(when, func(gtx C) D { return u.spanView(gtx, &f.span, "") })
	default:
		again := maintenance.Agains[f.again.Selected]
		once := again == maintenance.Once
		when = append(when, func(gtx C) D {
			return kit.Flow(gtx, 14,
				func(gtx C) D {
					return u.momentView(&f.from, tr.T("native.maint.fromDay"), tr.T("native.maint.fromHour"), true)(gtx)
				},
				func(gtx C) D {
					return u.momentView(&f.to, tr.T("native.maint.toDay"), tr.T("native.maint.toHour"), once)(gtx)
				},
				func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(170))
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return u.fld(tr.T("native.maint.again"), th.Select(&f.again, tr.T("native.maint.once"), tr.T("native.maint.daily"), tr.T("native.maint.weekly"), tr.T("native.maint.monthly")).Layout, "")(gtx)
				})
		})
		switch again {
		case maintenance.Weekly:
			when = append(when, func(gtx C) D {
				var items []func(C) D
				for i := range f.days {
					items = append(items, th.Chip(&f.days[i], u.dayName(i+1)).On(f.on[i]).Layout)
				}
				return kit.Flow(gtx, 6, items...)
			})
		case maintenance.Monthly:
			day := "?"
			if t, ok := dayIn(f.from.day.Text()); ok {
				day = strconv.Itoa(t.Day())
			}
			when = append(when, th.Segmented(&f.last, tr.T("native.maint.theDay", "day", day), tr.T("native.maint.lastDay")).Layout)
		}
	}
	if len(when) > 0 {
		rows = append(rows, u.fld(tr.T("native.maint.when"), func(gtx C) D { return u.rows(gtx, 12, when...) }, ""))
	}
	said, tint := "", c.Accent
	if wrong != nil {
		said, tint = u.say(*wrong), c.Warn
	} else {
		said = u.maintenanceSays(f, w, gtx.Now)
	}
	if f.problem != "" {
		said, tint = f.problem, c.Bad
	}
	rows = append(rows, func(gtx C) D { return u.tinted(gtx, tint, th.Label(12, c.Text, said).Wrapped(8).Layout) })
	title, does := tr.T("native.maint.put"), tr.T("native.maint.put")
	switch {
	case f.was.Number > 0:
		title, does = tr.T("native.maint.changeTitle"), tr.T("common.save")
	case later:
		title, does = tr.T("native.maint.planTitle"), tr.T("native.maint.plan")
	}
	if f.busy {
		does = tr.T("common.working")
	}
	off := f.busy || wrong != nil || w.Reason == "" || len(w.Devices) == 0
	th.Dialog(&f.dlg, title).WithIcon(maintenanceIcon).Wide(620).Fitted().Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &f.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D { return u.rows(gtx, 15, rows...) })
			})
		},
		func(gtx C) D {
			return u.dialogButtons(gtx, th.Button(&f.no, kit.Secondary, tr.T("common.cancel")), th.Button(&f.save, kit.Primary, does).WithIcon(maintenanceIcon).Off(off))
		})
}

// spanView offers how long, and a moment when that is what is chosen. plus goes before each.
func (u *ui) spanView(gtx C, s *spanChoice, plus string) D {
	th, tr := u.th, u.tr
	chips := func(gtx C) D {
		var items []func(C) D
		for i, d := range maintenanceSpans {
			items = append(items, th.Chip(&s.chips[i], plus+lengthShort(d)).On(s.at == i).Layout)
		}
		last := len(maintenanceSpans)
		return kit.Flow(gtx, 6, append(items, th.Chip(&s.chips[last], tr.T("native.maint.until.pick")).On(s.at == last).Layout)...)
	}
	if s.at < len(maintenanceSpans) {
		return chips(gtx)
	}
	return u.rows(gtx, 12, chips, u.momentView(&s.until, tr.T("native.maint.toDay"), tr.T("native.maint.toHour"), true))
}

// maintenanceLonger is the dialog that has one end at another time.
type maintenanceLonger struct {
	of      maintenance.Run
	dlg     kit.Dialog
	span    spanChoice
	yes, no widget.Clickable
	busy    bool
	problem string
}

func (u *ui) extendMaintenance(r maintenance.Run) {
	l := &maintenanceLonger{of: r}
	l.span.at = 1
	l.span.until.day.SingleLine, l.span.until.hour.SingleLine = true, true
	u.maint.longer = l
}

func (u *ui) maintenanceLongerView(gtx C) {
	p := &u.maint
	l := p.longer
	th, tr := u.th, u.tr
	c := th.C
	if l.dlg.Dismissed(gtx) || l.no.Clicked(gtx) {
		p.longer = nil
		return
	}
	l.span.update(gtx, l.of.End)
	until, wrong := l.span.end(l.of.End)
	said, tint := "", c.Accent
	switch {
	case wrong != nil:
		said, tint = u.say(*wrong), c.Warn
	case !until.After(gtx.Now):
		wrong = &message{}
		said, tint = u.reason(maintenance.ErrEnds), c.Warn
	case until.Sub(l.of.Start) > maintenance.Longest:
		wrong = &message{}
		said, tint = u.reason(maintenance.ErrTooLong), c.Warn
	default:
		said = tr.T("native.maint.says.now", "time", u.clockTime(until, gtx.Now))
	}
	if l.problem != "" {
		said, tint = l.problem, c.Bad
	}
	if l.yes.Clicked(gtx) && wrong == nil && !l.busy {
		l.busy, l.problem = true, ""
		number := l.of.Window
		u.toMaintenances(func(s maintenanceSource) error { return s.ExtendMaintenance(number, until) }, func(err error) {
			l.busy = false
			if err != nil {
				l.problem = u.maintenanceWrong(err)
			} else if p.longer == l {
				p.longer = nil
			}
		})
	}
	const wide unit.Dp = 500
	th.Dialog(&l.dlg, tr.T("native.maint.extendTitle")).WithIcon(maintenanceIcon).Wide(wide).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
				return u.rows(gtx, 13,
					th.Label(13, c.TextLight, tr.T("native.maint.endsAt", "why", u.maintenanceReason(l.of.Reason), "time", u.clockTime(l.of.End, gtx.Now))).Wrapped(3).Layout,
					func(gtx C) D { return u.spanView(gtx, &l.span, "+ ") },
					func(gtx C) D { return u.tinted(gtx, tint, th.Label(12, c.Text, said).Wrapped(3).Layout) })
			})
		},
		func(gtx C) D {
			return u.dialogButtons(gtx, th.Button(&l.no, kit.Secondary, tr.T("common.cancel")), th.Button(&l.yes, kit.Primary, tr.T("native.maint.extend")).Off(l.busy || wrong != nil))
		})
}
