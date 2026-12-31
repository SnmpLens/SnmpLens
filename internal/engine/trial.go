package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
)

// Trying the rules on an alert that did not happen (design/rule-tester.md).
//
// Nothing here is journalled, queued or remembered: neither an incident that is
// open, nor a message being gathered, nor a notification forwarded lately knows
// that anybody tried something.

// RuleTrial is an alert as a person describes it, and the rules it is tried on.
type RuleTrial struct {
	Event events.Event `json:"event"`
	// Carried is what a trap carries, as the journal keeps it (EventsPayload).
	Carried string `json:"carried,omitempty"`
	// Rule is one being written: it is tried in the place of the one kept under
	// its ID, or beside them when it has none.
	Rule *notify.Route `json:"rule,omitempty"`
}

// DraftRule is the ID a rule that was never saved is tried under.
const DraftRule = "draft"

// TrialOutcome is what would be done with it.
type TrialOutcome struct {
	// Event is the alert the rules were read for, what was left out of it filled
	// in.
	Event events.Event         `json:"event"`
	Rules []notify.RuleReading `json:"rules"`
	Sends []TrialSend          `json:"sends"`
}

// Why a destination a rule chose is sent nothing.
const (
	SkipGone    = "gone"    // it was deleted
	SkipOff     = "off"     // it is switched off
	SkipNotTrap = "notTrap" // it is sent traps, and this is none
	SkipItself  = "itself"  // the event says that this very destination failed
	// SkipMaintenance is a device in maintenance then, whose alerts this rule does not send.
	SkipMaintenance = "maintenance"
)

// TrialSend is one destination a rule chose, and what it would be sent.
type TrialSend struct {
	SinkID string `json:"sinkId"`
	RuleID string `json:"ruleId"`
	// Skip is why it is sent nothing, "" when it is.
	Skip string `json:"skip,omitempty"`
	// Pace is the rule's, which this destination may not follow, and Begins and
	// Ends whether the alert is one end of something that lasts: what never ends
	// waits for nothing.
	Pace   notify.Pace `json:"pace,omitzero"`
	Begins bool        `json:"begins,omitempty"`
	Ends   bool        `json:"ends,omitempty"`
	// Message is the test as it would be sent.
	Message TemplatePreview `json:"message"`
	// Refused is why no test can be sent, "" when one can.
	Refused string `json:"refused,omitempty"`
}

// whyNot says why a destination a rule chose is sent nothing.
func whyNot(cfg notify.SinkConfig, known bool, e events.Event) string {
	switch {
	case !known:
		return SkipGone
	case !cfg.Enabled:
		return SkipOff
	case cfg.Kind == notify.SinkTrap && e.Category != events.CategoryTrap:
		return SkipNotTrap
	}
	return ""
}

// paceOf is the pace a destination follows: a trap is sent on as it came and
// when it came, since another manager waits for notifications and not for a
// list of them.
func paceOf(cfg notify.SinkConfig, r notify.Route) notify.Pace {
	if cfg.Kind == notify.SinkTrap {
		return notify.Pace{}
	}
	return r.Pace
}

// trialLasted is how long an incident lasted whose end alone is described.
const trialLasted = 5 * time.Minute

// asJournalled is the event of a trial as the journal would hold it: what was
// left out is filled in as whoever journals such an event writes it.
func (t RuleTrial) asJournalled() (e events.Event, err error) {
	e = t.Event
	if e.Category == "" {
		e.Category, _, _ = strings.Cut(e.Kind, ".")
	}
	at, err := time.Parse(time.RFC3339, e.Ts)
	if err != nil {
		at = time.Now()
		e.Ts = at.UTC().Format(time.RFC3339)
	}
	if e.TitleKey == "" {
		e.TitleKey = "events.kind." + e.Kind
	}
	if e.Params = maps.Clone(e.Params); e.Params == nil {
		e.Params = map[string]any{}
	}
	missing := func(key string, v any) {
		if _, ok := e.Params[key]; !ok {
			e.Params[key] = v
		}
	}
	summary := e.Kind
	switch e.Category {
	case events.CategoryTrap:
		missing("version", "2c")
		missing("pduType", "Trap")
		if e, err = snmp.DescribeTrap(e, t.Carried); err != nil {
			return e, err
		}
		summary = fmt.Sprintf("%v from %s (%v, %v varbinds)", e.Params["pduType"], e.Source, e.Params["version"], e.Params["varbinds"])
	case events.CategoryThreshold:
		missing("oid", e.OID)
		value := 0.0
		if e.Value != nil {
			value = *e.Value
		}
		e.Params["target"], e.Params["value"] = e.Source, value
		summary = fmt.Sprintf("%v on %s is out of its band (value %g)", e.Params["oid"], e.Source, value)
		if e.Kind == events.KindThresholdResolved {
			summary = fmt.Sprintf("%v on %s is back within range (value %g)", e.Params["oid"], e.Source, value)
		}
	case events.CategoryReachability:
		e.Params["target"] = e.Source
		summary = e.Source + " stopped responding"
		if e.Kind == events.KindReachabilityUp {
			summary = e.Source + " is responding again"
		}
	case events.CategoryOperation:
		e.Params["target"] = e.Source
		summary = fmt.Sprintf("SET %s on %s was refused: noAccess", e.OID, e.Source)
	}
	if e.Summary == "" {
		e.Summary = summary
	}
	if e.State == "" {
		e.State = trialStates[e.Kind]
	}
	if e.State == "" {
		e.State = events.StateOneshot
	}
	if e.DedupKey == "" {
		e.DedupKey = e.Category + "|" + e.Source + "|" + e.OID
	}
	if inc := notify.IncidentOf(e, nil, nil); inc.Start || inc.End {
		began := e.Ts
		if inc.End {
			began = at.Add(-trialLasted).UTC().Format(time.RFC3339)
		}
		missing("startedAt", began)
		if inc.End {
			missing("endedAt", e.Ts)
		}
	}
	return e, nil
}

// trialStates are the kinds that begin or end something that lasts.
var trialStates = map[string]string{
	events.KindThresholdOpened: events.StateOpen, events.KindThresholdResolved: events.StateResolved,
	events.KindReachabilityDown: events.StateOpen, events.KindReachabilityUp: events.StateResolved,
}

// NotifyTryRules reads the rules for an alert that did not happen, and gives
// what each makes of it and what would be sent.
func (eng *Engine) NotifyTryRules(t RuleTrial) (TrialOutcome, error) {
	out := TrialOutcome{Rules: []notify.RuleReading{}, Sends: []TrialSend{}}
	if eng.storage == nil {
		return out, errNoStorage
	}
	e, err := t.asJournalled()
	if err != nil {
		return out, err
	}
	routes, err := eng.storage.ListRoutes()
	if err != nil {
		return out, err
	}
	if t.Rule != nil {
		draft := *t.Rule
		if at := slices.IndexFunc(routes, func(r notify.Route) bool { return r.ID == draft.ID }); draft.ID != "" && at >= 0 {
			routes[at] = draft
		} else {
			draft.ID = DraftRule
			routes = append(routes, draft)
		}
	}
	sinks, err := eng.storage.ListSinks()
	if err != nil {
		return out, err
	}
	out.Event = e
	out.Rules = notify.ReadRules(routes, e, notify.RoutingTime(e, time.Local))

	failing := deadLetterSink(e)
	kept := e.Maintenance > 0 || eng.maint.during(e) > 0
	varbinds := func() []string { return notify.VarbindOIDs(t.Carried) }
	sent := notify.AsTest(e, eng.testID())
	for _, read := range out.Rules {
		for _, id := range read.Sends {
			at := slices.IndexFunc(sinks, func(s notify.SinkConfig) bool { return s.ID == id })
			var cfg notify.SinkConfig
			if at >= 0 {
				cfg = sinks[at]
			}
			s := TrialSend{SinkID: id, RuleID: read.Rule.ID, Skip: whyNot(cfg, at >= 0, e)}
			if id == failing {
				s.Skip = SkipItself
			}
			if s.Skip == "" && kept && !read.Rule.Always {
				s.Skip = SkipMaintenance
			}
			if s.Skip == "" {
				s.Pace = paceOf(cfg, read.Rule)
				inc := notify.IncidentOf(e, s.Pace.Pairs, varbinds)
				s.Begins, s.Ends = inc.Start, inc.End
				m, err := eng.testMessage(cfg, sent, t.Carried)
				s.Message = m.preview(cfg)
				if err != nil {
					s.Refused = err.Error()
				}
			}
			out.Sends = append(out.Sends, s)
		}
	}
	return out, nil
}

// NotifySendTrial sends the alert, marked as a test, to one destination that a
// rule chose for it: at once and alone, whatever the rule makes it wait for.
// The error is one of asking; what became of the message is in the answer.
func (eng *Engine) NotifySendTrial(t RuleTrial, sinkID string) (ProgramRun, error) {
	out, err := eng.NotifyTryRules(t)
	if err != nil {
		return ProgramRun{}, err
	}
	at := slices.IndexFunc(out.Sends, func(s TrialSend) bool { return s.SinkID == sinkID })
	if at < 0 || out.Sends[at].Skip != "" {
		return ProgramRun{}, errors.New("no rule sends this alert to that destination")
	}
	cfg, ok := eng.storedSink(sinkID)
	if !ok {
		return ProgramRun{}, errors.New("this destination was deleted")
	}
	e, err := t.asJournalled()
	if err != nil {
		return ProgramRun{}, err
	}
	secret, err := eng.sinkSecret(cfg.ID)
	if err != nil {
		return ProgramRun{}, err
	}
	began := time.Now()
	output, err := eng.sendTest(cfg, secret, e, t.Carried)
	return ranTest(began, output, err), nil
}

// testMessage is a test written for one destination.
type testMessage struct {
	event         events.Event
	subject, body string
}

func (eng *Engine) testID() string { return "test-" + generateEventCorrID() }

// testMessage writes a test as an alert is written, by the same template, and
// marks it. e is AsTest's, and carried what it carries when it is a trap.
func (eng *Engine) testMessage(cfg notify.SinkConfig, e events.Event, carried string) (m testMessage, err error) {
	if cfg.Redact {
		e = notify.RedactEvent(e)
	}
	m.event = e
	switch cfg.Kind {
	case notify.SinkTrap:
		m.subject = e.Summary
		text := notify.TestMark + " SnmpLens test notification: nothing happened."
		if e.OID != "" {
			text += " It stands for " + e.OID + " from " + e.Source + "."
		}
		m.body, err = snmp.TestRelay(text, carried, e.Source)
	case notify.SinkProgram:
		m.subject = e.Summary
		m.body, err = programInput(e, func() (string, error) { return carried, nil })
	default:
		// A template that panics costs a test, not the supervision.
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("the template could not be rendered: %v", r)
			}
		}()
		m.subject, m.body, err = notify.RenderTest(cfg, e)
	}
	return m, err
}

// sendTest sends e to one destination, marked as a test, and gives what a
// program printed. It is dated now, whatever time the rules were asked about: a
// collector files a message by its date, and nobody finds one from last night.
func (eng *Engine) sendTest(cfg notify.SinkConfig, secret string, e events.Event, carried string) (output string, err error) {
	e.Ts = time.Now().UTC().Format(time.RFC3339)
	m, err := eng.testMessage(cfg, notify.AsTest(e, eng.testID()), carried)
	if err != nil {
		return "", err
	}
	sink, ok := eng.buildSink(cfg, secret)
	if !ok {
		return "", fmt.Errorf("unknown sink kind %q", cfg.Kind)
	}
	if p, isProgram := sink.(notify.ProgramSink); isProgram {
		return p.SendSaying(m.event, m.subject, m.body)
	}
	return "", sink.Send(m.event, m.subject, m.body)
}

// ranTest is what a test came to, begun at began.
func ranTest(began time.Time, output string, err error) ProgramRun {
	run := ProgramRun{Output: output, TookMs: time.Since(began).Milliseconds()}
	if err != nil {
		run.Error = err.Error()
	}
	return run
}

// preview is the message as it goes on the wire.
func (m testMessage) preview(cfg notify.SinkConfig) TemplatePreview {
	switch cfg.Kind {
	case notify.SinkProgram:
		var shown bytes.Buffer
		if json.Indent(&shown, []byte(m.body), "", "  ") != nil {
			shown.WriteString(m.body)
		}
		return TemplatePreview{Subject: m.subject, Body: shown.String(), Format: "json", Json: true, JsonValid: true, Bytes: len(m.body)}
	case notify.SinkTrap:
		// Its objects as the window writes what a trap carries.
		return TemplatePreview{Subject: m.subject, Body: m.body, Format: "trap", Bytes: len(m.body)}
	}
	return onTheWire(cfg, m.event, TemplatePreview{Subject: m.subject, Body: m.body})
}
