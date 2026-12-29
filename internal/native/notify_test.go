package native

import (
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/events"
)

// fakeNotifier is the desktop's notifications, remembered.
type fakeNotifier struct {
	mu   sync.Mutex
	told []string
}

func (f *fakeNotifier) Notify(title, body string, sound bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	note := title + " | " + body
	if sound {
		note += " | sound"
	}
	f.told = append(f.told, note)
	return nil
}

func (f *fakeNotifier) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.told...)
}

// testDesk is a desk on a clock the test moves, whose summaries wait for the
// test to run them.
func testDesk(t *testing.T) (*desk, *fakeNotifier, *time.Time, *[]func()) {
	t.Helper()
	tr := inWords(t, "en")
	out := &fakeNotifier{}
	d := newDesk(out)
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	var later []func()
	d.now = func() time.Time { return now }
	d.after = func(_ time.Duration, f func()) { later = append(later, f) }
	d.setTranslator(tr)
	return d, out, &now, &later
}

func trapFrom(source, oid string) *trapItem {
	return &trapItem{source: source, pdu: "Trap", vars: []*trapVar{
		{OID: ".1.3.6.1.2.1.1.3.0", Value: 12}, {OID: ".1.3.6.1.6.3.1.1.4.1.0", Value: oid}}}
}

// A trap is told as trapStore tells it: only when the settings ask and the
// window is not in front, the first of ten seconds at once and the rest
// summed up once they are over, named after the MIB's name for its OID.
func TestATrapIsToldOnTheDesktopAsTheWebviewTellsIt(t *testing.T) {
	d, out, now, later := testDesk(t)
	d.trap(trapFrom("10.0.0.1", ".1.3.6.1.6.3.1.1.5.3"))
	if got := out.all(); len(got) != 0 || len(*later) != 0 {
		t.Fatalf("told while switched off: %v", got)
	}
	d.setPrefs(deskPrefs{traps: true})
	d.setDetails(func(oid string) string {
		if oid == "1.3.6.1.6.3.1.1.5.3" {
			return "linkDown"
		}
		return ""
	})
	d.trap(trapFrom("10.0.0.1", ".1.3.6.1.6.3.1.1.5.3"))
	d.trap(trapFrom("10.0.0.2", "1.3.6.1.4.1.9.9.41.2.0.1"))
	d.trap(trapFrom("10.0.0.3", "1.3.6.1.4.1.9.9.41.2.0.1"))
	d.dropped.Add(2)
	if got := out.all(); len(got) != 1 || got[0] != "SNMP Trap from 10.0.0.1 | linkDown (1.3.6.1.6.3.1.1.5.3)" {
		t.Fatalf("told %v", got)
	}
	// Ten seconds on, the rest in one — the summary the desk's goroutine
	// would run, run here — and the next trap opens a window again.
	if len(*later) != 1 {
		t.Fatalf("%d summaries asked for", len(*later))
	}
	*now = now.Add(deskTrapWindow)
	d.summary()
	d.trap(&trapItem{source: "10.0.0.4", vars: []*trapVar{{OID: "snmpTrapOID.0", Value: "$(calc)"}}})
	want := []string{
		"SNMP Trap from 10.0.0.1 | linkDown (1.3.6.1.6.3.1.1.5.3)",
		"SnmpLens | and 4 more traps",
		"SNMP Trap from 10.0.0.4 | Check application for details.",
	}
	if got := out.all(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// An event is told as eventsStore's announce tells it: major or critical,
// not acknowledged, one every thirty seconds — the pause taken whether or
// not the settings ask — with the sound when it is asked for.
func TestAnEventIsToldOnTheDesktopAsTheWebviewTellsIt(t *testing.T) {
	d, out, now, _ := testDesk(t)
	down := events.Event{Severity: "critical", TitleKey: "events.kind.reachability.down", Params: map[string]any{"target": "10.0.0.1"},
		Summary: "10.0.0.1 is down"}
	d.event(down)
	*now = now.Add(deskEventEvery)
	d.setPrefs(deskPrefs{events: true, sound: true})
	d.event(events.Event{Severity: "minor", Summary: "minor"})
	d.event(events.Event{Severity: "major", Acked: true, Summary: "acked"})
	d.event(down)
	*now = now.Add(time.Second)
	d.event(down)
	got := out.all()
	if len(got) != 1 || !strings.HasPrefix(got[0], "Events | ") || !strings.HasSuffix(got[0], " | sound") || !strings.Contains(got[0], "10.0.0.1") {
		t.Errorf("told %v", got)
	}
}

// What the desktop shows is notifyText.js's: no control character, no CDATA
// terminator, neither character PowerShell expands, at most 256 characters
// cut between two; and a trap's OID only when it is one.
func TestANotificationsTextIsTheWebviews(t *testing.T) {
	for in, want := range map[string]string{
		"a\nb\tc\x7fd\u0085e":      "a b c d e",
		"x]]><y":                   "x] ]><y",
		"$(Invoke-Thing) `whoami`": "(Invoke-Thing) whoami",
		strings.Repeat("é", 300):   strings.Repeat("é", 256),
	} {
		if got := notificationText(in); got != want {
			t.Errorf("notificationText(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		".1.3.6.1.6.3.1.1.5.3": "1.3.6.1.6.3.1.1.5.3",
		"1.3":                  "1.3",
		"1":                    "",
		"linkDown":             "",
		"1.3.6.1; rm":          "",
	} {
		if got := trapOidText(in); got != want {
			t.Errorf("trapOidText(%q) = %q, want %q", in, got, want)
		}
	}
}

// What the page's menu switches is written into the settings, and is what the desktop
// is told by; what arrives reaches the desktop through the model, off the
// frame, a trap only while the window is not in front.
func TestTheMonitoringSwitchesTheDesktopNotifications(t *testing.T) {
	s := openMonitor(t)
	fake := &s.app.fakeMonitor
	s.u.m.changeNotify(func(n *deskPrefs) { n.traps = true })
	s.frame()
	switches := func() (on []bool) {
		for _, a := range s.u.watchActions(s.u.snapshot())[:2] {
			on = append(on, a.Icon == "check")
		}
		return on
	}
	if got := switches(); got[0] || got[1] {
		t.Fatal("the switches are on before the settings say so")
	}
	for i := range 2 {
		s.u.watchActions(s.u.snapshot())[i].do()
	}
	s.settle("the settings written", func() bool { return len(fake.asked(&fake.ranges)) == 2 })
	// Each switch writes from a goroutine of its own, so either may land
	// first; Go writes the settings one change at a time (changeSettings).
	got := fake.asked(&fake.ranges)
	sort.Strings(got)
	if strings.Join(got, ",") != "notify true,sound true" {
		t.Errorf("wrote %v", got)
	}
	s.frame()
	if got := switches(); !got[0] || !got[1] {
		t.Error("the switches do not show what was written")
	}

	crit := s.app.add(events.Event{Category: "threshold", Severity: "critical", Summary: "ifInOctets above 90"})
	s.u.m.onEvent("event:new", crit)
	s.u.m.desk.setFocused(true)
	s.u.m.onEvent("newTrap", trap("10.0.0.1", "2c", "Trap", ".1.3.6.1.6.3.1.1.5.3"))
	s.u.m.desk.setFocused(false)
	s.u.m.onEvent("newTrap", trap("10.0.0.2", "2c", "Inform", ".1.3.6.1.6.3.1.1.5.4"))
	s.settle("the desktop told", func() bool { return len(s.notes.all()) == 2 })
	want := "Events | ifInOctets above 90 | sound\nSNMP Inform from 10.0.0.2 | 1.3.6.1.6.3.1.1.5.4"
	if got := strings.Join(s.notes.all(), "\n"); got != want {
		t.Errorf("told\n%s\nwant\n%s", got, want)
	}
}
