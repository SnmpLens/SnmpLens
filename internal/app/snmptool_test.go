package app

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmpdiag"
)

func TestADiagnosisAsksAsWhomItIsTold(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	ops := map[string]any{"user": "ops", "secLevel": "AuthNoPriv", "authProto": "SHA", "authPass": "the-passphrase", "contextName": "vlan-3"}
	saveSettings(t, a, map[string]any{
		"targets": "10.0.0.1\n10.0.0.2:1161\n10.0.0.3\n10.0.0.4", "community": "of-all", "snmpVersion": "v1", "timeout": 4, "walkRepetitions": 30,
		"credentialProfiles": []any{map[string]any{"id": "p-ops1", "name": "Operators", "version": "v3", "v3": ops}, map[string]any{"id": "p-old1", "name": "Old", "version": "v2c", "community": "of-old"}},
		"targetOverrides": map[string]any{
			"10.0.0.2:1161": map[string]any{"profile": "p-ops1", "timeout": 9, "walkRepetitions": 10},
			"10.0.0.3":      map[string]any{"community": "of-its-own", "snmpVersion": "v2c", "port": 2161},
			"10.0.0.4":      map[string]any{"community": "kept:" + strings.Repeat("ab", 11)},
		},
	})
	typed := V3Block{User: "me", SecLevel: "NoAuthNoPriv"}
	for name, c := range map[string]struct {
		q    SNMPDiagnosis
		want snmpdiag.Request
	}{
		"a target on the defaults": {SNMPDiagnosis{Target: "10.0.0.1", Whose: "own"},
			snmpdiag.Request{Port: 161, Wait: 4 * time.Second, Walk: 30, Whose: "defaults", Version: "v1", Community: "of-all"}},
		"one with a profile": {SNMPDiagnosis{Target: "10.0.0.2:1161", Whose: "own"},
			snmpdiag.Request{Port: 1161, Wait: 9 * time.Second, Walk: 10, Whose: "profile", Name: "Operators", Version: "v3"}},
		"one with its own": {SNMPDiagnosis{Target: "10.0.0.3", Whose: "own"},
			snmpdiag.Request{Port: 2161, Wait: 4 * time.Second, Walk: 30, Whose: "own", Version: "v2c", Community: "of-its-own"}},
		"the same with a profile": {SNMPDiagnosis{Target: "10.0.0.3", Whose: "profile", Profile: "p-old1"},
			snmpdiag.Request{Port: 2161, Wait: 4 * time.Second, Walk: 30, Whose: "profile", Name: "Old", Version: "v2c", Community: "of-old"}},
		"the same with the defaults": {SNMPDiagnosis{Target: "10.0.0.3", Whose: "defaults"},
			snmpdiag.Request{Port: 2161, Wait: 4 * time.Second, Walk: 30, Whose: "defaults", Version: "v1", Community: "of-all"}},
		"an address of no list": {SNMPDiagnosis{Target: "10.9.9.9:1000", Whose: "profile", Profile: "p-old1"},
			snmpdiag.Request{Port: 1000, Wait: 4 * time.Second, Walk: 30, Whose: "profile", Name: "Old", Version: "v2c", Community: "of-old"}},
		"some that are typed": {SNMPDiagnosis{Target: "10.0.0.2:1161", Whose: "typed", Version: "v3", V3: typed},
			snmpdiag.Request{Port: 1161, Wait: 9 * time.Second, Walk: 10, Whose: "typed", Version: "v3"}},
	} {
		got, err := a.diagnosis(c.q)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		v3 := got.V3
		c.want.Target, got.V3 = c.q.Target, c.want.V3
		if got != c.want {
			t.Errorf("%s: asked as %+v, not %+v", name, got, c.want)
		}
		switch {
		case c.want.Name == "Operators":
			if v3.User != "ops" || v3.AuthPass != "the-passphrase" || v3.ContextName != "vlan-3" || v3.PrivPass != "" {
				t.Errorf("%s: the user %+v", name, v3)
			}
		case c.want.Whose == "typed" && v3.User != "me":
			t.Errorf("%s: the user %+v", name, v3)
		}
	}
	for want, q := range map[error]SNMPDiagnosis{
		ErrNoSuchTarget:  {Target: "10.0.0.9", Whose: "own"},
		ErrNoSuchProfile: {Target: "10.0.0.1", Whose: "profile", Profile: "p-gone"},
		ErrKeptThere:     {Target: "10.0.0.4", Whose: "own"},
	} {
		if r, err := a.diagnosis(q); !errors.Is(err, want) || r.Community != "" {
			t.Errorf("%+v: %+v, %v", q, r, err)
		}
	}
}

// What a diagnosis advises is a setting of the target's, and is what the next walk asks for.
func TestATargetIsDiagnosedWithWhatItHas(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Versions: []string{"v2c", "v3"}, Community: "of-the-device",
		Users: []simulator.User{{Name: "ops", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "the-passphrase"}}})
	a := &App{dataDir: t.TempDir()}
	saveSettings(t, a, map[string]any{"targets": d.Target(), "timeout": 1, "targetOverrides": map[string]any{d.Target(): map[string]any{"community": "of-the-device"}}})
	tools := (&Lifecycle{a: a}).NetTools(false)
	said := 0
	r, err := tools.DiagnoseSNMP(t.Context(), SNMPDiagnosis{Target: d.Target(), Whose: "own"}, func(snmpdiag.Report) { said++ })
	if err != nil || !r.Done || r.As.Whose != "own" || r.Device == nil || r.Device.Name != d.Name || r.Walk != 50 || said == 0 {
		t.Fatalf("%+v, %v", r, err)
	}
	if text, _ := json.Marshal(r); strings.Contains(string(text), "of-the-device") {
		t.Errorf("the community is in the report: %s", text)
	}
	n := 20
	if err := a.changeTargets(func(b *TargetBook) error { return b.Change(TargetsChange{Repetitions: &n}, d.Target()) }); err != nil {
		t.Fatal(err)
	}
	r, err = tools.DiagnoseSNMP(t.Context(), SNMPDiagnosis{Target: d.Target(), Whose: "typed", Version: "v3", V3: V3Block{User: "nobody", SecLevel: "NoAuthNoPriv"}}, nil)
	if err != nil || r.Walk != 20 || !slices.ContainsFunc(r.Findings, func(f snmpdiag.Finding) bool { return f.Code == "unknownUser" }) {
		t.Errorf("%+v, %v", r, err)
	}
}
