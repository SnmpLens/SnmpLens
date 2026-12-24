package app

import (
	"testing"

	"SnmpLens/internal/sysvc"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/secrets"
)

// What a dashboard shows of its devices is theirs alone, the traps their
// address sent among it, and no device is nothing rather than everything.
func TestADashboardShowsItsDevicesEvents(t *testing.T) {
	if info, err := sysvc.Query(); err == nil && info.Installed {
		t.Skip("a SnmpLens service is installed on this machine")
	}
	dir := socketDir(t)
	sec, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{secrets: sec, configDir: dir}
	a.startLink()
	defer a.stopLink()
	l := &Lifecycle{a: a}
	for i, e := range []events.Event{
		{Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Source: "10.0.0.5:1161"},
		{Category: events.CategoryReachability, Kind: events.KindReachabilityDown, Source: "10.0.0.6"},
		{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Source: "10.0.0.5"},
		{Category: events.CategoryTrap, Kind: events.KindTrapReceived, Source: "10.0.0.6"},
	} {
		e.Ts, e.Severity, e.TitleKey, e.Summary = "2026-12-24T10:00:0"+string(rune('0'+i))+"Z", "major", "k", "s"
		a.host.Journal(e)
	}
	for _, c := range []struct {
		name    string
		targets []string
		filter  events.Filter
		want    int
	}{
		{"a device", []string{"10.0.0.5:1161"}, events.Filter{}, 2},
		{"its traps", []string{"10.0.0.5:1161"}, events.Filter{Categories: []string{events.CategoryTrap}}, 1},
		{"both devices", []string{"10.0.0.5:1161", "10.0.0.6"}, events.Filter{}, 4},
		{"another", []string{"10.0.0.7"}, events.Filter{}, 0},
		{"none", nil, events.Filter{}, 0},
	} {
		page, err := l.DeviceEvents(c.targets, c.filter)
		if err != nil || len(page.Items) != c.want {
			t.Errorf("%s: %d events, want %d (%v)", c.name, len(page.Items), c.want, err)
		}
	}
}
