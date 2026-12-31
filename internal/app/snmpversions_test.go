package app

import (
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/remote"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/snmpdiag"
)

// allow has the versions that are off be those, as the SNMP section saves them.
func allow(t *testing.T, l *Lifecycle, off ...string) SnmpSaved {
	t.Helper()
	was, err := l.SnmpIdentifiers()
	if err != nil {
		t.Fatal(err)
	}
	is := was
	is.VersionsOff = snmp.VersionsOf(off).Names()
	saved, err := l.SaveSnmpIdentifiers(was, is)
	if err != nil || saved.VersionsError != "" {
		t.Fatalf("%v, %s", err, saved.VersionsError)
	}
	return saved
}

// Chosen in the settings, a version that is off is no longer spoken by this window, whose
// client reads it there, nor by the supervision, which is told.
func TestAVersionThatIsOffIsFollowedEverywhere(t *testing.T) {
	a, _ := newBindApp(t)
	l := &Lifecycle{a: a}
	d := simtest.Start(t, simulator.Device{Versions: []string{"v2c"}, Community: "secret"})
	own := snmp.NewClient()
	own.SetDisabled(a.versionsOff)
	a.snmpClient = ownDevices{own, a}
	get := func() string {
		return a.snmpClient.Get([]string{d.Target()}, "1.3.6.1.2.1.1.3.0", "secret", "v2c", 0, 2, 0, snmp.V3Params{})[0].Error
	}
	is := func(when string, want ...string) {
		t.Helper()
		want = snmp.VersionsOf(want).Names()
		there, err := a.host.DisabledVersions()
		if err != nil || !slices.Equal(there, want) || !slices.Equal(l.SnmpVersionsOff(), want) {
			t.Errorf("%s: %q are off here and %q for the supervision, not %q (%v)", when, l.SnmpVersionsOff(), there, want, err)
		}
	}
	is("nothing written")
	if said := get(); said != "" {
		t.Fatal(said)
	}
	if raw, _, _ := a.documents().get(settingsKey); strings.Contains(raw, versionsField) {
		t.Errorf("nobody chose, and it is written: %s", raw)
	}
	allow(t, l, "v2c", "v1")
	is("two off", "v1", "v2c")
	if said := get(); snmp.DisabledVersion(said) != "v2c" {
		t.Errorf("asked in v2c, it says %q", said)
	}
	if _, _, err := a.discoverCredentials("127.0.0.1/32", []string{""}, 1); err == nil || snmp.DisabledVersion(err.Error()) != "v2c" {
		t.Errorf("a discovery with the community: %v", err)
	}
	if _, err := a.diagnose(t.Context(), SNMPDiagnosis{Target: d.Target(), Whose: snmpdiag.WhoseTyped, Version: "v2c", Community: "secret"}, nil); err == nil || snmp.DisabledVersion(err.Error()) != "v2c" {
		t.Errorf("a diagnosis: %v", err)
	}

	eng := testEngine(t, a, t.TempDir(), nil)
	if there, _ := eng.DisabledVersions(); len(there) != 0 {
		t.Fatalf("another supervision has %q off", there)
	}
	if err := a.followVersions(true); err != nil {
		t.Fatal(err)
	}
	is("another supervision, told", "v1", "v2c")

	allow(t, l)
	is("allowed again")
	if said := get(); said != "" {
		t.Errorf("allowed again, %s", said)
	}
	if raw, _, _ := a.documents().get(settingsKey); !strings.Contains(raw, versionsField) {
		t.Error("that all are allowed was chosen, and is not written")
	}
}

// Whoever writes the settings whole, a backup or the classic window, allows nothing: a
// version that is off stays so, and one that was off there is off here.
func TestARestoreAllowsNoVersion(t *testing.T) {
	a, _ := newBindApp(t)
	l := &Lifecycle{a: a}
	allow(t, l, "v1")
	for _, c := range []struct{ write, off string }{
		{`{"targets":"10.0.0.1"}`, "v1"},
		{`{"targets":"10.0.0.2","snmpVersionsOff":[]}`, "v1"},
		{`{"targets":"10.0.0.3","snmpVersionsOff":["v2c","v9"]}`, "v1 v2c"},
		{`{"targets":"10.0.0.4","snmpVersionsOff":"v3"}`, "v1 v2c"},
	} {
		if err := a.StateSave(settingsKey, c.write); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(l.SnmpVersionsOff(), " "); got != c.off {
			t.Errorf("after %s, %q are off, not %q", c.write, got, c.off)
		}
		raw, _, _ := a.documents().get(settingsKey)
		if want := c.write[:strings.Index(c.write, `",`)+1]; want != "" && !strings.Contains(raw, strings.TrimPrefix(want, "{")) {
			t.Errorf("what was written is not there: %s", raw)
		}
	}
	allow(t, l)
	const plain = `{ "targets" : "10.0.0.5" }`
	if err := a.StateSave(settingsKey, plain); err != nil {
		t.Fatal(err)
	}
	if raw, _, _ := a.documents().get(settingsKey); raw != plain {
		t.Errorf("with none off, what is written is written again: %s", raw)
	}
}

// Another account of this computer, whose settings say nothing of them, opens on the
// service: what is off stays.
func TestAWindowThatSaysNothingOfTheVersionsLeavesTheService(t *testing.T) {
	a, _ := newBindApp(t)
	if err := a.host.SetDisabledVersions([]string{"v1"}); err != nil {
		t.Fatal(err)
	}
	a.svc.client = &remote.Client{}
	if err := a.followVersions(true); err != nil {
		t.Fatal(err)
	}
	if off, _ := a.host.DisabledVersions(); !slices.Equal(off, []string{"v1"}) {
		t.Errorf("%q are off", off)
	}
	if err := a.StateSave(settingsKey, `{"snmpVersionsOff":[]}`); err != nil {
		t.Fatal(err)
	}
	if err := a.followVersions(true); err != nil {
		t.Fatal(err)
	}
	if off, _ := a.host.DisabledVersions(); len(off) != 0 {
		t.Errorf("allowed by these settings, %q are off", off)
	}
}

// Settings that cannot be read say nothing new.
func TestWhatIsOffStaysWhenTheSettingsCannotBeRead(t *testing.T) {
	a, _ := newBindApp(t)
	allow(t, &Lifecycle{a: a}, "v2c")
	if off := a.versionsOff(); !off.Has("v2c") {
		t.Fatal("it is not off to begin with")
	}
	if err := a.documents().save(settingsKey, "", "{"); err != nil {
		t.Fatal(err)
	}
	if off := a.versionsOff(); !off.Has("v2c") {
		t.Error("the settings are damaged, and it is allowed")
	}
}
