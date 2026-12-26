// Package demo is what SnmpLens holds when it runs in a browser
// (design/wasm-demo.md): a bench of simulated devices on the page's own
// network, cabled to each other, each one a target, the switches and the
// server watched by the presets SnmpLens ships, and a few requests already in
// the history — so that every tab has something true to show from the first
// frame, read from the devices by the application's own code.
//
// It is made through the methods the window calls, as a person would make it,
// and nothing here is a fixture: a walk of the access switch is the simulator
// answering pkg/snmp, as it is on the desktop.
package demo

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/pkg/datadir"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/storage"
)

// Bench is where the bench's devices answer and where they send their
// notifications.
type Bench struct {
	// At is the address and port the i-th device answers on.
	At func(i int) (address string, port int)
	// Traps is the port SnmpLens listens for notifications on; 0 sends none.
	Traps int
}

// Browser is the bench in a page: every device on port 161 of an address of
// its own, the notifications to 162, as on a network. The page's network is
// Go's own, in memory, so nothing needs the privilege those ports want.
var Browser = Bench{
	At:    func(i int) (string, int) { return fmt.Sprintf("127.0.0.%d", i+2), 161 },
	Traps: 162,
}

// Seed is Started for the browser: the bench made on Browser, once. The page
// keeps what the application writes between visits (design/wasm-demo.md), so
// a bench made before is there already, as the visitor left it, and comes
// back up as a desktop's does at its next start: the devices set to start
// with SnmpLens, the trap listener and the sessions that were running, as
// Make set them. It says which, for the page's check.
func Seed(a *app.App, l *app.Lifecycle) (made bool) {
	dir, _ := datadir.Default()
	marker := filepath.Join(dir, madeName)
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	// The window says what it is once; the page says it instead.
	if err := errors.Join(l.SetWelcomed(), Make(a, l, Browser)); err != nil {
		log.Printf("demo: %v", err)
	}
	if err := os.WriteFile(marker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		log.Printf("demo: %v", err)
	}
	return true
}

// madeName is the file beside the database that says the bench was made.
const madeName = "demo-bench-made"

// device is one device of the bench.
type device struct {
	name, model string
	location    string
	// v3 says the device also answers SNMPv3, as ops.
	v3 bool
	// notifies says it sends its notifications to SnmpLens.
	notifies bool
}

var devices = []device{
	{name: "core-01", model: "cisco-catalyst-9300", location: "Server room, rack A2"},
	{name: "sw-floor-2", model: "cisco-catalyst-24", location: "Floor 2, wiring closet", notifies: true},
	{name: "sw-floor-3", model: "aruba-2930f-24", location: "Floor 3, wiring closet"},
	{name: "phone-3-18", model: "ip-phone", location: "Floor 3, desk 18"},
	{name: "srv-web-01", model: "linux-server", location: "Server room, rack A4", v3: true, notifies: true},
	{name: "edge-rtr-01", model: "cisco-isr-4331", location: "Server room, rack A1"},
	{name: "ups-01", model: "apc-smart-ups", location: "Server room, rack A1"},
	{name: "nas-01", model: "synology-nas", location: "Server room, rack A3"},
}

// cables join the devices by name and port, as TestABenchIsMappedAsOneNetwork
// cables its own: the access switches on the core's uplinks, the phone behind
// the Aruba, the server behind the Catalyst.
var cables = [][4]string{
	{"sw-floor-2", "Gi0/1", "core-01", "Te1/1/1"},
	{"sw-floor-3", "25", "core-01", "Te1/1/2"},
	{"phone-3-18", "eth0", "sw-floor-3", "18"},
	{"srv-web-01", "eth0", "sw-floor-2", "Fa0/1"},
}

// presets are the bundled presets bound, by device.
var presets = []struct{ device, file string }{
	{"sw-floor-2", "switch-drawing.json"},
	{"core-01", "cisco-generic.json"},
	{"srv-web-01", "host-resources.json"},
	{"ups-01", "ups.json"},
}

// The server's processors, which the Monitor tab watches with a band their
// load crosses now and then.
const (
	cpu0 = "1.3.6.1.2.1.25.3.3.1.2.196608"
	cpu1 = "1.3.6.1.2.1.25.3.3.1.2.196609"
)

// user is the SNMPv3 user a device answering v3 answers as.
var user = simulator.User{Name: "ops", SecLevel: "AuthPriv", AuthProto: "SHA256", AuthPass: "demo-auth-pass",
	PrivProto: "AES", PrivPass: "demo-priv-pass", Write: true}

// Make makes the bench in a, a step after another. A step that fails is
// reported and the others are made all the same: a demo missing one thing is
// worth more than none.
func Make(a *app.App, l *app.Lifecycle, b Bench) error {
	var errs []error
	fail := func(what string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", what, err))
		}
	}
	if b.Traps != 0 {
		// A server listens from its start, on the port of its settings where the system
		// lets it have that: any program may on Windows.
		if l.TrapListenerRunning() {
			a.StopTrapListener()
		}
		_, err := l.ListenForTraps()
		fail("trap listener", err)
	}
	// What a start brings back, as Settings > Service sets it: the trap
	// listener, and the sessions running when the page was left.
	cfg := a.ServiceGetConfig()
	cfg.AutoStartTrapListener = b.Traps != 0
	if b.Traps != 0 {
		cfg.TrapPort = b.Traps
	}
	cfg.AutoResumeMonitors = true
	_, err := a.ServiceSetConfig(cfg)
	fail("service", err)

	ids := map[string]string{}
	for i, d := range devices {
		address, port := b.At(i)
		dev := simulator.Device{Name: d.name, Model: d.model, Address: address, Port: port,
			Versions: []string{"v1", "v2c"}, Community: "public", WriteCommunity: "private",
			Location: d.location, Contact: "noc@example.net", AutoStart: true}
		if d.v3 {
			dev.Versions = append(dev.Versions, "v3")
			dev.Users = []simulator.User{user}
		}
		if d.notifies && b.Traps != 0 {
			dev.Traps = simulator.Traps{OnStart: true, OnAuthFailure: true,
				Destinations: []simulator.Destination{{Host: "127.0.0.1", Port: b.Traps, Version: "v2c", Community: "public"}},
				Schedules:    []simulator.Schedule{{Every: 90, Irregular: true}}}
		}
		saved, err := a.SimulatorSaveDevice(dev)
		if err != nil {
			fail(d.name, err)
			continue
		}
		ids[d.name] = saved.ID
	}
	for i, c := range cables {
		if ids[c[0]] == "" || ids[c[2]] == "" {
			continue
		}
		_, err := a.SimulatorConnect(simulator.Link{
			A: simulator.LinkEnd{Device: ids[c[0]], Port: c[1]},
			B: simulator.LinkEnd{Device: ids[c[2]], Port: c[3]},
		})
		fail(fmt.Sprintf("cable %d", i+1), err)
	}

	// The list a first start offers, this machine, answers nothing here.
	fail("targets", l.ChangeTargets(func(b *app.TargetBook) error {
		b.Remove("127.0.0.1")
		return nil
	}))
	targets := map[string]string{}
	for _, d := range devices {
		id := ids[d.name]
		if id == "" {
			continue
		}
		if err := a.SimulatorStartDevice(id); err != nil {
			fail(d.name, err)
			continue
		}
		t, err := l.AddSimulatedTarget(id)
		if err != nil {
			fail(d.name, err)
			continue
		}
		targets[d.name] = t.Target
	}

	for _, p := range presets {
		if targets[p.device] == "" {
			continue
		}
		_, err := l.BindPreset(p.file, targets[p.device])
		fail(p.file, err)
	}
	if srv := targets["srv-web-01"]; srv != "" {
		band := 40.0
		_, err := l.StartPolling(app.PollForm{Name: "Web server load", OIDs: []string{cpu0, cpu1},
			Targets: []string{srv}, IntervalMs: 5000, Version: "v2c",
			Thresholds: map[string]*storage.Thresholds{
				cpu0: {Max: &band, AlertEnabled: true},
				cpu1: {Max: &band, AlertEnabled: true},
			}})
		fail("polling", err)
	}

	// A few requests in the history, as a morning's first ones.
	for _, op := range []app.Operation{
		{Kind: app.OpGet, OID: "1.3.6.1.2.1.1.1.0"},
		{Kind: app.OpWalk, OID: "1.3.6.1.2.1.1"},
	} {
		_, err := l.RunOperation(op, nil)
		fail(op.Kind, err)
	}
	return errors.Join(errs...)
}
