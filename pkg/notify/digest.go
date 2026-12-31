package notify

import (
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"SnmpLens/pkg/events"
)

// KindDigest is the kind of a gathered message. It is in no journal: it exists
// in the outbox alone, and stands for the alerts it lists.
const KindDigest = "digest"

// gathers says that a message is about several alerts, which it lists.
func gathers(e events.Event) bool { return e.Kind == KindDigest || e.Kind == KindMaintenance }

// How many lines a gathered message has: a syslog collector takes one message
// for one line, and a datagram has an end.
const (
	digestLines       = 200
	digestLinesSyslog = 20
)

// Digest gathers alerts into one message.
type Digest struct {
	count  int
	lines  []*digestLine
	byKey  map[string]*digestLine
	from   time.Time
	to     time.Time
	worst  events.Severity
	common events.Event
}

// digestLine is one alert, or the same one said several times.
type digestLine struct {
	source, severity, text string
	from, to               time.Time
	count                  int
}

// Add takes one more alert, masked already if the destination masks them.
func (d *Digest) Add(e events.Event) {
	at, err := time.Parse(time.RFC3339, e.Ts)
	if err != nil {
		at = time.Now()
	}
	if d.count == 0 {
		d.byKey = map[string]*digestLine{}
		d.from, d.to = at, at
		d.common = events.Event{Category: e.Category, Source: e.Source, OID: e.OID,
			SessionID: e.SessionID, SessionName: e.SessionName, CorrID: e.CorrID}
	}
	d.count++
	if at.Before(d.from) {
		d.from = at
	}
	if at.After(d.to) {
		d.to = at
	}
	d.worst = max(d.worst, events.ParseSeverity(e.Severity))
	// What they all are, the message is; what they are not, it does not say.
	keep := func(all *string, one string) {
		if *all != one {
			*all = ""
		}
	}
	keep(&d.common.Category, e.Category)
	keep(&d.common.Source, e.Source)
	keep(&d.common.OID, e.OID)
	keep(&d.common.SessionID, e.SessionID)
	keep(&d.common.SessionName, e.SessionName)
	keep(&d.common.CorrID, e.CorrID)

	key := e.DedupKey + "|" + e.Kind + "|" + stringifyParam(e.Params["ifIndex"])
	if e.DedupKey == "" {
		key = e.Kind + "|" + e.Source + "|" + e.Summary
	}
	l := d.byKey[key]
	if l == nil {
		l = &digestLine{source: e.Source, from: at, to: at}
		d.byKey[key] = l
		d.lines = append(d.lines, l)
	}
	l.count++
	if at.Before(l.from) {
		l.from = at
	}
	if !at.Before(l.to) {
		l.to = at
	}
	l.severity, l.text = e.Severity, digestText(e) // as it was last said
}

// digestText is an alert on one line. A trap's summary counts its varbinds;
// which trap it is says more.
func digestText(e events.Event) string {
	text := e.Summary
	if e.Category == events.CategoryTrap && e.OID != "" {
		text = trapName(e.OID)
		if port := stringifyParam(e.Params["ifIndex"]); port != "" {
			text += ", interface " + port
		}
	}
	if took := durationOf(e); took != "" {
		text += ", after " + took
	}
	return collapseToOneLine(text)
}

// standardTraps are SNMPv2-MIB's and IF-MIB's notifications. The rest are
// numbers here: the supervision runs with no MIB loaded.
var standardTraps = map[string]string{
	"1.3.6.1.6.3.1.1.5.1": "coldStart",
	"1.3.6.1.6.3.1.1.5.2": "warmStart",
	linkDownOID:           "linkDown",
	linkUpOID:             "linkUp",
	"1.3.6.1.6.3.1.1.5.5": "authenticationFailure",
	"1.3.6.1.6.3.1.1.5.6": "egpNeighborLoss",
}

func trapName(oid string) string {
	if name, ok := standardTraps[bareOID(oid)]; ok {
		return name
	}
	return "trap " + bareOID(oid)
}

// Event is the message the alerts make: what every destination, template and
// delivery log reads as they read an alert. more is how many were counted and
// not kept, syslog that the list is for a collector.
func (d *Digest) Event(id string, more int, syslog bool) events.Event {
	e := d.common
	e.ID, e.Kind, e.State = id, KindDigest, events.StateOneshot
	if e.Category == "" {
		e.Category = events.CategorySystem
	}
	e.Severity = d.worst.String()
	e.Ts = d.to.UTC().Format(time.RFC3339)
	total := d.count + more
	who := ""
	if e.Source != "" {
		who = " from " + e.Source
	} else if n := d.sources(); n > 1 {
		who = fmt.Sprintf(" from %d devices", n)
	}
	from, to := d.from.Local(), d.to.Local()
	when := " at " + from.Format("15:04:05")
	if !from.Equal(to) {
		when = " between " + from.Format("15:04:05") + " and " + to.Format("15:04:05")
		if from.YearDay() != to.YearDay() || from.Year() != to.Year() {
			when = " between " + from.Format("2 Jan 15:04") + " and " + to.Format("2 Jan 15:04")
		}
	}
	e.Summary = fmt.Sprintf("%d alerts%s%s", total, who, when)
	limit := digestLines
	if syslog {
		limit = digestLinesSyslog
	}
	e.Params = map[string]any{
		"count": total, "digest": d.list(limit, more),
		"startedAt": d.from.UTC().Format(time.RFC3339), "endedAt": e.Ts,
	}
	return e
}

func (d *Digest) sources() int {
	seen := map[string]bool{}
	for _, l := range d.lines {
		if l.source != "" {
			seen[l.source] = true
		}
	}
	return len(seen)
}

// list is the alerts by device, in the order they came, each device under its
// address unless there is only one.
func (d *Digest) list(limit, more int) string {
	lines := append([]*digestLine(nil), d.lines...)
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].from.Before(lines[j].from) })
	var order []string
	of := map[string][]*digestLine{}
	for i, l := range lines {
		if i >= limit {
			more += l.count
			continue
		}
		if of[l.source] == nil {
			order = append(order, l.source)
		}
		of[l.source] = append(of[l.source], l)
	}
	var b strings.Builder
	indent := ""
	if d.sources() > 1 {
		indent = "  "
	}
	for i, source := range order {
		if indent != "" {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(cmpOr(source, "SnmpLens") + "\n")
		}
		for _, l := range of[source] {
			when := l.from.Local().Format("15:04:05")
			if l.count > 1 {
				when += " - " + l.to.Local().Format("15:04:05")
			}
			fmt.Fprintf(&b, "%s%s  %s  %s", indent, when, strings.ToUpper(l.severity), l.text)
			if l.count > 1 {
				fmt.Fprintf(&b, " (%d times)", l.count)
			}
			b.WriteString("\n")
		}
	}
	if more > 0 {
		fmt.Fprintf(&b, "and %d more, in SnmpLens's journal\n", more)
	}
	return strings.TrimRight(b.String(), "\n")
}

func cmpOr(s, or string) string {
	if s == "" {
		return or
	}
	return s
}

// durationOf is how long an incident lasted, on the event that ends it.
func durationOf(e events.Event) string {
	from, err := time.Parse(time.RFC3339, stringifyParam(e.Params["startedAt"]))
	if err != nil {
		return ""
	}
	to, err := time.Parse(time.RFC3339, stringifyParam(e.Params["endedAt"]))
	if err != nil {
		return ""
	}
	return Lasted(max(to.Sub(from), 0))
}

// RenderFor is the subject and the body a destination is sent for an event,
// masked already if it masks them.
//
// The escaping follows the format the body is DECLARED as, because the body
// carries values that arrived from the network unauthenticated: one quote in a
// trap's OID turns a hand-written JSON payload into a parse error at the
// receiver, and one "<" ends a paragraph in an HTML mail and takes the rest of
// the message with it.
func RenderFor(cfg SinkConfig, e events.Event) (subject, body string) {
	if gathers(e) {
		return renderDigest(cfg, e)
	}
	return renderOne(cfg, e, cfg.Template)
}

func renderOne(cfg SinkConfig, e events.Event, tpl MessageTemplate) (subject, body string) {
	switch {
	case wholeRequest(cfg):
		return RenderWebhookTemplate(cfg.Webhook, e, cfg.Name, tpl)
	case htmlMail(cfg):
		return RenderHTMLTemplate(e, cfg.Name, tpl)
	}
	return RenderTemplate(e, cfg.Name, tpl)
}

func wholeRequest(cfg SinkConfig) bool {
	return cfg.Kind == SinkWebhook && strings.EqualFold(strings.TrimSpace(cfg.Webhook.PayloadMode), PayloadTemplate)
}

func htmlMail(cfg SinkConfig) bool {
	return cfg.Kind == SinkEmail && strings.EqualFold(strings.TrimSpace(cfg.Email.Format), EmailFormatHTML)
}

// renderDigest writes a gathered message. A body template that does not name
// the list was written for one alert, and would send "57 alerts" and none of
// them: SnmpLens's own body is sent under the template's subject instead. A
// webhook whose template is the whole request keeps its shape, which only the
// receiver knows, and has the list in {{summary}}.
func renderDigest(cfg SinkConfig, e events.Event) (subject, body string) {
	subject, body = renderOne(cfg, e, cfg.Template)
	if names(cfg.Template.Body, "digest") {
		return subject, body
	}
	list := stringifyParam(e.Params["digest"])
	switch {
	case wholeRequest(cfg):
		listed := e
		listed.Summary += "\n" + list
		_, body = renderOne(cfg, listed, cfg.Template)
	case htmlMail(cfg):
		body = `<div style="font:14px/1.5 -apple-system,Segoe UI,Roboto,sans-serif;color:#14171a">` + "\n" +
			`  <p style="margin:0 0 12px"><strong>` + html.EscapeString(e.Severity) + `</strong> — ` + html.EscapeString(e.Summary) + "</p>\n" +
			`  <pre style="margin:0;font:13px/1.5 Consolas,Menlo,monospace;white-space:pre-wrap">` + html.EscapeString(list) + "</pre>\n" +
			`  <p style="margin:12px 0 0;font-size:12px;color:#656d76">Sent by SnmpLens</p>` + "\n</div>"
	default:
		body = e.Summary + "\n\n" + list + "\n"
	}
	return subject, body
}

// names reports whether a template asks for a variable.
func names(src, variable string) bool {
	for _, t := range scan(src) {
		if t.kind != tokLiteral && t.name == variable {
			return true
		}
	}
	return false
}
