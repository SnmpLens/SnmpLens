package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/snmp"
)

// The tools to correct a MIB and to write a dashboard preset. They read and
// check; the two that propose check the same way, and it is SnmpLens's window
// that shows what they were given and applies it if the person says so. This
// process writes nothing.

const (
	shownProblems = 60
	triedObjects  = 60
)

type mibSourceIn struct {
	File string `json:"file" jsonschema:"the MIB's file name, as mib_find_module gives it"`
	From int    `json:"from,omitempty" jsonschema:"the line to start at: the first when left out"`
}

type mibSourceOut struct {
	File    string `json:"file"`
	Unsaved bool   `json:"unsaved,omitempty" jsonschema:"this is the text in SnmpLens's editor, with changes not saved yet"`
	From    int    `json:"from" jsonschema:"the first line given"`
	Lines   int    `json:"lines" jsonschema:"how many lines the file has"`
	Text    string `json:"text"`
	Next    int    `json:"next,omitempty" jsonschema:"the line to pass as from for the rest, when there is more"`
}

type mibCheckIn struct {
	File  string          `json:"file,omitempty" jsonschema:"the MIB's file name, as mib_find_module gives it"`
	Edits []agent.MibEdit `json:"edits,omitempty" jsonschema:"corrections to check: the file is checked as it would be with them, and is not changed"`
	Text  string          `json:"text,omitempty" jsonschema:"a whole module to check instead of a file"`
}

type mibProblem struct {
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

type mibCheckOut struct {
	Errors   int          `json:"errors"`
	Warnings int          `json:"warnings"`
	Advice   int          `json:"advice"`
	Problems []mibProblem `json:"problems" jsonschema:"the worst first"`
	Missing  []string     `json:"missingImports,omitempty" jsonschema:"names it uses and does not import, with the module that defines each: to add to IMPORTS"`
	Note     string       `json:"note,omitempty"`
}

type presetFormatOut struct {
	Format  string        `json:"format"`
	Example preset.Preset `json:"example"`
}

type presetCheckIn struct {
	Preset preset.Preset `json:"preset" jsonschema:"the preset, as preset_format describes it"`
	Target string        `json:"target,omitempty" jsonschema:"a device to try it on, by its address or label: each object is read once, to say which it does not answer"`
}

type presetCheckOut struct {
	Problems []string `json:"problems" jsonschema:"what makes it refused; none when it is valid"`
	Cost     cost     `json:"cost"`
	Missing  []string `json:"missing,omitempty" jsonschema:"what the device tried does not answer"`
	Note     string   `json:"note,omitempty"`
}

type cost struct {
	Objects  int  `json:"objects" jsonschema:"read at each poll"`
	Requests int  `json:"requestsPerDay"`
	AtMost   bool `json:"atMost,omitempty" jsonschema:"some objects are found on the device when the preset is bound, so these figures are the most it can be"`
	Watched  int  `json:"thresholds,omitempty"`
}

func addDrafting(s *mcp.Server, rs source, proposes bool) {
	add(s, rs, tool[mibSourceIn, mibSourceOut]{
		name: "mib_source", title: "Read a MIB file",
		description: "The text of a MIB file of SnmpLens, as the person has it in the editor when it has changes not saved. Asks no device.",
		asked:       func(in mibSourceIn) (string, string) { return "", in.File },
		run:         tools.source,
	})
	add(s, rs, tool[mibCheckIn, mibCheckOut]{
		name: "mib_check", title: "Check a MIB",
		description: "What is wrong with a MIB file, line by line, as SnmpLens's editor finds it: as it is, with corrections made, or a whole text. Changes nothing.",
		asked:       func(in mibCheckIn) (string, string) { return "", in.File },
		run:         tools.check,
	})
	add(s, rs, tool[none, presetFormatOut]{
		name: "preset_format", title: "How a model of a device is written",
		description: "The format of SnmpLens's presets, which the person calls models: what to watch on a kind of device, its limits and its dashboard, with an example. Read it before writing one.",
		run: func(tools, context.Context, none) (presetFormatOut, error) {
			return presetFormatOut{Format: presetFormat, Example: examplePreset()}, nil
		},
	})
	add(s, rs, tool[presetCheckIn, presetCheckOut]{
		name: "preset_check", title: "Check a dashboard preset", device: true,
		description: "Whether a dashboard preset is valid, what it costs a device, and, with a target, which of its objects that device does not answer.",
		asked:       func(in presetCheckIn) (string, string) { return in.Target, in.Preset.Name },
		run:         tools.checkPreset,
	})
	if !proposes {
		return
	}
	add(s, rs, tool[agent.MibProposal, mibCheckOut]{
		name: agent.ToolProposeMib, title: "Propose a MIB",
		description: "Shows the person a correction of a MIB file, or a new module, which they put in SnmpLens's editor if they agree. Check it with mib_check first. Nothing is saved.",
		asked:       func(in agent.MibProposal) (string, string) { return "", in.File },
		run: func(d tools, ctx context.Context, in agent.MibProposal) (mibCheckOut, error) {
			if strings.TrimSpace(in.File) == "" {
				return mibCheckOut{}, errors.New("say which file: its name, or the new module's")
			}
			out, err := d.check(ctx, mibCheckIn{File: in.File, Edits: in.Edits, Text: in.Text})
			if err == nil && len(in.Edits) == 0 && in.Text == "" {
				err = errors.New("there is nothing to propose: give edits, or the text of a new module")
			}
			out.Note = strings.TrimSpace(proposed + " " + out.Note)
			return out, err
		},
	})
	add(s, rs, tool[agent.PresetProposal, presetCheckOut]{
		name: agent.ToolProposePreset, title: "Propose a dashboard preset",
		description: "Shows the person a dashboard preset, which they add to their library if they agree. Check it with preset_check on a device it is for first.",
		asked:       func(in agent.PresetProposal) (string, string) { return "", in.Preset.Name },
		run: func(d tools, ctx context.Context, in agent.PresetProposal) (presetCheckOut, error) {
			out, err := d.checkPreset(ctx, presetCheckIn{Preset: in.Preset})
			if err == nil && len(out.Problems) > 0 {
				err = fmt.Errorf("this preset is not valid, so it was not shown: %s", strings.Join(out.Problems, "; "))
			}
			out.Note = proposed
			return out, err
		},
	})
	add(s, rs, tool[agent.SetProposal, setOut]{
		name: agent.ToolProposeSet, title: "Propose values to write", device: true,
		description: "Shows the person values to write to a device (SNMP SET), beside those it has now; SnmpLens sends them if they agree. Refused unless they allowed it. Only for a change they asked for.",
		asked: func(in agent.SetProposal) (string, string) {
			objects := make([]string, len(in.Changes))
			for i, c := range in.Changes {
				objects[i] = c.Object
			}
			return in.Target, strings.Join(objects, " ")
		},
		run: tools.set,
	})
	add(s, rs, tool[agent.MapViewProposal, viewOut]{
		name: agent.ToolProposeView, title: "Propose a view of the network map",
		description: "Shows the person a button that sets SnmpLens's network map to look at what the answer is about: a view, or what the devices are gathered by and what is drawn over the links, and a device to go to. It changes how the map is drawn and nothing else.",
		asked: func(in agent.MapViewProposal) (string, string) {
			return "", strings.TrimSpace(strings.Join(append([]string{in.View, in.Group, in.Shape, in.Device}, in.Layers...), " "))
		},
		run: func(_ tools, _ context.Context, in agent.MapViewProposal) (viewOut, error) {
			return viewOut{Note: proposed}, in.Check()
		},
	})
	add(s, rs, tool[agent.OpenProposal, viewOut]{
		name: agent.ToolProposeOpen, title: "Propose to open a network tool",
		description: "Shows the person a button that opens a tool of SnmpLens's Network tab, filled with what it is about, and starts nothing: they do. For what is theirs alone, since it takes a password or sends something: a login on a RADIUS server, a test message to a syslog collector, a DHCP request, waking a machine, a load on a time server. Or to go on in the window from an answer.",
		asked:       func(in agent.OpenProposal) (string, string) { return "", strings.TrimSpace(in.Tool + " " + in.What()) },
		run: func(_ tools, _ context.Context, in agent.OpenProposal) (viewOut, error) {
			return viewOut{Note: proposed}, in.Check()
		},
	})
}

type viewOut struct {
	Note string `json:"note"`
}

type setOut struct {
	Target  string      `json:"target"`
	Changes []setChange `json:"changes"`
	Note    string      `json:"note"`
}

type setChange struct {
	Object  string `json:"object"`
	OID     string `json:"oid"`
	Current string `json:"current,omitempty" jsonschema:"what the device answers now"`
	Absent  bool   `json:"absent,omitempty" jsonschema:"the device has no such instance yet"`
	New     string `json:"new"`
}

func (d tools) set(ctx context.Context, in agent.SetProposal) (setOut, error) {
	plan, err := d.r.CheckSet(ctx, in)
	if err != nil {
		return setOut{}, said(err)
	}
	out := setOut{Target: plan.Target, Changes: []setChange{}, Note: proposed}
	for _, c := range plan.Changes {
		out.Changes = append(out.Changes, setChange{Object: c.Name, OID: c.OID, Current: cut(c.Current, valueMax), Absent: c.Absent, New: c.Shown})
	}
	return out, nil
}

const proposed = "It is shown to the person, who decides: say in a line what it does, and do not repeat it in the answer."

func (d tools) source(ctx context.Context, in mibSourceIn) (mibSourceOut, error) {
	f, err := d.r.MibFile(ctx, in.File)
	if err != nil {
		return mibSourceOut{}, err
	}
	all := strings.Split(f.Text, "\n")
	out := mibSourceOut{File: f.File, Unsaved: f.Unsaved, From: max(in.From, 1), Lines: len(all)}
	if out.From > len(all) {
		return mibSourceOut{}, fmt.Errorf("the file has %d lines", len(all))
	}
	size, end := 0, out.From-1
	for end < len(all) {
		if size += len(all[end]) + 1; size > pageBytes && end >= out.From {
			break
		}
		end++
	}
	out.Text = cut(strings.Join(all[out.From-1:end], "\n"), pageBytes)
	if end < len(all) {
		out.Next = end + 1
	}
	return out, nil
}

func (d tools) check(ctx context.Context, in mibCheckIn) (mibCheckOut, error) {
	text := in.Text
	if text != "" && len(in.Edits) > 0 {
		return mibCheckOut{}, errors.New("give edits of a file or a whole text, not both")
	}
	if text == "" {
		if in.File == "" {
			return mibCheckOut{}, errors.New("say which file to check, or give a text")
		}
		f, err := d.r.MibFile(ctx, in.File)
		if err != nil {
			return mibCheckOut{}, err
		}
		if text, err = agent.ApplyEdits(f.Text, in.Edits); err != nil {
			return mibCheckOut{}, err
		}
	}
	found, missing, err := d.r.CheckMib(ctx, text)
	if err != nil {
		return mibCheckOut{}, err
	}
	out := mibCheckOut{Problems: []mibProblem{}}
	for i, m := range missing {
		if i == shownProblems {
			break
		}
		out.Missing = append(out.Missing, m.Symbol+" FROM "+m.Module)
	}
	for _, p := range found {
		switch p.Severity {
		case mib.SevError:
			out.Errors++
		case mib.SevWarning:
			out.Warnings++
		default:
			out.Advice++
		}
		if len(out.Problems) < shownProblems {
			out.Problems = append(out.Problems, mibProblem{Line: p.Line, Column: p.Column, Severity: p.Severity, Code: p.Code, Message: cut(p.Message, 400)})
		}
	}
	if n := len(found) - len(out.Problems); n > 0 {
		out.Note = fmt.Sprintf("%d more are not listed.", n)
	}
	return out, nil
}

func (d tools) checkPreset(ctx context.Context, in presetCheckIn) (presetCheckOut, error) {
	errs, c, err := d.r.CheckPreset(in.Preset)
	if err != nil {
		return presetCheckOut{}, err
	}
	out := presetCheckOut{Problems: []string{}, Cost: cost{Objects: c.OIDs, Requests: c.RequestsPerDay, AtMost: c.Discovered > 0, Watched: c.Watched}}
	for _, e := range errs {
		out.Problems = append(out.Problems, presetProblem(e))
	}
	if in.Target == "" || len(errs) > 0 {
		return out, nil
	}
	out.Missing, out.Note, err = d.try(ctx, in.Target, in.Preset)
	return out, err
}

// presetProblem is a problem in words: SnmpLens's own are keys its windows
// translate.
func presetProblem(e preset.Error) string {
	var words strings.Builder
	for _, r := range strings.TrimPrefix(strings.TrimPrefix(e.Message, "calc.err."), "preset.err.") {
		if unicode.IsUpper(r) {
			words.WriteByte(' ')
		}
		words.WriteRune(unicode.ToLower(r))
	}
	args := make([]string, 0, len(e.Args))
	for k, v := range e.Args {
		args = append(args, k+" "+v)
	}
	slices.Sort(args)
	line := e.Field + ": " + words.String()
	if len(args) > 0 {
		line += " (" + strings.Join(args, ", ") + ")"
	}
	return line
}

// firstRows are the rows looked at to find one that a widget takes, when it does not take
// them all.
const firstRows = 64

// try reads each object of a preset once, one that is found on the device by the first
// instance found there. Of the widgets that are several ways of showing one thing, one is
// enough.
func (d tools) try(ctx context.Context, target string, p preset.Preset) (missing []string, note string, err error) {
	read := map[string][]preset.Instance{}
	rows := func(column string, n int) ([]preset.Instance, error) {
		column = dotless(column)
		if got, done := read[column]; done && (len(got) >= n || len(got) != 1) {
			return got, nil
		}
		found, _, err := d.r.Walk(ctx, target, column, "", n)
		if err != nil {
			return nil, err
		}
		list := []preset.Instance{}
		for _, r := range found {
			list = append(list, preset.Instance{Suffix: strings.TrimPrefix(strings.TrimPrefix(dotless(r.Oid), column), "."), Label: fmt.Sprint(r.Value)})
		}
		read[column] = list
		return list, nil
	}
	var oids []string
	of := map[string][]int{} // the widgets an object read is of, by their place
	names := map[string]string{}
	nothing := map[int][]string{}
	for i, w := range p.Widgets {
		instance := ""
		if on := w.Discover; on != nil {
			n := 1
			var other []preset.Instance
			if on.Where != nil || len(on.Skip) > 0 {
				n = firstRows
			}
			found, err := rows(on.Walk, n)
			if err == nil && on.Where != nil {
				other, err = rows(on.Where.Column, n)
			}
			if err != nil {
				return nil, "", err
			}
			if found = on.Rows(found, other); len(found) == 0 {
				nothing[i] = append(nothing[i], fmt.Sprintf("%q: nothing under %s, where its instances are looked for", w.Title, on.Walk))
				continue
			}
			instance = found[0].Suffix
		}
		for _, o := range preset.PolledBy(w) {
			oid := dotless(strings.ReplaceAll(o, preset.InstancePlaceholder, instance))
			if of[oid] == nil {
				names[oid] = o
				oids = append(oids, oid)
			}
			of[oid] = append(of[oid], i)
		}
	}
	if len(oids) > triedObjects {
		note = fmt.Sprintf("Only the first %d of its %d objects were tried.", triedObjects, len(oids))
		oids = oids[:triedObjects]
	}
	if len(oids) > 0 {
		res, err := d.r.Get(ctx, target, oids)
		if err != nil {
			return nil, "", err
		}
		for _, v := range res.Results {
			if oid := dotless(v.Oid); absent(v) {
				for _, i := range of[oid] {
					nothing[i] = append(nothing[i], fmt.Sprintf("%q: %s", p.Widgets[i].Title, names[oid]))
				}
			}
		}
	}
	shown := map[string]bool{}
	for i, w := range p.Widgets {
		shown[w.Variant] = shown[w.Variant] || len(nothing[i]) == 0
	}
	told := map[string]bool{}
	for i, w := range p.Widgets {
		switch {
		case w.Variant == "":
			missing = append(missing, nothing[i]...)
		case !shown[w.Variant] && !told[w.Variant]:
			told[w.Variant] = true
			missing = append(missing, fmt.Sprintf("%q: the device answers none of the ways it is given (variant %s)", w.Title, w.Variant))
		}
	}
	return missing, note, nil
}

func dotless(oid string) string { return strings.TrimPrefix(oid, ".") }

func absent(v *snmp.Result) bool {
	return v.Type == "NoSuchObject" || v.Type == "NoSuchInstance" || v.Type == "EndOfMibView" || v.Type == "Null"
}

// presetFormat is what the agent is told of the format. The schema gives it
// the fields; this is what they mean, and what is refused.
const presetFormat = `A preset says what to poll on ONE device, how often, what is wrong with it, and how to draw it. SnmpLens shows it to the person as a model, so call it a model when you speak of it: they watch a device with it, one session polls each device, and what it holds a reading to raises the alerts.

formatVersion is 3. name is short. intervalSec is between 5 and 86400: 60 suits most things, 300 what moves slowly (storage, temperature). match says which devices it is for, and all that it says has to be true of one: sysObjectIdPrefix, the start of their sysObjectID, any of those listed, for one vendor; kinds, what a device says it is, one of switch, router and host; answers, objects it must have or columns with a row, 16 at most: the best way to know a kind of device whoever makes it. addition says that it goes beside a device's own model, as one of the VPN tunnels does. Without a match it is for whichever device the person gives it to.

OIDs are numeric, never names, and are read by GET: a scalar ends with .0, a table's column with an instance. mib_describe gives an object's OID.

Widget kinds, and how many OIDs each takes:
- value: 1, the latest reading (a gauge, a time, a text).
- rate: 1, a counter shown per second.
- status: 1, a number shown as a word through labels ({"1":"up","2":"down"}).
- chart: up to 8, curves over time; a counter is drawn as its rate.
- grid: up to 480, one cell per OID, all sharing labels: the ports of a switch.
- map: up to 96, a drawing of rect, line, label and dot shapes placed in percent of its box, each shape bound to one of the widget's own OIDs.
- gauge: up to 16, each figure on a scale: a percentage, a temperature, a load.
- ranking: up to 480, the readings in order with a bar each: the ten busiest ports.
- table: a line per instance and a column per object, through columns: {name, oid or formula, unit, decimals, labels, states, threshold, bar}, at most 8. Each oid and formula carries {#}; the lines come from discover, or from rows: [{"suffix":"3","label":"Gi0/3"}]. It takes no oids of its own. The best kind for the ports of a switch.
- timeline: up to 64, the states of each reading over a day, through labels: when a port went down and for how long.
- availability: up to 64, how much of the time each was up, in percent. With labels, a state that is bad is down; without, only a reading that got no answer is.
- events: no OID, the device's latest events and traps in the journal.
- text: no OID, a note in text, written in Markdown (headings, lists, bold, code). Without text, its title is a heading over the widgets under it: use one to part a long dashboard.
Labels are for status, grid, map, timeline and availability, and a table's columns.

calcs are values worked out at each reading, shown beside a widget's OIDs or instead of them: {name, formula}, on a value, a chart, a grid, a gauge or a ranking, counting as OIDs do. A formula is written with numeric OIDs, numbers, + - * / and brackets, and five functions: rate(OID), what a counter moves by in a second; delta(OID), since the last reading; max(a, b, ...) and mean(a, b, ...) of any number; pow10(a), ten to that power, for a sensor that gives its scale. A port's use in %: rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100. A disk's: 1.3.6.1.2.1.25.2.3.1.6.{#} / 1.3.6.1.2.1.25.2.3.1.5.{#} * 100. name tells the values of one widget apart; one alone goes by the title.

To take the instances from the device instead of listing them, give discover.walk the numeric OID of a column to walk once when the preset is bound (its values name the instances, so ifDescr or ifName), and write {#} where the instance goes in the OIDs. discover.max bounds how many. A chart takes 8 curves, so in and out octets of 4 interfaces. where {column, is, not} keeps the rows by another column of theirs, by the numbers it holds: {"column":"1.3.6.1.2.1.2.2.1.3","is":["6"]} for the Ethernet ports. skip leaves out those called so, or whose name begins so with a star at its end: ["Null*","lo"]. together makes ONE value of all the rows, the formula saying how: mean(1.3.6.1.2.1.25.3.3.1.2.{#}) is the load of the processors together. named: "instance" calls each row by its instance, 1/14 for 1.14, where the walked column holds no name.

variant is for what every make keeps somewhere else. Of the widgets that carry one same variant, a name of your choice, the first the device answers is kept, and none when it answers none: write the processor of each make as a gauge with "variant":"processor", the same title and the same layout, the surest first. What a device may not have at all, a fan or a battery, is a widget with a variant of its own. Everything else must be answered.

threshold {min, max, forSeconds} raises an incident when the reading leaves the band. It compares the RAW reading: never put one on a counter, but on a calc of its rate. For a state, is lists those that are wrong, as the device gives them, beside the labels that name them: {"is":["3","4"]} with {"2":"normal","3":"warning","4":"critical"}. alertEnabled false keeps the band as a line on the chart, and raises nothing. Hold a device to what is wrong for everybody, a power supply that failed or a volume that is degraded; a port that is down is not, most of a switch's are. Give forSeconds to what fluctuates. Two widgets may not watch one OID with different bands. warnMin and warnMax, inside the band, are a first level that only changes the colour: a figure turns orange at 80 and red at 90.

states gives a state its colour when its word does not: {"7":"warn"} beside labels {"7":"lowerLayerDown"}. good, warn, bad or none. Words like up, ok, down or failed need none.

view says how a widget is drawn; leave out what suits as it is:
- size: small, normal or large, on every kind but the map.
- periodSec, on a chart, a value, a rate, a ranking, a timeline or an availability: from 300 to 2592000. Absent, sixty readings, and a day for the last two.
- a chart: style (area, line or bars), stacked (parts of one whole: the traffic of several ports), log, fromZero and legend (both true unless said), colours (places in a palette of 8, in the order of the readings).
- a value or a rate: spark (a small curve), trend, stats among avg, min, max and p95.
- a status or a grid: sort (name, worst, highest or lowest; the device's order when absent), problems (only the cells that are not well: right for a wall of 48 ports).
- a table, a timeline or an availability: sort (name or worst); a table or a timeline: problems.
- a gauge: shape (arc or bar), min and max, the ends of its scale: 0 to 100 for a percentage, else as far as its readings went. Give them to anything that is no percentage.
- a ranking: by (last, avg, max or p95 over the period), sort (highest or lowest).
- top, how many lines to keep: 10 of a ranking and of the events, all of a table's unless said.
- an availability: goal, the percentage to hold, which colours the figure.
- the events: only (traps, or incidents: readings out of bounds and devices that stopped answering).
- decimals, on a figure, a chart, a grid, a gauge, a ranking or an availability: 0 to 6.

layout {x, y, w, h} places a widget on a 12-column grid, x and y from 0, w and h in cells. x+w is at most 12 and widgets may not overlap. Place every widget: states and figures at the top, charts under them, 6 or 12 wide and 2 high.

unit is written after the value: %, °C, bps. Titles are in the person's language.`

// examplePreset is a preset that is valid, with one of each thing an author
// asks about.
func examplePreset() preset.Preset {
	warn, limit := 75.0, 90.0
	return preset.Preset{
		FormatVersion: 3, Name: "Interfaces and load", Description: "Uptime, the state of every interface, the use of the first four ports in percent of their speed and the processor.", IntervalSec: 60,
		Widgets: []preset.Widget{
			{Kind: preset.KindValue, Title: "Uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Layout: &preset.Layout{X: 0, Y: 0, W: 3}},
			{Kind: preset.KindGrid, Title: "Ports", OIDs: []string{"1.3.6.1.2.1.2.2.1.8.{#}"}, Labels: map[string]string{"1": "up", "2": "down"},
				Discover: &preset.Discover{Walk: "1.3.6.1.2.1.2.2.1.2", Max: 48}, Layout: &preset.Layout{X: 3, Y: 0, W: 9}},
			{Kind: preset.KindChart, Title: "Use", Unit: "%", Calcs: []preset.Calc{
				{Name: "in", Formula: "rate(1.3.6.1.2.1.31.1.1.1.6.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100"},
				{Name: "out", Formula: "rate(1.3.6.1.2.1.31.1.1.1.10.{#}) * 8 / (1.3.6.1.2.1.31.1.1.1.15.{#} * 1000000) * 100"}},
				Discover:  &preset.Discover{Walk: "1.3.6.1.2.1.2.2.1.2", Max: 4, Where: &preset.Where{Column: "1.3.6.1.2.1.2.2.1.3", Is: []string{"6"}}},
				Threshold: &preset.Threshold{Max: &limit, ForSeconds: 300},
				Layout:    &preset.Layout{X: 0, Y: 1, W: 6, H: 2}},
			{Kind: preset.KindChart, Title: "Processor", Unit: "%", OIDs: []string{"1.3.6.1.2.1.25.3.3.1.2.{#}"},
				Discover:  &preset.Discover{Walk: "1.3.6.1.2.1.25.3.3.1.2", Max: 8},
				Threshold: &preset.Threshold{WarnMax: &warn, Max: &limit, ForSeconds: 300}, View: &preset.View{PeriodSec: 21600},
				Layout: &preset.Layout{X: 6, Y: 1, W: 6, H: 2}},
		},
	}
}
