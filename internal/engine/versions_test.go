package engine

import (
	"slices"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

func off(t *testing.T, eng *Engine, versions ...string) {
	t.Helper()
	if err := eng.SetDisabledVersions(versions); err != nil {
		t.Fatal(err)
	}
	if got, err := eng.DisabledVersions(); err != nil || !slices.Equal(got, snmp.VersionsOf(versions).Names()) {
		t.Fatalf("%q are off, not %q (%v)", got, versions, err)
	}
}

func saidOf(t *testing.T, eng *Engine, kind string) []events.Event {
	t.Helper()
	page, err := eng.Storage().QueryEvents(events.Filter{Categories: []string{events.CategorySystem}})
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(page.Items)
	return slices.DeleteFunc(page.Items, func(e events.Event) bool { return e.Kind != kind })
}

// What is off is kept for a run with no window, and journalled when it changes and not
// otherwise: it is why devices are no longer read.
func TestTheVersionsThatAreOffAreKept(t *testing.T) {
	dir := t.TempDir()
	open := func() *Engine {
		eng := New(Options{DataDir: dir})
		if err := eng.Open(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(eng.Close)
		return eng
	}
	eng := open()
	off(t, eng)
	if err := eng.SetDisabledVersions([]string{"v2c", "v4"}); err == nil {
		t.Error("a version there is none of was taken")
	}
	if got, _ := eng.DisabledVersions(); len(got) > 0 {
		t.Errorf("and %q are off", got)
	}
	off(t, eng, "v2c", "v1")
	off(t, eng, "v1", "v2c")
	eng.Close()

	eng = open()
	if got, _ := eng.DisabledVersions(); !slices.Equal(got, []string{"v1", "v2c"}) {
		t.Fatalf("after another start %q are off", got)
	}
	off(t, eng, "v1", "v2c", "v3")
	off(t, eng)
	if kept, err := eng.db.ItsValues().Get(versionsValue); err != nil || kept != "" {
		t.Errorf("with none off, %q is kept (%v)", kept, err)
	}
	var said []string
	for _, e := range saidOf(t, eng, events.KindSystemVersions) {
		said = append(said, e.Severity+" "+e.TitleKey+" "+e.Params["off"].(string))
	}
	if !slices.Equal(said, []string{
		"info events.kind.system.versions SNMPv1, SNMPv2c", "warning events.kind.system.versionsNone SNMPv1, SNMPv2c, SNMPv3", "info events.kind.system.versionsAll ",
	}) {
		t.Errorf("journalled: %q", said)
	}

	if err := eng.db.ItsValues().Set(versionsValue, "{"); err != nil {
		t.Fatal(err)
	}
	eng.Close()
	broken := New(Options{DataDir: dir})
	defer broken.Close()
	if broken.Open() == nil {
		t.Error("what is off cannot be read, and it is not said")
	}
	if got, _ := broken.DisabledVersions(); len(got) != 3 {
		t.Errorf("and only %q are off", got)
	}
}

// A session whose version is switched off asks nothing, and its device is not said to be
// down: nobody asked it. It goes on by itself once the version is allowed again.
func TestASessionWaitsWhileItsVersionIsOff(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Name: "sw", Versions: []string{"v2c"}, Community: "secret"})
	eng := New(Options{DataDir: t.TempDir()})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(eng.Close)
	const uptime = "1.3.6.1.2.1.1.3.0"
	id, err := eng.MonitorCreate(SessionDraft{Name: "uptime", OIDs: []string{uptime}, Targets: []string{d.Target()}, IntervalMs: 1000,
		SnmpVersion: "v2c", Conn: MonitorConnection{Community: "secret", TimeoutSec: 1}})
	if err != nil {
		t.Fatal(err)
	}
	session, err := eng.findSession(id)
	if err != nil {
		t.Fatal(err)
	}
	fetch := eng.buildFetch(session)
	read := func() int { return len(fetch(t.Context(), []string{uptime}, []string{d.Target()})) }
	if read() != 1 {
		t.Fatal("it is not read to begin with")
	}
	asked := d.Stats().Packets
	off(t, eng, "v2c")
	if n := read(); n != 0 || d.Stats().Packets != asked {
		t.Errorf("%d readings, %d requests more", n, d.Stats().Packets-asked)
	}

	if err := eng.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // a round of it, and no more, is what there is to miss
	if d.Stats().Packets != asked {
		t.Error("the running session asked")
	}
	page, err := eng.Storage().QueryEvents(events.Filter{Categories: []string{events.CategoryReachability}})
	if err != nil || len(page.Items) > 0 {
		t.Errorf("journalled: %+v (%v)", page.Items, err)
	}
	off(t, eng, "v1")
	for tries := 0; d.Stats().Packets == asked; tries++ {
		if tries > 3000 {
			t.Fatal("allowed again, it asks nothing")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
