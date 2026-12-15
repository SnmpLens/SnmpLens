package app

import (
	"errors"
	"slices"
	"testing"

	"SnmpLens/pkg/storage"
)

// The Monitor tab's form starts a session per set of identifiers, as
// pollingStore.startPolling does: the targets on a profile apart from those
// on the defaults, which are asked in the form's version; each named after
// what tells it from the others, its band kept where one was set, its
// connection stored with it and its credentials opened.
func TestTheMonitorFormStartsASessionPerIdentity(t *testing.T) {
	a := identifiersApp(t)
	low := 10.0
	polling, err := a.startPolling(PollForm{
		Name:       " WAN ",
		OIDs:       []string{" 1.3.6.1.2.1.1.3.0 ", "1.3.6.1.2.1.1.3.0", "", "1.3.6.1.2.1.2.2.1.10.1"},
		Targets:    []string{"10.0.0.1", "10.0.0.3", "10.0.0.2", "10.0.0.3"},
		IntervalMs: 5000,
		Version:    "v1",
		Thresholds: map[string]*storage.Thresholds{
			"1.3.6.1.2.1.1.3.0":      {Min: &low, ForSeconds: 30, AlertEnabled: true},
			"1.3.6.1.2.1.2.2.1.10.1": {AlertEnabled: true},
		},
		DefaultLabel: "Default", OwnLabel: "Custom",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, id := range polling.IDs {
			_ = a.MonitorStop(id)
		}
	})
	if len(polling.IDs) != 3 || len(polling.NotStarted) != 0 {
		t.Fatalf("started %+v", polling)
	}
	sessions, err := a.MonitorLoadSessions()
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]storage.Session{}
	for _, s := range sessions {
		byID[s.ID] = s
	}
	core, defaults, edge := byID[polling.IDs[0]], byID[polling.IDs[1]], byID[polling.IDs[2]]
	if core.Name != "WAN · Core" || core.SnmpVersion != "v3" || !slices.Equal(core.Targets, []string{"10.0.0.1"}) ||
		core.Conn == nil || core.Conn.Port != 1161 || core.Conn.Profile != "p-core01" {
		t.Errorf("the profile's session: %+v %+v", core, core.Conn)
	}
	if defaults.Name != "WAN · Default" || defaults.SnmpVersion != "v1" || !slices.Equal(defaults.Targets, []string{"10.0.0.3"}) {
		t.Errorf("the defaults' session: %+v", defaults)
	}
	if sessionCommunity(t, a, defaults.ID) != "s3cr3t" {
		t.Errorf("the defaults' community: %q", sessionCommunity(t, a, defaults.ID))
	}
	// A transport of its own is a set of identifiers of its own.
	if edge.Name != "WAN · Default" || !slices.Equal(edge.Targets, []string{"10.0.0.2"}) || edge.Conn.TimeoutSec != 9 {
		t.Errorf("the edge's session: %+v %+v", edge, edge.Conn)
	}
	for _, s := range []storage.Session{core, defaults, edge} {
		if s.OID != "1.3.6.1.2.1.1.3.0,1.3.6.1.2.1.2.2.1.10.1" || s.IntervalMs != 5000 {
			t.Errorf("%s polls %q every %d ms", s.Name, s.OID, s.IntervalMs)
		}
		if len(s.Thresholds) != 1 || s.Thresholds["1.3.6.1.2.1.1.3.0"] == nil || *s.Thresholds["1.3.6.1.2.1.1.3.0"].Min != 10 ||
			s.Thresholds["1.3.6.1.2.1.1.3.0"].ForSeconds != 30 {
			t.Errorf("%s's bands: %+v", s.Name, s.Thresholds)
		}
	}
	running := a.MonitorRunning()
	for _, id := range polling.IDs {
		if !slices.Contains(running, id) {
			t.Errorf("%s is not polling", id)
		}
	}

	// One set of identifiers is one session, named as typed.
	one, err := a.startPolling(PollForm{Name: "Uptime", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{"10.0.0.3", "10.0.0.4"}, IntervalMs: 1000, Version: "v2c"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.MonitorStop(one.IDs[0]) })
	sessions, _ = a.MonitorLoadSessions()
	for _, s := range sessions {
		if s.ID == one.IDs[0] && (s.Name != "Uptime" || len(s.Targets) != 2 || len(s.Thresholds) != 0) {
			t.Errorf("one session: %+v", s)
		}
	}

	if !a.usesOwnIdentifiers([]string{"10.0.0.3", "10.0.0.1"}) || a.usesOwnIdentifiers([]string{"10.0.0.3", "10.0.0.2"}) {
		t.Error("a profile is identifiers of its own; a transport is not")
	}

	if _, err := a.startPolling(PollForm{OIDs: []string{" "}, Targets: []string{"10.0.0.1"}}); !errors.Is(err, ErrNoOID) {
		t.Errorf("no OID: %v", err)
	}
	if _, err := a.startPolling(PollForm{OIDs: []string{"1.3"}}); !errors.Is(err, ErrNoTarget) {
		t.Errorf("no target: %v", err)
	}
}
