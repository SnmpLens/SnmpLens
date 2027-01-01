package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/availability"
)

// How much of a time the devices answered (design/availability.md), by the figures the
// person reads in the Monitor.

const (
	availabilityDays    = 30
	availabilityDefault = 50
	availabilityMax     = 200
)

// What a device comes to against the goal, in the words of the answer.
const (
	meetsGoal   = "meets"
	belowGoal   = "below"
	littleKnown = "tooLittleMeasured"
)

type availabilityIn struct {
	Target string `json:"target,omitempty" jsonschema:"one device, by its address or label: with each of its outages, and why nothing was measured when nothing was"`
	Site   string `json:"site,omitempty" jsonschema:"only those of this site"`
	Group  string `json:"group,omitempty" jsonschema:"only those of this group"`
	From   string `json:"from,omitempty" jsonschema:"since this day or time, or how long ago: 2027-01-01, 2027-01-01T08:00, 7d. 30 days ago unless given; up to 400 days are kept"`
	Until  string `json:"until,omitempty" jsonschema:"until the end of this day, or this time; now unless given"`
	Below  bool   `json:"onlyBelow,omitempty" jsonschema:"only those that answered less than is asked of them"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit  int    `json:"limit,omitempty" jsonschema:"devices in a page: 50 unless given, 200 at most"`
}

type availabilityOut struct {
	From     string  `json:"from"`
	Until    string  `json:"until"`
	Goal     float64 `json:"goalPercent" jsonschema:"how much of the time the person asks of each device"`
	Measured float64 `json:"leastMeasuredPercent" jsonschema:"how much of the time is to be measured for that to be judged"`
	// Count is of all of them, whatever the page and onlyBelow.
	Count   map[string]int `json:"count" jsonschema:"how many devices meet the goal, are below it, or were measured too little to say"`
	Devices []available    `json:"devices" jsonschema:"those below the goal first, the least available first"`
	Note    string         `json:"note,omitempty"`
	page
}

type available struct {
	Target      string   `json:"target"`
	Label       string   `json:"label,omitempty"`
	Percent     *float64 `json:"availablePercent" jsonschema:"of the time that was measured, outside its maintenances; null when nothing was"`
	Goal        string   `json:"goal" jsonschema:"meets, below or tooLittleMeasured, judged before the percentage was rounded"`
	Measured    float64  `json:"measuredPercent"`
	Outages     int      `json:"outages"`
	Down        string   `json:"down,omitempty" jsonschema:"how long in all"`
	Longest     string   `json:"longestOutage,omitempty"`
	Unmeasured  string   `json:"notMeasured,omitempty" jsonschema:"how long nothing is known: it is no outage"`
	Maintenance string   `json:"inMaintenance,omitempty" jsonschema:"how long, which counts neither way"`
	Listed      []wasSo  `json:"periods,omitempty" jsonschema:"with target: the last first"`
	More        int      `json:"morePeriods,omitempty"`
}

type wasSo struct {
	What     string `json:"what" jsonschema:"down, unknown or maintenance"`
	From     string `json:"from"`
	Until    string `json:"until,omitempty" jsonschema:"absent while it goes on"`
	For      string `json:"for" jsonschema:"how much of it counts, in the period and outside the maintenances"`
	Why      string `json:"why,omitempty"`
	Incident int64  `json:"incident,omitempty" jsonschema:"the incident that holds this outage, for the incidents tool"`
}

func addAvailability(s *mcp.Server, rs source) {
	add(s, rs, tool[availabilityIn, availabilityOut]{
		name: "availability", title: "Read how available the devices were",
		description: "How much of a period each device answered SNMP, against what the person asks of them, with its outages, how long, and how much was measured: for a report over a month, or which devices were down and when. Time nobody measured and maintenances count neither way. It says that a device answered, not that what it does worked. Asks no device.",
		asked: func(in availabilityIn) (string, string) {
			return in.Target, asked(in.Site, in.Group, period(in.From, in.Until))
		},
		run: tools.availability,
	})
}

func (t tools) availability(ctx context.Context, in availabilityIn) (availabilityOut, error) {
	out := availabilityOut{Devices: []available{}, Count: map[string]int{meetsGoal: 0, belowGoal: 0, littleKnown: 0}}
	now := time.Now()
	until, err := moment(in.Until, now, true)
	if err != nil {
		return out, err
	}
	if until.IsZero() || until.After(now) {
		until = now
	}
	from, err := moment(in.From, now, false)
	if err != nil {
		return out, err
	}
	if from.IsZero() {
		from = until.Add(-availabilityDays * 24 * time.Hour)
	}
	if !from.Before(until) {
		return out, fmt.Errorf("the period ends before it begins: it is %s", stamp(now))
	}
	var of []app.AgentDevice
	switch {
	case in.Target != "":
		d, err := t.r.Device(in.Target)
		if err != nil {
			return out, err
		}
		of = []app.AgentDevice{d}
	case in.Site != "":
		of, err = t.r.InSite(ctx, in.Site)
	default:
		of, err = t.r.Devices()
	}
	if err != nil {
		return out, err
	}
	if group := strings.TrimSpace(in.Group); group != "" {
		if of = slices.DeleteFunc(of, func(d app.AgentDevice) bool { return !strings.EqualFold(d.Group, group) }); len(of) == 0 {
			return out, fmt.Errorf("no granted target of those is in a group named %q", group)
		}
	}
	got, goal, err := t.r.Availability(ctx, of, availability.Query{Edges: []int64{from.UnixMilli(), until.UnixMilli()}, Listed: in.Target != ""})
	if err != nil {
		return out, err
	}
	out.From, out.Until, out.Goal, out.Measured = stamp(from), stamp(until), goal.Share, goal.Measured
	if got.Filling {
		out.Note = "SnmpLens is still going through the readings from before it kept this: some of what is not measured here will be."
	}
	label := map[string]string{}
	for _, d := range of {
		label[strings.TrimSpace(d.Address)] = d.Label
	}
	verdicts := map[int]string{availability.Met: meetsGoal, availability.Below: belowGoal, availability.Little: littleKnown}
	slices.SortStableFunc(got.Devices, func(a, b availability.Device) int {
		x, _ := a.Share()
		y, _ := b.Share()
		first := func(d availability.Device) int {
			return [...]int{availability.Below: 0, availability.Met: 1, availability.Little: 2}[goal.Judge(d.Sums)]
		}
		return cmp.Or(cmp.Compare(first(a), first(b)), cmp.Compare(x, y), cmp.Compare(a.Target, b.Target))
	})
	var lines []available
	for _, d := range got.Devices {
		line := available{Target: d.Target, Label: label[d.Target], Goal: verdicts[goal.Judge(d.Sums)], Measured: goal.Shown(d.Measured()), Outages: d.Outages,
			Down: lengthOf(d.Down), Longest: lengthOf(d.Longest), Unmeasured: lengthOf(d.Unknown), Maintenance: lengthOf(d.Maintenance), More: d.More}
		if line.Label == line.Target {
			line.Label = ""
		}
		if share, known := d.Share(); known {
			share = goal.Shown(share)
			line.Percent = &share
		}
		for _, l := range d.Listed {
			line.Listed = append(line.Listed, wasSoOf(l))
		}
		out.Count[line.Goal]++
		if !in.Below || line.Goal == belowGoal {
			lines = append(lines, line)
		}
	}
	at := 0
	if after := strings.TrimSpace(in.After); after != "" {
		if at = 1 + slices.IndexFunc(lines, func(l available) bool { return l.Target == after }); at == 0 {
			return out, errPageGone
		}
	}
	limit, size, more := clamp(in.Limit, availabilityDefault, availabilityMax), sizeOf(out), false
	for _, line := range lines[at:] {
		if size += sizeOf(line); len(out.Devices) > 0 && (len(out.Devices) == limit || size > pageBytes) {
			more = true
			break
		}
		out.Devices = append(out.Devices, line)
	}
	out.page = pageOf(more, nil, func() string { return out.Devices[len(out.Devices)-1].Target })
	return out, nil
}

func wasSoOf(l availability.Listed) wasSo {
	out := wasSo{What: l.Kind, From: stamp(time.UnixMilli(l.From)), For: lengthOf(l.Counts), Incident: l.Incident}
	if !l.Goes {
		out.Until = stamp(time.UnixMilli(l.To))
	}
	switch {
	case l.Kind == availability.Maintenance:
		out.Why = fmt.Sprintf("maintenance %d: %s", l.Number, cut(oneLine(l.Reason), nameLength))
	case l.Kind != availability.Unknown:
	case l.Why == availability.Off:
		out.Why = "SnmpLens was closed"
	case l.Why == availability.Stopped:
		out.Why = "its session was stopped"
	case l.Why == availability.First:
		out.Why = "it was not watched yet"
	default:
		out.Why = "nothing was read: SnmpLens or its computer stopped or slept, or the version of SNMP was switched off"
	}
	return out
}

// lengthOf writes a length of time, to the minute past an hour; nothing when there is none.
func lengthOf(ms int64) string {
	d := (time.Duration(ms) * time.Millisecond).Round(time.Second)
	if d == 0 {
		return ""
	}
	if d >= time.Hour {
		d = d.Round(time.Minute)
	}
	days, rest := d/(24*time.Hour), d%(24*time.Hour)
	said := ""
	if days > 0 {
		said = fmt.Sprintf("%dd", days)
	}
	for _, u := range []struct {
		of   time.Duration
		name string
	}{{time.Hour, "h"}, {time.Minute, "m"}, {time.Second, "s"}} {
		if n := rest / u.of; n > 0 {
			said += fmt.Sprintf("%d%s", n, u.name)
			rest %= u.of
		}
	}
	return said
}
