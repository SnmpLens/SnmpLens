package mcpserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/timewatch"
)

// window opens the native window on the bench's directory: its supervision, and the
// simulated devices that run in it.
func (b *bench) window() (a *app.App, life *app.Lifecycle, stop func()) {
	b.t.Helper()
	o := files
	o.DataDir, o.Window = b.dir, "native"
	a, life = app.New(o)
	stop = sync.OnceFunc(life.Stop)
	b.t.Cleanup(stop)
	life.Start(b.t.Context(), app.NoDesktop{})
	eventually(b.t, "the supervision answers", func() bool { return b.call("sessions", nil, nil) == "" })
	return a, life, stop
}

func stopped(target string, minute int) events.Event {
	return events.Event{
		Ts: time.Date(2026, 12, 21, 10, minute, 0, 0, time.UTC).Format(time.RFC3339), Category: events.CategoryReachability,
		Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen, Source: target, TitleKey: "k",
		Summary: target + " stopped responding", CorrID: target, Params: map[string]any{"error": "request timeout"},
	}
}

func TestTheIncidentsAreThoseOfGrantedDevices(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		h, _, _ := b.supervise()
		testIncidents(t, b, func(e events.Event) { h.Engine().Journal(e) }, func(d incidents.Draft) (incidents.Incident, error) {
			d.Assignee = ""
			return h.Engine().IncidentOpen(d, "")
		}, "", "")
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		if err := s.book.Add("bob", password, accounts.Rights{Role: accounts.Operator}); err != nil {
			t.Fatal(err)
		}
		testIncidents(t, b, s.journal, s.OpenIncident, "you", "somebody else")
		if msg := b.call("alert_rules", nil, nil); msg == "" {
			t.Error("an operator's agent reads the alert rules")
		}
	})
}

// journal has an event written on the server.
func (s *together) journal(e events.Event) {
	s.t.Helper()
	db, err := s.place.Open(s.t.Context())
	if err != nil {
		s.t.Fatal(err)
	}
	defer db.Close()
	kept, err := storage.Open(db)
	if err != nil {
		s.t.Fatal(err)
	}
	defer kept.Close()
	if _, err := kept.InsertEvent(e, ""); err != nil {
		s.t.Fatal(err)
	}
}

func testIncidents(t *testing.T, b *bench, journal func(events.Event), open func(incidents.Draft) (incidents.Incident, error), you, other string) {
	core, linux, hidden := b.catalyst.Target(), b.linux.Target(), b.other.Target()
	number, id := map[string]int64{}, map[string]string{}
	for i, target := range []string{core, linux, hidden} {
		b.allow(true, target)
		journal(stopped(target, i))
		var j eventsOut
		eventually(t, "it is journalled", func() bool { b.must("events", nil, &j); return len(j.Events) == 1 })
		id[target] = j.Events[0].ID
		made, err := open(incidents.Draft{Title: "Stopped", Device: target, Severity: "major", Assignee: []string{"alice", "bob", "bob"}[i], Note: "the fan of " + target, Events: []string{id[target]}})
		if err != nil {
			t.Fatal(err)
		}
		number[target] = made.Number
	}
	b.allow(true, core, linux)

	var out incidentsOut
	b.must("incidents", nil, &out)
	if len(out.Incidents) != 2 || out.Incidents[0].Number != number[linux] || out.Incidents[0].Assigned != other || out.Incidents[1].Assigned != you || out.Counts["open"] != 2 {
		t.Fatalf("the incidents: %+v", out)
	}
	b.must("incidents", map[string]any{"limit": 1}, &out)
	if len(out.Incidents) != 1 || !out.More {
		t.Fatalf("a page of them: %+v", out)
	}
	b.must("incidents", map[string]any{"limit": 1, "after": out.Next}, &out)
	if len(out.Incidents) != 1 || out.More || out.Incidents[0].Number != number[core] {
		t.Errorf("the next: %+v", out)
	}
	b.must("incidents", map[string]any{"target": core, "search": "fan"}, &out)
	if len(out.Incidents) != 1 || out.Incidents[0].Number != number[core] {
		t.Errorf("of one device: %+v", out)
	}
	b.must("incidents", map[string]any{"status": "resolved"}, &out)
	if len(out.Incidents) != 0 {
		t.Errorf("none is resolved: %+v", out)
	}
	b.must("incidents", map[string]any{"number": number[linux]}, &out)
	if len(out.Incidents) != 1 || !slices.ContainsFunc(out.Lines, func(l incidentLine) bool { return l.Target == linux && l.Event != "" }) ||
		!slices.ContainsFunc(out.Lines, func(l incidentLine) bool { return strings.Contains(l.Text, "the fan of "+linux) }) {
		t.Errorf("one whole: %+v", out)
	}
	if body := b.text("incidents", map[string]any{"number": number[linux]}); strings.Contains(body, "bob") || strings.Contains(body, "alice") {
		t.Errorf("somebody's name: %s", body)
	}
	for _, n := range []int64{number[hidden], 999} {
		if msg := b.call("incidents", map[string]any{"number": n}, nil); !strings.Contains(msg, "no incident of the granted targets") {
			t.Errorf("#%d: %q", n, msg)
		}
	}
	if msg := b.call("incidents", map[string]any{"target": hidden}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("of a device that is not granted: %q", msg)
	}
	// An event says which it is in.
	var j eventsOut
	b.must("events", map[string]any{"target": core}, &j)
	if len(j.Events) != 1 || j.Events[0].Incident != number[core] {
		t.Errorf("its event: %+v", j)
	}
	b.allow(true)
	b.must("incidents", nil, &out)
	if len(out.Incidents) != 0 {
		t.Errorf("nothing granted: %+v", out)
	}
}

func TestWhatTheRulesMakeOfAnEvent(t *testing.T) {
	const secret = "https://hooks.example.net/T0/s3cr3t"
	check := func(t *testing.T, b *bench, sink func(notify.SinkConfig) (notify.SinkConfig, error), rule func(notify.Route) (notify.Route, error), journal func(events.Event)) {
		hook, err := sink(notify.SinkConfig{Name: "On call", Kind: "webhook", Webhook: notify.WebhookConfig{URL: secret}})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []notify.Route{
			{Name: "Traps", Priority: 1, Enabled: true, Match: notify.RouteMatch{Categories: []string{events.CategoryTrap}}, SinkIDs: []string{hook.ID}},
			{Name: "What stops", Priority: 2, Enabled: true, Match: notify.RouteMatch{MinSeverity: "major", Sources: []string{"10.99.0.0/16", "127.0.0.0/8"}}, SinkIDs: []string{hook.ID}, Pace: notify.Pace{EverySec: 600}},
		} {
			if _, err := rule(r); err != nil {
				t.Fatal(err)
			}
		}
		journal(stopped(b.catalyst.Target(), 0))
		journal(stopped(b.other.Target(), 1))
		var j eventsOut
		eventually(t, "it is journalled", func() bool { b.must("events", nil, &j); return len(j.Events) == 1 })

		var out alertRulesOut
		b.must("alert_rules", nil, &out)
		if len(out.Rules) != 2 || out.Rules[0].Takes != "trap" || !strings.Contains(out.Rules[1].Takes, "major and above") || !strings.Contains(out.Rules[1].Takes, "2 addresses") ||
			!strings.Contains(out.Rules[1].Pace, "10m") || !slices.Equal(out.Rules[1].To, []string{"On call"}) || out.Rules[0].Fate != "" {
			t.Errorf("the rules: %+v", out.Rules)
		}
		if len(out.Destinations) != 1 || out.Destinations[0].On || out.Destinations[0].Kind != "webhook" {
			t.Errorf("the destinations: %+v", out.Destinations)
		}
		b.must("alert_rules", map[string]any{"event": j.Events[0].ID}, &out)
		if out.Event == nil || out.Rules[0].Fate != notify.RuleMisses || out.Rules[0].Why != "category" || len(out.Sends) != 1 || out.Sends[0].To != "On call" || !strings.Contains(out.Sends[0].Not, "switched off") {
			t.Errorf("of an event: %+v", out)
		}
		body := b.text("alert_rules", map[string]any{"event": j.Events[0].ID})
		for _, no := range []string{"hooks.example", "10.99"} {
			if strings.Contains(body, no) {
				t.Errorf("it says %s: %s", no, body)
			}
		}
		if msg := b.call("alert_rules", map[string]any{"event": "nothing"}, nil); !strings.Contains(msg, "no event of the granted targets") {
			t.Errorf("an event that is not there: %q", msg)
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		h, _, _ := b.supervise()
		check(t, b, h.Engine().NotifySaveSink, h.Engine().NotifySaveRoute, func(e events.Event) { h.Engine().Journal(e) })
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Admin)
		check(t, b, func(c notify.SinkConfig) (notify.SinkConfig, error) { return s.SaveSink(notify.SinkConfig{}, c) },
			func(r notify.Route) (notify.Route, error) { return s.SaveRoute(notify.Route{}, r) }, s.journal)
	})
}

func TestTheModelsOfTheLibrary(t *testing.T) {
	b := newBench(t)
	b.window()
	var out modelsOut
	b.must("models", nil, &out)
	if out.Total < 5 || out.Models[0].File == "" || out.Models[0].Name == "" {
		t.Fatalf("the library: %+v", out)
	}
	// What the device says it is decides which are for it.
	b.must("models", map[string]any{"target": "core switch"}, &out)
	if out.Device == nil || out.Device.Vendor == "" || len(out.Models) == 0 {
		t.Fatalf("for the switch: %+v", out)
	}
	best := out.Models[0]
	b.must("models", map[string]any{"model": strings.ToUpper(best.Name)}, &out)
	if out.Preset == nil || out.Preset.Name != best.Name || out.Cost == nil || out.Cost.Objects == 0 {
		t.Fatalf("one whole: %+v", out)
	}
	// It is what preset_check takes.
	var checked presetCheckOut
	b.must("preset_check", map[string]any{"preset": out.Preset}, &checked)
	if len(checked.Problems) > 0 {
		t.Errorf("it does not pass: %+v", checked)
	}
	if msg := b.call("models", map[string]any{"model": "../../settings"}, nil); !strings.Contains(msg, "has no model") {
		t.Errorf("a file of elsewhere: %q", msg)
	}
	if msg := b.call("models", map[string]any{"target": b.other.Target()}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("a device that is not granted: %q", msg)
	}
}

const plansDocument = `{"p1":{"name":"New floor","view":{"spots":{}},"plan":{"made":1766912400000,"devices":[
 {"id":"a","target":%q,"notes":"mat"},
 {"id":"b","target":%q,"name":"Their server","address":"10.1.2.3"},
 {"id":"c","name":"Access 3","kind":"switch","address":"10.9.0.3","subnet":"10.9.0.0/24","vlan":"30","vendor":"Aruba","place":{"room":"B2","notes":"ring twice"}}],
 "cables":[{"id":"k","a":"a","aPort":"Gi0/3","b":"c","bPort":"49","media":"fibre","notes":"behind the door"}]}}}`

func TestThePlansOfANetwork(t *testing.T) {
	check := func(t *testing.T, b *bench, save func(key, value string) error) {
		var out plansOut
		b.must("plans", nil, &out)
		if len(out.Plans) != 0 {
			t.Fatalf("there is none: %+v", out)
		}
		core, hidden := b.catalyst.Target(), b.other.Target()
		if err := save(app.PlansKey, fmt.Sprintf(plansDocument, core, hidden)); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the plan is there", func() bool { b.must("plans", nil, &out); return len(out.Plans) == 1 })
		if p := out.Plans[0]; p.Name != "New floor" || p.Devices != 3 || p.Cables != 1 || p.ToBuy != 1 || p.Kinds["switch"] != 1 || len(out.Devices) != 0 {
			t.Errorf("the plans: %+v", out)
		}
		b.must("plans", map[string]any{"plan": "new FLOOR", "limit": 2}, &out)
		if len(out.Devices) != 2 || !out.More || len(out.Cables) != 1 {
			t.Fatalf("a page of it: %+v", out)
		}
		if d := out.Devices[0]; d.Target != core || d.Name != "Core switch" || !d.There {
			t.Errorf("a granted target: %+v", d)
		}
		if d := out.Devices[1]; d.Target != "" || d.Address != "" || d.Name != "Their server" || !d.There {
			t.Errorf("a target that is not granted: %+v", d)
		}
		if c := out.Cables[0]; c.A != "a" || c.B != "c" || c.APort != "Gi0/3" || c.There {
			t.Errorf("a cable: %+v", c)
		}
		b.must("plans", map[string]any{"plan": "p1", "after": out.Next}, &out)
		if len(out.Devices) != 1 || out.More || out.Devices[0].Name != "Access 3" || out.Devices[0].There || out.Devices[0].Room != "B2" || out.Devices[0].VLAN != "30" {
			t.Errorf("the rest: %+v", out)
		}
		body := b.text("plans", map[string]any{"plan": "p1"})
		for _, no := range []string{hidden, "ring twice", "behind the door", "10.1.2.3"} {
			if strings.Contains(body, no) {
				t.Errorf("it says %q: %s", no, body)
			}
		}
		if msg := b.call("plans", map[string]any{"plan": "Old floor"}, nil); !strings.Contains(msg, "no plan") {
			t.Errorf("one that is not there: %q", msg)
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		check(t, b, func(key, value string) error {
			return os.WriteFile(filepath.Join(b.dir, "state", key+".state"), []byte(value), 0o600)
		})
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		check(t, b, s.host.StateSave)
	})
}

// A plan of what the bench is, but for a cable drawn in another port, a switch nobody has
// plugged in and a target that was not granted.
const builtDocument = `{"p2":{"name":"Built","view":{"spots":{}},"plan":{"made":1766912400000,"devices":[
 {"id":"a","target":%q},
 {"id":"b","name":"Access 3","kind":"switch","address":"10.9.0.3"},
 {"id":"c","name":%q,"kind":"switch"},
 {"id":"d","target":%q,"name":"Their server"},
 {"id":"e"}],
 "cables":[{"id":"k","a":"a","aPort":"Gi0/99","b":"c"},{"id":"l","a":"b","b":"a"}]}}}`

func TestAPlanBesideTheNetwork(t *testing.T) {
	check := func(t *testing.T, b *bench, save func(key, value string) error) {
		var drawn topologyOut
		b.must("topology", nil, &drawn)
		near := ""
		for _, l := range drawn.Links {
			if l.From == "Core switch" && near == "" {
				near = l.To
			} else if l.To == "Core switch" && near == "" {
				near = l.From
			}
		}
		if near == "" {
			t.Fatalf("the switch names no neighbour: %+v", drawn)
		}
		if err := save(app.PlansKey, fmt.Sprintf(builtDocument, b.catalyst.Target(), near, b.other.Target())); err != nil {
			t.Fatal(err)
		}
		var out plansOut
		eventually(t, "the plan is there", func() bool { return b.call("plans", map[string]any{"plan": "Built"}, &out) == "" })
		if out.Built != nil || len(out.Devices) != 5 || out.Devices[1].Found != "" {
			t.Fatalf("without being asked to compare: %+v", out)
		}
		out = plansOut{}
		b.must("plans", map[string]any{"plan": "Built", "compare": true}, &out)
		n := out.Built
		if n == nil || n.Read == "" || n.There != 2 || n.Heard != 1 || n.Missing != 1 || n.Untold != 2 || n.AsDrawn != 0 || n.Otherwise != 1 || n.Unknown != 1 {
			t.Fatalf("in numbers: %+v", n)
		}
		found := map[string]string{}
		for _, d := range out.Devices {
			if d.Found != "" {
				found[d.ID] = d.Found
			}
		}
		if want := map[string]string{"b": "notFound", "c": "onlyNamed", "d": "notGranted", "e": "nothingToFindItBy"}; !maps.Equal(found, want) {
			t.Errorf("the devices: %v", found)
		}
		if len(out.Cables) != 2 || out.Cables[0].State != "otherPorts" || out.Cables[0].FoundAPort == "" || out.Cables[1].State != "unknown" || !slices.Equal(out.Cables[1].Mute, []string{"b"}) {
			t.Errorf("the cables: %+v", out.Cables)
		}
		// A page is of what is listed, and goes on from there.
		out = plansOut{}
		b.must("plans", map[string]any{"plan": "Built", "compare": true, "limit": 1, "after": "1"}, &out)
		if len(out.Devices) != 1 || out.Devices[0].ID != "b" || !out.More || out.Next != "2" {
			t.Errorf("a page: %+v", out)
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		check(t, b, func(key, value string) error {
			return os.WriteFile(filepath.Join(b.dir, "state", key+".state"), []byte(value), 0o600)
		})
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Operator)
		check(t, b, s.host.StateSave)
	})
}

func TestTheDevicesFoundAgainAndAgain(t *testing.T) {
	b := newBench(t)
	if msg := b.call("discoveries", nil, nil); !strings.Contains(msg, "Settings > Agent") {
		t.Errorf("without the network tests: %q", msg)
	}
	_, life, _ := b.window()
	for _, p := range []scanplan.Plan{
		{Name: "The lab", On: true, CIDR: "192.0.2.0/28", Profiles: []string{"", "p-ops1"}, Timeout: 1, When: scanplan.When{Day: 1, At: 90}, Group: "default"},
		{Name: "Elsewhere", On: true, CIDR: "198.51.100.0/28", Profiles: []string{""}, Timeout: 1, When: scanplan.When{Every: 6}, Group: "default"},
	} {
		if _, err := life.SaveRepeat(scanplan.Plan{}, p); err != nil {
			t.Fatal(err)
		}
	}
	b.list(true, "192.0.2.0/24")
	var out discoveriesOut
	// The window writes them a moment after it has them, and the agent reads the file.
	eventually(t, "both are there", func() bool {
		b.must("discoveries", nil, &out)
		return len(out.Scans) == 1 && strings.Contains(out.Note, "1 other")
	})
	if len(out.Scans) != 1 || out.Scans[0].Name != "The lab" || out.Scans[0].When != "every Monday at 01:30" || !slices.Equal(out.Scans[0].Identifiers, []string{"the default identifiers", "Operations"}) ||
		!strings.Contains(out.Note, "1 other") || strings.Contains(out.Note, "Elsewhere") {
		t.Errorf("the scans: %+v", out)
	}
}

// The scans of a server are its administrators', and so are their agents'.
func TestTheScansOfAServer(t *testing.T) {
	b, _ := newTeamBenchOf(t, accounts.Operator)
	b.list(true, "192.0.2.0/24")
	if msg := b.call("discoveries", nil, nil); msg == "" || strings.Contains(msg, "earlier version") {
		t.Errorf("an operator's agent: %q", msg)
	}
	b, s := newTeamBenchOf(t, accounts.Admin)
	b.list(true, "192.0.2.0/24")
	if _, err := s.SaveRepeat(scanplan.Plan{}, scanplan.Plan{Name: "The lab", On: true, CIDR: "192.0.2.0/28", Profiles: []string{""}, Timeout: 1, When: scanplan.When{Every: 6}, Group: "default"}); err != nil {
		t.Fatal(err)
	}
	var out discoveriesOut
	b.must("discoveries", nil, &out)
	if len(out.Scans) != 1 || out.Scans[0].Name != "The lab" {
		t.Errorf("an administrator's: %+v", out)
	}
}

func TestWhatIsWatchedOfTheTime(t *testing.T) {
	b := newBench(t)
	h, _, _ := b.supervise()
	in := map[string]any{"targets": []string{"Core switch"}}
	var out clocksOut
	b.must("clocks", in, &out)
	if out.Watch != nil {
		t.Fatalf("nothing is watched: %+v", out.Watch)
	}
	if err := h.Engine().SetTimeWatch(timewatch.Config{Servers: []string{"127.0.0.1"}, Every: 5 * time.Minute, Most: 2 * time.Second}); err != nil {
		t.Fatal(err)
	}
	b.must("clocks", in, &out)
	if w := out.Watch; w == nil || w.EverySecs != 300 || w.MostSecs != 2 || len(w.Servers) != 1 || w.Servers[0].Name != "127.0.0.1" || w.Servers[0].Is == "" {
		t.Errorf("the watch: %+v", out.Watch)
	}
}

func TestWhatIsInAlertNow(t *testing.T) {
	b := newBench(t)
	h, _, _ := b.supervise()
	most := 1.0
	const uptime = "1.3.6.1.2.1.1.3.0"
	draft := engine.SessionDraft{Name: "Up too long", OIDs: []string{uptime}, Targets: []string{b.catalyst.Target(), b.other.Target()}, IntervalMs: 1000, SnmpVersion: "v2c",
		Thresholds: map[string]*storage.Thresholds{uptime: {Max: &most, AlertEnabled: true}}, Conn: engine.MonitorConnection{Port: 161, TimeoutSec: 2, Community: community}}
	id, err := h.Engine().MonitorCreate(draft)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Engine().MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	var out sessionsOut
	eventually(t, "it is in alert", func() bool {
		b.must("sessions", map[string]any{"alerting": true}, &out)
		return len(out.Sessions) == 1 && len(out.Sessions[0].Alerts) > 0
	})
	alerts := out.Sessions[0].Alerts
	if len(alerts) != 1 || alerts[0].Target != b.catalyst.Target() || alerts[0].Is != "above" || !strings.Contains(alerts[0].Object, "sysUpTime") || alerts[0].Since == "" {
		t.Errorf("what is in alert, of the granted one alone: %+v", alerts)
	}
	b.must("sessions", nil, &out)
	if out.Total < 2 || out.Note != "" {
		t.Errorf("all of them: %+v", out)
	}
}

// An object that two modules define is named after one of them, and the other is said.
func TestWhichOtherModulesDefineAnObject(t *testing.T) {
	b := newBench(t)
	var out object
	b.must("mib_describe", map[string]any{"object": "ifInOctets"}, &out)
	if !slices.Contains(append(out.Also, out.Module), "RFC1213-MIB") || !slices.Contains(append(out.Also, out.Module), "IF-MIB") {
		t.Errorf("ifInOctets: %+v", out)
	}
	b.must("mib_describe", map[string]any{"object": "ifHCInOctets"}, &out)
	if len(out.Also) != 0 {
		t.Errorf("one alone defines it: %v", out.Also)
	}
}

// Working on a server, the window shows no simulated device, and its agent is told so.
func TestTheSimulatorIsNotAServers(t *testing.T) {
	b, _ := newTeamBench(t)
	if msg := b.call("simulator", nil, nil); !strings.Contains(msg, "not working on a server") {
		t.Errorf("on a server: %q", msg)
	}
}

func TestTheSimulatedDevicesAreRead(t *testing.T) {
	b := newBench(t)
	var out simulatorOut
	b.must("simulator", nil, &out)
	if out.Total != 0 {
		t.Fatalf("there is none: %+v", out)
	}
	b.must("simulator", map[string]any{"models": true, "search": "ups"}, &out)
	if len(out.Models) == 0 || !slices.ContainsFunc(out.Models, func(m simModel) bool { return m.ID == "apc-smart-ups" }) {
		t.Errorf("the models: %+v", out)
	}
	a, life, stop := b.window()
	made, err := a.SimulatorSaveDevice(simulator.Device{Name: "UPS of the lab", Model: "apc-smart-ups", Address: "127.0.0.1", Port: simtest.FreePort(t, "127.0.0.1"), Versions: []string{"v2c"}, Community: community})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SimulatorStartDevice(made.ID); err != nil {
		t.Fatal(err)
	}
	b.must("simulator", nil, &out)
	if len(out.Devices) != 1 || !out.Devices[0].Running || out.Devices[0].Name != "UPS of the lab" {
		t.Fatalf("the devices: %+v", out)
	}
	page, err := life.SimulatedPage(made.ID)
	if err != nil || len(page.Breakdowns) == 0 {
		t.Fatalf("%+v, %v", page, err)
	}
	if err := life.BreakSimulated(made.ID, page.Breakdowns[0].ID, 1); err != nil {
		t.Fatal(err)
	}
	b.must("simulator", map[string]any{"device": "ups of the LAB"}, &out)
	p := out.Page
	if p == nil || len(p.Controls) == 0 || len(p.Breakdowns) != len(page.Breakdowns) || len(p.Under) != 1 || p.Under[0].ID != page.Breakdowns[0].ID || len(p.Changes) == 0 || len(out.Devices[0].Broken) != 1 {
		t.Fatalf("one whole: %+v, %+v", out, p)
	}
	for _, c := range p.Controls {
		if c.Key == "" || c.Value == nil {
			t.Errorf("a control: %+v", c)
		}
	}
	// The file of its model, without what it is in other languages.
	b.must("simulator", map[string]any{"model": "apc-smart-ups"}, &out)
	if !strings.Contains(out.File, `"snmplens-simulator-model"`) || strings.Contains(out.File, "translations") || out.Note == "" {
		t.Errorf("its file: %s", out.File)
	}
	if msg := b.call("simulator", map[string]any{"model": "../../../etc/passwd"}, nil); !strings.Contains(msg, "no model") {
		t.Errorf("a file of elsewhere: %q", msg)
	}
	// A target says that it is one.
	target := app.SimulatedTargetOf(made)
	if _, err := life.AddSimulatedTarget(made.ID); err != nil {
		t.Fatal(err)
	}
	b.allow(true, b.catalyst.Target(), target)
	var list targetsOut
	// The window writes its settings a moment after it has them, and the agent reads the file.
	eventually(t, "it is a target", func() bool {
		b.must("targets", map[string]any{"search": target}, &list)
		return len(list.Targets) == 1
	})
	if list.Targets[0].Simulated != "running" {
		t.Errorf("as a target: %+v", list)
	}
	// How and when it came, and what it says it is once the person has tested it.
	today := time.Now().Format(time.DateOnly)
	if got := list.Targets[0]; got.Origin != "simulator" || got.Added != today || got.Kind != "" {
		t.Errorf("how it came: %+v", got)
	}
	said, _ := json.Marshal(map[string]app.TargetSaid{target: {At: time.Now(), Kind: "ups", Vendor: "American Power Conversion Corp.", Model: "Smart-UPS"}})
	if err := a.StateSave(app.TargetsSaidKey, string(said)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "found by its make", func() bool {
		b.must("targets", map[string]any{"search": "american power", "addedSince": today}, &list)
		return len(list.Targets) == 1 && list.Targets[0].Kind == "ups" && list.Targets[0].LastAnswer != ""
	})
	if b.must("targets", map[string]any{"addedSince": time.Now().AddDate(0, 0, 2).Format(time.DateOnly)}, &list); len(list.Targets) != 0 {
		t.Errorf("added since a day that is to come: %+v", list)
	}
	if msg := b.call("targets", map[string]any{"addedSince": "last week"}, nil); !strings.Contains(msg, "is a day") {
		t.Errorf("no day: %q", msg)
	}
	b.must("targets", map[string]any{"search": "core"}, &list)
	if len(list.Targets) != 1 || list.Targets[0].Simulated != "" {
		t.Errorf("one that is none: %+v", list)
	}
	stop()
	b.must("simulator", nil, &out)
	if len(out.Devices) != 1 || out.Devices[0].Running || !strings.Contains(out.Note, "not open") {
		t.Errorf("with no window: %+v", out)
	}
	if msg := b.call("simulator", map[string]any{"device": "UPS of the lab"}, nil); !strings.Contains(msg, "window is not open") {
		t.Errorf("its page with no window: %q", msg)
	}
}
