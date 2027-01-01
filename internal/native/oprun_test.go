package native

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"SnmpLens/internal/app"
	"SnmpLens/internal/native/kit"
	"SnmpLens/internal/remote"
	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/snmp"
)

// heldWalk is a walk of two devices that goes on until it is stopped: the first
// is read, the second does not answer.
type heldWalk struct {
	ran []app.Operation
}

func (h *heldWalk) run(op app.Operation, run *app.OpRun) (app.Ran, error) {
	h.ran = append(h.ran, op)
	targets := []string{"127.0.0.1", "10.9.0.1"}
	if op.Resume != nil {
		run.Ask([]snmp.SnmpRequest{{Targets: targets[:1]}}, 0, op.Resume)
		whole := *op.Resume
		whole.Total, whole.Entry = 7, "whole"
		whole.Results = []*snmp.BulkResult{{Target: targets[0], Result: whole.Results[0].Result}, whole.Results[1]}
		return whole, nil
	}
	w := run.Ask([]snmp.SnmpRequest{{Targets: targets, Retries: 2}}, 0, nil)
	var read []*snmp.Result
	for i := range 5 {
		w.Sent(targets[0])
		w.Answered(targets[0])
		read = append(read, &snmp.Result{Oid: fmt.Sprintf("1.3.6.1.2.1.2.2.1.7.%d", i+1), Type: "Integer", Value: int64(70 + i)})
		w.Read(targets[0], read[i])
	}
	w.Sent(targets[1])
	w.Sent(targets[1])
	<-w.Context(targets[1]).Done()
	silent := &snmp.BulkResult{Target: targets[1], Error: snmp.Stopped}
	w.Done(silent)
	<-w.Context(targets[0]).Done()
	part := &snmp.BulkResult{Target: targets[0], Partial: snmp.Stopped, Result: &snmp.Result{Oid: op.OID, Type: "WalkResponse", Value: read}}
	w.Done(part)
	return app.Ran{Targets: targets, Total: 5, Entry: "part", Results: []*snmp.BulkResult{part, silent}}, nil
}

// While a walk runs, the page says what each device is doing and what was last
// read; one device is let go of, then the rest, and the part read is kept, gone
// on with or discarded.
func TestAWalkIsWatchedAndStopped(t *testing.T) {
	s := newShell(t, 1300)
	held := &heldWalk{}
	s.app.hold = held.run
	o := &s.u.ops
	o.tab.Selected = opWalk
	o.oid[opWalk].SetText("1.3.6.1.2.1.2")
	s.frame()
	s.push(&o.run)
	if o.live == nil || o.live.seen != nil {
		t.Fatal("something is said of an operation that has just begun")
	}
	s.push(&o.run)
	if o.live.stopping {
		t.Fatal("a second click at once stopped it")
	}
	s.settle("the walk seen", func() bool { return o.live.seen != nil && o.live.seen.objects == 5 })
	s.wants("WALK under way", "5 objects read", "0 of 2 devices done", "attempt 2 of 3", "Last objects read", "Stop")
	if n := len(o.live.seen.last); n != 5 || !strings.Contains(o.live.seen.last[0].value, "74") {
		t.Errorf("%d last objects, %q first", n, o.live.seen.last[0].value)
	}

	s.push(&o.live.stops["10.9.0.1"].click)
	s.settle("one stopped", func() bool { return o.live.seen.done == 1 })
	s.wants("1 of 2 devices done", "Stopped before it was over")
	s.push(&o.run)
	s.settle("all stopped", func() bool { return !o.busy })
	if o.live != nil || o.shown == nil || !o.shown.ran.Cut() {
		t.Fatalf("stopped: live %v, shown %+v", o.live, o.shown)
	}
	s.wants("This walk did not reach its end", "incomplete", "Go on", "Discard")

	s.push(&o.cut.goOn)
	s.settle("gone on with", func() bool { return !o.busy })
	if last := held.ran[len(held.ran)-1]; last.Resume == nil || last.Resume.Entry != "part" || last.OID != "1.3.6.1.2.1.2" {
		t.Errorf("gone on with as %+v", last)
	}
	if o.shown.ran.Cut() || o.shown.op.Resume != nil {
		t.Errorf("whole, it is still said to be cut: %+v", o.shown.op)
	}

	s.push(&o.run)
	s.settle("the walk seen again", func() bool { return o.live != nil && o.live.seen != nil })
	s.push(&o.run)
	s.settle("stopped again", func() bool { return !o.busy })
	s.app.opsMu.Lock()
	s.app.history = []map[string]any{{"id": "part"}, {"id": "whole"}}
	s.app.opsMu.Unlock()
	s.push(&o.cut.discard)
	s.settle("the entry gone", func() bool { return s.app.historySize() == 1 })
	if o.shown != nil {
		t.Error("what was discarded is still shown")
	}
}

// What was stopped is said as such, a SET with what is not known of it.
func TestAStoppedOperationIsSaid(t *testing.T) {
	both := func(r snmp.BulkResult) app.Ran {
		return app.Ran{Targets: []string{"a", "b"}, Results: []*snmp.BulkResult{&r, {Target: "b", Error: snmp.Stopped}}}
	}
	stopped := both(snmp.BulkResult{Target: "a", Error: snmp.Stopped})
	for _, c := range []struct {
		k    int
		ran  app.Ran
		key  string
		warn bool
	}{
		{opGet, stopped, "native.operations.stopped", true},
		{opSet, stopped, "native.operations.setStopped", true},
		{opGet, both(snmp.BulkResult{Target: "a", Result: &snmp.Result{}}), "operations.getCompleted", false},
		{opWalk, both(snmp.BulkResult{Target: "a", Result: &snmp.Result{}, Partial: "timeout"}), "native.operations.walkCut", true},
	} {
		msg, state := new(ui).opMessage(c.k, c.ran, nil)
		if msg.key != c.key || (state == kit.StateWarn) != c.warn {
			t.Errorf("%s: %q, %v", opKinds[c.k], msg.key, state)
		}
	}
}

// An operation's timeout is left empty for the general one, and a number out of
// its bounds is not saved.
func TestAnOperationsTimeoutIsSet(t *testing.T) {
	s := newShell(t, 1300)
	s.u.openSettings()
	s.frame()
	g := &s.u.settings.general
	s.wants("Timeout of each operation", "Longest walk")
	g.opTimeouts[opWalk].SetText("30")
	g.walkMinutes.SetText("15")
	if v, ok := g.read(false); !ok || v.Timeouts != (app.OpTimeouts{Walk: 30, WalkMinutes: 15}) {
		t.Errorf("read %+v, %v", v.Timeouts, ok)
	}
	g.opTimeouts[opSet].SetText("0")
	if _, ok := g.read(false); ok {
		t.Error("a timeout of 0 is accepted")
	}
	g.load(app.GeneralSettings{Timeouts: app.OpTimeouts{Get: 9}}, "en")
	if g.opTimeouts[opGet].Text() != "9" || g.opTimeouts[opSet].Text() != "" {
		t.Errorf("opened on %q and %q", g.opTimeouts[opGet].Text(), g.opTimeouts[opSet].Text())
	}
}

// Read again, a device that answers in part keeps what it last answered, and
// what is read again stops once something else is asked.
func TestARefreshIsStoppedByWhatIsAskedNext(t *testing.T) {
	s := newShell(t, 1300)
	o := &s.u.ops
	o.oid[opGet].SetText("1.3.6.1.2.1.2.2.1.7.1")
	s.frame()
	s.push(&o.run)
	s.settle("read", func() bool { return !o.busy })
	held := make(chan struct{})
	s.app.opsMu.Lock()
	s.app.hold = func(op app.Operation, run *app.OpRun) (app.Ran, error) {
		w := run.Ask([]snmp.SnmpRequest{{Targets: []string{"127.0.0.1"}}}, 0, nil)
		if op.Quiet {
			select {
			case <-w.Context("127.0.0.1").Done():
				close(held)
			case <-time.After(time.Minute):
			}
		}
		return app.Ran{Targets: []string{"127.0.0.1"}}, nil
	}
	s.app.opsMu.Unlock()
	o.shown.refresh.every.Selected = 1
	s.settle("reading again", func() bool { return o.shown.refresh.running })
	s.push(&o.run)
	select {
	case <-held:
	case <-time.After(30 * time.Second):
		t.Error("the refresh went on")
	}
	s.settle("asked", func() bool { return !o.busy })
}

// fullHistory is a supervision whose history takes nothing more.
type fullHistory struct{ remote.Backend }

func (fullHistory) SaveHistoryEntry(map[string]interface{}) error { return errors.New("full") }

// What was found is shown whatever becomes of the history, which is offered once it may be there
// and no longer when it is known not to be.
func TestWhatTheHistoryLostIsNotOfferedThere(t *testing.T) {
	s, _ := newLive(t, 1400, simulator.Device{})
	a := s.u.app.(appOf).App
	shown := s.send(opGet, "1.3.6.1.2.1.1.5.0")
	if kept := shown.ran.Entry; kept == "" {
		t.Error("it has no entry")
	} else if e, err := s.u.app.HistoryEntry(kept); err != nil || e == nil {
		t.Errorf("its entry is not there: %v", err)
	}
	a.Backend = fullHistory{a.Backend}
	shown = s.send(opGet, "1.3.6.1.2.1.1.5.0")
	s.settle("the entry is given up", func() bool { return shown.ran.Entry == "" })
	if s.u.ops.shown != shown || len(shown.cards) != 1 || shown.cards[0].res.Error != "" {
		t.Error("what was found went with it")
	}
}
