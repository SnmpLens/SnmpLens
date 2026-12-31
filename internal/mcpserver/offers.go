package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
)

// The tools that propose. This process checks what it is given and writes nothing: it is
// SnmpLens's window that shows it, works it out again and does it if the person says so. The
// Assistant's panel sees its own agent's calls go by; an agent connected from outside hands
// its proposals to the window, when the person lets it (Access.Proposes).

// offered ends what each of them answers, which is what makes a tool one of them (add).
type offered struct {
	Proposal string `json:"proposal,omitempty" jsonschema:"what the proposals tool knows it by"`
	Note     string `json:"note"`
}

const (
	proposedHere    = "It is shown to the person, who decides: say in a line what it does, and do not repeat it in the answer."
	proposedOutside = "It waits in SnmpLens's window, in the Assistant's panel, and nothing is done before the person agrees there: tell them so in a line. The proposals tool says what became of it."
)

type offer interface{ shown(id string) }

func (o *offered) shown(id string) {
	if o.Proposal, o.Note = id, proposedHere; id != "" {
		o.Note = proposedOutside
	}
}

// offerNames are the tools below, for an agent they are taken back from.
var offerNames = []string{agent.ToolProposeMib, agent.ToolProposePreset, agent.ToolProposeSet, agent.ToolProposeView, agent.ToolProposeOpen,
	agent.ToolProposeIncident, agent.ToolProposeWatch, agent.ToolProposePlan, agent.ToolProposeSimulated, agent.ToolProposeMaintain, agent.ToolProposeCables, "proposals"}

// presetProposed is an agent.PresetProposal whose preset is not described again: what a tool
// takes is read by the model at every question, and preset_check, asked first, describes it.
type presetProposed struct {
	Preset  map[string]any `json:"preset" jsonschema:"the preset, as preset_check was given it"`
	Summary string         `json:"summary,omitempty" jsonschema:"what it shows, in a line, in the person's language"`
}

// preset refuses a field there is none of, as preset_check does.
func (in presetProposed) preset() (p preset.Preset, err error) {
	body, err := json.Marshal(in.Preset)
	if err != nil {
		return p, err
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&p); err != nil {
		return p, fmt.Errorf("this is not a preset as preset_check takes one: %w", err)
	}
	return p, nil
}

// offersEvery is how often an agent connected from outside is given those tools, or has them
// taken back, after the person changed their mind.
const offersEvery = 3 * time.Second

// outside gives the tools that propose to an agent connected from outside for as long as the
// person lets it: the others have them neither in their list nor to read.
type outside struct {
	s     *mcp.Server
	rs    source
	there bool
}

func (o *outside) settle() {
	may := o.rs.Now().MayOffer()
	if may == o.there {
		return
	}
	if o.there = may; !may {
		o.s.RemoveTools(offerNames...)
		return
	}
	addOffers(o.s, o.rs)
	addProposals(o.s, o.rs)
}

func (o *outside) follow(ctx context.Context) {
	t := time.NewTicker(offersEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			o.settle()
		}
	}
}

type (
	mibOffer struct {
		Errors   int          `json:"errors"`
		Warnings int          `json:"warnings"`
		Problems []mibProblem `json:"problems,omitempty"`
		Missing  []string     `json:"missingImports,omitempty"`
		offered
	}
	presetOffer struct {
		Cost cost `json:"cost"`
		offered
	}
	viewOffer struct{ offered }
	setOffer  struct {
		Target  string      `json:"target"`
		Changes []setChange `json:"changes"`
		offered
	}
	incidentOffer struct {
		Number int64    `json:"number,omitempty"`
		Title  string   `json:"title"`
		Device string   `json:"device,omitempty"`
		Events []string `json:"events,omitempty" jsonschema:"what they say"`
		offered
	}
	watchOffer struct {
		Watch []watched `json:"watch"`
		offered
	}
	watched struct {
		Device  string `json:"device"`
		Model   string `json:"model"`
		Already bool   `json:"already,omitempty" jsonschema:"it is watched with it already, and is left as it is"`
	}
	planOffer struct {
		Plan    string `json:"plan"`
		Devices int    `json:"devices" jsonschema:"how many are added"`
		Cables  int    `json:"cables"`
		offered
	}
	cablesOffer struct {
		Cables []cableOffer `json:"cables"`
		More   int          `json:"moreCables,omitempty"`
		offered
	}
	cableOffer struct {
		Device string `json:"device"`
		Port   string `json:"port"`
		Is     string `json:"is"`
		Was    string `json:"was,omitempty" jsonschema:"what is written now, and would be replaced"`
	}
	simulatorOffer struct {
		Device string      `json:"device,omitempty"`
		Does   string      `json:"does"`
		Values []simShifts `json:"values,omitempty"`
		offered
	}
	simShifts struct {
		Key string `json:"key"`
		Now string `json:"now"`
		To  string `json:"to,omitempty"`
	}
)

type setChange struct {
	Object  string `json:"object"`
	OID     string `json:"oid"`
	Current string `json:"current,omitempty" jsonschema:"what the device answers now"`
	Absent  bool   `json:"absent,omitempty" jsonschema:"the device has no such instance yet"`
	New     string `json:"new"`
}

// shownOfMany is how many lines of what was proposed are answered: the agent wrote them.
const shownOfMany = 20

func addOffers(s *mcp.Server, rs source) {
	add(s, rs, tool[agent.MibProposal, mibOffer]{
		name: agent.ToolProposeMib, title: "Propose a MIB",
		description: "Shows the person a correction of a MIB file, or a new module, which they put in SnmpLens's editor if they agree. Check it with mib_check first. Nothing is saved.",
		asked:       func(in agent.MibProposal) (string, string) { return "", in.File },
		run: func(d tools, ctx context.Context, in agent.MibProposal) (mibOffer, error) {
			if strings.TrimSpace(in.File) == "" {
				return mibOffer{}, errors.New("say which file: its name, or the new module's")
			}
			if len(in.Edits) == 0 && in.Text == "" {
				return mibOffer{}, errors.New("there is nothing to propose: give edits, or the text of a new module")
			}
			out, err := d.check(ctx, mibCheckIn{File: in.File, Edits: in.Edits, Text: in.Text})
			return mibOffer{Errors: out.Errors, Warnings: out.Warnings, Problems: out.Problems, Missing: out.Missing}, err
		},
	})
	add(s, rs, tool[presetProposed, presetOffer]{
		name: agent.ToolProposePreset, title: "Propose a model",
		description: "Shows the person a model (a dashboard preset), which they add to their library if they agree. Check it with preset_check on a device it is for first; watch_propose then watches devices with it.",
		asked: func(in presetProposed) (string, string) {
			name, _ := in.Preset["name"].(string)
			return "", name
		},
		run: func(d tools, ctx context.Context, in presetProposed) (presetOffer, error) {
			written, err := in.preset()
			if err != nil {
				return presetOffer{}, err
			}
			out, err := d.checkPreset(ctx, presetCheckIn{Preset: written})
			if err == nil && len(out.Problems) > 0 {
				err = fmt.Errorf("this preset is not valid, so it was not shown: %s", strings.Join(out.Problems, "; "))
			}
			return presetOffer{Cost: out.Cost}, err
		},
	})
	add(s, rs, tool[agent.SetProposal, setOffer]{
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
	add(s, rs, tool[agent.MapViewProposal, viewOffer]{
		name: agent.ToolProposeView, title: "Propose a view of the network map",
		description: "Shows the person a button that sets SnmpLens's network map to look at what the answer is about: a view, or what the devices are gathered by and what is drawn over the links, and a device to go to. It changes how the map is drawn and nothing else.",
		asked: func(in agent.MapViewProposal) (string, string) {
			return "", strings.TrimSpace(strings.Join(append([]string{in.View, in.Group, in.Shape, in.Device}, in.Layers...), " "))
		},
		run: func(_ tools, _ context.Context, in agent.MapViewProposal) (viewOffer, error) {
			return viewOffer{}, in.Check()
		},
	})
	add(s, rs, tool[agent.OpenProposal, viewOffer]{
		name: agent.ToolProposeOpen, title: "Propose to open a place of SnmpLens",
		description: "Shows the person a button that opens a tool, a page or a setting of SnmpLens, filled with what it is about, and starts nothing: they do. For what is theirs alone, since it takes a password, sends something or sets SnmpLens up: a login on a RADIUS server, a test message to a syslog collector, waking a machine, identifiers, alert rules. Or to go on in the window from an answer.",
		asked:       func(in agent.OpenProposal) (string, string) { return "", strings.TrimSpace(in.Tool + " " + in.What()) },
		run: func(_ tools, _ context.Context, in agent.OpenProposal) (viewOffer, error) {
			return viewOffer{}, in.Check()
		},
	})
	add(s, rs, tool[agent.IncidentProposal, incidentOffer]{
		name: agent.ToolProposeIncident, title: "Propose an incident",
		description: "Shows the person an incident to open with events of the journal, or events, a note or an end for one there is; SnmpLens writes it if they agree. The incidents tool says which there are: add to the open one about the same thing rather than open another.",
		asked: func(in agent.IncidentProposal) (string, string) {
			if in.Number > 0 {
				return "", "#" + strconv.FormatInt(in.Number, 10)
			}
			return in.Device, in.Title
		},
		run: tools.offerIncident,
	})
	add(s, rs, tool[agent.MaintenanceProposal, maintenanceOffer]{
		name: agent.ToolProposeMaintain, title: "Propose a maintenance",
		description: "Shows the person planned work on devices, now or later, once or again and again: SnmpLens goes on reading them and sends none of their alerts meanwhile. Or ends one in progress, or has it end at another time. It is planned if they agree. The maintenances tool says which there are and what time it is there.",
		asked: func(in agent.MaintenanceProposal) (string, string) {
			if in.Number > 0 {
				return "", "#" + strconv.FormatInt(in.Number, 10)
			}
			return cut(strings.Join(in.Devices, " "), 200), in.Reason
		},
		run: tools.offerMaintenance,
	})
	add(s, rs, tool[agent.WatchProposal, watchOffer]{
		name: agent.ToolProposeWatch, title: "Propose to watch devices",
		description: "Shows the person devices to watch with models of the library, and what each is asked; SnmpLens reads them regularly and alerts from then on if they agree. The models tool says which models are for a device.",
		asked: func(in agent.WatchProposal) (string, string) {
			return cut(strings.Join(in.Devices, " "), 200), strings.Join(in.Models, " ")
		},
		run: tools.offerWatch,
	})
	add(s, rs, tool[agent.PlanProposal, planOffer]{
		name: agent.ToolProposePlan, title: "Propose a plan of a network",
		description: "Shows the person a network that is not there yet, or what to add to a plan they have: devices, new or in place, and the cables between them. SnmpLens draws it among the maps if they agree. Leave out what they did not say, a port's name for one. The plans tool reads those there are.",
		asked:       func(in agent.PlanProposal) (string, string) { return "", firstOf(in.Plan, in.Name) },
		run:         tools.offerPlan,
	})
	add(s, rs, tool[agent.CablesProposal, cablesOffer]{
		name: agent.ToolProposeCables, title: "Propose what the cables are",
		description: "Shows the person the type and the ID to write down for cables of the network, from a list they gave or what they told you; SnmpLens keeps them on the ports if they agree, for every map. Never guess an ID: it is on the cable's label.",
		asked: func(in agent.CablesProposal) (string, string) {
			return "", fmt.Sprintf("%d cables", len(in.Cables))
		},
		run: tools.offerCables,
	})
	add(s, rs, tool[agent.SimulatorProposal, simulatorOffer]{
		name: agent.ToolProposeSimulated, title: "Propose something with the simulated devices",
		description: "Shows the person something to do with the devices SnmpLens pretends to be: start one, set its values, break it down, have it live by itself, add one, or a model of a device nobody has simulated yet. Read the device with the simulator tool first. A model's file is read whole before it is shown, and what is wrong with it is answered. SnmpLens does it if they agree.",
		asked: func(in agent.SimulatorProposal) (string, string) {
			return in.Device, strings.TrimSpace(in.Do + " " + in.Breakdown + in.Model)
		},
		run: tools.offerSimulated,
	})
}

func (d tools) set(ctx context.Context, in agent.SetProposal) (setOffer, error) {
	plan, err := d.r.CheckSet(ctx, in)
	if err != nil {
		return setOffer{}, said(err)
	}
	out := setOffer{Target: plan.Target, Changes: []setChange{}}
	for _, c := range plan.Changes {
		out.Changes = append(out.Changes, setChange{Object: c.Name, OID: c.OID, Current: cut(c.Current, valueMax), Absent: c.Absent, New: c.Shown})
	}
	return out, nil
}

func (d tools) offerIncident(ctx context.Context, in agent.IncidentProposal) (incidentOffer, error) {
	p, err := d.r.CheckIncident(ctx, in)
	if err != nil {
		return incidentOffer{}, err
	}
	out := incidentOffer{Number: p.Of.Number, Title: cut(firstOf(p.Of.Title, p.Draft.Title), incidents.MaxTitle), Device: firstOf(p.Of.Device, p.Draft.Device)}
	for i, e := range p.Events {
		if i == shownOfMany {
			out.Events = append(out.Events, fmt.Sprintf("and %d more", len(p.Events)-i))
			break
		}
		out.Events = append(out.Events, cut(oneLine(e.Summary), nameLength))
	}
	return out, nil
}

func (d tools) offerWatch(ctx context.Context, in agent.WatchProposal) (watchOffer, error) {
	list, err := d.r.CheckWatch(ctx, in)
	if err != nil {
		return watchOffer{}, err
	}
	out, fresh := watchOffer{}, false
	for _, w := range list {
		fresh = fresh || !w.Followed
		out.Watch = append(out.Watch, watched{Device: w.Device.Address, Model: w.File, Already: w.Followed})
	}
	if !fresh {
		return out, errors.New("all of them are watched with these models already: the sessions tool says what they read")
	}
	return out, nil
}

func (d tools) offerPlan(_ context.Context, in agent.PlanProposal) (planOffer, error) {
	p, err := d.r.CheckPlan(in)
	return planOffer{Plan: cut(p.Name, nameLength), Devices: len(p.Devices), Cables: len(p.Cables)}, err
}

func (d tools) offerCables(_ context.Context, in agent.CablesProposal) (cablesOffer, error) {
	list, err := d.r.CheckCables(in)
	if err != nil {
		return cablesOffer{}, err
	}
	words := func(n app.CableNote) string { return strings.TrimSpace(n.Type + " " + n.ID) }
	out := cablesOffer{Cables: []cableOffer{}, More: max(0, len(list)-shownOfMany)}
	for _, c := range list[:len(list)-out.More] {
		o := cableOffer{Device: c.Device.Address, Port: cut(c.Port, 100), Is: words(c.Is)}
		if c.Was != c.Is {
			o.Was = words(c.Was)
		}
		out.Cables = append(out.Cables, o)
	}
	return out, nil
}

func (d tools) offerSimulated(ctx context.Context, in agent.SimulatorProposal) (simulatorOffer, error) {
	p, err := d.r.CheckSimulated(ctx, in)
	if err != nil {
		return simulatorOffer{}, err
	}
	out := simulatorOffer{Device: cut(p.Device.Name, nameLength), Does: strings.TrimSpace(p.Do + " " + firstOf(p.Named, p.ModelName))}
	if p.Do == agent.SimFaults {
		if out.Does = strings.Join(faultsSaid(p.Faults), ", "); p.Faults == (simulator.Faults{}) {
			out.Does = "answers as it should"
		}
	}
	for i, v := range p.Values {
		if i == shownOfMany {
			break
		}
		out.Values = append(out.Values, simShifts{Key: v.Key, Now: v.Now, To: v.To})
	}
	return out, nil
}

// --- What became of them ---

type (
	proposalsOut struct {
		Proposals []proposalSaid `json:"proposals" jsonschema:"the last first"`
	}
	proposalSaid struct {
		ID    string `json:"id"`
		Tool  string `json:"tool"`
		At    string `json:"at"`
		State string `json:"state" jsonschema:"waiting for the person, done, declined, or failed"`
		Said  string `json:"said,omitempty" jsonschema:"what it came to"`
	}
)

func addProposals(s *mcp.Server, rs source) {
	add(s, rs, tool[none, proposalsOut]{
		name: "proposals", title: "What became of what was proposed",
		description: "What the person did with what was proposed since SnmpLens's window was opened: whether it still waits, was done, declined or failed. For when they say they answered, and not to wait for them.",
		run: func(d tools, ctx context.Context, _ none) (proposalsOut, error) {
			out := proposalsOut{Proposals: []proposalSaid{}}
			list, err := d.r.Offers(ctx)
			for _, o := range list {
				out.Proposals = append(out.Proposals, proposalSaid{ID: o.ID, Tool: o.Tool, At: stamp(o.At), State: o.State, Said: cut(oneLine(o.Said), 400)})
			}
			return out, err
		},
	})
}
