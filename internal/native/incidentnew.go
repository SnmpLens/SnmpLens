package native

import (
	"slices"
	"strings"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// incidentForm is the dialog that opens an incident, with the events ticked or none.
type incidentForm struct {
	events []events.Event
	after  int64

	dlg        kit.Dialog
	list       widget.List
	title      widget.Editor
	device     kit.Select
	devices    []string // by address, "" for none
	severity   kit.Select
	assignee   kit.Select
	assignees  []string
	note       widget.Editor
	follows    widget.Bool
	save, no   widget.Clickable
	busy, said bool
	problem    string
	// before is the last one about the same things, 0 for none, and open one that is.
	before, open incidents.Incident
	joins        widget.Clickable
}

// incidentEnd is the dialog that ends one: how it was resolved, or why it is closed.
type incidentEnd struct {
	of      incidents.Incident
	is      string
	dlg     kit.Dialog
	text    widget.Editor
	ack     widget.Bool
	yes, no widget.Clickable
	begun   bool
}

// incidentRemoval asks before one is deleted.
type incidentRemoval struct {
	of      incidents.Incident
	dlg     kit.Dialog
	yes, no widget.Clickable
}

// newIncident opens the form on some events, or on none.
func (u *ui) newIncident(list []events.Event) {
	p := &u.incidents
	f := &incidentForm{events: list}
	f.list.Axis = layout.Vertical
	f.follows.Value = true
	f.title.SingleLine, f.title.Submit = true, true
	// From the newest event this window knows: one of the same kind that comes while the
	// form is filled is among the next ones.
	for _, e := range u.events.items {
		f.after = max(f.after, e.Seq)
	}
	worst := events.SevWarning
	f.devices = []string{""}
	for _, e := range list {
		f.after = max(f.after, e.Seq)
		worst = max(worst, events.ParseSeverity(e.Severity))
		if e.Source != "" && !slices.Contains(f.devices, e.Source) {
			f.devices = append(f.devices, e.Source)
		}
	}
	if len(f.devices) == 2 {
		f.device.Selected = 1
	}
	if book := u.app.Targets(); book != nil {
		for _, t := range book.List {
			if !slices.Contains(f.devices, t.Address) {
				f.devices = append(f.devices, t.Address)
			}
		}
	}
	f.severity.Selected = max(0, slices.Index(eventSeverities, worst.String()))
	f.assignees = append([]string{""}, p.people...)
	if me := u.team.now.Name; me != "" {
		if !slices.Contains(f.assignees, me) {
			f.assignees = append(f.assignees, me)
		}
		f.assignee.Selected = slices.Index(f.assignees, me)
	}
	if len(list) > 0 && !u.anon.on { // what is masked is not to be written
		f.title.SetText(u.incidentNamed(list))
	}
	p.form = f
	if len(list) == 0 {
		return
	}
	var ids []string
	for _, e := range list {
		ids = append(ids, e.ID)
	}
	src := incidentSource(u.app)
	go func() {
		page, err := src.Incidents(incidents.Filter{Like: ids, Limit: 50})
		u.m.post(func() {
			if err != nil || p.form != f {
				return
			}
			for _, i := range page.Items { // the last opened first
				if i.Status == incidents.Open {
					if f.open.Number == 0 {
						f.open = i
					}
				} else if f.before.Number == 0 {
					f.before = i
				}
			}
		})
	}()
}

// incidentNamed is the title proposed for an incident of these events: what the worst of them
// says, the first of its kind, with the device a trap leaves unnamed.
func (u *ui) incidentNamed(list []events.Event) string {
	first := list[0]
	for _, e := range list[1:] {
		was, is := events.ParseSeverity(first.Severity), events.ParseSeverity(e.Severity)
		if is > was || is == was && e.Seq < first.Seq {
			first = e
		}
	}
	title := u.eventNamed(first)
	if name := u.traps.labels[first.Source]; name != "" {
		title = strings.ReplaceAll(title, first.Source, name)
	}
	if name := u.incidentDevice(first.Source); first.Category == events.CategoryTrap && name != "" {
		title += " · " + name
	}
	if r := []rune(title); len(r) > incidents.MaxTitle {
		title = string(r[:incidents.MaxTitle])
	}
	return title
}

func (u *ui) incidentFormUpdate(gtx C) {
	p := &u.incidents
	f := p.form
	if f == nil {
		return
	}
	if !f.said {
		f.said = true
		gtx.Execute(key.FocusCmd{Tag: &f.title})
		f.title.SetCaret(f.title.Len(), 0)
	}
	if !f.busy && (f.dlg.Dismissed(gtx) || f.no.Clicked(gtx)) {
		p.form = nil
		return
	}
	var ids []string
	for _, e := range f.events {
		ids = append(ids, e.ID)
	}
	if f.joins.Clicked(gtx) && f.open.Number > 0 && !f.busy {
		p.form = nil
		u.joinIncident(f.open.Number, ids)
		return
	}
	done := submitted(gtx, &f.title)
	if !f.save.Clicked(gtx) && !done || f.busy || strings.TrimSpace(f.title.Text()) == "" {
		return
	}
	d := incidents.Draft{Title: f.title.Text(), Severity: eventSeverities[f.severity.Selected], Follows: f.follows.Value,
		Note: f.note.Text(), Events: ids, After: f.after, Previous: f.before.Number}
	if f.device.Selected < len(f.devices) {
		d.Device = f.devices[f.device.Selected]
	}
	if u.team.now.Joined && f.assignee.Selected < len(f.assignees) {
		d.Assignee = f.assignees[f.assignee.Selected]
	}
	f.busy, f.problem = true, ""
	src, of := incidentSource(u.app), p.of
	p.writing++
	go func() {
		i, err := src.OpenIncident(d)
		u.m.post(func() {
			if p.of != of {
				return
			}
			p.writing--
			f.busy = false
			if err != nil {
				f.problem = u.reason(err)
				return
			}
			if i.Assignee != "" && i.Assignee == u.team.now.Name {
				p.gave[i.Number] = true
			}
			if p.form == f {
				p.form = nil
			}
			u.events.selected, u.events.done = nil, true
			u.openIncident(i.Number)
			p.again()
		})
	}()
}

func (u *ui) incidentFormView(gtx C) {
	f := u.incidents.form
	th, tr := u.th, u.tr
	c := th.C
	devices := make([]string, len(f.devices))
	for i, d := range f.devices {
		if devices[i] = u.incidentDevice(d); d == "" {
			devices[i] = tr.T("native.incidents.noDevice")
		}
	}
	severities := make([]string, len(eventSeverities))
	for i, s := range eventSeverities {
		severities[i] = u.vocabulary(severityKeys, s)
	}
	cells := []layout.Widget{
		u.fld(tr.T("native.incidents.col.device"), th.Select(&f.device, devices...).Layout, ""),
		u.fld(tr.T("native.incidents.col.severity"), th.Select(&f.severity, severities...).Layout, ""),
	}
	if u.team.now.Joined {
		names := make([]string, len(f.assignees))
		for i, name := range f.assignees {
			if names[i] = u.person(name); name == "" {
				names[i] = tr.T("native.incidents.nobody")
			}
		}
		cells = append(cells, u.fld(tr.T("native.incidents.col.assignee"), th.Select(&f.assignee, names...).Layout, ""))
	}
	rows := []layout.Widget{
		u.fld(tr.T("native.incidents.titleField"), th.Field(&f.title, tr.T("native.incidents.titlePlaceholder")).Layout, ""),
		func(gtx C) D { return u.formGrid(gtx, cells...) },
		u.fld(tr.T("native.incidents.firstNote"), th.Field(&f.note, "").Rows(3).Layout, ""),
	}
	if len(f.events) > 0 {
		rows = append(rows, func(gtx C) D {
			return u.rows(gtx, 4, th.Checkbox(&f.follows, tr.T("native.incidents.follow")).Layout, u.sub(tr.T("native.incidents.followHint")))
		})
		rows = append(rows, u.fld(tr.T("native.incidents.events", "count", len(f.events)), func(gtx C) D {
			const most = 6
			var lines []layout.Widget
			for _, e := range f.events[:min(most, len(f.events))] {
				lines = append(lines, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(130)
							return th.Label(12, c.Muted, eventTime(e.Ts)).Layout(gtx)
						}),
						layout.Flexed(1, th.Label(12, c.Text, u.eventNamed(e)).Layout))
				})
			}
			if more := len(f.events) - most; more > 0 {
				lines = append(lines, th.Label(12, c.Muted, tr.T("native.map.more", "count", more)).Layout)
			}
			return u.rows(gtx, 3, lines...)
		}, ""))
	}
	switch {
	case f.open.Number > 0:
		rows = append(rows, func(gtx C) D {
			return u.tinted(gtx, c.Warn, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Label(12, c.Text, tr.T("native.incidents.alreadyOpen", "number", numbered(f.open.Number), "title", u.incidentTitle(f.open))).Wrapped(4).Layout),
					layout.Rigid(layout.Spacer{Width: 10}.Layout),
					layout.Rigid(th.Button(&f.joins, kit.Tertiary, tr.T("native.incidents.addTo", "number", numbered(f.open.Number))).Smaller().Off(f.busy).Layout))
			})
		})
	case f.before.Number > 0:
		rows = append(rows, func(gtx C) D {
			return u.tinted(gtx, c.Accent, th.Label(12, c.Text, tr.T("native.incidents.happenedBefore", "number", numbered(f.before.Number),
				"time", eventAt(cmpOr(f.before.EndedAt, f.before.OpenedAt), "02/01/2006"))).Wrapped(4).Layout)
		})
	}
	if f.problem != "" {
		rows = append(rows, u.note(f.problem, true))
	}
	th.Dialog(&f.dlg, tr.T("native.incidents.newTitle")).WithIcon(incidentIcon).Wide(640).Fitted().Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &f.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.Inset{Left: 20, Right: 20, Top: 14, Bottom: 14}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 13, rows...) })
			})
		},
		func(gtx C) D {
			said := tr.T("native.incidents.create")
			if f.busy {
				said = tr.T("common.working")
			}
			return u.dialogButtons(gtx,
				th.Button(&f.no, kit.Secondary, tr.T("common.cancel")),
				th.Button(&f.save, kit.Primary, said).Off(f.busy || strings.TrimSpace(f.title.Text()) == ""))
		})
}

func (u *ui) incidentEndUpdate(gtx C) {
	p := &u.incidents
	e := p.end
	if e == nil {
		return
	}
	if !e.begun {
		e.begun = true
		gtx.Execute(key.FocusCmd{Tag: &e.text})
	}
	if e.dlg.Dismissed(gtx) || e.no.Clicked(gtx) {
		p.end = nil
		return
	}
	if !e.yes.Clicked(gtx) {
		return
	}
	p.end = nil
	number, text, ack := e.of.Number, strings.TrimSpace(e.text.Text()), e.ack.Value
	u.toIncidents(func(s incidentSource) error {
		return s.ChangeIncident(number, []incidents.Edit{{Field: incidents.DidStatus, Was: e.of.Status, Is: e.is}}, text)
	}, func(err error) {
		if err == nil && ack {
			u.journal(func(s eventsSource) error { return s.EventsAckAll(events.Filter{Incident: number}) }, false)
			u.events.done = true
		}
	})
	if q := p.pane; q != nil && q.number == number {
		q.d.Status, q.d.EndedAt, q.d.Resolution = e.is, gtx.Now.UTC().Format("2006-01-02T15:04:05Z07:00"), text
		q.settle()
	}
}

// incidentsOverlay draws what is over the Events tab: their dialogs, and the menu that puts
// what is ticked in one, which places itself in the window.
func (u *ui) incidentsOverlay(gtx C) {
	p := &u.incidents
	if tabs[u.tab.Selected].id != tabEvents {
		return
	}
	th, tr := u.th, u.tr
	switch {
	case p.form != nil:
		u.incidentFormView(gtx)
	case p.end != nil:
		e := p.end
		title, ask, does := tr.T("native.incidents.resolveTitle", "number", numbered(e.of.Number)), tr.T("native.incidents.howResolved"), tr.T("native.incidents.resolve")
		if e.is == incidents.Closed {
			title, ask, does = tr.T("native.incidents.closeTitle", "number", numbered(e.of.Number)), tr.T("native.incidents.whyClosed"), tr.T("native.incidents.close")
		}
		th.Dialog(&e.dlg, title).WithIcon("check").Wide(560).Fitted().Layout(gtx,
			func(gtx C) D {
				return layout.UniformInset(20).Layout(gtx, func(gtx C) D {
					rows := []layout.Widget{
						th.Label(13, th.C.TextLight, u.incidentTitle(e.of)).Wrapped(3).Layout,
						u.fld(ask, th.Field(&e.text, tr.T("native.incidents.resolvePlaceholder")).Rows(4).Layout, ""),
					}
					if e.of.Events > 0 {
						rows = append(rows, th.Checkbox(&e.ack, tr.T("native.incidents.ackIts", "count", e.of.Events)).Layout)
					}
					return u.rows(gtx, 13, rows...)
				})
			},
			func(gtx C) D {
				return u.dialogButtons(gtx, th.Button(&e.no, kit.Secondary, tr.T("common.cancel")), th.Button(&e.yes, kit.Primary, does).WithIcon("check"))
			})
	case p.remove != nil:
		r := p.remove
		th.Dialog(&r.dlg, tr.T("native.incidents.removeTitle", "number", numbered(r.of.Number))).WithIcon("trash-2").Wide(480).Fitted().Layout(gtx,
			func(gtx C) D {
				return layout.UniformInset(20).Layout(gtx,
					th.Label(13, th.C.Text, tr.T("native.incidents.removeAsk", "title", u.incidentTitle(r.of))).Wrapped(6).Layout)
			},
			func(gtx C) D {
				return u.dialogButtons(gtx, th.Button(&r.no, kit.Secondary, tr.T("common.cancel")), th.Button(&r.yes, kit.Danger, tr.T("common.delete")))
			})
	}
	if p.into.IsOpen() {
		th.Menu(&p.into, u.intoItems()).Layout(gtx)
	}
}

// intoItems are the open incidents what is ticked may be put in.
func (u *ui) intoItems() []kit.MenuItem {
	p := &u.incidents
	var items []kit.MenuItem
	for _, number := range p.intoOf {
		at := slices.IndexFunc(p.open.Items, func(i incidents.Incident) bool { return i.Number == number })
		if at < 0 {
			items = append(items, kit.MenuItem{Label: numbered(number), Icon: incidentIcon, Off: true}) // ended meanwhile
			continue
		}
		title := []rune(u.incidentTitle(p.open.Items[at]))
		if len(title) > 60 {
			title = append(title[:59], '…')
		}
		items = append(items, kit.MenuItem{Label: numbered(number) + "  " + string(title), Icon: incidentIcon})
	}
	return items
}

// openInto opens the list of them under the pointer.
func (u *ui) openInto() {
	const most = 12
	p := &u.incidents
	p.intoOf = nil
	for _, i := range p.severe() {
		if len(p.intoOf) < most {
			p.intoOf = append(p.intoOf, i.Number)
		}
	}
	p.into.Open(u.th)
}

// incidentButtons is what the bar of the events ticked offers of incidents.
func (u *ui) incidentButtons(put func(kit.ButtonStyle)) {
	p, e := &u.incidents, &u.events
	th, tr := u.th, u.tr
	if !p.known || !u.may(accounts.Operator) {
		return
	}
	put(th.Button(&e.bulkIncident, kit.Tertiary, tr.T("native.incidents.newFrom")).WithIcon(incidentIcon))
	if len(p.open.Items) > 0 {
		put(th.Button(&e.bulkInto, kit.Tertiary, tr.T("native.incidents.addToOne")).WithIcon("chevron-down"))
	}
	if in := oneIncident(u.listed(e.selectedIDs())); in > 0 {
		put(th.Button(&e.bulkOut, kit.Tertiary, tr.T("native.incidents.takeOutOf", "number", numbered(in))))
	}
}
