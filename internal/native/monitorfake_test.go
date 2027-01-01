package native

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/storage"
)

// fakeMonitor is the supervision's monitoring as the window asks it.
type fakeMonitor struct {
	monMu                               sync.Mutex
	forms                               []app.PollForm
	kept                                map[string]storage.Session // what it answers a change with, by ID
	stopped, started, deleted, accepted []string
	ranges                              []string
	// split is how many sessions a start makes, and unforgotten why none is deleted.
	split       int
	unforgotten error
	// limits are those given, by session, and forgotten the readings no longer read.
	limits    map[string]map[string]*storage.Thresholds
	forgotten []string
}

func (f *fakeMonitor) SetLimits(id string, limits map[string]*storage.Thresholds) (storage.Session, error) {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	if f.limits == nil {
		f.limits = map[string]map[string]*storage.Thresholds{}
	}
	f.limits[id] = limits
	s := f.kept[id]
	s.ID, s.Thresholds = id, maps.Clone(s.Thresholds)
	if s.Thresholds == nil {
		s.Thresholds = map[string]*storage.Thresholds{}
	}
	maps.Copy(s.Thresholds, limits)
	return s, nil
}

func (f *fakeMonitor) Forget(id string, readings []string) (storage.Session, error) {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	for _, r := range readings {
		f.forgotten = append(f.forgotten, id+" "+r)
	}
	s := f.kept[id]
	s.ID = id
	return s, nil
}

// askedLimits is what a session was given so far, under the lock a goroutine writes it under.
func (f *fakeMonitor) askedLimits(id string) map[string]*storage.Thresholds {
	f.monMu.Lock()
	defer f.monMu.Unlock()
	return f.limits[id]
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
	{Name: "exIndex", Oid: exampleTable + ".1.1", Kind: "Column", WireType: "Integer", Access: "read-only"},
	{Name: "exName", Oid: exampleTable + ".1.2", Kind: "Column", Syntax: "DisplayString", WireType: "OctetString", Access: "read-write"},
	{Name: "exState", Oid: exampleTable + ".1.3", Kind: "Column", Syntax: "INTEGER", WireType: "Integer", Access: "read-write",
		EnumValues: map[string]int64{"up": 1, "down": 2}},
	{Name: "exStatus", Oid: exampleTable + ".1.4", Kind: "Column", Syntax: "RowStatus", WireType: "Integer", Access: "read-write",
		EnumValues: map[string]int64{"active": 1, "notInService": 2, "notReady": 3, "createAndGo": 4, "createAndWait": 5, "destroy": 6}},
	{Name: "exAlias", Oid: "1.3.6.1.4.1.99999.3.1.1", Kind: "Column", Syntax: "DisplayString", WireType: "OctetString", Access: "read-write"},
	{Name: "exOctets", Oid: "1.3.6.1.4.1.99999.3.1.2", Kind: "Column", WireType: "Counter64", Access: "read-only"},
	{Name: "tcpCurrEstab", Oid: "1.3.6.1.2.1.6.9", Kind: "Scalar", WireType: "Gauge32", Access: "read-only"},
	{Name: "exCard", Oid: "1.3.6.1.4.1.99999.4", Kind: "Scalar", Syntax: "MacAddress", WireType: "OctetString", Access: "read-write",
		Sizes: []mib.Size{{Min: 6, Max: 6}}, Writing: mib.Writing{Hint: "1x:"}},
	{Name: "exPlain", Oid: "1.3.6.1.4.1.99999.5", Kind: "Scalar", Syntax: "OCTET STRING", WireType: "OctetString", Access: "read-write"},
	{Name: "exCaps", Oid: "1.3.6.1.4.1.99999.6", Kind: "Scalar", Syntax: "BITS", WireType: "OctetString", Access: "read-write",
		EnumValues: map[string]int64{"bridge": 2, "router": 4}, Writing: mib.Writing{Bits: true}},
	{Name: "exVlan", Oid: "1.3.6.1.4.1.99999.7", Kind: "Scalar", Syntax: "VlanIndex", WireType: "Integer", Access: "read-write", Ranges: []mib.Range{{Min: 1, Max: 4094}}},
	{Name: "exPower", Oid: "1.3.6.1.4.1.99999.8", Kind: "Scalar", Syntax: "TenthdBmV", WireType: "Integer", Access: "read-write",
		Ranges: []mib.Range{{Min: -600, Max: 600}}, Writing: mib.Writing{Hint: "d-1", Units: "dBmV"}},
	{Name: "exDate", Oid: "1.3.6.1.4.1.99999.9", Kind: "Scalar", Syntax: "DateAndTime", WireType: "OctetString", Access: "read-write",
		Sizes: []mib.Size{{Min: 8, Max: 8}, {Min: 11, Max: 11}}, Writing: mib.Writing{Hint: "2d-1d-1d,1d:1d:1d.1d,1a1d:1d"}},
	{Name: "exPorts", Oid: "1.3.6.1.4.1.99999.10", Kind: "Scalar", Syntax: "PortList", WireType: "OctetString", Access: "read-write", Writing: mib.Writing{Hint: "1x:", Ports: true}},
	{Name: "exSpan", Oid: "1.3.6.1.4.1.99999.11", Kind: "Scalar", Syntax: "TimeTicks", WireType: "TimeTicks", Access: "read-write"},
	{Name: "exAddr", Oid: "1.3.6.1.4.1.99999.12", Kind: "Scalar", Syntax: "IpAddress", WireType: "IpAddress", Access: "read-write"},
	{Name: "exText", Oid: "1.3.6.1.4.1.99999.13", Kind: "Scalar", Syntax: "DisplayString", WireType: "OctetString", Access: "read-write",
		Sizes: []mib.Size{{Min: 2, Max: 32}}, Writing: mib.Writing{Hint: "255a"}},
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

func (f *fakeMonitor) MonitorStop(id string) error { return f.record(&f.stopped, id) }

func (f *fakeMonitor) MonitorDeleteSession(id string) error {
	if f.unforgotten != nil {
		return f.unforgotten
	}
	return f.record(&f.deleted, id)
}

func (f *fakeMonitor) MonitorAcceptSlow(id string) { _ = f.record(&f.accepted, id) }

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

// showSessions puts sessions in the model as the supervision reports them.
func showSessions(s *shell, sessions []storage.Session, running map[string]bool, series map[string]map[string][]point) {
	s.u.m.mu.Lock()
	s.u.m.sessions, s.u.m.running, s.u.m.series = sessions, running, series
	s.u.m.watch.rev++
	s.u.m.mu.Unlock()
	s.frame()
}

func ptr(v float64) *float64 { return &v }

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
	m.sessions = []storage.Session{{ID: "s", Targets: []string{"a", "b"}}, {ID: "far", Targets: []string{"a"}}}
	m.stored["s"] = curvesRead // it is drawn: of any other, only the last moments are kept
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
	m.onEvent("monitor:samples", map[string]any{"sessionId": "far", "points": pts})
	if n := len(m.series["far"]["1.3"]); n == 0 || n >= keepPoints {
		t.Errorf("%d readings are kept of a session nobody looks at", n)
	}
}

func TestCadenceReadsAsTheWebviewWritesIt(t *testing.T) {
	for ms, want := range map[int]string{250: "250 ms", 1000: "1 s", 2400: "2.4 s", 15000: "15 s", 90000: "1.5 min", 1800000: "30 min", 5400000: "1.5 h"} {
		if got := cadence(ms); got != want {
			t.Errorf("cadence(%d) = %q, want %q", ms, got, want)
		}
	}
}

// A chart follows the newest readings until it is zoomed: never below five seconds, and
// LIVE follows again.
func TestAChartIsZoomedAndFollowsAgain(t *testing.T) {
	sc := scope{follow: true, window: 5 * time.Minute}
	now := time.Now()
	l := []line{{points: []sample{{at: now.Add(-10 * time.Minute), v: ptr(1)}, {at: now, v: ptr(2)}}}}
	from, to := timeSpan(l, plotSpec{scope: &sc}, now)
	if to.Sub(from) != 5*time.Minute || !to.Equal(now) {
		t.Errorf("following: %v to %v", from, to)
	}
	sc.window = 0
	if from, _ = timeSpan(l, plotSpec{scope: &sc}, now); !from.Equal(now.Add(-10 * time.Minute)) {
		t.Errorf("All starts at %v", from)
	}
	sc.zoomTo(now.Add(-time.Second), now)
	if sc.follow || sc.to.Sub(sc.from) != minZoom {
		t.Errorf("zoomed to %v", sc.to.Sub(sc.from))
	}
	sc.live()
	if !sc.follow {
		t.Errorf("LIVE does not follow")
	}
}

// What a chart shows is exported as exportVisibleCsv writes it, inside the
// window alone.
func TestTheVisibleWindowIsExported(t *testing.T) {
	at := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	l := []line{{label: "core", points: []sample{{at: at, v: ptr(1.5)}, {at: at.Add(time.Minute)}, {at: at.Add(time.Hour), v: ptr(3)}}}}
	got := visibleCSV(l, at, at.Add(time.Minute), "rate", "bit/s")
	want := "timestamp,target,rate,unit\n2026-12-15T09:00:00.000Z,core,1.5,bit/s\n2026-12-15T09:01:00.000Z,core,,bit/s"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
