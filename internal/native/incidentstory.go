package native

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
)

// happening is a line of what happened in an incident: something somebody did or wrote, or
// the events that say one thing, a link that went down and came back.
type happening struct {
	at    time.Time
	entry *incidents.Entry
	// first and last are the events it begins and ends with, count how many there are, and
	// ids those the journal still has. over says that what first began ended with last.
	first, last incidents.Member
	count       int
	ids         []string
	over        bool
	// nth is which time it is, 0 for what happened once or when some are no longer known.
	nth int
}

// storyOf is what happened in an incident, oldest first, and how many of its events are no
// longer known.
func storyOf(d incidents.Detail) (story []*happening, lost int) {
	lost = max(0, d.Events-len(d.Members))
	for _, m := range d.Members {
		story = append(story, &happening{at: momentOf(m.Event.Ts), first: m, last: m, count: 1})
	}
	for i := range d.Entries {
		story = append(story, &happening{at: momentOf(d.Entries[i].At), entry: &d.Entries[i]})
	}
	// What was done of an event was done after it.
	slices.SortStableFunc(story, func(a, b *happening) int { return a.at.Compare(b.at) })

	out := story[:0]
	since := map[string]*happening{} // the last line about each thing
	for _, h := range story {
		if h.entry != nil {
			out = append(out, h)
			continue
		}
		if !h.first.Gone {
			h.ids = []string{h.first.Event.ID}
		}
		of, m := since[h.first.Subject], h.first
		if of != nil && !of.over {
			ends := of.first.Phase == incidents.Begins && m.Phase == incidents.Ends
			again := out[len(out)-1] == of && of.first.Phase == m.Phase && of.first.Event.OID == m.Event.OID && of.first.Event.Kind == m.Event.Kind
			if ends || again {
				of.last, of.over = m, ends
				of.count++
				of.ids = append(of.ids, h.ids...)
				continue
			}
		}
		since[m.Subject] = h
		out = append(out, h)
	}
	if lost == 0 {
		times := map[string]int{}
		for _, h := range out {
			if h.entry == nil && h.first.Phase == incidents.Begins {
				times[h.first.Subject]++
				h.nth = times[h.first.Subject]
			}
		}
		for _, h := range out {
			if h.entry == nil && times[h.first.Subject] < 2 {
				h.nth = 0
			}
		}
	}
	return out, lost
}

func momentOf(ts string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, ts)
	return t
}

// eventNamed is what an event of an incident is called: a trap by the name of its OID, with
// the port it is about, since its title says no more than where it is from.
func (u *ui) eventNamed(e events.Event) string {
	if e.Category != events.CategoryTrap || e.OID == "" {
		return u.eventTitle(e)
	}
	name := u.eventOID(e).name
	if port := portNamed(e); port != "" {
		name += " · " + port
	}
	return name
}

// portNamed is the port a trap is about, when it says so.
func portNamed(e events.Event) string {
	switch v := e.Params["ifIndex"].(type) {
	case nil:
		return ""
	case string:
		return "ifIndex " + v
	case float64:
		return "ifIndex " + strconv.FormatInt(int64(v), 10)
	default:
		return "ifIndex " + fmt.Sprint(v)
	}
}

// happeningText is a line in words, and what is said under it.
func (u *ui) happeningText(h *happening) (text string, under []string) {
	tr := u.tr
	if e := h.entry; e != nil {
		return u.entryText(*e), nil
	}
	text = u.eventNamed(h.first.Event)
	if h.over {
		under = append(under, tr.T("native.incidents.backAfter", "time", lengthShort(momentOf(h.last.Event.Ts).Sub(h.at))))
	}
	if h.nth > 0 {
		under = append(under, tr.T("native.incidents.nth", "n", h.nth))
	}
	if extra := h.count; extra > 2 || extra == 2 && !h.over {
		under = append(under, tr.T("native.incidents.events", "count", extra))
	}
	if h.first.ByItself {
		under = append(under, tr.T("native.incidents.byItself"))
	}
	if len(h.ids) == 0 {
		under = append(under, tr.T("native.incidents.gone"))
	}
	return text, under
}

// entryText is something that was done to an incident, in words.
func (u *ui) entryText(e incidents.Entry) string {
	tr := u.tr
	count, _ := strconv.Atoi(e.Is)
	switch e.Did {
	case incidents.DidOpen:
		return tr.T("native.incidents.did.open", "count", count)
	case incidents.DidAdd:
		return tr.T("native.incidents.did.add", "count", count)
	case incidents.DidRemove:
		if e.Was != "" {
			return tr.T("native.incidents.did.moved", "count", count, "number", "#"+e.Was)
		}
		return tr.T("native.incidents.did.remove", "count", count)
	case incidents.DidTitle:
		return tr.T("native.incidents.did.title", "is", u.anon.shownText(e.Is))
	case incidents.DidDevice:
		if e.Is == "" {
			return tr.T("native.incidents.did.noDevice")
		}
		return tr.T("native.incidents.did.device", "is", u.incidentDevice(e.Is))
	case incidents.DidSeverity:
		return tr.T("native.incidents.did.severity", "was", u.vocabulary(severityKeys, e.Was), "is", u.vocabulary(severityKeys, e.Is))
	case incidents.DidAssignee:
		if e.Is == "" {
			return tr.T("native.incidents.did.unassigned")
		}
		return tr.T("native.incidents.did.assignee", "is", u.anon.shownSecret(e.Is))
	case incidents.DidFollows:
		if e.Is == "" {
			return tr.T("native.incidents.did.stopsFollowing")
		}
		return tr.T("native.incidents.did.follows")
	case incidents.DidStatus:
		switch e.Is {
		case incidents.Resolved:
			return tr.T("native.incidents.did.resolved")
		case incidents.Closed:
			return tr.T("native.incidents.did.closed")
		}
		return tr.T("native.incidents.did.opened")
	}
	return u.anon.shownText(e.Text) // a note, or what a later version writes
}

// incidentReport is an incident as a text to be sent to somebody: what it is, how it ended,
// and all that happened, oldest first.
func (u *ui) incidentReport(d incidents.Detail, now time.Time) string {
	tr := u.tr
	var b strings.Builder
	line := func(name, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%s: %s\n", name, value)
		}
	}
	fmt.Fprintf(&b, "%s %s\n\n", numbered(d.Number), u.incidentTitle(d.Incident))
	line(tr.T("native.incidents.col.status"), u.say(incidentWords[d.Status]))
	line(tr.T("native.incidents.col.severity"), u.vocabulary(severityKeys, d.Severity))
	line(tr.T("native.incidents.col.device"), u.incidentDevice(d.Device))
	line(tr.T("native.incidents.col.assignee"), u.anon.shownSecret(d.Assignee))
	line(tr.T("native.incidents.col.began"), eventTime(cmpOr(d.FirstAt, d.OpenedAt)))
	if d.EndedAt != "" {
		line(tr.T("native.incidents.col.ended"), eventTime(d.EndedAt))
	}
	line(tr.T("native.incidents.col.lasted"), lengthShort(d.Lasted(now)))
	line(tr.T("native.incidents.col.events"), strconv.Itoa(d.Events))
	line(tr.T("native.incidents.resolution"), u.anon.shownText(d.Resolution))

	story, lost := storyOf(d)
	fmt.Fprintf(&b, "\n%s\n", tr.T("native.incidents.story"))
	for _, h := range story {
		text, under := u.happeningText(h)
		if e := h.entry; e != nil && e.By != "" {
			under = append(under, u.anon.shownSecret(e.By))
		}
		fmt.Fprintf(&b, "%s  %s", h.at.Local().Format("02/01/2006 15:04"), strings.ReplaceAll(text, "\n", "\n    "))
		if len(under) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(under, ", "))
		}
		b.WriteByte('\n')
		if e := h.entry; e != nil && e.Did == incidents.DidStatus && e.Text != "" {
			fmt.Fprintf(&b, "    %s\n", strings.ReplaceAll(u.anon.shownText(e.Text), "\n", "\n    "))
		}
	}
	if lost > 0 {
		b.WriteString(tr.T("native.incidents.lost", "count", lost) + "\n")
	}
	return b.String()
}
