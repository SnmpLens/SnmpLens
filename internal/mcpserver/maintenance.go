package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/mib"
)

// The maintenances: planned work during which the alerts of some devices are not sent.

const (
	maintenancesDefault = 20
	maintenancesMax     = 100
	maintainedShown     = 30 // devices of one, before the others are counted
)

type maintenancesIn struct {
	Target string `json:"target,omitempty" jsonschema:"only those about this device, by its address or label"`
	Number int64  `json:"number,omitempty" jsonschema:"only this one, with the alerts that began during it and are not over"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit  int    `json:"limit,omitempty" jsonschema:"of those that are over, in a page: 20 unless given, 100 at most"`
}

type maintenancesOut struct {
	Now  string `json:"now" jsonschema:"what time it is on the person's computer, on whose clocks one is planned"`
	Zone string `json:"zone,omitempty"`
	// Going and Planned are on the first page.
	Going   []maintained `json:"inProgress,omitempty" jsonschema:"the first to end first"`
	Planned []maintained `json:"planned,omitempty"`
	Over    []maintained `json:"over,omitempty" jsonschema:"each time one was, the last first"`
	page
}

type maintained struct {
	Number   int64    `json:"number"`
	Reason   string   `json:"reason"`
	Targets  []string `json:"targets"`
	CutOff   []string `json:"cutOff,omitempty" jsonschema:"those that are in it because the others cut them off: only that they do not answer is withheld"`
	Others   int      `json:"moreTargets,omitempty" jsonschema:"how many more devices it has, or that were not granted"`
	From     string   `json:"from"`
	Until    string   `json:"until"`
	Repeats  string   `json:"repeats,omitempty" jsonschema:"daily, weekly or monthly, at the hours of its zone"`
	Days     []string `json:"days,omitempty"`
	Zone     string   `json:"zone,omitempty"`
	Next     string   `json:"next,omitempty" jsonschema:"when it comes next; absent for one that is switched off"`
	Off      bool     `json:"off,omitempty" jsonschema:"it does not come any more"`
	NotSent  int      `json:"alertsNotSent,omitempty" jsonschema:"how many alerts nobody was sent because of it"`
	Changed  bool     `json:"endChanged,omitempty" jsonschema:"it was ended before, or made longer than, it was planned to"`
	Standing []string `json:"notOver,omitempty" jsonschema:"the alerts that began during it and were not over at its end, or are not now"`
	More     int      `json:"moreNotOver,omitempty"`
}

func addMaintenances(s *mcp.Server, rs source) {
	add(s, rs, tool[maintenancesIn, maintenancesOut]{
		name: "maintenances", title: "Read the maintenances",
		description: "Planned work on devices, whose alerts are not sent meanwhile: what is in progress, planned and over, and with a number what of its devices is still wrong. Look here before saying that a device in trouble is a surprise, and for why an alert was not sent. Asks no device.",
		asked: func(in maintenancesIn) (string, string) {
			if in.Number > 0 {
				return in.Target, "#" + strconv.FormatInt(in.Number, 10)
			}
			return in.Target, ""
		},
		run: tools.maintenances,
	})
}

func (t tools) maintenances(ctx context.Context, in maintenancesIn) (maintenancesOut, error) {
	out := maintenancesOut{Now: time.Now().Format(time.RFC3339), Zone: maintenance.LocalZone()}
	f := maintenance.Filter{Limit: clamp(in.Limit, maintenancesDefault, maintenancesMax), Left: in.Number}
	if after := strings.TrimSpace(in.After); after != "" {
		number, began, _ := strings.Cut(after, "@")
		n, err := strconv.ParseInt(number, 10, 64)
		at, wrong := time.Parse(time.RFC3339, began)
		if err != nil || wrong != nil {
			return out, errNoPage
		}
		f.Before = maintenance.Key{Window: n, Start: at}
	}
	got, err := t.r.Maintenances(ctx, in.Target, f)
	if err != nil {
		return out, err
	}
	mibs, err := t.r.MIBs(ctx) // which name what is still wrong
	if err != nil {
		return out, err
	}
	kept := func(number int64) bool { return in.Number == 0 || in.Number == number }
	if in.After == "" {
		running := map[int64]bool{}
		for _, r := range got.Now {
			if running[r.Window] = true; kept(r.Window) {
				out.Going = append(out.Going, runOf(mibs, r))
			}
		}
		for _, w := range got.Windows {
			if kept(w.Number) && (w.Again != maintenance.Once || !running[w.Number]) {
				out.Planned = append(out.Planned, plannedOf(w))
			}
		}
	}
	size, more := sizeOf(out), got.More
	var last maintenance.Run
	for _, r := range got.Past {
		line := runOf(mibs, r)
		if kept(r.Window) {
			if size += sizeOf(line); size > pageBytes && last.Window != 0 {
				more = true
				break
			}
			out.Over = append(out.Over, line)
		}
		last = r
	}
	if in.Number > 0 && len(out.Going)+len(out.Planned)+len(out.Over) == 0 && !more {
		return out, fmt.Errorf("no maintenance of the granted targets has the number %d", in.Number)
	}
	out.page = pageOf(more, nil, func() string { return fmt.Sprintf("%d@%s", last.Window, stamp(last.Start)) })
	return out, nil
}

func runOf(mibs *mib.Service, r maintenance.Run) maintained {
	out := maintained{Number: r.Window, Reason: cut(r.Reason, maintenance.MaxReason), From: stamp(r.Start), Until: stamp(r.End), NotSent: r.Held, Changed: r.Moved(), More: r.More}
	out.Targets, out.CutOff, out.Others = maintainedOf(r.Devices, r.Others)
	for _, e := range r.Left {
		ev := eventOf(mibs, app.AgentEvent{Event: e})
		out.Standing = append(out.Standing, strings.TrimSpace(ev.Time+" "+ev.Object+" "+cut(oneLine(e.Summary), nameLength)))
	}
	return out
}

func plannedOf(w maintenance.Listed) maintained {
	out := maintained{Number: w.Number, Reason: cut(w.Reason, maintenance.MaxReason), From: stamp(w.Start), Until: stamp(w.End), Repeats: w.Again, Off: w.Off}
	out.Targets, out.CutOff, out.Others = maintainedOf(w.Devices, w.Others)
	if w.Again != maintenance.Once {
		out.Zone, out.Next = w.Zone, stamp(w.Next.From)
	}
	for _, d := range w.Days {
		out.Days = append(out.Days, agent.WeekDays[d-1])
	}
	if w.Last {
		out.Days = []string{"the last of the month"}
	}
	return out
}

// --- Proposing one ---

type maintenanceOffer struct {
	Number  int64    `json:"number,omitempty"`
	Reason  string   `json:"reason"`
	Targets []string `json:"targets"`
	CutOff  []string `json:"cutOff,omitempty" jsonschema:"those added with withCutOff"`
	Others  int      `json:"moreTargets,omitempty"`
	Stops   *stops   `json:"ifStopped,omitempty" jsonschema:"what its devices cut off. What is not inMaintenance has its alerts sent: propose it again with withCutOff, or say so"`
	From    string   `json:"from,omitempty" jsonschema:"on the clocks of the person's computer; as soon as they agree when absent"`
	Until   string   `json:"until,omitempty" jsonschema:"as soon as they agree when absent"`
	Next    string   `json:"next,omitempty" jsonschema:"the first time, for one that repeats"`
	offered
}

func (d tools) offerMaintenance(ctx context.Context, in agent.MaintenanceProposal) (maintenanceOffer, error) {
	p, err := d.r.CheckMaintenance(ctx, in)
	if err != nil {
		return maintenanceOffer{}, err
	}
	return maintenanceOfferOf(p), nil
}

func maintenanceOfferOf(p app.MaintenancePlan) maintenanceOffer {
	there := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Local().Format(time.RFC3339)
	}
	if r := p.Of; r.Window != 0 {
		out := maintenanceOffer{Number: r.Window, Reason: cut(r.Reason, maintenance.MaxReason), From: there(r.Start), Until: there(p.Until)}
		out.Targets, out.CutOff, out.Others = maintainedOf(r.Devices, r.Others)
		return out
	}
	w := p.Window
	out := maintenanceOffer{Reason: w.Reason, Until: there(w.End)}
	out.Targets, out.CutOff, out.Others = maintainedOf(w.Devices, 0)
	if p.Stops != nil {
		in := map[string]bool{}
		for _, d := range w.Devices {
			in[d.Address] = true
		}
		out.Stops = stopsOf(*p.Stops, in)
	}
	if !p.Now {
		out.From = there(w.Start)
	}
	if next, ok := w.Next(time.Now()); ok && w.Again != maintenance.Once {
		out.Next = there(next.From)
	}
	return out
}
