package server

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// Several people work on one incident: each sees what the others do, under their name, and
// nobody undoes it unawares.
func TestATeamWorksOnAnIncident(t *testing.T) {
	t.Parallel()
	dev := simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}, "bob": {Role: reader}, "eve": {Role: operator}, "root": {Role: admin},
		"mallory": {Role: operator, Disabled: true}})
	r.targets("public", dev.Target())
	alice, bob, eve, root := r.come("alice"), r.come("bob"), r.come("eve"), r.come("root")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// A SET the device refuses is journalled.
	refused := func() {
		t.Helper()
		var said team.DeviceAnswer
		must(alice.ask("DeviceSet", []any{team.DeviceQuestion{Target: dev.Target()}, team.DeviceWrite{Vars: []snmp.SetVar{{Oid: "1.3.6.1.2.1.1.5.0", Type: "string", Value: "x"}}}}, &said))
	}
	refused()
	var page events.Page
	must(bob.ask("EventsQuery", []any{events.Filter{Categories: []string{events.CategoryOperation}, Limit: 10}}, &page))

	draft := incidents.Draft{Title: "it refuses to be written to", Device: dev.Target(), Severity: "major", Events: []string{page.Items[0].ID}, Follows: true, Note: "seen"}
	if err := bob.ask("IncidentOpen", []any{draft, "bob"}); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader opens one: %v", err)
	}
	var i incidents.Incident
	must(alice.ask("IncidentOpen", []any{draft, "eve"}, &i)) // by her, whatever name she gives
	eventually(t, "bob is told", func() bool { return bob.hears("incidents:changed") })
	var d incidents.Detail
	must(bob.ask("IncidentRead", []any{i.Number}, &d))
	if d.OpenedBy != "alice" || d.Members[0].By != "alice" || d.Entries[1].By != "alice" || d.Events != 1 {
		t.Errorf("bob sees %+v", d)
	}
	must(bob.ask("EventsQuery", []any{events.Filter{Incident: i.Number}}, &page))
	if page.Total != 1 || page.Items[0].Incident != i.Number || page.Items[0].Acked || page.Items[0].TakenBy != "" {
		t.Errorf("the journal: %+v", page.Items)
	}

	// The next one comes in by itself.
	refused()
	eventually(t, "the next one is in it", func() bool {
		must(bob.ask("IncidentRead", []any{i.Number}, &d))
		return d.Events == 2 && d.Members[1].ByItself
	})

	// Who it may be given to: whoever may do something about it, and still comes in.
	var people []string
	must(eve.ask("People", nil, &people))
	if want := []string{"alice", "eve", "root"}; !slices.Equal(people, want) {
		t.Errorf("it may be given to %v", people)
	}
	give := func(who *caller, was, is string) error {
		return who.ask("IncidentChange", []any{i.Number, []incidents.Edit{{Field: incidents.DidAssignee, Was: was, Is: is}}, "", ""})
	}
	if err := give(alice, "", "bob"); engine.CodeOf(err) != engine.CodeOf(incidents.ErrNobody) {
		t.Errorf("given to a reader: %v", err)
	}
	must(give(alice, "", "eve"))
	if err := give(root, "", "root"); engine.CodeOf(err) != engine.ErrOvertaken.ErrorCode() {
		t.Errorf("taken from eve unawares: %v", err)
	}
	must(eve.ask("IncidentNote", []any{i.Number, "the community is read-only", ""}))
	must(eve.ask("IncidentChange", []any{i.Number, []incidents.Edit{{Field: incidents.DidStatus, Was: incidents.Open, Is: incidents.Resolved}}, "given another one", ""}))
	if err := eve.ask("IncidentDelete", []any{i.Number}); !errors.Is(err, team.NotYours) {
		t.Errorf("an operator deletes one: %v", err)
	}
	must(bob.ask("IncidentRead", []any{i.Number}, &d))
	if d.Assignee != "eve" || d.Status != incidents.Resolved || d.Resolution != "given another one" || d.Entries[len(d.Entries)-1].By != "eve" {
		t.Errorf("in the end: %+v", d)
	}
	must(root.ask("IncidentDelete", []any{i.Number}))
	if err := bob.ask("IncidentRead", []any{i.Number}); engine.CodeOf(err) != engine.ErrGone.ErrorCode() {
		t.Errorf("once deleted: %v", err)
	}

	// What was done is written down, by its title, and never what was written in it.
	var done []string
	for _, x := range written(t, r.record, func(d Done) bool { return strings.HasPrefix(d.What, "incident.") && d.Error == "" }) {
		done = append(done, x.Who+" "+x.What+" "+x.About)
	}
	slices.Reverse(done)
	const named = " #1 it refuses to be written to"
	if want := []string{"alice incident.open it refuses to be written to", "alice incident.change" + named + ": assignee",
		"eve incident.note" + named, "eve incident.change" + named + ": status", "root incident.delete" + named}; !slices.Equal(done, want) {
		t.Errorf("written down:\n%s", strings.Join(done, "\n"))
	}
}
