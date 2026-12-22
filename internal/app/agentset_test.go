package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"SnmpLens/internal/agent"
	"SnmpLens/pkg/mib"
	"SnmpLens/pkg/secrets"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// A value proposed is written by the window, and only while the person allows
// it, on a device they granted.
func TestAProposedValueIsWrittenByTheWindowAlone(t *testing.T) {
	dir := t.TempDir()
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Community: "public", WriteCommunity: "private"})
	other := simtest.Start(t, simulator.Device{Community: "public", WriteCommunity: "private"})
	if err := os.CopyFS(filepath.Join(dir, "mibs"), os.DirFS("../../mibs")); err != nil {
		t.Fatal(err)
	}
	doc, _ := json.Marshal(map[string]any{"community": "private", "targets": d.Target() + " # Core switch\n" + other.Target() + "\n"})
	if err := os.MkdirAll(filepath.Join(dir, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state", "settings.state"), doc, 0o600); err != nil {
		t.Fatal(err)
	}
	allow := func(writes bool, targets ...string) {
		t.Helper()
		if _, err := agent.Change(dir, func(a *agent.Access) { a.Enabled, a.Writes, a.Targets = true, writes, targets }); err != nil {
			t.Fatal(err)
		}
	}
	sec, err := secrets.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{configDir: dir, secrets: sec, persistentMibDir: filepath.Join(dir, "mibs"), snmpClient: snmp.NewClient()}
	a.mibService = mib.NewService(a.persistentMibDir)
	testEngine(t, a, dir, nil)
	l := &Lifecycle{a: a}
	r := NewAgentReader(dir)
	ctx := context.Background()
	propose := func(object, value string) agent.SetProposal {
		return agent.SetProposal{Target: "Core switch", Changes: []agent.SetChange{{Object: object, Value: value}}}
	}
	read := func(oid string) string {
		t.Helper()
		res, err := r.Get(ctx, d.Target(), []string{oid})
		if err != nil {
			t.Fatal(err)
		}
		return rawValue(res.Results[oid])
	}
	const contact, admin = "1.3.6.1.2.1.1.4.0", "1.3.6.1.2.1.2.2.1.7.3"

	// Off, which is how it is until it is switched on.
	allow(false, d.Target())
	if _, err := r.CheckSet(ctx, propose("sysContact", "me")); !errors.Is(err, ErrWritesOff) {
		t.Fatalf("while it is off, the agent is answered %v", err)
	}
	if _, err := r.MIBs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := l.PlanSet(propose("sysContact", "me")); !errors.Is(err, ErrWritesOff) {
		t.Errorf("while it is off, the window plans: %v", err)
	}
	if err := l.SendSet(SetPlan{Target: d.Target(), Changes: []PlannedSet{{OID: contact, Value: "me", Type: "OctetString"}}}); !errors.Is(err, ErrWritesOff) {
		t.Errorf("while it is off, the window sends: %v", err)
	}

	allow(true, d.Target())
	before := read(contact)
	in := agent.SetProposal{Target: "Core switch", Changes: []agent.SetChange{{Object: "sysContact", Value: "ops@example.com"}, {Object: "ifAdminStatus.3", Value: "down"}}}
	plan, err := r.CheckSet(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if read(contact) != before {
		t.Fatal("the agent's process wrote it")
	}
	mine, err := l.PlanSet(in)
	if err != nil || !slices.Equal(mine.Changes, plan.Changes) || mine.Target != d.Target() || mine.Label != "Core switch" {
		t.Errorf("the window plans %+v (%v), the agent %+v", mine, err, plan)
	}
	if c := mine.Changes; c[0].Current != before || c[1] != (PlannedSet{Name: "ifAdminStatus.3", OID: admin, Value: "2", Type: "Integer", Shown: "down(2)", Current: "up(1)"}) {
		t.Errorf("the plan: %+v", c)
	}
	if read(contact) != before {
		t.Fatal("planning wrote it")
	}
	if err := l.SendSet(mine); err != nil {
		t.Fatal(err)
	}
	if got, st := read(contact), read(admin); got != "ops@example.com" || st != "2" {
		t.Errorf("written: %q, %s", got, st)
	}
	if h, err := a.LoadHistory(); err != nil || len(h) != 2 || h[0]["operation"] != "SET" || h[0]["success"] != true {
		t.Errorf("the history: %v (%v)", h, err)
	}

	for what, p := range map[string]agent.SetProposal{
		"cannot be written":    propose("sysUpTime.0", "3"),
		"which row":            propose("ifAdminStatus", "down"),
		"not a value of":       propose("ifAdminStatus.3", "sideways"),
		"no object that can":   propose("ifTable", "1"),
		"nothing to write":     {Target: "Core switch"},
		"written twice":        {Target: "Core switch", Changes: []agent.SetChange{{Object: "sysName", Value: "a"}, {Object: "sysName.0", Value: "b"}}},
		"not one the person":   {Target: other.Target(), Changes: []agent.SetChange{{Object: "sysName", Value: "a"}}},
		"neither an OID nor a": propose("noSuchThing.0", "1"),
	} {
		if _, err := r.CheckSet(ctx, p); err == nil || !strings.Contains(err.Error(), what) {
			t.Errorf("%+v is answered %v, want %q", p, err, what)
		}
		if _, err := l.PlanSet(p); err == nil {
			t.Errorf("the window plans %+v", p)
		}
	}
	// Taken back between the card and the button.
	allow(true)
	if err := l.SendSet(mine); !errors.Is(err, ErrNotGranted) {
		t.Errorf("sent to a target taken back: %v", err)
	}
}

func rawValue(r *snmp.Result) string {
	if r == nil {
		return "nothing"
	}
	b, _ := json.Marshal(r.Value)
	return strings.Trim(string(b), `"`)
}
