package native

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/simulator"
)

// fakeDeeds is what the application makes of the proposals about what SnmpLens keeps, and
// what was done of them.
type fakeDeeds struct {
	deedMu      sync.Mutex
	deedErr     error // of working one out
	doErr       error // of doing it
	incident    app.IncidentPlan
	watched     []app.WatchPlan
	maintained  app.MaintenancePlan
	network     app.Plan
	plansGiven  []app.Plan
	cabled      []app.CablePlan
	simulated   app.SimulatedPlan
	keptOnes    []app.IncidentPlan
	keptWorks   []agent.MaintenanceProposal
	didSimulate []app.SimulatedPlan
}

func (f *fakeDeeds) PlanIncident(agent.IncidentProposal) (app.IncidentPlan, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	return f.incident, f.deedErr
}

func (f *fakeDeeds) KeepIncident(p *app.IncidentPlan) (int64, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	f.keptOnes = append(f.keptOnes, *p)
	return 7, f.doErr
}

func (f *fakeDeeds) PlanMaintenance(agent.MaintenanceProposal) (app.MaintenancePlan, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	return f.maintained, f.deedErr
}

func (f *fakeDeeds) KeepMaintenance(p agent.MaintenanceProposal) (int64, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	f.keptWorks = append(f.keptWorks, p)
	return 4, f.doErr
}

func (f *fakeDeeds) PlanWatch(context.Context, agent.WatchProposal) ([]app.WatchPlan, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	return slices.Clone(f.watched), f.deedErr
}

func (f *fakeDeeds) PlanCables(agent.CablesProposal, app.CableNotes) ([]app.CablePlan, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	return slices.Clone(f.cabled), f.deedErr
}

func (f *fakeDeeds) PlanNetwork(_ agent.PlanProposal, plans []app.Plan) (app.Plan, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	f.plansGiven = plans
	return f.network, f.deedErr
}

func (f *fakeDeeds) PlanSimulated(agent.SimulatorProposal) (app.SimulatedPlan, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	return f.simulated, f.deedErr
}

func (f *fakeDeeds) DoSimulated(p app.SimulatedPlan) (string, error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	f.didSimulate = append(f.didSimulate, p)
	return "", f.doErr
}

func (f *fakeDeeds) deedFails(err error) {
	f.deedMu.Lock()
	defer f.deedMu.Unlock()
	f.doErr = err
}

// offeredCard is a proposal of the Assistant's, once SnmpLens has worked out what it comes to.
func (s *shell) offeredCard(p *assistantPanel, tool string, in any) *proposal {
	s.t.Helper()
	pr := s.proposed(p, tool, in, false)
	s.settle("worked out", func() bool { return pr.state != proposalChecking })
	s.frame()
	return pr
}

func (s *shell) draws(want ...string) {
	s.t.Helper()
	d := s.drawn()
	for _, w := range want {
		if !strings.Contains(d, w) {
			s.t.Errorf("%q is not shown in\n%s", w, d)
		}
	}
}

func TestAProposedIncidentIsKeptWhenAccepted(t *testing.T) {
	s := newShell(t, 1400).allowed()
	s.size.Y = 1400
	p := s.openAssistant()
	s.app.incident = app.IncidentPlan{Label: "Core",
		Draft:  incidents.Draft{Title: "The uplink flaps", Device: "10.0.0.1", Severity: "major", Note: "Three times since noon", Events: []string{"a"}},
		Events: []events.Event{{ID: "a", Ts: "2026-12-29T11:00:00Z", Summary: "Port 24 went down", Severity: "major"}}}
	in := agent.IncidentProposal{Title: "The uplink flaps", Device: "Core", Events: []string{"a"}, Note: "Three times since noon", Summary: "To follow it"}
	pr := s.offeredCard(p, agent.ToolProposeIncident, in)
	s.draws("New incident: The uplink flaps", "Three times since noon", "Port 24 went down", "To follow it", "Open the incident")
	if len(s.app.keptOnes) != 0 {
		t.Fatal("kept before it was accepted")
	}

	// It fails: the card says why and is still there to press.
	s.app.deedFails(errors.New("the database is locked"))
	s.push(&pr.apply)
	s.settle("the failure", func() bool { return pr.problem != "" })
	if pr.state != proposalOffered {
		t.Fatalf("after a failure: %+v", pr)
	}
	s.app.deedFails(nil)
	s.push(&pr.apply)
	s.settle("kept", func() bool { return pr.state == proposalApplied })
	s.frame()
	s.draws("Kept in the incident", "Show the incident")
	if q := s.lastAsked(p, "and now?"); !strings.Contains(q, "agreed to, and SnmpLens did, the incident proposed, which is number 7") {
		t.Errorf("told %q", q)
	}
	s.push(&pr.to)
	if tabs[s.u.tab.Selected].id != tabEvents {
		t.Error("it does not lead to the incident")
	}

	// What cannot be done is said, with nothing to press, and the agent is told.
	s.app.deedErr = engine.ErrGone
	pr = s.offeredCard(p, agent.ToolProposeIncident, agent.IncidentProposal{Number: 3, Note: "Found"})
	if pr.state != proposalRefused || pr.problem == "" || s.shows(&pr.apply) {
		t.Errorf("an incident that is gone: %+v", pr)
	}
	if q := s.lastAsked(p, "well?"); !strings.Contains(q, "cannot be done") {
		t.Errorf("told %q", q)
	}
}

func TestAProposedMaintenanceIsPlannedWhenAccepted(t *testing.T) {
	s := newShell(t, 1400).allowed()
	s.size.Y = 1400
	p := s.openAssistant()
	now := time.Now().Truncate(time.Second)
	devices := []maintenance.Device{{Address: "10.0.0.1", Name: "Core"}, {Address: "10.0.0.2"}}
	s.app.maintained = app.MaintenancePlan{Now: true, Window: maintenance.Window{Reason: "New firmware", Devices: devices, Start: now, End: now.Add(2 * time.Hour)}}
	in := agent.MaintenanceProposal{Devices: []string{"Core", "10.0.0.2"}, Reason: "New firmware", For: "2h", Summary: "While it restarts"}
	pr := s.offeredCard(p, agent.ToolProposeMaintain, in)
	s.draws("Maintenance: New firmware", "10.0.0.2", "Until ", "No alert of these devices is sent meanwhile", "While it restarts", "Put in maintenance")
	if len(s.app.keptWorks) != 0 {
		t.Fatal("planned before it was accepted")
	}
	s.push(&pr.apply)
	s.settle("kept", func() bool { return pr.state == proposalApplied })
	s.frame()
	s.draws("Done", "Show the maintenance")
	if len(s.app.keptWorks) != 1 || !reflect.DeepEqual(s.app.keptWorks[0], in) {
		t.Errorf("done: %+v", s.app.keptWorks)
	}
	if q := s.lastAsked(p, "and now?"); !strings.Contains(q, "what was proposed for maintenance 4") {
		t.Errorf("told %q", q)
	}
	s.push(&pr.to)
	if tabs[s.u.tab.Selected].id != tabEvents || s.u.maint.all == nil || s.u.maint.all.shown.window != 4 {
		t.Error("it does not lead to the maintenance")
	}

	// What it cuts off: what is in it with it, what is not and is said, and what is not known.
	plan := s.app.maintained
	plan.Window.Devices = append(slices.Clone(devices), maintenance.Device{Address: "10.0.0.3", Name: "Floor", Why: maintenance.Cut})
	plan.Stops = &app.Outage{Mapped: true, Stopped: []app.OutageDevice{{Name: "Core"}},
		Cut: []app.OutageDevice{{Addresses: []string{"10.0.0.3"}, Name: "Floor"}, {Addresses: []string{"10.0.0.4"}, Name: "Printer"}}}
	s.app.maintained = plan
	in.CutOff = true
	s.offeredCard(p, agent.ToolProposeMaintain, in)
	s.draws("Cut off with them: Floor", "only “no longer answers” is withheld", "1 other device will be out of reach: Printer")
	plan.Stops, plan.Window.Devices = &app.Outage{}, devices
	s.app.maintained, in.CutOff = plan, false
	s.offeredCard(p, agent.ToolProposeMaintain, in)
	s.draws("the network was never read")

	// One that comes again, one that is ended, and one that is to last longer.
	from := time.Date(now.Year(), now.Month(), now.Day()+7+(int(time.Friday)-int(now.Weekday())+7)%7, 23, 0, 0, 0, time.Local)
	s.app.maintained = app.MaintenancePlan{Window: maintenance.Window{Reason: "Backup", Devices: devices[:1], Start: from, End: from.Add(3 * time.Hour), Again: maintenance.Weekly, Days: []int{5}}}
	s.offeredCard(p, agent.ToolProposeMaintain, agent.MaintenanceProposal{Devices: []string{"Core"}, Reason: "Backup", From: from.Format("2006-01-02T15:04"), For: "3h", Repeats: "weekly"})
	s.draws("Every week: Fri, from 23:00 to 02:00 the next day.", "First time: Fri "+from.Format("02/01")+".", "Plan")
	s.app.maintained = app.MaintenancePlan{Of: maintenance.Run{Window: 9, Reason: "Backup", Devices: devices[:1], Start: now, End: now.Add(time.Hour)}}
	s.offeredCard(p, agent.ToolProposeMaintain, agent.MaintenanceProposal{Number: 9})
	s.draws("End the maintenance: Backup", "“Backup” ends at", "End now")
	s.app.maintained.Until = now.Add(2 * time.Hour)
	s.offeredCard(p, agent.ToolProposeMaintain, agent.MaintenanceProposal{Number: 9, For: "1h"})
	s.draws("New end of the maintenance: Backup", "It would end at "+s.u.clockTime(now.Add(2*time.Hour), now), "Change the end")
}

func TestProposedDevicesAreWatchedWhenAccepted(t *testing.T) {
	s := newShell(t, 1400).allowed()
	s.size.Y = 1400
	p := s.openAssistant()
	board := engine.Board{IntervalMs: 60_000}
	dev := func(address string) app.AgentDevice { return app.AgentDevice{Address: address} }
	s.app.watched = []app.WatchPlan{
		{Device: dev("10.0.0.1"), File: "mine.json", Name: "Mine", Draft: app.ModelDraft{Target: "10.0.0.1", File: "mine.json", Board: board, Reads: 12}},
		{Device: dev("10.0.0.2"), File: "mine.json", Name: "Mine", Followed: true},
		{Device: dev("10.0.0.3"), File: "mine.json", Name: "Mine", Err: errors.New("no answer")},
		{Device: dev("10.0.0.4"), File: "mine.json", Name: "Mine", Draft: app.ModelDraft{Target: "10.0.0.4", File: "mine.json", Board: board, Reads: 12}},
	}
	s.app.unkept = map[string]bool{"10.0.0.4": true}
	pr := s.offeredCard(p, agent.ToolProposeWatch, agent.WatchProposal{Devices: []string{"10.0.0.1"}, Models: []string{"mine.json"}, Quiet: true})
	s.draws("Watch 4 devices", "12 readings every", "already watched", "no answer", "Without alerts")

	s.push(&pr.apply)
	s.settle("one that failed", func() bool { return pr.problem != "" })
	s.app.watchMu.Lock()
	s.app.unkept = nil
	s.app.watchMu.Unlock()
	s.push(&pr.apply)
	s.settle("watched", func() bool { return pr.state == proposalApplied })
	began := make([]string, 0, 2)
	for _, d := range s.app.began {
		began = append(began, d.Target)
	}
	if !slices.Equal(began, []string{"10.0.0.1", "10.0.0.4"}) || !s.app.quietly {
		t.Errorf("watched %v, without alerts: %v", began, s.app.quietly)
	}

	s.app.watched = []app.WatchPlan{{Device: dev("10.0.0.2"), File: "mine.json", Name: "Mine", Followed: true}}
	if pr = s.offeredCard(p, agent.ToolProposeWatch, agent.WatchProposal{Devices: []string{"10.0.0.2"}, Models: []string{"mine.json"}}); pr.state != proposalRefused {
		t.Errorf("there is something to press for what is watched already: %+v", pr)
	}
}

func TestAProposedPlanIsDrawnWhenAccepted(t *testing.T) {
	s, m := openMap(t)
	s.allowed()
	s.size = s.size.Add(s.size) // room for the map and the panel
	p := s.openAssistant()
	whole := len(m.doc.Maps)
	s.app.network = app.Plan{Name: "Lyon", Devices: []app.PlanDevice{
		{ID: "a", Name: "sw-lyon-01", Kind: "switch", Address: "10.9.0.2"}, {ID: "b", Name: "fw-lyon", Kind: "firewall"}},
		Cables: []app.PlanCable{{ID: "c", A: "a", B: "b"}}}
	pr := s.offeredCard(p, agent.ToolProposePlan, agent.PlanProposal{Name: "Lyon", Devices: []agent.PlannedDevice{{ID: "a", Name: "sw-lyon-01"}}})
	s.draws("New plan: Lyon", "2 devices, 1 cable", "sw-lyon-01", "10.9.0.2")
	if len(m.doc.Maps) != whole {
		t.Fatal("drawn before it was accepted")
	}
	s.push(&pr.apply)
	s.settle("drawn", func() bool { return pr.state == proposalApplied })
	lyon := m.shown()
	if lyon.Plan == nil || lyon.Name != "Lyon" || len(lyon.Plan.Devices) != 2 || len(lyon.Plan.Cables) != 1 || lyon.Plan.Made == 0 {
		t.Fatalf("drawn %+v", lyon)
	}
	s.settle("placed", func() bool { return m.graph != nil && len(m.graph.Nodes) == 2 })

	// Added to it, from another tab: one step, which Undo takes back. What it had is given.
	s.u.tab.Selected = indexOf(tabTraps)
	s.app.network = app.Plan{ID: lyon.ID, Name: "Lyon", Devices: []app.PlanDevice{{ID: "d", Name: "ap-01", Kind: "ap"}},
		Cables: []app.PlanCable{{ID: "e", A: "d", B: "a"}, {ID: "f", A: "d", B: "gone"}}}
	pr = s.offeredCard(p, agent.ToolProposePlan, agent.PlanProposal{Plan: "Lyon", Devices: []agent.PlannedDevice{{ID: "d", Name: "ap-01"}}})
	if g := s.app.plansGiven; len(g) != 1 || g[0].ID != lyon.ID || len(g[0].Devices) != 2 {
		t.Errorf("the plans given: %+v", g)
	}
	s.draws("Added to the plan Lyon")
	s.push(&pr.apply)
	s.settle("added", func() bool { return pr.state == proposalApplied })
	if tabs[s.u.tab.Selected].id != tabNetwork || len(lyon.Plan.Devices) != 3 || len(lyon.Plan.Cables) != 2 {
		t.Errorf("added: %+v", lyon.Plan)
	}
	m.stepPlan(false)
	if len(m.shown().Plan.Devices) != 2 || len(m.shown().Plan.Cables) != 1 {
		t.Errorf("after Undo: %+v", m.shown().Plan)
	}

	// The plan was deleted meanwhile.
	s.app.network.ID = "nowhere"
	pr = s.offeredCard(p, agent.ToolProposePlan, agent.PlanProposal{Plan: "Lyon", Devices: []agent.PlannedDevice{{ID: "d", Name: "ap-01"}}})
	s.push(&pr.apply)
	s.settle("said", func() bool { return pr.problem != "" })
	if pr.state != proposalOffered {
		t.Errorf("a plan that is gone: %+v", pr)
	}
}

// Cables that are described are written on the ports, at the end they are known by already,
// over the whole map whatever was shown.
func TestProposedCablesAreWrittenWhenAccepted(t *testing.T) {
	s, m := openCables(t)
	s.allowed()
	s.size = s.size.Add(s.size)
	p := s.openAssistant()
	_, l := m.between(t, floorCore, floorB, "")
	s.u.sayCable(app.CableNote{Type: "Cat 6", ID: "OLD"}, app.CableEnd{Address: "10.0.0.3", Port: "Gi0/1"})
	s.u.known.book, s.u.known.bookAt = s.app.Targets(), time.Now().Add(time.Hour)
	s.app.cabled = []app.CablePlan{{Device: app.AgentDevice{Address: "10.0.0.1"}, Port: "GigabitEthernet1/0/5", Is: app.CableNote{Type: "Cat 6", ID: "LY-1"}, Was: app.CableNote{Type: "Cat 6", ID: "OLD"}}}
	in := agent.CablesProposal{Cables: []agent.DescribedCable{{Device: "core", Port: "GigabitEthernet1/0/5", Label: "LY-1"}}, Summary: "From your list"}
	pr := s.offeredCard(p, agent.ToolProposeCables, in)
	s.draws("What 1 cable is", "core GigabitEthernet1/0/5", "Cat 6 · LY-1 · Replaces Cat 6 · OLD", "From your list", "Write it down")
	s.u.showPlan(aPlan()) // another map is looked at meanwhile
	s.frame()
	s.push(&pr.apply)
	s.settle("written", func() bool { return pr.state == proposalApplied })
	if got := m.doc.Cables; len(got) != 1 || got["10.0.0.3|gi0/1"] != (app.CableNote{Type: "Cat 6", ID: "LY-1"}) {
		t.Errorf("written: %v", got)
	}
	if m.planned() || m.link != linkKey(*l) {
		t.Errorf("the map is on %q, a plan: %v", m.link, m.planned())
	}
	if q := s.lastAsked(p, "and now?"); !strings.Contains(q, "what the cables proposed are") {
		t.Errorf("told %q", q)
	}

	// Several, one of which is on no link: it is kept at its port.
	s.app.cabled = []app.CablePlan{{Device: app.AgentDevice{Address: "10.0.0.1"}, Port: "Gi1/0/1", Is: app.CableNote{ID: "LY-2"}}, {Device: app.AgentDevice{Address: "10.0.0.2"}, Port: "48", Is: app.CableNote{ID: "LY-3"}}}
	pr = s.offeredCard(p, agent.ToolProposeCables, in)
	s.push(&pr.apply)
	s.settle("the others", func() bool { return pr.state == proposalApplied })
	s.draws("2 cables described.")
	if got := m.doc.Cables; got["10.0.0.1|gi1/0/1"].ID != "LY-2" || got["10.0.0.2|48"].ID != "LY-3" {
		t.Errorf("written: %v", got)
	}

	// A server that would not keep them.
	s.app.isAt(atServer(accounts.Operator, nil))
	s.u.team.begun = true
	s.frame()
	pr = s.offeredCard(p, agent.ToolProposeCables, in)
	if s.push(&pr.apply); pr.state == proposalApplied {
		t.Error("written on a server that does not keep it")
	}
}

func TestWhatIsProposedOfTheSimulatorIsDoneWhenAccepted(t *testing.T) {
	s := newShell(t, 1400).allowed()
	s.size.Y = 1400
	p := s.openAssistant()
	d := app.SimulatedDevice{ID: "x", Name: "ups-01", Model: "apc-smart-ups"}
	for _, c := range []struct {
		in    agent.SimulatorProposal
		plan  app.SimulatedPlan
		draws []string
	}{
		{agent.SimulatorProposal{Do: agent.SimStart, Device: "ups-01"}, app.SimulatedPlan{}, []string{"Start ups-01"}},
		{agent.SimulatorProposal{Do: agent.SimStop, Device: "ups-01"}, app.SimulatedPlan{}, []string{"Stop ups-01"}},
		{agent.SimulatorProposal{Do: agent.SimSet, Device: "ups-01", Values: map[string]any{"load": 80}},
			app.SimulatedPlan{Values: []app.SimulatedValue{{Key: "load", Name: "Load", Now: "21 %", To: "80 %"}}}, []string{"Adjust ups-01", "Load", "21 % → 80 %"}},
		{agent.SimulatorProposal{Do: agent.SimBreak, Device: "ups-01", Breakdown: "battery"}, app.SimulatedPlan{Named: "On battery"}, []string{"A breakdown of ups-01", "On battery"}},
		{agent.SimulatorProposal{Do: agent.SimAutopilot, Device: "ups-01", Autopilot: &agent.SimulatedPilot{On: true}},
			app.SimulatedPlan{Pilot: simulator.Pilot{On: true, Speed: 60, Every: "1h"}}, []string{"Autopilot of ups-01", "× 60", "a breakdown every 1h"}},
		{agent.SimulatorProposal{Do: agent.SimFaults, Device: "ups-01", Faults: &agent.SimulatedFaults{}},
			app.SimulatedPlan{Faults: simulator.Faults{LossPercent: 30}}, []string{"How ups-01 answers", "loss 30 %"}},
		{agent.SimulatorProposal{Do: agent.SimAdd, Device: "ups-01", Model: "apc-smart-ups", AsTarget: true}, app.SimulatedPlan{AsTarget: true}, []string{"Simulate ups-01", "Added to your targets"}},
		{agent.SimulatorProposal{Do: agent.SimModel, File: "{}"}, app.SimulatedPlan{ModelName: "A pump", Replaces: true, Used: 2}, []string{"File of a simulated device: A pump", "2 simulated devices"}},
	} {
		c.plan.Do, c.plan.Device = c.in.Do, d
		s.app.simulated = c.plan
		pr := s.offeredCard(p, agent.ToolProposeSimulated, c.in)
		s.draws(c.draws...)
		done := len(s.app.didSimulate)
		s.push(&pr.apply)
		s.settle(c.in.Do, func() bool { return pr.state == proposalApplied })
		if n := len(s.app.didSimulate); n != done+1 || s.app.didSimulate[done].Do != c.in.Do {
			t.Errorf("%s did %+v", c.in.Do, s.app.didSimulate)
		}
		s.push(&p.fresh)
	}
	// Working on a server, this window shows no simulated device.
	s.u.team.now.Joined, s.u.team.begun = true, true
	card := &simDeed{in: agent.SimulatorProposal{Do: agent.SimStart, Device: "ups-01"}}
	var why error
	card.prepare(s.u, func(err error) { why = err })
	if !errors.Is(why, app.ErrSimulatorHere) || s.u.reason(why) == why.Error() {
		t.Errorf("on a server: %v", why)
	}
	s.u.team.now.Role = accounts.Reader
	for _, d := range []deed{&incidentDeed{}, &maintainDeed{}, &watchDeed{}, &planDeed{}} {
		if _, barred := d.button(s.u); barred == "" {
			t.Errorf("%T may be pressed by a reader", d)
		}
	}
}

func TestAPlaceProposedIsOpened(t *testing.T) {
	s := newShell(t, 1400).allowed()
	p := s.openAssistant()
	pr := s.proposed(p, agent.ToolProposeOpen, agent.OpenProposal{Tool: "settings/notify"}, false)
	s.push(&pr.apply)
	if pr.state != proposalApplied || !s.u.settings.open {
		t.Errorf("opened: %+v", pr)
	}
}

// The agent is told which places there are in internal/agent, and the window has them here.
func TestTheAgentKnowsThePlacesThereAre(t *testing.T) {
	var here []string
	for _, p := range docPlaces {
		if _, tool := viewOf(strings.TrimPrefix(p.id, "network/")); tool && strings.HasPrefix(p.id, "network/") || p.id == "assistant" || p.id == "network" {
			continue // the list of the tools is "all"
		}
		here = append(here, p.id)
	}
	slices.Sort(here)
	if told := slices.Sorted(maps.Keys(agent.Places)); !slices.Equal(here, told) {
		t.Errorf("the window has  %v\nthe agent knows %v", here, told)
	}
}

func TestWhatIsProposedFromOutsideWaitsInThePanel(t *testing.T) {
	s := newShell(t, 1400).allowed()
	s.size.Y = 1400
	s.app.noAgent = true // the one that proposes is connected from outside
	s.u.m.started = true
	p := s.u.m.assist
	type end struct{ id, state, said string }
	var became []end
	p.became = func(id, state, said string) { became = append(became, end{id, state, said}) }
	offer := func(id, tool string, in any) *proposal {
		t.Helper()
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		n := len(p.entries)
		if err := s.u.takeOffer(app.Offered{ID: id, Tool: tool, Client: "claude-code", Input: string(raw)}); err != nil {
			t.Fatal(err)
		}
		s.settle("offered", func() bool { return len(p.entries) == n+1 && p.entries[n].proposal.state != proposalChecking })
		s.frame()
		return p.entries[n].proposal
	}
	s.settle("no agent here", func() bool { return p.looked })
	if s.shows(&s.u.hdr.assistant) {
		t.Fatal("the panel is offered with nothing for it")
	}

	s.app.simulated = app.SimulatedPlan{Do: agent.SimStart, Device: app.SimulatedDevice{Name: "ups-01"}}
	pr := offer("1", agent.ToolProposeSimulated, agent.SimulatorProposal{Do: agent.SimStart, Device: "ups-01"})
	if p.open || !s.shows(&s.u.hdr.assistant) {
		t.Fatalf("opened over the page: %v", p.open)
	}
	s.push(&s.u.hdr.assistant)
	s.draws("Start ups-01", "Proposed by claude-code, connected from outside")
	if s.shows(&p.send) {
		t.Error("there is a question to ask nobody")
	}
	// A button that comes under the pointer answers a moment later.
	pr.armed = s.gtx.Now.Add(armAfter * 1000)
	s.frame()
	if s.shows(&pr.apply) {
		t.Error("it can be pressed the moment it comes")
	}
	pr.armed = s.gtx.Now
	s.frame()
	s.push(&pr.apply)
	s.settle("done", func() bool { return pr.state == proposalApplied })
	if len(became) != 1 || became[0].id != "1" || became[0].state != app.OfferDone || len(p.outcomes) != 0 {
		t.Errorf("the agent learns %+v, and the one here %v", became, p.outcomes)
	}

	// Nothing could be done with this one, which does not wait for ever.
	offer("2", agent.ToolProposePreset, agent.PresetProposal{})
	if last := became[len(became)-1]; last.id != "2" || last.state != app.OfferFailed {
		t.Errorf("one that is not valid: %+v", became)
	}
	pr = offer("3", agent.ToolProposeSimulated, agent.SimulatorProposal{Do: agent.SimStop, Device: "ups-01"})
	pr.armed = s.gtx.Now
	s.frame()
	s.push(&pr.decline)
	if last := became[len(became)-1]; last.id != "3" || last.state != app.OfferDeclined {
		t.Errorf("declined: %+v", became)
	}

	// One that waits is no part of a conversation, which is forgotten without it. Whoever
	// comes next in a team is not given it.
	pr = offer("4", agent.ToolProposeSimulated, agent.SimulatorProposal{Do: agent.SimStop, Device: "ups-01"})
	p.restart()
	if i := slices.IndexFunc(p.entries, func(e *chatEntry) bool { return e.proposal == pr }); i < 0 {
		t.Error("forgotten with the conversation")
	}
	p.leave()
	if last := became[len(became)-1]; len(p.entries) != 0 || last.id != "4" || last.state != app.OfferFailed {
		t.Errorf("left with %d, %+v", len(p.entries), became)
	}

	if err := s.u.takeOffer(app.Offered{ID: "5", Tool: agent.ToolProposeSimulated, Input: `{"do":"explode"}`}); !errors.Is(err, app.ErrOfferUnread) {
		t.Errorf("one that cannot be read: %v", err)
	}
	s.u.m.teamOf = func() app.TeamState {
		t := app.TeamState{Joined: true}
		t.Locked = true
		return t
	}
	if err := s.u.takeOffer(app.Offered{ID: "6", Tool: agent.ToolProposeSimulated, Input: `{"do":"stop","device":"ups-01"}`}); !errors.Is(err, app.ErrOfferLocked) {
		t.Errorf("over a window that is locked: %v", err)
	}
}
