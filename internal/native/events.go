package native

import (
	"encoding/json"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"gioui.org/op"
	"gioui.org/widget"

	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/theme"
)

// eventsSource is what the Events tab asks of the journal: the methods the
// webview's eventsStore calls, by the same names.
type eventsSource interface {
	EventsQuery(filter events.Filter) (events.Page, error)
	EventsPayload(id string) (string, error)
	EventsCounts() (events.Counts, error)
	EventsAck(ids []string) error
	EventsAckAll(filter events.Filter) error
	EventsDelete(ids []string) error
	EventsClear() error
	// TakeEvents has whoever is here see to those of them that held still has, on a
	// server, or nobody, and gives how many.
	TakeEvents(ids []string, held string, mine bool) (int, error)
}

// The journal's vocabulary as EventsPanel.svelte lists it, each with the key
// that names it: every key the window asks for is a literal.
var (
	eventCategories = []string{"trap", "threshold", "reachability", "system"}
	eventSeverities = []string{"critical", "major", "minor", "warning", "info"}
	categoryKeys    = map[string]string{
		"trap":         "events.category.trap",
		"threshold":    "events.category.threshold",
		"reachability": "events.category.reachability",
		"system":       "events.category.system",
	}
	severityKeys = map[string]string{
		"critical": "events.severity.critical",
		"major":    "events.severity.major",
		"minor":    "events.severity.minor",
		"warning":  "events.severity.warning",
		"info":     "events.severity.info",
	}
)

// vocabulary is a word of the journal in the window's language, or as Go
// wrote it when no key names it.
func (u *ui) vocabulary(keys map[string]string, word string) string {
	if k, ok := keys[word]; ok {
		return u.tr.T(k)
	}
	return word
}

const (
	// eventsPageSize is the webview's limit.
	eventsPageSize = 100
	// maxLiveEvents bounds what the live tail adds, as MAX_LIVE_ITEMS does:
	// it grows at whatever rate the network sends. Load more does not.
	maxLiveEvents = 2000
	// searchPause is how long the search waits for typing to stop.
	searchPause = 400 * time.Millisecond
)

// severityColour is the stylesheet's .event-row.sev-* border: X.733's
// three alarms in their colours, a warning muted, information none.
func severityColour(c kit.Colours, sev string) (color.NRGBA, bool) {
	switch sev {
	case "critical":
		return c.Reads(kit.RGB(0xd03b3b), theme.GraphicRatio), true
	case "major":
		return c.Reads(kit.RGB(0xec835a), theme.GraphicRatio), true
	case "minor":
		return c.Reads(kit.RGB(0xfab219), theme.GraphicRatio), true
	case "warning":
		return c.Muted, true
	}
	return color.NRGBA{}, false
}

// eventRow is what a row of the list keeps between frames.
type eventRow struct {
	// line is what the keyboard goes to where there is nothing to tick.
	line              kit.Stop
	sel, payload, ack widget.Clickable
	ask, try, take    widget.Clickable
	askTip, tryTip    kit.Tip
	srcTip, oidTip    kit.Tip
	sumTip, sevTip    kit.Tip
	heldTip           kit.Tip
	payloadTip        kit.Tip
	ackTip, takeTip   kit.Tip
	byTip             kit.Tip
	incident          widget.Clickable
}

// eventsPage is EventsPanel.svelte's state and eventsStore's.
type eventsPage struct {
	items   []events.Event
	total   int
	next    int64 // the keyset cursor: 0 is the end
	loading bool
	// shown is whether the tab was open last frame; filter is what the list
	// was asked for, and gen tells an answer to an older question.
	shown  bool
	filter events.Filter
	gen    int
	counts events.Counts
	// done says that something was done to events by whomever, looking that what became
	// of those listed is being read, and looked when it was last asked for.
	done, looking bool
	looked        time.Time

	search   widget.Editor
	typedAt  time.Time
	searched string
	cats     [4]widget.Clickable
	catOn    map[string]bool
	sevs     [5]widget.Clickable
	minSev   string
	unacked  widget.Bool
	taken    kit.Select // who sees to them, on a server (takenOf)
	ackAll   widget.Clickable
	export   widget.Clickable
	clearAll widget.Clickable
	loadMore widget.Clickable
	bulkAck  widget.Clickable
	bulkTake widget.Clickable
	bulkDel  widget.Clickable
	// What is ticked opens an incident, goes into one, or out of it (incidents.go).
	bulkIncident, bulkInto, bulkOut widget.Clickable
	// incident keeps the events of one, 0 for all.
	incident     int64
	incidentGone widget.Clickable
	// maintenance keeps those one had not sent, nil for all.
	maintenance     *maintenance.Run
	maintenanceGone widget.Clickable
	selected        map[string]bool
	rowsState       map[string]*eventRow
	list            kit.Rows

	// payload is the raw notification a row opened, in its dialog.
	payload     *widget.Editor
	payloadDlg  kit.Dialog
	payloadDone widget.Clickable

	clearAsked bool
	clearDlg   kit.Dialog
	clearYes   widget.Clickable
	clearNo    widget.Clickable

	// names are the loaded MIBs' names for the OIDs shown, made again when
	// the MIBs are.
	names     map[string]oidShown
	namesFrom map[string]*mib.Node
}

// oidShown is resolveOidDisplay's answer: the name, and the tooltip's lines.
type oidShown struct {
	name, tip string
}

// Who sees to the events listed, as the filter offers it: whoever or nobody, nobody,
// or whoever is here.
const (
	takenByNobody = 1 + iota
	takenByMe
	takenChoices
)

// filterNow is the filter the controls describe, as EventsPanel builds it: me is who
// is here, on a server.
func (p *eventsPage) filterNow(me string) events.Filter {
	f := events.Filter{MinSeverity: p.minSev, Search: strings.TrimSpace(p.search.Text()),
		UnackedOnly: p.unacked.Value, Incident: p.incident, Limit: eventsPageSize}
	if p.maintenance != nil {
		held := heldBy(p.maintenance, 0)
		f.Maintenance, f.From, f.To = held.Maintenance, held.From, held.To
	}
	for _, c := range eventCategories {
		if p.catOn[c] {
			f.Categories = append(f.Categories, c)
		}
	}
	if me != "" {
		switch p.taken.Selected {
		case takenByNobody:
			f.Untaken = true
		case takenByMe:
			f.TakenBy = me
		}
	}
	return f
}

// row is the state a row keeps, made the first time it is drawn.
func (p *eventsPage) row(id string) *eventRow {
	if p.rowsState == nil {
		p.rowsState = map[string]*eventRow{}
	}
	r := p.rowsState[id]
	if r == nil {
		r = &eventRow{}
		p.rowsState[id] = r
	}
	return r
}

// reload asks for the newest page of the filter the controls describe, and
// the counts with it; the selection goes, as reload() drops it.
func (u *ui) reloadEvents() {
	p := &u.events
	p.filter = p.filterNow(u.team.now.Name)
	p.searched = p.filter.Search
	p.selected, p.done = nil, false
	p.gen++
	gen, filter, src := p.gen, p.filter, u.app
	p.loading = true
	go func() {
		page, err := src.EventsQuery(filter)
		counts, cerr := src.EventsCounts()
		u.m.post(func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			if cerr == nil {
				p.counts = counts
			}
			if err != nil {
				u.failed(err)
				return
			}
			p.items, p.total, p.next = page.Items, page.Total, page.NextCursor
			p.rowsState = nil
		})
	}()
}

// moreEvents appends the next page, once at a time, without duplicating
// what the live tail added while it was asked.
func (u *ui) moreEvents() {
	p := &u.events
	if p.next == 0 || p.loading {
		return
	}
	p.loading = true
	gen, filter, src := p.gen, p.filter, u.app
	filter.BeforeSeq = p.next
	go func() {
		page, err := src.EventsQuery(filter)
		u.m.post(func() {
			if gen != p.gen {
				return
			}
			p.loading = false
			if err != nil {
				u.failed(err)
				return
			}
			seen := map[string]bool{}
			for _, e := range p.items {
				seen[e.ID] = true
			}
			for _, e := range page.Items {
				if !seen[e.ID] {
					p.items = append(p.items, e)
				}
			}
			if page.Total > 0 {
				p.total = page.Total
			}
			p.next = page.NextCursor
		})
	}()
}

// eventsAsked is how many events are asked for by name in one question: as many as one
// answers.
const eventsAsked = 500

// eventsFollow reads what became of the events listed once something was done to some of
// them, here or in another window of a server: who acknowledged one, who sees to it, or
// that it is gone. They are asked for by name and none leaves the list for the filter,
// or the rows would move under whoever is acknowledging one after the other.
func (u *ui) eventsFollow(gtx C) {
	p := &u.events
	if !p.done || p.looking || p.loading || u.away() {
		return
	}
	if wait := eventsPause - gtx.Now.Sub(p.looked); wait > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		return
	}
	p.done, p.looking, p.looked = false, true, gtx.Now
	var ids []string
	for _, e := range p.items {
		ids = append(ids, e.ID)
	}
	gen, src := p.gen, u.app
	go func() {
		now := map[string]events.Event{}
		var err error
		for some := range slices.Chunk(ids, eventsAsked) {
			var page events.Page
			if page, err = src.EventsQuery(events.Filter{IDs: some, Limit: eventsAsked}); err != nil {
				break
			}
			for _, e := range page.Items {
				now[e.ID] = e
			}
		}
		u.m.post(func() {
			p.looking = false
			if gen != p.gen {
				return // asked for again meanwhile
			}
			if err != nil {
				u.failed(err)
				return
			}
			asked := map[string]bool{}
			for _, id := range ids {
				asked[id] = true
			}
			p.items = slices.DeleteFunc(p.items, func(e events.Event) bool {
				_, there := now[e.ID]
				if gone := asked[e.ID] && !there; gone {
					delete(p.selected, e.ID)
					p.total = max(0, p.total-1)
					return true
				}
				return false
			})
			for i, e := range p.items {
				if is, ok := now[e.ID]; ok {
					p.items[i] = is
				}
			}
		})
	}()
	u.refreshCounts()
}

// refreshCounts reads the unacknowledged counts again, for the tab and the
// header.
func (u *ui) refreshCounts() {
	p := &u.events
	src := u.app
	go func() {
		if c, err := src.EventsCounts(); err == nil {
			u.m.post(func() { p.counts = c })
		}
		u.m.refreshHead()
	}()
}

// journal runs one of the journal's writes away from the window, then does
// what follows it: a reload, or the counts read again. What was marked at once is
// given as it was before, for when it is refused.
func (u *ui) journal(write func(eventsSource) error, reload bool, was ...events.Event) {
	src, gen := u.app, u.events.gen
	go func() {
		err := write(src)
		u.m.post(func() {
			if err != nil {
				u.failed(err)
				u.events.done = true // it may have been done all the same
				if gen == u.events.gen {
					u.putBack(was)
				}
			}
			switch {
			case u.away(): // it is all read again when the server is back
				return
			case reload:
				u.reloadEvents()
			default:
				u.refreshCounts()
			}
			u.m.refreshHead()
		})
	}()
}

// putBack shows events as they were: a server that is away cannot be asked what became
// of them, and one acknowledged on this screen alone would be nobody's to see to. One
// that was taken out of the list has its place in it again, from the newest.
func (u *ui) putBack(was []events.Event) {
	p := &u.events
	for _, e := range was {
		i := slices.IndexFunc(p.items, func(o events.Event) bool { return o.Seq <= e.Seq })
		if i >= 0 && p.items[i].ID == e.ID {
			p.items[i] = e
			continue
		}
		if i < 0 {
			i = len(p.items)
		}
		p.items = slices.Insert(p.items, i, e)
		p.total++
	}
}

// listed are those of some events the list has, as they are now.
func (u *ui) listed(ids []string) (was []events.Event) {
	on := map[string]bool{}
	for _, id := range ids {
		on[id] = true
	}
	for _, e := range u.events.items {
		if on[e.ID] {
			was = append(was, e)
		}
	}
	return was
}

// ackEvents acknowledges events, marked at once as the store marks them.
func (u *ui) ackEvents(ids []string) {
	if len(ids) == 0 {
		return
	}
	p := &u.events
	was := u.listed(ids)
	on := map[string]bool{}
	for _, id := range ids {
		on[id] = true
	}
	for i := range p.items {
		if on[p.items[i].ID] {
			p.items[i].Acked = true
		}
	}
	u.journal(func(s eventsSource) error { return s.EventsAck(ids) }, false, was...)
}

// takeEvents has whoever is here see to some events, or nobody when mine is false:
// marked at once as well.
func (u *ui) takeEvents(ids []string, mine bool) {
	if len(ids) == 0 {
		return
	}
	p := &u.events
	was := u.listed(ids)
	held := map[string][]string{} // by whom, as they are shown
	for _, e := range was {
		held[e.TakenBy] = append(held[e.TakenBy], e.ID)
	}
	by, at := "", ""
	if mine {
		by, at = u.team.now.Name, time.Now().UTC().Format(time.RFC3339)
	}
	for i := range p.items {
		if e := &p.items[i]; slices.Contains(ids, e.ID) {
			e.TakenBy, e.TakenAt = by, at
		}
	}
	u.journal(func(s eventsSource) error {
		n := 0
		for by, ids := range held {
			done, err := s.TakeEvents(ids, by, mine)
			if err != nil {
				return err
			}
			n += done
		}
		if n < len(was) {
			u.m.tell(message{key: "native.taken.tooLate"}, kit.StateWarn)
			u.m.onEvent("event:changed")
		}
		return nil
	}, false, was...)
}

// deleteEvents removes events from the journal, and from the list at once.
func (u *ui) deleteEvents(ids []string) {
	if len(ids) == 0 {
		return
	}
	p := &u.events
	was := u.listed(ids)
	on := map[string]bool{}
	for _, id := range ids {
		on[id] = true
	}
	kept := p.items[:0]
	for _, e := range p.items {
		if !on[e.ID] {
			kept = append(kept, e)
		}
	}
	p.items = kept
	p.total = max(p.total-len(ids), len(kept))
	u.journal(func(s eventsSource) error { return s.EventsDelete(ids) }, false, was...)
}

// readEvent reads an "event:new" payload as the renderer reads it.
func readEvent(data any) (events.Event, error) {
	var e events.Event
	raw, err := json.Marshal(data)
	if err == nil {
		err = json.Unmarshal(raw, &e)
	}
	if err == nil && e.ID == "" {
		err = fmt.Errorf("an event with no id")
	}
	return e, err
}

// liveMatches is matchesFilter, with the two conditions it leaves to the
// next reload — the severity and the search, as the SQL reads them — so the
// list never disagrees with its own filter.
func liveMatches(e events.Event, f events.Filter) bool {
	if len(f.Categories) > 0 && !contains(f.Categories, e.Category) {
		return false
	}
	if f.UnackedOnly && e.Acked {
		return false
	}
	if f.SessionID != "" && e.SessionID != f.SessionID {
		return false
	}
	if f.Incident != 0 && e.Incident != f.Incident {
		return false // it comes into one a moment after it is journalled, and is read then
	}
	if f.Maintenance != 0 {
		return false // whether a rule would have sent it is known a moment later too
	}
	if f.TakenBy != "" && e.TakenBy != f.TakenBy || f.Untaken && e.TakenBy != "" {
		return false
	}
	if len(f.IDs) > 0 && !slices.Contains(f.IDs, e.ID) {
		return false
	}
	if f.MinSeverity != "" && events.ParseSeverity(e.Severity) < events.ParseSeverity(f.MinSeverity) {
		return false
	}
	// SQLite's LIKE folds ASCII letters, as containsFold does once the term
	// is in lower case.
	if s := strings.ToLower(f.Search); s != "" && !containsFold(e.Summary, s) && !containsFold(e.Source, s) && !containsFold(e.OID, s) {
		return false
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// eventsArrived takes what the journal wrote since the last frame: a major
// or critical one is said, as eventsStore's announce says it, and each is
// added to the list when the list is the newest page of a filter it matches.
func (u *ui) eventsArrived(gtx C, in []events.Event) {
	if len(in) > 0 {
		u.eventsMoved()
	}
	p := &u.events
	if tabs[u.tab.Selected].id != tabEvents {
		// Opened again, the tab asks for the newest page again.
		p.shown = false
	}
	for _, e := range in {
		if !e.Acked {
			p.counts.Unacked++
			if e.Maintenance == 0 && (e.Severity == "major" || e.Severity == "critical") {
				u.announce(gtx, u.eventTitle(e), kit.StateBad)
			}
		}
		if !p.shown || p.loading || !liveMatches(e, p.filter) {
			continue
		}
		dup := false
		for _, x := range p.items {
			if x.ID == e.ID {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		p.items = append([]events.Event{e}, p.items...)
		p.total++
		if len(p.items) > maxLiveEvents {
			// The cursor follows what is kept, or Load more would resume
			// below the events just dropped.
			p.items = p.items[:maxLiveEvents]
			if s := p.items[len(p.items)-1].Seq; s != 0 {
				p.next = s
			}
		}
	}
}

// journalFollowed takes what was done to the journal since the last frame, by whomever:
// what each page shows of it is read again.
func (u *ui) journalFollowed(gtx C) {
	done, another := u.m.takeDone()
	if done || another {
		u.eventsMoved()
	}
	p := &u.events
	p.done = p.done || done
	if u.m.takeIncidents() {
		u.incidents.stale, p.done = true, true
	}
	if another {
		u.incidents.stale, u.incidents.earlier = true, false
		// What was journalled meanwhile was told to nobody here.
		u.watching.curves.forget()
		if tabs[u.tab.Selected].id == tabEvents && p.shown {
			u.reloadEvents()
		}
		u.history.shown = false // read again if it is what is shown
	}
	if u.m.takeMaintenances() {
		u.maint.stale = true
	}
	if another {
		u.maint.stale, u.maint.earlier = true, false
	}
	if u.snapshotStarted() { // before, there is no supervision to ask
		u.incidentsFollow(gtx)
		u.maintenanceFollow(gtx)
	}
	if tabs[u.tab.Selected].id == tabEvents && p.shown {
		u.eventsFollow(gtx)
	}
}

// eventTitle is renderTitle: the stored key in the window's language, so an
// event recorded a year ago reads right in a language added since, or the
// English written when it was recorded.
//
// In Anonymous Mode the params are masked before they are interpolated, and
// the English fallback with them: the stored params carry the address, and
// every title key names it ("{target} stopped responding").
func (u *ui) eventTitle(e events.Event) string {
	if u.anon.on {
		params := make(map[string]any, len(e.Params))
		for k, v := range e.Params {
			if s, ok := v.(string); ok {
				v = u.anon.param(k, s)
			}
			params[k] = v
		}
		e.Params, e.Summary = params, u.anon.text(e.Summary)
	}
	return eventTitleIn(u.tr, e)
}

// eventTime is formatTimestamp: the day and the time, as the webview writes
// them whatever the language.
func eventTime(ts string) string { return eventAt(ts, "02/01/2006 15:04:05") }

// eventMinute is the same to the minute.
func eventMinute(ts string) string { return eventAt(ts, "02/01/2006 15:04") }

func eventAt(ts, format string) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ts
	}
	return t.Local().Format(format)
}

// oidShownFor is resolveOidDisplay over the panel's tree: the nearest node
// that names the OID, with the instance after it when the node is one an
// instance can follow; the OID itself when nothing does.
func (u *ui) oidShownFor(oid string) oidShown {
	p := &u.events
	if p.namesFrom == nil || len(p.namesFrom) != len(u.mib.byOID) {
		p.names, p.namesFrom = map[string]oidShown{}, u.mib.byOID
	}
	if s, ok := p.names[oid]; ok {
		return s
	}
	clean := strings.TrimPrefix(oid, ".")
	shown := oidShown{name: clean, tip: oid}
	parts := strings.Split(clean, ".")
	for end := len(parts); end > 0; end-- {
		n := u.mib.byOID[strings.Join(parts[:end], ".")]
		if n == nil {
			continue
		}
		index := strings.Join(parts[end:], ".")
		if index != "" && n.MibType != "Scalar" && n.MibType != "Column" && n.Syntax == "" {
			break
		}
		shown.name = n.Name
		if index != "" {
			shown.name += "." + index
		}
		lines := []string{shown.name, oid, u.mib.pathOf(n)}
		var meta []string
		for _, m := range []string{n.Syntax, n.MibType, n.Access} {
			if m != "" {
				meta = append(meta, m)
			}
		}
		if len(meta) > 0 {
			lines = append(lines, strings.Join(meta, " · "))
		}
		if d := strings.TrimSpace(n.Description); d != "" {
			if r := []rune(d); len(r) > 260 {
				d = strings.TrimRight(string(r[:260]), " \t\n") + "…"
			}
			lines = append(lines, "", d)
		}
		shown.tip = strings.Join(lines, "\n")
		break
	}
	p.names[oid] = shown
	return shown
}

// openPayload reads the raw notification an event kept, for its dialog.
func (u *ui) openPayload(id string) {
	src := u.app
	p := &u.events
	go func() {
		body, err := src.EventsPayload(id)
		u.m.post(func() {
			if err != nil {
				u.failed(err)
				return
			}
			ed := &widget.Editor{ReadOnly: true}
			ed.SetText(body)
			p.payload = ed
		})
	}()
}

// eventsUpdate reads what was done on the tab since the last frame.
func (u *ui) eventsUpdate(gtx C) {
	u.labelsFollow(gtx)
	p := &u.events
	if !p.shown {
		p.shown = true
		u.reloadEvents()
	}
	if p.catOn == nil {
		p.catOn = map[string]bool{}
	}
	for i, c := range eventCategories {
		if p.cats[i].Clicked(gtx) {
			p.catOn[c] = !p.catOn[c]
			u.reloadEvents()
		}
	}
	for i, s := range eventSeverities {
		if p.sevs[i].Clicked(gtx) {
			if p.minSev == s {
				p.minSev = ""
			} else {
				p.minSev = s
			}
			u.reloadEvents()
		}
	}
	if p.unacked.Update(gtx) {
		u.reloadEvents()
	}
	if p.taken.Update(gtx, takenChoices) {
		u.reloadEvents()
	}
	for {
		ev, ok := p.search.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.SubmitEvent:
			u.reloadEvents()
		case widget.ChangeEvent:
			p.typedAt = gtx.Now
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(searchPause)})
		}
	}
	if !p.typedAt.IsZero() && gtx.Now.Sub(p.typedAt) >= searchPause {
		p.typedAt = time.Time{}
		if strings.TrimSpace(p.search.Text()) != p.searched {
			u.reloadEvents()
		}
	}
	if p.export.Clicked(gtx) && len(p.items) > 0 {
		u.saveExport(export{name: "snmp-events.csv", filter: csvFilter, data: []byte(eventsCSV(p.items)),
			saved: message{key: "events.exported"}})
	}
	if p.ackAll.Clicked(gtx) {
		filter := p.filter
		u.journal(func(s eventsSource) error { return s.EventsAckAll(filter) }, true)
	}
	if p.clearAll.Clicked(gtx) {
		p.clearAsked = true
	}
	if p.clearAsked {
		if p.clearDlg.Dismissed(gtx) || p.clearNo.Clicked(gtx) {
			p.clearAsked = false
		}
		if p.clearYes.Clicked(gtx) {
			p.clearAsked = false
			u.journal(func(s eventsSource) error {
				err := s.EventsClear()
				if err == nil {
					u.m.tell(message{key: "events.cleared"}, kit.StateGood)
				}
				return err
			}, true)
		}
	}
	if p.loadMore.Clicked(gtx) {
		u.moreEvents()
	}
	if p.bulkAck.Clicked(gtx) {
		u.ackEvents(p.selectedIDs())
		p.selected = nil
	}
	if p.bulkTake.Clicked(gtx) {
		ids := p.selectedIDs()
		u.takeEvents(ids, !u.mineAll(ids))
		p.selected = nil
	}
	if p.bulkIncident.Clicked(gtx) {
		u.newIncident(u.listed(p.selectedIDs()))
	}
	if p.bulkInto.Clicked(gtx) {
		u.openInto()
	}
	if p.bulkOut.Clicked(gtx) {
		ids := p.selectedIDs()
		if in := oneIncident(u.listed(ids)); in > 0 {
			u.leaveIncident(in, ids)
			p.selected = nil
		}
	}
	if p.incidentGone.Clicked(gtx) {
		p.incident = 0
		u.reloadEvents()
	}
	if p.maintenanceGone.Clicked(gtx) {
		p.maintenance = nil
		u.reloadEvents()
	}
	if p.bulkDel.Clicked(gtx) {
		u.deleteEvents(p.selectedIDs())
		p.selected = nil
	}
	for _, e := range p.items {
		r := p.rowsState[e.ID]
		if r == nil {
			continue
		}
		if r.sel.Clicked(gtx) {
			if p.selected == nil {
				p.selected = map[string]bool{}
			}
			if p.selected[e.ID] {
				delete(p.selected, e.ID)
			} else {
				p.selected[e.ID] = true
			}
		}
		if r.payload.Clicked(gtx) && e.PayloadSize > 0 {
			u.openPayload(e.ID)
		}
		if r.ack.Clicked(gtx) && !e.Acked {
			u.ackEvents([]string{e.ID})
		}
		if r.take.Clicked(gtx) {
			u.takeEvents([]string{e.ID}, !u.mine(e))
		}
		if r.incident.Clicked(gtx) && e.Incident > 0 {
			u.openIncident(e.Incident)
		}
		if r.ask.Clicked(gtx) {
			u.askAboutEvent(e)
		}
		if r.try.Clicked(gtx) {
			u.openRuleTester(nil, &e)
		}
	}
	if p.payload != nil && (p.payloadDlg.Dismissed(gtx) || p.payloadDone.Clicked(gtx)) {
		p.payload = nil
	}
}

// mine says whoever is here sees to an event, and mineAll to all of these.
func (u *ui) mine(e events.Event) bool {
	return e.TakenBy != "" && e.TakenBy == u.team.now.Name
}

func (u *ui) mineAll(ids []string) bool {
	return !slices.ContainsFunc(u.events.items, func(e events.Event) bool { return slices.Contains(ids, e.ID) && !u.mine(e) })
}

// selectedIDs are the rows ticked, in the list's order.
func (p *eventsPage) selectedIDs() []string {
	var ids []string
	for _, e := range p.items {
		if p.selected[e.ID] {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

// eventsCSV is EventsPanel.svelte's exportCsv: the events listed, one a line.
func eventsCSV(items []events.Event) string {
	lines := []string{"timestamp,severity,category,kind,source,oid,summary"}
	for _, e := range items {
		lines = append(lines, csvRow(e.Ts, e.Severity, e.Category, e.Kind, e.Source, e.OID, e.Summary))
	}
	return strings.Join(lines, "\n")
}
