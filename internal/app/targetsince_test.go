package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
)

// A target is dated when it is added, and again when what is written of it changes: its
// name, its place, its group, its identifiers, its address. Switched off, it is the same.
func TestATargetIsDated(t *testing.T) {
	a := &App{dataDir: t.TempDir()}
	then := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	saveSettings(t, a, map[string]any{
		"targets": "10.0.0.1\n10.0.0.2",
		TargetSinceField: map[string]any{
			"10.0.0.2": map[string]any{"added": then, "from": "nowhere"}, "10.0.0.9": map[string]any{"added": then}, "10.0.0.1": 12},
	})
	change := func(f func(*TargetBook) error) *TargetBook {
		t.Helper()
		if err := a.changeTargets(f); err != nil {
			t.Fatal(err)
		}
		return a.targetBook()
	}
	b := a.targetBook()
	if b.Since("10.0.0.1") != (TargetSince{}) || b.Since("10.0.0.2") != (TargetSince{Added: then}) || b.Since("10.0.0.9") != (TargetSince{}) {
		t.Fatalf("read %+v", b.since)
	}

	start := time.Now().UTC().Truncate(time.Second)
	now := func(at time.Time) bool { return !at.Before(start) && time.Since(at) < time.Minute }
	b = change(func(b *TargetBook) error {
		b.From = FromScan
		b.SetEnabled("10.0.0.2", false)
		return b.Add("10.0.0.3", "", "", "")
	})
	if s := b.Since("10.0.0.3"); !now(s.Added) || s.From != FromScan || !s.Changed.IsZero() {
		t.Errorf("added by a scan: %+v", s)
	}
	if s := b.Since("10.0.0.2"); s != (TargetSince{Added: then}) || b.Since("10.0.0.1") != (TargetSince{}) {
		t.Errorf("switched off: %+v, and not touched: %+v", s, b.Since("10.0.0.1"))
	}
	if s := change(func(b *TargetBook) error { return b.Add("10.0.0.4", "", "", "") }).Since("10.0.0.4"); s.From != FromHand {
		t.Errorf("added in the window: %+v", s)
	}

	for what, f := range map[string]func(*TargetBook) error{
		"named":  func(b *TargetBook) error { b.SetLabel("10.0.0.2", "core"); return nil },
		"placed": func(b *TargetBook) error { b.SetPlace("10.0.0.2", TargetPlace{Site: "Lyon"}); return nil },
		"filed":  func(b *TargetBook) error { b.SetAsset("10.0.0.2", "INV-1"); return nil },
		"asked otherwise": func(b *TargetBook) error {
			b.maps()
			b.overrides["10.0.0.2"] = json.RawMessage(`{"port":1161}`)
			return nil
		},
	} {
		if err := a.changeSettings(func(d settingsDoc) error {
			return d.set(map[string]any{"10.0.0.2": map[string]any{"added": then}}, TargetSinceField)
		}); err != nil {
			t.Fatal(err)
		}
		if s := change(f).Since("10.0.0.2"); !now(s.Changed) || !s.Added.Equal(then) {
			t.Errorf("%s: %+v", what, s)
		}
	}

	b = change(func(b *TargetBook) error { return b.Rename("10.0.0.2", "10.0.0.20") })
	if s := b.Since("10.0.0.20"); !s.Added.Equal(then) || !now(s.Changed) || b.Since("10.0.0.2") != (TargetSince{}) {
		t.Errorf("at another address: %+v", s)
	}
	change(func(b *TargetBook) error { b.Remove("10.0.0.20"); return nil })
	if s := change(func(b *TargetBook) error { return b.Add("10.0.0.20", "", "", "") }).Since("10.0.0.20"); !now(s.Added) {
		t.Errorf("removed, then added: %+v", s)
	}
}

// What the targets said is read line by line: one that cannot be costs the others nothing.
func TestWhatTargetsSaidIsRead(t *testing.T) {
	got := ReadTargetsSaid(`{"a":{"at":"2026-12-01T10:00:00Z","kind":"switch","model":"C9300\n ` + strings.Repeat("x", 200) + `"},"b":12}`)
	if len(got) != 1 || got["a"].Kind != "switch" || !strings.HasPrefix(got["a"].Model, "C9300 x") || len(got["a"].Model) != 120 {
		t.Errorf("read %+v", got)
	}
	if len(ReadTargetsSaid("")) != 0 || len(ReadTargetsSaid("[1]")) != 0 {
		t.Error("something from nothing")
	}
}

// A test asks a target what it is as well, whichever make it is of, in SNMPv1 too.
func TestATestSaysWhatATargetIs(t *testing.T) {
	l := newLiveApp(t)
	life := &Lifecycle{a: l.App}
	is := map[string][3]string{
		"cisco-isr-4331": {"router", "ciscoSystems", "ISR4331/K9"},
		"huawei-s5720":   {"switch", "HUAWEI Technology Co.,Ltd", "HUAWEI S5720 Routing Switch"},
		"apc-smart-ups":  {"ups", "American Power Conversion Corp.", "Smart-UPS VT 10kVA"},
		"hp-laserjet":    {"printer", "Hewlett-Packard", "HP LaserJet Pro M404dn"},
		"synology-nas":   {"host", "Synology Inc.", "DS920+"}, // whose agent says net-snmp
	}
	for _, m := range simulator.Models() {
		d := simtest.Start(t, simulator.Device{Model: m.ID, Name: "dev-1"})
		c := life.CheckTarget(context.Background(), d.Target())
		if c.Error != "" || c.Name != "dev-1" || c.Vendor == "" || c.Kind == "" || c.At.IsZero() {
			t.Errorf("%s: %+v", m.ID, c)
		}
		if want, ok := is[m.ID]; ok && [3]string{c.Kind, c.Vendor, c.Model} != want {
			t.Errorf("%s: %q, %q, %q", m.ID, c.Kind, c.Vendor, c.Model)
		}
		d.Stop()
	}
}
