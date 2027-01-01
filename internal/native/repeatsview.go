package native

import (
	"cmp"
	"image/color"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/scanplan"
)

// repeatDays are each day, then the days of the week, as everies has them.
var repeatDays = [8]message{
	{key: "native.repeats.everyDay"}, {key: "native.repeats.monday"}, {key: "native.repeats.tuesday"},
	{key: "native.repeats.wednesday"}, {key: "native.repeats.thursday"}, {key: "native.repeats.friday"},
	{key: "native.repeats.saturday"}, {key: "native.repeats.sunday"},
}

// often says how often a plan is done, without the time of the day.
func (u *ui) often(w scanplan.When) string {
	if w.Every > 0 {
		return u.tr.T("native.repeats.everyHours", "count", w.Every)
	}
	return u.say(repeatDays[w.Day])
}

func (u *ui) whenOf(w scanplan.When) string {
	if w.Every > 0 {
		return u.often(w)
	}
	return u.tr.T("native.repeats.atTime", "when", u.often(w), "time", dayTime(w.At))
}

// repeatMoment is a time where the scans are done: the day only when it is another.
func (p *repeatsPage) moment(t time.Time) string {
	now := p.now.Now
	t = t.In(now.Location())
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	return t.Format("02/01 15:04")
}

// repeatHows are what became of a run.
var repeatHows = map[string]message{
	scanplan.Done:    {key: "native.repeats.done"},
	scanplan.Stopped: {key: "native.repeats.stopped"},
	scanplan.Failed:  {key: "native.repeats.failed"},
	scanplan.Skipped: {key: "native.repeats.skipped"},
	scanplan.Missed:  {key: "native.repeats.missed"},
}

// runSaid is what became of a run in a few words, with what it found.
func (u *ui) runSaid(r scanplan.Run) string {
	tr := u.tr
	said := u.say(repeatHows[r.How])
	switch r.How {
	case scanplan.Skipped, scanplan.Missed:
		if r.Times > 1 {
			said += " × " + strconv.Itoa(r.Times)
		}
		return said
	case scanplan.Failed:
		return said + tr.T("native.repeats.because", "why", u.runWhy(r.Why))
	}
	parts := []string{tr.T("native.repeats.answered", "count", r.Answered, "total", r.Addresses)}
	if r.New > 0 {
		parts = append(parts, tr.T("native.repeats.new", "count", r.New))
	}
	if r.Added > 0 {
		parts = append(parts, tr.T("native.repeats.added", "count", r.Added))
	}
	if r.Refused > 0 {
		parts = append(parts, tr.T("native.repeats.refused", "count", r.Refused))
	}
	if r.How == scanplan.Stopped {
		parts = append([]string{said}, parts...)
	}
	return strings.Join(parts, " · ")
}

// runWhy is why a run failed: what is missing, or as the system said it.
func (u *ui) runWhy(why string) string {
	switch why {
	case app.RepeatNoProfile:
		return u.tr.T("native.repeats.noProfile")
	case app.RepeatNoGroup:
		return u.tr.T("native.repeats.noGroup")
	case app.RepeatNoTime:
		return u.tr.T("native.repeats.noTime")
	}
	return u.whyNot(why)
}

func (u *ui) runColour(r scanplan.Run) color.NRGBA {
	switch r.How {
	case scanplan.Done:
		return u.th.C.Good
	case scanplan.Failed:
		return u.th.C.Bad
	}
	return u.th.C.Warn
}

// planName is what a plan is called: nobody but its author wrote it, and it may name a
// network.
func (u *ui) planName(p scanplan.Plan) string { return u.anon.shownText(p.Name) }

// repeatsView is what is repeated and the devices that wait, one list that scrolls.
func (u *ui) repeatsView(gtx C) D {
	p := &u.network.repeats
	th, tr := u.th, u.tr
	c := th.C
	waiting, ignored := p.waiting(false), p.waiting(true)
	var rows []layout.Widget
	gap := func(h unit.Dp) { rows = append(rows, layout.Spacer{Height: h}.Layout) }
	if p.failed != "" {
		rows = append(rows, u.note(p.failed, true))
		gap(8)
	}
	rows = append(rows, func(gtx C) D {
		return kit.Flow(gtx, 14,
			th.Label(14, c.Text, tr.T("native.repeats.title", "count", len(p.now.Plans))).Bold().Layout,
			th.Label(12, c.Muted, tr.T("native.repeats.zone", "zone", p.now.Zone)).Layout)
	})
	gap(8)
	for i := range p.now.Plans {
		x := &p.now.Plans[i]
		rows = append(rows, func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D { return th.Card(gtx, 12, func(gtx C) D { return u.repeatRowView(gtx, x) }) })
		})
	}
	if len(p.now.Found) > 0 {
		gap(8)
		rows = append(rows, func(gtx C) D {
			easy := 0
			for _, f := range waiting {
				if !u.credentialGone(f) && f.Same == "" {
					easy++
				}
			}
			items := []func(C) D{th.Label(14, c.Text, tr.T("native.repeats.waiting", "count", len(waiting))).Bold().Layout}
			if easy > 1 {
				items = append(items, th.Button(&p.addAll, kit.Tertiary, tr.T("native.repeats.addAll", "count", easy)).WithIcon("plus").Smaller().Layout)
			}
			if len(ignored) > 0 {
				items = append(items, th.Checkbox(&p.ignored, tr.T("native.repeats.showIgnored", "count", len(ignored))).Layout)
			}
			return kit.Flow(gtx, 14, items...)
		})
		gap(8)
		shown := waiting
		if p.ignored.Value {
			shown = slices.Concat(waiting, ignored)
		}
		for i, f := range shown {
			piece := kit.CardMiddle
			last := i == len(shown)-1
			switch {
			case len(shown) == 1:
				rows = append(rows, func(gtx C) D { return th.Card(gtx, 12, func(gtx C) D { return u.foundRowView(gtx, f) }) })
				continue
			case i == 0:
				piece = kit.CardTop
			case last:
				piece = kit.CardBottom
			}
			rows = append(rows, func(gtx C) D {
				return th.CardPart(gtx, 12, piece, func(gtx C) D {
					in := layout.Inset{Bottom: 10}
					if last {
						in.Bottom = 0
					}
					return in.Layout(gtx, func(gtx C) D { return u.foundRowView(gtx, f) })
				})
			})
		}
	}
	return material.List(th.Material(), &p.list).Layout(gtx, len(rows), func(gtx C, i int) D {
		return layout.Inset{Right: 12}.Layout(gtx, rows[i])
	})
}

// repeatRowView is a plan: whether it is on, what it scans and when, how the last came
// out, and what is done of it.
func (u *ui) repeatRowView(gtx C, x *app.RepeatPlan) D {
	p := &u.network.repeats
	r := p.row(x.ID)
	th, tr := u.th, u.tr
	c := th.C
	busy := p.busy(x.ID)
	going := p.now.Going
	if going != nil && going.Plan != x.ID {
		going = nil
	}
	names := make([]string, 0, len(x.Profiles))
	for _, id := range x.Profiles {
		names = append(names, cmp.Or(u.identifiersName(id), x.Names[id], id))
	}
	how := []string{u.whenOf(x.When), strings.Join(names, ", ")}
	if x.Add {
		group := x.Names[x.Group]
		for _, g := range u.network.book.Groups {
			if g.ID == x.Group {
				group = g.Name
			}
		}
		how = append(how, tr.T("native.repeats.addsTo", "group", u.anon.shownText(group)))
	}
	what := func(gtx C) D {
		return u.rows(gtx, 3,
			func(gtx C) D {
				return kit.Flow(gtx, 10,
					th.Label(14, c.Text, u.planName(x.Plan)).Bold().Layout,
					th.Code(13, c.OID, u.anon.shownText(x.CIDR)).Layout)
			},
			th.Label(12, c.TextLight, strings.Join(how, " · ")).Wrapped(2).Layout,
			func(gtx C) D { return u.repeatStateView(gtx, x) },
		)
	}
	run, runs := "play", tr.T("native.repeats.runNow")
	if busy {
		run, runs = "square", tr.T("native.repeats.stop")
	}
	row := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Checkbox(&r.on, "").Called(u.planName(x.Plan)+" "+u.anon.shownText(x.CIDR)).Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Flexed(1, what),
			layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &r.run, run, runs, !busy && x.Invalid != "") }),
			layout.Rigid(func(gtx C) D {
				return u.barIcon(gtx, &r.runs, "history", tr.T("native.repeats.history"), len(x.Runs) == 0)
			}),
			layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &r.edit, "pencil", tr.T("common.edit"), false) }),
			layout.Rigid(func(gtx C) D { return u.barIcon(gtx, &r.remove, "trash-2", tr.T("common.delete"), false) }),
		)
	}
	if going == nil {
		return row(gtx)
	}
	return u.rows(gtx, 8, row, func(gtx C) D {
		done := float32(0)
		if going.Total > 0 {
			done = float32(going.Done) / float32(going.Total)
		}
		return u.progressBar(gtx, done, tr.T("native.repeats.going", "done", going.Done, "total", going.Total))
	})
}

// repeatStateView says how a plan stands: what keeps it from being done, or the last time
// and the next.
func (u *ui) repeatStateView(gtx C, x *app.RepeatPlan) D {
	p := &u.network.repeats
	th, tr := u.th, u.tr
	c := th.C
	dotted := func(col color.NRGBA, s string) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.dotIn(gtx, col) }),
			layout.Rigid(layout.Spacer{Width: 7}.Layout),
			layout.Flexed(1, th.Label(12, c.Text, s).Wrapped(3).Layout))
	}
	switch x.Invalid {
	case app.RepeatNoProfile:
		if x.Gone != "" {
			return dotted(c.Bad, tr.T("native.repeats.goneProfile", "name", x.Gone))
		}
		return dotted(c.Bad, tr.T("native.repeats.noProfile"))
	case app.RepeatNoGroup:
		if x.Gone != "" {
			return dotted(c.Bad, tr.T("native.repeats.goneGroup", "name", x.Gone))
		}
		return dotted(c.Bad, tr.T("native.repeats.noGroup"))
	case app.RepeatNoTime:
		return dotted(c.Bad, tr.T("native.repeats.noTime"))
	}
	next := tr.T("native.repeats.paused")
	switch {
	case p.now.Going != nil && p.now.Going.Plan == x.ID:
		next = tr.T("native.repeats.underWay")
	case slices.Contains(p.now.Queued, x.ID):
		next = tr.T("native.repeats.queued")
	case x.On && !x.Next.IsZero():
		next = tr.T("native.repeats.next", "time", p.moment(x.Next))
	}
	if len(x.Runs) == 0 {
		return dotted(c.Muted, tr.T("native.repeats.never")+" · "+next)
	}
	last := x.Runs[0]
	return dotted(u.runColour(last), tr.T("native.repeats.last", "time", p.moment(last.At), "said", u.runSaid(last))+" · "+next)
}

// foundRowView is a device found that is no target: what it says it is, what found it,
// and what may be done of it.
func (u *ui) foundRowView(gtx C, f scanplan.Found) D {
	p := &u.network.repeats
	r := p.foundRow(f.Key())
	th, tr := u.th, u.tr
	c := th.C
	by := ""
	if x := p.plan(f.Plan); x != nil {
		by = tr.T("native.repeats.foundBy", "name", u.planName(x.Plan), "time", p.moment(f.First))
	}
	var about []string
	if f.Vendor != "" {
		about = append(about, u.anon.shownVendor(f.Vendor))
	}
	if name := u.identifiersName(f.Credential); name != "" {
		about = append(about, name)
	}
	if by != "" {
		about = append(about, by)
	}
	note, ink := "", c.Muted
	switch {
	case u.credentialGone(f):
		note, ink = tr.T("native.repeats.itsProfileIsGone"), c.Warn
	case f.Same != "":
		note, ink = tr.T("native.repeats.same", "address", u.anon.shownAddr(f.Same)), c.Warn
	case f.Why == scanplan.WhyGone:
		note = tr.T("native.repeats.wasRemoved")
	case f.Why == scanplan.WhyMany:
		note = tr.T("native.repeats.tooMany", "count", scanplan.MostAdded)
	}
	address, name := c.OID, c.Text
	if f.Ignored {
		address, name = c.Muted, c.Muted
	}
	ignore := tr.T("native.repeats.ignore")
	if f.Ignored {
		ignore = tr.T("native.repeats.noLongerIgnore")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return u.rows(gtx, 3,
				func(gtx C) D {
					return kit.Flow(gtx, 10,
						th.Code(13, address, u.anon.shownAddr(f.Address)).Bold().Layout,
						th.Label(13, name, dashed(u.anon.shownHost(f.Name))).Layout)
				},
				th.Label(12, c.Muted, strings.Join(about, " · ")).Wrapped(2).Layout,
				func(gtx C) D {
					if note == "" {
						return D{}
					}
					return th.Label(12, ink, note).Wrapped(3).Layout(gtx)
				})
		}),
		layout.Rigid(layout.Spacer{Width: 10}.Layout),
		layout.Rigid(func(gtx C) D { return u.smallIcon(gtx, &r.sheet, sheetIcon, c.TextLight) }),
		layout.Rigid(layout.Spacer{Width: 8}.Layout),
		layout.Rigid(th.Button(&r.ignore, kit.Ghost, ignore).Smaller().Layout),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		only(!f.Ignored, layout.Rigid(th.Button(&r.add, kit.Tertiary, tr.T("native.repeats.add")).WithIcon("plus").Smaller().Off(u.credentialGone(f)).Layout)),
	)
}

// repeatDialogs draws what is open over the page.
func (u *ui) repeatDialogs(gtx C) {
	p := &u.network.repeats
	switch {
	case p.form != nil:
		u.repeatFormView(gtx)
	case p.asked != nil:
		a := p.asked
		u.th.Dialog(&a.dlg, u.tr.T("native.repeats.removeTitle")).WithIcon("trash-2").Wide(460).Fitted().Layout(gtx,
			func(gtx C) D {
				return layout.UniformInset(20).Layout(gtx,
					u.th.Label(13, u.th.C.Text, u.tr.T("native.repeats.removeAsk", "name", u.anon.shownText(a.name))).Wrapped(6).Layout)
			},
			func(gtx C) D {
				return u.dialogButtons(gtx,
					u.th.Button(&a.no, kit.Secondary, u.tr.T("common.cancel")),
					u.th.Button(&a.yes, kit.Danger, u.tr.T("common.delete")))
			})
	case p.history != nil:
		u.repeatHistoryView(gtx)
	}
}

func (u *ui) repeatHistoryView(gtx C) {
	p := &u.network.repeats
	h := p.history
	th, tr := u.th, u.tr
	x := p.plan(h.id)
	if x == nil {
		p.history = nil
		return
	}
	text := func(r scanplan.Run, col int) string {
		switch col {
		case 0:
			return p.moment(r.At)
		case 1:
			return u.say(repeatHows[r.How])
		case 2:
			if r.How == scanplan.Skipped || r.How == scanplan.Missed {
				return tr.T("native.repeats.times", "count", max(1, r.Times))
			}
			if r.How == scanplan.Failed {
				return u.runWhy(r.Why)
			}
			said := u.runSaid(r)
			if r.How == scanplan.Stopped {
				_, said, _ = strings.Cut(said, " · ")
			}
			return said
		case 3:
			if r.Took <= 0 {
				return "-"
			}
			if r.Took < time.Minute { // a tenth of a second is close enough
				return strconv.FormatFloat(max(0.1, r.Took.Seconds()), 'f', 1, 64) + " s"
			}
			return lengthText(r.Took)
		}
		return ""
	}
	th.Dialog(&h.dlg, tr.T("native.repeats.historyOf", "name", u.planName(x.Plan))).WithIcon("history").Wide(820).Layout(gtx,
		func(gtx C) D {
			return layout.UniformInset(16).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(th.Label(12, th.C.Muted, tr.T("native.repeats.historyHint", "count", scanplan.RunsKept)).Wrapped(3).Layout),
					layout.Rigid(layout.Spacer{Height: 10}.Layout),
					layout.Flexed(1, th.Table(&h.table, kit.TableModel{
						Columns: []kit.TableColumn{
							{Title: tr.T("native.repeats.colWhen"), Width: 120},
							{Title: tr.T("native.repeats.colHow"), Width: 130},
							{Title: tr.T("native.repeats.colFound"), Width: 320, Grow: 1},
							{Title: tr.T("native.repeats.colTook"), Width: 90, End: true},
						},
						Rows:    len(x.Runs),
						Version: int(p.now.Rev),
						Key:     func(i int) any { return x.Runs[i].At },
						Text:    func(i, col int) string { return text(x.Runs[i], col) },
						SortKey: func(i, col int) string {
							switch col {
							case 0:
								return x.Runs[i].At.UTC().Format(time.RFC3339)
							case 3:
								return strconv.FormatInt(1e15+int64(x.Runs[i].Took), 10)
							}
							return text(x.Runs[i], col)
						},
						Cell: func(gtx C, i, col int) D {
							ink := th.C.Text
							if col == 1 {
								ink = u.runColour(x.Runs[i])
							}
							return th.Label(13, ink, text(x.Runs[i], col)).Layout(gtx)
						},
					}).Layout),
				)
			})
		},
		func(gtx C) D { return u.dialogButtons(gtx, th.Button(&h.close, kit.Secondary, tr.T("common.close"))) })
}

// repeatFormView is the dialog that has a scan repeated.
func (u *ui) repeatFormView(gtx C) {
	p := &u.network.repeats
	f := p.form
	th, tr := u.th, u.tr
	c := th.C
	is, ok := f.plan(u.network.profiles)
	title, icon := tr.T("native.repeats.newTitle"), "timer"
	if f.was.ID != "" {
		title, icon = tr.T("native.repeats.editTitle"), "pencil"
	}
	communities, ticked := 0, 0
	checks := []func(C) D{}
	for _, pr := range append([]app.ProfileRef{{Version: u.network.defaults}}, u.network.profiles...) {
		b := f.asks[pr.ID]
		if b == nil {
			b = new(widget.Bool)
			f.asks[pr.ID] = b
		}
		name := pr.Name
		if pr.ID == "" {
			name = tr.T("profiles.useDefault")
		}
		if b.Value {
			ticked++
			if pr.Version != "v3" {
				communities++
			}
		}
		checks = append(checks, th.Checkbox(b, name+" · "+pr.Version).Layout)
	}
	var whens, timeouts, groups []string
	for _, w := range everies() {
		whens = append(whens, u.often(w))
	}
	for _, s := range f.timeouts {
		timeouts = append(timeouts, strconv.Itoa(s)+"s")
	}
	for _, g := range f.groups {
		groups = append(groups, g.Name)
	}
	hint := func(s string, warn bool) layout.Widget {
		if s == "" {
			return func(gtx C) D { return D{} }
		}
		if warn {
			return u.note(s, true)
		}
		return th.Label(12, c.Muted, s).Wrapped(5).Layout
	}
	size, wrong := "", false
	switch {
	case strings.TrimSpace(f.cidr.Text()) == "":
	case f.size == 0:
		size, wrong = tr.T("native.repeats.badNetwork"), true
	default:
		size = tr.T("native.repeats.addresses", "count", f.size)
	}
	inClear := ""
	switch {
	case communities > 0 && communities < ticked:
		inClear = tr.T("native.repeats.inClear", "count", communities)
	case communities > 0:
		inClear = tr.T("native.repeats.inClearAll", "count", communities)
	}
	none := ""
	if ticked == 0 {
		none = tr.T("native.repeats.noIdentifiers")
	}
	what := tr.T("native.repeats.approveHint")
	if is.Add {
		what = tr.T("native.repeats.addHint", "count", scanplan.MostAdded)
	}
	rows := []layout.Widget{
		func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("common.name"), th.Field(&f.name, "").Layout, ""),
				func(gtx C) D {
					return u.labelled(gtx, tr.T("native.repeats.network"), func(gtx C) D {
						return u.rows(gtx, 4, th.Field(&f.cidr, tr.T("discovery.cidrPlaceholder")).Code().Layout, hint(size, wrong))
					})
				})
		},
		func(gtx C) D {
			return u.labelled(gtx, tr.T("profiles.identifiers"), func(gtx C) D {
				return u.rows(gtx, 6, func(gtx C) D { return kit.Flow(gtx, 14, checks...) }, hint(inClear, true), hint(none, true))
			})
		},
		func(gtx C) D {
			return u.labelled(gtx, tr.T("native.repeats.when"), func(gtx C) D {
				items := []func(C) D{th.Select(&f.when, whens...).Wide(230).Layout}
				if is.When.Every == 0 {
					items = append(items, th.Label(13, c.TextLight, tr.T("native.repeats.at")).Layout, th.Field(&f.at, "HH:MM").Code().Wide(90).Layout)
				}
				items = append(items, th.Label(12, c.Muted, tr.T("native.repeats.zone", "zone", p.now.Zone)).Layout)
				_, good := dayTimeOf(f.at.Text())
				bad := ""
				if is.When.Every == 0 && !good {
					bad = tr.T("native.repeats.badTime")
				}
				return u.rows(gtx, 6, func(gtx C) D { return kit.Flow(gtx, 10, items...) }, hint(bad, true))
			})
		},
		func(gtx C) D {
			return u.labelled(gtx, tr.T("native.repeats.newDevices"), func(gtx C) D {
				return u.rows(gtx, 6,
					th.Segmented(&f.add, tr.T("native.repeats.approve"), tr.T("native.repeats.addThem")).Layout,
					hint(what, false))
			})
		},
		func(gtx C) D {
			return u.formGrid(gtx,
				u.fld(tr.T("native.repeats.group"), th.Select(&f.group, groups...).Layout, ""),
				u.fld(tr.T("native.repeats.timeout"), th.Select(&f.timeout, timeouts...).Layout, ""))
		},
		th.Checkbox(&f.once, tr.T("native.repeats.alsoNow")).Layout,
		hint(u.repeatsWhere(), false),
	}
	if f.problem != "" {
		rows = append(rows, hint(f.problem, true))
	}
	th.Dialog(&f.dlg, title).WithIcon(icon).Wide(720).Fitted().Layout(gtx,
		func(gtx C) D {
			return material.List(th.Material(), &f.list).Layout(gtx, 1, func(gtx C, _ int) D {
				return layout.Inset{Left: 20, Right: 20, Top: 14, Bottom: 14}.Layout(gtx, func(gtx C) D { return u.rows(gtx, 13, rows...) })
			})
		},
		func(gtx C) D {
			said := tr.T("common.save")
			if f.busy {
				said = tr.T("common.working")
			}
			return u.dialogButtons(gtx,
				th.Button(&f.close, kit.Secondary, tr.T("common.cancel")),
				th.Button(&f.save, kit.Primary, said).Off(f.busy || !ok))
		})
}

// repeatsWhere says where they are done.
func (u *ui) repeatsWhere() string {
	if u.team.now.Joined {
		return u.tr.T("native.repeats.whereServer")
	}
	return u.tr.T("native.repeats.whereHere")
}

// repeatButton is beside Scan.
func (u *ui) repeatButton() func(C) D {
	p := &u.network.repeats
	b := u.th.Button(&p.create, kit.Secondary, u.tr.T("native.repeats.repeat")).WithIcon("timer")
	if p.earlier {
		return u.notFor(&p.create, u.reason(team.Earlier), b.Off(true).Layout)
	}
	return u.forRole(&p.create, accounts.Admin, b)
}
