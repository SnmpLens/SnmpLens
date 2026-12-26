package native

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// fakeMonitor is the supervision's monitoring as the Monitor tab asks it.
type fakeMonitor struct {
	monMu                               sync.Mutex
	forms                               []app.PollForm
	stopped, started, deleted, accepted []string
	ranges                              []string
	// split is how many sessions a start makes, and unforgotten why none is deleted.
	split       int
	unforgotten error
}

func (f *fakeMonitor) StartPolling(form app.PollForm) (app.Polling, error) {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	f.forms = append(f.forms, form)
	out := app.Polling{}
	for i := range max(1, f.split) {
		out.IDs = append(out.IDs, "new-"+string(rune('a'+i)))
	}
	return out, nil
}

// UsesOwnIdentifiers says 10.0.0.2 has a profile.
func (f *fakeMonitor) UsesOwnIdentifiers(addresses []string) bool {
	return slices.Contains(addresses, "10.0.0.2")
}

// fakeObjects are the MIBs of the tests: disks, ports and two scalars.
var fakeObjects = []mib.ObjectInfo{
	{Name: "hrStorageDescr", Oid: "1.3.6.1.2.1.25.2.3.1.3", Kind: "Column", WireType: "OctetString", Access: "read-only"},
	{Name: "hrStorageSize", Oid: "1.3.6.1.2.1.25.2.3.1.5", Kind: "Column", WireType: "Integer", Access: "read-only"},
	{Name: "hrStorageUsed", Oid: "1.3.6.1.2.1.25.2.3.1.6", Kind: "Column", WireType: "Integer", Access: "read-only"},
	{Name: "ifTable", Oid: "1.3.6.1.2.1.2.2", Kind: "Table", Access: "not-accessible"},
	{Name: "ifMtu", Oid: "1.3.6.1.2.1.2.2.1.4", Kind: "Column", WireType: "Integer", Access: "read-only"},
	{Name: "ifOperStatus", Oid: "1.3.6.1.2.1.2.2.1.8", Kind: "Column", WireType: "Integer", Access: "read-only", Module: "IF-MIB",
		EnumValues: map[string]int64{"up": 1, "down": 2}, Description: "The current operational state"},
	{Name: "ifHCInOctets", Oid: "1.3.6.1.2.1.31.1.1.1.6", Kind: "Column", WireType: "Counter64", Access: "read-only", Module: "IF-MIB"},
	{Name: "ifHCOutOctets", Oid: "1.3.6.1.2.1.31.1.1.1.10", Kind: "Column", WireType: "Counter64", Access: "read-only", Module: "IF-MIB"},
	{Name: "ifAlias", Oid: "1.3.6.1.2.1.31.1.1.1.18", Kind: "Column", WireType: "OctetString", Access: "read-write"},
	{Name: "tcpInSegs", Oid: "1.3.6.1.2.1.6.10", Kind: "Scalar", WireType: "Counter32", Access: "read-only"},
	{Name: "tcpCurrEstab", Oid: "1.3.6.1.2.1.6.9", Kind: "Scalar", WireType: "Gauge32", Access: "read-only"},
}

// DescribeObject knows those, by name and by OID.
func (f *fakeMonitor) DescribeObject(name string) (mib.ObjectInfo, error) {
	object, instance, _ := strings.Cut(name, ".")
	for _, o := range fakeObjects {
		if o.Name == object {
			o.Instance = instance
			return o, nil
		}
		if rest, under := strings.CutPrefix(name+".", o.Oid+"."); under && o.Kind != "Table" || name == o.Oid {
			o.Instance = strings.TrimSuffix(rest, ".")
			return o, nil
		}
	}
	return mib.ObjectInfo{}, errors.New("no such object")
}

func (f *fakeMonitor) record(into *[]string, id string) error {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	*into = append(*into, id)
	return nil
}

func (f *fakeMonitor) MonitorStart(id string) error { return f.record(&f.started, id) }
func (f *fakeMonitor) MonitorStop(id string) error  { return f.record(&f.stopped, id) }
func (f *fakeMonitor) MonitorDeleteSession(id string) error {
	if f.unforgotten != nil {
		return f.unforgotten
	}
	return f.record(&f.deleted, id)
}
func (f *fakeMonitor) MonitorAcceptSlow(id string) { _ = f.record(&f.accepted, id) }
func (f *fakeMonitor) MonitorGetStats(string) (storage.SessionStats, error) {
	low, high, avg := 3.0, 9.0, 6.25
	return storage.SessionStats{TotalPoints: 42, FirstTimestamp: "2026-12-15T10:00:00Z", LastTimestamp: "2026-12-15T11:30:00Z",
		MinValue: &low, MaxValue: &high, AvgValue: &avg, ErrorCount: 2}, nil
}

// MonitorLoadHistoricalData answers two readings of the range asked, and
// MonitorLoadBuckets three buckets.
func (f *fakeMonitor) MonitorLoadHistoricalData(id, from, to string) ([]storage.DataPoint, error) {
	f.monMu.Lock()
	f.ranges = append(f.ranges, id+" "+from+" "+to)
	f.monMu.Unlock()
	v1, v2 := 5.0, 7.0
	return []storage.DataPoint{
		{Target: "10.0.0.1", Timestamp: "2026-12-15T09:10:00Z", Value: &v1, ResponseTimeMs: 3, OID: "1.3.6.1.2.1.1.3.0"},
		{Target: "10.0.0.1", Timestamp: "2026-12-15T09:20:00Z", Value: &v2, ResponseTimeMs: 4, OID: "1.3.6.1.2.1.1.3.0"},
	}, nil
}

func (f *fakeMonitor) MonitorLoadBuckets(id, from, to string, bucket int) ([]storage.Bucket, error) {
	f.monMu.Lock()
	f.ranges = append(f.ranges, id+" "+from+" "+to+" "+strconv.Itoa(bucket))
	f.monMu.Unlock()
	a, b, c := 1.0, 2.0, 3.0
	return []storage.Bucket{
		{Target: "10.0.0.1", OID: "1.3.6.1.2.1.1.3.0", Timestamp: "2026-12-15T06:00:00Z", AvgValue: &a, Count: 4},
		{Target: "10.0.0.1", OID: "1.3.6.1.2.1.1.3.0", Timestamp: "2026-12-15T07:00:00Z", AvgValue: &b, Count: 4},
		{Target: "10.0.0.1", OID: "1.3.6.1.2.1.1.3.0", Timestamp: "2026-12-15T08:00:00Z", AvgValue: &c, Count: 4},
	}, nil
}

// SetMonitorNotifications and SetAlertSound remember what was written.
func (f *fakeMonitor) SetMonitorNotifications(on bool) error {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	f.ranges = append(f.ranges, "notify "+strconv.FormatBool(on))
	return nil
}

func (f *fakeMonitor) SetAlertSound(on bool) error {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	f.ranges = append(f.ranges, "sound "+strconv.FormatBool(on))
	return nil
}

// asked is what the fake was asked, read under its lock.
func (f *fakeMonitor) asked(of *[]string) []string {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	return slices.Clone(*of)
}

func openMonitor(t *testing.T) *shell {
	t.Helper()
	s := newShell(t, 1400)
	s.app.book = &app.TargetBook{List: []app.Target{
		{Address: "10.0.0.1", Label: "core", Enabled: true},
		{Address: "10.0.0.2", Enabled: true},
		{Address: "10.0.0.3", Enabled: false},
	}}
	s.u.tab.Selected = indexOf(tabMonitor)
	s.frame()
	return s
}

// The form starts what it describes, as handleStartPolling does: what is
// missing said first, the targets left out not asked, each OID's band kept,
// the version and the interval chosen, and one message for what started.
func TestTheMonitorFormStartsPolling(t *testing.T) {
	s := openMonitor(t)
	p := &s.u.monitor
	fake := &s.app.fakeMonitor

	if got := p.available(); len(got) != 2 {
		t.Fatalf("the form offers %v: a target switched off is not offered", got)
	}
	s.push(&p.start)
	if said := s.settle("no OID", func() bool { return len(s.said) > 0 }); said[0] != "Please enter an OID to monitor." {
		t.Errorf("no OID: %q", said)
	}

	p.name.SetText("WAN")
	p.oids[0].ed.SetText(" 1.3.6.1.2.1.1.3.0 ")
	s.push(&p.addOID)
	if len(p.oids) != 2 {
		t.Fatalf("%d OID rows after adding one", len(p.oids))
	}
	p.oids[1].ed.SetText("1.3.6.1.2.1.2.2.1.10.1")
	s.push(&p.oids[0].band)
	if !p.oids[0].bandOpen {
		t.Fatal("the band's editor did not open")
	}
	p.oids[0].min.SetText("10,5")
	p.oids[0].forSeconds.SetText("30")
	s.frame()

	// The target with identifiers of its own says so; left out, it is not.
	if !p.ownIDs {
		t.Error("10.0.0.2 has identifiers of its own and nothing says so")
	}
	s.push(p.choose.chips["10.0.0.2"])
	if p.ownIDs || !slices.Equal(p.selected(), []string{"10.0.0.1"}) {
		t.Errorf("left out: selected %v, own %v", p.selected(), p.ownIDs)
	}
	s.push(&p.choose.all)
	if len(p.selected()) != 2 {
		t.Errorf("All selects %v", p.selected())
	}
	s.push(&p.choose.all)
	s.push(&p.start)
	if said := s.settle("no target", func() bool { return slices.Contains(s.said, "Select at least one target to monitor.") }); len(said) == 0 {
		t.Error("nothing said of no target")
	}
	s.push(p.choose.chips["10.0.0.1"])

	p.version.Selected, p.interval.Selected = 2, 0
	fake.split = 2
	from := len(s.said)
	s.push(&p.start)
	s.settle("started", func() bool { return len(s.said) >= from+2 })
	forms := fake.forms
	if len(forms) != 1 {
		t.Fatalf("%d starts", len(forms))
	}
	f := forms[0]
	if f.Name != "WAN" || !slices.Equal(f.OIDs, []string{"1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.2.2.1.10.1"}) ||
		!slices.Equal(f.Targets, []string{"10.0.0.1"}) || f.Version != "v3" || f.IntervalMs != 1000 ||
		f.DefaultLabel != "defaults" || f.OwnLabel != "own identifiers" {
		t.Errorf("started %+v", f)
	}
	if len(f.Thresholds) != 1 || f.Thresholds["1.3.6.1.2.1.1.3.0"] == nil || *f.Thresholds["1.3.6.1.2.1.1.3.0"].Min != 10.5 ||
		f.Thresholds["1.3.6.1.2.1.1.3.0"].Max != nil || f.Thresholds["1.3.6.1.2.1.1.3.0"].ForSeconds != 30 ||
		!f.Thresholds["1.3.6.1.2.1.1.3.0"].AlertEnabled {
		t.Errorf("bands %+v", f.Thresholds)
	}
	said := strings.Join(s.said[from:], "\n")
	for _, want := range []string{
		"Polling started for 1.3.6.1.2.1.1.3.0, 1.3.6.1.2.1.2.2.1.10.1 (v3, every 1s) with thresholds",
		"2 sessions started, one per set of identifiers",
	} {
		if !strings.Contains(said, want) {
			t.Errorf("said %q, want %q", said, want)
		}
	}

	// A band cleared is no band; an OID row removed is not polled.
	s.push(&p.oids[0].clear)
	if p.oids[0].threshold() != nil {
		t.Error("a cleared band still watches")
	}
	s.push(&p.oids[1].remove)
	if len(p.oids) != 1 {
		t.Errorf("%d OID rows after removing one", len(p.oids))
	}
}

// showSessions puts sessions in the model as the supervision reports them.
func showSessions(s *shell, sessions []storage.Session, running map[string]bool, series map[string]map[string][]point) {
	s.u.m.mu.Lock()
	s.u.m.sessions, s.u.m.running, s.u.m.series = sessions, running, series
	s.u.m.mu.Unlock()
	s.frame()
}

func ptr(v float64) *float64 { return &v }

// The type that puts a card on its rate is the first reading's, as
// `s.results.find` finds it: the earliest, and in one round the OID the
// session names first — never whichever OID a map gives first.
func TestTheFirstReadingsTypeIsTheEarliest(t *testing.T) {
	now := time.Now()
	ticks := point{at: now, typ: "TimeTicks"}
	octets := point{at: now, typ: "Counter32"}
	earlier := point{at: now.Add(-time.Second), typ: "Gauge32"}
	byOID := map[string][]point{"a": {{at: now.Add(-time.Hour)}, ticks}, "b": {octets}}
	for range 20 {
		if got := firstType([]string{"b", "a"}, byOID); got != "Counter32" {
			t.Fatalf("one round: %q, want the OID named first", got)
		}
	}
	byOID["c"] = []point{earlier}
	if got := firstType([]string{"b", "a", "c"}, byOID); got != "Gauge32" {
		t.Errorf("%q, want the earliest", got)
	}
	if got := firstType([]string{"x"}, byOID); got != "" {
		t.Errorf("an OID with no reading: %q", got)
	}
}

// A session's card says what it polls and how, switches a counter to its rate
// once, and drives the session through the same bound methods: stop, resume,
// remove, the statistics and the guardrail's question.
func TestASessionIsDrawnAndDriven(t *testing.T) {
	s := openMonitor(t)
	p := &s.u.monitor
	fake := &s.app.fakeMonitor
	now := time.Now()
	low := 5.0
	wan := storage.Session{ID: "wan", Name: "WAN", OID: "1.3.6.1.2.1.2.2.1.10.1,1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1", "10.0.0.2"},
		IntervalMs: 5000, SnmpVersion: "v2c", Thresholds: map[string]*storage.Thresholds{"1.3.6.1.2.1.1.3.0": {Min: &low, ForSeconds: 30}}}
	idle := storage.Session{ID: "idle", OID: "1.3.6.1.2.1.1.3.0", Targets: []string{"10.0.0.1"}, IntervalMs: 60000, SnmpVersion: "v1"}
	var octets []point
	for i := range 3 {
		at := now.Add(time.Duration(i-3) * 5 * time.Second)
		octets = append(octets,
			point{at: at, target: "10.0.0.1", value: ptr(float64(1000 * i)), delta: ptr(1000), rate: ptr(200), latency: 4, typ: "Counter32"},
			point{at: at, target: "10.0.0.2", value: ptr(float64(10 * i)), delta: ptr(10), rate: ptr(2), latency: 9, typ: "Counter32"})
	}
	octets = append(octets, point{at: now, target: "10.0.0.2", err: "request timeout"})
	showSessions(s, []storage.Session{wan, idle}, map[string]bool{"wan": true}, map[string]map[string][]point{
		"wan": {"1.3.6.1.2.1.2.2.1.10.1": octets, "1.3.6.1.2.1.1.3.0": {{at: now, target: "10.0.0.1", value: ptr(8640000), typ: "TimeTicks"}}},
	})
	s.frame()

	card := p.cards["wan"]
	if card == nil || p.cards["idle"] == nil {
		t.Fatalf("cards %v", p.cards)
	}
	if card.mode.Selected != modeRate {
		t.Errorf("a counter is shown as mode %d, not its rate", card.mode.Selected)
	}
	if got := s.u.describeThresholds(wan); got != "1.3.6.1.2.1.1.3.0 : min 5 · 30s" {
		t.Errorf("the band's description: %q", got)
	}
	lines := s.u.separateChart(wan, card, map[string][]point{"1.3.6.1.2.1.2.2.1.10.1": octets}, "1.3.6.1.2.1.2.2.1.10.1", modeRate, true).lines
	if len(lines) != 2 || lines[0].label != "core" || lines[1].label != "10.0.0.2" || *lines[0].points[0].v != 200 ||
		len(lines[1].points) != 4 || lines[1].points[3].v != nil {
		t.Errorf("the rate's lines: %+v", lines)
	}
	latency := s.u.separateChart(wan, card, map[string][]point{"1.3.6.1.2.1.2.2.1.10.1": octets}, "1.3.6.1.2.1.2.2.1.10.1", modeLatency, true).lines
	if *latency[1].points[0].v != 9 {
		t.Errorf("the latency's line: %+v", latency[1])
	}

	// The table lists the newest readings first, every OID's.
	card.view.Selected = viewTable
	s.frame()
	if len(card.rows) != 8 || !card.rows[0].at.Equal(now) || card.rowsOID[len(card.rows)-1] != "1.3.6.1.2.1.2.2.1.10.1" {
		t.Errorf("the table's rows: %d, first at %v", len(card.rows), card.rows[0].at)
	}

	s.push(&card.statsBtn)
	s.settle("the statistics", func() bool { return card.stats != nil })
	if card.stats.TotalPoints != 42 {
		t.Errorf("stats %+v", card.stats)
	}

	s.push(&card.stop)
	s.settle("stopped", func() bool { return len(fake.asked(&fake.stopped)) == 1 && !card.busy })
	s.push(&p.cards["idle"].resume)
	s.settle("resumed", func() bool { return slices.Equal(fake.asked(&fake.started), []string{"idle"}) })

	// The poll clock says it cannot keep up; the card asks, and accepting
	// is said to it.
	s.u.m.onEvent("monitor:overrun", monitor.Overrun{SessionID: "wan", Name: "WAN", IntervalMs: 1000, CycleMs: 2400, EffectiveMs: 4800})
	s.frame()
	if _, slow := s.u.snapshot().overrun["wan"]; !slow {
		t.Fatal("the overrun was not kept")
	}
	s.push(&card.accept)
	s.settle("accepted", func() bool { return slices.Equal(fake.asked(&fake.accepted), []string{"wan"}) })
	s.u.m.onEvent("monitor:overrun", monitor.Overrun{SessionID: "wan", Recovered: true})
	if _, slow := s.u.snapshot().overrun["wan"]; slow {
		t.Error("a recovered session still says it cannot keep up")
	}

	// Refused, it is still there with its card as it was, and may be asked again.
	fake.unforgotten = team.Away
	quiet := p.cards["idle"]
	s.push(&quiet.remove)
	s.settle("refused", func() bool { return slices.Contains(s.said, "The server cannot be reached") && !quiet.busy })
	if p.cards["idle"] != quiet {
		t.Error("the card of a session that is still there was forgotten")
	}
	fake.unforgotten, fake.stopped = nil, fake.stopped[:1]
	s.push(&quiet.remove)
	s.settle("removed", func() bool { return slices.Equal(fake.asked(&fake.deleted), []string{"idle"}) })
	if !slices.Contains(fake.asked(&fake.stopped), "idle") {
		t.Error("a session is removed without being stopped")
	}

	// Stop All stops what polls.
	s.push(&p.stopAll)
	s.settle("all stopped", func() bool { return slices.Contains(s.said, "All polling sessions stopped.") })
	if got := fake.asked(&fake.stopped); !slices.Equal(got, []string{"wan", "idle", "wan"}) {
		t.Errorf("stopped %v", got)
	}
}

// The Dashboard asks the guardrail's question too, of the session it shows.
func TestTheDashboardAsksToKeepTheCadence(t *testing.T) {
	s := openMonitor(t)
	fake := &s.app.fakeMonitor
	bound := storage.Session{ID: "ups", OID: "1.3.6.1.2.1.33.1.2.4.0", Targets: []string{"10.0.0.1"}, IntervalMs: 1000,
		Preset: &storage.SessionPreset{Name: "UPS"}}
	showSessions(s, []storage.Session{bound}, map[string]bool{"ups": true}, nil)
	s.u.m.onEvent("monitor:overrun", monitor.Overrun{SessionID: "ups", IntervalMs: 1000, CycleMs: 1800, EffectiveMs: 3600})
	s.u.tab.Selected = indexOf(tabDashboard)
	s.frame()
	s.push(clickOf(s.u.dash.accept, "ups"))
	s.settle("accepted", func() bool { return slices.Equal(fake.asked(&fake.accepted), []string{"ups"}) })

	// Only the sessions bound from a preset are the Dashboard's.
	showSessions(s, []storage.Session{bound, {ID: "hand", OID: "1.3"}}, nil, nil)
	if f := s.u.snapshot(); len(f.sessions) != 1 || len(f.monitor) != 2 {
		t.Errorf("the Dashboard has %d sessions and the Monitor %d", len(f.sessions), len(f.monitor))
	}
}

// What the supervision emits is kept per target: each reading's target,
// delta and latency, the newest of each target's, and the overruns until
// they recover.
func TestTheModelKeepsEveryTargetsReadings(t *testing.T) {
	m := newModel(func() {})
	m.sessions = []storage.Session{{ID: "s", Targets: []string{"a", "b"}}}
	var pts []monitor.Point
	at := time.Now()
	for i := range keepPoints + 10 {
		for _, target := range []string{"a", "b"} {
			v := float64(i)
			pts = append(pts, monitor.Point{SessionID: "s", Target: target, OID: "1.3", Timestamp: at.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
				Value: &v, Delta: &v, ResponseTimeMs: 7})
		}
	}
	m.onEvent("monitor:samples", map[string]any{"sessionId": "s", "points": pts})
	got := m.series["s"]["1.3"]
	if len(got) != 2*keepPoints {
		t.Fatalf("kept %d readings of two targets", len(got))
	}
	last := got[len(got)-1]
	if last.target != "b" || *last.delta != float64(keepPoints+9) || last.latency != 7 {
		t.Errorf("the newest reading: %+v", last)
	}
}

func TestCadenceReadsAsTheWebviewWritesIt(t *testing.T) {
	for ms, want := range map[int]string{250: "250 ms", 1000: "1 s", 2400: "2.4 s", 15000: "15 s", 90000: "1.5 min", 1800000: "30 min", 5400000: "1.5 h"} {
		if got := cadence(ms); got != want {
			t.Errorf("cadence(%d) = %q, want %q", ms, got, want)
		}
	}
}
