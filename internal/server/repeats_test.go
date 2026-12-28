package server

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// A discovery is repeated by the server, from its own network and with what it keeps, for
// its administrators: what one of them has it do, another sees and may end, and who did
// what is written down without any of the identifiers.
func TestTheServerRepeatsADiscovery(t *testing.T) {
	t.Parallel()
	const secret = "not-for-anybody"
	dev := simtest.Start(t, simulator.Device{Name: "sim-new", Community: secret})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: admin}, "bob": {Role: admin}, "carol": {Role: operator}, "dora": {Role: reader}})
	r.targets(secret, "127.0.0.2 # elsewhere")
	was := r.life.GeneralSettings()
	is := was
	is.Port = dev.Port
	if err := r.life.SaveGeneralSettings(was, is); err != nil {
		t.Fatal(err)
	}

	alice, bob := r.window("alice", nil), r.window("bob", nil)
	kept, err := alice.SaveRepeat(scanplan.Plan{}, scanplan.Plan{Name: "This one", On: true, CIDR: "127.0.0.1/32", Profiles: []string{""}, Timeout: 1,
		When: scanplan.When{Every: 12}, Group: "default"})
	if err != nil || kept.ID == "" {
		t.Fatalf("%+v, %v", kept, err)
	}
	if err := alice.RunRepeat(kept.ID); err != nil {
		t.Fatal(err)
	}
	var now app.Repeats
	// Not at the first device it has: how it ended is kept, and said in the journal, after that.
	eventually(t, "the other administrator sees what it found, once it has ended", func() bool {
		now, err = bob.Repeats(t.Context(), 0)
		return err == nil && now.Going == nil && len(now.Plans[0].Runs) == 1
	})
	if len(now.Found) != 1 {
		t.Fatalf("found: %+v, by %+v", now.Found, now.Plans[0])
	}
	if f := now.Found[0]; f.Address != "127.0.0.1" || f.Name != "sim-new" || f.Plan != kept.ID || now.Plans[0].Runs[0].How != scanplan.Done || now.Zone == "" {
		t.Errorf("%+v of %+v", f, now.Plans[0])
	}
	if text, _ := json.Marshal(now); strings.Contains(string(text), secret) {
		t.Errorf("a community is told: %s", text)
	}

	// One changes the hour and another the name: both are kept.
	hour, name := now.Plans[0].Plan, now.Plans[0].Plan
	hour.When, name.Name = scanplan.When{Day: 2, At: 90}, "The server"
	if _, err := alice.SaveRepeat(kept, hour); err != nil {
		t.Fatal(err)
	}
	if both, err := bob.SaveRepeat(kept, name); err != nil || both.When != hour.When || both.Name != "The server" {
		t.Errorf("%+v, %v", both, err)
	}
	if err := bob.IgnoreFound([]scanplan.Key{now.Found[0].Key()}, true); err != nil {
		t.Fatal(err)
	}
	if now, err := alice.Repeats(t.Context(), now.Rev); err != nil || len(now.Found) != 1 || !now.Found[0].Ignored {
		t.Errorf("%+v, %v", now.Found, err)
	}

	for _, who := range []string{"carol", "dora"} {
		for method, params := range map[string][]any{
			"TeamRepeats": {0}, "TeamChangeRepeat": {"", []team.Edit{}}, "TeamRemoveRepeat": {kept.ID}, "TeamRunRepeat": {kept.ID},
			"TeamStopRepeat": {kept.ID}, "TeamIgnoreFound": {[]scanplan.Key{}, true},
		} {
			if err := r.come(who).ask(method, params); !errors.Is(err, team.NotYours) {
				t.Errorf("%s: %s: %v", who, method, err)
			}
		}
	}
	// Everybody is told of the new device by the journal, as they are of the rest.
	if page, err := r.window("dora", nil).EventsQuery(events.Filter{Search: "sim-new"}); err != nil || len(page.Items) != 1 || page.Items[0].Kind != events.KindSystemScanFound {
		t.Errorf("%+v, %v", page.Items, err)
	}
	if err := bob.RemoveRepeat(kept.ID); err != nil {
		t.Fatal(err)
	}

	var did []string
	for _, d := range written(t, r.record, func(d Done) bool { return strings.HasPrefix(d.What, "scan.") && d.Error == "" }) {
		if text, _ := json.Marshal(d); strings.Contains(string(text), secret) {
			t.Errorf("a community is written down: %s", text)
		}
		did = append(did, d.Who+" "+d.What+" "+d.About)
	}
	slices.Reverse(did)
	if want := []string{"alice scan.save This one", "alice scan.start This one", "alice scan.save This one", "bob scan.save This one",
		"bob scan.ignore 127.0.0.1", "bob scan.delete The server"}; !slices.Equal(did, want) {
		t.Errorf("written: %q, not %q", did, want)
	}
}
