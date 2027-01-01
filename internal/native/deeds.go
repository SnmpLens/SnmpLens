package native

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
)

// The proposals about what SnmpLens itself keeps and does: an incident, devices to watch, a
// plan, the simulated devices (internal/agent, offers.go). Each is one deed, and the card
// (proposal.go) is the same for all.

// deed is what such a proposal comes to. It is worked out here from the proposal alone, by
// the rule the agent's process answered it with: what is shown is what will be done.
type deed interface {
	// title is what the card is called, with its icon.
	title(u *ui) (said, glyph string)
	// prepare works it out, then calls ready on the window's goroutine, with why it cannot
	// be done.
	prepare(u *ui, ready func(error))
	rows(u *ui) []layout.Widget
	// button is what does it, and barred why whoever is here may not, "" when they may.
	button(u *ui) (label, barred string)
	// do does it, then calls done the same way with what to say of it.
	do(u *ui, done func(said string, err error))
	// after leads to what was done, "" for nowhere.
	after(u *ui) (label string, open func())
	// named is what the agent knows it by.
	named() string
}

// deedOf reads a call as one of them, nil when it is not or cannot be read.
func deedOf(tool, input string) (d deed, summary string) {
	read := func(in interface{ Check() error }) bool {
		return json.Unmarshal([]byte(input), in) == nil && in.Check() == nil
	}
	switch tool {
	case agent.ToolProposeIncident:
		if in := (&agent.IncidentProposal{}); read(in) {
			return &incidentDeed{in: *in}, in.Summary
		}
	case agent.ToolProposeMaintain:
		if in := (&agent.MaintenanceProposal{}); read(in) {
			return &maintainDeed{in: *in}, in.Summary
		}
	case agent.ToolProposeWatch:
		if in := (&agent.WatchProposal{}); read(in) {
			return &watchDeed{in: *in}, in.Summary
		}
	case agent.ToolProposePlan:
		if in := (&agent.PlanProposal{}); read(in) {
			return &planDeed{in: *in}, in.Summary
		}
	case agent.ToolProposeCables:
		if in := (&agent.CablesProposal{}); read(in) {
			return &cablesDeed{in: *in}, in.Summary
		}
	case agent.ToolProposeSimulated:
		if in := (&agent.SimulatorProposal{}); read(in) {
			return &simDeed{in: *in}, in.Summary
		}
	}
	return nil, ""
}

// apart runs work off the window's goroutine, and then on it.
func (u *ui) apart(work func() error, then func(error)) {
	go func() {
		err := work()
		u.m.post(func() { then(err) })
	}()
}

// deedLines are lines of a card, the first few of many.
func (u *ui) deedLines(lines []layout.Widget) layout.Widget {
	if left := len(lines) - proposalRows; left > 1 {
		lines = append(lines[:proposalRows:proposalRows], u.th.Label(11, u.th.C.Muted, u.tr.T("native.assistant.moreLines", "count", left)).Layout)
	}
	return func(gtx C) D { return u.rows(gtx, 3, lines...) }
}

// deedPair is a line of a card with what it says after it.
func (u *ui) deedPair(name, said string, bad bool) layout.Widget {
	col := u.th.C.Muted
	if bad {
		col = u.th.C.Warn
	}
	return func(gtx C) D {
		return kit.Flow(gtx, 6, u.th.Label(12, u.th.C.Text, name).Wrapped(2).Layout, u.th.Label(12, col, said).Wrapped(3).Layout)
	}
}

func (u *ui) barredTo(least accounts.Role) string {
	if u.may(least) {
		return ""
	}
	return u.say(roleOnly[least])
}

// --- An incident ---

type incidentDeed struct {
	in     agent.IncidentProposal
	plan   app.IncidentPlan
	number int64
}

func (d *incidentDeed) title(u *ui) (string, string) {
	if d.in.Number > 0 {
		return u.tr.T("native.assistant.incidentAdd", "number", numbered(d.in.Number), "title", u.anon.shownText(d.plan.Of.Title)), incidentIcon
	}
	return u.tr.T("native.assistant.incidentNew", "title", u.anon.shownText(d.in.Title)), incidentIcon
}

func (d *incidentDeed) prepare(u *ui, ready func(error)) {
	src, in, plan := u.app, d.in, app.IncidentPlan{}
	u.apart(func() (err error) { plan, err = src.PlanIncident(in); return err }, func(err error) {
		d.plan = plan
		ready(err)
	})
}

func (d *incidentDeed) rows(u *ui) []layout.Widget {
	th, tr, c := u.th, u.tr, u.th.C
	var rows []layout.Widget
	if d.in.Number == 0 {
		line := u.vocabulary(severityKeys, cmpOr(d.plan.Draft.Severity, d.in.Severity))
		if at := d.plan.Draft.Device; at != "" {
			line = u.deviceName(at) + " · " + line
		}
		rows = append(rows, th.Label(12, c.Text, line).Wrapped(2).Layout)
	}
	if note := cmpOr(d.plan.Draft.Note, d.in.Note); note != "" {
		rows = append(rows, th.Label(12, c.Text, u.anon.shownText(note)).Wrapped(8).Layout)
	}
	if len(d.plan.Events) > 0 {
		var lines []layout.Widget
		for _, e := range d.plan.Events {
			lines = append(lines, th.Label(12, c.Muted, u.eventLine(e)).Wrapped(2).Layout)
		}
		rows = append(rows, u.deedLines(lines))
	}
	if d.in.Resolved != "" {
		rows = append(rows, th.Label(12, c.Good, tr.T("native.assistant.incidentResolved", "text", u.anon.shownText(d.in.Resolved))).Wrapped(6).Layout)
	}
	return rows
}

// eventLine is an event on one line: when, and what it says.
func (u *ui) eventLine(e events.Event) string {
	return momentOf(e.Ts).Local().Format("02/01 15:04") + "  " + u.eventNamed(e)
}

func (d *incidentDeed) button(u *ui) (string, string) {
	key := "native.assistant.incidentAddTo"
	switch {
	case d.in.Number == 0:
		key = "native.assistant.incidentOpen"
	case d.in.Resolved != "":
		key = "native.assistant.incidentResolve"
	}
	return u.incidentButton(key), u.barredTo(accounts.Operator)
}

func (u *ui) incidentButton(key string) string {
	switch key {
	case "native.assistant.incidentOpen":
		return u.tr.T("native.assistant.incidentOpen")
	case "native.assistant.incidentResolve":
		return u.tr.T("native.assistant.incidentResolve")
	}
	return u.tr.T("native.assistant.incidentAddTo")
}

func (d *incidentDeed) do(u *ui, done func(string, error)) {
	src, plan, number := u.app, d.plan, int64(0)
	if u.team.now.Joined && plan.Of.Number == 0 {
		plan.Draft.Assignee = u.team.now.Name
	}
	u.apart(func() (err error) { number, err = src.KeepIncident(&plan); return err }, func(err error) {
		d.plan, d.number = plan, number // less what of it was done
		u.incidents.again()
		done(u.tr.T("native.assistant.incidentDone", "number", numbered(number)), err)
	})
}

func (d *incidentDeed) after(u *ui) (string, func()) {
	return u.tr.T("native.assistant.incidentGo"), func() {
		u.tab.Selected = indexOf(tabEvents)
		u.openIncident(d.number)
	}
}

func (d *incidentDeed) named() string {
	if d.in.Number > 0 {
		return "what was proposed for incident " + strconv.FormatInt(d.in.Number, 10)
	}
	if d.number > 0 {
		return "the incident proposed, which is number " + strconv.FormatInt(d.number, 10)
	}
	return "the incident proposed"
}

// --- A maintenance ---

type maintainDeed struct {
	in     agent.MaintenanceProposal
	plan   app.MaintenancePlan
	number int64
}

// ends says that it is one in progress, to be ended now.
func (d *maintainDeed) ends() bool { return d.in.Number > 0 && d.in.Until == "" && d.in.For == "" }

func (d *maintainDeed) title(u *ui) (string, string) {
	why := u.maintenanceReason(cmpOr(d.plan.Of.Reason, d.in.Reason))
	switch {
	case d.in.Number == 0:
		return u.tr.T("native.assistant.maintainNew", "why", why), maintenanceIcon
	case d.ends():
		return u.tr.T("native.assistant.maintainEnd", "why", why), maintenanceIcon
	}
	return u.tr.T("native.assistant.maintainMove", "why", why), maintenanceIcon
}

func (d *maintainDeed) prepare(u *ui, ready func(error)) {
	src, in, plan := u.app, d.in, app.MaintenancePlan{}
	u.apart(func() (err error) { plan, err = src.PlanMaintenance(in); return err }, func(err error) {
		d.plan = plan
		ready(err)
	})
}

func (d *maintainDeed) rows(u *ui) []layout.Widget {
	th, tr, c, now := u.th, u.tr, u.th.C, time.Now()
	devices, others := d.plan.Window.Devices, 0
	if d.in.Number > 0 {
		devices, others = d.plan.Of.Devices, d.plan.Of.Others
	}
	named := devices
	if d.in.Number == 0 {
		named, _ = workedAndCut(devices) // the others are named apart, with what it changes for them
	}
	rows := []layout.Widget{th.Label(12, c.Text, u.maintainedAll(named, others, maintainedShown)).Wrapped(8).Layout}
	said := ""
	switch w := d.plan.Window; {
	case len(devices) == 0: // it is still worked out, or cannot be
		return nil
	case d.in.Number == 0:
		if d.plan.Now && d.in.For != "" { // counted from when the person says so
			late := now.Sub(w.Start)
			w.Start, w.End = now, w.End.Add(late)
		}
		said = strings.Join(append(u.maintenanceHours(w, d.plan.Now, now), tr.T("native.maint.says.meanwhile")), " ")
	case !d.ends():
		said = tr.T("native.maint.endsAt", "why", u.maintenanceReason(d.plan.Of.Reason), "time", u.clockTime(d.plan.Of.End, now)) + " " +
			tr.T("native.assistant.maintainThen", "time", u.clockTime(d.plan.Until, now))
	default:
		said = tr.T("native.maint.endsAt", "why", u.maintenanceReason(d.plan.Of.Reason), "time", u.clockTime(d.plan.Of.End, now))
	}
	rows = append(rows, th.Label(12, c.TextLight, said).Wrapped(8).Layout)
	if d.in.Number == 0 {
		rows = append(rows, u.outageOffered(devices, d.plan.Stops)...)
	}
	return rows
}

func (d *maintainDeed) button(u *ui) (string, string) {
	label := u.tr.T("native.assistant.maintainMoves")
	switch {
	case d.ends():
		label = u.tr.T("native.maint.endNow")
	case d.in.Number == 0 && d.plan.Now:
		label = u.tr.T("native.maint.put")
	case d.in.Number == 0:
		label = u.tr.T("native.maint.plan")
	}
	return label, u.barredTo(accounts.Operator)
}

func (d *maintainDeed) do(u *ui, done func(string, error)) {
	src, in, number := u.app, d.in, int64(0)
	u.apart(func() (err error) { number, err = src.KeepMaintenance(in); return err }, func(err error) {
		d.number = number
		u.maint.again()
		said := u.tr.T("native.assistant.maintainDone")
		if d.ends() {
			said = u.tr.T("native.maint.ended")
		}
		done(said, err)
	})
}

func (d *maintainDeed) after(u *ui) (string, func()) {
	return u.tr.T("native.assistant.maintainGo"), func() {
		u.tab.Selected = indexOf(tabEvents)
		u.showNumbered(d.number)
	}
}

func (d *maintainDeed) named() string {
	if number := max(d.in.Number, d.number); number > 0 {
		return "what was proposed for maintenance " + strconv.FormatInt(number, 10)
	}
	return "the maintenance proposed"
}

// --- Devices to watch ---

// watchPatience is how long the devices are given to say their rows.
const watchPatience = time.Minute

type watchDeed struct {
	in    agent.WatchProposal
	plans []app.WatchPlan
	asked bool
}

func (d *watchDeed) title(u *ui) (string, string) {
	n := map[string]bool{}
	for _, w := range d.plans {
		n[w.Device.Address] = true
	}
	return u.tr.T("native.assistant.watchTitle", "count", max(len(n), 1)), "activity"
}

func (d *watchDeed) prepare(u *ui, ready func(error)) {
	src, in := u.app, d.in
	var plans []app.WatchPlan
	u.apart(func() (err error) {
		ctx, done := context.WithTimeout(context.Background(), watchPatience)
		defer done()
		plans, err = src.PlanWatch(ctx, in)
		return err
	}, func(err error) {
		if d.plans, d.asked = plans, true; err == nil && len(d.left()) == 0 {
			err = errNothingToWatch
		}
		ready(err)
	})
}

// errNothingToWatch is said by the lines of the card, one by one.
var errNothingToWatch = errors.New("")

// left are those that can be started and are not.
func (d *watchDeed) left() (out []int) {
	for i, w := range d.plans {
		if !w.Followed && w.Err == nil {
			out = append(out, i)
		}
	}
	return out
}

func (d *watchDeed) rows(u *ui) []layout.Widget {
	tr := u.tr
	var lines []layout.Widget
	for _, w := range d.plans {
		name := u.deviceName(w.Device.Address) + " · " + u.presetNamed(w.File, w.Name)
		switch {
		case w.Followed:
			lines = append(lines, u.deedPair(name, tr.T("native.assistant.watchAlready"), false))
		case w.Err != nil:
			lines = append(lines, u.deedPair(name, u.reason(w.Err), true))
		default:
			lines = append(lines, u.deedPair(name, tr.T("native.assistant.watchLine", "count", w.Draft.Reads, "every", cadence(w.Draft.Board.IntervalMs)), false))
		}
	}
	rows := []layout.Widget{u.deedLines(lines)}
	if d.in.Quiet {
		rows = append(rows, u.th.Label(12, u.th.C.Muted, tr.T("native.assistant.watchQuiet")).Wrapped(2).Layout)
	}
	return rows
}

func (d *watchDeed) button(u *ui) (string, string) {
	return u.tr.T("native.assistant.watchStart"), u.barredTo(accounts.Operator)
}

func (d *watchDeed) do(u *ui, done func(string, error)) {
	src, quiet, left := u.app, d.in.Quiet, d.left()
	drafts := make([]app.ModelDraft, len(left))
	for i, k := range left {
		drafts[i] = d.plans[k].Draft
	}
	errs := make([]error, len(left))
	u.apart(func() error {
		var wg sync.WaitGroup
		slots := make(chan struct{}, draftsAtOnce)
		for i, draft := range drafts {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				_, errs[i] = src.StartModel(draft, quiet)
			})
		}
		wg.Wait()
		return errors.Join(errs...)
	}, func(err error) {
		for i, k := range left {
			if errs[i] == nil {
				d.plans[k].Followed = true // and not again, if the others are tried again
			}
		}
		u.m.reloadSoon(false)
		done(u.tr.T("native.assistant.watchDone"), err)
	})
}

func (d *watchDeed) after(u *ui) (string, func()) {
	return u.tr.T("native.assistant.watchGo"), func() {
		u.tab.Selected, u.watching.library = indexOf(tabMonitor), nil
		if len(d.plans) > 0 {
			u.openWatched(d.plans[0].Device.Address, nil)
		}
	}
}

func (d *watchDeed) named() string { return "the devices to watch that were proposed" }

// --- A plan ---

type planDeed struct {
	in   agent.PlanProposal
	plan app.Plan
}

func (d *planDeed) title(u *ui) (string, string) {
	if d.in.Plan != "" {
		return u.tr.T("native.assistant.planAdd", "name", u.anon.shownText(cmpOr(d.plan.Name, d.in.Plan))), "pencil"
	}
	return u.tr.T("native.assistant.planNew", "name", u.anon.shownText(d.in.Name)), "pencil"
}

// plansNow are the plans there are, as the page has them once it was opened.
func (u *ui) plansNow() []app.Plan {
	var out []app.Plan
	for _, m := range u.network.topo.doc.Maps {
		if m.Plan != nil {
			out = append(out, app.Plan{ID: m.ID, Name: m.Name, Made: m.Plan.Made, Devices: slices.Clone(m.Plan.Devices), Cables: slices.Clone(m.Plan.Cables)})
		}
	}
	return out
}

func (d *planDeed) prepare(u *ui, ready func(error)) {
	src, in, plan := u.app, d.in, app.Plan{}
	var plans []app.Plan
	if u.network.topo.adopted {
		plans = append([]app.Plan{}, u.plansNow()...)
	}
	u.apart(func() (err error) { plan, err = src.PlanNetwork(in, plans); return err }, func(err error) {
		d.plan = plan
		ready(err)
	})
}

func (d *planDeed) rows(u *ui) []layout.Widget {
	th, tr, c := u.th, u.tr, u.th.C
	rows := []layout.Widget{th.Label(12, c.Muted, tr.T("native.assistant.planHas", "devices", len(d.plan.Devices), "cables", len(d.plan.Cables))).Wrapped(2).Layout}
	var lines []layout.Widget
	for _, n := range d.plan.Devices {
		name, more := u.anon.shownText(n.Name), []string{u.planKindWord(n.Kind)}
		if n.Refers() {
			name, more = u.deviceName(n.Target), []string{tr.T("native.assistant.planTarget")}
		}
		if n.Address != "" {
			more = append(more, u.anon.shownText(n.Address))
		}
		if at := strings.Join(slices.DeleteFunc([]string{n.Place.Site, n.Place.Building, n.Place.Floor, n.Place.Room, n.Place.Rack}, func(s string) bool { return s == "" }), " · "); at != "" {
			more = append(more, u.anon.shownText(at))
		}
		lines = append(lines, u.deedPair(name, strings.Join(more, " · "), false))
	}
	return append(rows, u.deedLines(lines))
}

func (d *planDeed) button(u *ui) (string, string) {
	why := u.barredTo(accounts.Operator)
	if why == "" && !u.mayPlan() {
		why = u.tr.T("native.team.only.whole")
	}
	return u.tr.T("native.assistant.planDraw"), why
}

func (d *planDeed) do(u *ui, done func(string, error)) {
	u.toTopology()
	u.network.topo.plan.proposed = func() { done(u.tr.T("native.assistant.planDone"), u.drawPlan(d.plan)) }
}

// drawPlan adds a plan to the maps and shows it, or adds to the one it has the ID of, which
// is one step to undo.
func (u *ui) drawPlan(plan app.Plan) error {
	p := &u.network.topo
	if plan.ID == "" {
		m := &netMap{ID: newPlanID(), Name: cutName(plan.Name), Group: byNetwork, Shape: shapeOrganic,
			Plan: &netPlan{Made: time.Now().UnixMilli(), Devices: plan.Devices, Cables: plan.Cables}}
		if slices.ContainsFunc(plan.Devices, func(d planDevice) bool { return d.Place.Site != "" || d.Place.Building != "" }) {
			m.Group = bySite
		}
		p.doc.Maps = append(p.doc.Maps, m)
		p.showMap(m)
		return nil
	}
	i := slices.IndexFunc(p.doc.Maps, func(m *netMap) bool { return m.ID == plan.ID && m.Plan != nil })
	if i < 0 {
		return engine.ErrGone // somebody has taken it away since it was shown
	}
	p.showMap(p.doc.Maps[i])
	p.editPlan("", func(m *netMap) {
		is := map[string]bool{}
		for _, d := range m.Plan.Devices {
			is[d.ID] = true
		}
		for _, d := range plan.Devices {
			is[d.ID] = true
		}
		m.Plan.Devices = append(m.Plan.Devices, plan.Devices...)
		for _, c := range plan.Cables {
			if is[c.A] && is[c.B] { // one of its ends may have been taken off meanwhile
				m.Plan.Cables = append(m.Plan.Cables, c)
			}
		}
	})
	return nil
}

func (d *planDeed) after(*ui) (string, func()) { return "", nil } // it is shown
func (d *planDeed) named() string              { return "the plan proposed" }

// --- What the cables are ---

type cablesDeed struct {
	in    agent.CablesProposal
	plans []app.CablePlan
	link  string // the one it described, when there was one
}

func (d *cablesDeed) title(u *ui) (string, string) {
	return u.tr.T("native.assistant.cablesTitle", "count", cmp.Or(len(d.plans), len(d.in.Cables))), "cable"
}

func (d *cablesDeed) prepare(u *ui, ready func(error)) {
	src, in, plans := u.app, d.in, []app.CablePlan(nil)
	var notes app.CableNotes
	if p := &u.network.topo; p.adopted {
		notes = app.CableNotes{}
		maps.Copy(notes, p.doc.Cables)
	}
	u.apart(func() (err error) { plans, err = src.PlanCables(in, notes); return err }, func(err error) {
		d.plans = plans
		ready(err)
	})
}

func (d *cablesDeed) rows(u *ui) []layout.Widget {
	var lines []layout.Widget
	for _, c := range d.plans {
		said := u.noteWords(c.Is)
		if c.Was != (app.CableNote{}) && c.Was != c.Is {
			said += " · " + u.tr.T("native.cable.fate.replaces") + " " + u.noteWords(c.Was)
		}
		lines = append(lines, u.deedPair(u.deviceName(c.Device.Address)+" "+c.Port, said, false))
	}
	return []layout.Widget{u.deedLines(lines)}
}

func (d *cablesDeed) button(u *ui) (string, string) {
	return u.tr.T("native.assistant.cablesWrite"), u.cablesBarred()
}

// do writes them once the map is there, which knows the other end of each: what is said of a
// cable is kept at one of its ends.
func (d *cablesDeed) do(u *ui, done func(string, error)) {
	u.toTopology()
	p := &u.network.topo
	var write func()
	write = func() {
		if p.planned() {
			if i := slices.IndexFunc(p.doc.Maps, func(m *netMap) bool { return m.Plan == nil && m.Part == nil }); i >= 0 {
				p.showMap(p.doc.Maps[i])
				p.plan.proposed = write
				return
			}
		}
		if p.entire == nil {
			p.plan.proposed = write
			return
		}
		find := u.cableFinder()
		lines := make([]cableLine, len(d.plans))
		for i, c := range d.plans {
			l := &lines[i]
			*l = cableLine{device: c.Device.Address, port: c.Port, say: c.Is}
			if find(l); l.fate != cableNew { // it is no longer on the map, and is still a target
				l.fate, l.ends = cableNew, []app.CableEnd{{Address: c.Device.Address, Port: c.Port}}
			}
			if len(lines) == 1 && l.link != nil {
				d.link = linkKey(*l.link)
			}
		}
		u.settleCables(lines)
		n := u.bringCables(lines)
		if d.link != "" {
			p.goToCable(time.Now(), d.link)
		}
		done(u.tr.T("native.cable.brought", "count", n), nil)
	}
	p.plan.proposed = write
}

func (d *cablesDeed) after(*ui) (string, func()) { return "", nil } // the map is shown
func (d *cablesDeed) named() string              { return "what the cables proposed are" }

// --- The simulated devices ---

type simDeed struct {
	in     agent.SimulatorProposal
	plan   app.SimulatedPlan
	target string
}

func (d *simDeed) model(u *ui) *simulator.ModelInfo {
	id := cmpOr(d.plan.Model, d.plan.Device.Model)
	for _, m := range simulator.Models() {
		if m.ID == id {
			return &m
		}
	}
	return nil
}

func (d *simDeed) title(u *ui) (string, string) {
	tr := u.tr
	name := u.anon.shownText(cmpOr(d.plan.Device.Name, d.in.Device))
	switch d.in.Do {
	case agent.SimStart:
		return tr.T("native.assistant.simStart", "name", name), "play"
	case agent.SimStop:
		return tr.T("native.assistant.simStop", "name", name), "square"
	case agent.SimSet:
		return tr.T("native.assistant.simSet", "name", name), "sliders-horizontal"
	case agent.SimRelease:
		return tr.T("native.assistant.simRelease", "name", name), "sliders-horizontal"
	case agent.SimRestore:
		return tr.T("native.assistant.simRestore", "name", name), "undo-2"
	case agent.SimBreak:
		return tr.T("native.assistant.simBreak", "name", name), "triangle-alert"
	case agent.SimMend:
		return tr.T("native.assistant.simMend", "name", name), "check"
	case agent.SimAutopilot:
		if d.in.Autopilot != nil && !d.in.Autopilot.On {
			return tr.T("native.assistant.simPilotOff", "name", name), "activity"
		}
		return tr.T("native.assistant.simPilot", "name", name), "activity"
	case agent.SimFaults:
		return tr.T("native.assistant.simFaults", "name", name), "sliders-horizontal"
	case agent.SimAdd:
		return tr.T("native.assistant.simAdd", "name", name), "plus"
	}
	return tr.T("native.assistant.simModel", "name", d.plan.ModelName), "file-plus"
}

func (d *simDeed) prepare(u *ui, ready func(error)) {
	if u.team.now.Joined {
		ready(app.ErrSimulatorHere)
		return
	}
	src, in, plan := u.app, d.in, app.SimulatedPlan{}
	u.apart(func() (err error) { plan, err = src.PlanSimulated(in); return err }, func(err error) {
		d.plan = plan
		ready(err)
	})
}

func (d *simDeed) rows(u *ui) []layout.Widget {
	th, tr, c := u.th, u.tr, u.th.C
	m := d.model(u)
	var rows []layout.Widget
	say := func(s string) { rows = append(rows, th.Label(12, c.Text, s).Wrapped(4).Layout) }
	switch d.in.Do {
	case agent.SimSet, agent.SimRelease:
		var lines []layout.Widget
		for _, v := range d.plan.Values {
			said := v.Now
			if v.To != "" {
				said += " → " + v.To
			}
			lines = append(lines, u.deedPair(v.Name, said, false))
		}
		rows = append(rows, u.deedLines(lines))
	case agent.SimBreak, agent.SimMend:
		say(d.plan.Named)
	case agent.SimAutopilot:
		if p := d.plan.Pilot; p.On {
			said := "× " + strconv.Itoa(max(p.Speed, 1))
			if p.Every != "" {
				said += " · " + tr.T("native.assistant.simEvery", "every", p.Every)
			}
			say(said)
		}
	case agent.SimFaults:
		rows = append(rows, u.simFaultLines(d.plan.Faults)...)
	case agent.SimAdd:
		if m != nil {
			say(m.Name)
		}
		if d.in.AsTarget {
			say(tr.T("native.assistant.simTarget"))
		}
	case agent.SimModel:
		if d.plan.Replaces {
			rows = append(rows, u.note(tr.T("native.assistant.simReplaces", "count", d.plan.Used), true))
		}
	}
	return rows
}

// simFaultLines are the faults a device is given, by the words of its card.
func (u *ui) simFaultLines(f simulator.Faults) []layout.Widget {
	th, tr := u.th, u.tr
	said := simFaultWords(tr, f)
	if len(said) == 0 {
		said = []string{tr.T("native.assistant.simNoFault")}
	}
	return []layout.Widget{th.Label(12, th.C.Text, strings.Join(said, " · ")).Wrapped(4).Layout}
}

func (d *simDeed) button(u *ui) (string, string) { return u.tr.T("native.assistant.simDo"), "" }

func (d *simDeed) do(u *ui, done func(string, error)) {
	src, plan, target := u.app, d.plan, ""
	u.apart(func() (err error) { target, err = src.DoSimulated(plan); return err }, func(err error) {
		if d.target = target; target != "" {
			u.m.refreshHead()
		}
		done(u.tr.T("native.assistant.simDone"), err)
	})
}

func (d *simDeed) after(u *ui) (string, func()) {
	return u.tr.T("native.assistant.simGo"), func() {
		if d.in.Do == agent.SimModel || !u.clearWay("simulator") {
			u.openSimulator()
			return
		}
		u.openSimulatedNamed(cmpOr(d.plan.Device.Name, d.in.Device))
	}
}

func (d *simDeed) named() string {
	if d.in.Do == agent.SimModel {
		return "the model of a simulated device that was proposed"
	}
	if d.target != "" {
		return "the simulated device proposed, which is the target " + d.target
	}
	return "to " + d.in.Do + " the simulated device " + strconv.Quote(d.in.Device)
}
