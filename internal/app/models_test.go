package app

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"SnmpLens/pkg/preset"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

// Many devices are given what is to be watched on each: what they are is asked, the model
// of each is found, what it watches there is counted, and it is watched.
func TestDevicesAreRecognisedAndWatched(t *testing.T) {
	own := map[string]string{"cisco-catalyst-48": "switch.json", "aruba-2930f-24": "switch.json", "cisco-isr-4331": "router.json",
		"linux-server": "server.json", "windows-server": "server.json", "synology-nas": "nas-synology.json", "fortigate-60f": "firewall-fortigate.json",
		"apc-smart-ups": "ups-apc.json", "ip-phone": AvailabilityModel}
	model := map[string]string{}
	var targets []string
	for id := range own {
		d := simtest.Start(t, simulator.Device{Model: id})
		model[d.Target()] = id
		targets = append(targets, d.Target())
	}
	l := newLiveApp(t)
	l.App.presets = presets
	l.App.ensureBundledPresets()
	life := &Lifecycle{a: l.App}
	silent := "127.0.0.1:1"
	saveSettings(t, l.App, map[string]any{"targets": strings.Join(append(targets, silent), ","), "timeout": 1, "retries": 0})

	var mu sync.Mutex
	got := map[string]Recognised{}
	life.Recognise(t.Context(), append(targets, silent), func(r Recognised) {
		mu.Lock()
		defer mu.Unlock()
		got[r.Target] = r
	})
	if len(got) != len(targets)+1 || got[silent].Err == nil {
		t.Errorf("%d devices, and the one that does not answer: %v", len(got), got[silent].Err)
	}
	for target, id := range model {
		r := got[target]
		if r.Err != nil || r.Own() != own[id] {
			t.Errorf("%s: %s, %v; want %s", id, r.Own(), r.Err, own[id])
		}
	}
	at := func(id string) string {
		for target, of := range model {
			if of == id {
				return target
			}
		}
		return ""
	}
	if r := got[at("cisco-catalyst-48")]; r.Kind != preset.DeviceSwitch || !strings.Contains(strings.ToLower(r.Vendor), "cisco") ||
		!slices.Contains(r.Models, ModelFor{"port-detail.json", true}) || r.Models[len(r.Models)-1].File != "port-detail.json" {
		t.Errorf("the Catalyst: %+v", r)
	}

	// What it would have watched is what it does.
	d, err := life.DraftModel(t.Context(), "switch.json", at("cisco-catalyst-48"))
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]int{}
	for _, w := range d.Board.Widgets {
		titles[w.Title] = len(w.OIDs)
	}
	if titles["Ports"] != 50 || titles["Processor"] != 1 || titles["Temperature"] == 0 || titles["Sensors"] != 0 || d.Requests != (d.Reads+snmp.MaxVarbindsPerGet-1)/snmp.MaxVarbindsPerGet || d.Reads < 400 {
		t.Errorf("the draft: %v, %d objects in %d requests", titles, d.Reads, d.Requests)
	}
	s, err := life.StartModel(d, true)
	if err != nil {
		t.Fatal(err)
	}
	if s.Preset == nil || s.Preset.File != "switch.json" || s.Preset.Model == nil || s.Preset.Model.Sum != d.Board.Model.Sum || s.Preset.Arranged() || len(s.Thresholds) == 0 || len(s.Series()) != func() (n int) {
		seen := map[string]bool{}
		for _, w := range d.Board.Widgets {
			for _, oid := range w.OIDs {
				seen[oid] = true
			}
		}
		return len(seen)
	}() {
		t.Errorf("the session: %+v with %d values", s.Preset, len(s.Series()))
	}
	for reading, limit := range s.Thresholds {
		if limit.AlertEnabled {
			t.Errorf("%s raises alerts, and none were wanted", reading)
			break
		}
	}
	processor := ""
	for _, v := range s.Calcs {
		if v.Name == "Processor" {
			processor = v.Key
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		pts, err := life.LoadSeries(s.ID, []string{processor}, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), time.Now().Add(time.Hour).UTC().Format(time.RFC3339), 60)
		if err != nil {
			t.Fatal(err)
		}
		if len(pts) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("its processor was never read")
		}
	}

	// A device that does not answer has no draft, and a question let go of ends.
	if _, err := life.DraftModel(t.Context(), "switch.json", silent); err == nil {
		t.Error("a device that does not answer has a draft")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := life.DraftModel(ctx, "switch.json", at("aruba-2930f-24")); err == nil {
		t.Error("a draft let go of was made")
	}
}

// A widget is read as it would be bound: without the rows its condition leaves out.
func TestAWidgetIsReadWithoutTheRowsItLeavesOut(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "linux-server"})
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	saveSettings(t, l.App, map[string]any{"targets": d.Target()})
	const storage = "1.3.6.1.2.1.25.2.3.1."
	w := preset.Widget{Kind: preset.KindGrid, OIDs: []string{storage + "6.{#}"}, Discover: &preset.Discover{Walk: storage + "3"}}
	all, err := life.ReadWidget(t.Context(), d.Target(), w)
	if err != nil {
		t.Fatal(err)
	}
	w.Discover.Where = &preset.Where{Column: storage + "2", Is: []string{"1.3.6.1.2.1.25.2.1.4"}}
	w.Discover.Skip = []string{"/boot*"}
	some, err := life.ReadWidget(t.Context(), d.Target(), w)
	if err != nil || len(some.Rows) == 0 || len(some.Rows) >= len(all.Rows) {
		t.Fatalf("%v of %v, %v", some.Rows, all.Rows, err)
	}
	for _, r := range some.Rows {
		if !strings.HasPrefix(r.Label, "/") || strings.HasPrefix(r.Label, "/boot") {
			t.Errorf("%q is among its disks", r.Label)
		}
	}
}
