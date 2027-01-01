package server

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/layers"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// Somebody held to a group of targets is told nothing of the others, whatever they
// ask, and changes nothing of them.
func TestSomebodyHeldToAGroupSeesNothingElse(t *testing.T) {
	t.Parallel()
	paris, lyon := simtest.Start(t, simulator.Device{Name: "sim-paris"}), simtest.Start(t, simulator.Device{Name: "sim-lyon"})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}, "carol": {Role: admin},
		"dora": {Role: operator, Writes: true, Groups: []string{"g-lyon"}}})
	r.targets("public", paris.Target()+" # Paris core\n"+lyon.Target()+" # Lyon core")
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
		b.Groups = append(b.Groups, app.TargetGroup{ID: "g-paris", Name: "Paris"}, app.TargetGroup{ID: "g-lyon", Name: "Lyon"})
		b.Assignments = map[string]string{paris.Target(): "g-paris", lyon.Target(): "g-lyon"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	alice, dora := r.come("alice"), r.come("dora")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// What there is of each: a session, one of both, an event, an entry of the
	// history, a place on a map.
	const uptime, name = "1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.1.5.0"
	made := map[string]string{}
	for what, of := range map[string][]string{"paris": {paris.Target()}, "lyon": {lyon.Target()}, "both": {paris.Target(), lyon.Target()}} {
		var id string
		must(alice.ask("MonitorCreate", []any{engine.SessionDraft{Name: "session " + what, OIDs: []string{uptime}, Targets: of, IntervalMs: 1000}}, &id))
		must(alice.ask("MonitorStart", []any{id}))
		made[what] = id
		must(alice.ask("SaveHistoryEntry", []any{map[string]any{"id": what, "operation": "GET", "targets": of}}))
	}
	write := team.DeviceWrite{Vars: []snmp.SetVar{{Oid: name, Type: "string", Value: "x"}}}
	for _, d := range []*simtest.Device{paris, lyon} {
		must(alice.ask("DeviceSet", []any{team.DeviceQuestion{Target: d.Target()}, write}))
	}
	at := func(field string, more ...string) []team.Step {
		p := []team.Step{{Field: field}}
		for _, m := range more {
			if id, ok := strings.CutPrefix(m, "="); ok {
				p = append(p, team.Step{Element: id})
			} else {
				p = append(p, team.Step{Field: m})
			}
		}
		return p
	}
	text := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	must(alice.ask("TeamChange", []any{"snmplens_native_maps", []team.Edit{
		{Path: at("maps", "=1"), Value: text(map[string]any{"id": "1", "name": "everywhere",
			"others": map[string]any{"network": map[string]any{"spots": map[string]any{paris.Target(): map[string]any{"x": 1, "y": 1}, lyon.Target(): map[string]any{"x": 2, "y": 2}}}}})},
		{Path: at("maps", "=2"), Value: text(map[string]any{"id": "2", "name": "Paris alone", "devices": []string{paris.Target()}})},
		{Path: at("names", "10.1.0.0/16"), Value: text("the Paris network")},
	}}))
	// A plan of the two sites, and one of Paris alone.
	must(alice.ask("TeamChange", []any{"snmplens_native_plans", []team.Edit{
		{Path: at("p1"), Value: text(map[string]any{"id": "p1", "name": "next year", "plan": map[string]any{
			"devices": []any{map[string]any{"id": "a", "target": paris.Target()}, map[string]any{"id": "b", "name": "fw-lyon", "group": "g-lyon"},
				map[string]any{"id": "c", "name": "Paris to come", "group": "g-paris"}},
			"cables": []any{map[string]any{"id": "k", "a": "a", "b": "b", "notes": "to Paris"}}}})},
		{Path: at("p2"), Value: text(map[string]any{"id": "p2", "name": "Paris alone", "plan": map[string]any{"devices": []any{map[string]any{"id": "a", "target": paris.Target()}}}})},
	}}))
	// A cable of each.
	of := func(address string) string { return address + "|gi1/0/1" }
	must(alice.ask("TeamChange", []any{"snmplens_native_cables", []team.Edit{
		{Path: at(of(paris.Target())), Value: text(map[string]any{"type": "OM4", "id": "PARIS-1"})},
		{Path: at(of(lyon.Target())), Value: text(map[string]any{"type": "OS2", "id": "LYON-1"})},
	}}))

	// All that she is told, in one text.
	var told strings.Builder
	ask := func(method string, params []any, out any) {
		t.Helper()
		if err := dora.ask(method, params, out); err != nil {
			t.Errorf("%s: %v", method, err)
		}
		raw, _ := json.Marshal(out)
		told.WriteString(method + " " + string(raw) + "\n")
	}
	var docs team.Documents
	ask("TeamDocuments", nil, &docs)
	if plans := docs.Docs["snmplens_native_plans"]; !strings.Contains(plans, "fw-lyon") || strings.Contains(plans, "p2") {
		t.Errorf("the plans she sees: %s", plans)
	}
	if cables := docs.Docs["snmplens_native_cables"]; !strings.Contains(cables, "LYON-1") || strings.Contains(cables, "PARIS-1") {
		t.Errorf("the cables she sees: %s", cables)
	}
	var sessions []storage.Session
	ask("MonitorLoadSessions", nil, &sessions)
	if len(sessions) != 1 || sessions[0].ID != made["lyon"] {
		t.Errorf("the sessions she sees: %+v", sessions)
	}
	var running []string
	ask("MonitorRunning", nil, &running)
	if !slices.Equal(running, []string{made["lyon"]}) {
		t.Errorf("running: %v", running)
	}
	var page events.Page
	ask("EventsQuery", []any{events.Filter{Limit: 100}}, &page)
	if len(page.Items) != 1 || page.Items[0].Source != lyon.Target() || page.Total != 1 {
		t.Errorf("the events she sees: %+v", page)
	}
	var counts events.Counts
	ask("EventsCounts", nil, &counts)
	if counts.Unacked != 1 {
		t.Errorf("the events there are for her: %+v", counts)
	}
	var history []map[string]any
	if ask("RecentHistory", []any{10}, &history); len(history) != 1 || history[0]["id"] != "alice/lyon" {
		t.Errorf("the history she sees: %v", history)
	}
	// An incident of her device, one of another's, and one that is of both.
	var journal events.Page
	must(alice.ask("EventsQuery", []any{events.Filter{Categories: []string{events.CategoryOperation}, Limit: 100}}, &journal))
	about := func(address string) string {
		return journal.Items[slices.IndexFunc(journal.Items, func(e events.Event) bool { return e.Source == address })].ID
	}
	var hers, others, both incidents.Incident
	must(alice.ask("IncidentOpen", []any{incidents.Draft{Title: "the Lyon one", Device: lyon.Target()}, ""}, &hers))
	must(alice.ask("IncidentOpen", []any{incidents.Draft{Title: "in Paris", Events: []string{about(paris.Target())}}, ""}, &others))
	must(alice.ask("IncidentOpen", []any{incidents.Draft{Title: "Paris and the other", Device: lyon.Target()}, ""}, &both))
	must(alice.ask("IncidentJoin", []any{both.Number, []string{about(paris.Target())}, ""}, new(int)))
	var some incidents.Page
	ask("IncidentsQuery", []any{incidents.Filter{}}, &some)
	if len(some.Items) != 1 || some.Items[0].Number != hers.Number || some.Counts[incidents.Open] != 1 {
		t.Errorf("the incidents she sees: %+v", some)
	}
	// Whatever she says of herself.
	ask("IncidentsQuery", []any{incidents.Filter{Within: true, Sources: []string{paris.Target(), lyon.Target()}}}, &some)
	if len(some.Items) != 1 {
		t.Errorf("the incidents she sees by asking for more: %+v", some)
	}
	var detail incidents.Detail
	ask("IncidentRead", []any{hers.Number}, &detail)
	// A maintenance of her device, one of another's, and one of both.
	planned := func(reason string, devices ...string) maintenance.Window {
		w := maintenance.Window{Reason: reason, Start: time.Now(), End: time.Now().Add(time.Hour)}
		for _, d := range devices {
			w.Devices = append(w.Devices, maintenance.Device{Address: d})
		}
		return w
	}
	work := map[string]maintenance.Window{}
	for reason, devices := range map[string][]string{"lyon": {lyon.Target()}, "elsewhere": {paris.Target()}, "both": {lyon.Target(), paris.Target()}} {
		var w maintenance.Window
		must(alice.ask("MaintenanceSave", []any{planned(reason, devices...), ""}, &w))
		work[reason] = w
	}
	for _, f := range []maintenance.Filter{{}, {Devices: []string{paris.Target(), lyon.Target()}}} {
		var page maintenance.Page
		ask("MaintenanceQuery", []any{f}, &page)
		if len(page.Now) != 2 || len(page.Windows) != 2 || slices.ContainsFunc(page.Now, func(r maintenance.Run) bool {
			return len(r.Devices) != 1 || (r.Others == 1) != (r.Reason == "both")
		}) {
			t.Errorf("the maintenances she sees: %+v", page)
		}
	}
	for _, targets := range [][]string{nil, {paris.Target(), lyon.Target()}, {paris.Target()}} {
		var a availability.Answer
		ask("MonitorAvailability", []any{availability.Query{Edges: []int64{time.Now().Add(-time.Hour).UnixMilli(), time.Now().UnixMilli()}, Targets: targets, Listed: true}}, &a)
		if want := len(targets) != 1; want != (len(a.Devices) == 1 && a.Devices[0].Target == lyon.Target()) || len(a.Devices) > 1 {
			t.Errorf("how available %v were, she is told %+v", targets, a)
		}
	}
	var alerts []storage.SourceAlerts
	ask("OpenAlerts", []any{[]string{paris.Target(), lyon.Target(), "127.0.0.1"}}, &alerts)
	var round app.MapReading
	ask("TeamMap", []any{app.MapRound{Devices: []string{paris.Target(), lyon.Target()}, Links: true, Hops: app.EveryHop}}, &round)
	if round.Answers[paris.Target()] != team.NotListed.Text || round.Answers[lyon.Target()] != "" {
		t.Errorf("a map: %+v", round.Answers)
	}
	round.Answers = nil
	// Both are of one network, and what stops with hers is told of hers alone.
	var stops app.Outage
	ask("TeamOutage", []any{[]string{lyon.Target()}}, &stops)
	if !stops.Mapped || len(stops.Stopped) != 1 {
		t.Errorf("what stops with hers: %+v", stops)
	}
	if err := dora.ask("TeamOutage", []any{[]string{lyon.Target(), paris.Target()}}); !errors.Is(err, team.NotYours) {
		t.Errorf("what stops with another's: %v", err)
	}
	if err := dora.Call(t.Context(), func(raw json.RawMessage) { told.WriteString("TeamLayers " + string(raw) + "\n") }, "TeamLayers", []any{app.LayerRound{Ask: map[string][]string{paris.Target(): {layers.VPN}, lyon.Target(): {layers.VPN, layers.Served}}}}); err != nil {
		t.Error(err)
	}
	if err := dora.Call(t.Context(), func(raw json.RawMessage) { told.WriteString("TeamReadings " + string(raw) + "\n") }, "TeamReadings", []any{100, []string{made["paris"], made["lyon"], made["both"]}}); err != nil {
		t.Error(err)
	}
	for line := range strings.Lines(told.String()) {
		if strings.HasPrefix(line, "TeamMap ") || strings.HasPrefix(line, "TeamLayers ") && strings.Contains(line, team.NotListed.Text) {
			continue // it says that this one is not hers, which she named
		}
		for _, never := range []string{paris.Target(), made["paris"], made["both"], "Paris", "g-paris", "10.1.0.0"} {
			if strings.Contains(line, never) {
				t.Errorf("she is told %q: %s", never, line)
			}
		}
	}

	// What she asks of the others, by their names.
	var all events.Page
	must(alice.ask("EventsQuery", []any{events.Filter{Limit: 100}}, &all))
	theirs := all.Items[slices.IndexFunc(all.Items, func(e events.Event) bool { return e.Source == paris.Target() })].ID
	where := team.DeviceQuestion{Target: paris.Target()}
	for method, params := range map[string][]any{
		"MonitorLoadHistoricalData": {made["both"], "", ""}, "MonitorGetStats": {made["paris"]},
		"MonitorLoadBuckets": {made["paris"], "", "", 60}, "MonitorLoadSeries": {made["both"], []string{uptime}, "", "", 60},
		"MonitorLoadStates": {made["paris"], []string{uptime}, "", "", 60, true}, "EventsPayload": {theirs},
		"MonitorStart": {made["both"]}, "MonitorStop": {made["paris"]}, "MonitorSetBoard": {made["paris"], engine.Board{}},
		"MonitorSetLimits": {made["paris"], map[string]*storage.Thresholds{uptime: {}}}, "MonitorForget": {made["both"], []string{uptime}},
		"MonitorCreate":              {engine.SessionDraft{Name: "x", OIDs: []string{uptime}, Targets: []string{paris.Target()}, IntervalMs: 1000}},
		"MonitorCreatePresetSession": {engine.SessionDraft{Name: "x", OIDs: []string{uptime}, Targets: []string{lyon.Target(), paris.Target()}, IntervalMs: 1000}},
		"DeviceMany":                 {where, []string{name}}, "DeviceRecord": {where, []string{"1.3"}}, "DeviceSet": {where, write},
		"IncidentRead": {both.Number}, "IncidentNote": {others.Number, "hers", ""}, "IncidentJoin": {hers.Number, []string{theirs}, ""},
		"IncidentOpen":    {incidents.Draft{Title: "x", Events: []string{theirs}}, ""},
		"IncidentLeave":   {both.Number, []string{theirs}, ""},
		"IncidentChange":  {hers.Number, []incidents.Edit{{Field: incidents.DidDevice, Was: lyon.Target(), Is: paris.Target()}}, "", ""},
		"MaintenanceSave": {planned("hers", lyon.Target(), paris.Target()), ""}, "MaintenanceEnd": {work["both"].Number, ""},
		"MaintenanceExtend":  {work["both"].Number, time.Now().Add(3 * time.Hour), ""},
		"DeleteHistoryEntry": {"alice/lyon"}, "DeleteHistoryEntries": {[]string{"dora/mine", "alice/paris"}},
	} {
		if err := dora.ask(method, params); !errors.Is(err, team.NotYours) && !errors.Is(err, team.NotListed) {
			t.Errorf("%s of another's: %v", method, err)
		}
	}
	for what, change := range map[string][]any{
		"another's name":     {"settings", []team.Edit{{Path: at("targets", "="+paris.Target()), Value: text(paris.Target() + " # hers")}}},
		"another's place":    {"settings", []team.Edit{{Path: at("targetLocations", paris.Target()), Value: text(map[string]any{"site": "hers"})}}},
		"another's date":     {"settings", []team.Edit{{Path: at("targetSince", paris.Target()), Value: text("{}")}}},
		"another's asset":    {"settings", []team.Edit{{Path: at("targetAssets", paris.Target()), Value: text("hers")}}},
		"another's group":    {"settings", []team.Edit{{Path: at("targetGroupAssignments", paris.Target()), Value: text("g-lyon")}}},
		"her own to another": {"settings", []team.Edit{{Path: at("targetGroupAssignments", lyon.Target()), Value: text("g-paris")}}},
		"a group":            {"settings", []team.Edit{{Path: at("targetGroups", "=g-lyon"), Value: text(map[string]any{"id": "g-lyon", "name": "hers"})}}},
		"the maps":           {"snmplens_native_maps", []team.Edit{{Path: at("maps", "=1")}}},
		"a plan":             {"snmplens_native_plans", []team.Edit{{Path: at("p1", "plan", "devices", "=b", "name"), Value: text("hers")}}},
		"another's cable":    {"snmplens_native_cables", []team.Edit{{Path: at(of(paris.Target()), "id"), Value: text("hers")}}},
		"every cable":        {"snmplens_native_cables", []team.Edit{{Value: text(map[string]any{})}}},
	} {
		if err := dora.ask("TeamChange", change); !errors.Is(err, team.NotYours) {
			t.Errorf("she changes %s: %v", what, err)
		}
	}

	// What is hers she does, and it stops there.
	must(dora.ask("TeamChange", []any{"settings", []team.Edit{{Path: at("targets", "="+lyon.Target()), Value: text(lyon.Target() + " # the Lyon core")}}}))
	must(dora.ask("TeamChange", []any{"snmplens_native_cables", []team.Edit{{Path: at(of(lyon.Target()), "id"), Value: text("LYON-2")}}}))
	must(dora.ask("EventsAckAll", []any{events.Filter{}}))
	must(dora.ask("MaintenanceEnd", []any{work["lyon"].Number, ""}))
	must(dora.ask("EventsTake", []any{events.Filter{IDs: []string{theirs}}, "dora"}))
	must(alice.ask("EventsQuery", []any{events.Filter{Categories: []string{events.CategoryOperation}, Limit: 100}}, &all))
	for _, e := range all.Items {
		if hers := e.Source == lyon.Target(); e.Acked != hers || hers && e.AckedBy != "dora" || e.TakenBy != "" {
			t.Errorf("after what she did: %+v", e)
		}
	}
	var said team.DeviceAnswer
	if must(dora.ask("DeviceSet", []any{team.DeviceQuestion{Target: lyon.Target()}, write}, &said)); said.Error == "" {
		t.Error("the device let itself be written to")
	}
	eventually(t, "she hears of her device", func() bool { return dora.hears("event:new") })

	// What the others change, she hears of when it is of hers.
	must(alice.ask("TeamChange", []any{"settings", []team.Edit{{Path: at("targets", "="+paris.Target()), Value: text(paris.Target() + " # somewhere else")}}}))
	must(alice.ask("TeamChange", []any{"settings", []team.Edit{{Path: at("targets", "="+lyon.Target()), Value: text(lyon.Target() + " # by alice")}}}))
	eventually(t, "she hears of the name alice gave", func() bool { return dora.hears("by alice") })
	eventually(t, "she has a sample of her session", func() bool { return dora.hears("monitor:samples") })
	dora.mu.Lock()
	defer dora.mu.Unlock()
	for _, h := range dora.heard {
		for _, never := range []string{paris.Target(), made["paris"], made["both"], "somewhere else"} {
			if strings.Contains(h, never) {
				t.Errorf("she hears %q: %s", never, h)
			}
		}
	}
}
