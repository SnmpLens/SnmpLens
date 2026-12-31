package mcpserver

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// The tools over what SnmpLens supervises: its journal, its monitoring
// sessions, and what they polled.

const (
	eventsDefault   = 25
	eventsMax       = 100
	varbindsMax     = 20
	sessionsDefault = 25
	sessionsMax     = 100
	objectsMax      = 40
	pointsDefault   = 24
	pointsMax       = 200
)

type eventsIn struct {
	Target         string `json:"target,omitempty" jsonschema:"only this device, by its address or label; every granted device when left out"`
	Category       string `json:"category,omitempty" jsonschema:"trap (what devices sent), threshold (a reading out of its bounds, and back), reachability (a device that stopped answering, and came back) or operation (a SET a device refused); all of them when left out"`
	MinSeverity    string `json:"minSeverity,omitempty" jsonschema:"info, warning, minor, major or critical: this one and those above"`
	Object         string `json:"object,omitempty" jsonschema:"only about this object or what is below it, by name or numeric OID: linkDown, ifOperStatus, 1.3.6.1.4.1.9"`
	From           string `json:"from,omitempty" jsonschema:"the start of the period: how long ago (90m, 24h, 7d), or a date or time (2026-01-31, 2026-01-31T14:00, with or without a zone)"`
	To             string `json:"to,omitempty" jsonschema:"its end, written the same way; now when left out"`
	Unacknowledged bool   `json:"unacknowledged,omitempty" jsonschema:"only those nobody has acknowledged"`
	After          string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit          int    `json:"limit,omitempty" jsonschema:"events in a page: 25 unless given, 100 at most"`
}

type eventsOut struct {
	Now    string  `json:"now"`
	Events []event `json:"events" jsonschema:"the newest first"`
	Total  int     `json:"total" jsonschema:"how many match, on every page"`
	Note   string  `json:"note,omitempty"`
	page
}

type event struct {
	Time     string `json:"time"`
	Category string `json:"category"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	State    string `json:"state,omitempty" jsonschema:"for an incident: open when it began, resolved when it ended"`
	Target   string `json:"target,omitempty" jsonschema:"the device; absent for a trap from an address several of SnmpLens's targets share"`
	Sender   string `json:"sender,omitempty" jsonschema:"the address a trap came from. Traps in SNMPv1 and v2c are not authenticated: anyone can send one under this address"`
	Object   string `json:"object,omitempty" jsonschema:"the notification or the object it is about, by name"`
	OID      string `json:"oid,omitempty"`
	Vendor   string `json:"vendor,omitempty" jsonschema:"whose the OID is, when no loaded MIB names it"`
	Session  string `json:"session,omitempty" jsonschema:"the monitoring session that saw it"`
	Summary  string `json:"summary,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Varbinds are what a trap carried.
	Varbinds     []value `json:"varbinds,omitempty" jsonschema:"what the notification carried, as its sender wrote it"`
	MoreVarbinds int     `json:"moreVarbinds,omitempty" jsonschema:"how many more it carried"`
	Acknowledged bool    `json:"acknowledged,omitempty"`
	Incident     int64   `json:"incident,omitempty" jsonschema:"the number of the incident it is in: the incidents tool reads it"`
	NotSent      bool    `json:"notSent,omitempty" jsonschema:"nobody was sent this alert, since its device was in maintenance"`
	ID           string  `json:"id" jsonschema:"what alert_rules takes"`
}

type sessionsIn struct {
	Target   string `json:"target,omitempty" jsonschema:"only those polling this device, by its address or label"`
	Alerting bool   `json:"alerting,omitempty" jsonschema:"only those with a reading out of its bounds, or a device that does not answer, now"`
	After    string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit    int    `json:"limit,omitempty" jsonschema:"sessions in a page: 25 unless given, 100 at most"`
}

type sessionsOut struct {
	Now      string    `json:"now"`
	Sessions []session `json:"sessions"`
	Total    int       `json:"total"`
	Note     string    `json:"note,omitempty"`
	page
}

type session struct {
	ID              string          `json:"id"`
	Name            string          `json:"name,omitempty"`
	Preset          string          `json:"preset,omitempty" jsonschema:"the dashboard preset it was made from, which the person calls the device's model"`
	Model           string          `json:"model,omitempty" jsonschema:"its file: what the models tool takes"`
	Running         bool            `json:"running"`
	Alerts          []standing      `json:"alerts,omitempty" jsonschema:"what is out of its bounds now"`
	Targets         []string        `json:"targets" jsonschema:"the devices it polls, of those granted"`
	Objects         []sessionObject `json:"objects"`
	MoreObjects     int             `json:"moreObjects,omitempty" jsonschema:"how many more it polls"`
	IntervalSeconds float64         `json:"intervalSeconds"`
	Started         string          `json:"started,omitempty"`
	Stopped         string          `json:"stopped,omitempty"`
}

type sessionObject struct {
	OID   string `json:"oid" jsonschema:"for a value SnmpLens computes, its key instead: calc:…"`
	Name  string `json:"name,omitempty"`
	Units string `json:"units,omitempty"`
	// Formula is what a computed value is made of.
	Formula string      `json:"formula,omitempty" jsonschema:"what SnmpLens computes it from, at each reading"`
	Bounds  *thresholds `json:"bounds,omitempty" jsonschema:"what a reading must stay within"`
}

// standing is an alert that is open.
type standing struct {
	Target string `json:"target"`
	Object string `json:"object,omitempty"`
	Is     string `json:"is" jsonschema:"below, above, wrong (in a state that is), or silent: it does not answer"`
	Since  string `json:"since"`
}

type thresholds struct {
	Min        *float64 `json:"min,omitempty"`
	Max        *float64 `json:"max,omitempty"`
	Wrong      []string `json:"wrongStates,omitempty" jsonschema:"for a state, those that are wrong"`
	ForSeconds int      `json:"forSeconds,omitempty" jsonschema:"how long it must be out of them to be an incident"`
	Alerts     bool     `json:"alerts" jsonschema:"whether leaving them is an incident; drawn on the chart only when not"`
}

type dataIn struct {
	Session string `json:"session" jsonschema:"the session, by its ID, or its name when only one bears it"`
	Target  string `json:"target,omitempty" jsonschema:"only this device, by its address or label"`
	Object  string `json:"object,omitempty" jsonschema:"only this object or what is below it, by name or numeric OID, or a computed value by its name or key"`
	From    string `json:"from,omitempty" jsonschema:"the start of the period: how long ago (90m, 24h, 7d), or a date or time; the day before its end when left out"`
	To      string `json:"to,omitempty" jsonschema:"its end, written the same way; the session's last reading when left out"`
	Points  int    `json:"points,omitempty" jsonschema:"how many points to cut the period in: 24 unless given, 200 at most"`
	After   string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
}

type dataOut struct {
	Session      string   `json:"session"`
	Name         string   `json:"name,omitempty"`
	From         string   `json:"from"`
	To           string   `json:"to"`
	PointSeconds float64  `json:"pointSeconds" jsonschema:"how long a point covers"`
	Series       []series `json:"series" jsonschema:"one per device and object"`
	Note         string   `json:"note,omitempty"`
	page
}

type series struct {
	Target   string   `json:"target"`
	OID      string   `json:"oid"`
	Name     string   `json:"name,omitempty"`
	Units    string   `json:"units,omitempty"`
	Readings int      `json:"readings"`
	Errors   int      `json:"errors,omitempty" jsonschema:"how many of the readings the device did not answer"`
	Average  *float64 `json:"average,omitempty"`
	Min      *float64 `json:"min,omitempty"`
	Max      *float64 `json:"max,omitempty"`
	Rate     *float64 `json:"rate,omitempty" jsonschema:"for a counter, its average increase a second, its wraps corrected"`
	Points   []point  `json:"points"`
}

type point struct {
	Time   string   `json:"time" jsonschema:"when it starts"`
	Value  *float64 `json:"value,omitempty" jsonschema:"the average of its readings; absent when none was answered, and for a counter, whose rate is what means something"`
	Text   string   `json:"text,omitempty" jsonschema:"what the value means, when it did not change"`
	Min    *float64 `json:"min,omitempty" jsonschema:"when it changed"`
	Max    *float64 `json:"max,omitempty" jsonschema:"when it changed"`
	Rate   *float64 `json:"rate,omitempty" jsonschema:"for a counter, its increase a second"`
	Errors int      `json:"errors,omitempty"`
}

func addSupervisionTools(s *mcp.Server, rs source) {
	add(s, rs, tool[eventsIn, eventsOut]{
		name: "events", title: "Read the journal",
		description: "What SnmpLens recorded of the devices, newest first, a page at a time: the traps they sent, the readings that left their bounds, the devices that stopped answering. Asks no device.",
		asked: func(in eventsIn) (string, string) {
			return in.Target, asked("", in.Category, in.MinSeverity, in.Object, period(in.From, in.To))
		},
		run: tools.events,
	})
	add(s, rs, tool[sessionsIn, sessionsOut]{
		name: "sessions", title: "List the monitoring sessions",
		description: "The monitoring sessions SnmpLens polls the devices with: what each reads, how often, within which bounds, whether it is running and what is in alert now. Asks no device.",
		asked: func(in sessionsIn) (string, string) {
			if in.Alerting {
				return in.Target, "alerting"
			}
			return in.Target, ""
		},
		run: tools.sessions,
	})
	add(s, rs, tool[dataIn, dataOut]{
		name: "session_data", title: "Read a session's history",
		description: "What a monitoring session read over a period, averaged into points: the past, where snmp_get gives the present. Counters come as rates. Asks no device.",
		asked: func(in dataIn) (string, string) {
			return in.Target, asked(in.Session, in.Object, period(in.From, in.To))
		},
		run: tools.sessionData,
	})
}

// asked is a question on a line, what was not asked left out.
func asked(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }), " ")
}

func period(from, to string) string {
	if from == "" && to == "" {
		return ""
	}
	return cmp.Or(from, "…") + " to " + cmp.Or(to, "…")
}

// moment is a time as an agent writes it: how long ago, or a date or a time,
// this machine's when it names no zone. Empty is the zero time. The end of a
// period given as a date is the end of that day.
func moment(s string, now time.Time, end bool) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	ago := s
	if days, ok := strings.CutSuffix(s, "d"); ok {
		if n, err := strconv.ParseFloat(days, 64); err == nil {
			ago = strconv.FormatFloat(n*24, 'f', -1, 64) + "h"
		}
	}
	if d, err := time.ParseDuration(ago); err == nil {
		return now.Add(-d.Abs()), nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	if t, err := time.ParseInLocation("2006-01-02", s, time.Local); err == nil {
		if end {
			t = t.AddDate(0, 0, 1)
		}
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q is not a time: write how long ago (90m, 24h, 7d), or a date or time (2026-01-31, 2026-01-31T14:00Z)", s)
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// eventCategories are those an agent may ask for: the system's own events are
// about no device.
var eventCategories = []string{events.CategoryTrap, events.CategoryThreshold, events.CategoryReachability, events.CategoryOperation}

var eventSeverities = []string{"info", "warning", "minor", "major", "critical"}

func oneOf(what, given string, known []string) (string, error) {
	given = strings.ToLower(strings.TrimSpace(given))
	if given == "" || slices.Contains(known, given) {
		return given, nil
	}
	return "", fmt.Errorf("%q is no %s: it is one of %s", given, what, strings.Join(known, ", "))
}

func (t tools) events(ctx context.Context, in eventsIn) (eventsOut, error) {
	now := time.Now()
	out := eventsOut{Now: stamp(now), Events: []event{}}
	if in.Target != "" {
		if _, err := t.r.Device(in.Target); err != nil {
			return out, err
		}
	}
	limit := clamp(in.Limit, eventsDefault, eventsMax)
	// One more than the page holds says whether there is another.
	f := events.Filter{UnackedOnly: in.Unacknowledged, Limit: limit + 1}
	category, err := oneOf("category", in.Category, eventCategories)
	if err != nil {
		return out, err
	}
	if category != "" {
		f.Categories = []string{category}
	}
	if f.MinSeverity, err = oneOf("severity", in.MinSeverity, eventSeverities); err != nil {
		return out, err
	}
	from, err := moment(in.From, now, false)
	if err != nil {
		return out, err
	}
	to, err := moment(in.To, now, true)
	if err != nil {
		return out, err
	}
	f.From, f.To = stamp(from), stamp(to)
	if after := strings.TrimSpace(in.After); after != "" {
		if f.BeforeSeq, err = strconv.ParseInt(after, 10, 64); err != nil || f.BeforeSeq <= 0 {
			return out, errors.New("after is the next of a page this tool gave")
		}
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	if in.Object != "" {
		if f.Under, err = mibs.OIDOf(in.Object); err != nil {
			return out, err
		}
	}
	read, err := t.r.Events(ctx, in.Target, f)
	if err != nil {
		return out, err
	}
	out.Total = read.Total
	more, size := false, 0
	var last int64
	for i, e := range read.Events {
		line := eventOf(mibs, e)
		if size += sizeOf(line); i == limit || size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Events = append(out.Events, line)
		last = e.Seq
	}
	out.page = pageOf(more, nil, func() string { return strconv.FormatInt(last, 10) })
	var notes []string
	if !read.Listening && (category == "" || category == events.CategoryTrap) {
		notes = append(notes, "SnmpLens is not listening for traps now: the person starts it in the Traps tab.")
	}
	if len(read.Unresolved) > 0 && (category == "" || category == events.CategoryTrap) {
		notes = append(notes, "These targets' names do not resolve to an address, so traps from them are not told apart: "+strings.Join(read.Unresolved, ", ")+".")
	}
	out.Note = strings.Join(notes, " ")
	return out, nil
}

func eventOf(mibs *mib.Service, e app.AgentEvent) event {
	out := event{
		Time: e.Ts, Category: e.Category, Kind: e.Kind, Severity: e.Severity, Target: e.Target,
		OID: strings.TrimPrefix(e.OID, "."), Session: cut(e.SessionName, 200), Acknowledged: e.Acked, Incident: e.Incident, NotSent: e.Withheld, ID: e.ID,
	}
	if e.State != events.StateOneshot {
		out.State = e.State
	}
	if calc.IsKey(out.OID) {
		// The key says nothing: the value's name does.
		name, _ := e.Params["oid"].(string)
		out.Object = cut(name, 200)
	} else if out.OID != "" {
		out.Object, out.Vendor = notificationOrObject(mibs, out.OID)
	}
	if reason, ok := e.Params["error"].(string); ok {
		out.Reason = cut(reason, valueMax)
	}
	if e.Category != events.CategoryTrap {
		out.Summary = cut(e.Summary, valueMax)
		return out
	}
	out.Sender = e.Source
	varbinds := varbindsOf(e.Payload)
	for _, v := range varbinds {
		if len(out.Varbinds) == varbindsMax {
			out.MoreVarbinds = len(varbinds) - varbindsMax
			break
		}
		out.Varbinds = append(out.Varbinds, shown(mibs, v))
	}
	return out
}

// notificationOrObject is the name of what an event is about.
func notificationOrObject(mibs *mib.Service, oid string) (name, vendor string) {
	o, err := mibs.Describe(oid)
	if err != nil {
		return "", ""
	}
	if o.Kind == "Notification" && o.Instance == "" {
		return strings.TrimPrefix(o.Module+"::"+o.Name, "::"), ""
	}
	v := named(mibs, oid)
	return v.Name, v.Vendor
}

// trapOID is snmpTrapOID.0, which an event gives as its object.
const trapOID = "1.3.6.1.6.3.1.1.4.1.0"

// varbindsOf reads the varbinds a trap was journalled with, each number the
// integer it was: read as JSON reads one, a counter would come back rounded.
func varbindsOf(payload string) []*snmp.Result {
	var read []*snmp.Result
	d := json.NewDecoder(strings.NewReader(payload))
	d.UseNumber()
	if payload == "" || d.Decode(&read) != nil {
		return nil
	}
	out := read[:0]
	for _, v := range read {
		if v == nil || strings.TrimPrefix(v.Oid, ".") == trapOID {
			continue
		}
		if n, ok := v.Value.(json.Number); ok {
			if i, err := strconv.ParseInt(n.String(), 10, 64); err == nil {
				v.Value = i
			} else if u, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
				v.Value = u
			}
		}
		out = append(out, v)
	}
	return out
}

func (t tools) sessions(ctx context.Context, in sessionsIn) (sessionsOut, error) {
	out := sessionsOut{Now: stamp(time.Now()), Sessions: []session{}}
	if in.Target != "" {
		if _, err := t.r.Device(in.Target); err != nil {
			return out, err
		}
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	all, err := t.r.Sessions(ctx, in.Target)
	if err != nil {
		return out, err
	}
	if slices.ContainsFunc(all, func(s app.AgentSession) bool { return s.Unsaid }) {
		if in.Alerting {
			return out, app.ErrEarlierServer
		}
		out.Note = "What is in alert now is not known: the server runs an earlier version of SnmpLens."
	}
	if in.Alerting {
		all = slices.DeleteFunc(all, func(s app.AgentSession) bool { return len(s.Standing) == 0 })
	}
	out.Total = len(all)
	if after := strings.TrimSpace(in.After); after != "" {
		i := slices.IndexFunc(all, func(s app.AgentSession) bool { return s.ID == after })
		if i < 0 {
			return out, errors.New("the session the previous page ended on is gone: start again without after")
		}
		all = all[i+1:]
	}
	limit := clamp(in.Limit, sessionsDefault, sessionsMax)
	more, size := false, 0
	for i, s := range all {
		line := sessionOf(mibs, s)
		if size += sizeOf(line); i == limit || size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Sessions = append(out.Sessions, line)
	}
	out.page = pageOf(more, nil, func() string { return out.Sessions[len(out.Sessions)-1].ID })
	return out, nil
}

func sessionOf(mibs *mib.Service, s app.AgentSession) session {
	out := session{
		ID: s.ID, Name: cut(s.Name, 200), Preset: cut(s.Preset, 200), Running: s.Running, Targets: s.Targets, Objects: []sessionObject{},
		IntervalSeconds: s.Interval.Seconds(), Started: s.StartedAt, Stopped: s.StoppedAt, Model: s.Model,
	}
	for i, x := range s.Standing {
		if i == objectsMax {
			break
		}
		line := standing{Target: x.Target, Is: x.Kind, Since: x.Since}
		if c, ok := computed(s, x.OID); ok {
			line.Object = cut(c.Name, 200)
		} else if x.OID != "" {
			line.Object = cmp.Or(named(mibs, x.OID).Name, x.OID)
		}
		if line.Is == "is" {
			line.Is = "wrong"
		}
		out.Alerts = append(out.Alerts, line)
	}
	for i, oid := range s.OIDs {
		if i == objectsMax {
			out.MoreObjects = len(s.OIDs) - objectsMax
			break
		}
		v := named(mibs, oid)
		o := sessionObject{OID: v.OID, Name: v.Name, Units: v.Units}
		if c, ok := computed(s, oid); ok {
			o = sessionObject{OID: oid, Name: cut(c.Name, 200), Units: cut(c.Unit, 40), Formula: formulaText(mibs, c)}
		}
		if th := s.Thresholds[oid]; th != nil && (th.Min != nil || th.Max != nil || len(th.Is) > 0) {
			o.Bounds = &thresholds{Min: th.Min, Max: th.Max, ForSeconds: th.ForSeconds, Alerts: th.AlertEnabled}
			for state, called := range th.Is {
				o.Bounds.Wrong = append(o.Bounds.Wrong, cut(cmp.Or(called, state), 100))
			}
			slices.Sort(o.Bounds.Wrong)
		}
		out.Objects = append(out.Objects, o)
	}
	return out
}

// computed is the value of a session whose key oid is.
func computed(s app.AgentSession, oid string) (calc.Value, bool) {
	i := slices.IndexFunc(s.Calcs, func(c calc.Value) bool { return c.Key == oid })
	if i < 0 {
		return calc.Value{}, false
	}
	return s.Calcs[i], true
}

// formulaText is a formula with the names the loaded MIBs give its OIDs.
func formulaText(mibs *mib.Service, c calc.Value) string {
	f, err := calc.Parse(c.Formula)
	if err != nil {
		return ""
	}
	return f.Show(func(oid string) string { return cmp.Or(named(mibs, oid).Name, oid) })
}

func (t tools) sessionData(ctx context.Context, in dataIn) (dataOut, error) {
	now := time.Now()
	out := dataOut{Session: in.Session, Series: []series{}}
	if in.Target != "" {
		if _, err := t.r.Device(in.Target); err != nil {
			return out, err
		}
	}
	from, err := moment(in.From, now, false)
	if err != nil {
		return out, err
	}
	to, err := moment(in.To, now, true)
	if err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx)
	if err != nil {
		return out, err
	}
	under := ""
	var unnamed error
	if in.Object != "" {
		// A computed value goes by the name its session gives it, which no MIB
		// knows: whether it is one is seen once the session is read.
		under, unnamed = mibs.OIDOf(in.Object)
	}
	h, err := t.r.SessionHistory(ctx, in.Session, in.Target, from, to, clamp(in.Points, pointsDefault, pointsMax))
	if err != nil {
		return out, err
	}
	out.Session, out.Name = h.Session.ID, cut(h.Session.Name, 200)
	if in.Object != "" {
		if i := slices.IndexFunc(h.Session.Calcs, func(c calc.Value) bool {
			return c.Key == in.Object || c.Name != "" && strings.EqualFold(c.Name, strings.TrimSpace(in.Object))
		}); i >= 0 {
			under = h.Session.Calcs[i].Key
		} else if unnamed != nil {
			return out, unnamed
		}
	}
	out.From, out.To, out.PointSeconds = stamp(h.From), stamp(h.To), h.Bucket.Seconds()

	all := seriesOf(h, under)
	if len(all) == 0 {
		out.Note = "Nothing was read in this period."
		if h.Session.StoppedAt != "" {
			out.Note += " The session was stopped at " + h.Session.StoppedAt + "."
		}
		return out, nil
	}
	if after := strings.TrimSpace(in.After); after != "" {
		i := slices.IndexFunc(all, func(k keyed) bool { return k.key() == after })
		if i < 0 {
			return out, errors.New("after is the next of a page this tool gave for the same question")
		}
		all = all[i+1:]
	}
	more, size, last := false, 0, ""
	for i, k := range all {
		line := k.series(mibs, h.Session)
		if size += sizeOf(line); size > pageBytes && i > 0 {
			more = true
			break
		}
		out.Series = append(out.Series, line)
		last = k.key()
	}
	out.page = pageOf(more, nil, func() string { return last })
	return out, nil
}

// keyed is what a session read of one object of one device.
type keyed struct {
	target, oid string
	buckets     []storage.Bucket
}

func (k keyed) key() string { return k.target + " " + k.oid }

// seriesOf splits a history by device and object, in the session's own order.
func seriesOf(h app.AgentHistory, under string) []keyed {
	of := map[string]*keyed{}
	for _, b := range h.Buckets {
		oid := strings.TrimPrefix(b.OID, ".")
		if under != "" && oid != under && !strings.HasPrefix(oid, under+".") {
			continue
		}
		k := keyed{target: b.Target, oid: oid}
		if of[k.key()] == nil {
			of[k.key()] = &k
		}
		at := of[k.key()]
		at.buckets = append(at.buckets, b)
	}
	order := map[string]int{}
	for i, oid := range h.Session.OIDs {
		order[strings.TrimPrefix(oid, ".")] = i
	}
	out := make([]keyed, 0, len(of))
	for _, k := range of {
		out = append(out, *k)
	}
	slices.SortFunc(out, func(a, b keyed) int {
		return cmp.Or(
			cmp.Compare(slices.Index(h.Session.Targets, a.target), slices.Index(h.Session.Targets, b.target)),
			cmp.Compare(order[a.oid], order[b.oid]), cmp.Compare(a.oid, b.oid))
	})
	return out
}

func (k keyed) series(mibs *mib.Service, s app.AgentSession) series {
	n := named(mibs, k.oid)
	out := series{Target: k.target, OID: k.oid, Name: n.Name, Units: n.Units, Points: []point{}}
	syntax := ""
	if o, err := mibs.Describe(k.oid); err == nil && n.Name != "" {
		syntax = o.Syntax
	}
	// What a counter counts is its rate; anything else is its value. Without a
	// MIB to say which it is, both are given.
	counter := strings.Contains(syntax, "Counter") && !strings.Contains(syntax, "Gauge")
	values, rates := !counter, counter || syntax == ""
	if c, ok := computed(s, k.oid); ok {
		out.Name, out.Units, rates = cut(c.Name, 200), cut(c.Unit, 40), false
	}
	typ := "Integer"
	if syntax == "TimeTicks" {
		typ = syntax
	}

	var sum, rate float64
	var answered, rated int
	for _, b := range k.buckets {
		out.Readings += b.Count
		out.Errors += b.ErrorCount
		p := point{Time: b.Timestamp, Errors: b.ErrorCount}
		n := b.Count - b.ErrorCount
		if values && b.AvgValue != nil {
			sum += *b.AvgValue * float64(n)
			answered += n
			p.Value = rounded(*b.AvgValue)
			if b.MinValue != nil && b.MaxValue != nil {
				if out.Min == nil || *b.MinValue < *out.Min {
					out.Min = b.MinValue
				}
				if out.Max == nil || *b.MaxValue > *out.Max {
					out.Max = b.MaxValue
				}
				if *b.MinValue != *b.MaxValue {
					p.Min, p.Max = b.MinValue, b.MaxValue
				} else {
					p.Value = b.MinValue
					if whole := math.Trunc(*b.MinValue); whole == *b.MinValue && math.Abs(whole) < 1<<53 {
						p.Text = meaning(mibs, k.oid, typ, int64(whole))
					}
				}
			}
		}
		if rates && b.AvgRate != nil {
			rate += *b.AvgRate * float64(n)
			rated += n
			p.Rate = rounded(*b.AvgRate)
		}
		out.Points = append(out.Points, p)
	}
	if answered > 0 {
		out.Average = rounded(sum / float64(answered))
	}
	if rated > 0 {
		out.Rate = rounded(rate / float64(rated))
	}
	return out
}

// rounded keeps six significant digits: an average has no more to say, and
// SQLite writes seventeen.
func rounded(f float64) *float64 {
	if r, err := strconv.ParseFloat(strconv.FormatFloat(f, 'g', 6, 64), 64); err == nil {
		f = r
	}
	return &f
}
