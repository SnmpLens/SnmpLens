package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/timewatch"
)

// What an agent reads of the supervision beside its journal and its sessions: the incidents,
// the watch of the time, the models the devices follow and what the alert rules make of an
// alert (design/mcp.md, step 12).

// --- The incidents ---

// ErrNoSuchIncident is an incident that is not there, or that is not of granted targets
// alone: the two are not told apart.
var ErrNoSuchIncident = errors.New("no incident of the granted targets has this number: call the incidents tool without number for those there are")

// AgentIncident is an incident as an agent sees it, with whether whoever it answers to is on
// it. Nobody else is named.
type AgentIncident struct {
	incidents.Incident
	Mine bool
}

// AgentIncidents is a page of them.
type AgentIncidents struct {
	Items  []AgentIncident
	More   bool
	Counts map[string]int
}

// within keeps the incidents that are of the granted targets and of no other: what is
// written of one is written for all the devices it is of.
func (r *AgentReader) within(ctx context.Context, f *incidents.Filter) (some bool, err error) {
	devices, err := r.Devices()
	if err != nil || len(devices) == 0 {
		return false, err
	}
	in, err := r.journalNames(ctx, devices)
	f.Within, f.Sources, f.TrapSources = true, in.sources, in.senders
	return true, err
}

// Me is what whoever the agent answers to is called where several people work, "" on a
// computer alone.
func (r *AgentReader) Me() string {
	if t := r.a.team; t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.at.User
	}
	return ""
}

func (r *AgentReader) mine(i incidents.Incident) bool {
	return i.Assignee != "" && strings.EqualFold(i.Assignee, r.Me())
}

// Incidents reads some of them, the last opened first, of the granted targets or of the one
// named.
func (r *AgentReader) Incidents(ctx context.Context, device string, f incidents.Filter) (AgentIncidents, error) {
	out := AgentIncidents{Items: []AgentIncident{}, Counts: map[string]int{}}
	if strings.TrimSpace(device) != "" {
		d, err := r.Device(device)
		if err != nil {
			return out, err
		}
		f.Device = d.Address
	}
	if some, err := r.within(ctx, &f); err != nil || !some {
		return out, err
	}
	return supervised(ctx, r, func(s agentSupervision) (AgentIncidents, error) {
		page, err := s.IncidentsQuery(f)
		if err != nil {
			return out, err
		}
		for _, i := range page.Items {
			out.Items = append(out.Items, AgentIncident{i, r.mine(i)})
		}
		out.More, out.Counts = page.More, page.Counts
		return out, nil
	})
}

// AgentIncidentDetail is an incident with all that is in it.
type AgentIncidentDetail struct {
	AgentIncident
	Members []AgentMember
	Entries []incidents.Entry
}

// AgentMember is an event of one, with the granted target it is about.
type AgentMember struct {
	incidents.Member
	Target string
}

// Incident is one of them by its number.
func (r *AgentReader) Incident(ctx context.Context, number int64) (AgentIncidentDetail, error) {
	var none AgentIncidentDetail
	f := incidents.Filter{Numbers: []int64{number}, Limit: 1}
	some, err := r.within(ctx, &f)
	if err != nil {
		return none, err
	}
	if !some {
		return none, ErrNoSuchIncident
	}
	devices, err := r.Devices()
	if err != nil {
		return none, err
	}
	in, err := r.journalNames(ctx, devices)
	if err != nil {
		return none, err
	}
	return supervised(ctx, r, func(s agentSupervision) (AgentIncidentDetail, error) {
		page, err := s.IncidentsQuery(f)
		if err != nil {
			return none, err
		}
		if len(page.Items) == 0 {
			return none, ErrNoSuchIncident
		}
		d, err := s.IncidentRead(number)
		if err != nil {
			return none, err
		}
		out := AgentIncidentDetail{AgentIncident: AgentIncident{d.Incident, r.mine(d.Incident)}, Entries: d.Entries}
		for _, m := range d.Members {
			out.Members = append(out.Members, AgentMember{m, in.targetOf(m.Event)})
		}
		return out, nil
	})
}

// --- The time ---

// TimeWatch is what is watched of the time servers by whoever supervises, and how it stands.
func (r *AgentReader) TimeWatch(ctx context.Context) (timewatch.State, error) {
	if err := r.Allowed(); err != nil {
		return timewatch.State{}, err
	}
	return supervised(ctx, r, func(s agentSupervision) (timewatch.State, error) { return s.TimeWatch() })
}

// --- The models ---

// AgentModel is a model of the library.
type AgentModel struct {
	preset.Info
	// Next says that it is given to the devices added next, and NextGroup of which group
	// of targets, "" for any.
	Next      bool
	NextGroup string
}

// PresetModels are those of the library.
func (r *AgentReader) PresetModels() ([]AgentModel, error) {
	if err := r.Allowed(); err != nil {
		return nil, err
	}
	d, err := r.a.readSettings()
	if err != nil {
		return nil, err
	}
	next, groups := d.nextModels(), map[string]string{}
	for _, g := range readTargetBook(d).Groups {
		groups[g.ID] = g.Name
	}
	out := []AgentModel{}
	for _, in := range r.a.ListPresets() {
		m := AgentModel{Info: in}
		if n, ok := next[in.File]; ok {
			m.Next, m.NextGroup = true, groups[n.Group]
		}
		out = append(out, m)
	}
	return out, nil
}

// PresetModel is one of them whole, by its file or its name.
func (r *AgentReader) PresetModel(name string) (ModelFile, error) {
	list, err := r.PresetModels()
	if err != nil {
		return ModelFile{}, err
	}
	name = strings.TrimSpace(name)
	i := slices.IndexFunc(list, func(m AgentModel) bool { return strings.EqualFold(m.File, name) })
	if i < 0 {
		i = slices.IndexFunc(list, func(m AgentModel) bool { return strings.EqualFold(m.Name, name) })
	}
	if i < 0 {
		return ModelFile{}, fmt.Errorf("the library has no model %q: call the models tool without model for those there are", name)
	}
	return (&Lifecycle{a: r.a}).ReadModel(filepath.Base(list[i].File))
}

// Fitting asks a granted device what it is, and says which models are for it.
func (r *AgentReader) Fitting(ctx context.Context, device string) (Recognised, error) {
	dev, err := r.Device(device)
	if err != nil {
		return Recognised{}, err
	}
	if err := r.openSecrets(); err != nil {
		return Recognised{}, err
	}
	out := Recognised{Target: dev.Address}
	(&Lifecycle{a: r.a}).Recognise(ctx, []string{dev.Address}, func(found Recognised) { out = found })
	if out.Err == nil {
		out.Err = ctx.Err()
	}
	if why := r.stoppedDevice(dev.Address); out.Err != nil && why != nil {
		out.Err = why
	}
	return out, out.Err
}

// --- The alert rules ---

// AgentAlerting is how an alert leaves SnmpLens: the rules, the destinations by name and
// kind, and what became of the last deliveries. Where a destination is and what it comes in
// with are never in it, nor what an error says, which may name either: it is made where they
// are kept, so that a server sends none of it.
type AgentAlerting struct {
	Rules        []AgentRule
	Destinations []AgentDestination
	// Event is the one asked about, Sends what the rules make of it, and Did what became of
	// it.
	Event *AgentEvent `json:",omitempty"`
	Sends []AgentSend
	Did   []AgentDelivery
}

// AgentRule is a rule, its destinations by name. Which addresses it is for is a number of
// them alone: they may be of devices nobody granted.
type AgentRule struct {
	notify.Route
	Sources int
	To      []string
	// Fate is what it makes of the event asked about, and Unmet what is in the way.
	Fate  string
	Unmet []string
}

// AgentDestination is where alerts go, by the name the person gave it.
type AgentDestination struct {
	Name, Kind string
	On         bool
	// Refused says that nothing would be sent to it as things stand, and the counts what
	// became of its last deliveries.
	Refused                bool
	Sent, Waiting, Failing int
}

// AgentSend is where the rules send the event, Skip saying why nothing is.
type AgentSend struct{ To, Rule, Skip string }

// AgentDelivery is what became of it there.
type AgentDelivery struct {
	To, State, At string
	Attempts      int
}

// deliveriesLooked is how many of the last deliveries are counted.
const deliveriesLooked = 500

// Alerting reads the rules, and what they make of an event of a granted target when one is
// named by its ID.
func (r *AgentReader) Alerting(ctx context.Context, event string) (AgentAlerting, error) {
	var none AgentAlerting
	if err := r.Allowed(); err != nil {
		return none, err
	}
	var about *AgentEvent
	var tried *engine.RuleTrial
	if event = strings.TrimSpace(event); event != "" {
		page, err := r.Events(ctx, "", events.Filter{IDs: []string{event}, Limit: 1})
		if err != nil {
			return none, err
		}
		if len(page.Events) == 0 {
			return none, errors.New("the journal has no event of the granted targets with this ID: the events tool gives them")
		}
		about = &page.Events[0]
		tried = &engine.RuleTrial{Event: about.Event, Carried: about.Payload}
	}
	var out AgentAlerting
	var err error
	if t := r.a.team; t != nil {
		err = t.Call(ctx, nil, "TeamAlerting", []any{tried}, &out)
	} else {
		out, err = supervised(ctx, r, func(s agentSupervision) (AgentAlerting, error) { return alertingOf(s, tried) })
	}
	out.Event = about
	return out, err
}

// TeamAlerting is how the team's alerts leave the server, for an administrator's agent.
func (x *Answerer) TeamAlerting(tried *engine.RuleTrial) (AgentAlerting, error) {
	return alertingOf(x.Host, tried)
}

// alerts is what alertingOf reads.
type alerts interface {
	NotifyListSinks() ([]notify.SinkConfig, error)
	NotifyListRoutes() ([]notify.Route, error)
	NotifyListDeliveries(state string, limit int) ([]storage.Delivery, error)
	NotifyTryRules(t engine.RuleTrial) (engine.TrialOutcome, error)
}

func alertingOf(s alerts, tried *engine.RuleTrial) (AgentAlerting, error) {
	out := AgentAlerting{Rules: []AgentRule{}, Destinations: []AgentDestination{}, Sends: []AgentSend{}, Did: []AgentDelivery{}}
	rules, err := s.NotifyListRoutes()
	if err != nil {
		return out, err
	}
	sinks, err := s.NotifyListSinks()
	if err != nil {
		return out, err
	}
	done, err := s.NotifyListDeliveries("", deliveriesLooked)
	if err != nil {
		return out, err
	}
	at, named := map[string]int{}, map[string]string{}
	called := func(id string) string { return cmp.Or(named[id], "a destination that was deleted") }
	for i, d := range sinks {
		at[d.ID], named[d.ID] = i, cmp.Or(d.Name, d.Kind)
		out.Destinations = append(out.Destinations, AgentDestination{Name: named[d.ID], Kind: d.Kind, On: d.Enabled, Refused: d.Refused != ""})
	}
	for _, x := range done {
		if i, ok := at[x.SinkID]; ok {
			d := &out.Destinations[i]
			switch x.State {
			case "sent", "grouped":
				d.Sent++
			case "dead":
				d.Failing++
			case "pending":
				if x.Attempts > 0 {
					d.Failing++
				} else {
					d.Waiting++
				}
			case "waiting", "held":
				d.Waiting++
			}
		}
		if tried != nil && x.EventID == tried.Event.ID {
			out.Did = append(out.Did, AgentDelivery{To: called(x.SinkID), State: x.State, At: x.CreatedAt, Attempts: x.Attempts})
		}
	}
	reads, ruled := map[string]notify.RuleReading{}, map[string]string{}
	var would engine.TrialOutcome
	if tried != nil {
		if would, err = s.NotifyTryRules(engine.RuleTrial{Event: tried.Event, Carried: tried.Carried}); err != nil {
			return out, err
		}
		for _, r := range would.Rules {
			reads[r.Rule.ID] = r
		}
	}
	for _, x := range rules {
		rule := AgentRule{Route: x, Sources: len(x.Match.Sources), Fate: reads[x.ID].Fate, Unmet: reads[x.ID].Unmet}
		rule.Match.Sources, ruled[x.ID] = nil, x.Name
		for _, id := range x.SinkIDs {
			rule.To = append(rule.To, called(id))
		}
		out.Rules = append(out.Rules, rule)
	}
	for _, x := range would.Sends {
		out.Sends = append(out.Sends, AgentSend{To: called(x.SinkID), Rule: ruled[x.RuleID], Skip: x.Skip})
	}
	return out, nil
}
