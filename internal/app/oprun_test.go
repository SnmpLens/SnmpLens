package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/simulator"
	"SnmpLens/pkg/simulator/simtest"
	"SnmpLens/pkg/snmp"
)

func opApp(t *testing.T, settings map[string]any) *Lifecycle {
	t.Helper()
	live := newLiveApp(t)
	live.dataDir = t.TempDir()
	saveSettings(t, live.App, settings)
	return &Lifecycle{a: live.App}
}

// until waits for what a run says of its first target.
func until(t *testing.T, r *OpRun, what string, ok func([]OpTarget, []OpRead) bool) []OpTarget {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if _, targets, last := r.Progress(); ok(targets, last) {
			return targets
		}
	}
	_, targets, _ := r.Progress()
	t.Fatalf("never %s: %+v", what, targets)
	return nil
}

// A walk is seen going on, stopped for one device and for the rest, and gone
// on with: the history then has the whole of it, once.
func TestAWalkIsFollowedStoppedAndGoneOnWith(t *testing.T) {
	slow := simulator.Faults{LatencyMs: 30}
	one := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Faults: slow})
	two := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24", Faults: slow})
	small := simtest.Start(t, simulator.Device{Community: "lab"})
	l := opApp(t, map[string]any{
		"targets": strings.Join([]string{one.Target(), two.Target(), small.Target()}, "\n"),
		"timeout": 5, "retries": 0,
		"targetOverrides": map[string]any{small.Target(): map[string]any{"community": "lab"}},
	})
	op := Operation{Kind: OpWalk, OID: "1.3.6.1.2.1.2"}
	run := NewOpRun()
	type answer struct {
		ran Ran
		err error
	}
	back := make(chan answer, 1)
	go func() {
		ran, err := l.RunOperation(op, run)
		back <- answer{ran, err}
	}()
	until(t, run, "reading", func(ts []OpTarget, last []OpRead) bool {
		return len(ts) == 3 && ts[0].Objects > 50 && ts[1].Objects > 50 && len(last) == opTail
	})
	run.Stop(one.Target())
	ts := until(t, run, "stopped for one", func(ts []OpTarget, _ []OpRead) bool { return ts[0].State == OpCut })
	if ts[1].State != OpAsking || ts[0].Why != snmp.Stopped || ts[0].At == "" || ts[0].Requests == 0 || ts[0].Attempts != 1 {
		t.Errorf("one stopped: %+v", ts)
	}
	run.Stop("")
	first := <-back
	if first.err != nil || !first.ran.Cut() || len(first.ran.Results) != 3 {
		t.Fatalf("stopped: %+v, %v", first.ran, first.err)
	}
	for i, r := range first.ran.Results[:2] {
		if r.Partial != snmp.Stopped || r.Error != "" || varbinds(r) == 0 {
			t.Errorf("target %d: %q %q %d", i, r.Partial, r.Error, varbinds(r))
		}
	}

	op.Resume = &first.ran
	again := NewOpRun()
	ran, err := l.RunOperation(op, again)
	if err != nil || ran.Cut() || len(ran.Results) != 3 {
		t.Fatalf("gone on with: %+v, %v", ran, err)
	}
	asked := []string{}
	_, ts, _ = again.Progress()
	for i, x := range ts {
		asked = append(asked, x.Target)
		if x.Before == 0 || x.Objects <= x.Before || x.Objects != varbinds(ran.Results[i]) {
			t.Errorf("%s: %d objects, %d of them before", x.Target, x.Objects, x.Before)
		}
	}
	for i, r := range first.ran.Results {
		if (r.Partial != "") != slices.Contains(asked, r.Target) {
			t.Errorf("%s, cut %q, asked again: %v", r.Target, r.Partial, asked)
		}
		if ran.Results[i].Target != r.Target {
			t.Errorf("the order changed: %s is where %s was", ran.Results[i].Target, r.Target)
		}
	}
	op.Resume = nil
	whole, err := l.RunOperation(op, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range whole.Results {
		if oids := func(b *snmp.BulkResult) (out []string) {
			for _, v := range b.Result.Value.([]*snmp.Result) {
				out = append(out, v.Oid)
			}
			return out
		}; !slices.Equal(oids(r), oids(ran.Results[i])) {
			t.Errorf("%s: %d objects in two halves, %d at once", r.Target, varbinds(ran.Results[i]), varbinds(r))
		}
	}
	entries, err := l.RecentHistory(9)
	if err != nil || len(entries) != 2 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	if entries[1]["id"] != ran.Entry || entries[1]["success"] != true {
		t.Errorf("the walk gone on with is kept as %v, %v", entries[1]["id"], entries[1]["success"])
	}
}

// A request nobody answered is tried as often as the settings say, and the next
// one begins again: it is never the third attempt of two.
func TestTheAttemptIsTheRequestsOwn(t *testing.T) {
	run := NewOpRun()
	w := run.Ask([]snmp.SnmpRequest{{Targets: []string{"a"}, Retries: 1}}, 0, nil)
	var attempts []int
	for range 4 {
		w.Sent("a")
		_, ts, _ := run.Progress()
		attempts = append(attempts, ts[0].Attempt)
	}
	if want := []int{1, 2, 1, 2}; !slices.Equal(attempts, want) {
		t.Errorf("attempts %v, want %v", attempts, want)
	}
}

// Each operation waits as long as its own timeout says, a target's own coming
// first, and a walk ends when its time is up with what it read.
func TestAnOperationHasATimeoutOfItsOwn(t *testing.T) {
	d := simtest.Start(t, simulator.Device{Model: "cisco-catalyst-24"})
	l := opApp(t, map[string]any{
		"targets": d.Target() + "\n127.0.0.9", "timeout": 5, "retries": 0,
		"operationTimeouts": map[string]any{"get": 9, "walk": 40, "getBulk": 9999, "walkMinutes": 2},
		"targetOverrides":   map[string]any{"127.0.0.9": map[string]any{"timeout": 60}},
	})
	for kind, want := range map[string][]int{OpGet: {9, 60}, OpWalk: {40, 60}, OpGetBulk: {5, 60}, OpSet: {5, 60}} {
		reqs, _, err := l.a.operationRequests(l.a.loadSettings(), Operation{Kind: kind, OID: "1.3"})
		if err != nil || len(reqs) != 2 {
			t.Fatalf("%s: %+v, %v", kind, reqs, err)
		}
		if got := []int{reqs[0].Timeout, reqs[1].Timeout}; !slices.Equal(got, want) {
			t.Errorf("%s waits %v s, want %v", kind, got, want)
		}
	}
	run := NewOpRun()
	reqs, _, _ := l.a.operationRequests(l.a.loadSettings(), Operation{Kind: OpWalk, OID: "1.3.6.1.2.1"})
	w := run.Ask(reqs, 40*time.Millisecond, nil)
	r := l.a.snmpClient.WalkWatched(snmp.SnmpRequest{Targets: []string{d.Target()}, OID: "1.3.6.1.2.1", Community: "public",
		Version: "v2c", Timeout: 5}, nil, &snmp.Watch{Context: w.Context, Sent: w.Sent, Answered: w.Answered, Done: w.Done,
		Read: func(target string, o *snmp.Result) { w.Read(target, o); time.Sleep(time.Millisecond) }})[0]
	if r.Partial != snmp.OutOfTime || varbinds(r) == 0 {
		t.Errorf("out of time: %q %q, %d objects", r.Error, r.Partial, varbinds(r))
	}
	if _, ts, _ := run.Progress(); ts[0].State != OpCut || ts[0].Why != snmp.OutOfTime {
		t.Errorf("said as %+v", ts[0])
	}
	bad := GeneralSettings{}
	bad.Timeouts.Get = -1
	if bad.Timeouts.check() == nil {
		t.Error("a timeout of -1 is accepted")
	}
}
