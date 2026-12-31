package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/calc"
	"SnmpLens/pkg/devicesheet"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/mib"
)

// problems: what is wrong with the network, whole, in one call. The map says what is
// wrong with the devices and what joins them, the devices what they run on, and the
// journal what was seen and is not over. Asked one tool at a time, an agent read each
// answer to find the three lines that matter, and missed those at the end of the
// longest.

const (
	aboutHealth = "health"
	aboutAlerts = "alerts"

	problemsDefault = 50
	problemsMax     = 200

	// What a memory, a disk, a processor may hold before it is said.
	fullMajor, fullMinor = 95.0, 90.0
	batteryShort         = 10 // minutes left
)

// problemsAbout are what is looked at; the traffic only when it is asked for, since it
// is counted over ten seconds.
var problemsAbout = []string{layers.Links, layers.Vlans, layers.Tree, layers.Routes, layers.VPN, layers.Served, aboutHealth, aboutAlerts, agent.MapTraffic}

type problemsIn struct {
	narrowed
	About       []string `json:"about,omitempty" jsonschema:"what to look at, all of it but traffic when left out: links (speed, duplex, aggregates), vlans, stp (spanning tree), routing (OSPF, BGP, EIGRP, shared gateways), vpn (tunnels), services (DNS, NTP, RADIUS and the like), health (disks, memory, processors, UPSs), alerts (what SnmpLens's journal holds that is not over), traffic (links nearly full or losing packets). Fewer are quicker to read. Devices that do not answer are always said"`
	MinSeverity string   `json:"minSeverity,omitempty" jsonschema:"warning, minor, major or critical: this one and those above"`
	Fresh       bool     `json:"fresh,omitempty" jsonschema:"read the devices again instead of answering from what was read in the last minutes"`
	After       string   `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit       int      `json:"limit,omitempty" jsonschema:"problems in a page: 50 unless given, 200 at most"`
}

type problemsOut struct {
	Read    string `json:"read" jsonschema:"when the devices were read"`
	Devices int    `json:"devices" jsonschema:"how many devices were looked at"`
	Total   int    `json:"total" jsonschema:"how many problems there are, on every page"`
	// Summary is how many of each there are.
	Summary  []problemCount `json:"summary,omitempty" jsonschema:"how many there are of each, on the first page"`
	Problems []problem      `json:"problems" jsonschema:"the most severe first"`
	Unknown  []string       `json:"unknown,omitempty" jsonschema:"what could not be looked at: it is not known to be right"`
	page
}

type problemCount struct {
	Severity string `json:"severity"`
	What     string `json:"what"`
	Count    int    `json:"count"`
}

type problem struct {
	mapProblem
	Address string `json:"address,omitempty"`
	Site    string `json:"site,omitempty"`
	Last    string `json:"last,omitempty" jsonschema:"when it was last said, for what the journal holds"`
	Times   int    `json:"times,omitempty" jsonschema:"how many events say so"`
	// Maintenance is of its device.
	Maintenance string `json:"maintenance,omitempty" jsonschema:"somebody is working on this device: until when and why. It is to be expected"`
}

func addProblems(s *mcp.Server, rs source) {
	add(s, rs, tool[problemsIn, problemsOut]{
		name: "problems", title: "What is wrong", device: true,
		description: "Everything that is wrong with the network, or with one site, one group or one device, in one call and the most severe first: devices that do not answer, tunnels and routing sessions that are down, links with a fault, full disks, UPSs on battery, alerts nobody acknowledged. Each with the devices, what was read and since when. Start here for any question about how the network is. A large network takes a few minutes: ask again when told to.",
		asked: func(in problemsIn) (string, string) {
			around := in.Around
			in.Around = ""
			return around, asked(in.words(), strings.Join(in.About, ", "))
		},
		run: tools.problems,
	})
}

func (t tools) problems(ctx context.Context, in problemsIn) (problemsOut, error) {
	out := problemsOut{Problems: []problem{}}
	about := in.About
	if len(about) == 0 {
		about = problemsAbout[:len(problemsAbout)-1]
	}
	var ask []string
	for _, a := range about {
		if !slices.Contains(problemsAbout, a) {
			return out, fmt.Errorf("there is no %q to look at: it is one of %s", a, strings.Join(problemsAbout, ", "))
		}
		if a != aboutHealth && a != aboutAlerts {
			ask = append(ask, a)
		}
	}
	least, err := oneOf("severity", in.MinSeverity, eventSeverities)
	if err != nil {
		return out, err
	}
	from := 0
	if after := strings.TrimSpace(in.After); after != "" {
		if from, err = strconv.Atoi(after); err != nil || from < 1 {
			return out, errors.New("after is the next of a page this tool gave")
		}
	}
	got, err := t.r.Map(ctx, nil, ask, in.Fresh && from == 0)
	if err != nil {
		return out, err
	}
	m := mapWords{got, nodeNames(got)}
	keep, err := m.scope(in.narrowed)
	if err != nil {
		return out, err
	}
	var all []problem
	for _, p := range m.problems(keep) {
		all = append(all, problem{mapProblem: p})
	}
	node := map[string]string{} // of a granted device, by its address
	var answer []string
	for id, d := range m.Asked {
		node[d.Address] = id
	}
	for i := range m.Nodes {
		n := &m.Nodes[i]
		if d := m.Asked[n.ID]; d.Address != "" && keep.node(n.ID) {
			out.Devices++
			if !n.Silent && !m.Barred(n.ID) {
				answer = append(answer, d.Address)
			}
		}
	}
	at := func(address string, p mapProblem) problem {
		p.at = node[address]
		p.Device = m.names[p.at]
		return problem{mapProblem: p}
	}
	if slices.Contains(about, aboutHealth) && len(answer) > 0 {
		health, err := t.r.Health(ctx, answer, in.Fresh && from == 0)
		if err != nil {
			return out, err
		}
		slices.Sort(answer)
		for _, a := range answer {
			for _, p := range healthProblems(health[a]) {
				all = append(all, at(a, p))
			}
		}
	}
	// With nothing supervising there is no journal to ask, and the rest stands.
	if alerts, since, err := t.r.OpenAlerts(ctx); err != nil {
		if ctx.Err() != nil {
			return out, err
		}
		if slices.Contains(about, aboutAlerts) {
			out.Unknown = append(out.Unknown, "the alerts and since when a device stopped answering: "+err.Error())
		}
	} else {
		for i := range all {
			if d := m.Asked[all[i].at]; all[i].Since == "" && m.Unread[all[i].at] != "" && d.Address != "" {
				all[i].Since = stamp(since[d.Address])
			}
		}
		if slices.Contains(about, aboutAlerts) {
			mibs, err := t.r.MIBs(ctx)
			if err != nil {
				return out, err
			}
			if in.narrowed == (narrowed{}) { // of no device: the computer that supervises
				all = append(all, clockProblems(t.watchOf(ctx))...)
			}
			for _, a := range alerts {
				if id, ok := node[a.Target]; ok && keep.node(id) {
					p := at(a.Target, alertProblem(mibs, a))
					p.Times = a.Count
					if p.Since == "" {
						p.Last = a.Ts
					}
					all = append(all, p)
				}
			}
		}
	}
	if least != "" {
		all = slices.DeleteFunc(all, func(p problem) bool { return events.ParseSeverity(p.Severity) < events.ParseSeverity(least) })
	}
	worstFirst(all, func(p problem) string { return p.Severity })

	out.Read, out.Total = stamp(m.Read.Truncate(time.Second)), len(all)
	out.Unknown = append(out.Unknown, warned(m.Warnings)...)
	if from > 0 && from >= len(all) {
		return out, errors.New("after is not a next of this list: start again without it")
	}
	if from == 0 {
		out.Summary = summed(all)
	}
	sites := m.sitesOf()
	worked, _ := t.r.Maintained(ctx) // what cannot be asked was said of the alerts
	limit, size, more := clamp(in.Limit, problemsDefault, problemsMax), sizeOf(out), false
	next := from
	for _, p := range all[from:] {
		p.Address, p.Site = m.Asked[p.at].Address, cut(sites[p.at], nameLength)
		if r, ok := worked[p.Address]; ok {
			p.Maintenance = untilOf(r)
		}
		if size += sizeOf(p); len(out.Problems) > 0 && (len(out.Problems) == limit || size > pageBytes) {
			more = true
			break
		}
		out.Problems = append(out.Problems, p)
		next++
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(next) })
	return out, nil
}

// summed is how many problems there are of each kind, in the order they come.
func summed(all []problem) []problemCount {
	var out []problemCount
	at := map[problemCount]int{}
	for _, p := range all {
		k := problemCount{Severity: p.Severity, What: p.What}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, k)
		}
		out[i].Count++
	}
	return out
}

// healthProblems is what is wrong with what a device runs on.
func healthProblems(h app.AgentHealth) []mapProblem {
	var out []mapProblem
	say := func(severity, what, reading string) {
		out = append(out, mapProblem{Severity: severity, What: what, Reading: cut(reading, readingLength)})
	}
	full := func(what string, of []devicesheet.Store, severe, less string) {
		for _, s := range of {
			use, ok := s.Use()
			if !ok || use < fullMinor {
				continue
			}
			severity := less
			if use >= fullMajor {
				severity = severe
			}
			say(severity, what, strings.TrimSpace(fmt.Sprintf("%s %.1f %% used", s.Name, use)))
		}
	}
	if r := h.Hardware; r != nil {
		full("a disk is nearly full", r.Disks, "major", "minor")
		full("the memory is nearly full", r.Memory, "minor", "warning")
		mean := 0.0
		for _, p := range r.Processors {
			mean += p.Load / float64(len(r.Processors))
		}
		if mean >= fullMinor {
			say("minor", "the processors are nearly all busy", fmt.Sprintf("%.0f %% over the last minute", mean))
		}
	}
	u := h.Power
	if u == nil {
		return out
	}
	left := ""
	if u.Charge != nil {
		left = fmt.Sprintf("%d %% charged", *u.Charge)
	}
	if u.Minutes != nil {
		left = strings.TrimPrefix(left+fmt.Sprintf(", %d minutes left", *u.Minutes), ", ")
	}
	if u.OnBattery {
		reading := left
		if u.Seconds > 0 {
			reading = strings.TrimSuffix(fmt.Sprintf("for %s, %s", time.Duration(u.Seconds)*time.Second, left), ", ")
		}
		say("critical", "the UPS is on battery: there is no mains", reading)
	}
	switch {
	case u.Low:
		say("critical", "the UPS's battery is nearly empty", left)
	case !u.OnBattery && u.Minutes != nil && *u.Minutes < batteryShort && u.Charge != nil && *u.Charge >= 90:
		say("minor", "the UPS would not last long without mains, though charged", left)
	}
	if u.Replace {
		say("major", "the UPS wants its battery replaced", "")
	}
	if u.Bypassed {
		say("major", "the UPS is bypassed: what is behind it is not protected", "")
	}
	if u.Off {
		say("critical", "the UPS feeds nothing", "")
	}
	if u.Alarms > 0 {
		say("minor", "the UPS has alarms of its own", fmt.Sprintf("%d in upsAlarmTable", u.Alarms))
	}
	return out
}

// clockProblems are what the watch of the time servers alerts about.
func clockProblems(w *watching) []problem {
	var out []problem
	if w == nil {
		return nil
	}
	say := func(severity, what, reading, since string) {
		out = append(out, problem{mapProblem: mapProblem{Severity: severity, What: what, Reading: reading, Since: since}})
	}
	if w.Off != "" && w.AheadMs != nil {
		way, by := "ahead of", *w.AheadMs
		if by < 0 {
			way, by = "behind", -by
		}
		say("major", "the clock of the computer that supervises is off", fmt.Sprintf("%d ms %s its time servers", by, way), w.Off)
	}
	if w.None != "" {
		say("major", "no time server gives the time any more", "", w.None)
	}
	for _, s := range w.Servers {
		if s.Since != "" && s.Is != "right" && w.None == "" {
			say("warning", "a time server is no use", s.Name+": "+s.Is, s.Since)
		}
	}
	return out
}

// alertProblem is an alert of the journal as a problem.
func alertProblem(mibs *mib.Service, a app.AgentAlert) mapProblem {
	p := mapProblem{Severity: a.Severity}
	oid := strings.TrimPrefix(a.OID, ".")
	name := ""
	if calc.IsKey(oid) {
		name, _ = a.Params["oid"].(string)
	} else if oid != "" {
		name, _ = notificationOrObject(mibs, oid)
	}
	name = firstOf(cut(name, 200), oid)
	if a.Category == events.CategoryTrap {
		p.What, p.Reading = "it sent the notification "+name, cut(a.Summary, readingLength)
		if port, ok := a.Params["ifIndex"]; ok {
			p.Port = "ifIndex " + cut(fmt.Sprint(port), 20)
		}
		return p
	}
	p.What, p.Since = "a reading is out of its bounds: "+name, a.Ts
	p.Reading = cut(a.Summary, readingLength)
	return p
}
