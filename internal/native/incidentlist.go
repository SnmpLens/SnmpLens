package native

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// incidentList is all of them, in the place of the journal.
type incidentList struct {
	page    incidents.Page
	known   bool
	loading bool
	gen     int
	rev     int

	back, make, export, more widget.Clickable
	search                   widget.Editor
	typedAt                  time.Time
	searched                 string
	on                       map[string]bool // the statuses kept, none for all
	chips                    map[string]*widget.Clickable
	severity, category       kit.Select
	assignee                 kit.Select
	// device keeps those of one, "" for all.
	device     string
	deviceGone widget.Clickable
	table      kit.Table
}

const incidentPageSize = 200

// allIncidents shows them in the place of the journal, or the journal again.
func (u *ui) allIncidents() {
	l := &incidentList{on: map[string]bool{}, chips: map[string]*widget.Clickable{}}
	l.search.SingleLine, l.search.Submit = true, true
	for _, s := range incidents.Statuses {
		l.chips[s] = &widget.Clickable{}
	}
	u.incidents.all = l
	u.maint.all = nil
	u.askAllIncidents(false)
}

// incidentFilter is what the controls of the list say.
func (u *ui) incidentFilter(l *incidentList) incidents.Filter {
	f := incidents.Filter{Search: strings.TrimSpace(l.search.Text()), Device: l.device, Limit: incidentPageSize}
	for _, s := range incidents.Statuses {
		if l.on[s] {
			f.Statuses = append(f.Statuses, s)
		}
	}
	if at := l.severity.Selected; at > 0 {
		f.MinSeverity = eventSeverities[at-1]
	}
	if at := l.category.Selected; at > 0 {
		f.Category = eventCategories[at-1]
	}
	switch at := l.assignee.Selected; {
	case !u.team.now.Joined || at == 0:
	case at == 1:
		f.Unassigned = true
	case at-2 < len(u.incidents.people):
		f.Assignee = u.incidents.people[at-2]
	}
	if f.Search != "" {
		// The names of the devices are this window's.
		words := strings.ToLower(f.Search)
		for address, name := range u.traps.labels {
			if strings.Contains(strings.ToLower(name), words) {
				f.Labelled = append(f.Labelled, address)
			}
		}
		slices.Sort(f.Labelled)
		f.Labelled = f.Labelled[:min(len(f.Labelled), 200)]
	}
	return f
}

// askAllIncidents reads the first page of what the list keeps, or the next.
func (u *ui) askAllIncidents(more bool) {
	l := u.incidents.all
	f := u.incidentFilter(l)
	l.searched = f.Search
	if more {
		if l.loading || !l.page.More || len(l.page.Items) == 0 {
			return
		}
		f.Before = l.page.Items[len(l.page.Items)-1].Number
	} else if n := len(l.page.Items); n > f.Limit {
		f.Limit = min(n, 500) // as many as are listed
	}
	l.gen++
	l.loading = true
	gen, src := l.gen, incidentSource(u.app)
	go func() {
		page, err := src.Incidents(f)
		u.m.post(func() {
			if l.gen != gen {
				return
			}
			l.loading = false
			if err != nil {
				u.failed(err)
				return
			}
			if more {
				page.Items = append(slices.Clone(l.page.Items), page.Items...)
			}
			l.page, l.known = page, true
			l.rev++
		})
	}()
}

func (u *ui) incidentListUpdate(gtx C) {
	p := &u.incidents
	l := p.all
	if l == nil {
		return
	}
	if l.back.Clicked(gtx) {
		p.all = nil
		return
	}
	if l.make.Clicked(gtx) {
		u.newIncident(nil)
	}
	again := false
	for _, s := range incidents.Statuses {
		if l.chips[s].Clicked(gtx) {
			l.on[s], again = !l.on[s], true
		}
	}
	again = l.severity.Update(gtx, 1+len(eventSeverities)) || again
	again = l.category.Update(gtx, 1+len(eventCategories)) || again
	if u.team.now.Joined {
		again = l.assignee.Update(gtx, 2+len(p.people)) || again
	}
	if l.deviceGone.Clicked(gtx) {
		l.device, again = "", true
	}
	for {
		ev, ok := l.search.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.SubmitEvent:
			again = true
		case widget.ChangeEvent:
			l.typedAt = gtx.Now
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(searchPause)})
		}
	}
	if !l.typedAt.IsZero() && gtx.Now.Sub(l.typedAt) >= searchPause {
		l.typedAt = time.Time{}
		again = again || strings.TrimSpace(l.search.Text()) != l.searched
	}
	if again {
		l.page.Items = nil // from the first page
		u.askAllIncidents(false)
	}
	if l.more.Clicked(gtx) {
		u.askAllIncidents(true)
	}
	if l.export.Clicked(gtx) {
		u.exportIncidents()
	}
	for _, ev := range l.table.Update(gtx) {
		if ev.Kind == kit.TableClick && ev.Row >= 0 && ev.Row < len(l.page.Items) {
			u.openIncident(l.page.Items[ev.Row].Number)
		}
	}
}

// exportIncidents writes all that the list keeps, the pages not read yet included.
func (u *ui) exportIncidents() {
	l := u.incidents.all
	f := u.incidentFilter(l)
	src := incidentSource(u.app)
	head := []string{"number", "title", "device", "severity", "status", "assignee", "events", "began", "ended", "lasted_seconds", "resolution"}
	go func() {
		var list []incidents.Incident
		for {
			page, err := src.Incidents(f)
			if err != nil {
				u.failed(err)
				return
			}
			list = append(list, page.Items...)
			if !page.More || len(page.Items) == 0 {
				break
			}
			f.Before = page.Items[len(page.Items)-1].Number
		}
		u.m.post(func() {
			now := time.Now()
			lines := []string{csvRow(head...)}
			for _, i := range list {
				lines = append(lines, csvRow(strconv.FormatInt(i.Number, 10), u.incidentTitle(i), u.incidentDevice(i.Device), i.Severity, i.Status,
					u.anon.shownSecret(i.Assignee), strconv.Itoa(i.Events), cmpOr(i.FirstAt, i.OpenedAt), i.EndedAt,
					strconv.FormatInt(int64(i.Lasted(now)/time.Second), 10), u.anon.shownText(i.Resolution)))
			}
			u.saveExport(export{name: "incidents-" + fileStamp(now) + ".csv", filter: csvFilter, data: []byte(strings.Join(lines, "\n"))})
		})
	}()
}

// incidentListView is the list: its filters over a table.
func (u *ui) incidentListView(gtx C) D {
	p := &u.incidents
	l := p.all
	th, tr := u.th, u.tr
	c := th.C
	gap := layout.Rigid(layout.Spacer{Height: 10}.Layout)
	head := func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.Button(&l.back, kit.Ghost, tr.T("native.incidents.journal")).WithIcon("chevron-left").Smaller().Layout),
			layout.Rigid(layout.Spacer{Width: 10}.Layout),
			layout.Rigid(th.Label(17, c.Text, tr.T("native.incidents.title")).Bold().Layout),
			layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
			layout.Rigid(th.Button(&l.export, kit.Tertiary, tr.T("common.export")).WithIcon("download").Off(len(l.page.Items) == 0).Layout),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(u.forRole(&l.make, accounts.Operator, th.Button(&l.make, kit.Primary, tr.T("native.incidents.new")).WithIcon("plus"))))
	}
	severities, sources := []string{tr.T("native.incidents.anySeverity")}, []string{tr.T("native.incidents.anySource")}
	for _, s := range eventSeverities {
		severities = append(severities, tr.T("native.incidents.atLeast", "severity", u.vocabulary(severityKeys, s)))
	}
	for _, s := range eventCategories {
		sources = append(sources, u.vocabulary(categoryKeys, s))
	}
	filters := func(gtx C) D {
		var items []func(C) D
		for _, s := range incidents.Statuses {
			items = append(items, th.Chip(l.chips[s], u.say(incidentWords[s])+" "+strconv.Itoa(l.page.Counts[s])).On(l.on[s]).Layout)
		}
		items = append(items, th.Select(&l.severity, severities...).Wide(190).Called(tr.T("native.incidents.col.severity")).Layout, th.Select(&l.category, sources...).Wide(170).Called(tr.T("native.plan.col.kind")).Layout)
		if u.team.now.Joined {
			names := []string{tr.T("native.incidents.anyAssignee"), tr.T("native.incidents.nobody")}
			for _, name := range p.people {
				names = append(names, u.person(name))
			}
			items = append(items, th.Select(&l.assignee, names...).Wide(180).Called(tr.T("native.incidents.col.assignee")).Layout)
		}
		if l.device != "" {
			items = append(items, th.Chip(&l.deviceGone, u.incidentDevice(l.device)).On(true).WithIcon("x").Layout)
		}
		return kit.Flow(gtx, 8, items...)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(head), gap,
		layout.Rigid(th.Field(&l.search, tr.T("native.incidents.search")).WithIcon("search").Layout), gap,
		layout.Rigid(filters), gap,
		layout.Flexed(1, u.incidentTable),
		layout.Rigid(func(gtx C) D {
			if !l.page.More {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, th.Button(&l.more, kit.Tertiary, tr.T("events.loadMore")).Smaller().Off(l.loading).Layout)
		}))
}

// The columns of the table of incidents.
const (
	incNumber = iota
	incTitle
	incDevice
	incSeverity
	incStatus
	incAssignee
	incEvents
	incBegan
	incLasted
)

func (u *ui) incidentTable(gtx C) D {
	p := &u.incidents
	l := p.all
	th, tr := u.th, u.tr
	c := th.C
	if len(l.page.Items) == 0 {
		said := tr.T("common.loading")
		switch {
		case !l.known || l.loading:
		case len(l.page.Counts) == 0 || l.page.Counts[incidents.Open]+l.page.Counts[incidents.Resolved]+l.page.Counts[incidents.Closed] == 0 && p.total() == 0:
			said = tr.T("native.incidents.none")
		default:
			said = tr.T("common.noResults")
		}
		return th.Card(gtx, 24, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, th.Label(13, c.Muted, said).Wrapped(5).Layout)
		})
	}
	now := gtx.Now
	cols := []kit.TableColumn{
		{Title: tr.T("native.incidents.col.number"), ID: "number", Width: 54},
		{Title: tr.T("native.incidents.col.title"), ID: "title", Width: 170, Grow: 3},
		{Title: tr.T("native.incidents.col.device"), ID: "device", Width: 110, Grow: 1},
		{Title: tr.T("native.incidents.col.severity"), ID: "severity", Width: 100},
		{Title: tr.T("native.incidents.col.status"), ID: "status", Width: 90},
	}
	kinds := []int{incNumber, incTitle, incDevice, incSeverity, incStatus}
	if u.team.now.Joined {
		cols = append(cols, kit.TableColumn{Title: tr.T("native.incidents.col.assignee"), ID: "assignee", Width: 110})
		kinds = append(kinds, incAssignee)
	}
	if gtx.Metric.PxToDp(gtx.Constraints.Max.X) >= 900 { // the one shown beside says these
		cols = append(cols,
			kit.TableColumn{Title: tr.T("native.incidents.col.events"), ID: "events", Width: 100, End: true},
			kit.TableColumn{Title: tr.T("native.incidents.col.began"), ID: "began", Width: 140})
		kinds = append(kinds, incEvents, incBegan)
	}
	cols = append(cols, kit.TableColumn{Title: tr.T("native.incidents.col.lasted"), ID: "lasted", Width: 90, End: true})
	kinds = append(kinds, incLasted)
	text := func(row, col int) string {
		i := l.page.Items[row]
		switch kinds[col] {
		case incNumber:
			return numbered(i.Number)
		case incTitle:
			return u.incidentTitle(i)
		case incDevice:
			return dashed(u.incidentDevice(i.Device))
		case incSeverity:
			return u.vocabulary(severityKeys, i.Severity)
		case incStatus:
			return u.say(incidentWords[i.Status])
		case incAssignee:
			if i.Assignee == "" {
				return "-"
			}
			return u.person(i.Assignee)
		case incEvents:
			return strconv.Itoa(i.Events)
		case incBegan:
			return eventMinute(cmpOr(i.FirstAt, i.OpenedAt))
		}
		return lengthShort(i.Lasted(now))
	}
	return th.Table(&l.table, kit.TableModel{
		Columns: cols, Rows: len(l.page.Items), Version: l.rev,
		Key:  func(row int) any { return l.page.Items[row].Number },
		Text: text,
		SortKey: func(row, col int) string {
			i := l.page.Items[row]
			switch kinds[col] {
			case incNumber:
				return strconv.FormatInt(i.Number, 10)
			case incSeverity:
				return strconv.Itoa(int(events.ParseSeverity(i.Severity)))
			case incBegan:
				return cmpOr(i.FirstAt, i.OpenedAt)
			case incLasted:
				return strconv.FormatInt(1e12+int64(i.Lasted(now)/time.Second), 10)
			}
			return text(row, col)
		},
		Cell: func(gtx C, row, col int) D {
			ink := c.Text
			i := l.page.Items[row]
			switch kinds[col] {
			case incSeverity:
				if col, ok := severityColour(c, i.Severity); ok {
					ink = col
				}
			case incStatus:
				if i.Status != incidents.Open {
					ink = c.Good
				}
			case incNumber, incBegan, incLasted:
				ink = c.Muted
			}
			return th.Label(13, ink, text(row, col)).Layout(gtx)
		},
	}).Layout(gtx)
}
