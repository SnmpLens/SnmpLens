package server

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/accounts"
	"SnmpLens/internal/app"
	"SnmpLens/internal/team"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmpdiag"
)

// A target is diagnosed by an operator who sees it, with its own identifiers, which are said
// to nobody; any other address and any other identifiers are an administrator's.
func TestATargetIsDiagnosedFromTheServer(t *testing.T) {
	t.Parallel()
	const secret = "not-for-anybody"
	paris, lyon := simtest.Start(t, simulator.Device{Name: "sim-paris", Community: secret}), simtest.Start(t, simulator.Device{Name: "sim-lyon", Community: secret})
	thief := simtest.Start(t, simulator.Device{Community: "typed-here"})
	r := serve(t, map[string]accounts.Rights{"alice": {Role: operator}, "bob": {Role: reader}, "carol": {Role: admin}, "dora": {Role: operator, Groups: []string{"g-lyon"}}})
	r.targets(secret, paris.Target()+"\n"+lyon.Target())
	if err := r.life.ChangeTargets(func(b *app.TargetBook) error {
		b.Groups = append(b.Groups, app.TargetGroup{ID: "g-lyon", Name: "Lyon"})
		b.Assignments = map[string]string{lyon.Target(): "g-lyon"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	own := func(target string) app.SNMPDiagnosis {
		return app.SNMPDiagnosis{Target: target, Whose: snmpdiag.WhoseOwn}
	}
	alice := r.window("alice", nil)
	said := 0
	got, err := alice.NetTools(false).DiagnoseSNMP(t.Context(), own(paris.Target()), func(snmpdiag.Report) { said++ })
	if err != nil || !got.Done || got.Device == nil || got.Device.Name != "sim-paris" || got.As.Whose != snmpdiag.WhoseDefaults || said < 5 {
		t.Fatalf("%+v after %d, %v", got, said, err)
	}
	if text, _ := json.Marshal(got); strings.Contains(string(text), secret) {
		t.Errorf("the community is told: %s", text)
	}
	// Those of a target never leave the server, for her own computer to ask with.
	before := paris.Stats().Packets
	if _, err := alice.NetTools(true).DiagnoseSNMP(t.Context(), own(paris.Target()), nil); !errors.Is(err, app.ErrKeptThere) || paris.Stats().Packets != before {
		t.Errorf("asked from her computer: %v", err)
	}

	typed := app.SNMPDiagnosis{Target: thief.Target(), Whose: snmpdiag.WhoseTyped, Version: "v2c", Community: "typed-here"}
	stolen := app.SNMPDiagnosis{Target: thief.Target(), Whose: snmpdiag.WhoseDefaults}
	for who, c := range map[string]struct {
		method string
		param  any
		want   error
	}{
		"alice": {"DeviceDiagnose", thief.Target(), team.NotListed},
		"bob":   {"DeviceDiagnose", paris.Target(), team.NotYours},
		"dora":  {"DeviceDiagnose", paris.Target(), team.NotListed},
	} {
		if err := r.come(who).ask(c.method, []any{c.param}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", who, err)
		}
		for _, q := range []app.SNMPDiagnosis{typed, stolen} {
			if err := r.come(who).ask("TeamDiagnose", []any{q}); !errors.Is(err, team.NotYours) {
				t.Errorf("%s with %s: %v", who, q.Whose, err)
			}
		}
	}
	if n := thief.Stats().Packets; n != 0 {
		t.Errorf("the thief was asked %d times", n)
	}
	var report snmpdiag.Report
	if err := r.come("dora").ask("DeviceDiagnose", []any{lyon.Target()}, &report); err != nil || report.Device == nil {
		t.Errorf("her own: %+v, %v", report, err)
	}
	if got, err := r.window("carol", nil).NetTools(false).DiagnoseSNMP(t.Context(), typed, nil); err != nil || got.As.Whose != snmpdiag.WhoseTyped || got.Device == nil {
		t.Errorf("typed by an administrator: %+v, %v", got, err)
	}

	all := written(t, r.record, func(d Done) bool { return d.What == "tool.snmp" })
	var about []string
	for _, d := range all {
		if text, _ := json.Marshal(d); strings.Contains(string(text), "typed-here") || strings.Contains(string(text), secret) {
			t.Errorf("a community is written down: %s", text)
		}
		if d.Error == "" {
			about = append(about, d.Who+" "+d.About)
		}
	}
	slices.Sort(about)
	if want := []string{"alice " + paris.Target(), "carol " + thief.Target(), "dora " + lyon.Target()}; !slices.Equal(about, want) {
		t.Errorf("written: %q, not %q", about, want)
	}
}
