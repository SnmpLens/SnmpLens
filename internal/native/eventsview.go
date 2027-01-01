package native

import (
	"image"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/a11y"
	"SnmpLens/internal/native/icon"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
)

// eventsPageView is EventsPanel.svelte: the title and its actions, the
// filters, what is selected, and the journal, newest first.
func (u *ui) eventsPageView(gtx C) D {
	u.incidentsUpdate(gtx)   // first: its menu reads the keys before the button that opened it
	u.maintenanceUpdate(gtx) // its menu as well
	u.eventsUpdate(gtx)
	p := &u.events
	dims := layout.Inset{Top: 12, Left: 16, Right: 16, Bottom: 12}.Layout(gtx, func(gtx C) D {
		page := u.journalView
		if u.incidents.all != nil {
			page = u.incidentListView
		}
		if u.maint.all != nil {
			return u.maintenancesView(gtx)
		}
		return u.besideIncident(gtx, page)
	})
	if p.payload != nil {
		u.payloadDialog(gtx)
	}
	if p.clearAsked {
		u.clearEventsDialog(gtx)
	}
	return dims
}

// besideIncident is a page with the incident looked into at its right, or that one alone
// where there is no room for both.
func (u *ui) besideIncident(gtx C, page layout.Widget) D {
	p := &u.incidents
	size := gtx.Constraints.Max
	if p.pane == nil {
		return page(gtx)
	}
	if p.pane.alone = size.X < gtx.Dp(journalBesidePane+minIncidentPane); p.pane.alone {
		return u.incidentPaneView(gtx)
	}
	room := size.X - gtx.Dp(journalBesidePane)
	p.side.update(gtx, incidentPaneWidth, minIncidentPane, maxIncidentPane, gtx.Metric.PxToDp(room), true)
	right := p.side.widthIn(gtx, incidentPaneWidth, room)
	gap := gtx.Dp(12)
	dims := layout.Flex{}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return page(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(right-gap, size.Y))
			return u.incidentPaneView(gtx)
		}))
	p.side.between(gtx, u.th, size.X-right+gap/2, size.Y, right)
	return dims
}

// journalView is the journal, with the open incidents over it.
func (u *ui) journalView(gtx C) D {
	p := &u.events
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	parts := []layout.FlexChild{layout.Rigid(u.eventsHeader), gap}
	if u.incidents.known {
		parts = append(parts, layout.Rigid(u.incidentsStrip), gap)
	}
	if len(u.maint.page.Now) > 0 {
		parts = append(parts, layout.Rigid(u.maintenanceBanner), gap)
	}
	parts = append(parts, layout.Rigid(u.eventFilters), gap)
	if len(p.selected) > 0 {
		parts = append(parts, layout.Rigid(u.bulkBar), gap)
	}
	// Only the journal scrolls, as .events-container does: the filters stay
	// where they are however far down it is read.
	parts = append(parts, layout.Flexed(1, u.eventsList))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

// eventsList is .events-container: the rows, then Load more while the
// journal has older ones.
func (u *ui) eventsList(gtx C) D {
	p := &u.events
	c := u.th.C
	if len(p.items) == 0 {
		return u.noEvents(gtx)
	}
	n := len(p.items)
	if p.next != 0 {
		n++
	}
	p.list.Axis = layout.Vertical
	r := image.Rectangle{Max: gtx.Constraints.Max}
	kit.Fill(gtx, c.Card, r, gtx.Dp(4))
	u.th.Rows(gtx, &p.list, n, func(i int) event.Tag {
		if i == len(p.items) {
			return &p.loadMore
		}
		return u.eventKey(p.items[i])
	}, func(gtx C, i int) D {
		if i < len(p.items) {
			return u.eventRowView(gtx, i)
		}
		return layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, func(gtx C) D {
				label := u.tr.T("events.loadMore")
				if p.loading {
					label = u.tr.T("common.loading")
				}
				return u.th.Button(&p.loadMore, kit.Tertiary, label).Off(p.loading).Layout(gtx)
			})
		})
	})
	kit.Outline(gtx, c.Border, r, gtx.Dp(4), gtx.Dp(1))
	return D{Size: r.Max}
}

// eventsHeader is .header: the title with the unacknowledged count, and
// the actions.
func (u *ui) eventsHeader(gtx C) D {
	p := &u.events
	th, tr := u.th, u.tr
	c := th.C
	button := func(click *widget.Clickable, kind kit.ButtonKind, label string) kit.ButtonStyle {
		b := th.Button(click, kind, label)
		if gtx.Metric.PxToDp(gtx.Constraints.Max.X) < 720 {
			b = b.Smaller()
		}
		return b
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(th.Label(17, c.Text, tr.T("events.title")).Bold().Layout),
		layout.Rigid(func(gtx C) D {
			if p.counts.Unacked == 0 {
				return D{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
				return u.pill(gtx, tr.T("events.unackedCount", "count", p.counts.Unacked), c.OnStatus, c.Bad)
			})
		}),
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		layout.Rigid(u.forRole(&p.ackAll, accounts.Operator, button(&p.ackAll, kit.Tertiary, tr.T("events.ackAll")).WithIcon("check").Off(p.counts.Unacked == 0))),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(button(&p.export, kit.Tertiary, tr.T("common.export")).WithIcon("download").Off(len(p.items) == 0).Layout),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(u.forRole(&p.clearAll, accounts.Admin, button(&p.clearAll, kit.Danger, tr.T("events.clearAll")))),
	)
}

// pill is a figure on a filled background, .unacked-pill.
func (u *ui) pill(gtx C, text string, fg, bg color.NRGBA) D {
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 8, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, u.th.Label(11, u.th.C.OnTint(fg, bg), text).Bold().Layout)
	call := m.Stop()
	kit.Fill(gtx, bg, image.Rectangle{Max: dims.Size}, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}

// chip is .chip: a filter that is on or off, an accent wash when on, or the
// colour of its severity.
func (u *ui) chip(gtx C, click *widget.Clickable, label string, on bool, tint color.NRGBA, tinted bool, extra layout.Widget) D {
	c := u.th.C
	fg, edge, bg := c.Muted, c.Border, c.Cell
	if on {
		fg, edge, bg = c.Accent, kit.Mix(c.Accent, c.Cell, 0.5), kit.Mix(c.Accent, c.Cell, 0.12)
		if tinted {
			fg, edge = tint, tint
		}
		fg = c.OnTint(fg, bg)
	}
	says := a11y.Said{Role: a11y.Toggle, Key: click, State: a11y.Ticks | a11y.Ticked.When(on) | a11y.Active.When(gtx.Focused(click))}
	return u.th.As(gtx, says, func(gtx C) D {
		return click.Layout(gtx, func(gtx C) D {
			m := op.Record(gtx.Ops)
			dims := layout.Inset{Left: 10, Right: 10, Top: 3, Bottom: 3}.Layout(gtx, func(gtx C) D {
				l := u.th.Label(12, fg, label)
				if on {
					l = l.Bold()
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(l.Layout),
					layout.Rigid(func(gtx C) D {
						if extra == nil {
							return D{}
						}
						return layout.Inset{Left: 5}.Layout(gtx, extra)
					}),
				)
			})
			call := m.Stop()
			r := image.Rectangle{Max: dims.Size}
			kit.Fill(gtx, bg, r, gtx.Dp(12))
			if click.Hovered() {
				kit.Fill(gtx, c.Hover(), r, gtx.Dp(12))
			}
			kit.Outline(gtx, edge, r, gtx.Dp(12), gtx.Dp(1))
			call.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			return dims
		})
	})
}

// eventFilters is .filters: the search, the categories with what is left
// to acknowledge in each, the lowest severity shown, and the count.
func (u *ui) eventFilters(gtx C) D {
	p := &u.events
	th, tr := u.th, u.tr
	c := th.C
	var cats []func(C) D
	for i, cat := range eventCategories {
		var extra layout.Widget
		if n := p.counts.UnackedByCatego[cat]; n > 0 {
			extra = th.Label(11, c.Bad, strconv.Itoa(n)).Bold().Layout
		}
		cats = append(cats, func(gtx C) D {
			return u.chip(gtx, &p.cats[i], u.vocabulary(categoryKeys, cat), p.catOn[cat], color.NRGBA{}, false, extra)
		})
	}
	var sevs []func(C) D
	for i, sev := range eventSeverities {
		tint, tinted := severityColour(c, sev)
		tinted = tinted && sev != "warning"
		sevs = append(sevs, func(gtx C) D {
			return u.chip(gtx, &p.sevs[i], u.vocabulary(severityKeys, sev), p.minSev == sev, tint, tinted, nil)
		})
	}
	sevs = append(sevs, th.Checkbox(&p.unacked, tr.T("events.unackedOnly")).Layout)
	if u.team.now.Joined {
		sevs = append(sevs, th.Select(&p.taken, tr.T("native.taken.any"), tr.T("native.taken.nobody"), tr.T("native.taken.me")).Wide(210).Called(tr.T("native.incidents.col.assignee")).Layout)
	}
	if p.incident > 0 {
		cats = append(cats, th.Chip(&p.incidentGone, tr.T("native.incidents.number", "number", numbered(p.incident))).On(true).WithIcon("x").Layout)
	}
	if r := p.maintenance; r != nil {
		cats = append(cats, th.Chip(&p.maintenanceGone, tr.T("native.maint.filter", "why", u.maintenanceReason(r.Reason))).On(true).WithIcon("x").Layout)
	}
	return u.rows(gtx, 8,
		th.Field(&p.search, tr.T("events.searchPlaceholder")).WithIcon("search").Layout,
		func(gtx C) D { return kit.Flow(gtx, 6, cats...) },
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					dims := kit.Flow(gtx, 6, sevs...)
					dims.Size.X = gtx.Constraints.Max.X
					return dims
				}),
				layout.Rigid(th.Label(12, c.Muted, tr.T("events.matching", "count", p.total)).Layout),
			)
		},
	)
}

// bulkBar is .bulk-bar: what is selected, and what can be done to it.
func (u *ui) bulkBar(gtx C) D {
	p := &u.events
	th, tr := u.th, u.tr
	c := th.C
	parts := []layout.FlexChild{layout.Flexed(1, th.Label(13, c.Text, tr.T("events.selectedCount", "count", len(p.selected))).Layout)}
	put := func(b kit.ButtonStyle) {
		parts = append(parts, layout.Rigid(layout.Spacer{Width: 8}.Layout), layout.Rigid(b.Smaller().Layout))
	}
	if u.team.now.Joined {
		label := tr.T("native.taken.take")
		if u.mineAll(p.selectedIDs()) {
			label = tr.T("native.taken.giveBack")
		}
		put(th.Button(&p.bulkTake, kit.Tertiary, label).WithIcon(takenIcon))
	}
	u.incidentButtons(put)
	put(th.Button(&p.bulkAck, kit.Tertiary, tr.T("events.ack")).WithIcon("check"))
	if u.may(accounts.Admin) {
		put(th.Button(&p.bulkDel, kit.Danger, tr.T("common.delete")).WithIcon("trash-2"))
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	})
	call := m.Stop()
	r := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, kit.Mix(c.Accent, c.Bg, 0.1), r, gtx.Dp(4))
	kit.Outline(gtx, kit.Mix(c.Accent, c.Bg, 0.5), r, gtx.Dp(4), gtx.Dp(1))
	call.Add(gtx.Ops)
	return dims
}

// noEvents is .empty-state.
func (u *ui) noEvents(gtx C) D {
	th := u.th
	key := "events.empty"
	if u.events.loading {
		key = "common.loading"
	}
	return th.Card(gtx, 24, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Center.Layout(gtx, th.Label(13, th.C.Muted, u.tr.T(key)).Layout)
	})
}

// The columns of a row, .event-row's grid: the fixed ones in dp, the rest
// shared in these proportions.
var eventColumns = struct {
	sel, dot, ts, cat, by, button, incident unit.Dp
	src, oid, sum                           float32
}{26, 10, 140, 90, 90, 26, 52, 1, 1, 2}

// takenIcon is what seeing to an event is drawn as.
const takenIcon = "target"

// takenTip says who sees to an event and since when, and what pressing the button does.
func (u *ui) takenTip(e events.Event) string {
	switch {
	case e.TakenBy == "":
		return u.tr.T("native.taken.takeTip")
	case u.mine(e):
		return u.tr.T("native.taken.yours", "time", eventTime(e.TakenAt))
	}
	return u.tr.T("native.taken.others", "name", u.anon.shownSecret(e.TakenBy), "time", eventTime(e.TakenAt))
}

// ackedTip says who acknowledged one, where several people may have.
func (u *ui) ackedTip(e events.Event) string {
	if e.AckedBy == "" {
		return u.tr.T("events.acked")
	}
	return u.tr.T("native.taken.ackedBy", "name", u.anon.shownSecret(e.AckedBy), "time", eventTime(e.AckedAt))
}

// eventRowView is one .event-row: its severity down the left edge, faded
// once acknowledged.
func (u *ui) eventRowView(gtx C, i int) D {
	e := u.events.items[i]
	if u.may(accounts.Operator) {
		return u.eventRowLaid(gtx, i)
	}
	return u.th.Stop(gtx, &u.events.row(e.ID).line, u.eventSaid(e), func(gtx C) D { return u.eventRowLaid(gtx, i) })
}

// eventKey is what of an event's line has the keyboard first.
func (u *ui) eventKey(e events.Event) event.Tag {
	r := u.events.row(e.ID)
	if u.may(accounts.Operator) {
		return &r.sel
	}
	return &r.line
}

// eventSaid is an event in one sentence, for whoever does not see the columns.
func (u *ui) eventSaid(e events.Event) string {
	if !u.th.Hears() {
		return ""
	}
	said := []string{u.vocabulary(severityKeys, e.Severity), u.eventTitle(e), u.eventFrom(e), eventTime(e.Ts)}
	if e.Acked {
		said = append(said, u.tr.T("events.acked"))
	}
	return strings.Join(slices.DeleteFunc(said, func(s string) bool { return s == "" }), ", ")
}

func (u *ui) eventFrom(e events.Event) string {
	if e.Source == "" {
		return ""
	}
	return u.anon.shownTarget(u.traps.labels, e.Source)
}

func (u *ui) eventRowLaid(gtx C, i int) D {
	p := &u.events
	e := p.items[i]
	r := p.row(e.ID)
	th, tr := u.th, u.tr
	c := th.C
	selected := p.selected[e.ID]
	// Every cell is as wide as its column whatever it holds, or the cells
	// after it would start wherever its text ends.
	cell := func(gtx C, wg layout.Widget) D {
		dims := layout.Inset{Right: 8}.Layout(gtx, wg)
		dims.Size.X = gtx.Constraints.Max.X
		return dims
	}
	fixed := func(w unit.Dp, wg layout.Widget) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = 0, gtx.Dp(w)
			return cell(gtx, wg)
		})
	}
	share := func(w float32, wg layout.Widget) layout.FlexChild {
		return layout.Flexed(w, func(gtx C) D {
			gtx.Constraints.Min.X = 0
			return cell(gtx, wg)
		})
	}
	source := cmpOr(u.eventFrom(e), "—")
	title := u.eventTitle(e)
	// Beside an incident there is less room: what is the least read goes first.
	room := gtx.Metric.PxToDp(gtx.Constraints.Max.X)
	tight, tighter := room < 860, room < 760
	when, whenWide := eventTime(e.Ts), eventColumns.ts
	if tight {
		when, whenWide = eventAt(e.Ts, "02/01 15:04"), 84
	}
	if tight && e.Category == events.CategoryTrap && e.OID != "" {
		title = u.eventOID(e).name + " · " + title
	}
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 10, Right: 10, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		if e.Acked {
			defer paint.PushOpacity(gtx.Ops, 0.55).Pop()
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			fixed(eventColumns.sel, func(gtx C) D {
				if !u.may(accounts.Operator) {
					return D{} // nothing is done to several
				}
				return u.tick(gtx, &r.sel, selected, u.eventSaid(e))
			}),
			fixed(eventColumns.dot+8, func(gtx C) D {
				// The dot is the text's colour at half, as .sev-dot's
				// currentColor is: the edge carries the severity, the
				// tooltip names it.
				return th.Tip(&r.sevTip, u.vocabulary(severityKeys, e.Severity)).Layout(gtx, func(gtx C) D {
					s := gtx.Dp(8)
					kit.Fill(gtx, kit.Mix(c.Text, c.Card, 0.5), image.Rect(0, 0, s, s), s/2)
					return D{Size: image.Pt(s, s)}
				})
			}),
			fixed(whenWide, th.Label(12, c.Muted, when).Layout),
			only(!tighter, fixed(eventColumns.cat, th.Label(11, c.Muted, u.vocabulary(categoryKeys, e.Category)).Layout)),
			share(eventColumns.src, func(gtx C) D {
				return th.Tip(&r.srcTip, cmpOr(u.anon.shownAddr(e.Source), "—")).Layout(gtx, th.Label(12, c.Text, source).Layout)
			}),
			only(!tight, share(eventColumns.oid, func(gtx C) D {
				if e.OID == "" {
					return D{}
				}
				s := u.eventOID(e)
				return th.Tip(&r.oidTip, s.tip).Layout(gtx, th.Code(11, c.OID, s.name).Layout)
			})),
			share(eventColumns.sum, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D { // what the tag leaves
						gtx.Constraints.Min.X = 0
						return th.Tip(&r.sumTip, u.anon.shownText(e.Summary)).Layout(gtx, th.Label(12, c.Text, title).Layout)
					}),
					layout.Rigid(func(gtx C) D { return u.notSentTag(gtx, &r.heldTip, e) }))
			}),
			only(u.incidents.ever(), fixed(eventColumns.incident, func(gtx C) D {
				if e.Incident == 0 {
					return D{}
				}
				return u.textLink(gtx, &r.incident, 12, numbered(e.Incident))
			})),
			layout.Rigid(func(gtx C) D {
				if !u.m.assist.found || tight {
					return D{}
				}
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = 0, gtx.Dp(eventColumns.button)
				return cell(gtx, func(gtx C) D { return u.askButton(gtx, &r.ask, &r.askTip) })
			}),
			only(u.team.now.Joined, fixed(eventColumns.by, func(gtx C) D {
				if e.TakenBy == "" {
					return D{}
				}
				col := c.TextLight
				if u.mine(e) {
					col = c.Accent
				}
				return th.Tip(&r.byTip, u.tr.T("native.taken.since", "name", u.person(e.TakenBy), "time", eventTime(e.TakenAt))).
					Layout(gtx, th.Label(12, col, u.person(e.TakenBy)).Medium().Layout)
			})),
			only(u.team.now.Joined && u.may(accounts.Operator), fixed(eventColumns.button, func(gtx C) D {
				col := c.Muted
				if u.mine(e) {
					col = c.Accent
				}
				return th.Tip(&r.takeTip, u.takenTip(e)).Layout(gtx, func(gtx C) D {
					return u.smallIcon(gtx, &r.take, takenIcon, col)
				})
			})),
			only(u.may(accounts.Admin) && !tight, fixed(eventColumns.button, func(gtx C) D {
				return th.Tip(&r.tryTip, tr.T("native.trial.fromEvent")).Layout(gtx, func(gtx C) D {
					return u.smallIcon(gtx, &r.try, "route", c.Muted)
				})
			})),
			fixed(eventColumns.button, func(gtx C) D {
				if e.PayloadSize == 0 {
					return D{}
				}
				return th.Tip(&r.payloadTip, tr.T("events.viewPayload")).Layout(gtx, func(gtx C) D {
					return u.smallIcon(gtx, &r.payload, "clipboard-list", c.Muted)
				})
			}),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(eventColumns.button), gtx.Dp(eventColumns.button)
				if e.Acked {
					return th.Tip(&r.ackTip, u.ackedTip(e)).Layout(gtx, func(gtx C) D {
						return layout.UniformInset(3).Layout(gtx, func(gtx C) D { return icon.Layout(gtx, "check", 12, c.Good) })
					})
				}
				if !u.may(accounts.Operator) {
					return D{Size: image.Pt(gtx.Constraints.Min.X, 0)}
				}
				return th.Tip(&r.ackTip, tr.T("events.ack")).Layout(gtx, func(gtx C) D {
					return u.smallIcon(gtx, &r.ack, "check", c.Muted)
				})
			}),
		)
	})
	call := m.Stop()
	rect := image.Rectangle{Max: dims.Size}
	kit.Fill(gtx, c.Card, rect, 0)
	if pane := u.incidents.pane; pane != nil && pane.number == e.Incident {
		kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.08), rect, 0)
	}
	if selected {
		kit.Fill(gtx, kit.Mix(c.Accent, c.Card, 0.18), rect, 0)
	}
	if col, ok := severityColour(c, e.Severity); ok {
		kit.Fill(gtx, col, image.Rect(0, 0, gtx.Dp(3), rect.Max.Y), 0)
	}
	kit.Fill(gtx, c.Border, image.Rect(0, rect.Max.Y-gtx.Dp(1), rect.Max.X, rect.Max.Y), 0)
	call.Add(gtx.Ops)
	return dims
}

// only is a column a row has when on, and none otherwise.
func only(on bool, column layout.FlexChild) layout.FlexChild {
	if on {
		return column
	}
	return layout.Rigid(func(gtx C) D { return D{} })
}

// tick is .sel: a box ticked when the row is selected.
func (u *ui) tick(gtx C, click *widget.Clickable, on bool, name string) D {
	return u.th.Ticked(gtx, click, on, u.tr.T("native.heard.tick", "name", name), func(gtx C) D { return u.tickLaid(gtx, click, on) })
}

func (u *ui) tickLaid(gtx C, click *widget.Clickable, on bool) D {
	c := u.th.C
	return click.Layout(gtx, func(gtx C) D {
		s := gtx.Dp(18)
		r := image.Rect(0, 0, s, s)
		if on {
			kit.Fill(gtx, c.Fill, r, gtx.Dp(4))
			defer op.Offset(image.Pt(gtx.Dp(3), gtx.Dp(3))).Push(gtx.Ops).Pop()
			icon.Layout(gtx, "check", 12, c.OnFill)
		} else {
			kit.Outline(gtx, c.Muted, r, gtx.Dp(4), gtx.Dp(2))
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return D{Size: image.Pt(s, s)}
	})
}

// smallIconSize is how wide a smallIcon is, for the room left where there is none.
const smallIconSize = 19

// smallIcon is .btn-copy-small: an icon that is a button.
func (u *ui) smallIcon(gtx C, click *widget.Clickable, name string, col color.NRGBA) D {
	return u.th.Pictured(gtx, name, click, func(gtx C) D { return u.smallIconLaid(gtx, click, name, col) })
}

func (u *ui) smallIconLaid(gtx C, click *widget.Clickable, name string, col color.NRGBA) D {
	return click.Layout(gtx, func(gtx C) D {
		if click.Hovered() {
			col = u.th.C.Accent
		}
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.UniformInset(3).Layout(gtx, func(gtx C) D { return icon.Layout(gtx, name, 13, col) })
	})
}

// payloadDialog is the raw notification an event kept, to read and copy.
func (u *ui) payloadDialog(gtx C) {
	p := &u.events
	th, tr := u.th, u.tr
	th.Dialog(&p.payloadDlg, tr.T("events.payloadTitle")).WithIcon("clipboard-list").Wide(760).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, th.Field(p.payload, "").Called(tr.T("events.payloadTitle")).Code().Rows(16).Layout)
		},
		func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&p.payloadDone, kit.Tertiary, tr.T("common.close")).Layout),
			)
		})
}

// clearEventsDialog asks before the whole journal goes, as ConfirmDialog
// asks.
func (u *ui) clearEventsDialog(gtx C) {
	p := &u.events
	th, tr := u.th, u.tr
	th.Dialog(&p.clearDlg, tr.T("events.clearAll")).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(20).Layout(gtx, th.Label(14, th.C.Text, tr.T("events.clearConfirm")).Wrapped(6).Layout)
		},
		func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
				layout.Rigid(th.Button(&p.clearNo, kit.Secondary, tr.T("common.cancel")).Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Button(&p.clearYes, kit.Danger, tr.T("events.clearAll")).WithIcon("trash-2").Layout),
			)
		})
}
