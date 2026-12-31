package native

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
	"SnmpLens/pkg/watch"
)

// barring has the application say that these versions are off, as the header reads it.
func (s *shell) barring(off ...string) {
	s.t.Helper()
	s.app.snmpMu.Lock()
	s.app.ids.VersionsOff = off
	s.app.snmpMu.Unlock()
	s.u.m.mu.Lock()
	s.u.m.head.off, s.u.m.head.refused = snmp.VersionsOf(off), snmp.VersionsOf(off)
	s.u.m.mu.Unlock()
	s.frame()
	s.frame()
}

// refusal is what comes back of a device whose version is off.
func refusal(v string) string { return (&snmp.VersionDisabled{Version: v}).Error() }

func TestTheAllowedVersionsAreChosenInTheSettings(t *testing.T) {
	s := newShell(t, 1400)
	identifiersBench(s)
	s.app.book.List = append(s.app.book.List, app.Target{Address: "10.0.0.3", Enabled: false})
	v := s.openSnmp()
	for i := range v.versions {
		if !v.versions[i].Value {
			t.Errorf("%s is off although nobody chose it", snmp.VersionNames[i])
		}
	}
	// 127.0.0.1 has a v3 profile, 10.0.0.2 the defaults, 10.0.0.3 is asked by nobody.
	for _, c := range []struct {
		off  []string
		want int
	}{{[]string{"v1"}, 0}, {[]string{"v2c"}, 1}, {[]string{"v3"}, 1}, {[]string{"v2c", "v3"}, 2}} {
		if got := v.heldTargets(snmp.VersionsOf(c.off), "v2c"); got != c.want {
			t.Errorf("%v off: %d targets held, want %d", c.off, got, c.want)
		}
	}
	s.tick(&v.versions[0])
	s.tick(&v.versions[1])
	s.frame()
	if got := v.versionsOff().Names(); !slices.Equal(got, []string{"v1", "v2c"}) {
		t.Fatalf("unticked, %v are off", got)
	}
	s.wants("1 target uses a version that is off, and will not be asked.")
	s.tick(&v.versions[2])
	s.frame()
	s.wants("No version is allowed: SnmpLens no longer asks any device anything, and refuses every trap and INFORM.")
	s.tick(&v.versions[2])
	s.clickSave()
	s.settle("the save", func() bool { return !s.u.settings.open })
	if saves := s.app.saves(); len(saves) != 1 || !slices.Equal(saves[0].VersionsOff, []string{"v1", "v2c"}) {
		t.Fatalf("written %+v", saves)
	}
	if v = s.openSnmp(); v.versions[0].Value || v.versions[1].Value || !v.versions[2].Value {
		t.Error("opened again, the boxes are not those saved")
	}
}

// On a server of an earlier version, which would not keep them, they cannot be chosen.
func TestAnEarlierServerHasNoVersionsToChoose(t *testing.T) {
	s := newShell(t, 1400)
	identifiersBench(s)
	s.app.earlier = true
	v := s.openSnmp()
	s.frame()
	if s.shows(&v.versions[0]) {
		t.Error("a box can be ticked")
	}
}

func TestATargetThatIsNotAskedIsSaidToBe(t *testing.T) {
	s, _ := openedTargets(t, 1400)
	// Two that are asked with the defaults, in v2c, and one that is asked by nobody.
	s.app.book = &app.TargetBook{List: []app.Target{{Address: "10.0.0.2", Label: "edge", Enabled: true}, {Address: "10.0.0.3", Enabled: true}, {Address: "10.0.0.4"}}, Groups: s.app.book.Groups}
	s.u.readTargets(s.app.book)
	s.frame()
	s.u.checks = map[string]*targetCheck{
		"10.0.0.2": {TargetCheck: app.TargetCheck{At: time.Now(), Error: refusal("v2c")}},
		"10.0.0.3": {TargetCheck: app.TargetCheck{At: time.Now(), Error: "request timeout"}},
	}
	s.barring("v2c")
	want := map[string]targetState{"10.0.0.2": targetBarred, "10.0.0.3": targetBarred, "10.0.0.4": targetOff}
	for _, x := range s.app.book.List {
		if got := s.u.stateOf(x); got != want[x.Address] {
			t.Errorf("%s is said to be %d, want %d", x.Address, got, want[x.Address])
		}
	}
	s.wants("SNMP version disabled by policy")
	if got := s.u.mayAsk([]string{"10.0.0.2", "10.0.0.3"}); len(got) != 0 {
		t.Errorf("%v would be asked", got)
	}
	s.u.testTargets("10.0.0.2", "10.0.0.3")
	s.frame()
	if said := strings.Join(s.said, " "); !strings.Contains(said, "SNMP version disabled by policy: this target is asked in SNMPv2c") {
		t.Errorf("said %q", said)
	}
	// Allowed again, what is known of them is the last answer, and never that refusal.
	s.barring()
	if a, b := s.u.stateOf(s.app.book.List[0]), s.u.stateOf(s.app.book.List[1]); a != targetUntested || b != targetSilent {
		t.Errorf("allowed again: %d and %d", a, b)
	}
}

func TestARefusalIsSaidInTheWindowsWords(t *testing.T) {
	s := newShell(t, 1400)
	want := "SNMP version disabled by policy: SNMPv1 is switched off in Settings › SNMP, and nothing was sent."
	for name, got := range map[string]string{
		"a device read":   s.u.whyNot(refusal("v1")),
		"an error":        s.u.reason(&snmp.VersionDisabled{Version: "v1"}),
		"a value written": s.u.refusalSaid(refusal("v1")),
		"an operation":    s.u.whyCut(opGet, refusal("v1")),
	} {
		if got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := s.u.whyNot("request timeout"); got != "request timeout" {
		t.Errorf("another error: %q", got)
	}
	if silentWhy(refusal("v2c")) || !silentWhy("request timeout") {
		t.Error("a device that was not asked is silent, or one that was asked is not")
	}
}

// A session whose version is off waits: it is neither well nor in alert.
func TestASessionWaitsForItsVersion(t *testing.T) {
	a := storage.Session{ID: "a", Name: "Disk", Targets: []string{"10.0.0.2"}, OID: "1.3.6.1.2.1.1.3.0", IntervalMs: 10000, SnmpVersion: "v2c"}
	other := storage.Session{ID: "b", Name: "Other", Targets: []string{"10.0.0.3"}, OID: "1.3.6.1.2.1.1.3.0", IntervalMs: 10000, SnmpVersion: "v3"}
	b, f := watched(t, a, other)
	f.head.refused = snmp.VersionsOf([]string{"v2c"})
	b.follow(f, "", named(t))
	held, runs := b.of["10.0.0.2"], b.of["10.0.0.3"]
	if held == nil || held.held != "v2c" || held.cond != watch.Paused {
		t.Errorf("held: %+v", held)
	}
	if runs == nil || runs.held != "" {
		t.Errorf("v3 is allowed: %+v", runs)
	}
}

// A list to choose from does not have what is off, and begins on what may be used.
func TestAVersionThatIsOffCannotBeChosen(t *testing.T) {
	s := newShell(t, 1400)
	s.barring("v1", "v2c")
	if got := s.u.barred(s.u.off, versions); len(got) != 2 || got[0] == "" || got[1] == "" {
		t.Errorf("barred %v", got)
	}
	off := snmp.VersionsOf([]string{"v2c"})
	if got := allowed(off, "v2c", "v1", "v3"); got != "v1" {
		t.Errorf("begins on %s", got)
	}
	if got := allowed(off, "v3", "v1", "v3"); got != "v3" {
		t.Errorf("begins on %s", got)
	}
	if got := allowed(snmp.VersionsOf(snmp.VersionNames[:]), "v2c", "v1", "v3"); got != "v2c" {
		t.Errorf("with none, begins on %s", got)
	}
	if got := refusedAs(snmp.VersionsOf([]string{"v1", "v2c"})); got != "SNMPv1/v2c" {
		t.Errorf("together: %s", got)
	}
}

func TestTheTrapsTabSaysWhichVersionsAreRefused(t *testing.T) {
	s := newShell(t, 1400)
	s.u.tab.Selected = indexOf(tabTraps)
	s.barring("v1", "v2c")
	s.wants("refused by policy")
}
