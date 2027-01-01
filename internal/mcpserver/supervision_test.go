package mcpserver

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/headless"
	"SnmpLens/pkg/availability"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/updater"
)

func num(f float64) *float64 { return &f }

// supervise runs a supervision on the bench's directory, with two sessions
// polled before it: one of the Catalyst and of the device not granted, one of
// the latter alone.
func (b *bench) supervise() (h *headless.Host, shared, others string) {
	b.t.Helper()
	st, err := storage.Init(filepath.Join(b.dir, "monitoring.db"))
	if err != nil {
		b.t.Fatal(err)
	}
	shared, others = b.seed(st)
	st.Close()
	h, err = headless.Start(headless.Options{DataDir: b.dir, Version: updater.Version})
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(h.Stop)
	return h, shared, others
}

// seed has it hold what supervise says.
func (b *bench) seed(st *storage.Storage) (shared, others string) {
	b.t.Helper()
	conn := &storage.SessionConn{Port: 161, V3User: "ops-user", Profile: "p-ops1"}
	const status, octets = "1.3.6.1.2.1.2.2.1.8.1", "1.3.6.1.2.1.31.1.1.1.6.1"
	core, other := b.catalyst.Target(), b.other.Target()
	started := "2026-12-20T00:00:00Z"
	shared, err := st.CreateSession("Uplinks", status+","+octets, []string{core, other}, 60000, "v2c", started,
		map[string]*storage.Thresholds{status: {Min: num(1), Max: num(1), ForSeconds: 120, AlertEnabled: true}}, conn, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	if others, err = st.CreateSession("Not yours", status, []string{other}, 60000, "v2c", started, nil, conn, nil); err != nil {
		b.t.Fatal(err)
	}
	for _, id := range []string{shared, others} {
		if err := st.UpdateSession(id, false, "2026-12-21T12:00:00Z"); err != nil {
			b.t.Fatal(err)
		}
	}
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	var points []storage.DataPoint
	for i := range 120 {
		ts := at.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		up := 1.0
		if i >= 60 && i < 70 {
			up = 2
		}
		points = append(points,
			storage.DataPoint{SessionID: shared, Target: core, Timestamp: ts, OID: status, Value: num(up), SnmpType: "Integer"},
			storage.DataPoint{SessionID: shared, Target: core, Timestamp: ts, OID: octets, Value: num(float64(i) * 6000), Rate: num(100), SnmpType: "Counter64"},
			storage.DataPoint{SessionID: shared, Target: other, Timestamp: ts, OID: status, Value: num(7), SnmpType: "Integer"},
			storage.DataPoint{SessionID: others, Target: other, Timestamp: ts, OID: status, Value: num(7), SnmpType: "Integer"})
	}
	points = append(points, storage.DataPoint{SessionID: shared, Target: core, Timestamp: at.Add(119*time.Minute + time.Second).Format(time.RFC3339Nano), OID: status, Error: "timeout"})
	st.QueueDataPoints(points)
	minute := time.Minute.Milliseconds()
	seen := func(session, target string, up bool, from, to int64, ended string) availability.Stretch {
		return availability.Stretch{Session: session, Target: target, Up: up, From: at.UnixMilli() + from*minute, To: at.UnixMilli() + to*minute, Every: minute, Ended: ended}
	}
	if err := st.SaveReach([]availability.Stretch{seen(shared, core, true, 0, 100, ""), seen(shared, core, false, 100, 101, ""), seen(shared, core, true, 101, 200, "stopped"),
		seen(shared, other, false, 0, 200, "stopped")}); err != nil {
		b.t.Fatal(err)
	}
	return shared, others
}

func TestTheRecordsAreReadFromTheRunningSupervision(t *testing.T) {
	b := newBench(t)
	for _, name := range []string{"events", "sessions"} {
		if msg := b.call(name, nil, nil); !strings.Contains(msg, "not running") || !strings.Contains(msg, "--headless") {
			t.Errorf("%s with nothing running: %q", name, msg)
		}
	}
	h, shared, others := b.supervise()

	var s sessionsOut
	b.must("sessions", nil, &s)
	if s.Total != 1 || s.Sessions[0].ID != shared || s.Sessions[0].Running || s.Sessions[0].IntervalSeconds != 60 {
		t.Fatalf("the sessions: %+v", s)
	}
	if got := s.Sessions[0]; !slices.Equal(got.Targets, []string{b.catalyst.Target()}) || len(got.Objects) != 2 ||
		got.Objects[0].Name != "IF-MIB::ifOperStatus.1" || got.Objects[0].Bounds == nil || got.Objects[0].Bounds.ForSeconds != 120 || !got.Objects[0].Bounds.Alerts {
		t.Errorf("the session: %+v", got)
	}

	var d dataOut
	b.must("session_data", map[string]any{"session": "uplinks", "points": 4}, &d)
	if d.Session != shared || len(d.Series) != 2 || d.More {
		t.Fatalf("its history: %+v", d)
	}
	status, octets := d.Series[0], d.Series[1]
	if status.Name != "IF-MIB::ifOperStatus.1" || status.Readings != 121 || status.Errors != 1 || *status.Min != 1 || *status.Max != 2 || status.Rate != nil {
		t.Errorf("the status: %+v", status)
	}
	if octets.Rate == nil || *octets.Rate != 100 || octets.Average != nil || octets.Points[0].Value != nil {
		t.Errorf("the counter is not given as its rate: %+v", octets)
	}
	// The hour it was up, on its own.
	b.must("session_data", map[string]any{"session": shared, "object": "ifOperStatus", "from": "2026-12-21T10:00Z", "to": "2026-12-21T10:59:00Z"}, &d)
	if len(d.Series) != 1 || d.Series[0].Points[0].Text != "up(1)" || d.Series[0].Points[0].Min != nil {
		t.Errorf("an hour of it: %+v", d)
	}
	b.must("session_data", map[string]any{"session": shared, "from": "2026-12-25", "to": "2026-12-26"}, &d)
	if len(d.Series) != 0 || !strings.Contains(d.Note, "stopped") {
		t.Errorf("a period nothing was read in: %+v", d)
	}
	for _, args := range []map[string]any{{"session": others}, {"session": "Not yours"}, {"session": ""}} {
		if msg := b.call("session_data", args, nil); !strings.Contains(msg, "no monitoring session") {
			t.Errorf("%v, of a device not granted: %q", args, msg)
		}
	}

	h.Stop()
	if msg := b.call("sessions", nil, nil); !strings.Contains(msg, "not running") {
		t.Errorf("once it stopped: %q", msg)
	}
}

func TestTheJournalIsReadOfTheGrantedDevices(t *testing.T) {
	b := newBench(t)
	h, _, _ := b.supervise()
	eng := h.Engine()
	core, linux, other := b.catalyst.Target(), b.linux.Target(), b.other.Target()
	for i, target := range []string{core, other, linux, core} {
		eng.Journal(events.Event{
			Ts: time.Date(2026, 12, 21, 10, i, 0, 0, time.UTC).Format(time.RFC3339), Category: events.CategoryReachability,
			Kind: events.KindReachabilityDown, Severity: "major", State: events.StateOpen, Source: target, TitleKey: "k",
			Summary: target + " stopped responding", Params: map[string]any{"error": "request timeout"},
		})
	}
	eng.RecordSystemEvent(events.KindSystemInfo, "critical", "about no device")

	var out eventsOut
	b.must("events", nil, &out)
	if out.Total != 3 || out.Events[0].Target != core || out.Events[0].Reason != "request timeout" || out.Events[0].State != "open" || !strings.Contains(out.Note, "not listening") {
		t.Fatalf("the journal: %+v", out)
	}
	for _, e := range out.Events {
		if e.Target == other || strings.Contains(e.Summary, "no device") {
			t.Errorf("an event of what is not granted: %+v", e)
		}
	}
	// In pages.
	var seen []string
	for after := ""; ; {
		b.must("events", map[string]any{"limit": 1, "after": after}, &out)
		for _, e := range out.Events {
			seen = append(seen, e.Time)
		}
		if !out.More {
			break
		}
		after = out.Next
	}
	if len(seen) != 3 || !slices.IsSortedFunc(seen, func(a, b string) int { return strings.Compare(b, a) }) {
		t.Errorf("in pages: %v", seen)
	}
	b.must("events", map[string]any{"target": linux, "minSeverity": "major", "from": "2026-12-21T10:01Z", "to": "2026-12-21T10:30Z"}, &out)
	if out.Total != 1 || out.Events[0].Target != linux {
		t.Errorf("of one device: %+v", out)
	}
	for _, args := range []map[string]any{{"category": "system"}, {"minSeverity": "awful"}, {"from": "yesterday"}, {"after": "x"}} {
		if msg := b.call("events", args, nil); msg == "" {
			t.Errorf("%v is accepted", args)
		}
	}
	if msg := b.call("events", map[string]any{"target": other}, nil); !strings.Contains(msg, "granted") {
		t.Errorf("of a device not granted: %q", msg)
	}

	// A trap over the wire. Every device of this bench is at 127.0.0.1, so
	// it is one of theirs and nobody can say whose.
	port := simtest.FreePort(t, "")
	if _, err := eng.StartTrapListener(snmp.TrapListenerRequest{Port: port}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if err := snmp.NewClient().SendTrap("127.0.0.1", port, community, "v2c", "1.3.6.1.6.3.1.1.5.3", []snmp.TrapVariable{
			{Oid: "1.3.6.1.2.1.2.2.1.8.7", Type: "Integer", Value: "2"},
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		b.must("events", map[string]any{"category": "trap", "object": "linkDown"}, &out)
		if out.Total > 0 || time.Now().After(deadline) {
			break
		}
	}
	if out.Total == 0 {
		t.Fatal("the trap was not heard")
	}
	trap := out.Events[0]
	if trap.Object == "" || !strings.HasSuffix(trap.Object, "::linkDown") || trap.Sender != "127.0.0.1" || trap.Target != "" || out.Note != "" {
		t.Errorf("the trap: %+v, note %q", trap, out.Note)
	}
	if !slices.ContainsFunc(trap.Varbinds, func(v value) bool { return v.Name == "IF-MIB::ifOperStatus.7" && v.Text == "down(2)" }) {
		t.Errorf("what it carried: %+v", trap.Varbinds)
	}
	for _, v := range trap.Varbinds {
		if v.OID == trapOID {
			t.Error("its own OID is given twice")
		}
	}
}

func TestATimeAsAnAgentWritesIt(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for s, want := range map[string]time.Time{
		"":                     {},
		"90m":                  now.Add(-90 * time.Minute),
		"-24h":                 now.Add(-24 * time.Hour),
		"7d":                   now.AddDate(0, 0, -7),
		"2026-12-21T10:00Z":    time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
		"2026-12-21T10:00:05Z": time.Date(2026, 12, 21, 10, 0, 5, 0, time.UTC),
		"2026-12-21T10:00":     time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local),
		"2026-12-21":           time.Date(2026, 12, 21, 0, 0, 0, 0, time.Local),
	} {
		if got, err := moment(s, now, false); err != nil || !got.Equal(want) {
			t.Errorf("%q: %v, %v", s, got, err)
		}
	}
	if got, _ := moment("2026-12-21", now, true); !got.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, time.Local)) {
		t.Errorf("a period up to a day: %v", got)
	}
}
