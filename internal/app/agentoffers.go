package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/topology"
)

// What an agent's proposal comes to (internal/agent, offers.go). Each is worked out twice by
// the same rule: in the agent's process, which answers it what is wrong, and in the window
// from the proposal alone, which shows what it worked out and does that when the person says
// so. A device is one of those granted, in both.

// --- An incident ---

// IncidentPlan is what a proposal about an incident comes to.
type IncidentPlan struct {
	// Of is the incident it adds to, its Number 0 for one to open, which is Draft then.
	Of    incidents.Incident
	Draft incidents.Draft
	// Label is the device of the one to open.
	Label  string
	Events []events.Event
	// Note and Resolved are what is written in the one there is.
	Note, Resolved string
}

// asksIncident is what working one out asks: the devices granted, and the supervision.
type asksIncident struct {
	device   func(string) (AgentDevice, error)
	events   func([]string) ([]events.Event, error)
	incident func(int64) (incidents.Incident, error)
}

func planIncident(p agent.IncidentProposal, ask asksIncident) (out IncidentPlan, err error) {
	if err := p.Check(); err != nil {
		return out, err
	}
	ids := slices.Compact(slices.Sorted(slices.Values(p.Events)))
	if len(ids) > 0 {
		if out.Events, err = ask.events(ids); err != nil {
			return out, err
		}
		if n := len(ids) - len(out.Events); n > 0 {
			return out, fmt.Errorf("%d of these events are not in the journal, or not of a granted device: give ids the events tool gave", n)
		}
		slices.SortFunc(out.Events, func(a, b events.Event) int { return int(a.Seq - b.Seq) })
	}
	if p.Number > 0 {
		if out.Of, err = ask.incident(p.Number); err != nil {
			return out, err
		}
		if out.Of.Status != incidents.Open && (len(ids) > 0 || p.Resolved != "") {
			return out, fmt.Errorf("incident %d is %s: only an open one takes events or is resolved, a note can be added", p.Number, out.Of.Status)
		}
		out.Note, out.Resolved = strings.TrimSpace(p.Note), strings.TrimSpace(p.Resolved)
		return out, nil
	}
	out.Draft = incidents.Draft{Title: p.Title, Severity: p.Severity, Note: p.Note, Follows: len(ids) > 0, Events: ids}
	if out.Draft.Severity == "" {
		out.Draft.Severity = events.SevWarning.String()
	}
	if p.Device != "" {
		dev, err := ask.device(p.Device)
		if err != nil {
			return out, err
		}
		out.Draft.Device, out.Label = dev.Address, dev.Label
	}
	for _, e := range out.Events {
		out.Draft.After = max(out.Draft.After, e.Seq)
	}
	out.Draft, err = out.Draft.Check()
	return out, err
}

// CheckIncident is what a proposal about an incident comes to, for the agent's process.
func (r *AgentReader) CheckIncident(ctx context.Context, p agent.IncidentProposal) (IncidentPlan, error) {
	if err := r.Allowed(); err != nil {
		return IncidentPlan{}, err
	}
	return planIncident(p, asksIncident{r.Device,
		func(ids []string) ([]events.Event, error) {
			page, err := r.Events(ctx, "", events.Filter{IDs: ids, Limit: len(ids)})
			out := make([]events.Event, len(page.Events))
			for i, e := range page.Events {
				out[i] = e.Event
			}
			return out, err
		},
		func(number int64) (incidents.Incident, error) {
			d, err := r.Incident(ctx, number)
			return d.Incident, err
		}})
}

// PlanIncident is what a proposal about an incident comes to, for the window.
func (l *Lifecycle) PlanIncident(p agent.IncidentProposal) (IncidentPlan, error) {
	if l.a.host == nil {
		return IncidentPlan{}, errNoSupervision
	}
	return planIncident(p, asksIncident{(&AgentReader{a: l.a}).Device,
		func(ids []string) ([]events.Event, error) {
			page, err := l.a.host.EventsQuery(events.Filter{IDs: ids, Limit: len(ids)})
			return page.Items, err
		},
		func(number int64) (incidents.Incident, error) {
			d, err := l.Incident(number)
			return d.Incident, err
		}})
}

// KeepIncident does it, and gives the incident's number. What of it was done before something
// failed is taken out of the plan: done again, it would be written twice.
func (l *Lifecycle) KeepIncident(p *IncidentPlan) (int64, error) {
	number := p.Of.Number
	if number == 0 {
		i, err := l.OpenIncident(p.Draft)
		return i.Number, err
	}
	if len(p.Events) > 0 {
		ids := make([]string, len(p.Events))
		for i, e := range p.Events {
			ids[i] = e.ID
		}
		if _, err := l.JoinIncident(number, ids); err != nil {
			return number, err
		}
		p.Events = nil
	}
	if p.Note != "" {
		if err := l.NoteIncident(number, p.Note); err != nil {
			return number, err
		}
		p.Note = ""
	}
	if p.Resolved != "" {
		if err := l.ChangeIncident(number, []incidents.Edit{{Field: incidents.DidStatus, Was: incidents.Open, Is: incidents.Resolved}}, p.Resolved); err != nil {
			return number, err
		}
		p.Resolved = ""
	}
	return number, nil
}

// --- Devices to watch ---

// WatchPlan is one device to watch with one model.
type WatchPlan struct {
	Device AgentDevice
	File   string
	Name   string // the model's
	// Followed says that it is watched with it already, and Err why it cannot be.
	Followed bool
	Err      error
	Draft    ModelDraft
}

func planWatch(p agent.WatchProposal, device func(string) (AgentDevice, error), models []preset.Info, follows map[string][]string) ([]WatchPlan, error) {
	if err := p.Check(); err != nil {
		return nil, err
	}
	var files []preset.Info
	for _, name := range p.Models {
		name = strings.TrimSpace(name)
		i := slices.IndexFunc(models, func(m preset.Info) bool { return strings.EqualFold(m.File, name) })
		if i < 0 {
			i = slices.IndexFunc(models, func(m preset.Info) bool { return strings.EqualFold(m.Name, name) })
		}
		if i < 0 {
			return nil, fmt.Errorf("the library has no model %q: the models tool lists them", name)
		}
		files = append(files, models[i])
	}
	var out []WatchPlan
	for _, name := range p.Devices {
		dev, err := device(name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		for _, m := range files {
			if slices.ContainsFunc(out, func(w WatchPlan) bool { return w.Device.Address == dev.Address && w.File == m.File }) {
				continue
			}
			out = append(out, WatchPlan{Device: dev, File: m.File, Name: m.Name, Followed: slices.Contains(follows[dev.Address], m.File)})
		}
	}
	return out, nil
}

// CheckWatch is what a proposal to watch comes to, for the agent's process, which does not
// ask the devices for their rows.
func (r *AgentReader) CheckWatch(ctx context.Context, p agent.WatchProposal) ([]WatchPlan, error) {
	if err := r.Allowed(); err != nil {
		return nil, err
	}
	sessions, err := r.Sessions(ctx, "")
	if err != nil {
		return nil, err
	}
	follows := map[string][]string{}
	for _, s := range sessions {
		for _, t := range s.Targets {
			if s.Model != "" {
				follows[t] = append(follows[t], s.Model)
			}
		}
	}
	return planWatch(p, r.Device, r.a.ListPresets(), follows)
}

// watchedAtOnce is how many devices are asked for their rows at a time.
const watchedAtOnce = 8

// PlanWatch is what a proposal to watch comes to, for the window: each device is asked for
// its rows, and what it would be asked for then is in its Draft.
func (l *Lifecycle) PlanWatch(ctx context.Context, p agent.WatchProposal) ([]WatchPlan, error) {
	if l.a.host == nil {
		return nil, errNoSupervision
	}
	follows, err := (&nextGiver{a: l.a}).follows()
	if err != nil {
		return nil, err
	}
	out, err := planWatch(p, (&AgentReader{a: l.a}).Device, l.a.ListPresets(), follows)
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, watchedAtOnce)
	for i := range out {
		if out[i].Followed {
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			w := &out[i]
			w.Draft, w.Err = l.DraftModel(ctx, w.File, w.Device.Address)
			if p.Every > 0 {
				w.Draft.Board.IntervalMs = p.Every * 1000
			}
		})
	}
	wg.Wait()
	return out, nil
}

// --- A plan ---

// NewPlanID is the ID of a plan, or of something in one.
func NewPlanID() string {
	raw := make([]byte, 6)
	_, _ = rand.Read(raw) // it does not fail
	return "p" + hex.EncodeToString(raw)
}

// planNetwork is the plan a proposal draws, or, with the ID of one there is, what it adds to
// that one: its new devices and its new cables, and nothing it has.
func planNetwork(p agent.PlanProposal, plans []Plan, device func(string) (AgentDevice, error)) (out Plan, err error) {
	var to Plan
	if err := p.Check(); err != nil {
		return out, err
	}
	out = Plan{Name: PlanText(p.Name)}
	if p.Plan != "" {
		i := slices.IndexFunc(plans, func(have Plan) bool { return have.ID == p.Plan })
		if i < 0 {
			i = slices.IndexFunc(plans, func(have Plan) bool { return strings.EqualFold(have.Name, strings.TrimSpace(p.Plan)) })
		}
		if i < 0 {
			return out, fmt.Errorf("there is no plan %q: the plans tool lists them", p.Plan)
		}
		to = plans[i]
		out.ID, out.Name = to.ID, to.Name
	} else if len(plans) >= MaxPlans {
		return out, fmt.Errorf("there are %d plans already, which is the most there can be", MaxPlans)
	}
	if n := len(to.Devices) + len(p.Devices); n > MaxPlanDevices {
		return out, fmt.Errorf("%d devices: a plan has %d at most", n, MaxPlanDevices)
	}
	if n := len(to.Cables) + len(p.Cables); n > MaxPlanCables {
		return out, fmt.Errorf("%d cables: a plan has %d at most", n, MaxPlanCables)
	}
	ids := map[string]string{}
	for _, d := range p.Devices {
		n := PlanDevice{ID: NewPlanID(), Name: d.Name, Kind: strings.ToLower(strings.TrimSpace(d.Kind)), There: d.There, Vendor: d.Vendor, Model: d.Model, Asset: d.Asset,
			Address: strings.TrimSpace(d.Address), Subnet: strings.TrimSpace(d.Subnet), VLAN: d.VLAN,
			Place: TargetPlace{Site: d.Site, Building: d.Building, Floor: d.Floor, Room: d.Room, Rack: d.Rack, Unit: d.Unit}}
		if !slices.Contains(PlanKinds, n.Kind) {
			return out, fmt.Errorf("device %q: there is no kind %q: %s", d.ID, d.Kind, strings.TrimSuffix(strings.Join(PlanKinds, ", "), ", "))
		}
		if _, err := netip.ParseAddr(n.Address); n.Address != "" && err != nil {
			return out, fmt.Errorf("device %q: %q is no IP address", d.ID, d.Address)
		}
		if _, err := netip.ParsePrefix(n.Subnet); n.Subnet != "" && err != nil {
			return out, fmt.Errorf("device %q: %q is no network, as 10.1.20.0/24 is", d.ID, d.Subnet)
		}
		if d.Target != "" {
			dev, err := device(d.Target)
			if err != nil {
				return out, fmt.Errorf("device %q: %w", d.ID, err)
			}
			n.Target = dev.Address
			i := slices.IndexFunc(to.Devices, func(have PlanDevice) bool { return have.Target == dev.Address })
			if i >= 0 {
				ids[d.ID] = to.Devices[i].ID // it is on the plan already
				continue
			}
		}
		ids[d.ID] = n.ID
		out.Devices = append(out.Devices, n.Tidy())
	}
	end := func(name string) (string, error) {
		if id := ids[name]; id != "" {
			return id, nil
		}
		var found []string
		for _, d := range to.Devices {
			if d.ID == name || strings.EqualFold(d.Name, strings.TrimSpace(name)) && d.Name != "" {
				found = append(found, d.ID)
			}
		}
		if len(found) == 0 && to.ID != "" {
			if dev, err := device(name); err == nil {
				for _, d := range to.Devices {
					if d.Target == dev.Address {
						found = append(found, d.ID)
					}
				}
			}
		}
		switch len(found) {
		case 0:
			return "", fmt.Errorf("a cable goes to %q, which is no device of the plan", name)
		case 1:
			return found[0], nil
		}
		return "", fmt.Errorf("%d devices of the plan are named %q: give the id of one", len(found), name)
	}
	for _, c := range p.Cables {
		n := PlanCable{ID: NewPlanID(), APort: c.APort, BPort: c.BPort, Media: strings.ToLower(strings.TrimSpace(c.Media)), There: c.There, CableType: c.Type, CableID: c.Label}
		if _, of := topology.CableType(c.Type); of != nil && n.Media == "" {
			n.Media = string(of.Medium)
		}
		if !slices.Contains(PlanMedia, n.Media) {
			return out, fmt.Errorf("there is no cable of %q: copper, fibre or wireless", c.Media)
		}
		if n.A, err = end(c.A); err != nil {
			return out, err
		}
		if n.B, err = end(c.B); err != nil {
			return out, err
		}
		if n.A == n.B {
			return out, fmt.Errorf("a cable goes from %q to itself", c.A)
		}
		out.Cables = append(out.Cables, n.Tidy())
	}
	if len(out.Devices)+len(out.Cables) == 0 {
		return out, errors.New("all of it is on the plan already")
	}
	return out, nil
}

// CheckPlan is the plan a proposal draws, for the agent's process.
func (r *AgentReader) CheckPlan(p agent.PlanProposal) (Plan, error) {
	have, err := r.Plans()
	if err != nil {
		return Plan{}, err
	}
	plans := make([]Plan, len(have))
	for i, h := range have {
		plans[i] = h.Plan
	}
	return planNetwork(p, plans, r.Device)
}

// PlanNetwork is the plan a proposal draws, for the window, with the plans it shows, or nil
// when it has read none yet. With the ID of one there is, it is what is added to that one.
func (l *Lifecycle) PlanNetwork(p agent.PlanProposal, plans []Plan) (Plan, error) {
	if plans == nil {
		raw, _, err := l.a.documents().get(PlansKey)
		if err != nil {
			return Plan{}, err
		}
		plans = readPlans(raw)
	}
	return planNetwork(p, plans, (&AgentReader{a: l.a}).Device)
}

// --- The simulated devices ---

// SimulatedPlan is what a proposal about the simulated devices comes to.
type SimulatedPlan struct {
	Do     string
	Device SimulatedDevice
	Values []SimulatedValue
	// Breakdown is what starts or ends, about one Row or 0, and its name.
	Breakdown, Named string
	Row              int
	Pilot            simulator.Pilot
	Faults           simulator.Faults
	// Model is the one a device is made from, or that a file is of.
	Model      string
	ModelName  string
	Parameters map[string]int
	AsTarget   bool
	// File is the model's own, and Replaces says that the person has one of its id, with
	// Used devices made from it.
	File     string
	Replaces bool
	Used     int
}

// SimulatedValue is one value of a device, and what it is to be. Now and To are said as the
// device's page says them.
type SimulatedValue struct {
	Key, Name string
	Value     float64
	Now, To   string
}

func simulatedShown(c simulator.PageControl, v float64) string {
	for _, s := range c.States {
		if float64(s.Value) == v {
			return s.Name
		}
	}
	text := strconv.FormatFloat(v, 'f', -1, 64)
	if c.Level != nil && c.Level.Unit != "" {
		text += " " + c.Level.Unit
	}
	return text
}

// valueOf is what a proposal gives a control: a number within its bounds, or a state.
func valueOf(c simulator.PageControl, given any) (float64, error) {
	if text, ok := given.(string); ok {
		names := make([]string, len(c.States))
		for i, s := range c.States {
			if names[i] = s.Name; strings.EqualFold(s.Name, strings.TrimSpace(text)) {
				return float64(s.Value), nil
			}
		}
		if len(names) > 0 {
			return 0, fmt.Errorf("%s has no state %q: %s", c.Key, text, strings.Join(names, ", "))
		}
	}
	var v float64
	switch n := given.(type) {
	case float64:
		v = n
	case int:
		v = float64(n)
	case json.Number:
		v, _ = n.Float64()
	case string:
		read, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		if err != nil {
			return 0, fmt.Errorf("%s takes a number, not %q", c.Key, n)
		}
		v = read
	default:
		return 0, fmt.Errorf("%s takes a number or a state", c.Key)
	}
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return 0, fmt.Errorf("%s takes a number", c.Key)
	case c.Level != nil && (v < c.Level.Min || v > c.Level.Max):
		return 0, fmt.Errorf("%s goes from %v to %v, not %v", c.Key, c.Level.Min, c.Level.Max, v)
	case len(c.States) > 0 && !slices.ContainsFunc(c.States, func(s simulator.State) bool { return float64(s.Value) == v }):
		return 0, fmt.Errorf("%s has no state %v: give one by its name", c.Key, v)
	}
	return v, nil
}

const maxProposedValues = 500

func planSimulated(p agent.SimulatorProposal, list []SimulatedDevice, page func(id string) (simulator.DevicePage, error), models func() ([]simulator.ModelInfo, error)) (SimulatedPlan, error) {
	out := SimulatedPlan{Do: p.Do}
	if err := p.Check(); err != nil {
		return out, err
	}
	switch p.Do {
	case agent.SimModel:
		m, err := simulator.ParseCustomModel([]byte(p.File))
		if err != nil {
			return out, err
		}
		have, err := models()
		if err != nil {
			return out, err
		}
		out.File, out.Model, out.ModelName = p.File, m.ID(), m.Name()
		out.Replaces = slices.ContainsFunc(have, func(h simulator.ModelInfo) bool { return h.ID == m.ID() })
		for _, d := range list {
			if d.Model == m.ID() {
				out.Used++
			}
		}
		return out, nil
	case agent.SimAdd:
		have, err := models()
		if err != nil {
			return out, err
		}
		i := slices.IndexFunc(have, func(h simulator.ModelInfo) bool { return h.ID == p.Model })
		if i < 0 {
			return out, fmt.Errorf("there is no model %q: the simulator tool lists them with models", p.Model)
		}
		for name, n := range p.Parameters {
			k := slices.IndexFunc(have[i].Params, func(m simulator.ModelParam) bool { return m.Name == name })
			if k < 0 {
				return out, fmt.Errorf("%s has no parameter %q", p.Model, name)
			}
			if m := have[i].Params[k]; n < m.Min || n > m.Max {
				return out, fmt.Errorf("%s goes from %d to %d, not %d", name, m.Min, m.Max, n)
			}
		}
		out.Model, out.ModelName, out.Parameters, out.AsTarget = p.Model, have[i].Name, p.Parameters, p.AsTarget
		out.Device.Name = PlanText(p.Device)
		return out, nil
	}
	d, err := simulatedNamed(list, p.Device)
	if err != nil {
		return out, err
	}
	out.Device = d
	switch p.Do {
	case agent.SimStart, agent.SimStop:
		if d.Running == (p.Do == agent.SimStart) {
			return out, fmt.Errorf("%s is %s already", d.Name, map[bool]string{true: "running", false: "stopped"}[d.Running])
		}
		return out, nil
	case agent.SimFaults:
		f := *p.Faults
		out.Faults = simulator.Faults{Mute: f.Mute, LatencyMs: f.LatencyMs, JitterMs: f.JitterMs, LossPercent: f.LossPercent, Error: f.Error, ErrorPercent: f.ErrorPercent,
			CounterSpeed: f.CounterSpeed, OutageSec: f.OutageSec, OutageEverySec: f.OutageEverySec}
		return out, out.Faults.Check()
	case agent.SimBreak, agent.SimMend:
		if !d.Running {
			return out, fmt.Errorf("%s is stopped: it breaks down while it runs", d.Name)
		}
	}
	at, err := page(d.ID)
	if err != nil {
		return out, err
	}
	switch p.Do {
	case agent.SimSet, agent.SimRelease:
		for key, given := range p.Values {
			found := false
			for _, c := range at.Controls {
				// Without a row, a key is all of them.
				if c.Key != key && !(c.Row > 0 && c.Key == key+"."+strconv.Itoa(c.Row)) {
					continue
				}
				found = true
				v := SimulatedValue{Key: c.Key, Name: simulator.NameAt(c.Name, c.Spot), Now: simulatedShown(c, c.Value)}
				if p.Do == agent.SimSet {
					if v.Value, err = valueOf(c, given); err != nil {
						return out, err
					}
					v.To = simulatedShown(c, v.Value)
				}
				out.Values = append(out.Values, v)
			}
			if !found {
				return out, fmt.Errorf("%s has no value %q: the simulator tool lists them with device", d.Name, key)
			}
		}
		if len(out.Values) > maxProposedValues {
			return out, fmt.Errorf("%d values: at most %d are set at once", len(out.Values), maxProposedValues)
		}
		slices.SortFunc(out.Values, func(a, b SimulatedValue) int {
			switch {
			case mib.NaturalLess(a.Key, b.Key):
				return -1
			case a.Key == b.Key:
				return 0
			}
			return 1
		})
	case agent.SimBreak:
		i := slices.IndexFunc(at.Breakdowns, func(b simulator.PageBreakdown) bool { return b.ID == p.Breakdown })
		if i < 0 {
			return out, fmt.Errorf("%s has no breakdown %q: the simulator tool lists them with device", d.Name, p.Breakdown)
		}
		b := at.Breakdowns[i]
		switch {
		case b.Rows > 0 && (p.Row < 1 || p.Row > b.Rows):
			return out, fmt.Errorf("%s is about one of %d: give its row, from 1", b.ID, b.Rows)
		case b.Rows == 0 && p.Row != 0:
			return out, fmt.Errorf("%s is about the whole device: leave row out", b.ID)
		}
		out.Breakdown, out.Row, out.Named = b.ID, p.Row, simulator.NameAt(b.Name, b.Spot(p.Row))
	case agent.SimMend:
		i := slices.IndexFunc(at.Runs, func(r simulator.PageRun) bool { return r.ID == p.Breakdown && (p.Row == 0 || r.Row == p.Row) })
		if i < 0 {
			return out, fmt.Errorf("%s is not under way on %s", p.Breakdown, d.Name)
		}
		r := at.Runs[i]
		out.Breakdown, out.Row, out.Named = r.ID, r.Row, simulator.NameAt(r.Name, r.Spot)
	case agent.SimAutopilot:
		out.Pilot = at.Pilot
		out.Pilot.On, out.Pilot.Speed, out.Pilot.Every = p.Autopilot.On, p.Autopilot.Speed, p.Autopilot.Every
		if p.Autopilot.Rhythm != "" {
			out.Pilot.Rhythm = p.Autopilot.Rhythm
		}
		return out, out.Pilot.Check()
	}
	return out, nil
}

// CheckSimulated is what a proposal about the simulated devices comes to, for the agent's
// process.
func (r *AgentReader) CheckSimulated(ctx context.Context, p agent.SimulatorProposal) (SimulatedPlan, error) {
	list, open, err := r.Simulated(ctx)
	if err != nil {
		return SimulatedPlan{}, err
	}
	if !open {
		return SimulatedPlan{}, ErrNoWindow
	}
	return planSimulated(p, list,
		func(id string) (simulator.DevicePage, error) {
			return askWindow[simulator.DevicePage](ctx, r, "SimulatorPage", id)
		},
		func() ([]simulator.ModelInfo, error) { return r.SimulatorCatalogue(ctx) })
}

// PlanSimulated is what a proposal about the simulated devices comes to, for the window.
func (l *Lifecycle) PlanSimulated(p agent.SimulatorProposal) (SimulatedPlan, error) {
	return planSimulated(p, l.a.ListSimulatedDevices(), l.SimulatedPage, func() ([]simulator.ModelInfo, error) { return simulator.Models(), nil })
}

// DoSimulated does it, and gives the target a device was added as, "" for none.
func (l *Lifecycle) DoSimulated(p SimulatedPlan) (target string, err error) {
	a, id := l.a, p.Device.ID
	switch p.Do {
	case agent.SimStart:
		return "", a.SimulatorStartDevice(id)
	case agent.SimStop:
		return "", a.SimulatorStopDevice(id)
	case agent.SimRestore:
		return "", l.RestoreSimulated(id)
	case agent.SimBreak:
		return "", l.BreakSimulated(id, p.Breakdown, p.Row)
	case agent.SimMend:
		return "", l.MendSimulated(id, p.Breakdown, p.Row)
	case agent.SimAutopilot:
		return "", l.PilotSimulated(id, p.Pilot)
	case agent.SimFaults:
		return "", a.SimulatorSetFaults(id, p.Faults)
	case agent.SimSet:
		for i, v := range p.Values {
			// Written with the device once, with the last of them.
			if err := l.SetSimulatedControl(id, v.Key, v.Value, i == len(p.Values)-1); err != nil {
				return "", err
			}
		}
		return "", nil
	case agent.SimRelease:
		for _, v := range p.Values {
			if err := l.ReleaseSimulatedControl(id, v.Key); err != nil {
				return "", err
			}
		}
		return "", nil
	case agent.SimModel:
		return "", l.addSimulatorModel(p.File)
	case agent.SimAdd:
		at := a.SimulatorSuggestAddress()
		d, err := a.SimulatorSaveDevice(simulator.Device{Name: p.Device.Name, Model: p.Model, Address: at.Address, Port: at.Port,
			Versions: []string{"v2c"}, Community: "public", Params: p.Parameters})
		if err != nil || !p.AsTarget {
			return "", err
		}
		added, err := a.addSimulatedTarget(d.ID)
		if err != nil {
			return "", err
		}
		return added.Target, a.SimulatorStartDevice(d.ID)
	}
	return "", errors.ErrUnsupported
}

// addSimulatorModel keeps a model written as a file among the person's, as importing the
// file does.
func (l *Lifecycle) addSimulatorModel(file string) error {
	s := l.a.sim
	if s == nil {
		return errNoSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res := s.importModel("model.json", []byte(file), func(icon string) (*modelIcon, *SimulatorModelWarning) {
		return nil, &SimulatorModelWarning{Key: "iconSkipped", Detail: icon}
	})
	if !res.Success {
		return errors.New(res.Error)
	}
	s.loadModels()
	l.a.restartModelDevicesLocked(s, &res)
	s.settleModelsLocked([]SimulatorModelImportResult{res})
	l.a.emitSimulatorModelsChanged()
	l.a.emitSimulatorChanged()
	return nil
}
