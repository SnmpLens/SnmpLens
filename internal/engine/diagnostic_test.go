package engine

import (
	"os"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/vitals"
)

// What a supervision says of itself, with a session that polls.
func TestWhatTheSupervisionSaysOfItself(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Name: "sw", Versions: []string{"v2c"}, Community: "secret"})
	dir := t.TempDir()
	eng := New(Options{DataDir: dir})
	if err := eng.Open(); err != nil {
		t.Fatal(err)
	}
	defer eng.Close()
	w, err := eng.SupervisionWork()
	if err != nil || w.Devices != 0 || w.Traps != 0 || w.Owed != 0 || w.Listening || w.Kept == nil || w.Dir != dir {
		t.Errorf("before anything: %+v, %v", w, err)
	}
	if _, knows := vitals.Free(dir); knows && (w.Free == nil || *w.Free == 0) {
		t.Errorf("the room left is not said: %+v", w)
	}
	id, err := eng.MonitorCreate(SessionDraft{Name: "names", OIDs: []string{"1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.1.5.0"}, Targets: []string{d.Target()}, IntervalMs: 30_000,
		SnmpVersion: "v2c", Conn: MonitorConnection{Community: "secret", TimeoutSec: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.MonitorStart(id); err != nil {
		t.Fatal(err)
	}
	for range 3000 {
		if w, err = eng.SupervisionWork(); err != nil {
			t.Fatal(err)
		}
		// A page writes its database back into the file a few seconds later.
		if w.Devices == 1 && *w.Kept > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if w.Sessions != 1 || w.Devices != 1 || w.PerMinute != 4 || *w.Kept == 0 {
		t.Errorf("%+v", w)
	}
	p, err := eng.SupervisionVitals()
	if err != nil || p.PID != os.Getpid() {
		t.Errorf("its process: %+v, %v", p, err)
	}
	// One that could not open its database has no less of a process.
	if w, err := (&Engine{}).SupervisionWork(); err != nil || w.Devices != 0 || w.Kept != nil {
		t.Errorf("with no database: %+v, %v", w, err)
	}
}
