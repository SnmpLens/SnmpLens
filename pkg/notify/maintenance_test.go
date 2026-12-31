package notify

import (
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/maintenance"
)

func TestTheEndOfAMaintenanceSaysWhatIsLeft(t *testing.T) {
	start := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
	silent := events.Event{Kind: events.KindReachabilityDown, Category: events.CategoryReachability, Severity: "critical", Source: "10.0.0.5",
		Summary: "10.0.0.5 stopped responding", Ts: "2026-12-31T22:41:02Z"}
	port := events.Event{Kind: events.KindTrapReceived, Category: events.CategoryTrap, Severity: "minor", Source: "10.1.0.5", OID: "1.3.6.1.6.3.1.1.5.3",
		Params: map[string]any{"ifIndex": 3}, Ts: "2026-12-31T22:42:02Z"}
	r := maintenance.Run{Window: 4, Start: start, End: start.Add(3 * time.Hour), Reason: "new firmware", Held: 12, Left: []events.Event{silent, port},
		Devices: []maintenance.Device{{Address: "10.0.0.4", Name: "sw-1"}, {Address: "10.0.0.5", Name: "sw-2", Senders: []string{"10.1.0.5"}}}}

	one := MaintenanceOver(r, map[string][]events.Event{"10.0.0.5": {silent}}, false, false)
	if one.Summary != "Maintenance over: sw-2 (10.0.0.5) still does not answer" || one.Severity != "critical" || one.Source != "10.0.0.5" {
		t.Errorf("%+v", one)
	}
	subject, body := RenderFor(SinkConfig{Kind: SinkEmail}, one)
	if !strings.Contains(subject, "[CRITICAL] "+one.Summary) {
		t.Error(subject)
	}
	for _, want := range []string{"new firmware", "Nothing to say of: sw-1 (10.0.0.4)", "12 alerts were not sent", "CRITICAL  10.0.0.5 stopped responding"} {
		if !strings.Contains(body, want) {
			t.Errorf("%q is not in\n%s", want, body)
		}
	}
	two := MaintenanceOver(r, map[string][]events.Event{"10.0.0.5": {silent, port}}, true, true)
	_, body = RenderFor(SinkConfig{Kind: SinkSyslog}, two)
	if two.Summary != "Maintenance over: 2 alerts are still open, on one device" || !strings.Contains(body, "linkDown, interface 3") {
		t.Errorf("%s\n%s", two.Summary, body)
	}
	for _, secret := range []string{"10.0.0.5", "10.1.0.5", "sw-2"} {
		if strings.Contains(body+two.Summary+two.Source, secret) {
			t.Errorf("%s is in what is masked:\n%s", secret, body)
		}
	}
}
