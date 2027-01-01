package monitor

import (
	"testing"
	"time"

	"SnmpLens/pkg/events"
)

type harness struct {
	*Evaluator
	recorded []events.Event
	saved    []EpisodeRecord
	deleted  []string
}

func newHarness() *harness {
	h := &harness{Evaluator: NewEvaluator()}
	h.Record = func(e events.Event, _ string) error {
		h.recorded = append(h.recorded, e)
		return nil
	}
	h.SaveEpi = func(r EpisodeRecord) error { h.saved = append(h.saved, r); return nil }
	h.DeleteEpi = func(k string) error { h.deleted = append(h.deleted, k); return nil }
	h.NewCorrID = func() string { return "corr-fixed" }
	return h
}

func (h *harness) kinds() []string {
	out := make([]string, 0, len(h.recorded))
	for _, e := range h.recorded {
		out = append(out, e.Kind)
	}
	return out
}

func at(sec int) string {
	return time.Date(2026, 9, 1, 10, 0, sec, 0, time.UTC).Format(time.RFC3339)
}

func f(v float64) *float64 { return &v }

func maxThreshold(max float64, forSeconds int) map[string]*Threshold {
	return map[string]*Threshold{"oid1": {Max: f(max), ForSeconds: forSeconds, AlertEnabled: true}}
}

func sample(sec int, value *float64) []Sample {
	return []Sample{{Target: "10.0.0.1", OID: "oid1", Timestamp: at(sec), Value: value}}
}

// The dwell time is the whole point: a single sample outside the band is noise,
// the same condition held for 30s is an incident.
func TestThresholdFiresOnlyAfterDwellAndOncePerEpisode(t *testing.T) {
	h := newHarness()
	th := maxThreshold(100, 30)

	h.Ingest("s1", "session", sample(0, f(50)), th)   // inside
	h.Ingest("s1", "session", sample(10, f(150)), th) // breach starts
	h.Ingest("s1", "session", sample(20, f(150)), th) // 10s held
	h.Ingest("s1", "session", sample(30, f(150)), th) // 20s held

	if len(h.recorded) != 0 {
		t.Fatalf("alerted before the dwell elapsed: %v", h.kinds())
	}

	h.Ingest("s1", "session", sample(45, f(150)), th) // 35s >= 30s
	if got := h.kinds(); len(got) != 1 || got[0] != events.KindThresholdOpened {
		t.Fatalf("expected one threshold.opened, got %v", got)
	}

	h.Ingest("s1", "session", sample(50, f(150)), th) // still out
	if len(h.recorded) != 1 {
		t.Fatalf("a sustained breach logged twice: %v", h.kinds())
	}
}

// An alert stream that can only say FIRED and never RECOVERED is unusable for
// on-call. The resolution must carry the SAME correlation id as its opening.
func TestThresholdResolvesAndCorrelates(t *testing.T) {
	h := newHarness()
	th := maxThreshold(100, 0)

	h.Ingest("s1", "session", sample(0, f(150)), th) // fires immediately (dwell 0)
	h.Ingest("s1", "session", sample(5, f(50)), th)  // back inside

	got := h.kinds()
	if len(got) != 2 || got[0] != events.KindThresholdOpened || got[1] != events.KindThresholdResolved {
		t.Fatalf("expected opened then resolved, got %v", got)
	}
	if h.recorded[0].CorrID == "" || h.recorded[0].CorrID != h.recorded[1].CorrID {
		t.Errorf("resolution not correlated: %q vs %q", h.recorded[0].CorrID, h.recorded[1].CorrID)
	}
	if h.recorded[0].State != events.StateOpen || h.recorded[1].State != events.StateResolved {
		t.Errorf("states = %q / %q", h.recorded[0].State, h.recorded[1].State)
	}
	if len(h.deleted) != 1 {
		t.Errorf("episode not closed in the store: %v", h.deleted)
	}
}

func TestNoResolutionWithoutAnOpening(t *testing.T) {
	h := newHarness()
	th := maxThreshold(100, 30)

	h.Ingest("s1", "session", sample(0, f(150)), th) // breach starts, never fires
	h.Ingest("s1", "session", sample(5, f(50)), th)  // clears early

	if len(h.recorded) != 0 {
		t.Fatalf("a breach that never alerted produced events: %v", h.kinds())
	}
}

// A target that goes completely dark has no value to compare, so threshold
// alerting is blind to it — reachability is what makes it visible.
func TestReachabilityDownAndUp(t *testing.T) {
	h := newHarness()
	th := maxThreshold(100, 0)

	h.Ingest("s1", "session", sample(0, f(50)), th)
	if len(h.recorded) != 0 {
		t.Fatalf("unexpected events while healthy: %v", h.kinds())
	}

	dead := []Sample{{Target: "10.0.0.1", OID: "oid1", Timestamp: at(10), Value: nil, Error: "timeout"}}
	h.Ingest("s1", "session", dead, th)
	h.Ingest("s1", "session", dead, th) // still dark: must not repeat

	if got := h.kinds(); len(got) != 1 || got[0] != events.KindReachabilityDown {
		t.Fatalf("expected exactly one reachability.down, got %v", got)
	}
	if h.recorded[0].Params["error"] != "timeout" {
		t.Errorf("failure reason not carried: %+v", h.recorded[0].Params)
	}

	h.Ingest("s1", "session", sample(20, f(50)), th)
	if got := h.kinds(); len(got) != 2 || got[1] != events.KindReachabilityUp {
		t.Fatalf("expected a recovery, got %v", got)
	}
}

// Below -> above is a different incident, not a continuation of the first.
func TestFlippingDirectionStartsANewEpisode(t *testing.T) {
	h := newHarness()
	th := map[string]*Threshold{"oid1": {Min: f(10), Max: f(100), ForSeconds: 0, AlertEnabled: true}}

	h.Ingest("s1", "session", sample(0, f(5)), th)   // below
	h.Ingest("s1", "session", sample(5, f(500)), th) // above

	got := h.kinds()
	if len(got) != 2 {
		t.Fatalf("expected two openings, got %v", got)
	}
	if h.recorded[0].Params["kind"] != "below" || h.recorded[1].Params["kind"] != "above" {
		t.Errorf("directions = %v / %v", h.recorded[0].Params["kind"], h.recorded[1].Params["kind"])
	}
}

// A restart must not re-announce an incident that was already reported.
func TestRestoreSuppressesAlreadyFiredEpisode(t *testing.T) {
	h := newHarness()
	th := maxThreshold(100, 0)

	h.Restore([]EpisodeRecord{{
		DedupKey:  thresholdKey("s1", "10.0.0.1", "oid1"),
		Kind:      "above",
		SessionID: "s1",
		Target:    "10.0.0.1",
		OID:       "oid1",
		FirstSeen: at(0),
		FiredAt:   at(1),
		CorrID:    "corr-old",
	}})

	h.Ingest("s1", "session", sample(30, f(150)), th) // still breaching
	if len(h.recorded) != 0 {
		t.Fatalf("re-announced a restored incident: %v", h.kinds())
	}

	h.Ingest("s1", "session", sample(40, f(50)), th) // recovers
	got := h.kinds()
	if len(got) != 1 || got[0] != events.KindThresholdResolved {
		t.Fatalf("expected the restored incident to resolve, got %v", got)
	}
	if h.recorded[0].CorrID != "corr-old" {
		t.Errorf("resolution lost the original correlation id: %q", h.recorded[0].CorrID)
	}
}

func TestDisabledThresholdNeverAlerts(t *testing.T) {
	h := newHarness()
	th := map[string]*Threshold{"oid1": {Max: f(100), AlertEnabled: false}}

	h.Ingest("s1", "session", sample(0, f(9999)), th)
	if len(h.recorded) != 0 {
		t.Fatalf("alerted on a disabled threshold: %v", h.kinds())
	}
}

// A reading a session no longer takes closes what was open about it, with the
// opening's correlation; one that was never said, or another session's, is not
// spoken of.
func TestAReadingNoLongerWatchedClosesItsEpisode(t *testing.T) {
	h := newHarness()
	h.Ingest("s1", "session", sample(0, f(150)), maxThreshold(100, 0)) // fires
	h.Ingest("s2", "other", sample(0, f(150)), maxThreshold(100, 0))
	h.Ingest("s1", "session", []Sample{{Target: "10.0.0.1", OID: "oid2", Timestamp: at(0), Value: f(150)}},
		map[string]*Threshold{"oid2": {Max: f(100), ForSeconds: 600, AlertEnabled: true}}) // out of its band, not yet said
	h.recorded = nil

	none := func(string) bool { return false }
	if err := h.Unwatch("s1", "Server", none, func(string) string { return "Load" }); err != nil {
		t.Fatal(err)
	}
	if len(h.recorded) != 1 {
		t.Fatalf("recorded %v, want one event", h.kinds())
	}
	e := h.recorded[0]
	if e.Kind != events.KindThresholdUnwatched || e.State != events.StateResolved || e.CorrID != "corr-fixed" || e.OID != "oid1" ||
		e.SessionName != "Server" || e.Params["oid"] != "Load" {
		t.Errorf("the event: %+v", e)
	}
	if len(h.deleted) != 2 {
		t.Errorf("episodes closed in the store: %v", h.deleted)
	}
	h.recorded = nil
	h.Ingest("s2", "other", sample(5, f(50)), maxThreshold(100, 0))
	if got := h.kinds(); len(got) != 1 || got[0] != events.KindThresholdResolved {
		t.Errorf("the other session's incident: %v", got)
	}
}

// The end of an incident says when it began, and is tied to the event that
// said so.
func TestAnEndSaysWhenItBegan(t *testing.T) {
	h := newHarness()
	th := maxThreshold(100, 0)
	h.Ingest("s1", "session", sample(0, f(150)), th)
	h.Ingest("s1", "session", sample(40, f(50)), th)
	down := []Sample{{Target: "10.0.0.2", OID: "oid1", Timestamp: at(0), Error: "timeout"}}
	for range 10 {
		h.Ingest("s1", "session", down, nil)
	}
	h.Ingest("s1", "session", []Sample{{Target: "10.0.0.2", OID: "oid1", Timestamp: at(50), Value: f(1)}}, nil)
	ends := 0
	for _, e := range h.recorded {
		if e.CorrID == "" || e.Params["startedAt"] != at(0) {
			t.Errorf("%s is tied by %q and began at %v", e.Kind, e.CorrID, e.Params["startedAt"])
		}
		if e.State != events.StateResolved {
			continue
		}
		ends++
		if want := map[string]int{events.KindReachabilityUp: 50, events.KindThresholdResolved: 40}[e.Kind]; e.Params["durationSeconds"] != want {
			t.Errorf("%s lasted %v s, want %d", e.Kind, e.Params["durationSeconds"], want)
		}
	}
	if ends != 2 {
		t.Errorf("%d incidents ended, want 2: %v", ends, h.kinds())
	}
}

// A state that is wrong is one number among others, on neither side of anything, and its
// alert says its name.
func TestAWrongStateIsAnEpisode(t *testing.T) {
	h := newHarness()
	th := map[string]*Threshold{"oid1": {Is: map[string]string{"11": "degraded", "12": ""}, ForSeconds: 60, AlertEnabled: true}}
	for i, v := range []float64{1, 13, 11, 11, 12, 1, 12.5} {
		if err := h.Ingest("s1", "nas", sample(i*30, f(v)), th); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.recorded) != 2 || h.recorded[1].Kind != events.KindThresholdResolved {
		t.Fatalf("recorded %v", h.kinds())
	}
	e := h.recorded[0]
	if e.TitleKey != "events.kind.threshold.state" || e.Params["state"] != "12" || e.Params["kind"] != "is" || e.Summary != "oid1 on 10.0.0.1 is 12 (held 60s)" {
		t.Errorf("it says %q, %v", e.Summary, e.Params)
	}

	h = newHarness()
	th["oid1"].ForSeconds = 0
	h.Ingest("s1", "nas", sample(0, f(11)), th)
	if e := h.recorded[0]; e.Params["state"] != "degraded" || e.Summary != "oid1 on 10.0.0.1 is degraded (held 0s)" {
		t.Errorf("it says %q, %v", e.Summary, e.Params)
	}
}

// A device asked for texts, or for what it has not, answers all the same.
func TestADeviceThatAnswersATextIsReached(t *testing.T) {
	h := newHarness()
	h.Ingest("s1", "session", []Sample{{Target: "a", OID: "text", Timestamp: at(0), Answered: true}}, nil)
	h.Ingest("s1", "session", []Sample{{Target: "a", OID: "text", Timestamp: at(5), Error: "noSuchInstance", Answered: true}}, nil)
	if len(h.recorded) != 0 {
		t.Errorf("it is said to be %v", h.kinds())
	}
	h.Ingest("s1", "session", []Sample{{Target: "a", OID: "text", Timestamp: at(10), Error: "request timeout"}}, nil)
	h.Ingest("s1", "session", []Sample{{Target: "a", OID: "text", Timestamp: at(15), Answered: true}}, nil)
	if got := h.kinds(); len(got) != 2 || got[0] != events.KindReachabilityDown || got[1] != events.KindReachabilityUp {
		t.Errorf("silent, then back, it is said to be %v", got)
	}
}
