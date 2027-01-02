package agent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
)

// What else is proposed: an incident, devices to watch, a network that is not there yet, and
// what the simulated devices are to do (design/mcp.md, step 12). What a proposal says by
// itself is checked here; what it comes to, with what SnmpLens holds, in internal/app.

const (
	ToolProposeIncident  = "incident_propose"
	ToolProposeWatch     = "watch_propose"
	ToolProposePlan      = "plan_propose"
	ToolProposeSimulated = "simulator_propose"
	ToolProposeMaintain  = "maintenance_propose"
	ToolProposeCables    = "cables_propose"
)

// IncidentProposal is an incident to open, or what to add to one.
type IncidentProposal struct {
	Number   int64    `json:"number,omitempty" jsonschema:"an incident there is, to add to it; leave it out to open one"`
	Title    string   `json:"title,omitempty" jsonschema:"of a new one: what is wrong, and where"`
	Device   string   `json:"device,omitempty" jsonschema:"of a new one: the device it is about, by its address or label"`
	Severity string   `json:"severity,omitempty" jsonschema:"of a new one: info, warning, minor, major or critical; warning unless given"`
	Events   []string `json:"events,omitempty" jsonschema:"the ids of the events to put in it, as the events tool gives them"`
	Note     string   `json:"note,omitempty" jsonschema:"what to write in it: what was found, what was tried"`
	Resolved string   `json:"resolved,omitempty" jsonschema:"of one that is open: how it was resolved, which ends it"`
	Summary  string   `json:"summary,omitempty" jsonschema:"why, in a line, in the person's language"`
}

// Severities are those of an event, the least first.
var Severities = []string{events.SevInfo.String(), events.SevWarning.String(), events.SevMinor.String(), events.SevMajor.String(), events.SevCritical.String()}

// Check says what of a proposal cannot be.
func (p IncidentProposal) Check() error {
	switch {
	case p.Number < 0:
		return fmt.Errorf("there is no incident %d", p.Number)
	case p.Number == 0 && strings.TrimSpace(p.Title) == "":
		return errors.New("a new incident needs a title; to add to one there is, give its number")
	case p.Number == 0 && p.Resolved != "":
		return errors.New("an incident is resolved once it is open: give the number of one")
	case p.Number > 0 && (p.Title != "" || p.Device != "" || p.Severity != ""):
		return errors.New("the title, the device and the severity are a new incident's: with a number, give events, a note or resolved")
	case p.Number > 0 && len(p.Events) == 0 && strings.TrimSpace(p.Note) == "" && strings.TrimSpace(p.Resolved) == "":
		return errors.New("there is nothing to add: give events, a note or resolved")
	case p.Severity != "" && !slices.Contains(Severities, p.Severity):
		return fmt.Errorf("there is no severity %q: %s", p.Severity, strings.Join(Severities, ", "))
	case len(p.Events) > maxProposedEvents:
		return fmt.Errorf("%d events: at most %d are put in an incident at once", len(p.Events), maxProposedEvents)
	case len([]rune(p.Title)) > incidents.MaxTitle, len([]rune(p.Note)) > incidents.MaxText, len([]rune(p.Resolved)) > incidents.MaxText:
		return incidents.ErrTooLong
	}
	return nil
}

const maxProposedEvents = 200

// WatchProposal is devices to watch, each with some models of the library.
type WatchProposal struct {
	Devices []string `json:"devices" jsonschema:"the devices, by address or label"`
	Models  []string `json:"models" jsonschema:"the models each is watched with, by their file, as the models tool gives them for a device"`
	Every   int      `json:"everySec,omitempty" jsonschema:"seconds between two readings; the model's own unless given"`
	Quiet   bool     `json:"withoutAlerts,omitempty" jsonschema:"keep the readings and the limits, and raise no alert of them"`
	Summary string   `json:"summary,omitempty" jsonschema:"what will be known of them, in a line, in the person's language"`
}

// MaxWatched is how many devices times models are proposed at once.
const MaxWatched = 100

func (p WatchProposal) Check() error {
	switch n := len(p.Devices) * len(p.Models); {
	case n == 0:
		return errors.New("say which devices, and which models of the library: the models tool says which are for a device")
	case n > MaxWatched:
		return fmt.Errorf("%d devices with %d models: at most %d are started at once", len(p.Devices), len(p.Models), MaxWatched)
	case p.Every != 0 && (p.Every < 5 || p.Every > 86400):
		return errors.New("a device is read every 5 seconds at most and once a day at least")
	}
	return nil
}

// PlanProposal is a network that is not there yet, or what to add to one.
type PlanProposal struct {
	Plan    string          `json:"plan,omitempty" jsonschema:"a plan there is, by its name or id, to add to it; leave it out to draw a new one"`
	Name    string          `json:"name,omitempty" jsonschema:"of a new one"`
	Devices []PlannedDevice `json:"devices,omitempty"`
	Cables  []PlannedCable  `json:"cables,omitempty"`
	Summary string          `json:"summary,omitempty" jsonschema:"what this network is for, in a line, in the person's language"`
}

// PlannedDevice is a device of a plan.
type PlannedDevice struct {
	ID       string `json:"id" jsonschema:"a short word of yours, by which the cables name it"`
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind,omitempty" jsonschema:"switch, router, firewall, ap, host, phone, printer or ups"`
	Target   string `json:"target,omitempty" jsonschema:"a device that is there and granted, by its address or label, instead of a new one"`
	There    bool   `json:"there,omitempty" jsonschema:"it is in place already"`
	Vendor   string `json:"vendor,omitempty"`
	Model    string `json:"model,omitempty"`
	Asset    string `json:"asset,omitempty" jsonschema:"its ID in the person's register of assets"`
	Address  string `json:"address,omitempty" jsonschema:"the IP address it is to have"`
	Subnet   string `json:"subnet,omitempty" jsonschema:"its network: 10.1.20.0/24"`
	VLAN     string `json:"vlan,omitempty"`
	Site     string `json:"site,omitempty"`
	Building string `json:"building,omitempty"`
	Floor    string `json:"floor,omitempty"`
	Room     string `json:"room,omitempty"`
	Rack     string `json:"rack,omitempty"`
	Unit     string `json:"unit,omitempty"`
}

// PlannedCable joins two devices of a plan.
type PlannedCable struct {
	A     string `json:"a" jsonschema:"the id of a device given here, or the name of one the plan has"`
	B     string `json:"b"`
	APort string `json:"aPort,omitempty"`
	BPort string `json:"bPort,omitempty"`
	Media string `json:"media,omitempty" jsonschema:"copper, fibre or wireless; not needed with a cableType that says it"`
	Type  string `json:"cableType,omitempty" jsonschema:"OS2, OM4, Cat 6A, DAC..."`
	Label string `json:"cableId,omitempty" jsonschema:"the ID the person's organisation gives it"`
	There bool   `json:"there,omitempty" jsonschema:"it is in place already"`
}

func (p PlanProposal) Check() error {
	switch {
	case p.Plan == "" && strings.TrimSpace(p.Name) == "":
		return errors.New("name the new plan, or say which one to add to")
	case p.Plan != "" && p.Name != "":
		return errors.New("give the name of a new plan or the plan to add to, not both")
	case p.Plan == "" && len(p.Devices) == 0, len(p.Devices)+len(p.Cables) == 0:
		return errors.New("there is nothing to draw: give devices, and the cables between them")
	}
	ids := map[string]bool{}
	for i, d := range p.Devices {
		switch {
		case d.ID == "":
			return fmt.Errorf("device %d has no id", i+1)
		case ids[d.ID]:
			return fmt.Errorf("two devices have the id %q", d.ID)
		case d.Target == "" && strings.TrimSpace(d.Name) == "":
			return fmt.Errorf("device %q has no name: give one, or the target it is", d.ID)
		}
		ids[d.ID] = true
	}
	return nil
}

// CablesProposal is what to write down of some cables of the network: what each is, and the
// ID the person's organisation gave it.
type CablesProposal struct {
	Cables  []DescribedCable `json:"cables"`
	Summary string           `json:"summary,omitempty" jsonschema:"where it comes from, in a line, in the person's language"`
}

// DescribedCable is a cable by one of the two ports it is plugged into.
type DescribedCable struct {
	Device string `json:"device" jsonschema:"at either end, by its address or label"`
	Port   string `json:"port" jsonschema:"its port there, as topology gives it"`
	Type   string `json:"cableType,omitempty" jsonschema:"OS2, OM4, Cat 6A, DAC or the person's own word; left as it is when left out"`
	Label  string `json:"cableId,omitempty" jsonschema:"what its label says; left as it is when left out"`
}

const maxProposedCables = 500

func (p CablesProposal) Check() error {
	switch {
	case len(p.Cables) == 0:
		return errors.New("say which cables")
	case len(p.Cables) > maxProposedCables:
		return fmt.Errorf("%d cables: at most %d are proposed at once", len(p.Cables), maxProposedCables)
	}
	for i, c := range p.Cables {
		switch {
		case strings.TrimSpace(c.Device) == "" || strings.TrimSpace(c.Port) == "":
			return fmt.Errorf("cable %d: say the device and the port it is plugged into", i+1)
		case strings.TrimSpace(c.Type) == "" && strings.TrimSpace(c.Label) == "":
			return fmt.Errorf("cable %d: say its type, its ID or both", i+1)
		}
	}
	return nil
}

// What is done to a simulated device.
const (
	SimStart     = "start"
	SimStop      = "stop"
	SimSet       = "set"
	SimRelease   = "release"
	SimRestore   = "restore"
	SimBreak     = "break"
	SimMend      = "mend"
	SimAutopilot = "autopilot"
	SimFaults    = "faults"
	SimAdd       = "add"
	SimModel     = "model"
)

var simulatedDo = []string{SimStart, SimStop, SimSet, SimRelease, SimRestore, SimBreak, SimMend, SimAutopilot, SimFaults, SimAdd, SimModel}

// SimulatorProposal is something to do with the simulated devices.
type SimulatorProposal struct {
	Do         string           `json:"do" jsonschema:"start or stop a device; set its values, release them to what moved them, or restore it whole; break it down or mend it; autopilot; faults of its answers; add a device made from a model; model, to add a model written as a file"`
	Device     string           `json:"device,omitempty" jsonschema:"which one, by its name or address; for add, the name of the new one"`
	Values     map[string]any   `json:"values,omitempty" jsonschema:"for set and release: by the keys the simulator tool gives, a number, or a state by its name; for release the value is ignored"`
	Breakdown  string           `json:"breakdown,omitempty" jsonschema:"for break and mend: its id"`
	Row        int              `json:"row,omitempty" jsonschema:"for a breakdown about one of several: which, from 1"`
	Autopilot  *SimulatedPilot  `json:"autopilot,omitempty"`
	Faults     *SimulatedFaults `json:"faults,omitempty" jsonschema:"what it does wrong from now on when it is asked something; nothing when empty"`
	Model      string           `json:"model,omitempty" jsonschema:"for add: the id of the model"`
	Parameters map[string]int   `json:"parameters,omitempty" jsonschema:"for add: how many ports, disks and so on, by the model's parameters"`
	AsTarget   bool             `json:"asTarget,omitempty" jsonschema:"for add: start it and list it among the targets too"`
	File       string           `json:"file,omitempty" jsonschema:"for model: the whole file, as JSON; docs_read describes the format on snmp-simulator.html#simulator-models, and the simulator tool gives one that works"`
	Summary    string           `json:"summary,omitempty" jsonschema:"what will happen, in a line, in the person's language"`
}

// SimulatedPilot is how a device lives by itself.
type SimulatedPilot struct {
	On     bool   `json:"on"`
	Rhythm string `json:"rhythm,omitempty" jsonschema:"office, always or quiet; what it has unless given"`
	Speed  int    `json:"speed,omitempty" jsonschema:"1, 60 or 600 times the real time"`
	Every  string `json:"breaksDownEvery,omitempty" jsonschema:"about how often it breaks down by itself: 6h, 24h; never unless given"`
}

// SimulatedFaults is what a device does wrong when it is asked something.
type SimulatedFaults struct {
	Mute           bool   `json:"mute,omitempty" jsonschema:"it answers nothing"`
	LatencyMs      int    `json:"latencyMs,omitempty"`
	JitterMs       int    `json:"jitterMs,omitempty" jsonschema:"up to so much more"`
	LossPercent    int    `json:"lossPercent,omitempty"`
	Error          string `json:"error,omitempty" jsonschema:"answered to errorPercent of the requests: genErr or tooBig"`
	ErrorPercent   int    `json:"errorPercent,omitempty"`
	CounterSpeed   int    `json:"counterSpeed,omitempty" jsonschema:"its counters go 10, 100 or 1000 times faster"`
	OutageSec      int    `json:"outageSec,omitempty" jsonschema:"silent so long, every outageEverySec"`
	OutageEverySec int    `json:"outageEverySec,omitempty"`
}

func (p SimulatorProposal) Check() error {
	need := func(given bool, what string) error {
		if given {
			return nil
		}
		return fmt.Errorf("%s needs %s", p.Do, what)
	}
	if !slices.Contains(simulatedDo, p.Do) {
		return fmt.Errorf("a simulated device is not told to %q: %s", p.Do, strings.Join(simulatedDo, ", "))
	}
	if err := need(p.Do == SimModel || strings.TrimSpace(p.Device) != "", "device"); err != nil {
		return err
	}
	switch p.Do {
	case SimSet, SimRelease:
		return need(len(p.Values) > 0, "values")
	case SimBreak, SimMend:
		return need(p.Breakdown != "", "breakdown")
	case SimAutopilot:
		return need(p.Autopilot != nil, "autopilot")
	case SimFaults:
		return need(p.Faults != nil, "faults")
	case SimAdd:
		return need(p.Model != "", "model")
	case SimModel:
		return need(p.File != "", "file")
	}
	return nil
}

// What a place of the window is opened with.
const (
	WithNothing = ""
	WithObject  = "an object, by its name or OID"
	WithDevice  = "a device, by its address"
	WithName    = "a name"
)

// Places are where the window can be opened beside the tools of its Network tab, with what
// each may be given. They are the documentation's (internal/native, docsplaces.go), and a
// test holds this list to those.
var Places = map[string]string{
	"operations": WithNothing, "get": WithObject, "set": WithObject, "getnext": WithObject, "getbulk": WithObject, "walk": WithObject,
	"traps": WithNothing, "traps/send": WithNothing, "history": WithNothing,
	"monitor": WithNothing, "monitor/availability": WithNothing, "monitor/watch": WithNothing, "monitor/models": WithNothing, "dashboard": WithNothing, "dashboard/new": WithNothing,
	"events": WithNothing, "events/incidents": WithNothing, "events/maintenances": WithNothing, "rules/try": WithNothing,
	"mib/library": WithName, "mib/editor": WithNothing, "mib/finder": WithObject,
	"network/plan": WithNothing, "targets": WithNothing, "sheet": WithDevice,
	"simulator": WithNothing, "simulator/network": WithNothing, "simulator/device": WithName,
	"settings/general": WithNothing, "settings/mibs": WithNothing, "settings/presets": WithNothing, "settings/snmp": WithNothing,
	"settings/notify": WithNothing, "settings/server": WithNothing, "settings/service": WithNothing, "settings/agent": WithNothing,
	"settings/backup": WithNothing, "settings/diagnostic": WithNothing,
}

func placeNames() string { return strings.Join(slices.Sorted(maps.Keys(Places)), ", ") }

// MaintenanceProposal is some work to plan on devices, whose alerts are not sent meanwhile,
// or what to do with one that is in progress.
type MaintenanceProposal struct {
	Number  int64    `json:"number,omitempty" jsonschema:"one in progress, to end it now or, with until or for, to have it end then; leave it out to plan one"`
	Devices []string `json:"devices,omitempty" jsonschema:"of a new one: the devices, by address or label"`
	Reason  string   `json:"reason,omitempty" jsonschema:"of a new one: what is done to them, in a few words"`
	From    string   `json:"from,omitempty" jsonschema:"of a new one: when it begins, 2027-01-15T23:00 on the clocks of the person's computer; now when left out"`
	Until   string   `json:"until,omitempty" jsonschema:"when it ends, written the same way"`
	For     string   `json:"for,omitempty" jsonschema:"how long it lasts instead: 30m, 2h, 1h30m; of one in progress, how much longer"`
	Repeats string   `json:"repeats,omitempty" jsonschema:"of a new one: daily, weekly or monthly at the same hours; once when left out"`
	Days    []string `json:"days,omitempty" jsonschema:"for weekly: mon, tue, wed, thu, fri, sat, sun; the day it begins when left out"`
	LastDay bool     `json:"lastDayOfMonth,omitempty" jsonschema:"for monthly: the last day of each month, whichever it is; else a month without that day is skipped"`
	CutOff  bool     `json:"withCutOff,omitempty" jsonschema:"of a new one: with the devices these cut off while they are stopped, of which only that they do not answer is then withheld"`
	Summary string   `json:"summary,omitempty" jsonschema:"why, in a line, in the person's language"`
}

// WeekDays are how the days of a weekly one are written, Monday first.
var WeekDays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

func (p MaintenanceProposal) Check() error {
	switch {
	case p.Until != "" && p.For != "":
		return errors.New("give until or for, not both")
	case p.Number < 0:
		return fmt.Errorf("there is no maintenance %d", p.Number)
	case p.Number > 0 && (len(p.Devices) > 0 || p.Reason != "" || p.From != "" || p.Repeats != "" || len(p.Days) > 0 || p.LastDay || p.CutOff):
		return errors.New("one in progress is ended, or ends at another time: with a number, give until, for or nothing. What else it is, the person changes in SnmpLens")
	case p.Number > 0:
		return nil
	case len(p.Devices) == 0:
		return errors.New("say which devices, by address or label")
	case strings.TrimSpace(p.Reason) == "":
		return errors.New("a maintenance needs a reason: what is done to these devices")
	case p.Until == "" && p.For == "":
		return errors.New("say when it ends: until, or for how long. Ask the person when they did not say")
	case p.Repeats != "" && !slices.Contains(maintenance.Agains[1:], p.Repeats):
		return fmt.Errorf("it repeats %s, not %q", strings.Join(maintenance.Agains[1:], ", "), p.Repeats)
	case len(p.Days) > 0 && p.Repeats != maintenance.Weekly:
		return errors.New("days are for a weekly one")
	case p.LastDay && p.Repeats != maintenance.Monthly:
		return errors.New("the last day of the month is for a monthly one")
	}
	for _, d := range p.Days {
		if !slices.Contains(WeekDays, d) {
			return fmt.Errorf("%q is no day: %s", d, strings.Join(WeekDays, ", "))
		}
	}
	return nil
}
