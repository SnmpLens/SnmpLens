package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/notify"
)

// The incidents a person keeps beside the journal, and what the alert rules make of an alert.

const (
	incidentsDefault = 25
	incidentsMax     = 100
	noteMax          = 2000
)

type incidentsIn struct {
	Number      int64  `json:"number,omitempty" jsonschema:"read this one whole: its events, what was done and what was written"`
	Target      string `json:"target,omitempty" jsonschema:"only those about this device, by its address or label"`
	Status      string `json:"status,omitempty" jsonschema:"open, resolved or closed; all of them when left out"`
	MinSeverity string `json:"minSeverity,omitempty" jsonschema:"info, warning, minor, major or critical: this one and those above"`
	Search      string `json:"search,omitempty" jsonschema:"in the titles and in what was written"`
	After       string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit       int    `json:"limit,omitempty" jsonschema:"incidents, or lines of one, in a page: 25 unless given, 100 at most"`
}

type incidentsOut struct {
	Counts    map[string]int `json:"counts,omitempty" jsonschema:"how many there are of each status"`
	Incidents []incident     `json:"incidents" jsonschema:"the last opened first"`
	// Lines are of the one asked for.
	Lines []incidentLine `json:"lines,omitempty" jsonschema:"what is in the one asked for, oldest first"`
	page
}

type incident struct {
	Number     int64  `json:"number"`
	Title      string `json:"title"`
	Target     string `json:"target,omitempty"`
	Severity   string `json:"severity"`
	Status     string `json:"status"`
	Assigned   string `json:"assigned,omitempty" jsonschema:"who is on it: you, the person you answer to, or somebody else; nobody when absent"`
	Opened     string `json:"opened"`
	First      string `json:"firstEvent,omitempty"`
	Last       string `json:"lastEvent,omitempty"`
	Events     int    `json:"events"`
	Lasted     string `json:"lasted,omitempty" jsonschema:"from its first event to its end, or until now"`
	Recovered  string `json:"recovered,omitempty" jsonschema:"when all it is about was over, by what the network says, whatever its status"`
	Ended      string `json:"ended,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	Previous   int64  `json:"previous,omitempty" jsonschema:"the one there was before about the same thing"`
	Next       int64  `json:"followedBy,omitempty"`
}

// incidentLine is an event of it, or something done.
type incidentLine struct {
	Time     string `json:"time"`
	Event    string `json:"event,omitempty" jsonschema:"the event's kind"`
	Severity string `json:"severity,omitempty"`
	Target   string `json:"target,omitempty"`
	Did      string `json:"did,omitempty" jsonschema:"what a person did: open, add, remove, note, or what they changed"`
	Was      string `json:"was,omitempty"`
	Is       string `json:"is,omitempty"`
	Text     string `json:"text,omitempty" jsonschema:"what the event says, or what the person wrote"`
}

type alertRulesIn struct {
	Event string `json:"event,omitempty" jsonschema:"an event of the journal, by the id the events tool gives: what the rules make of it, and what became of it"`
}

type alertRulesOut struct {
	Rules        []alertRule   `json:"rules" jsonschema:"in the order they are read"`
	Destinations []destination `json:"destinations"`
	Event        *event        `json:"event,omitempty"`
	Sends        []wouldSend   `json:"sends,omitempty" jsonschema:"where the rules send this event"`
	Deliveries   []delivery    `json:"deliveries,omitempty" jsonschema:"what became of it, when something was sent or is waiting"`
	Note         string        `json:"note,omitempty"`
}

type alertRule struct {
	Name  string   `json:"name"`
	On    bool     `json:"on"`
	Takes string   `json:"takes" jsonschema:"which events it is for"`
	To    []string `json:"to,omitempty" jsonschema:"the destinations, by name"`
	Stops bool     `json:"stops,omitempty" jsonschema:"the rules after it are not read for what it takes"`
	Pace  string   `json:"pace,omitempty" jsonschema:"what it waits for, and how often it writes"`
	// Fate is what it makes of the event asked about.
	Fate string `json:"fate,omitempty" jsonschema:"of the event: takes, misses, off, or unread (one before it stops there)"`
	Why  string `json:"why,omitempty" jsonschema:"what is in the way"`
}

type destination struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	On      bool   `json:"on"`
	Refused bool   `json:"refused,omitempty" jsonschema:"nothing would be sent to it as things stand"`
	Sent    int    `json:"sent,omitempty" jsonschema:"of the last 500 deliveries"`
	Waiting int    `json:"waiting,omitempty"`
	Failing int    `json:"failing,omitempty"`
}

type wouldSend struct {
	To   string `json:"to"`
	Rule string `json:"rule"`
	Not  string `json:"notSent,omitempty" jsonschema:"why nothing is"`
}

type delivery struct {
	To       string `json:"to"`
	State    string `json:"state" jsonschema:"sent, pending, dead (given up), waiting or held (by the rule's pace), grouped (in a message with others) or dropped (over before it left)"`
	Attempts int    `json:"attempts,omitempty"`
	At       string `json:"at"`
}

func addIncidents(s *mcp.Server, rs source) {
	add(s, rs, tool[incidentsIn, incidentsOut]{
		name: "incidents", title: "Read the incidents",
		description: "The incidents the person keeps: a few events put together, who is on it, what was tried, how it ended. The list, or one whole by its number. Look here for whether something happened before and what was done then. Asks no device.",
		asked: func(in incidentsIn) (string, string) {
			n := ""
			if in.Number > 0 {
				n = fmt.Sprintf("#%d", in.Number)
			}
			return in.Target, asked(n, in.Status, in.MinSeverity, in.Search)
		},
		run: tools.incidents,
	})
	add(s, rs, tool[alertRulesIn, alertRulesOut]{
		name: "alert_rules", title: "Read the alert rules",
		description: "How alerts leave SnmpLens: the rules in their order, the destinations by name and kind, how the last deliveries went. With an event, why it was sent, or was not. Sends nothing.",
		asked:       func(in alertRulesIn) (string, string) { return "", in.Event },
		run:         tools.alertRules,
	})
}

func (t tools) incidents(ctx context.Context, in incidentsIn) (incidentsOut, error) {
	out := incidentsOut{Incidents: []incident{}}
	limit := clamp(in.Limit, incidentsDefault, incidentsMax)
	if in.Number != 0 {
		return t.incident(ctx, in, limit)
	}
	f := incidents.Filter{Search: in.Search, Limit: limit}
	status, err := oneOf("status", in.Status, incidents.Statuses)
	if err != nil {
		return out, err
	}
	if status != "" {
		f.Statuses = []string{status}
	}
	if f.MinSeverity, err = oneOf("severity", in.MinSeverity, eventSeverities); err != nil {
		return out, err
	}
	if after := strings.TrimSpace(in.After); after != "" {
		if f.Before, err = strconv.ParseInt(after, 10, 64); err != nil || f.Before < 1 {
			return out, errNoPage
		}
	}
	got, err := t.r.Incidents(ctx, in.Target, f)
	if err != nil {
		return out, err
	}
	if in.After == "" {
		out.Counts = got.Counts
	}
	more := got.More
	size := sizeOf(out)
	for _, i := range got.Items {
		line := incidentOf(i)
		if size += sizeOf(line); size > pageBytes && len(out.Incidents) > 0 {
			more = true
			break
		}
		out.Incidents = append(out.Incidents, line)
	}
	out.page = pageOf(more, nil, func() string { return strconv.FormatInt(out.Incidents[len(out.Incidents)-1].Number, 10) })
	return out, nil
}

func incidentOf(i app.AgentIncident) incident {
	out := incident{
		Number: i.Number, Title: cut(i.Title, 200), Target: i.Device, Severity: i.Severity, Status: i.Status,
		Opened: i.OpenedAt, First: i.FirstAt, Last: i.LastAt, Events: i.Events, Recovered: i.RecoveredAt,
		Ended: i.EndedAt, Resolution: cut(i.Resolution, noteMax), Previous: i.Previous, Next: i.Next,
	}
	if d := i.Lasted(time.Now()); d >= time.Second {
		out.Lasted = d.Round(time.Second).String()
	}
	switch {
	case i.Mine:
		out.Assigned = "you"
	case i.Assignee != "":
		out.Assigned = "somebody else"
	}
	return out
}

// incident is one whole: its events and what was done to it, in the order of time.
func (t tools) incident(ctx context.Context, in incidentsIn, limit int) (incidentsOut, error) {
	out := incidentsOut{Incidents: []incident{}, Lines: []incidentLine{}}
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	got, err := t.r.Incident(ctx, in.Number)
	if err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	out.Incidents = append(out.Incidents, incidentOf(got.AgentIncident))
	var lines []incidentLine
	m, e := got.Members, got.Entries
	for len(m)+len(e) > 0 {
		if len(e) == 0 || len(m) > 0 && moments(m[0].Event.Ts, e[0].At) <= 0 {
			ev := eventOf(mibs, app.AgentEvent{Event: m[0].Event, Target: m[0].Target})
			lines = append(lines, incidentLine{Time: ev.Time, Event: ev.Kind, Severity: ev.Severity, Target: cmp.Or(ev.Target, ev.Sender),
				Text: strings.TrimSpace(ev.Object + " " + firstOf(ev.Summary, ev.Reason))})
			m = m[1:]
			continue
		}
		x := incidentLine{Time: e[0].At, Did: e[0].Did, Was: cut(e[0].Was, 200), Is: cut(e[0].Is, 200), Text: cut(e[0].Text, noteMax)}
		if x.Did == incidents.DidAssignee {
			// Who somebody is here is not the agent's to know.
			x.Was, x.Is = "", ""
		}
		lines, e = append(lines, x), e[1:]
	}
	from = min(from, len(lines))
	size, more := sizeOf(out), false
	for i, l := range lines[from:] {
		if size += sizeOf(l); i > 0 && (i == limit || size > pageBytes) {
			more = true
			break
		}
		out.Lines = append(out.Lines, l)
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(from + len(out.Lines)) })
	return out, nil
}

// moments compares two times as the journal and an incident write them.
func moments(a, b string) int {
	x, errX := time.Parse(time.RFC3339, a)
	y, errY := time.Parse(time.RFC3339, b)
	if errX != nil || errY != nil {
		return strings.Compare(a, b)
	}
	return x.Compare(y)
}

func (t tools) alertRules(ctx context.Context, in alertRulesIn) (alertRulesOut, error) {
	out := alertRulesOut{Rules: []alertRule{}, Destinations: []destination{}}
	got, err := t.r.Alerting(ctx, in.Event)
	if err != nil {
		return out, err
	}
	failing := false
	for _, d := range got.Destinations {
		failing = failing || d.Failing > 0 || d.Refused
		out.Destinations = append(out.Destinations, destination{Name: cut(d.Name, 200), Kind: d.Kind, On: d.On, Refused: d.Refused, Sent: d.Sent, Waiting: d.Waiting, Failing: d.Failing})
	}
	for _, r := range got.Rules {
		line := alertRule{Name: cut(r.Name, 200), On: r.Enabled, Takes: takes(r), Stops: r.Stop, Pace: paceSaid(r.Pace), Fate: r.Fate, Why: strings.Join(r.Unmet, ", ")}
		for _, to := range r.To {
			line.To = append(line.To, cut(to, 200))
		}
		out.Rules = append(out.Rules, line)
	}
	if failing {
		out.Note = "Why a delivery fails is in SnmpLens, Settings > Notifications, where the person reads it: it may name an address or a credential."
	}
	if got.Event == nil {
		return out, nil
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	e := eventOf(mibs, *got.Event)
	out.Event = &e
	for _, s := range got.Sends {
		out.Sends = append(out.Sends, wouldSend{To: cut(s.To, 200), Rule: cut(s.Rule, 200), Not: notSent(s.Skip)})
	}
	if len(out.Sends) == 0 {
		out.Note = strings.TrimSpace("No rule sends this event anywhere. " + out.Note)
	}
	for _, d := range got.Did {
		out.Deliveries = append(out.Deliveries, delivery{To: cut(d.To, 200), State: d.State, Attempts: d.Attempts, At: d.At})
	}
	return out, nil
}

func notSent(skip string) string {
	switch skip {
	case engine.SkipGone:
		return "it was deleted"
	case engine.SkipOff:
		return "it is switched off"
	case engine.SkipNotTrap:
		return "it is sent traps alone, and this is none"
	case engine.SkipItself:
		return "the event says that this very destination failed"
	}
	return skip
}

// takes is which events a rule is for, on a line.
func takes(r app.AgentRule) string {
	m := r.Match
	var out []string
	say := func(text string) { out = append(out, text) }
	any := func(what string, of ...string) {
		if of = notEmpty(of); len(of) > 0 {
			say(strings.TrimSpace(what + " " + strings.Join(of, " or ")))
		}
	}
	any("", m.Categories...)
	any("of the kind", m.Kinds...)
	if m.MinSeverity != "" && events.ParseSeverity(m.MinSeverity) > events.SevInfo {
		say(m.MinSeverity + " and above")
	}
	any("under the OID", m.OIDPrefix)
	any("in the state", m.States...)
	if m.Contains != "" {
		say("saying " + strconv.Quote(cut(m.Contains, 100)))
	}
	if n := len(m.SessionIDs); n > 0 {
		say(fmt.Sprintf("of %d monitoring sessions", n))
	}
	if r.Sources > 0 {
		say(fmt.Sprintf("from %d addresses or ranges", r.Sources))
	}
	if q := m.QuietHours; q != nil && q.From != "" {
		say("except from " + q.From + " to " + q.To)
	}
	if len(out) == 0 {
		return "everything"
	}
	return cut(strings.Join(out, ", "), readingLength)
}

func notEmpty(list []string) []string {
	var out []string
	for _, s := range list {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// paceSaid is what a rule waits for and how often it writes.
func paceSaid(p notify.Pace) string {
	var out []string
	if p.WaitSec > 0 {
		out = append(out, fmt.Sprintf("waits %s, and says nothing of what is over by then", time.Duration(p.WaitSec)*time.Second))
	}
	if p.EverySec > 0 {
		of := map[string]string{notify.ByDevice: "a device", notify.ByRepeat: "a device and a kind of alert", notify.ByAll: "all of them"}[p.By]
		said := fmt.Sprintf("one message at most every %s for %s", time.Duration(p.EverySec)*time.Second, of)
		if p.First {
			said += ", the first at once"
		}
		if p.Max > 0 {
			said += fmt.Sprintf(", sooner once %d are in it", p.Max)
		}
		out = append(out, said)
	}
	if p.Ends {
		out = append(out, "says when it is over")
	}
	return strings.Join(out, "; ")
}
