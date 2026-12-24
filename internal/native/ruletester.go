package native

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/engine"
	"SnmpLens/internal/native/kit"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/snmp"
)

// The rule tester (design/rule-tester.md): an alert that did not happen, made
// up or taken from the journal, what each rule makes of it, and what would be
// sent. It is a dialog of its own over the settings, a rule being written, or
// the Events tab.

// ruleTesterSource is what the tester asks of the application.
type ruleTesterSource interface {
	NotifyListSinks() ([]notify.SinkConfig, error)
	EventsQuery(events.Filter) (events.Page, error)
	EventsPayload(id string) (string, error)
	TryRules(engine.RuleTrial) (engine.TrialOutcome, error)
	SendTrial(t engine.RuleTrial, sinkID string) (engine.ProgramRun, error)
}

const ifEntryOID = "1.3.6.1.2.1.2.2.1."

// trialExample is an alert to begin from, as whoever journals it writes it.
type trialExample struct {
	key, kind, severity, oid, value string
	carries                         []string
}

var trialExamples = []trialExample{
	{key: "native.trial.linkDown", kind: events.KindTrapReceived, severity: "minor", oid: "1.3.6.1.6.3.1.1.5.3",
		carries: []string{ifEntryOID + "1.3 = INTEGER: 3", ifEntryOID + "7.3 = INTEGER: 1", ifEntryOID + "8.3 = INTEGER: 2"}},
	{key: "native.trial.linkUp", kind: events.KindTrapReceived, severity: "minor", oid: "1.3.6.1.6.3.1.1.5.4",
		carries: []string{ifEntryOID + "1.3 = INTEGER: 3", ifEntryOID + "7.3 = INTEGER: 1", ifEntryOID + "8.3 = INTEGER: 1"}},
	{key: "native.trial.coldStart", kind: events.KindTrapReceived, severity: "minor", oid: "1.3.6.1.6.3.1.1.5.1"},
	{key: "native.trial.authFailure", kind: events.KindTrapReceived, severity: "minor", oid: "1.3.6.1.6.3.1.1.5.5"},
	{key: "native.trial.otherTrap", kind: events.KindTrapReceived, severity: "minor"},
	{key: "native.trial.opened", kind: events.KindThresholdOpened, severity: events.SevIncident.String(), oid: ifEntryOID + "10.3", value: "97"},
	{key: "native.trial.resolved", kind: events.KindThresholdResolved, severity: "info", oid: ifEntryOID + "10.3", value: "42"},
	{key: "native.trial.down", kind: events.KindReachabilityDown, severity: events.SevIncident.String()},
	{key: "native.trial.up", kind: events.KindReachabilityUp, severity: "info"},
	{key: "native.trial.deadLetter", kind: events.KindSystemSinkDeadLetter, severity: "major"},
	{key: "native.trial.pollFailed", kind: events.KindSystemPollFailed, severity: "major"},
	{key: "native.trial.mib", kind: events.KindSystemMibLoadFailed, severity: "major"},
	{key: "native.trial.set", kind: events.KindOperationFailed, severity: "warning", oid: "1.3.6.1.2.1.1.6.0"},
}

const (
	// trialPause is how long the form is left alone before it is tried again.
	trialPause = 250 * time.Millisecond
	// trialFound is how many events of the journal a search gives.
	trialFound = 8
)

// ruleTester is the dialog while it is open.
type ruleTester struct {
	dlg          kit.Dialog
	page, result widget.List
	// draft is a rule being written, tried in the place of the one it changes.
	draft *notify.Route
	sinks []notify.SinkConfig

	from    kit.Choice // an example, or an event of the journal
	example kit.Select
	shown   int // the example the form was filled from

	search    widget.Editor
	searched  string
	searchAt  time.Time
	asked     int // the newest search
	found     []events.Event
	foundRead bool
	picks     map[string]*widget.Clickable
	picked    string // the event of the journal the form was filled from

	// base is what the form does not show of the event it was filled from.
	base                                     events.Event
	severity                                 kit.Select
	source, oid, value, session, text, hours widget.Editor
	carries                                  widget.Editor

	seen    trialForm // as the form was last frame, since at
	at      time.Time
	tried   trialForm // as it was last tried
	gen     int       // the newest question
	waiting bool      // for its answer
	wrong   *message  // what is wrong with the form
	trial   engine.RuleTrial
	outcome *engine.TrialOutcome

	toggles, sends map[string]*widget.Clickable
	open           map[string]bool
	sent           map[string]*trialSent
	sendAll, done  widget.Clickable
}

// trialSent is what became of a test, or that it is on its way.
type trialSent struct {
	busy bool
	run  engine.ProgramRun
}

// trialForm is what the form says: two are compared to know that it changed.
type trialForm struct {
	kind, severity, source, oid, value, session, text, hours, carries string
	base                                                              string
}

// openRuleTester opens the tester: over the rules kept, with a rule being
// written, or on an event of the journal.
func (u *ui) openRuleTester(draft *notify.Route, e *events.Event) {
	t := &ruleTester{draft: draft, picks: map[string]*widget.Clickable{}, toggles: map[string]*widget.Clickable{},
		sends: map[string]*widget.Clickable{}, open: map[string]bool{}, sent: map[string]*trialSent{}}
	t.page.Axis, t.result.Axis = layout.Vertical, layout.Vertical
	for _, ed := range []*widget.Editor{&t.search, &t.source, &t.oid, &t.value, &t.session, &t.text, &t.hours} {
		ed.SingleLine = true
	}
	t.source.SetText("10.0.0.1")
	u.trial = t
	if e != nil {
		t.from.Selected = 1
		u.pickEvent(*e)
	} else {
		u.fillExample(0)
	}
	src := u.app
	go func() {
		sinks, err := src.NotifyListSinks()
		u.m.post(func() {
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateBad)
			}
			if u.trial == t {
				t.sinks = sinks
			}
		})
	}()
}

// fillExample fills the form from an example. What an example does not say is
// kept: the device, the session, and the time unless it was an event's.
func (u *ui) fillExample(i int) {
	t := u.trial
	x := trialExamples[i]
	if t.picked != "" {
		t.hours.SetText("")
	}
	t.shown, t.example.Selected, t.picked = i, i, ""
	t.base = events.Event{Kind: x.kind}
	t.severity.Selected = slices.Index(routeSeverities, x.severity)
	t.oid.SetText(u.writtenOf(x.oid))
	t.value.SetText(x.value)
	t.text.SetText("")
	t.carries.SetText(u.namedLines(strings.Join(x.carries, "\n")))
}

// pickEvent fills the form from an event of the journal.
func (u *ui) pickEvent(e events.Event) {
	t := u.trial
	t.picked, t.base = e.ID, e
	t.severity.Selected = max(0, slices.Index(routeSeverities, e.Severity))
	t.source.SetText(e.Source)
	t.oid.SetText(u.writtenOf(strings.TrimPrefix(e.OID, ".")))
	t.value.SetText("")
	if e.Value != nil {
		t.value.SetText(strconv.FormatFloat(*e.Value, 'g', -1, 64))
	}
	t.session.SetText(e.SessionName)
	t.text.SetText(e.Summary)
	t.hours.SetText("")
	if at, err := time.Parse(time.RFC3339Nano, e.Ts); err == nil {
		t.hours.SetText(at.Local().Format("15:04"))
	}
	t.carries.SetText("")
	if e.Category != events.CategoryTrap || e.PayloadSize == 0 {
		return
	}
	src := u.app
	go func() {
		payload, err := src.EventsPayload(e.ID)
		var lines string
		if err == nil {
			pdus, wrong := snmp.TrapCarries(payload)
			lines, err = u.namedLines(simulator.SnmpwalkLines(pdus)), wrong
		}
		u.m.post(func() {
			if u.trial != t || t.picked != e.ID {
				return
			}
			if err != nil {
				u.m.tell(message{text: err.Error()}, kit.StateWarn)
				return
			}
			t.carries.SetText(lines)
		})
	}()
}

// namedLines writes the object of each line by its name in the loaded MIBs,
// where the name says it back.
func (u *ui) namedLines(lines string) string {
	out := strings.Split(lines, "\n")
	for i, l := range out {
		if oid, value, ok := strings.Cut(l, " = "); ok {
			out[i] = u.writtenOf(oid) + " = " + value
		}
	}
	return strings.Join(out, "\n")
}

// read is the form as it stands.
func (t *ruleTester) read() trialForm {
	return trialForm{kind: t.base.Kind, severity: routeSeverities[t.severity.Selected], source: strings.TrimSpace(t.source.Text()),
		oid: strings.TrimSpace(t.oid.Text()), value: strings.TrimSpace(t.value.Text()), session: strings.TrimSpace(t.session.Text()),
		text: strings.TrimSpace(t.text.Text()), hours: strings.TrimSpace(t.hours.Text()), carries: strings.TrimSpace(t.carries.Text()),
		base: t.picked}
}

// What the form asks for depends on what happened.
func hasDevice(kind string) bool { return !strings.HasPrefix(kind, "system.") }
func hasSession(kind string) bool {
	return strings.HasPrefix(kind, "threshold.") || strings.HasPrefix(kind, "reachability.")
}
func hasValue(kind string) bool { return strings.HasPrefix(kind, "threshold.") }
func isTrapKind(kind string) bool {
	return kind == events.KindTrapReceived || kind == events.KindTrapInform
}
func hasOID(kind string) bool {
	return isTrapKind(kind) || hasValue(kind) || kind == events.KindOperationFailed
}

// trialOf is the alert the form describes, or what is wrong with it. oidOf
// gives the OID of an object or a trap written by its name.
func trialOf(f trialForm, base events.Event, now time.Time, oidOf func(string) (string, bool)) (engine.RuleTrial, *message) {
	e := base
	e.Severity, e.Summary = f.severity, f.text
	e.ID, e.Seq, e.Acked, e.PayloadSize = "", 0, false, 0
	trial := engine.RuleTrial{}
	unknown := func(name string) *message {
		return &message{key: "notify.pace.unknownName", args: []any{"name", name}}
	}
	e.Source, e.SessionName, e.OID, e.Value = "", "", "", nil
	if hasDevice(f.kind) {
		e.Source = f.source
	}
	if hasSession(f.kind) {
		e.SessionName = f.session
	}
	if hasOID(f.kind) && f.oid != "" {
		oid, ok := oidOf(f.oid)
		if calc.IsKey(f.oid) { // a computed value's
			oid, ok = f.oid, true
		}
		if !ok {
			return trial, unknown(f.oid)
		}
		if isTrapKind(f.kind) {
			oid = "." + oid // as a trap's comes
		}
		e.OID = oid
	}
	// What was said of another object, or of another device, is not said of this
	// one.
	if e.OID != base.OID || e.Source != base.Source {
		e.DedupKey, e.CorrID, e.Params = "", "", nil
	}
	if hasValue(f.kind) && f.value != "" {
		v, err := strconv.ParseFloat(strings.Replace(f.value, ",", ".", 1), 64)
		if err != nil {
			return trial, &message{key: "native.trial.badValue", args: []any{"value", f.value}}
		}
		e.Value = &v
	}
	at := now
	if f.hours != "" {
		h, err := time.Parse("15:04", f.hours)
		if err != nil {
			return trial, &message{key: "native.trial.badHours"}
		}
		at = time.Date(now.Year(), now.Month(), now.Day(), h.Hour(), h.Minute(), 0, 0, time.Local)
	}
	e.Ts = at.UTC().Format(time.RFC3339)
	if isTrapKind(f.kind) {
		carried, wrong := carriedOf(e.OID, f.carries, oidOf)
		if wrong != nil {
			return trial, wrong
		}
		trial.Carried = carried
	}
	trial.Event = e
	return trial, nil
}

// carriedOf reads what a trap carries, an object a line as snmpwalk prints it
// and by its name if one likes, into what the journal would keep of it.
func carriedOf(trap, lines string, oidOf func(string) (string, bool)) (string, *message) {
	var carries []gosnmp.SnmpPDU
	for l := range strings.Lines(lines) {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		name, value, ok := strings.Cut(l, "=")
		if !ok {
			return "", &message{key: "native.trial.badLine", args: []any{"line", l}}
		}
		oid, known := oidOf(strings.TrimSpace(name))
		if !known {
			return "", &message{key: "notify.pace.unknownName", args: []any{"name", strings.TrimSpace(name)}}
		}
		// One at a time, so that what is wrong is said of the line it is in.
		walk, err := simulator.ReadWalk([]byte("." + oid + " = " + strings.TrimSpace(value) + "\n"))
		if err != nil || len(walk.PDUs) != 1 {
			return "", &message{key: "native.trial.badLine", args: []any{"line", l}}
		}
		carries = append(carries, walk.PDUs...)
	}
	carried, err := snmp.KeepTrap(trap, carries)
	if err != nil {
		return "", &message{text: err.Error()}
	}
	return carried, nil
}

// updateRuleTester reads what was done in the dialog, and tries the form again
// once it has been left alone for a moment.
func (u *ui) updateRuleTester(gtx C) {
	t := u.trial
	if t == nil {
		return
	}
	if t.dlg.Dismissed(gtx) || t.done.Clicked(gtx) {
		u.trial = nil
		return
	}
	t.from.Update(gtx)
	t.severity.Update(gtx, len(routeSeverities))
	if t.example.Update(gtx, len(trialExamples)) {
		u.fillExample(t.example.Selected)
	}
	if t.from.Selected == 0 && t.picked != "" {
		// Back to the example the select shows.
		u.fillExample(t.shown)
	}
	if t.from.Selected == 1 {
		u.searchTrial(gtx)
	}
	for _, e := range t.found {
		if c := t.picks[e.ID]; c != nil && c.Clicked(gtx) {
			u.pickEvent(e)
		}
	}
	for id, c := range t.toggles {
		if c.Clicked(gtx) {
			t.open[id] = !t.open[id]
		}
	}

	now := t.read()
	if now != t.seen {
		t.seen, t.at = now, gtx.Now
		clear(t.sent) // said of another alert
	}
	if now != t.tried {
		if wait := t.at.Add(trialPause).Sub(gtx.Now); t.outcome != nil && wait > 0 {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
		} else {
			u.tryRules(gtx.Now)
		}
	}
	all := t.sendAll.Clicked(gtx)
	for id, c := range t.sends {
		if one := c.Clicked(gtx); (one || all) && t.ready() {
			u.sendTrial(id)
		}
	}
}

// ready says whether what is shown is about the form as it stands.
func (t *ruleTester) ready() bool {
	return t.outcome != nil && t.wrong == nil && t.seen == t.tried && !t.waiting
}

// sendable are the destinations a test can be sent to, each once.
func (t *ruleTester) sendable() []string {
	var ids []string
	if t.outcome != nil {
		for _, s := range t.outcome.Sends {
			if s.Skip == "" && s.Refused == "" {
				ids = append(ids, s.SinkID)
			}
		}
	}
	return ids
}

// searchTrial asks the journal for the events that match, the newest when
// nothing is asked.
func (u *ui) searchTrial(gtx C) {
	t := u.trial
	want := strings.TrimSpace(t.search.Text())
	submitted(gtx, &t.search)
	if want != t.searched || !t.foundRead {
		if t.searched != want {
			t.searched, t.searchAt = want, gtx.Now
		}
		t.foundRead = false
		if wait := t.searchAt.Add(searchPause).Sub(gtx.Now); wait > 0 && len(t.found) > 0 {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(wait)})
			return
		}
		t.foundRead = true
		t.asked++
		asked, src := t.asked, u.app
		go func() {
			page, err := src.EventsQuery(events.Filter{Search: want, Limit: trialFound})
			u.m.post(func() {
				if u.trial != t || t.asked != asked {
					return
				}
				if err != nil {
					u.m.tell(message{text: err.Error()}, kit.StateBad)
				}
				t.found = page.Items
				for _, e := range t.found {
					if t.picks[e.ID] == nil {
						t.picks[e.ID] = new(widget.Clickable)
					}
				}
			})
		}()
	}
}

// tryRules asks what the rules make of the form as it stands.
func (u *ui) tryRules(now time.Time) {
	t := u.trial
	t.tried = t.seen
	trial, wrong := trialOf(t.seen, t.base, now, u.oidWritten)
	if t.wrong = wrong; wrong != nil {
		t.gen++ // what was asked before is about another form
		t.waiting = false
		return
	}
	trial.Rule = t.draft
	t.gen++
	t.waiting = true
	gen, src := t.gen, u.app
	go func() {
		out, err := src.TryRules(trial)
		u.m.post(func() {
			if u.trial != t || t.gen != gen {
				return
			}
			t.waiting = false
			if err != nil {
				t.wrong = &message{text: err.Error()}
				return
			}
			t.trial, t.outcome = trial, &out
			for _, s := range out.Sends {
				if t.toggles[s.SinkID] == nil {
					t.toggles[s.SinkID], t.sends[s.SinkID] = new(widget.Clickable), new(widget.Clickable)
				}
			}
		})
	}()
}

// sendTrial sends a test to one destination, unless one is on its way.
func (u *ui) sendTrial(id string) {
	t := u.trial
	if !slices.Contains(t.sendable(), id) || t.sent[id] != nil && t.sent[id].busy {
		return
	}
	mine := &trialSent{busy: true}
	t.sent[id] = mine
	src, trial := u.app, t.trial
	go func() {
		run, err := src.SendTrial(trial, id)
		if err != nil {
			run.Error = err.Error()
		}
		u.m.post(func() { mine.busy, mine.run = false, run })
	}()
}
