package native

import (
	"cmp"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
)

const (
	// maintenancesRead is how many of those that are over are read at a time.
	maintenancesRead = 100
	// maintenanceAlerts is how many of the alerts of one are listed beside it.
	maintenanceAlerts = 6
	// maintainedShown is how many devices are.
	maintainedShown = 30

	maintenancePaneWidth unit.Dp = 430
)

// Where one stands.
const (
	maintNow = iota
	maintPlanned
	maintOff
	maintOver
)

// maintenanceIs is what is said of one, and maintenanceStates of all that are so.
var maintenanceIs = []message{maintNow: {key: "native.maint.state.now"}, maintPlanned: {key: "native.maint.is.planned"},
	maintOff: {key: "native.maint.is.off"}, maintOver: {key: "native.maint.is.over"}}

var maintenanceStates = []message{maintNow: {key: "native.maint.state.now"}, maintPlanned: {key: "native.maint.state.planned"},
	maintOff: {key: "native.maint.state.off"}, maintOver: {key: "native.maint.state.over"}}

// maintenanceKey names a line of the list: a time one is, by when it began, or a window that
// is to come.
type maintenanceKey struct{ window, began int64 }

func maintenanceRun(r maintenance.Run) maintenanceKey {
	return maintenanceKey{r.Window, r.Start.Unix()}
}

// maintenanceRow is one of them: a run, or a window.
type maintenanceRow struct {
	run    *maintenance.Run
	window *maintenance.Listed
}

func (r maintenanceRow) key() maintenanceKey {
	if r.run != nil {
		return maintenanceRun(*r.run)
	}
	return maintenanceKey{window: r.window.Number}
}

func (r maintenanceRow) state() int {
	switch {
	case r.run != nil && r.run.Over:
		return maintOver
	case r.run != nil:
		return maintNow
	case r.window.Off:
		return maintOff
	}
	return maintPlanned
}

func (r maintenanceRow) reason() string {
	if r.run != nil {
		return r.run.Reason
	}
	return r.window.Reason
}

func (r maintenanceRow) devices() ([]maintenance.Device, int) {
	if r.run != nil {
		return r.run.Devices, r.run.Others
	}
	return r.window.Devices, r.window.Others
}

// maintenanceList is all of them, in the place of the journal.
type maintenanceList struct {
	back, make, more widget.Clickable
	chips            [4]widget.Clickable
	on               [4]bool // none for all
	table            kit.Table

	// shown is the one beside the list, and alerts what it kept from being sent.
	shown  maintenanceKey
	alerts events.Page
	alone  bool // it has the place of the list, where there is no room for both
	side   edged
	scroll widget.List

	close, extend, end, change, journal widget.Clickable
	dots                                widget.Clickable
	menu                                kit.Menu
	items                               []maintenanceItem
}

// maintenanceItem is an entry of the menu of the one shown.
type maintenanceItem struct {
	kit.MenuItem
	do func()
}

// allMaintenances shows them in the place of the journal.
func (u *ui) allMaintenances() {
	if u.maint.all == nil {
		l := &maintenanceList{}
		l.scroll.Axis = layout.Vertical
		u.maint.all = l
	}
	u.incidents.all = nil
	u.closeIncident()
	u.maint.again()
}

// showMaintenance shows one beside the list.
func (u *ui) showMaintenance(k maintenanceKey) {
	l := u.maint.all
	if l == nil || l.shown == k {
		return
	}
	l.shown, l.alerts = k, events.Page{}
	l.scroll.Position = layout.Position{}
	l.menu.Close()
	u.maint.again()
}

// rows are those the chips keep: in progress, then to come, the first first, then over.
func (l *maintenanceList) rows(p *maintenancePage) (out []maintenanceRow, counts [4]int) {
	var all []maintenanceRow
	running := map[int64]bool{}
	for i := range p.page.Now {
		running[p.page.Now[i].Window] = true
		all = append(all, maintenanceRow{run: &p.page.Now[i]})
	}
	var windows []maintenanceRow
	for i := range p.page.Windows {
		w := &p.page.Windows[i]
		if running[w.Number] && w.Next.IsZero() && !w.Off {
			continue // its only time is now
		}
		windows = append(windows, maintenanceRow{window: w})
	}
	slices.SortStableFunc(windows, func(a, b maintenanceRow) int {
		return cmp.Or(cmp.Compare(a.state(), b.state()), a.window.Next.From.Compare(b.window.Next.From))
	})
	all = append(all, windows...)
	for i := range p.page.Past {
		all = append(all, maintenanceRow{run: &p.page.Past[i]})
	}
	any := l.on == [4]bool{}
	for _, r := range all {
		counts[r.state()]++
		if any || l.on[r.state()] {
			out = append(out, r)
		}
	}
	counts[maintOver] = p.page.Total
	return out, counts
}

// of is one of them by its key, empty for one there is no more.
func (l *maintenanceList) of(p *maintenancePage, k maintenanceKey) maintenanceRow {
	for _, runs := range [][]maintenance.Run{p.page.Now, p.page.Past} {
		for i := range runs {
			if maintenanceRun(runs[i]) == k {
				return maintenanceRow{run: &runs[i]}
			}
		}
	}
	for i := range p.page.Windows {
		if k.began == 0 && p.page.Windows[i].Number == k.window {
			return maintenanceRow{window: &p.page.Windows[i]}
		}
	}
	return maintenanceRow{}
}

// windowOf is the window a line is a time of, nil when it is no more.
func (p *maintenancePage) windowOf(r maintenanceRow) *maintenance.Listed {
	if r.window != nil {
		return r.window
	}
	if r.run == nil {
		return nil
	}
	i := slices.IndexFunc(p.page.Windows, func(w maintenance.Listed) bool { return w.Number == r.run.Window })
	if i < 0 {
		return nil
	}
	return &p.page.Windows[i]
}

func (u *ui) maintenanceListUpdate(gtx C) {
	p := &u.maint
	l := p.all
	if l == nil {
		return
	}
	if i, ok := l.menu.Chosen(); ok && i < len(l.items) && l.items[i].do != nil {
		l.items[i].do()
		return
	}
	if l.back.Clicked(gtx) {
		p.all = nil
		return
	}
	if l.make.Clicked(gtx) {
		u.planMaintenance(true)
	}
	for i := range l.chips {
		if l.chips[i].Clicked(gtx) {
			l.on[i] = !l.on[i]
		}
	}
	if l.more.Clicked(gtx) {
		p.limit += maintenancesRead
		p.again()
	}
	rows, _ := l.rows(p)
	for _, ev := range l.table.Update(gtx) {
		if ev.Kind == kit.TableClick && ev.Row >= 0 && ev.Row < len(rows) {
			u.showMaintenance(rows[ev.Row].key())
		}
	}
	r := l.of(p, l.shown)
	switch {
	case l.shown.window == 0:
	case l.close.Clicked(gtx):
		l.shown = maintenanceKey{}
	case r.run != nil && l.extend.Clicked(gtx):
		u.extendMaintenance(*r.run)
	case r.run != nil && l.end.Clicked(gtx):
		u.endMaintenance(r.run.Window)
	case r.run != nil && l.journal.Clicked(gtx):
		u.heldInJournal(r.run)
	case l.change.Clicked(gtx):
		if w := p.windowOf(r); w != nil && r.state() != maintOver {
			u.changeMaintenance(w.Window)
		} else {
			u.againMaintenance(r)
		}
	case l.dots.Clicked(gtx):
		l.items = u.maintenanceActions(r)
		l.menu.Open(u.th)
	}
}

// heldInJournal shows the alerts one kept from being sent, in the journal.
func (u *ui) heldInJournal(r *maintenance.Run) {
	run := *r
	u.maint.all = nil
	u.events.maintenance = &run
	u.reloadEvents()
}

// maintenanceActions is what there is to do with the one shown, past what its buttons are.
func (u *ui) maintenanceActions(r maintenanceRow) (list []maintenanceItem) {
	tr := u.tr
	w := u.maint.windowOf(r)
	add := func(glyph, label string, off bool, do func()) {
		list = append(list, maintenanceItem{kit.MenuItem{Label: label, Icon: glyph, Off: off}, do})
	}
	if w != nil && r.state() == maintNow {
		add("pencil", tr.T("native.maint.change"), false, func() { u.changeMaintenance(w.Window) })
	}
	if r.state() != maintOver {
		add("copy", tr.T("native.maint.duplicate"), false, func() { u.againMaintenance(r) })
	}
	if w == nil || r.state() == maintOver {
		return list
	}
	if w.Again != maintenance.Once || w.Off {
		label, glyph := tr.T("common.disable"), "eye-off"
		if w.Off {
			label, glyph = tr.T("common.enable"), "check"
		}
		add(glyph, label, false, func() {
			is := w.Window
			is.Off = !is.Off
			u.toMaintenances(func(s maintenanceSource) error { _, err := s.SaveMaintenance(is); return err }, nil)
		})
	}
	list = append(list, maintenanceItem{MenuItem: kit.MenuItem{Line: true}})
	add("trash-2", tr.T("common.delete")+"…", r.state() == maintNow || !u.may(accounts.Admin), func() { u.maint.remove = &maintenanceRemoval{of: w.Window} })
	return list
}

// maintenanceItems is the menu as it was when it was opened.
func (u *ui) maintenanceItems() []kit.MenuItem {
	out := make([]kit.MenuItem, len(u.maint.all.items))
	for i, it := range u.maint.all.items {
		out[i] = it.MenuItem
	}
	return out
}

// --- Drawn ---

// maintenancesView is the list, with the one looked into at its right.
func (u *ui) maintenancesView(gtx C) D {
	l := u.maint.all
	size := gtx.Constraints.Max
	if l.shown.window == 0 {
		return u.maintenanceListView(gtx)
	}
	if l.alone = size.X < gtx.Dp(journalBesidePane+minIncidentPane); l.alone {
		return u.maintenancePaneView(gtx)
	}
	room := size.X - gtx.Dp(journalBesidePane)
	l.side.update(gtx, maintenancePaneWidth, minIncidentPane, maxIncidentPane, gtx.Metric.PxToDp(room), true)
	right := l.side.widthIn(gtx, maintenancePaneWidth, room)
	gap := gtx.Dp(12)
	dims := layout.Flex{}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return u.maintenanceListView(gtx)
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints = layout.Exact(image.Pt(right-gap, size.Y))
			return u.maintenancePaneView(gtx)
		}))
	l.side.between(gtx, u.th, size.X-right+gap/2, size.Y, right)
	return dims
}

// showNumbered shows the one that has a number: in progress, else planned, else the last time
// it was.
func (u *ui) showNumbered(number int64) {
	p := &u.maint
	u.allMaintenances()
	k := maintenanceKey{window: number}
	for _, runs := range [][]maintenance.Run{p.page.Now, p.page.Past} {
		if i := slices.IndexFunc(runs, func(r maintenance.Run) bool { return r.Window == number }); i >= 0 {
			if runs[i].Over && slices.ContainsFunc(p.page.Windows, func(w maintenance.Listed) bool { return w.Number == number }) {
				break
			}
			k = maintenanceRun(runs[i])
			break
		}
	}
	u.showMaintenance(k)
}

func (u *ui) maintenanceListView(gtx C) D {
	p := &u.maint
	l := p.all
	th, tr := u.th, u.tr
	c := th.C
	rows, counts := l.rows(p)
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(th.Button(&l.back, kit.Ghost, tr.T("native.incidents.journal")).WithIcon("chevron-left").Smaller().Layout),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Rigid(th.Label(17, c.Text, tr.T("native.maint.title")).Bold().Layout),
				layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
				layout.Rigid(u.forRole(&l.make, accounts.Operator, th.Button(&l.make, kit.Primary, tr.T("native.maint.plan")).WithIcon("plus"))))
		}), gap,
		layout.Rigid(func(gtx C) D {
			var chips []func(C) D
			for i := range l.chips {
				if i != maintOff || counts[i] > 0 {
					chips = append(chips, th.Chip(&l.chips[i], u.say(maintenanceStates[i])+" "+strconv.Itoa(counts[i])).On(l.on[i]).Layout)
				}
			}
			return kit.Flow(gtx, 8, chips...)
		}), gap,
		layout.Flexed(1, func(gtx C) D { return u.maintenanceTable(gtx, rows) }),
		layout.Rigid(func(gtx C) D {
			if !p.page.More || !l.on[maintOver] && l.on != [4]bool{} {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, th.Button(&l.more, kit.Tertiary, tr.T("events.loadMore")).Smaller().Off(p.asking).Layout)
		}))
}

func (u *ui) maintenanceTable(gtx C, rows []maintenanceRow) D {
	p := &u.maint
	l := p.all
	th, tr := u.th, u.tr
	c := th.C
	if len(rows) == 0 {
		said := tr.T("common.loading")
		switch {
		case p.earlier:
			said = u.refusal(team.Earlier.Code)
		case p.known && l.on == [4]bool{}:
			said = tr.T("native.maint.none")
		case p.known:
			said = tr.T("common.noResults")
		}
		return th.Card(gtx, 24, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, said).Wrapped(5).Layout)
		})
	}
	now := gtx.Now
	const state, why, who, when, comes, held = 0, 1, 2, 3, 4, 5
	cols := []kit.TableColumn{
		{Title: tr.T("native.maint.col.state"), ID: "state", Width: 116},
		{Title: tr.T("native.maint.reason"), ID: "why", Width: 180, Grow: 2},
		{Title: tr.T("native.maint.devices"), ID: "who", Width: 130, Grow: 1.2},
		{Title: tr.T("native.maint.when"), ID: "when", Width: 210, Grow: 1},
	}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) >= 860 { // the one shown beside says these
		cols = append(cols,
			kit.TableColumn{Title: tr.T("native.maint.again"), ID: "again", Width: 150, Grow: 0.6},
			kit.TableColumn{Title: tr.T("native.maint.col.held"), ID: "held", Width: 140, End: true})
	}
	text := func(row, col int) string {
		r := rows[row]
		switch col {
		case state:
			return u.say(maintenanceIs[r.state()])
		case why:
			return u.maintenanceReason(r.reason())
		case who:
			devices, others := r.devices()
			return u.maintainedAll(devices, others, 2)
		case when:
			switch {
			case r.run != nil && r.run.Over:
				return u.spanTime(maintenance.Span{From: r.run.Start, To: r.run.End}, now)
			case r.run != nil:
				return tr.T("native.maint.until.time", "time", u.clockTime(r.run.End, now))
			case r.window.Next.IsZero():
				return "-"
			}
			return u.spanTime(r.window.Next, now)
		case comes:
			if w := p.windowOf(r); w != nil {
				return u.againText(w.Window)
			}
			return "-"
		}
		if r.run == nil {
			return "-"
		}
		return strconv.Itoa(r.run.Held)
	}
	for i := range rows {
		if rows[i].key() == l.shown {
			l.table.Select(i)
		}
	}
	return th.Table(&l.table, kit.TableModel{
		Columns: cols, Rows: len(rows), Version: p.rev,
		Key:  func(row int) any { return rows[row].key() },
		Text: text,
		SortKey: func(row, col int) string {
			r := rows[row]
			switch col {
			case state:
				return strconv.Itoa(r.state())
			case when:
				if r.run != nil {
					return r.run.Start.UTC().Format(time.RFC3339)
				}
				return r.window.Next.From.UTC().Format(time.RFC3339)
			}
			return text(row, col)
		},
		Cell: func(gtx C, row, col int) D {
			s, ink := text(row, col), c.TextLight
			switch st := rows[row].state(); {
			case col == state && st == maintNow:
				return u.wrenchTag(gtx, s)
			case col == state && st == maintPlanned:
				ink = c.Text
			case col == state:
				ink = c.Muted
			case col == why:
				return th.Label(13, c.Text, s).Bold().Layout(gtx)
			}
			return th.Label(13, ink, s).Layout(gtx)
		},
	}).Layout(gtx)
}

// maintenancePaneView is the one looked into: until when, where its devices stand, and what
// nobody was sent.
func (u *ui) maintenancePaneView(gtx C) D {
	p := &u.maint
	l := p.all
	th, tr := u.th, u.tr
	c := th.C
	r := l.of(p, l.shown)
	gtx.Constraints.Min = gtx.Constraints.Max
	return th.Card(gtx, 0, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		if r.run == nil && r.window == nil {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 10, Right: 8}.Layout(gtx, func(gtx C) D {
						return layout.E.Layout(gtx, th.IconButton(&l.close, "x").Smaller().Layout)
					})
				}),
				layout.Flexed(1, func(gtx C) D {
					return layout.Center.Layout(gtx, th.Label(13, c.Muted, tr.T("native.maint.gone")).Wrapped(4).Layout)
				}))
		}
		_, others := r.devices()
		may := u.canMaintain() && others == 0 // one that is also of devices they do not see is not theirs to change
		parts := u.maintenanceParts(r, gtx.Now)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 10, Left: 14, Right: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Start}.Layout(gtx,
						only(l.alone, layout.Rigid(th.IconButton(&l.close, "chevron-left").Smaller().Layout)),
						only(l.alone, layout.Rigid(layout.Spacer{Width: 8}.Layout)),
						layout.Flexed(1, func(gtx C) D {
							return u.rows(gtx, 3, th.Label(15, c.Text, u.maintenanceReason(r.reason())).Bold().Wrapped(3).Layout,
								th.Label(12, c.Muted, u.maintenanceMeta(r)).Wrapped(2).Layout)
						}),
						only(may && r.state() != maintOver, layout.Rigid(th.IconButton(&l.dots, "ellipsis").Smaller().Layout)),
						only(!l.alone, layout.Rigid(th.IconButton(&l.close, "x").Smaller().Layout)))
				})
			}),
			layout.Rigid(th.Rule),
			layout.Flexed(1, func(gtx C) D {
				return material.List(th.Material(), &l.scroll).Layout(gtx, 1, func(gtx C, _ int) D {
					return layout.UniformInset(14).Layout(gtx, func(gtx C) D { return u.rows(gtx, 11, parts...) })
				})
			}),
			only(may, layout.Rigid(th.Rule)),
			only(may, layout.Rigid(func(gtx C) D {
				return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
					switch r.state() {
					case maintNow:
						return u.dialogButtons(gtx, th.Button(&l.extend, kit.Tertiary, tr.T("native.maint.extend")),
							th.Button(&l.end, kit.Primary, tr.T("native.maint.endNow")).WithIcon("check"))
					case maintOver:
						return u.dialogButtons(gtx, th.Button(&l.change, kit.Tertiary, tr.T("native.maint.planAgain")).WithIcon("copy"))
					}
					return u.dialogButtons(gtx, th.Button(&l.change, kit.Tertiary, tr.T("native.maint.change")).WithIcon("pencil"))
				})
			})))
	})
}

// maintenanceMeta is what is said of one under its reason: how it comes again, and by whom it
// was planned.
func (u *ui) maintenanceMeta(r maintenanceRow) string {
	said, by := "", ""
	if w := u.maint.windowOf(r); w != nil {
		said, by = u.againText(w.Window), w.By
	}
	if r.run != nil {
		by = r.run.By
	}
	if by != "" {
		by = u.tr.T("native.maint.by", "name", u.person(by))
	}
	if said != "" && by != "" {
		return said + " · " + by
	}
	return said + by
}

// workedAndCut are the devices that are worked on, and those that are no more than cut off.
func workedAndCut(list []maintenance.Device) (worked, cut []maintenance.Device) {
	for _, d := range list {
		if d.Why == maintenance.Cut {
			cut = append(cut, d)
		} else {
			worked = append(worked, d)
		}
	}
	return worked, cut
}

// nearView says which ports of other devices go down with those of one.
func (u *ui) nearView(near []maintenance.Near) []layout.Widget {
	if len(near) == 0 {
		return nil
	}
	const named = 8
	var said []string
	for _, n := range near[:min(named, len(near))] {
		said = append(said, u.tr.T("native.outage.portsOf", "name", u.maintained(maintenance.Device{Address: n.Address, Name: n.Name}), "count", len(n.Ports)))
	}
	text := strings.Join(said, ", ")
	if more := len(near) - named; more > 0 {
		text = u.tr.T("native.maint.andMore", "names", text, "count", more)
	}
	return []layout.Widget{
		func(gtx C) D { return layout.Inset{Top: 7}.Layout(gtx, u.grpHead(u.tr.T("native.outage.ports"))) },
		u.th.Label(12, u.th.C.Muted, text).Wrapped(6).Layout,
	}
}

func (u *ui) maintenanceParts(r maintenanceRow, now time.Time) []layout.Widget {
	l := u.maint.all
	th, tr := u.th, u.tr
	c := th.C
	head := func(bold, under string) layout.Widget {
		return func(gtx C) D {
			return u.tinted(gtx, c.Accent, func(gtx C) D {
				lines := []layout.Widget{th.Label(14, c.Text, bold).Bold().Wrapped(2).Layout}
				if under != "" {
					lines = append(lines, th.Label(12, c.TextLight, under).Wrapped(3).Layout)
				}
				return u.rows(gtx, 3, lines...)
			})
		}
	}
	part := func(title string) layout.Widget {
		return func(gtx C) D { return layout.Inset{Top: 7}.Layout(gtx, u.grpHead(title)) }
	}
	devices, others := r.devices()
	unseen := func(rows []layout.Widget) []layout.Widget {
		if others == 0 {
			return rows
		}
		return append(rows, th.Label(12, c.Muted, tr.T("native.maint.unseen", "count", others)).Wrapped(2).Layout)
	}
	if r.window != nil {
		var parts []layout.Widget
		switch w := r.window; {
		case w.Off:
			parts = append(parts, head(tr.T("native.maint.isOff"), ""))
		default:
			zone := ""
			if z := zoneOf(w.Zone); w.Next.From.In(z).Format("15:04") != w.Next.From.Local().Format("15:04") {
				zone = tr.T("native.maint.says.zone", "zone", w.Zone)
			}
			parts = append(parts, head(tr.T("native.maint.next", "time", u.spanTime(w.Next, now)), zone))
		}
		worked, cut := workedAndCut(devices)
		names := func(title string, list []maintenance.Device) {
			if len(list) > 0 {
				parts = append(parts, part(title), th.Label(13, c.Text, u.maintainedAll(list, 0, maintainedShown)).Wrapped(20).Layout)
			}
		}
		names(tr.T("native.maint.devices"), worked)
		names(tr.T("native.outage.with"), cut)
		return append(unseen(parts), u.nearView(r.window.Near)...)
	}
	run := r.run
	var parts []layout.Widget
	if run.Over {
		under := ""
		switch {
		case run.Moved() && run.End.Before(run.Planned):
			under = tr.T("native.maint.endedEarly")
		case run.Moved():
			under = tr.T("native.maint.extended")
		}
		if under != "" && run.MovedBy != "" {
			under += " · " + u.person(run.MovedBy)
		}
		parts = append(parts, head(u.spanTime(maintenance.Span{From: run.Start, To: run.End}, now), under))
	} else {
		parts = append(parts, head(tr.T("native.maint.inProgress", "time", u.clockTime(run.End, now)),
			tr.T("native.maint.began", "time", u.clockTime(run.Start, now), "left", lengthShort(max(run.End.Sub(now), time.Second)))))
	}
	title := tr.T("native.maint.stand")
	if run.Over {
		title = tr.T("native.maint.stood")
	}
	parts = append(parts, part(title))
	// Those that are not back first, each with what began last.
	left := map[string]events.Event{}
	for _, e := range run.Left {
		if address, its := run.Takes(e); its {
			left[address] = e
		}
	}
	line := func(good bool, name, said string) layout.Widget {
		return func(gtx C) D {
			mark, ink := targetAnswers, c.TextLight
			if !good {
				mark, ink = targetSilent, c.Bad
			}
			return layout.Flex{Alignment: layout.Start}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 3}.Layout(gtx, func(gtx C) D { return u.targetMark(gtx, mark) })
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Flexed(1, func(gtx C) D {
					if good {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, th.Label(13, c.Text, name).Medium().Layout),
							layout.Rigid(th.Label(12, ink, said).Layout))
					}
					return u.rows(gtx, 1, th.Label(13, c.Text, name).Medium().Layout, th.Label(12, ink, said).Wrapped(2).Layout)
				}))
		}
	}
	worked, cut := workedAndCut(devices)
	known := slices.Concat(worked, cut)
	for _, n := range run.Near {
		known = append(known, maintenance.Device{Address: n.Address, Name: n.Name})
	}
	for _, d := range known {
		if e, there := left[d.Address]; there {
			parts = append(parts, line(false, u.maintained(d), tr.T("native.maint.since", "what", u.eventNamed(e), "time", eventAt(e.Ts, "15:04"))))
		}
	}
	if run.More > 0 {
		parts = append(parts, th.Label(12, c.Bad, tr.T("native.maint.leftMore", "count", run.More)).Layout)
	}
	well := func(title string, list []maintenance.Device) {
		list = slices.DeleteFunc(slices.Clone(list), func(d maintenance.Device) bool { _, there := left[d.Address]; return there })
		if len(list) > 0 && title != "" {
			parts = append(parts, part(title))
		}
		if len(list) > 8 {
			parts = append(parts, line(true, tr.T("native.maint.count", "count", len(list)), tr.T("native.maint.nothing")))
			return
		}
		for _, d := range list {
			parts = append(parts, line(true, u.maintained(d), tr.T("native.maint.nothing")))
		}
	}
	well("", worked)
	well(tr.T("native.outage.with"), cut)
	parts = append(unseen(parts), u.nearView(run.Near)...)
	parts = append(parts, part(tr.T("native.maint.notSentCount", "count", run.Held)))
	if run.Held == 0 {
		return append(parts, th.Label(12, c.Muted, tr.T("native.maint.nothingHeld")).Wrapped(2).Layout)
	}
	for _, e := range l.alerts.Items {
		parts = append(parts, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Dp(48)
					return th.Label(12, c.Muted, eventAt(e.Ts, "15:04")).Layout(gtx)
				}),
				layout.Flexed(1, th.Label(12, c.Text, u.eventNamed(e)).Wrapped(2).Layout))
		})
	}
	return append(parts, func(gtx C) D { return u.textLink(gtx, &l.journal, 12, tr.T("native.maint.seeInJournal")) })
}
