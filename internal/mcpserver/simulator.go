package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/simulator"
)

// The simulated devices: pretended network equipment on the person's own computer.

const (
	simulatedDefault = 50
	simulatedMax     = 200
	changesShown     = 25
	modelLines       = 1000
)

type simulatorIn struct {
	Device string `json:"device,omitempty" jsonschema:"read this one whole, by its name or address: what can be set on it, how it can break down, what it did last"`
	Models bool   `json:"models,omitempty" jsonschema:"list the models a device can be made from instead"`
	Model  string `json:"model,omitempty" jsonschema:"read the file of this model, by its id"`
	Search string `json:"search,omitempty" jsonschema:"only the devices, or the models, with this in their name, model, vendor or network"`
	After  string `json:"after,omitempty" jsonschema:"next of the previous page, to go on from it"`
	Limit  int    `json:"limit,omitempty" jsonschema:"devices in a page: 50 unless given, 200 at most"`
}

type simulatorOut struct {
	Devices  []simulated    `json:"devices,omitempty"`
	Networks map[string]int `json:"networks,omitempty" jsonschema:"the generated networks and how many devices are of each, on the first page"`
	Page     *simulatedPage `json:"page,omitempty" jsonschema:"of the device asked for"`
	Models   []simModel     `json:"models,omitempty"`
	File     string         `json:"file,omitempty" jsonschema:"of the model asked for: JSON, without its translations"`
	Total    int            `json:"total"`
	Note     string         `json:"note,omitempty"`
	page
}

type simulated struct {
	Name     string   `json:"name"`
	Target   string   `json:"address" jsonschema:"what it is as a target"`
	Model    string   `json:"model"`
	Running  bool     `json:"running"`
	Versions []string `json:"versions,omitempty"`
	Network  string   `json:"network,omitempty"`
	Pilot    bool     `json:"autopilot,omitempty" jsonschema:"its values live by themselves"`
	Broken   []string `json:"brokenDown,omitempty" jsonschema:"the breakdowns under way"`
	Faults   []string `json:"faults,omitempty" jsonschema:"what it is made to do wrong when it answers"`
	Adjusted int      `json:"adjusted,omitempty" jsonschema:"how many of its values the person set"`
}

type simulatedPage struct {
	Clock      string         `json:"clock,omitempty" jsonschema:"its own time, which goes faster than the real one when speed says so"`
	Pilot      *simPilot      `json:"autopilot,omitempty"`
	Controls   []simControl   `json:"controls"`
	Computed   []simComputed  `json:"computed,omitempty" jsonschema:"what it works out from its controls"`
	Breakdowns []simBreakdown `json:"breakdowns,omitempty"`
	Under      []simRun       `json:"underWay,omitempty"`
	Changes    []simChange    `json:"changes,omitempty" jsonschema:"what changed on it, the last first"`
}

type simPilot struct {
	On     bool   `json:"on"`
	Rhythm string `json:"rhythm,omitempty"`
	Speed  int    `json:"speed,omitempty" jsonschema:"times faster than the real time"`
	Every  string `json:"breaksDownEvery,omitempty" jsonschema:"about; never when absent"`
}

type simControl struct {
	Key    string         `json:"key" jsonschema:"followed by .1, .2 and so on for one of its rows, when it has some"`
	Name   string         `json:"name"`
	Rows   int            `json:"rows,omitempty"`
	Unit   string         `json:"unit,omitempty"`
	Min    *float64       `json:"min,omitempty"`
	Max    *float64       `json:"max,omitempty"`
	Wrong  string         `json:"wrongPast,omitempty"`
	States []string       `json:"states,omitempty"`
	Value  any            `json:"value" jsonschema:"what it is, on most of its rows"`
	Else   map[string]any `json:"otherRows,omitempty" jsonschema:"the rows where it is something else"`
	By     string         `json:"by,omitempty" jsonschema:"what moves it: a breakdown, what it follows, or itself"`
}

type simComputed struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
	Unit  string `json:"unit,omitempty"`
	Tone  string `json:"is,omitempty" jsonschema:"warn or bad when it is not well"`
}

type simBreakdown struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Note  string `json:"note,omitempty"`
	Rows  int    `json:"rows,omitempty" jsonschema:"it is about one of so many: which is to be said, from 1"`
	About string `json:"about,omitempty"`
}

type simRun struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Row     int    `json:"row,omitempty"`
	Started string `json:"started"`
	Next    string `json:"next,omitempty" jsonschema:"when its next step comes, or its end"`
}

type simChange struct {
	At   string   `json:"at"`
	What string   `json:"what"`
	From string   `json:"from,omitempty"`
	To   string   `json:"to,omitempty"`
	Why  string   `json:"why,omitempty"`
	Sent []string `json:"sentTo,omitempty"`
}

type simModel struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Vendor   string   `json:"vendor,omitempty"`
	Category string   `json:"category,omitempty"`
	Says     string   `json:"says,omitempty"`
	Own      bool     `json:"added,omitempty" jsonschema:"the person added it"`
	Params   []string `json:"parameters,omitempty"`
}

func addSimulator(s *mcp.Server, rs source) {
	add(s, rs, tool[simulatorIn, simulatorOut]{
		name: "simulator", title: "Read the simulated devices",
		description: "The devices SnmpLens pretends to be, on the person's computer, to try or to show something without equipment: which there are and run, what can be set on one and how it can break down, the models they are made from, and the file of a model. Their SNMP answers are read with the other tools once they are granted targets.",
		asked: func(in simulatorIn) (string, string) {
			what := ""
			if in.Models {
				what = "models"
			}
			return in.Device, asked(what, in.Model, in.Search)
		},
		run: tools.simulator,
	})
}

func (t tools) simulator(ctx context.Context, in simulatorIn) (simulatorOut, error) {
	switch {
	case in.Model != "":
		return t.simModel(in)
	case in.Models:
		return t.simModels(ctx, in)
	case in.Device != "":
		return t.simDevice(ctx, in)
	}
	out := simulatorOut{Devices: []simulated{}}
	list, open, err := t.r.Simulated(ctx)
	if err != nil {
		return out, err
	}
	if !open && len(list) > 0 {
		out.Note = "SnmpLens's window is not open, and simulated devices run in it: none answers now."
	}
	if in.After == "" {
		out.Networks = map[string]int{}
		for _, d := range list {
			if d.Network != "" {
				out.Networks[cut(d.Network, nameLength)]++
			}
		}
	}
	list = slices.DeleteFunc(list, func(d app.SimulatedDevice) bool {
		return in.Search != "" && !holds(in.Search, d.Name, d.Model, d.Network, app.SimulatedTargetOf(d))
	})
	out.Total = len(list)
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	from = min(from, len(list))
	limit, size, more := clamp(in.Limit, simulatedDefault, simulatedMax), sizeOf(out), false
	for i, d := range list[from:] {
		line := simulatedOf(d)
		if size += sizeOf(line); i > 0 && (i == limit || size > pageBytes) {
			more = true
			break
		}
		out.Devices = append(out.Devices, line)
	}
	out.page = pageOf(more, nil, func() string { return strconv.Itoa(from + len(out.Devices)) })
	return out, nil
}

func simulatedOf(d app.SimulatedDevice) simulated {
	out := simulated{Name: cut(d.Name, nameLength), Target: app.SimulatedTargetOf(d), Model: d.Model, Running: d.Running, Versions: d.Versions,
		Network: cut(d.Network, nameLength), Pilot: d.Pilot, Faults: faultsSaid(d.Faults), Adjusted: d.Adjusted}
	for _, b := range d.Breakdowns {
		out.Broken = append(out.Broken, simulator.NameAt(b.Name, b.Spot))
	}
	return out
}

func faultsSaid(f simulator.Faults) []string {
	var out []string
	say := func(yes bool, format string, of ...any) {
		if yes {
			out = append(out, fmt.Sprintf(format, of...))
		}
	}
	say(f.Mute, "answers nothing")
	say(f.LatencyMs > 0 || f.JitterMs > 0, "answers after %d ms, up to %d more", f.LatencyMs, f.JitterMs)
	say(f.LossPercent > 0, "loses %d %% of the requests", f.LossPercent)
	say(f.ErrorPercent > 0 && f.Error != "", "answers %s to %d %% of them", f.Error, f.ErrorPercent)
	say(f.OutageSec > 0, "is silent %d s every %d s", f.OutageSec, f.OutageEverySec)
	say(f.CounterSpeed > 1, "its counters go %d times faster", f.CounterSpeed)
	return out
}

func (t tools) simDevice(ctx context.Context, in simulatorIn) (simulatorOut, error) {
	var out simulatorOut
	d, p, err := t.r.SimulatedPage(ctx, in.Device)
	if err != nil {
		return out, err
	}
	out.Devices, out.Total = []simulated{simulatedOf(d)}, 1
	out.Page = pageSaid(p)
	return out, nil
}

func pageSaid(p simulator.DevicePage) *simulatedPage {
	out := &simulatedPage{Clock: stamp(p.Clock), Controls: []simControl{},
		Pilot: &simPilot{On: p.Pilot.On, Rhythm: p.Pilot.Rhythm, Speed: p.Pilot.Speed, Every: p.Pilot.Every}}
	// The rows of a control are next to one another.
	for i := 0; i < len(p.Controls); {
		n := i + 1
		if p.Controls[i].Row > 0 {
			for n < len(p.Controls) && p.Controls[n].Name == p.Controls[i].Name && idOf(p.Controls[n].Key) == idOf(p.Controls[i].Key) {
				n++
			}
		}
		out.Controls = append(out.Controls, controlSaid(p.Controls[i:n]))
		i = n
	}
	for _, c := range p.Computed {
		line := simComputed{Name: simulator.NameAt(c.Name, c.Spot), Value: tenth(c.Value), Unit: c.Unit}
		if c.State != nil {
			line.Value = c.State.Name
			if c.State.Tone != "good" && c.State.Tone != "none" {
				line.Tone = c.State.Tone
			}
		} else if c.Rows > 1 {
			// Numbers worked out for each row are read over SNMP.
			continue
		}
		if c.Rows > 1 && line.Tone == "" {
			continue // a row that is well
		}
		out.Computed = append(out.Computed, line)
	}
	for _, b := range p.Breakdowns {
		out.Breakdowns = append(out.Breakdowns, simBreakdown{ID: b.ID, Name: b.Name, Note: cut(b.Note, 300), Rows: b.Rows, About: b.Each})
	}
	for _, r := range p.Runs {
		out.Under = append(out.Under, simRun{Name: simulator.NameAt(r.Name, r.Spot), ID: r.ID, Row: r.Row, Started: stamp(r.Started), Next: stamp(r.Next)})
	}
	for i := len(p.Changes) - 1; i >= 0 && len(out.Changes) < changesShown; i-- {
		out.Changes = append(out.Changes, changeSaid(p.Changes[i]))
	}
	return out
}

// idOf is a control's own, of a key that names one of its rows.
func idOf(key string) string {
	if i := strings.LastIndexByte(key, '.'); i > 0 {
		return key[:i]
	}
	return key
}

func tenth(v float64) float64 { return math.Round(v*10) / 10 }

func controlSaid(rows []simulator.PageControl) simControl {
	c := rows[0]
	out := simControl{Key: c.Key, Name: c.Name}
	value := func(c simulator.PageControl) any {
		for _, s := range c.States {
			if s.Value == int(c.Value) {
				return s.Name
			}
		}
		return tenth(c.Value)
	}
	if c.Row > 0 {
		out.Key, out.Rows = idOf(c.Key), len(rows)
	}
	if l := c.Level; l != nil {
		out.Unit, out.Min, out.Max = l.Unit, &l.Min, &l.Max
		var past []string
		if l.Low != nil {
			past = append(past, "below "+strconv.FormatFloat(*l.Low, 'f', -1, 64))
		}
		if l.High != nil {
			past = append(past, "above "+strconv.FormatFloat(*l.High, 'f', -1, 64))
		}
		out.Wrong = strings.Join(past, ", ")
	}
	for _, s := range c.States {
		out.States = append(out.States, s.Name)
	}
	times, by := map[any]int{}, []string{}
	for _, r := range rows {
		times[value(r)]++
		if r.Held != "" && !slices.Contains(by, r.Held) {
			by = append(by, r.Held)
		}
	}
	for _, r := range rows {
		if v := value(r); out.Value == nil || times[v] > times[out.Value] {
			out.Value = v
		}
	}
	for _, r := range rows {
		if v := value(r); v != out.Value {
			if out.Else == nil {
				out.Else = map[string]any{}
			}
			out.Else[strconv.Itoa(r.Row)] = v
		}
	}
	switch {
	case len(by) > 0:
		out.By = strings.Join(by, ", ")
	case c.Goes == simulator.GoesAfter && !c.ByHand:
		out.By = "follows " + strings.Join(c.After, ", ")
	case c.Goes == simulator.GoesAlone && !c.ByHand:
		out.By = "itself"
	}
	return out
}

func changeSaid(c simulator.Change) simChange {
	out := simChange{At: stamp(c.At), From: cut(c.From, 100), To: cut(c.To, 100), Sent: c.Sent}
	name := simulator.NameAt(cmp.Or(c.Object, c.Name, c.OID), c.Spot)
	switch c.Kind {
	case simulator.ChangeValue:
		out.What = name
	case simulator.ChangeNotification:
		out.What = "sent " + c.Name
	case simulator.ChangeBreakdown:
		out.What = "breakdown: " + simulator.NameAt(c.Name, c.Spot)
	case simulator.ChangeMended:
		out.What = "over: " + simulator.NameAt(c.Name, c.Spot)
	default:
		out.What = c.Kind + ": " + name
	}
	if c.Others > 0 {
		out.What += fmt.Sprintf(" (and %d others)", c.Others)
	}
	if w := c.Why; w != nil {
		of := simulator.NameAt(w.Name, w.Spot)
		switch w.Kind {
		case simulator.CauseOver, simulator.CauseUnder:
			out.Why = strings.TrimSpace(fmt.Sprintf("%s is %v, %s %v %s", of, tenth(w.Value), w.Kind, w.Limit, w.Unit))
		case simulator.CauseState:
			out.Why = of + " is " + w.State
		case simulator.CauseHand:
			out.Why = "a person set it"
		case simulator.CauseWritten:
			out.Why = "a manager wrote it with a SET"
		case simulator.CauseChance:
			out.Why = "it broke down by itself"
		case simulator.CauseTime:
			out.Why = "it had lasted for its time"
		case simulator.CausePilot:
			out.Why = "its values live by themselves"
		default:
			out.Why = strings.TrimSpace(w.Kind + " " + of)
		}
	}
	return out
}

func (t tools) simModels(ctx context.Context, in simulatorIn) (simulatorOut, error) {
	out := simulatorOut{Models: []simModel{}}
	list, err := t.r.SimulatorCatalogue(ctx)
	if err != nil {
		return out, err
	}
	for _, m := range list {
		if in.Search != "" && !holds(in.Search, m.ID, m.Name, m.Vendor, m.Category) {
			continue
		}
		line := simModel{ID: m.ID, Name: cut(m.Name, nameLength), Vendor: cut(m.Vendor, 100), Category: m.Category, Says: cut(m.Description, 200), Own: m.Custom}
		for _, p := range m.Params {
			line.Params = append(line.Params, fmt.Sprintf("%s: %d to %d, %d unless given", p.Name, p.Min, p.Max, p.Default))
		}
		out.Models = append(out.Models, line)
	}
	out.Total = len(out.Models)
	return out, nil
}

// untranslated are the lines of a model's file, without what ends it as those that come with
// SnmpLens are written: what it says in the other languages, which is a third of it.
func untranslated(text string) []string {
	// One made on Windows, SnmpLens's own in what is built there included, ends its lines
	// that system's way.
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, `  "translations": {`) })
	if i <= 0 {
		return lines
	}
	if end := slices.Index(lines[i:], "  }"); end < 0 || i+end+2 != len(lines) {
		return lines
	}
	for i > 0 && strings.TrimSpace(lines[i-1]) == "" {
		i--
	}
	lines = append(slices.Clone(lines[:i]), "}")
	if i > 0 {
		lines[i-1] = strings.TrimSuffix(lines[i-1], ",")
	}
	return lines
}

// simModel is a model's file, a page of its lines at a time.
func (t tools) simModel(in simulatorIn) (simulatorOut, error) {
	var out simulatorOut
	text, err := t.r.SimulatorModelFile(strings.TrimSpace(in.Model))
	if err != nil {
		return out, err
	}
	lines := untranslated(text)
	from, err := pageStart(in.After)
	if err != nil {
		return out, err
	}
	from = min(from, len(lines))
	var b strings.Builder
	n := from
	for ; n < len(lines) && n-from < modelLines && (n == from || b.Len()+len(lines[n]) < pageBytes); n++ {
		b.WriteString(lines[n] + "\n")
	}
	out.File, out.Total = b.String(), len(lines)
	if from == 0 {
		out.Note = "How such a file is written: docs_read snmp-simulator.html#simulator-models, then #simulator-live for what can be set and what breaks down."
	}
	out.page = pageOf(n < len(lines), nil, func() string { return strconv.Itoa(n) })
	return out, nil
}
