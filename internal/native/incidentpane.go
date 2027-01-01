package native

import (
	"image"
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/incidents"
)

// incidentPane is the incident looked into, at the right of the journal: where it stands,
// what happened, and what is written of it.
type incidentPane struct {
	number int64
	known  bool
	alone  bool   // it has the place of the journal, where there is no room for both
	why    string // why it is not shown
	d      incidents.Detail
	story  []*happening
	lost   int

	close, rename, keep widget.Clickable
	renaming, busy      bool
	title               widget.Editor
	wasTitle            string

	status, severity, assignee kit.Select
	assignees                  []string // as the list has them, "" for nobody
	follows                    widget.Bool

	list                           widget.List
	out                            map[string]*incidentCard // takes a line's events out, by the first
	previous, next, device, others widget.Clickable
	note                           widget.Editor
	addNote, resolve, reopen       widget.Clickable
	only, sheet, copy, remove      barButton
	onMap                          barButton
}

func newIncidentPane(number int64) *incidentPane {
	p := &incidentPane{number: number, out: map[string]*incidentCard{}}
	p.list.Axis = layout.Vertical
	p.title.SingleLine, p.title.Submit = true, true
	return p
}

// take is what was read of it: what somebody is choosing or writing stays.
func (p *incidentPane) take(d incidents.Detail, err error, people []string) {
	if err != nil {
		return
	}
	p.d, p.known, p.why = d, true, ""
	p.story, p.lost = storyOf(d)
	slices.Reverse(p.story)
	p.assignees = append([]string{""}, people...)
	if !slices.Contains(p.assignees, d.Assignee) {
		p.assignees = append(p.assignees, d.Assignee)
	}
	p.settle()
}

// settle has the controls show the incident as it is.
func (p *incidentPane) settle() {
	p.status.Selected = max(0, slices.Index(incidents.Statuses, p.d.Status))
	p.severity.Selected = max(0, slices.Index(eventSeverities, p.d.Severity))
	p.assignee.Selected = max(0, slices.Index(p.assignees, p.d.Assignee))
	p.follows.Value = p.d.Follows
}

// changeIncident writes one thing of the incident shown, which it shows at once.
func (u *ui) changeIncident(field, is, text string) {
	p := u.incidents.pane
	if p == nil || !p.known {
		return
	}
	was := p.d.Of(field)
	if was == is {
		return
	}
	number, d := p.number, &p.d
	switch field {
	case incidents.DidTitle:
		d.Title = is
	case incidents.DidSeverity:
		d.Severity = is
	case incidents.DidStatus:
		d.Status = is
	case incidents.DidAssignee:
		d.Assignee = is
		if is == u.team.now.Name {
			u.incidents.gave[number] = true
		}
	case incidents.DidFollows:
		d.Follows = is != ""
	}
	p.settle()
	u.toIncidents(func(s incidentSource) error {
		return s.ChangeIncident(number, []incidents.Edit{{Field: field, Was: was, Is: is}}, text)
	}, nil)
}

// incidentPaneUpdate reads what was done in the panel.
func (u *ui) incidentPaneUpdate(gtx C) {
	p := u.incidents.pane
	if p == nil {
		return
	}
	if p.close.Clicked(gtx) {
		u.closeIncident()
		return
	}
	if !p.known {
		return
	}
	i := p.d.Incident
	if p.rename.Clicked(gtx) {
		p.renaming, p.wasTitle = true, i.Title
		p.title.SetText(i.Title)
		p.title.SetCaret(p.title.Len(), 0)
		gtx.Execute(key.FocusCmd{Tag: &p.title})
	}
	if done := submitted(gtx, &p.title); p.keep.Clicked(gtx) || done {
		if is := strings.TrimSpace(p.title.Text()); is != "" {
			p.renaming = false
			// From the title that was being changed: somebody's own since is not undone.
			p.d.Title = p.wasTitle
			u.changeIncident(incidents.DidTitle, is, "")
		}
	}
	if p.status.Update(gtx, len(incidents.Statuses)) {
		switch is := incidents.Statuses[p.status.Selected]; {
		case i.Status == incidents.Open && is != incidents.Open:
			p.settle()
			u.incidents.end = &incidentEnd{of: i, is: is}
		default:
			u.changeIncident(incidents.DidStatus, is, "")
		}
	}
	if p.severity.Update(gtx, len(eventSeverities)) {
		u.changeIncident(incidents.DidSeverity, eventSeverities[p.severity.Selected], "")
	}
	if p.assignee.Update(gtx, len(p.assignees)) && p.assignee.Selected < len(p.assignees) {
		u.changeIncident(incidents.DidAssignee, p.assignees[p.assignee.Selected], "")
	}
	if p.follows.Update(gtx) {
		is := ""
		if p.follows.Value {
			is = "yes"
		}
		u.changeIncident(incidents.DidFollows, is, "")
	}
	if p.addNote.Clicked(gtx) && !p.busy {
		if text := strings.TrimSpace(p.note.Text()); text != "" {
			p.busy = true
			u.toIncidents(func(s incidentSource) error { return s.NoteIncident(p.number, text) }, func(err error) {
				if p.busy = false; err == nil && strings.TrimSpace(p.note.Text()) == text {
					p.note.SetText("")
				}
			})
		}
	}
	if p.resolve.Clicked(gtx) {
		u.incidents.end = &incidentEnd{of: i, is: incidents.Resolved}
	}
	if p.reopen.Clicked(gtx) {
		u.changeIncident(incidents.DidStatus, incidents.Open, "")
	}
	if p.previous.Clicked(gtx) {
		u.openIncident(i.Previous)
		return
	}
	if p.next.Clicked(gtx) {
		u.openIncident(i.Next)
		return
	}
	if (p.device.Clicked(gtx) || p.sheet.click.Clicked(gtx)) && i.Device != "" {
		u.openSheet(i.Device, "")
	}
	if p.others.Clicked(gtx) {
		u.allIncidents()
		u.incidents.all.device = i.Device
		u.askAllIncidents(false)
		if p.alone {
			u.closeIncident()
		}
	}
	if p.onMap.click.Clicked(gtx) {
		u.toMapOf(i.Device)
	}
	if p.only.click.Clicked(gtx) {
		u.incidents.all = nil
		u.events.incident = i.Number
		u.reloadEvents()
		if p.alone {
			u.closeIncident() // they are under it
		}
	}
	if p.copy.click.Clicked(gtx) {
		u.copy(gtx, u.incidentReport(p.d, gtx.Now), "native.incidents.copied")
	}
	if p.remove.click.Clicked(gtx) {
		u.incidents.remove = &incidentRemoval{of: i}
	}
	for _, h := range p.story {
		if h.entry == nil && len(h.ids) > 0 {
			if c := p.out[h.first.Event.ID]; c != nil && c.click.Clicked(gtx) {
				u.leaveIncident(p.number, h.ids)
			}
		}
	}
}

// toMapOf shows a device on the network map, or its sheet when the map does not have it.
func (u *ui) toMapOf(device string) {
	p := &u.network.topo
	if p.all != nil {
		if id := p.namedDevice(device); id != "" {
			u.network.view = netTopology
			u.tab.Selected = indexOf(tabNetwork)
			p.views.goTo = id
			return
		}
	}
	u.m.tell(message{key: "native.incidents.notOnMap", args: []any{"device", u.incidentDevice(device)}}, kit.StateWarn)
}

// incidentPaneView draws it: its head, then what happened, then what is written.
func (u *ui) incidentPaneView(gtx C) D {
	p := u.incidents.pane
	th, tr := u.th, u.tr
	gtx.Constraints.Min = gtx.Constraints.Max
	return th.Card(gtx, 0, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		if !p.known {
			said := tr.T("common.loading")
			if p.why != "" {
				said = p.why
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 10, Left: 14, Right: 8}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, th.Label(14, th.C.TextLight, numbered(p.number)).Bold().Layout),
							layout.Rigid(th.IconButton(&p.close, "x").Layout))
					})
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Center.Layout(gtx, th.Label(13, th.C.Muted, said).Wrapped(4).Layout)
				}))
		}
		parts := u.incidentParts(gtx.Now)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 10, Left: 14, Right: 8, Bottom: 8}.Layout(gtx, u.incidentHead)
			}),
			layout.Rigid(th.Rule),
			layout.Flexed(1, func(gtx C) D {
				return material.List(th.Material(), &p.list).Layout(gtx, len(parts), func(gtx C, i int) D {
					return layout.Inset{Left: 14, Right: 14}.Layout(gtx, parts[i])
				})
			}),
			layout.Rigid(th.Rule),
			layout.Rigid(func(gtx C) D { return layout.UniformInset(12).Layout(gtx, u.incidentFoot) }))
	})
}

func (u *ui) incidentHead(gtx C) D {
	p := u.incidents.pane
	th, tr := u.th, u.tr
	c := th.C
	i := p.d.Incident
	operator := u.may(accounts.Operator)
	return layout.Flex{Alignment: layout.Start}.Layout(gtx,
		only(p.alone, layout.Rigid(th.IconButton(&p.close, "chevron-left").Smaller().Layout)),
		only(p.alone, layout.Rigid(layout.Spacer{Width: 8}.Layout)),
		layout.Flexed(1, func(gtx C) D {
			if p.renaming {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, th.Field(&p.title, "").Called(tr.T("native.incidents.titleField")).Layout),
					layout.Rigid(th.IconButton(&p.keep, "check").Layout))
			}
			return u.rows(gtx, 3,
				th.Label(15, c.Text, numbered(i.Number)+"  "+u.incidentTitle(i)).Bold().Wrapped(3).Layout,
				func(gtx C) D {
					from := cmpOr(i.FirstAt, i.OpenedAt)
					since := tr.T("native.incidents.since", "time", eventMinute(from), "lasted", lengthShort(i.Lasted(gtx.Now)))
					if i.Status != incidents.Open {
						since = tr.T("native.incidents.fromTo", "from", eventMinute(from), "to", eventMinute(i.EndedAt), "lasted", lengthShort(i.Lasted(gtx.Now)))
					}
					items := []func(C) D{}
					if i.Device != "" {
						items = append(items, func(gtx C) D { return u.textLink(gtx, &p.device, 13, u.incidentDevice(i.Device)) })
					}
					items = append(items, th.Label(12, c.Muted, since).Wrapped(2).Layout)
					return kit.Flow(gtx, 10, items...)
				})
		}),
		only(operator && !p.renaming, layout.Rigid(th.IconButton(&p.rename, "pencil").Smaller().Layout)),
		only(!p.alone, layout.Rigid(th.IconButton(&p.close, "x").Smaller().Layout)))
}

// textLink is a word that leads somewhere.
func (u *ui) textLink(gtx C, click *widget.Clickable, size unit.Sp, s string) D {
	return u.th.Rich(size, u.th.C.Accent, kit.Span{Text: s, Click: click}).Layout(gtx)
}

// incidentParts is what scrolls: the controls, what is worth knowing, then what happened,
// the last first.
func (u *ui) incidentParts(now time.Time) []layout.Widget {
	p := u.incidents.pane
	th, tr := u.th, u.tr
	c := th.C
	i := p.d.Incident
	operator := u.may(accounts.Operator)
	var parts []layout.Widget
	add := func(top unit.Dp, w layout.Widget) {
		parts = append(parts, func(gtx C) D { return layout.Inset{Top: top}.Layout(gtx, w) })
	}
	statuses := make([]string, len(incidents.Statuses))
	for at, s := range incidents.Statuses {
		statuses[at] = u.say(incidentWords[s])
	}
	severities := make([]string, len(eventSeverities))
	for at, s := range eventSeverities {
		severities[at] = u.vocabulary(severityKeys, s)
	}
	names := make([]string, len(p.assignees))
	for at, name := range p.assignees {
		if names[at] = u.person(name); name == "" {
			names[at] = tr.T("native.incidents.nobody")
		}
	}
	// What a reader sees of them is a word and no list.
	choice := func(s *kit.Select, options []string) layout.Widget {
		if !operator {
			text := ""
			if s.Selected < len(options) {
				text = options[s.Selected]
			}
			return th.Label(13, c.Text, text).Medium().Layout
		}
		return th.Select(s, options...).Layout
	}
	cells := []layout.Widget{
		u.fld(tr.T("native.incidents.col.status"), choice(&p.status, statuses), ""),
		u.fld(tr.T("native.incidents.col.severity"), choice(&p.severity, severities), ""),
	}
	if u.team.now.Joined {
		cells = append(cells, u.fld(tr.T("native.incidents.col.assignee"), choice(&p.assignee, names), ""))
	}
	add(12, func(gtx C) D { return u.formGrid(gtx, cells...) })
	if i.Status == incidents.Open {
		add(10, u.held(&p.follows, accounts.Operator,
			th.Checkbox(&p.follows, tr.T("native.incidents.follow")).Layout,
			func(gtx C) D {
				return th.Label(12, c.Muted, tr.T(map[bool]string{true: "native.incidents.follow", false: "native.incidents.did.stopsFollowing"}[i.Follows])).Wrapped(2).Layout(gtx)
			}))
	}
	if i.Resolution != "" {
		add(10, func(gtx C) D {
			return u.tinted(gtx, c.Good, func(gtx C) D {
				return u.rows(gtx, 3, th.Label(12, c.Good, tr.T("native.incidents.resolution")).Bold().Layout,
					th.Label(13, c.Text, u.anon.shownText(i.Resolution)).Wrapped(60).Layout)
			})
		})
	}
	if i.Status == incidents.Open && i.RecoveredAt != "" {
		add(10, func(gtx C) D {
			return u.tinted(gtx, c.Good, th.Label(12, c.Text, tr.T("native.incidents.allBack", "time", eventMinute(i.RecoveredAt))).Wrapped(3).Layout)
		})
	}
	if quiet := i.Quiet(now); quiet > 0 {
		add(10, u.note(tr.T("native.incidents.quietLong", "time", lengthShort(quiet.Truncate(24*time.Hour))), true))
	}
	if i.Previous > 0 || i.Next > 0 {
		add(10, func(gtx C) D {
			var items []func(C) D
			if i.Previous > 0 {
				items = append(items, func(gtx C) D {
					return u.textLink(gtx, &p.previous, 12, tr.T("native.incidents.previous", "number", numbered(i.Previous)))
				})
			}
			if i.Next > 0 {
				items = append(items, func(gtx C) D {
					return u.textLink(gtx, &p.next, 12, tr.T("native.incidents.next", "number", numbered(i.Next)))
				})
			}
			return kit.Flow(gtx, 14, items...)
		})
	}
	add(16, func(gtx C) D {
		notes := 0
		for _, e := range p.d.Entries {
			if e.Did == incidents.DidNote {
				notes++
			}
		}
		said := tr.T("native.incidents.events", "count", i.Events)
		if notes > 0 {
			said += " · " + tr.T("native.incidents.notes", "count", notes)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, th.Label(13, c.Text, tr.T("native.incidents.story")).Bold().Layout),
			layout.Rigid(th.Label(12, c.Muted, said).Layout))
	})
	day := now.Local().Format("02/01/2006")
	for _, h := range p.story {
		if on := h.at.Local().Format("02/01/2006"); on != day {
			day = on
			add(12, th.Label(11, c.Muted, on).Bold().Layout)
		}
		add(8, func(gtx C) D { return u.happeningView(gtx, h) })
	}
	if p.lost > 0 {
		add(10, th.Label(12, c.Muted, tr.T("native.incidents.lost", "count", p.lost)).Wrapped(3).Layout)
	}
	if i.Device != "" {
		add(12, func(gtx C) D { return u.textLink(gtx, &p.others, 12, tr.T("native.incidents.others")) })
	}
	return append(parts, layout.Spacer{Height: 12}.Layout)
}

// tinted is something worth reading first, on a wash of its colour.
func (u *ui) tinted(gtx C, col color.NRGBA, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	dims := layout.Inset{Left: 12, Right: 10, Top: 8, Bottom: 8}.Layout(gtx, w)
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(col, u.th.C.Card, 0.1), r, gtx.Dp(5))
	kit.Fill(gtx, col, image.Rect(0, 0, gtx.Dp(3), r.Max.Y), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// happeningView is a line of what happened: when, what, who.
func (u *ui) happeningView(gtx C, h *happening) D {
	p := u.incidents.pane
	th := u.th
	c := th.C
	text, under := u.happeningText(h)
	e := h.entry
	when := layout.Rigid(func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Dp(44)
		return th.Label(12, c.Muted, h.at.Local().Format("15:04")).Layout(gtx)
	})
	if e != nil && e.Did == incidents.DidNote {
		return layout.Flex{}.Layout(gtx, when, layout.Flexed(1, func(gtx C) D {
			m := op.Record(gtx.Ops)
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			dims := layout.UniformInset(9).Layout(gtx, func(gtx C) D {
				return u.rows(gtx, 3, th.Label(13, c.Text, text).Wrapped(200).Layout, func(gtx C) D {
					if e.By == "" {
						return D{}
					}
					return th.Label(12, c.Muted, u.person(e.By)).Medium().Layout(gtx)
				})
			})
			call := m.Stop()
			kit.Fill(gtx, c.Cell, image.Rectangle{Max: dims.Size}, gtx.Dp(5))
			call.Add(gtx.Ops)
			return dims
		}))
	}
	dot, ink := c.Accent, c.TextLight
	if e == nil {
		dot, ink = c.Muted, c.Text
		if col, ok := severityColour(c, h.first.Event.Severity); ok {
			dot = col
		}
		if h.over || h.first.Phase == incidents.Ends {
			dot = c.Good
		}
	} else if e.By != "" {
		under = append(under, u.person(e.By))
	}
	return layout.Flex{}.Layout(gtx, when,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 4, Right: 9}.Layout(gtx, func(gtx C) D { return u.dotIn(gtx, dot) })
		}),
		layout.Flexed(1, func(gtx C) D {
			return u.rows(gtx, 2, th.Label(13, ink, text).Wrapped(4).Layout, func(gtx C) D {
				if len(under) == 0 {
					return D{}
				}
				return th.Label(12, c.Muted, strings.Join(under, " · ")).Wrapped(3).Layout(gtx)
			}, func(gtx C) D {
				if e == nil || e.Did != incidents.DidStatus || e.Text == "" || e.Text == p.d.Resolution {
					return D{}
				}
				return th.Label(13, c.Text, u.anon.shownText(e.Text)).Wrapped(60).Layout(gtx)
			})
		}),
		only(e == nil && len(h.ids) > 0 && u.may(accounts.Operator), layout.Rigid(func(gtx C) D {
			out := p.out[h.first.Event.ID]
			if out == nil {
				out = &incidentCard{}
				p.out[h.first.Event.ID] = out
			}
			return th.Tip(&out.tip, u.tr.T("native.incidents.takeOut")).Layout(gtx, func(gtx C) D {
				return u.smallIcon(gtx, &out.click, "x", c.Muted)
			})
		})))
}

// incidentFoot is the note being written and what may be done.
func (u *ui) incidentFoot(gtx C) D {
	p := u.incidents.pane
	th, tr := u.th, u.tr
	i := p.d.Incident
	operator := u.may(accounts.Operator)
	icons := func(gtx C) D {
		bar := []layout.FlexChild{
			layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &p.only, "search", tr.T("native.incidents.onlyIts"), false) }),
			layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &p.copy, "copy", tr.T("native.incidents.copy"), false) }),
		}
		if i.Device != "" {
			bar = append(bar,
				layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &p.sheet, sheetIcon, tr.T("native.sheet.open"), false) }),
				layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &p.onMap, "workflow", tr.T("native.incidents.onMap"), false) }))
		}
		if u.may(accounts.Admin) {
			bar = append(bar, layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &p.remove, "trash-2", tr.T("common.delete"), false) }))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, bar...)
	}
	if !operator {
		return icons(gtx)
	}
	end := th.Button(&p.resolve, kit.Primary, tr.T("native.incidents.resolve")).WithIcon("check").Smaller()
	if i.Status != incidents.Open {
		end = th.Button(&p.reopen, kit.Secondary, tr.T("native.incidents.reopen")).WithIcon("undo-2").Smaller()
	}
	return u.rows(gtx, 8,
		th.Field(&p.note, tr.T("native.incidents.notePlaceholder")).Rows(2).Layout,
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, icons),
				layout.Rigid(th.Button(&p.addNote, kit.Tertiary, tr.T("native.incidents.note")).Smaller().Off(p.busy || strings.TrimSpace(p.note.Text()) == "").Layout),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(end.Layout))
		})
}
