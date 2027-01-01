package monitor

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
)

type collector struct {
	mu      sync.Mutex
	points  []Point
	samples int
	emits   int
}

func (c *collector) persist(p []Point) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.points = append(c.points, p...)
}

func (c *collector) evaluate(_, _ string, s []Sample, _ map[string]*Threshold) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.samples += len(s)
	return nil
}

func (c *collector) emit(string, []Point) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.emits++
}

func (c *collector) snapshot() ([]Point, int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Point(nil), c.points...), c.samples, c.emits
}

func f64(v float64) *float64 { return &v }

// counterFetch returns a value that grows by step on every call, per target.
func counterFetch(step float64) FetchFunc {
	var mu sync.Mutex
	state := map[string]float64{}
	return func(_ context.Context, oids []string, targets []string) []Reading {
		mu.Lock()
		defer mu.Unlock()
		out := make([]Reading, 0, len(targets)*len(oids))
		for _, t := range targets {
			for _, oid := range oids {
				key := t + "|" + oid
				state[key] += step
				out = append(out, Reading{Target: t, OID: oid, Value: f64(state[key]), SnmpType: "Counter32", ResponseTimeMs: 3})
			}
		}
		return out
	}
}

func waitFor(t *testing.T, cond func() bool, why string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", why)
}

func TestSchedulerPollsEveryOidAndTarget(t *testing.T) {
	c := &collector{}
	s := NewScheduler()
	s.Persist, s.Evaluate, s.Emit = c.persist, c.evaluate, c.emit

	s.Start(SessionSpec{
		ID: "s1", OIDs: []string{"1.1", "1.2"}, Targets: []string{"a", "b"},
		Interval: 20 * time.Millisecond, Fetch: counterFetch(10),
	})
	defer s.StopAll()

	waitFor(t, func() bool { p, _, _ := c.snapshot(); return len(p) >= 8 }, "two rounds of 4 points")

	points, samples, emits := c.snapshot()
	seen := map[string]bool{}
	for _, p := range points {
		seen[p.Target+"|"+p.OID] = true
	}
	if len(seen) != 4 {
		t.Errorf("got %d distinct series, want 4 (2 targets x 2 OIDs): %v", len(seen), seen)
	}
	if samples == 0 || emits == 0 {
		t.Errorf("evaluate/emit were not called (samples=%d emits=%d)", samples, emits)
	}
}

// The first point must not wait a whole interval: a 5-minute monitoring would
// otherwise look broken for five minutes.
func TestSchedulerPollsImmediately(t *testing.T) {
	c := &collector{}
	s := NewScheduler()
	s.Persist = c.persist

	s.Start(SessionSpec{
		ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"},
		Interval: time.Hour, Fetch: counterFetch(1),
	})
	defer s.StopAll()

	waitFor(t, func() bool { p, _, _ := c.snapshot(); return len(p) >= 1 }, "an immediate first poll")
}

func TestSchedulerDerivesDeltaAndRate(t *testing.T) {
	c := &collector{}
	s := NewScheduler()
	s.Persist = c.persist

	s.Start(SessionSpec{
		ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"},
		Interval: 20 * time.Millisecond, Fetch: counterFetch(100),
	})
	defer s.StopAll()

	waitFor(t, func() bool { p, _, _ := c.snapshot(); return len(p) >= 2 }, "a second sample")
	points, _, _ := c.snapshot()

	if points[0].Delta != nil {
		t.Error("the very first sample has nothing to compare against; delta must be nil")
	}
	if points[1].Delta == nil || *points[1].Delta != 100 {
		t.Errorf("delta = %v, want 100", points[1].Delta)
	}
	if points[1].Rate == nil || *points[1].Rate <= 0 {
		t.Errorf("rate = %v, want a positive value", points[1].Rate)
	}
}

// After a failed poll the series restarts: the next delta must not silently
// span the outage as though the counter had advanced smoothly through it.
func TestFailedPollBreaksTheSeries(t *testing.T) {
	c := &collector{}
	s := NewScheduler()
	s.Persist = c.persist

	var n int
	var mu sync.Mutex
	fetch := func(context.Context, []string, []string) []Reading {
		mu.Lock()
		defer mu.Unlock()
		n++
		switch n {
		case 1:
			return []Reading{{Target: "a", OID: "1.1", Value: f64(100), SnmpType: "Counter32"}}
		case 2:
			return []Reading{{Target: "a", OID: "1.1", Value: nil, Error: "timeout"}}
		default:
			return []Reading{{Target: "a", OID: "1.1", Value: f64(500), SnmpType: "Counter32"}}
		}
	}

	s.Start(SessionSpec{
		ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"},
		Interval: 15 * time.Millisecond, Fetch: fetch,
	})
	defer s.StopAll()

	waitFor(t, func() bool { p, _, _ := c.snapshot(); return len(p) >= 3 }, "three polls")
	points, _, _ := c.snapshot()

	if points[1].Error == "" {
		t.Fatal("the failed poll was not recorded")
	}
	if points[2].Delta != nil {
		t.Errorf("delta = %v across an outage; the series must restart instead", *points[2].Delta)
	}
}

// A double click in the UI must not produce two clocks hammering one device.
func TestStartingTwiceIsANoOp(t *testing.T) {
	s := NewScheduler()
	s.Persist = func([]Point) {}
	spec := SessionSpec{
		ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"},
		Interval: time.Hour, Fetch: counterFetch(1),
	}
	s.Start(spec)
	s.Start(spec)
	defer s.StopAll()

	if got := len(s.Running()); got != 1 {
		t.Errorf("Running() = %d, want 1", got)
	}
}

// Stop must not return until the goroutine is done, or shutdown would race the
// database close.
func TestStopWaitsForTheGoroutine(t *testing.T) {
	var inFlight sync.WaitGroup
	released := make(chan struct{})
	var once sync.Once

	s := NewScheduler()
	s.Persist = func([]Point) {
		once.Do(func() { close(released) })
		<-released
	}
	inFlight.Add(1)
	s.Start(SessionSpec{
		ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"},
		Interval: 10 * time.Millisecond, Fetch: counterFetch(1),
	})
	go func() { defer inFlight.Done(); <-released }()
	inFlight.Wait()

	s.Stop("s1")
	if s.IsRunning("s1") {
		t.Error("session still marked running after Stop returned")
	}
}

func TestStateChangeFires(t *testing.T) {
	var mu sync.Mutex
	var n int
	s := NewScheduler()
	s.Persist = func([]Point) {}
	s.OnStateChange = func() { mu.Lock(); n++; mu.Unlock() }

	s.Start(SessionSpec{ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"}, Interval: time.Hour, Fetch: counterFetch(1)})
	s.Stop("s1")

	mu.Lock()
	defer mu.Unlock()
	if n < 2 {
		t.Errorf("OnStateChange fired %d times, want at least 2 (start + stop)", n)
	}
}

// A corrupt or hand-edited row must not spin a goroutine flat out.
func TestZeroIntervalIsFloored(t *testing.T) {
	c := &collector{}
	s := NewScheduler()
	s.Persist = c.persist
	s.Start(SessionSpec{ID: "s1", OIDs: []string{"1.1"}, Targets: []string{"a"}, Interval: 0, Fetch: counterFetch(1)})
	defer s.StopAll()

	time.Sleep(120 * time.Millisecond)
	points, _, _ := c.snapshot()
	if len(points) > 3 {
		t.Errorf("%d polls in 120ms; the interval floor is not being applied", len(points))
	}
}

func TestIncompleteSpecIsRejected(t *testing.T) {
	s := NewScheduler()
	s.Start(SessionSpec{ID: "", OIDs: []string{"1.1"}, Targets: []string{"a"}, Fetch: counterFetch(1)})
	s.Start(SessionSpec{ID: "s1", Targets: []string{"a"}, Fetch: counterFetch(1)})
	s.Start(SessionSpec{ID: "s2", OIDs: []string{"1.1"}, Fetch: counterFetch(1)})
	s.Start(SessionSpec{ID: "s3", OIDs: []string{"1.1"}, Targets: []string{"a"}})
	if got := len(s.Running()); got != 0 {
		t.Errorf("Running() = %d, want 0", got)
	}
}

// A limit moved while a session runs is the next round's, and the session goes
// on: a restart would lose the reading the next delta is taken from.
func TestABandIsMovedWithoutARestart(t *testing.T) {
	c := &collector{}
	var mu sync.Mutex
	var judged []float64
	s := NewScheduler()
	s.Persist = c.persist
	s.Evaluate = func(_, _ string, _ []Sample, bands map[string]*Threshold) error {
		mu.Lock()
		defer mu.Unlock()
		if b := bands["1.1"]; b != nil {
			judged = append(judged, *b.Max)
		}
		return nil
	}
	defer s.StopAll()
	s.Start(SessionSpec{ID: "s", OIDs: []string{"1.1"}, Targets: []string{"a"}, Interval: minInterval, Fetch: counterFetch(5),
		Thresholds: map[string]*Threshold{"1.1": {Max: f64(90)}}})
	last := func() (n int, v float64) {
		mu.Lock()
		defer mu.Unlock()
		if n = len(judged); n > 0 {
			v = judged[n-1]
		}
		return n, v
	}
	waitFor(t, func() bool { n, _ := last(); return n > 0 }, "a first round")
	s.SetThresholds("s", map[string]*Threshold{"1.1": {Max: f64(95)}})
	s.SetThresholds("nobody", nil)
	waitFor(t, func() bool { _, v := last(); return v == 95 }, "a round judged by the new band")

	points, _, _ := c.snapshot()
	for i, p := range points {
		if i > 0 && (p.Delta == nil || *p.Delta != 5) {
			t.Errorf("reading %d lost what it is compared with: %+v", i, p)
		}
	}
}

// A session given something else to poll goes on: what it already read keeps
// its last samples, what it no longer reads is forgotten, and what is new is
// read without waiting for a period that may be an hour.
func TestWhatIsPolledChangesWithoutARestart(t *testing.T) {
	c := &collector{}
	var mu sync.Mutex
	var changes [][2][]string
	s := NewScheduler()
	s.Persist = c.persist
	s.OnChange = func(was, is SessionSpec) {
		mu.Lock()
		defer mu.Unlock()
		changes = append(changes, [2][]string{was.OIDs, is.OIDs})
	}
	defer s.StopAll()
	spec := SessionSpec{ID: "s", OIDs: []string{"1.1", "1.2"}, Targets: []string{"a"}, Interval: minInterval, Fetch: counterFetch(5)}
	if s.Change(spec) {
		t.Error("a session that is not running was changed")
	}
	s.Start(spec)
	count := func(oid string) (n int) {
		points, _, _ := c.snapshot()
		for _, p := range points {
			if p.OID == oid {
				n++
			}
		}
		return n
	}
	waitFor(t, func() bool { return count("1.2") > 0 }, "a first round")
	spec.OIDs = []string{"1.1", "1.3"}
	spec.Interval = time.Hour
	if !s.Change(spec) {
		t.Fatal("a running session was not changed")
	}
	waitFor(t, func() bool { return count("1.3") > 0 }, "the new reading, an hour early")
	mu.Lock()
	if len(changes) != 1 || !slices.Equal(changes[0][0], []string{"1.1", "1.2"}) || !slices.Equal(changes[0][1], spec.OIDs) {
		t.Errorf("said %v", changes)
	}
	mu.Unlock()
	gone := count("1.2")

	spec.OIDs, spec.Interval = []string{"1.1", "1.2", "1.3"}, minInterval
	s.Change(spec)
	waitFor(t, func() bool { return count("1.2") > gone+1 }, "a reading put back")
	points, _, _ := c.snapshot()
	n := map[string]int{}
	for _, p := range points {
		n[p.OID]++
		first := n[p.OID] == 1 || p.OID == "1.2" && n[p.OID] == gone+1
		if first != (p.Delta == nil) {
			t.Errorf("reading %d of %s: delta %v", n[p.OID], p.OID, p.Delta)
		}
	}
}

// How much is polled is what the sessions ask for at the pace they have.
func TestHowMuchIsPolled(t *testing.T) {
	s := NewScheduler()
	s.Persist = func([]Point) {}
	none := func(context.Context, []string, []string) []Reading { return nil }
	defer s.StopAll()
	if l := s.Load(); l != (Load{}) {
		t.Errorf("with nothing to poll: %+v", l)
	}
	s.Start(SessionSpec{ID: "a", OIDs: []string{"1.3.6.1.2.1.1.3.0", "1.3.6.1.2.1.1.5.0"}, Targets: []string{"10.0.0.1", "10.0.0.2"}, Interval: 10 * time.Second, Fetch: none})
	s.Start(SessionSpec{ID: "b", OIDs: []string{"1.3.6.1.2.1.1.3.0"}, Targets: []string{"10.0.0.2"}, Interval: time.Minute, Fetch: none})
	var l Load
	for range 3000 {
		if l = s.Load(); l.Devices == 2 && l.PerMinute > 24 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if l.Sessions != 2 || l.Devices != 2 || l.PerMinute != 25 || l.Late != 0 {
		t.Errorf("%+v", l)
	}
	s.Stop("a")
	if l := s.Load(); l.Sessions != 1 || l.Devices != 1 || l.PerMinute != 1 {
		t.Errorf("once one is stopped: %+v", l)
	}
}
