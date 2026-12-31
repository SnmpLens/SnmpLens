package mcpserver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/agent"
	"SnmpLens/internal/app"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// What is planned is read of the granted devices, an alert that was not sent says so, and what
// an agent proposes is planned by the window when the person agrees.
func TestMaintenancesAreReadAndProposed(t *testing.T) {
	check := func(t *testing.T, b *bench, life *app.Lifecycle) {
		core, hidden := b.catalyst.Target(), b.other.Target()
		sink, err := life.SaveSink(notify.SinkConfig{}, notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true, Webhook: notify.WebhookConfig{URL: "http://127.0.0.1:9/x"}})
		if err == nil {
			_, err = life.SaveRoute(notify.Route{}, notify.Route{Name: "all", Enabled: true, SinkIDs: []string{sink.ID}})
		}
		if err != nil {
			t.Fatal(err)
		}
		b.allow(true, core)
		var out maintenancesOut
		b.must("maintenances", nil, &out)
		if len(out.Going)+len(out.Planned)+len(out.Over) != 0 || out.Zone != maintenance.LocalZone() || out.Now == "" {
			t.Fatalf("with none: %+v", out)
		}

		for why, in := range map[string]map[string]any{
			"needs a reason":             {"devices": []string{core}, "for": "1h"},
			"say when it ends":           {"devices": []string{core}, "reason": "x"},
			"not both":                   {"devices": []string{core}, "reason": "x", "for": "1h", "until": "2031-01-01T10:00"},
			"not one the person granted": {"devices": []string{hidden}, "reason": "x", "for": "1h"},
			"begin in the past":          {"devices": []string{core}, "reason": "x", "from": "2020-01-01T10:00", "for": "1h"},
			"is no time":                 {"devices": []string{core}, "reason": "x", "until": "tonight"},
			"is no day":                  {"devices": []string{core}, "reason": "x", "for": "1h", "repeats": "weekly", "days": []string{"monday"}},
			"at most 31 days":            {"devices": []string{core}, "reason": "x", "for": "800h"},
			"no maintenance of":          {"number": 40},
		} {
			b.refused("maintenance_propose", why, in)
		}
		in := map[string]any{"devices": []string{"core switch"}, "reason": "New firmware", "for": "2h"}
		var offer maintenanceOffer
		b.must("maintenance_propose", in, &offer)
		if offer.Reason != "New firmware" || !slices.Equal(offer.Targets, []string{core}) || offer.From != "" || offer.Until == "" || offer.Note != proposedHere {
			t.Errorf("what is proposed: %+v", offer)
		}
		if b.must("maintenances", nil, &out); len(out.Going) != 0 {
			t.Fatal("it was planned with nobody's yes")
		}
		plan, err := life.PlanMaintenance(as[agent.MaintenanceProposal](t, in))
		if err != nil || !plan.Now || plan.Window.Devices[0].Name != "Core switch" {
			t.Fatalf("in the window: %+v, %v", plan, err)
		}
		number, err := life.KeepMaintenance(as[agent.MaintenanceProposal](t, in))
		if err != nil || number == 0 {
			t.Fatal(number, err)
		}
		out = maintenancesOut{}
		b.must("maintenances", nil, &out)
		if len(out.Going) != 1 || out.Going[0].Number != number || len(out.Planned) != 0 || out.Going[0].Others != 0 {
			t.Fatalf("in progress: %+v", out)
		}

		// An alert of that device is not sent, and is still wrong.
		most := 1.0
		const uptime = "1.3.6.1.2.1.1.3.0"
		if _, err := life.StartPolling(app.PollForm{Name: "Up too long", OIDs: []string{uptime}, Targets: []string{core}, IntervalMs: 1000,
			Thresholds: map[string]*storage.Thresholds{uptime: {Max: &most, AlertEnabled: true}}}); err != nil {
			t.Fatal(err)
		}
		var j eventsOut
		eventually(t, "it is known as not sent", func() bool { b.must("events", nil, &j); return len(j.Events) == 1 && j.Events[0].NotSent })
		out = maintenancesOut{}
		b.must("maintenances", map[string]any{"number": number}, &out)
		if len(out.Going) != 1 || out.Going[0].NotSent != 1 || len(out.Going[0].Standing) != 1 || !strings.Contains(out.Going[0].Standing[0], "sysUpTime") {
			t.Errorf("what stands: %+v", out)
		}
		var list targetsOut
		b.must("targets", nil, &list)
		if len(list.Targets) != 1 || !strings.Contains(list.Targets[0].Maintenance, "New firmware") {
			t.Errorf("among the targets: %+v", list)
		}
		var wrong problemsOut
		b.must("problems", map[string]any{"about": []string{"alerts"}}, &wrong)
		if len(wrong.Problems) == 0 || !strings.Contains(wrong.Problems[0].Maintenance, "New firmware") {
			t.Errorf("among the problems: %+v", wrong)
		}

		// Longer by an hour, then over.
		until := out.Going[0].Until
		in = map[string]any{"number": number, "for": "1h"}
		b.must("maintenance_propose", in, &offer)
		if _, err := life.KeepMaintenance(as[agent.MaintenanceProposal](t, in)); err != nil {
			t.Fatal(err)
		}
		out = maintenancesOut{}
		b.must("maintenances", nil, &out)
		was, _ := time.Parse(time.RFC3339, until)
		if len(out.Going) != 1 || out.Going[0].Until != stamp(was.Add(time.Hour)) || !out.Going[0].Changed {
			t.Errorf("longer: %+v, it was %s", out.Going, until)
		}
		if _, err := life.KeepMaintenance(agent.MaintenanceProposal{Number: number}); err != nil {
			t.Fatal(err)
		}
		out = maintenancesOut{}
		b.must("maintenances", map[string]any{"target": core}, &out)
		if len(out.Going) != 0 || len(out.Over) != 1 || len(out.Over[0].Standing) != 1 {
			t.Errorf("over: %+v", out)
		}
		b.refused("maintenance_propose", "no maintenance of", map[string]any{"number": number})

		// One that comes again; and with the device taken back, none of it is known.
		if _, err := life.KeepMaintenance(agent.MaintenanceProposal{Devices: []string{core}, Reason: "Backup", From: "2031-01-15T23:00", For: "3h", Repeats: "weekly", Days: []string{"wed", "sat"}}); err != nil {
			t.Fatal(err)
		}
		out = maintenancesOut{}
		b.must("maintenances", nil, &out)
		if len(out.Planned) != 1 || !slices.Equal(out.Planned[0].Days, []string{"wed", "sat"}) || out.Planned[0].Next == "" || out.Planned[0].Repeats != "weekly" {
			t.Errorf("planned: %+v", out.Planned)
		}
		b.allow(true, hidden)
		if body := b.text("maintenances", nil); strings.Contains(body, "Backup") || strings.Contains(body, "New firmware") {
			t.Errorf("of a device that is not granted: %s", body)
		}
	}
	t.Run("alone", func(t *testing.T) {
		b := newBench(t)
		_, life, _ := b.window()
		check(t, b, life)
	})
	t.Run("on a server", func(t *testing.T) {
		b, s := newTeamBenchOf(t, accounts.Admin)
		check(t, b, s.Lifecycle)
	})
}
