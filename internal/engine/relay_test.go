package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/database/dbtest"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// listeningEngine is a supervision open on a directory of its own, hearing
// notifications on a port of its own.
func listeningEngine(t *testing.T, users ...snmp.V3Params) (*Engine, int) {
	t.Helper()
	eng := New(Options{DataDir: t.TempDir(), Database: dbtest.Open(t)})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	// A port found free can be taken by another program before it is listened on.
	for tries := 1; ; tries++ {
		port := freeUDPPort(t)
		if _, err := eng.StartTrapListener(snmp.TrapListenerRequest{Port: port, Users: users}); err != nil {
			t.Fatal(err)
		}
		err := eng.snmpClient.TrapListenerBound(5 * time.Second)
		if err == nil {
			return eng, port
		}
		var bind *snmp.BindError
		if tries == 5 || !errors.As(err, &bind) {
			t.Fatal(err)
		}
		t.Logf("%v; another port", err)
		eng.StopTrapListener()
	}
}

// forwardTo makes eng send every event there is to one manager.
func forwardTo(t *testing.T, eng *Engine, cfg notify.TrapConfig, secret notify.TrapSecret) notify.SinkConfig {
	t.Helper()
	cfg.Host = "127.0.0.1"
	saved, err := eng.NotifySaveSink(notify.SinkConfig{Name: "The other manager", Kind: notify.SinkTrap,
		Enabled: true, Trap: cfg, Secret: secret.String()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.NotifySaveRoute(notify.Route{Name: "everything", Enabled: true, SinkIDs: []string{saved.ID}}); err != nil {
		t.Fatal(err)
	}
	return saved
}

// journalled waits until eng holds n events of a category, and fails on more.
func journalled(t *testing.T, eng *Engine, category string, n int) []events.Event {
	t.Helper()
	var items []events.Event
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		page, err := eng.EventsQuery(events.Filter{Categories: []string{category}, Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		if items = page.Items; len(items) >= n {
			break
		}
	}
	if len(items) != n {
		t.Fatalf("%d %s events, want %d: %+v", len(items), category, n, items)
	}
	return items
}

// deliveries waits until every delivery of eng is settled, and returns them.
func deliveries(t *testing.T, eng *Engine, n int) []storage.Delivery {
	t.Helper()
	var all []storage.Delivery
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		var err error
		if all, err = eng.NotifyListDeliveries("", 100); err != nil {
			t.Fatal(err)
		}
		settled := len(all) >= n
		for _, d := range all {
			settled = settled && d.State != "pending"
		}
		if settled {
			break
		}
	}
	if len(all) != n {
		t.Fatalf("%d deliveries, want %d: %+v", len(all), n, all)
	}
	return all
}

const portDown = ".1.3.6.1.6.3.1.1.5.3"

var portDownVars = []snmp.TrapVariable{
	{Oid: "1.3.6.1.2.1.2.2.1.1.7", Type: "Integer", Value: "7"},
	{Oid: "1.3.6.1.2.1.2.2.1.2.7", Type: "OctetString", Value: "Gi0/7"},
}

// What a device sent reaches the next manager in the version it hears, and is
// journalled there as that device's, whatever the version. Nothing that is not
// a notification goes there, though the rule says everything.
func TestAReceivedTrapIsForwarded(t *testing.T) {
	for _, c := range []struct {
		name   string
		cfg    notify.TrapConfig
		secret notify.TrapSecret
	}{
		{"v1", notify.TrapConfig{Version: "v1"}, notify.TrapSecret{Community: "next"}},
		{"v2c", notify.TrapConfig{Version: "v2c"}, notify.TrapSecret{Community: "next"}},
		{"v2c inform", notify.TrapConfig{Version: "v2c", Inform: true}, notify.TrapSecret{Community: "next"}},
		{"v3", notify.TrapConfig{Version: "v3", User: "alice", SecLevel: "AuthPriv", AuthProto: "SHA", PrivProto: "AES"},
			notify.TrapSecret{AuthPass: "alice-auth-123", PrivPass: "alice-priv-123"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			here, port := listeningEngine(t)
			next, nextPort := listeningEngine(t, trapAlice)
			c.cfg.Port = nextPort
			forwardTo(t, here, c.cfg, c.secret)

			here.RecordSystemEvent(events.KindSystemListenerStarted, events.SevInfo.String(), "not a notification")
			if err := snmp.NewClient().SendTrap("127.0.0.1", port, "public", "v2c", portDown, portDownVars); err != nil {
				t.Fatal(err)
			}

			got := journalled(t, next, events.CategoryTrap, 1)[0]
			payload, err := next.EventsPayload(got.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Params["trapOid"] != strings.Trim(portDown, ".") && got.Params["trapOid"] != portDown {
				t.Errorf("it is a %v", got.Params["trapOid"])
			}
			for _, want := range []string{"Gi0/7", "127.0.0.1", ".1.3.6.1.6.3.18.1.3.0"} {
				if !strings.Contains(payload, want) {
					t.Errorf("%q is not in what arrived: %s", want, payload)
				}
			}
			if d := deliveries(t, here, 1)[0]; d.State != "sent" {
				t.Errorf("the delivery is %s: %s", d.State, d.LastError)
			}
		})
	}
}

// Two managers that forward to each other pass a notification once, and a
// device that sends to both does not have it forwarded twice.
func TestANotificationDoesNotGoRound(t *testing.T) {
	a, aPort := listeningEngine(t)
	b, bPort := listeningEngine(t)
	forwardTo(t, a, notify.TrapConfig{Version: "v2c", Port: bPort}, notify.TrapSecret{Community: "x"})
	forwardTo(t, b, notify.TrapConfig{Version: "v2c", Port: aPort}, notify.TrapSecret{Community: "x"})

	if err := snmp.NewClient().SendTrap("127.0.0.1", aPort, "public", "v2c", portDown, portDownVars); err != nil {
		t.Fatal(err)
	}
	journalled(t, b, events.CategoryTrap, 1)
	journalled(t, a, events.CategoryTrap, 2) // the device's, and b's copy of it
	time.Sleep(3 * routeFlushInterval)
	journalled(t, a, events.CategoryTrap, 2)
	journalled(t, b, events.CategoryTrap, 1)
	deliveries(t, a, 1)
	deliveries(t, b, 1)
}

// The memory of what was forwarded: a lap is recognised, the same event routed
// again is not one, and it does not last.
func TestWhatWasForwardedIsRemembered(t *testing.T) {
	var m relayMemory
	now := time.Now()
	for _, c := range []struct {
		identity, event string
		after           time.Duration
		want            bool
	}{
		{"x", "1", 0, true},
		{"x", "2", time.Second, false},
		{"x", "1", 2 * time.Second, true},
		{"y", "3", 2 * time.Second, true},
		{"x", "4", relayOnce, true},
		{"x", "5", relayOnce + time.Second, false},
	} {
		if got := m.first(c.identity, c.event, now.Add(c.after)); got != c.want {
			t.Errorf("%s in event %s after %v: %v", c.identity, c.event, c.after, got)
		}
	}
	m.first("z", "6", now.Add(10*relayOnce))
	if len(m.seen) != 1 {
		t.Errorf("%d are still remembered", len(m.seen))
	}
}

// A notification the journal no longer holds is said to be lost, once, and
// never to the manager it was for.
func TestANotificationThatCannotBeForwardedIsSaid(t *testing.T) {
	eng, _ := listeningEngine(t)
	forwardTo(t, eng, notify.TrapConfig{Version: "v2c", Port: freeUDPPort(t)}, notify.TrapSecret{Community: "x"})
	for i := range 3 {
		if err := eng.recordEvent(events.Event{Category: events.CategoryTrap, Kind: events.KindTrapReceived,
			Severity: "info", Source: "10.0.0.1", TitleKey: "k", Summary: fmt.Sprint(i)}, ""); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		page, err := eng.EventsQuery(events.Filter{Kinds: []string{events.KindSystemSinkDeadLetter}, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 1 {
			if page.Items[0].TitleKey != "events.sinkNotForwarded" || page.Items[0].Params["sink"] != "The other manager" {
				t.Errorf("said %+v", page.Items[0])
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("said %d times", len(page.Items))
		}
	}
	time.Sleep(3 * routeFlushInterval)
	if page, _ := eng.EventsQuery(events.Filter{Kinds: []string{events.KindSystemSinkDeadLetter}, Limit: 10}); len(page.Items) != 1 {
		t.Errorf("said %d times", len(page.Items))
	}
	deliveries(t, eng, 0)
}

// The credentials of a trap destination are write-only: a form sends the ones
// that change, and what is kept is nowhere but in the store.
func TestATrapDestinationKeepsItsCredentials(t *testing.T) {
	eng := New(Options{DataDir: t.TempDir()}) // its file is read below
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	cfg := notify.SinkConfig{Name: "NMS", Kind: notify.SinkTrap, Enabled: true, Redact: true,
		Template: notify.MessageTemplate{Body: "{{summary}}"},
		Trap: notify.TrapConfig{Host: "nms.example.net", Version: "v3", User: "fwd", SecLevel: "AuthPriv",
			AuthProto: "SHA256", PrivProto: "AES"}}

	missing := cfg
	missing.Secret = notify.TrapSecret{AuthPass: "AUTH-PASSPHRASE"}.String()
	if _, err := eng.NotifySaveSink(missing); err == nil || !strings.Contains(err.Error(), "priv") {
		t.Errorf("a privacy passphrase missing: %v", err)
	}

	cfg.Secret = notify.TrapSecret{AuthPass: "AUTH-PASSPHRASE", PrivPass: "PRIV-PASSPHRASE"}.String()
	saved, err := eng.NotifySaveSink(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Secret != "" || !saved.HasSecret || saved.Redact || saved.Template.Body != "" {
		t.Errorf("saved as %+v", saved)
	}

	// One of the two changed.
	saved.Secret = notify.TrapSecret{PrivPass: "NEW-PASSPHRASE"}.String()
	if saved, err = eng.NotifySaveSink(saved); err != nil {
		t.Fatal(err)
	}
	held, err := eng.sinkSecret(saved.ID)
	if got := notify.ReadTrapSecret(held); err != nil || got != (notify.TrapSecret{AuthPass: "AUTH-PASSPHRASE", PrivPass: "NEW-PASSPHRASE"}) {
		t.Errorf("kept %+v", got)
	}

	// Moved to a version whose credential it never had.
	v2c := saved
	v2c.Trap = notify.TrapConfig{Host: "nms.example.net", Version: "v2c"}
	if _, err := eng.NotifySaveSink(v2c); err == nil || !strings.Contains(err.Error(), "community") {
		t.Errorf("no community: %v", err)
	}

	// Pointed elsewhere, it goes without them.
	moved := saved
	moved.Trap.Host = "elsewhere.example.net"
	if got, err := eng.NotifySaveSink(moved); err != nil || got.HasSecret {
		t.Errorf("moved: %+v, %v", got, err)
	}

	listed, err := eng.NotifyListSinks()
	if err != nil {
		t.Fatal(err)
	}
	shown, _ := json.Marshal(listed)
	raw, err := os.ReadFile(filepath.Join(eng.dataDir, "monitoring.db"))
	if err != nil {
		t.Fatal(err)
	}
	wal, _ := os.ReadFile(filepath.Join(eng.dataDir, "monitoring.db-wal"))
	for _, secret := range []string{"AUTH-PASSPHRASE", "PRIV-PASSPHRASE", "NEW-PASSPHRASE"} {
		if strings.Contains(string(shown), secret) || strings.Contains(string(raw)+string(wal), secret) {
			t.Errorf("%s left the store", secret)
		}
	}
}

// The Test button sends a notification that says it is one, with what the form
// holds over what is stored, and refuses the listener of this very machine.
func TestTheTestReachesTheOtherManager(t *testing.T) {
	here, port := listeningEngine(t)
	next, nextPort := listeningEngine(t)
	saved := forwardTo(t, here, notify.TrapConfig{Version: "v2c", Inform: true, Port: nextPort}, notify.TrapSecret{Community: "x"})
	if err := here.NotifyTestSink(saved); err != nil {
		t.Fatal(err)
	}
	got := journalled(t, next, events.CategoryTrap, 1)[0]
	if payload, _ := next.EventsPayload(got.ID); !strings.Contains(payload, "[TEST] SnmpLens test notification") {
		t.Errorf("it carries %s", payload)
	}

	saved.Trap.Port = port
	saved.Secret = notify.TrapSecret{Community: "x"}.String()
	if err := here.NotifyTestSink(saved); err == nil || !strings.Contains(err.Error(), "own trap listener") {
		t.Errorf("sent to itself: %v", err)
	}
	if _, err := here.NotifySaveSink(saved); err == nil {
		t.Error("a destination that is this machine's own listener was saved")
	}
}
