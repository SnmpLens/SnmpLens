package app

import (
	"strings"
	"testing"

	"SnmpLens/pkg/simulator"
)

// The window makes a simulated device a target as addDeviceAsTarget does
// (tests/simulator.test.mjs): by its address at 161 and with its port
// otherwise, named after it, listed once, asked in its most secure version
// with the identifiers that write when it has any.
func TestASimulatedDeviceBecomesATargetAsInTheWebview(t *testing.T) {
	a := newBackupApp(t)
	l := &Lifecycle{a: a}
	if err := a.StateSave("settings", `{"targets":"10.0.0.1 # router","community":"default-community","snmpVersion":"v2c"}`); err != nil {
		t.Fatal(err)
	}
	opened := func(target string) identity {
		t.Helper()
		id, err := a.open(targetIdentity(a.loadSettings(), target))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	save := func(d simulator.Device) string {
		t.Helper()
		saved, err := a.SimulatorSaveDevice(d)
		if err != nil {
			t.Fatal(err)
		}
		return saved.ID
	}

	own := simDevice()
	own.Port = 161
	own.Users = []simulator.User{
		{Name: "ops", SecLevel: "AuthPriv", AuthProto: "SHA256", AuthPass: "auth-s3cr3t", PrivProto: "AES", PrivPass: "priv-s3cr3t"},
		{Name: "monitor", SecLevel: "AuthNoPriv", AuthProto: "SHA", AuthPass: "monitor-pass", Write: true},
	}
	id := save(own)
	got, err := l.AddSimulatedTarget(id)
	if err != nil || got != (SimulatedTarget{Target: "127.0.0.2", Version: "v3", Added: true}) {
		t.Fatalf("added %+v %v", got, err)
	}
	if e := opened("127.0.0.2"); e.SnmpVersion != "v3" || e.V3.User != "monitor" || e.V3.AuthPass != "monitor-pass" || e.Port != 161 {
		t.Errorf("resolved to %+v", e)
	}
	if again, _ := l.AddSimulatedTarget(id); again.Added {
		t.Error("a device added twice is listed twice")
	}
	book := a.targetBook()
	if n := len(book.List); n != 2 || book.List[0].Address != "10.0.0.1" || book.List[1].Label != "srv-01" {
		t.Errorf("listed %+v", book.List)
	}
	if docs, _ := a.StateLoad(); strings.Contains(docs["settings"], "monitor-pass") {
		t.Error("a passphrase written in the clear")
	}

	mac := simDevice()
	mac.Name, mac.Address, mac.Port, mac.Versions, mac.Users = "mac-1", "127.0.0.1", 1161, []string{"v2c"}, nil
	got, err = l.AddSimulatedTarget(save(mac))
	if err != nil || got.Target != "127.0.0.1:1161" || got.Version != "v2c" {
		t.Fatalf("added %+v %v", got, err)
	}
	if e := opened("127.0.0.1:1161"); e.Port != 1161 || e.Community != "wr1te-s3cr3t" {
		t.Errorf("resolved to %+v", e)
	}
	if ov := a.targetBook().override("127.0.0.1:1161"); ov["port"] != nil {
		t.Errorf("a port the target names overridden: %s", ov["port"])
	}
}
