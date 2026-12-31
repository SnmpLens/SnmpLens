package server

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/engine"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// A maintenance is the whole team's: who may plan one, who only sees it, and nothing leaves
// for anybody meanwhile.
func TestATeamPlansAMaintenance(t *testing.T) {
	t.Parallel()
	dev := simtest.Start(t, simulator.Device{})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator, Writes: true}, "eve": {Role: operator}, "bob": {Role: reader}, "root": {Role: admin}})
	r.targets("public", dev.Target())
	alice, eve, bob, root := r.come("alice"), r.come("eve"), r.come("bob"), r.come("root")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var sink notify.SinkConfig
	must(root.ask("TeamChangeSink", []any{"", changed(t, notify.SinkConfig{}, notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true, Webhook: notify.WebhookConfig{URL: "http://127.0.0.1:9/x"}}), ""}, &sink))
	must(root.ask("TeamChangeRoute", []any{"", changed(t, notify.Route{}, notify.Route{Name: "all", Enabled: true, SinkIDs: []string{sink.ID}, Match: notify.RouteMatch{Categories: []string{events.CategoryOperation}}})}, new(notify.Route)))

	w := maintenance.Window{Reason: "new firmware", Devices: []maintenance.Device{{Address: dev.Target(), Name: "whatever she says"}}, Start: time.Now(), End: time.Now().Add(time.Hour)}
	if err := bob.ask("MaintenanceSave", []any{w, ""}); !errors.Is(err, team.NotYours) {
		t.Errorf("a reader plans one: %v", err)
	}
	other := w
	other.Devices = []maintenance.Device{{Address: "10.9.9.9"}}
	if err := eve.ask("MaintenanceSave", []any{other, ""}); !errors.Is(err, team.NotListed) {
		t.Errorf("of what is no target: %v", err)
	}
	must(eve.ask("MaintenanceSave", []any{w, "alice"}, &w))
	eventually(t, "bob is told", func() bool { return bob.hears("maintenance:changed") })

	var said team.DeviceAnswer // which the device refuses, and that is journalled
	must(alice.ask("DeviceSet", []any{team.DeviceQuestion{Target: dev.Target()}, team.DeviceWrite{Vars: []snmp.SetVar{{Oid: "1.3.6.1.2.1.1.5.0", Type: "string", Value: "x"}}}}, &said))
	var page maintenance.Page
	eventually(t, "it is counted", func() bool {
		must(bob.ask("MaintenanceQuery", []any{maintenance.Filter{}}, &page))
		return len(page.Now) == 1 && page.Now[0].Held == 1
	})
	if run := page.Now[0]; run.By != "eve" || run.Devices[0].Name == "whatever she says" || len(run.Devices[0].Senders) != 1 {
		t.Errorf("bob sees %+v", run)
	}
	var journal events.Page
	must(bob.ask("EventsQuery", []any{events.Filter{Maintenance: w.Number}}, &journal))
	if journal.Total != 1 || !journal.Items[0].Withheld {
		t.Errorf("the journal: %+v", journal.Items)
	}
	var log []storage.Delivery
	if must(root.ask("NotifyListDeliveries", []any{"", 10}, &log)); len(log) != 0 {
		t.Errorf("sent: %+v", log)
	}

	must(alice.ask("MaintenanceExtend", []any{w.Number, time.Now().Add(2 * time.Hour), ""}))
	for _, c := range []*caller{eve, root} {
		if err := c.ask("MaintenanceDelete", []any{w.Number}); (c == eve) != errors.Is(err, team.NotYours) || err == nil {
			t.Errorf("one in progress is deleted: %v", err)
		}
	}
	stale := w
	w.Reason = "newer firmware"
	must(alice.ask("MaintenanceSave", []any{w, ""}, &w))
	if err := eve.ask("MaintenanceSave", []any{stale, ""}); engine.CodeOf(err) != engine.ErrOvertaken.ErrorCode() {
		t.Errorf("changed unawares: %v", err)
	}
	must(eve.ask("MaintenanceEnd", []any{w.Number, "root"}))
	must(bob.ask("MaintenanceQuery", []any{maintenance.Filter{}}, &page))
	if len(page.Now) != 0 || len(page.Past) != 1 || page.Past[0].MovedBy != "eve" || page.Past[0].Reason != "newer firmware" {
		t.Errorf("in the end: %+v", page)
	}

	var done []string
	for _, x := range written(t, r.record, func(d Done) bool { return strings.HasPrefix(d.What, "maintenance.") && d.Error == "" }) {
		done = append(done, x.Who+" "+x.What+" "+strings.SplitN(x.About, ":", 2)[0])
	}
	slices.Reverse(done)
	if want := []string{"eve maintenance.save new firmware", "alice maintenance.extend new firmware", "alice maintenance.save newer firmware", "eve maintenance.end newer firmware"}; !slices.Equal(done, want) {
		t.Errorf("written down:\n%s", strings.Join(done, "\n"))
	}
}
