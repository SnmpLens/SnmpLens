package native

import (
	"cmp"
	"errors"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// The incidents are in the Events tab (design/incidents.md): the open ones over the
// journal, the one somebody looks into beside it, and all of them in its place.

// incidentSource is what keeps them: the supervision this window has, or its server's.
type incidentSource interface {
	Incidents(f incidents.Filter) (incidents.Page, error)
	Incident(number int64) (incidents.Detail, error)
	OpenIncident(d incidents.Draft) (incidents.Incident, error)
	JoinIncident(number int64, ids []string) (int, error)
	LeaveIncident(number int64, ids []string) (int, error)
	ChangeIncident(number int64, edits []incidents.Edit, text string) error
	NoteIncident(number int64, text string) error
	DeleteIncident(number int64) error
	// People are the names of those one may be given to, none for somebody alone.
	People() ([]string, error)
}

const (
	// openAsked is how many open incidents are read at once, and cardsShown how many have a
	// card over the journal.
	openAsked  = 200
	cardsShown = 3
	// The width of the panel of an incident, and what the journal keeps beside it.
	incidentPaneWidth    unit.Dp = 430
	minIncidentPane      unit.Dp = 340
	maxIncidentPane      unit.Dp = 720
	journalBesidePane    unit.Dp = 600
	incidentCardMinWidth unit.Dp = 230
)

// incidentIcon is what one is drawn as.
const incidentIcon = "clipboard-list"

type incidentsPage struct {
	// of is the server they are of, "" for this computer.
	of string
	// known says that they were read, and earlier that the server is of a version that has
	// none.
	known, earlier bool
	// stale says that something was done to one by whomever, asking that they are being
	// read, and asked when they last were.
	stale, asking bool
	asked         time.Time
	here          bool // the Events tab is shown
	open          incidents.Page
	cards         map[int64]*incidentCard
	toAll, toNew  widget.Clickable

	pane  *incidentPane
	side  edged
	drops map[int64]string // the notes left unfinished

	all    *incidentList
	form   *incidentForm
	end    *incidentEnd
	remove *incidentRemoval
	// into is the menu that puts what is ticked in an open one, intoOf those it lists.
	into   kit.Menu
	intoOf []int64

	people []string
	// mine are those given to whoever is here, nil until it is known; gave those they gave
	// themselves; writing how many of this window's own changes are under way.
	mine, gave map[int64]bool
	writing    int
}

type incidentCard struct {
	click widget.Clickable
	tip   kit.Tip
}

func (p *incidentsPage) card(number int64) *incidentCard {
	if p.cards[number] == nil {
		p.cards[number] = &incidentCard{}
	}
	return p.cards[number]
}

// ever says that there is or was one.
func (p *incidentsPage) ever() bool {
	return p.known && p.total() > 0
}

func (p *incidentsPage) total() (n int) {
	for _, of := range p.open.Counts {
		n += of
	}
	return n
}

// again has them read as soon as it can be.
func (p *incidentsPage) again() { p.stale, p.asked = true, time.Time{} }

// incidentsFollow reads the incidents again once something was done to one, here or in
// another window of a server. Out of the Events tab they are read for a team alone, where
// somebody may be given one.
func (u *ui) incidentsFollow(gtx C) {
	p := &u.incidents
	if of := u.team.now.Address; p.cards == nil || p.of != of {
		*p = incidentsPage{of: of, side: p.side, stale: true, cards: map[int64]*incidentCard{}, drops: map[int64]string{}, gave: map[int64]bool{}}
	}
	here := tabs[u.tab.Selected].id == tabEvents
	if here && !p.here {
		p.again() // out of the tab they are not all read, and neither is the one shown
	}
	p.here = here
	if !p.stale || p.asking || p.earlier || u.away() || !here && !u.team.now.Joined {
		return
	}
	if wait := eventsPause - gtx.Now.Sub(p.asked); wait > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		return
	}
	p.stale, p.asking, p.asked = false, true, gtx.Now
	src, of, joined := incidentSource(u.app), p.of, u.team.now.Joined
	var shown int64
	if p.pane != nil && here {
		shown = p.pane.number
	}
	if p.all != nil && here {
		u.askAllIncidents(false)
	}
	go func() {
		open, err := src.Incidents(incidents.Filter{Statuses: []string{incidents.Open}, Limit: openAsked})
		var one incidents.Detail
		var gone error
		if err == nil && shown > 0 {
			one, gone = src.Incident(shown)
		}
		var people []string
		if err == nil && joined && here {
			people, _ = src.People() // a reader has nobody to give one to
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
				if here {
					u.failed(err)
				}
				return
			}
			before := p.open.Items
			p.open, p.known = open, true
			if people != nil {
				p.people = people
			}
			u.givenIncidents(before)
			if p.pane != nil && p.pane.number == shown {
				p.pane.take(one, gone, p.people)
				if incidentGone(gone) || gone != nil && !p.pane.known {
					p.pane.known, p.pane.why = false, u.reason(gone)
				}
			}
		})
	}()
}

// givenIncidents says which of the open ones somebody else has just given to whoever is
// here, before being those there were: one they opened themselves, in another window, is
// none.
func (u *ui) givenIncidents(before []incidents.Incident) {
	p := &u.incidents
	if !u.team.now.Joined {
		return
	}
	now := map[int64]bool{}
	for _, i := range p.open.Items {
		if i.Assignee != u.team.now.Name {
			continue
		}
		now[i.Number] = true
		own := i.OpenedBy == i.Assignee && !slices.ContainsFunc(before, func(b incidents.Incident) bool { return b.Number == i.Number })
		if p.mine != nil && !p.mine[i.Number] && !p.gave[i.Number] && !own && p.writing == 0 {
			u.m.tell(message{key: "native.incidents.given", args: []any{"number", i.Number, "title", u.anon.shownText(i.Title)}}, kit.StateWarn)
		}
	}
	p.mine, p.gave = now, map[int64]bool{}
}

// toIncidents does something to them away from the window, then reads them again. The
// window says what went wrong; then is what is left to do, on its goroutine, once it is
// known how it went.
func (u *ui) toIncidents(do func(incidentSource) error, then func(error)) {
	p := &u.incidents
	p.writing++
	src, of := incidentSource(u.app), p.of
	go func() {
		err := do(src)
		u.m.post(func() {
			if p.of != of {
				return
			}
			p.writing--
			if err != nil {
				u.failed(err)
			}
			if then != nil {
				then(err)
			}
			p.again()
			u.events.done = true // the journal says which one each event is in
		})
	}()
}

// openIncident shows one beside the journal.
func (u *ui) openIncident(number int64) {
	p := &u.incidents
	if p.pane != nil && p.pane.number == number {
		return
	}
	u.closeIncident()
	p.pane = newIncidentPane(number)
	p.pane.note.SetText(p.drops[number])
	p.again()
}

// closeIncident takes it away, keeping the note that was being written.
func (u *ui) closeIncident() {
	p := &u.incidents
	if p.pane == nil {
		return
	}
	if text := p.pane.note.Text(); strings.TrimSpace(text) != "" {
		p.drops[p.pane.number] = text
	} else {
		delete(p.drops, p.pane.number)
	}
	p.pane = nil
}

// incidentModal says that a dialog of theirs is over the page.
func (p *incidentsPage) modal() bool { return p.form != nil || p.end != nil || p.remove != nil }

func (p *incidentsPage) escape() {
	switch {
	case p.form != nil && !p.form.busy:
		p.form = nil
	case p.end != nil:
		p.end = nil
	case p.remove != nil:
		p.remove = nil
	}
}

// incidentsUpdate reads what was pressed of them since the last frame.
func (u *ui) incidentsUpdate(gtx C) {
	p := &u.incidents
	for number, c := range p.cards {
		if c.click.Clicked(gtx) {
			if p.pane != nil && p.pane.number == number {
				u.closeIncident()
			} else {
				u.openIncident(number)
			}
		}
	}
	if p.toAll.Clicked(gtx) {
		u.allIncidents()
	}
	if p.toNew.Clicked(gtx) {
		u.newIncident(nil)
	}
	if p.into.IsOpen() {
		p.into.Update(gtx, u.intoItems())
	}
	if i, ok := p.into.Chosen(); ok && i < len(p.intoOf) {
		u.joinIncident(p.intoOf[i], u.events.selectedIDs())
	}
	u.incidentPaneUpdate(gtx)
	u.incidentListUpdate(gtx)
	u.incidentFormUpdate(gtx)
	u.incidentEndUpdate(gtx)
	if r := p.remove; r != nil {
		switch {
		case r.dlg.Dismissed(gtx) || r.no.Clicked(gtx):
			p.remove = nil
		case r.yes.Clicked(gtx):
			p.remove = nil
			u.toIncidents(func(s incidentSource) error { return s.DeleteIncident(r.of.Number) }, func(err error) {
				if err == nil && p.pane != nil && p.pane.number == r.of.Number {
					p.pane = nil
					delete(p.drops, r.of.Number)
				}
			})
		}
	}
}

// joinIncident puts events in an open one, and shows it.
func (u *ui) joinIncident(number int64, ids []string) {
	if len(ids) == 0 {
		return
	}
	u.events.selected = nil
	u.toIncidents(func(s incidentSource) error { _, err := s.JoinIncident(number, ids); return err }, func(err error) {
		if err == nil {
			u.openIncident(number)
		}
	})
}

// leaveIncident takes events out of the one they are in.
func (u *ui) leaveIncident(number int64, ids []string) {
	if len(ids) == 0 {
		return
	}
	u.toIncidents(func(s incidentSource) error { _, err := s.LeaveIncident(number, ids); return err }, nil)
}

// oneIncident is the incident all these events are in, 0 when there is no such one.
func oneIncident(list []events.Event) int64 {
	if len(list) == 0 {
		return 0
	}
	for _, e := range list[1:] {
		if e.Incident != list[0].Incident {
			return 0
		}
	}
	return list[0].Incident
}

// severe are the open ones, the worst first, then those something happened in last.
func (p *incidentsPage) severe() []incidents.Incident {
	list := slices.Clone(p.open.Items)
	slices.SortStableFunc(list, func(a, b incidents.Incident) int {
		return cmp.Or(cmp.Compare(events.ParseSeverity(b.Severity), events.ParseSeverity(a.Severity)),
			strings.Compare(cmp.Or(b.LastAt, b.OpenedAt), cmp.Or(a.LastAt, a.OpenedAt)))
	})
	return list
}

// incidentTitle is one's title as drawn.
func (u *ui) incidentTitle(i incidents.Incident) string { return u.anon.shownText(i.Title) }

// incidentDevice is the name of the device one is about.
func (u *ui) incidentDevice(address string) string {
	if address == "" {
		return ""
	}
	return u.anon.shownTarget(u.traps.labels, address)
}

// lengthShort is how long something lasted in its two largest units.
func lengthShort(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(max(int(d.Round(time.Second)/time.Second), 1)) + "s"
	}
	if d >= time.Hour {
		d = d.Truncate(time.Minute)
	}
	parts := strings.Fields(lengthText(d))
	return strings.Join(parts[:min(2, len(parts))], " ")
}

func numbered(number int64) string { return "#" + strconv.FormatInt(number, 10) }

// incidentMeta is what is said of one under its title: its number, its device, how many
// events, for how long.
func (u *ui) incidentMeta(i incidents.Incident, now time.Time) string {
	parts := []string{numbered(i.Number)}
	if i.Device != "" {
		parts = append(parts, u.incidentDevice(i.Device))
	}
	parts = append(parts, u.tr.T("native.incidents.events", "count", i.Events), lengthShort(i.Lasted(now)))
	return strings.Join(parts, " · ")
}

// incidentsStrip is what is over the journal: how many are open, the way to all of them,
// and a card for the worst.
func (u *ui) incidentsStrip(gtx C) D {
	p := &u.incidents
	if !p.known {
		return D{}
	}
	th, tr := u.th, u.tr
	c := th.C
	n := p.open.Counts[incidents.Open]
	head := func(gtx C) D {
		label := th.Label(13, c.TextLight, tr.T("native.incidents.openCount", "count", n)).Medium()
		if n > 0 {
			label = th.Label(14, c.Text, tr.T("native.incidents.openCount", "count", n)).Bold()
		}
		link := func(gtx C) D { return D{} }
		switch {
		case p.total() > 0:
			link = th.Button(&p.toAll, kit.Ghost, tr.T("native.incidents.all", "count", p.total())).Smaller().Layout
		case u.may(accounts.Operator):
			link = th.Button(&p.toNew, kit.Ghost, tr.T("native.incidents.new")).WithIcon("plus").Smaller().Layout
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Flexed(1, label.Layout),
			only(u.maint.known, layout.Rigid(th.Button(&u.maint.toAll, kit.Ghost, tr.T("native.maint.title")).WithIcon(maintenanceIcon).Smaller().Layout)),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(link))
	}
	if n == 0 {
		return head(gtx)
	}
	list := p.severe()
	fit := int(gtx.Metric.PxToDp(gtx.Constraints.Max.X) / incidentCardMinWidth)
	list = list[:min(len(list), max(1, min(cardsShown, fit)))]
	return u.rows(gtx, 6, head, func(gtx C) D {
		var row []layout.FlexChild
		for at, i := range list {
			if at > 0 {
				row = append(row, layout.Rigid(layout.Spacer{Width: 10}.Layout))
			}
			row = append(row, layout.Flexed(1, func(gtx C) D { return u.incidentCardView(gtx, i) }))
		}
		return layout.Flex{}.Layout(gtx, row...)
	})
}

// incidentCardView is one of them: its severity, its title, where it stands, who is on it.
func (u *ui) incidentCardView(gtx C, i incidents.Incident) D {
	p := &u.incidents
	th, tr := u.th, u.tr
	c := th.C
	st := p.card(i.Number)
	meta, ink := u.incidentMeta(i, gtx.Now), c.Muted
	if quiet := i.Quiet(gtx.Now); quiet > 0 {
		meta, ink = numbered(i.Number)+" · "+tr.T("native.incidents.quiet", "time", lengthShort(quiet.Truncate(24*time.Hour))), c.Warn
	}
	shown := p.pane != nil && p.pane.number == i.Number
	return st.click.Layout(gtx, func(gtx C) D {
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Left: 14, Right: 12, Top: 9, Bottom: 9}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return u.rows(gtx, 3,
				th.Label(13, c.Text, u.incidentTitle(i)).Bold().Layout,
				func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, th.Label(12, ink, meta).Layout),
						layout.Rigid(func(gtx C) D {
							if i.RecoveredAt == "" {
								return D{}
							}
							return layout.Inset{Left: 8}.Layout(gtx, th.Label(12, c.Good, tr.T("native.incidents.recovered")).Medium().Layout)
						}),
						only(u.team.now.Joined, layout.Rigid(func(gtx C) D {
							name, ink := tr.T("native.incidents.nobody"), c.Muted
							if i.Assignee != "" {
								name, ink = u.person(i.Assignee), c.TextLight
							}
							gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(110))
							return layout.Inset{Left: 8}.Layout(gtx, th.Label(12, ink, name).Medium().Layout)
						})))
				})
		})
		call := m.Stop()
		r := image.Rectangle{Max: dims.Size}
		kit.Fill(gtx, c.Card, r, gtx.Dp(6))
		if st.click.Hovered() {
			kit.Fill(gtx, c.Hover(), r, gtx.Dp(6))
		}
		edge := c.Border
		if shown {
			edge = c.Accent
		}
		kit.Outline(gtx, edge, r, gtx.Dp(6), gtx.Dp(1))
		if col, ok := severityColour(c, i.Severity); ok {
			kit.Fill(gtx, col, image.Rect(0, gtx.Dp(7), gtx.Dp(3), r.Max.Y-gtx.Dp(7)), gtx.Dp(1))
		}
		call.Add(gtx.Ops)
		if gtx.Focused(&st.click) {
			kit.FocusRing(gtx, th, dims.Size, gtx.Dp(6))
		}
		return dims
	})
}

// incidentWords are the statuses.
var incidentWords = map[string]message{
	incidents.Open:     {key: "native.incidents.status.open"},
	incidents.Resolved: {key: "native.incidents.status.resolved"},
	incidents.Closed:   {key: "native.incidents.status.closed"},
}

// incidentGone says that somebody deleted it, or that whoever is here no longer sees it.
func incidentGone(err error) bool {
	var c interface{ ErrorCode() string }
	return errors.As(err, &c) && c.ErrorCode() == incidents.ErrGone.ErrorCode()
}
