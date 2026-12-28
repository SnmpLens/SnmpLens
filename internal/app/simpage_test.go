package app

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"SnmpLens/internal/engine"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/monitor"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

const (
	simFan3  = ".1.3.6.1.4.1.232.6.2.6.7.1.9.0.3"
	simInlet = ".1.3.6.1.4.1.232.6.2.6.8.1.4.0.1"
	simFan3K = "fan.3"
)

func simServer() simulator.Device {
	return simulator.Device{Name: "srv-hpe-01", Model: "hpe-ilo5", Versions: []string{"v2c"}, Community: "public"}
}

func onPage(t *testing.T, l *Lifecycle, id string) simulator.DevicePage {
	t.Helper()
	p, err := l.SimulatedPage(id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func pageControl(t *testing.T, p simulator.DevicePage, key string) simulator.PageControl {
	t.Helper()
	i := slices.IndexFunc(p.Controls, func(c simulator.PageControl) bool { return c.Key == key })
	if i < 0 {
		t.Fatalf("the page has no %q", key)
	}
	return p.Controls[i]
}

func simInt(t *testing.T, d SimulatedDevice, oid string) int {
	t.Helper()
	return simIntAs(t, d, "public", oid)
}

func simIntAs(t *testing.T, d SimulatedDevice, community, oid string) int {
	t.Helper()
	n, _ := simGet(t, d, community, oid).Value.(int)
	return n
}

// What is set on the page is answered at once, by the device that runs, and is
// there again when it starts once it was kept: running or not, and through an
// edit, which knows nothing of it.
func TestASimulatedDeviceIsSetFromItsPage(t *testing.T) {
	a := modelApp(t)
	l := &Lifecycle{a: a}
	d := startSimulated(t, a, simServer())
	boots := listedDevice(a, d.ID).EngineBoots
	if err := l.SetSimulatedControl(d.ID, "inlet", 31, false); err != nil {
		t.Fatal(err)
	}
	if err := l.SetSimulatedControl(d.ID, simFan3K, 4, false); err != nil {
		t.Fatal(err)
	}
	if fan := simInt(t, d, simFan3); fan != 4 {
		t.Errorf("the fan answers %d", fan)
	}
	if n := simInt(t, d, simInlet); n < 29 || n > 33 {
		t.Errorf("the air answers %d °C", n)
	}
	if again := newSimulatorService(filepath.Dir(a.sim.path)); len(again.devices[0].Controls) != 0 {
		t.Errorf("a slider being drawn is written: %v", again.devices[0].Controls)
	}
	if err := l.SetSimulatedControl(d.ID, "inlet", 33, true); err != nil {
		t.Fatal(err)
	}
	again := newSimulatorService(filepath.Dir(a.sim.path))
	if c := again.devices[0].Controls; len(c) != 2 || c["inlet"] != 33 || c[simFan3K] != 4 {
		t.Errorf("kept: %v", c)
	}
	now := listedDevice(a, d.ID)
	if now.EngineBoots != boots || !now.Running || now.Adjusted != 2 {
		t.Errorf("set: %+v", now)
	}

	edit := simServer()
	edit.ID, edit.Address, edit.Port, edit.Location = d.ID, d.Address, d.Port, "Rack 4"
	if _, err := a.SimulatorSaveDevice(edit); err != nil {
		t.Fatal(err)
	}
	if fan := simInt(t, d, simFan3); fan != 4 {
		t.Errorf("edited, the fan answers %d", fan)
	}
	if err := a.SimulatorStopDevice(d.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.SetSimulatedControl(d.ID, "fan.1", 3, true); err != nil {
		t.Fatal(err)
	}
	p := onPage(t, l, d.ID)
	if c := pageControl(t, p, "fan.1"); c.Value != 3 || !p.Changed {
		t.Errorf("stopped, the page has %+v", c)
	}
	if err := l.BreakSimulated(d.ID, "fan-stopped", 1); err == nil {
		t.Error("a device that is stopped broke down")
	}
	if err := l.RestoreSimulated(d.ID); err != nil {
		t.Fatal(err)
	}
	if p := onPage(t, l, d.ID); p.Changed || listedDevice(a, d.ID).Adjusted != 0 {
		t.Error("put back as it was, the device is still changed")
	}
	if err := l.SetSimulatedControl(d.ID, "fan.9", 3, true); err == nil {
		t.Error("a fan the device has not was set")
	}

	// Another model has other things to set.
	if err := l.SetSimulatedControl(d.ID, "fan.1", 3, true); err != nil {
		t.Fatal(err)
	}
	edit.Model = "linux-server"
	if _, err := a.SimulatorSaveDevice(edit); err != nil {
		t.Fatal(err)
	}
	if p := onPage(t, l, d.ID); listedDevice(a, d.ID).Adjusted != 0 || len(p.Controls) != 0 {
		t.Errorf("made another model, it keeps %d of what it was set to", listedDevice(a, d.ID).Adjusted)
	}
}

// A breakdown made on the page goes into the person's own copy of a model that
// comes with SnmpLens; the device goes on running, as that copy; a second one
// goes into the same copy, from another device too.
func TestABreakdownIsKeptInAPersonsOwnModel(t *testing.T) {
	a := modelApp(t)
	l := &Lifecycle{a: a}
	one := startSimulated(t, a, simServer())
	if err := l.SetSimulatedControl(one.ID, "inlet", 30, true); err != nil {
		t.Fatal(err)
	}
	boots := listedDevice(a, one.ID).EngineBoots
	draft := simulator.BreakdownDraft{Name: "Dust", Choose: "fans", Steps: []simulator.BreakdownStep{
		{Set: map[string]simulator.BreakdownValue{"cpu1": {Number: 74}, "fan": {State: "degraded"}}}}}
	if err := l.TrySimulated(one.ID, draft, 2); err != nil {
		t.Fatal(err)
	}
	if now := listedDevice(a, one.ID); len(now.Breakdowns) != 1 || now.Breakdowns[0].Name != "Dust" || now.Breakdowns[0].Row != 2 || now.Model != "hpe-ilo5" {
		t.Errorf("tried: %+v", now)
	}
	if err := l.KeepSimulatedBreakdown(one.ID, draft, "HPE (mine)"); err != nil {
		t.Fatal(err)
	}
	now := listedDevice(a, one.ID)
	if now.Model != "custom:hpe-ilo5" || now.EngineBoots != boots || !now.Running || now.Adjusted != 1 {
		t.Errorf("kept: %+v", now)
	}
	if err := l.MendSimulated(one.ID, "tried-now", 2); err != nil {
		t.Error(err)
	}
	if err := l.BreakSimulated(one.ID, "dust", 3); err != nil {
		t.Error(err)
	}
	if fan := simInt(t, one, simFan3); fan != 3 {
		t.Errorf("broken down, the fan answers %d", fan)
	}

	two := startSimulated(t, a, simServer())
	draft.Name = "Smoke"
	if err := l.KeepSimulatedBreakdown(two.ID, draft, "HPE (mine)"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{one.ID, two.ID} {
		has := map[string]bool{}
		for _, b := range onPage(t, l, id).Breakdowns {
			has[b.ID] = true
		}
		if !has["dust"] || !has["smoke"] || !has["fan-stopped"] || listedDevice(a, id).Model != "custom:hpe-ilo5" {
			t.Errorf("%s has %v", id, has)
		}
	}
	again := newSimulatorService(filepath.Dir(a.sim.path))
	if len(again.models) != 1 || again.models[0].Name() != "HPE (mine)" || again.devices[1].Model != "custom:hpe-ilo5" {
		t.Errorf("read again: %d model(s), %+v", len(again.models), again.devices)
	}

	// A copy that was changed otherwise is another device.
	name := filepath.Join(a.sim.modelDir, "hpe-ilo5.json")
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(raw), `"SIMULATED1"`, `"OTHER"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	three, err := a.SimulatorSaveDevice(func() simulator.Device {
		d := simServer()
		d.Address, d.Port = "127.0.0.1", 40161
		return d
	}())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.KeepSimulatedBreakdown(three.ID, draft, "HPE (mine)"); err != nil {
		t.Fatal(err)
	}
	if m := listedDevice(a, three.ID).Model; m != "custom:hpe-ilo5-2" {
		t.Errorf("kept in %s", m)
	}

	if err := l.DropSimulatedBreakdown(three.ID, "smoke"); err != nil {
		t.Fatal(err)
	}
	if p := onPage(t, l, three.ID); slices.ContainsFunc(p.Breakdowns, func(b simulator.PageBreakdown) bool { return b.ID == "smoke" }) {
		t.Error("dropped, it is still there")
	}
	if err := l.KeepSimulatedBreakdown(three.ID, simulator.BreakdownDraft{Name: "Nothing"}, ""); err == nil {
		t.Error("a breakdown of nothing was kept")
	}
	linux := startSimulated(t, a, simulator.Device{Name: "l", Model: "linux-server", Versions: []string{"v2c"}, Community: "public"})
	if err := l.KeepSimulatedBreakdown(linux.ID, draft, "x"); err == nil {
		t.Error("a model that is no file took a breakdown")
	}
}

// A breakdown goes into the model.json of a package, whose other files stay.
func TestABreakdownIsKeptInAPackage(t *testing.T) {
	a := modelApp(t)
	l := &Lifecycle{a: a}
	raw, _ := simulator.ShippedModel("hpe-ilo5")
	archive := writeZip(t, "pack.zip", zipEntry{"srv/model.json", raw},
		zipEntry{"srv/walks/more.snmprec", []byte("1.3.6.1.4.1.99999.1.0|2|7\n")})
	if r := onlyResult(t, a.importSimulatorModels([]string{archive})); !r.Success {
		t.Fatalf("%+v", r)
	}
	d := simServer()
	d.Model = "custom:hpe-ilo5"
	dev := startSimulated(t, a, d)
	if err := l.KeepSimulatedBreakdown(dev.ID, simulator.BreakdownDraft{Name: "Dust", Steps: []simulator.BreakdownStep{
		{Set: map[string]simulator.BreakdownValue{"cpu1": {Number: 74}}}}}, ""); err != nil {
		t.Fatal(err)
	}
	if err := l.BreakSimulated(dev.ID, "dust", 0); err != nil {
		t.Error(err)
	}
	again := newSimulatorService(filepath.Dir(a.sim.path))
	if len(again.models) != 1 {
		t.Fatalf("%d models", len(again.models))
	}
	if n := simInt(t, dev, ".1.3.6.1.4.1.99999.1.0"); n != 7 {
		t.Errorf("what the walk recorded is answered %d", n)
	}
}

// A model that comes with SnmpLens and is a file is exported as that file, which
// imports as a person's own.
func TestAShippedModelIsExportedAsItsFile(t *testing.T) {
	a := modelApp(t)
	dest := filepath.Join(t.TempDir(), "mine")
	a.desk = &saveDesk{to: dest}
	got, err := a.SimulatorExportModelDialog("hpe-ilo5")
	if err != nil || got != dest+".json" {
		t.Fatalf("%q, %v", got, err)
	}
	if r := onlyResult(t, a.importSimulatorModels([]string{got})); !r.Success || r.ModelID != "custom:hpe-ilo5" {
		t.Errorf("%+v", r)
	}
	if _, err := a.SimulatorExportModelDialog("linux-server"); err == nil {
		t.Error("a model that is no file was exported")
	}
}

type saveDesk struct {
	handDesk
	to string
}

func (d *saveDesk) Emit(string, ...any)                 {}
func (d *saveDesk) SaveFile(FileDialog) (string, error) { return d.to, nil }

// From end to end: a fan of the simulated server stops, and the model that
// watches such servers raises an alert about that fan while the server's own
// notification is received; the breakdown over, both are over.
func TestABreakdownBecomesAnAlert(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	copyPresets(t, l.presets, "hardware-hpe.json")
	address := ownAddress(23)
	port := l.listen(t, nil)
	d := simServer()
	d.Address, d.Port = address, simtest.FreePort(t, address)
	d.Traps = simulator.Traps{Destinations: []simulator.Destination{{Host: "127.0.0.1", Port: port, Version: "v2c", Community: "traps"}}}
	saved, err := l.SimulatorSaveDevice(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.SimulatorStartDevice(saved.ID); err != nil {
		t.Fatal(err)
	}
	target := net.JoinHostPort(address, strconv.Itoa(saved.Port))
	sess, err := l.PresetBind("hardware-hpe.json", target, "v2c", engine.MonitorConnection{TimeoutSec: 2, Retries: 1, Community: "public"})
	if err != nil {
		t.Fatal(err)
	}
	oids := sess.Series()
	for _, p := range l.await(t, sess.ID, 30*time.Second, func(p []monitor.Point) bool { return len(p) >= len(oids) })[:len(oids)] {
		if p.Error != "" {
			t.Errorf("%s answered %q", p.OID, p.Error)
		}
	}
	if err := life.BreakSimulated(saved.ID, "fan-stopped", 3); err != nil {
		t.Fatal(err)
	}
	traps := l.awaitEvents(t, events.Filter{Categories: []string{events.CategoryTrap}, Source: address}, 30*time.Second, some(1))
	if !strings.HasPrefix(traps[0].OID, ".1.3.6.1.4.1.232.0.") {
		t.Errorf("the server sent %s", traps[0].OID)
	}
	// Polled again now, and not in a minute.
	if err := l.MonitorStop(sess.ID); err != nil {
		t.Fatal(err)
	}
	if err := l.MonitorStart(sess.ID); err != nil {
		t.Fatal(err)
	}
	opened := l.awaitEvents(t, events.Filter{Kinds: []string{events.KindThresholdOpened}, SessionID: sess.ID}, 30*time.Second, some(2))
	if !slices.ContainsFunc(opened, func(e events.Event) bool { return "."+strings.TrimPrefix(e.OID, ".") == simFan3 }) {
		t.Errorf("the alerts are about %v", opened)
	}
	if err := life.MendSimulated(saved.ID, "fan-stopped", 3); err != nil {
		t.Fatal(err)
	}
	l.awaitEvents(t, events.Filter{Categories: []string{events.CategoryTrap}, Source: address}, 30*time.Second, some(2))
}

// A port shut on one device takes the link away from the one at the other end of the
// cable, whoever shut it: its page, or a manager that writes ifAdminStatus.
func TestAPortThatGoesDownIsLostAtTheOtherEnd(t *testing.T) {
	a := modelApp(t)
	l := &Lifecycle{a: a}
	ex := simDevice()
	ex.Name, ex.Model, ex.Traps = "ex-01", "juniper-ex4300", simulator.Traps{}
	near := startSimulated(t, a, ex)
	sw := simDevice()
	sw.Name, sw.Model, sw.Traps = "sw-01", "cisco-catalyst-24", simulator.Traps{}
	far := startSimulated(t, a, sw)
	const nearIndex, farIndex = "514", "3" // ge-0/0/4 and Fa0/3
	if _, err := a.SimulatorConnect(simulator.Link{A: simulator.LinkEnd{Device: near.ID, Port: "ge-0/0/4"},
		B: simulator.LinkEnd{Device: far.ID, Port: "Fa0/3"}}); err != nil {
		t.Fatal(err)
	}
	const operStatus, adminStatus = ".1.3.6.1.2.1.2.2.1.8.", ".1.3.6.1.2.1.2.2.1.7."
	becomes := func(when string, want int) {
		t.Helper()
		for until := time.Now().Add(30 * time.Second); simIntAs(t, far, sw.Community, operStatus+farIndex) != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("%s, the port at the other end is never %d", when, want)
			}
		}
	}
	becomes("cabled", 1)
	if err := l.SetSimulatedControl(near.ID, "port.5", 3, true); err != nil {
		t.Fatal(err)
	}
	becomes("shut from its page", 2)
	if err := l.RestoreSimulated(near.ID); err != nil {
		t.Fatal(err)
	}
	becomes("put back", 1)

	g := &gosnmp.GoSNMP{Target: near.Address, Port: uint16(near.Port), Community: ex.WriteCommunity,
		Version: gosnmp.Version2c, Timeout: 2 * time.Second, Retries: 1}
	if err := g.Connect(); err != nil {
		t.Fatal(err)
	}
	defer g.Conn.Close()
	res, err := g.Set([]gosnmp.SnmpPDU{{Name: adminStatus + nearIndex, Type: gosnmp.Integer, Value: 2}})
	if err != nil || res.Error != gosnmp.NoError {
		t.Fatalf("the SET: %v, %+v", err, res)
	}
	becomes("shut by a manager", 2)
	if c := pageControl(t, onPage(t, l, near.ID), "port.5"); c.Value != 3 {
		t.Errorf("the page has the port at %v", c.Value)
	}
}
