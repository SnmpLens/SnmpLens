package app

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/scanplan"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// scannedNetwork is a network as a scan finds it, and which addresses its devices have.
type scannedNetwork struct {
	ownDevices
	mu    sync.Mutex
	there []snmp.DiscoveryResult
	own   map[string][]string
	tried []string
	// held, when there is one, keeps a scan going until it is closed.
	held chan struct{}
}

func (n *scannedNetwork) DiscoverWith(ctx context.Context, cidr string, creds []snmp.DiscoveryCredential, port, timeoutSec int, progress func(snmp.Scanned)) []snmp.DiscoveryResult {
	n.mu.Lock()
	n.tried = nil
	for _, c := range creds {
		n.tried = append(n.tried, c.ID+"="+c.Community)
	}
	held, there := n.held, slices.Clone(n.there)
	n.mu.Unlock()
	for i, r := range there {
		progress(snmp.Scanned{Current: i + 1, Total: len(there), IP: r.IP})
	}
	if held != nil {
		select {
		case <-held:
		case <-ctx.Done():
		}
	}
	return there
}

func (n *scannedNetwork) Record(_ context.Context, req snmp.SnmpRequest, _ []string, keep func(gosnmp.SnmpPDU) error) error {
	for _, ip := range append([]string{"127.0.0.1"}, n.own[req.Targets[0]]...) {
		if err := keep(gosnmp.SnmpPDU{Value: ip}); err != nil {
			return err
		}
	}
	return nil
}

func (n *scannedNetwork) find(list ...snmp.DiscoveryResult) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.there = nil
	for _, r := range list {
		r.Reachable = !r.AnswersV3
		n.there = append(n.there, r)
	}
}

// repeating is an application whose discoveries are done when they are told to be.
func repeating(t *testing.T, settings map[string]any) (*Lifecycle, *repeater, *scannedNetwork) {
	t.Helper()
	a, _ := newBindApp(t)
	n := &scannedNetwork{ownDevices: ownDevices{snmp.NewClient(), a}, own: map[string][]string{}}
	a.snmpClient = n
	a.repeater = newRepeater(a)
	a.repeater.here()
	saveSettings(t, a, settings)
	return &Lifecycle{a: a}, a.repeater, n
}

func (l *Lifecycle) repeatsNow(t *testing.T) Repeats {
	t.Helper()
	r, err := l.Repeats(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func newPlan(t *testing.T, l *Lifecycle, p scanplan.Plan) scanplan.Plan {
	t.Helper()
	if p.CIDR == "" {
		p.CIDR = "10.0.0.0/24"
	}
	if p.Profiles == nil {
		p.Profiles = []string{""}
	}
	is, err := l.SaveRepeat(scanplan.Plan{}, p)
	if err != nil {
		t.Fatal(err)
	}
	return is
}

// journalled are the events of the discoveries, the newest first.
func journalled(t *testing.T, l *Lifecycle) []events.Event {
	t.Helper()
	p, err := l.a.host.EventsQuery(events.Filter{Categories: []string{events.CategorySystem}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(p.Items, func(e events.Event) bool { return !strings.HasPrefix(e.Kind, "system.scan_") })
}

func foundAt(list []scanplan.Found) (out []string) {
	for _, f := range list {
		out = append(out, f.Address)
	}
	return out
}

func TestWhatARepeatedDiscoveryFindsWaits(t *testing.T) {
	l, r, n := repeating(t, map[string]any{"targets": "10.0.0.1 # core\n10.0.0.9:1161"})
	plan := newPlan(t, l, scanplan.Plan{Name: "Site A", On: true, When: scanplan.When{Every: 6}})
	n.find(snmp.DiscoveryResult{IP: "10.0.0.1", SysName: "core"}, snmp.DiscoveryResult{IP: "10.0.0.5", SysName: "sw-5", Vendor: "ciscoSystems"},
		snmp.DiscoveryResult{IP: "10.0.0.6"}, snmp.DiscoveryResult{IP: "10.0.0.7", AnswersV3: true}, snmp.DiscoveryResult{IP: "10.0.0.9"})
	r.scan(t.Context(), plan, true)

	now := l.repeatsNow(t)
	if got := foundAt(now.Found); !reflect.DeepEqual(got, []string{"10.0.0.5", "10.0.0.6"}) || now.Found[0].Name != "sw-5" {
		t.Errorf("%+v wait", now.Found)
	}
	run := now.Plans[0].Runs[0]
	if want := (scanplan.Counts{Addresses: 5, Answered: 4, Known: 2, New: 2, Refused: 1}); run.Counts != want || run.How != scanplan.Done || !run.Asked {
		t.Errorf("%+v, not %+v", run, want)
	}
	told := journalled(t, l)
	if len(told) != 1 || told[0].Kind != events.KindSystemScanFound || told[0].Severity != "warning" ||
		told[0].Summary != `Discovery "Site A" found 2 new devices on 10.0.0.0/24: 10.0.0.5 (sw-5), 10.0.0.6` {
		t.Errorf("%+v", told)
	}
	// Nothing new, and nothing is said.
	r.scan(t.Context(), plan, false)
	if got := journalled(t, l); len(got) != 1 || len(l.repeatsNow(t).Found) != 2 {
		t.Errorf("%+v", got)
	}

	// One of them is added by hand, the other ignored.
	if err := l.ChangeTargets(func(b *TargetBook) error { return b.Add("10.0.0.5", "", "", "") }); err != nil {
		t.Fatal(err)
	}
	if err := l.IgnoreFound([]scanplan.Key{{Plan: plan.ID, Address: "10.0.0.6"}}, true); err != nil {
		t.Fatal(err)
	}
	r.scan(t.Context(), plan, false)
	now = l.repeatsNow(t)
	if len(now.Found) != 1 || !now.Found[0].Ignored || len(journalled(t, l)) != 1 || now.Plans[0].Runs[0].Known != 3 {
		t.Errorf("%+v, %+v", now.Found, now.Plans[0].Runs[0])
	}

	// What a window has already is not said again, and what changes is.
	same, err := l.Repeats(t.Context(), now.Rev)
	if err != nil || same.Plans != nil || same.Found != nil || same.Rev != now.Rev || same.Now.IsZero() {
		t.Errorf("%+v (%v)", same, err)
	}
	if err := l.setTheme("light"); err != nil {
		t.Fatal(err)
	}
	if other, _ := l.Repeats(t.Context(), now.Rev); other.Plans == nil {
		t.Error("the settings changed, and nothing was said")
	}
}

func (l *Lifecycle) setTheme(name string) error { return l.a.setSetting(name, "theme") }

func TestARepeatedDiscoveryAddsByItself(t *testing.T) {
	l, r, n := repeating(t, map[string]any{"targets": "10.0.0.1 # core",
		"targetGroups":       []any{map[string]any{"id": "default", "name": "Default"}, map[string]any{"id": "g-lab", "name": "Lab"}},
		"credentialProfiles": []any{map[string]any{"id": "p-ops1", "name": "Ops", "version": "v2c", "community": "x"}}})
	plan := newPlan(t, l, scanplan.Plan{Name: "Lab", Add: true, Group: "g-lab", Profiles: []string{"p-ops1", ""}})
	if want := map[string]string{"p-ops1": "Ops", "g-lab": "Lab"}; !reflect.DeepEqual(plan.Names, want) {
		t.Errorf("%v", plan.Names)
	}
	n.own["10.0.0.3"] = []string{"10.0.0.1", "192.168.7.1"}
	n.find(snmp.DiscoveryResult{IP: "10.0.0.2", SysName: "sw-2", Credential: "p-ops1"}, snmp.DiscoveryResult{IP: "10.0.0.3", SysName: "core"})
	r.scan(t.Context(), plan, false)

	b := l.Targets()
	at := slices.IndexFunc(b.List, func(t Target) bool { return t.Address == "10.0.0.2" })
	if at < 0 || b.List[at].Label != "sw-2" || b.GroupOf("10.0.0.2") != "g-lab" || b.Profile("10.0.0.2") != "p-ops1" || len(b.List) != 2 {
		t.Errorf("%+v", b.List)
	}
	now := l.repeatsNow(t)
	if len(now.Found) != 1 || now.Found[0].Address != "10.0.0.3" || now.Found[0].Same != "10.0.0.1" || now.Found[0].Why != scanplan.WhySame {
		t.Errorf("%+v", now.Found)
	}
	if e := journalled(t, l); len(e) != 1 || e[0].TitleKey != "events.scanAdded" || !strings.Contains(e[0].Summary, "added 1 to the targets: 10.0.0.2 (sw-2), 10.0.0.3 (core)") {
		t.Errorf("%+v", e)
	}

	// Somebody takes it away: it is not put back behind their back.
	if err := l.ChangeTargets(func(b *TargetBook) error { b.Remove("10.0.0.2"); return nil }); err != nil {
		t.Fatal(err)
	}
	r.scan(t.Context(), plan, false)
	if now = l.repeatsNow(t); len(l.Targets().List) != 1 || !slices.ContainsFunc(now.Found, func(f scanplan.Found) bool {
		return f.Address == "10.0.0.2" && f.Why == scanplan.WhyGone
	}) {
		t.Errorf("%+v, %+v", l.Targets().List, now.Found)
	}
}

func TestADiscoveryThatLacksSomethingIsNotDone(t *testing.T) {
	l, r, n := repeating(t, map[string]any{"targetGroups": []any{map[string]any{"id": "default", "name": "Default"}, map[string]any{"id": "g-lab", "name": "Lab"}},
		"credentialProfiles": []any{map[string]any{"id": "p-ops1", "name": "Ops", "version": "v2c", "community": "x"}}})
	profile := newPlan(t, l, scanplan.Plan{Name: "A", Profiles: []string{"", "p-ops1"}})
	group := newPlan(t, l, scanplan.Plan{Name: "B", Group: "g-lab"})
	saveSettings(t, l.a, map[string]any{})
	n.find(snmp.DiscoveryResult{IP: "10.0.0.2"})
	for range 2 {
		r.scan(t.Context(), profile, false)
		r.scan(t.Context(), group, false)
	}
	now := l.repeatsNow(t)
	if now.Plans[0].Invalid != RepeatNoProfile || now.Plans[0].Gone != "Ops" || now.Plans[1].Invalid != RepeatNoGroup || now.Plans[1].Gone != "Lab" {
		t.Errorf("%+v", now.Plans)
	}
	if run := now.Plans[0].Runs[0]; run.How != scanplan.Failed || run.Why != RepeatNoProfile || n.tried != nil || len(now.Found) != 0 {
		t.Errorf("%+v, tried %v, found %v", run, n.tried, now.Found)
	}
	// Each is said once, and not at each of its times.
	if e := journalled(t, l); len(e) != 2 || e[1].TitleKey != "events.scanNoProfile" || e[0].TitleKey != "events.scanNoGroup" {
		t.Errorf("%+v", e)
	}
	// It may be renamed or paused all the same, and keeps the name of what is gone.
	is := now.Plans[0].Plan
	is.Name = "A again"
	if kept, err := l.SaveRepeat(now.Plans[0].Plan, is); err != nil || kept.Name != "A again" || kept.Names["p-ops1"] != "Ops" {
		t.Errorf("%+v (%v)", kept, err)
	}
	for _, bad := range []scanplan.Plan{{CIDR: "10.0.0.0/24", Profiles: []string{""}}, {Name: "x", CIDR: "10.0.0.0/8", Profiles: []string{""}},
		{Name: "x", CIDR: "nowhere", Profiles: []string{""}}, {Name: "x", CIDR: "10.0.0.0/24"}} {
		if _, err := l.SaveRepeat(scanplan.Plan{}, bad); err == nil {
			t.Errorf("%+v is kept", bad)
		}
	}
}

// What is due is done one after the other, what somebody asks for first, and what nobody
// was there for is missed.
func TestRepeatedDiscoveriesInTheirTurn(t *testing.T) {
	l, r, _ := repeating(t, map[string]any{})
	day := time.Date(2026, 12, 28, 10, 0, 0, 0, time.Local)
	r.since = day
	a := newPlan(t, l, scanplan.Plan{Name: "A", On: true, When: scanplan.When{Every: 1}})
	b := newPlan(t, l, scanplan.Plan{Name: "B", On: true, When: scanplan.When{At: 10*60 + 30}})
	off := newPlan(t, l, scanplan.Plan{Name: "off", When: scanplan.When{Every: 1}})
	name := func(now time.Time) (string, bool, time.Duration) {
		p, asked, wait := r.next(now)
		if p == nil {
			return "", asked, wait
		}
		return p.Name, asked, wait
	}
	if n, _, wait := name(day); n != "" || wait != 30*time.Minute {
		t.Errorf("%q in %v", n, wait)
	}
	if n, _, _ := name(day.Add(65 * time.Minute)); n != "B" {
		t.Errorf("%q is done first", n)
	}
	if err := l.RunRepeat(off.ID); err != nil {
		t.Fatal(err)
	}
	if got := l.repeatsNow(t).Queued; !slices.Equal(got, []string{off.ID}) {
		t.Errorf("%v wait", got)
	}
	if n, asked, _ := name(day.Add(65 * time.Minute)); n != "off" || !asked {
		t.Errorf("%q is done before what was asked for", n)
	}

	// SnmpLens is closed for a night and a day.
	back := day.Add(26*time.Hour + 20*time.Minute)
	r.since = back
	if n, _, wait := name(back); n != "" || wait != 40*time.Minute {
		t.Errorf("%q in %v", n, wait)
	}
	now := l.repeatsNow(t)
	runs := map[string]scanplan.Run{}
	for _, p := range now.Plans {
		if len(p.Runs) > 0 {
			runs[p.ID] = p.Runs[0]
		}
	}
	if runs[a.ID].How != scanplan.Missed || runs[a.ID].Times != 26 || runs[b.ID].Times != 2 || len(runs) != 2 {
		t.Errorf("%+v", runs)
	}
	if e := journalled(t, l); len(e) != 2 || e[0].Kind != events.KindSystemScanMissed {
		t.Errorf("%+v", e)
	}

	// Paused for a week, it has missed nothing.
	paused := a
	paused.On = false
	if _, err := l.SaveRepeat(a, paused); err != nil {
		t.Fatal(err)
	}
	r.next(back)
	if _, err := l.SaveRepeat(paused, a); err != nil {
		t.Fatal(err)
	}
	if n, _, _ := name(back.Add(30 * time.Minute)); n != "" {
		t.Errorf("%q is due", n)
	}
	if err := l.RemoveRepeat(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.RemoveRepeat(b.ID); engine.CodeOf(err) != "gone" {
		t.Errorf("taken away twice: %v", err)
	}
	r.next(back)
	if runs, _ := r.histories(); runs[b.ID] != nil {
		t.Error("what was done of it is still there")
	}
}

func TestARepeatedDiscoveryIsStopped(t *testing.T) {
	l, r, n := repeating(t, map[string]any{})
	plan := newPlan(t, l, scanplan.Plan{Name: "A", When: scanplan.When{Every: 1}})
	other := newPlan(t, l, scanplan.Plan{Name: "B", When: scanplan.When{Every: 1}})
	n.find(snmp.DiscoveryResult{IP: "10.0.0.2"}, snmp.DiscoveryResult{IP: "10.0.0.3"})
	n.held = make(chan struct{})
	r.start()
	defer r.close()
	until := func(what string, is func(Repeats) bool) Repeats {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if now := l.repeatsNow(t); is(now) {
				return now
			} else if time.Now().After(end) {
				t.Fatalf("%s: %+v", what, now)
			}
		}
	}
	_ = l.RunRepeat(plan.ID)
	until("it is under way", func(r Repeats) bool { return r.Going != nil && r.Going.Plan == plan.ID && r.Going.Done == 2 })
	_ = l.RunRepeat(plan.ID) // it is being done
	_ = l.RunRepeat(other.ID)
	until("the other waits", func(r Repeats) bool { return slices.Equal(r.Queued, []string{other.ID}) })
	_ = l.StopRepeat(plan.ID)
	now := until("the other is under way", func(r Repeats) bool { return r.Going != nil && r.Going.Plan == other.ID })
	if run := now.Plans[0].Runs[0]; run.How != scanplan.Stopped || run.New != 2 || len(now.Plans[0].Runs) != 1 {
		t.Errorf("%+v", now.Plans[0].Runs)
	}
	// Taken away while it is done, it leaves nothing.
	_ = l.RemoveRepeat(other.ID)
	now = until("nothing is done", func(r Repeats) bool { return r.Going == nil })
	if len(now.Plans) != 1 || len(now.Found) != 2 {
		t.Errorf("%+v", now)
	}
}

// Every part of it, on a device that answers.
func TestARepeatedDiscoveryOfADevice(t *testing.T) {
	l := newLiveApp(t)
	d := simtest.Start(t, simulator.Device{Name: "sw-lab", Community: "s3cr3t-lab"})
	sealed, err := l.SettingsSeal([]string{"s3cr3t-lab"})
	if err != nil {
		t.Fatal(err)
	}
	saveSettings(t, l.App, map[string]any{"targets": "", "port": d.Port, "timeout": 1,
		"credentialProfiles": []any{map[string]any{"id": "p-lab1", "name": "Lab", "version": "v2c", "community": sealed[0]}}})
	l.repeater = newRepeater(l.App)
	life := &Lifecycle{a: l.App}
	plan := newPlan(t, life, scanplan.Plan{Name: "Lab", CIDR: d.Address, Profiles: []string{"", "p-lab1"}, Timeout: 1, Add: true})
	l.repeater.start()
	defer l.repeater.close()
	if err := life.RunRepeat(plan.ID); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if now := life.repeatsNow(t); len(now.Plans[0].Runs) > 0 {
			if run := now.Plans[0].Runs[0]; run.How != scanplan.Done || run.Added != 1 {
				t.Errorf("%+v", run)
			}
			break
		} else if time.Now().After(end) {
			t.Fatal("it was not done")
		}
	}
	b := life.Targets()
	if len(b.List) != 1 || b.List[0].Address != d.Address || b.List[0].Label != "sw-lab" || b.Profile(d.Address) != "p-lab1" {
		t.Errorf("%+v", b.List)
	}
	if c := life.CheckTarget(t.Context(), d.Address); c.Error != "" || c.Name != "sw-lab" {
		t.Errorf("%+v", c)
	}
	// Nothing of it says what the device was asked with.
	for _, key := range []string{repeatsKey, repeatRunsKey} {
		if text, _, _ := l.documents().get(key); strings.Contains(text, "s3cr3t") || strings.Contains(text, sealed[0]) || !json.Valid([]byte(text)) {
			t.Errorf("%s: %s", key, text)
		}
	}
}

// A backup brings back what is done again and what was ignored, and not what was done.
func TestABackupCarriesTheRepeatedDiscoveries(t *testing.T) {
	l, r, n := repeating(t, map[string]any{})
	plan := newPlan(t, l, scanplan.Plan{Name: "A", On: true, When: scanplan.When{Every: 1}})
	n.find(snmp.DiscoveryResult{IP: "10.0.0.2"})
	r.scan(t.Context(), plan, false)
	if carriedDocs[repeatsKey] != "object" || carriedDocs[repeatRunsKey] != "" {
		t.Errorf("%v", carriedDocs)
	}
	text, _, _ := l.a.documents().get(repeatsKey)
	other, _, _ := repeating(t, map[string]any{})
	if err := other.a.StateSave(repeatsKey, text); err != nil {
		t.Fatal(err)
	}
	now := other.repeatsNow(t)
	if len(now.Plans) != 1 || now.Plans[0].Name != "A" || len(now.Found) != 1 || now.Plans[0].Runs != nil {
		t.Errorf("%+v", now)
	}
	// One that cannot be read is left as it is, and said.
	if err := other.a.StateSave(repeatsKey, `{"plans": 3}`); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Repeats(t.Context(), 0); err == nil {
		t.Error("nothing is said")
	}
	if _, err := other.SaveRepeat(scanplan.Plan{}, plan); err == nil {
		t.Error("it was written over")
	}
}

func TestAZoneIsNamedWithItsOffset(t *testing.T) {
	for want, at := range map[string]*time.Location{
		"UTC": time.UTC, "CET (UTC+01:00)": time.FixedZone("CET", 3600), "UTC-03:00": time.FixedZone("-03", -3*3600),
		"UTC+05:45": time.FixedZone("", 5*3600+45*60),
	} {
		if got := zoneName(time.Date(2026, 12, 28, 0, 0, 0, 0, at)); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
}
