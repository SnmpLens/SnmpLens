// Package monitor turns polling samples into incidents.
//
// An incident is an episode, not a sample: "below 5" is often one noisy poll,
// while "below 5 for 30s" is something worth waking someone for. So a breach is
// tracked from the moment the value leaves its band, becomes an alert only once
// it has held for the configured dwell time, and — crucially — is CLOSED with a
// matching resolution event when the value comes back.
//
// That closing event is what makes forwarding usable: an alert stream that can
// only ever say FIRED and never RECOVERED is a spam cannon, not an alerting
// system.
package monitor

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"SnmpLens/pkg/events"
)

// Threshold is the alert band for one OID.
type Threshold struct {
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Is are the states that are wrong, and what each is called.
	Is           map[string]string `json:"is,omitempty"`
	ForSeconds   int               `json:"forSeconds,omitempty"`
	AlertEnabled bool              `json:"alertEnabled"`
}

// Sample is one polled value. Value is nil when the poll failed or returned
// something non-numeric; Error carries why.
type Sample struct {
	Target    string   `json:"target"`
	OID       string   `json:"oid"`
	Timestamp string   `json:"timestamp"`
	Value     *float64 `json:"value"`
	Error     string   `json:"error,omitempty"`
	// Name is what an alert calls a computed value, whose OID is a key.
	Name string `json:"name,omitempty"`
	// Derived says it was computed from other readings of the round, which are
	// what says whether the target answers.
	Derived bool `json:"derived,omitempty"`
	// Answered says that the target did, be it with a text or to say that it has no such
	// object: neither is a number, and neither is a device that does not answer.
	Answered bool `json:"-"`
}

// called is what an event calls what was read.
func (s Sample) called() string {
	if s.Name != "" {
		return s.Name
	}
	return s.OID
}

// EpisodeRecord is an in-progress breach, persisted so a restart resumes it
// instead of re-raising an incident that was already reported.
type EpisodeRecord struct {
	DedupKey  string `json:"dedupKey"`
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	Target    string `json:"target"`
	OID       string `json:"oid"`
	FirstSeen string `json:"firstSeen"`
	FiredAt   string `json:"firedAt"`
	CorrID    string `json:"corrId"`
}

// Evaluator holds episode state and emits events. Its dependencies are plain
// function values so this package needs no knowledge of storage.
type Evaluator struct {
	Record     func(events.Event, string) error
	SaveEpi    func(EpisodeRecord) error
	DeleteEpi  func(dedupKey string) error
	NewCorrID  func() string
	mu         sync.Mutex
	episodes   map[string]*EpisodeRecord
	restored   bool
	downStates map[string]outage // session|target -> since when it is unreachable
}

// outage is a target that does not answer: since when, and what ties the event
// that says it answers again to the one that said it had stopped.
type outage struct{ since, corrID, sessionID, target string }

// roundTime is when a round read a target, or now.
func roundTime(target string, samples []Sample) string {
	for _, s := range samples {
		if s.Target == target && s.Timestamp != "" {
			return s.Timestamp
		}
	}
	return time.Now().UTC().Format(time.RFC3339)
}

// lasted adds to an event's params when its incident began and, for its end,
// when it ended and how long it lasted.
func lasted(params map[string]any, began, ended string) map[string]any {
	from, err := time.Parse(time.RFC3339, began)
	if err != nil {
		return params
	}
	params["startedAt"] = began
	if to, err := time.Parse(time.RFC3339, ended); err == nil {
		params["endedAt"] = ended
		params["durationSeconds"] = int(max(to.Sub(from), 0).Seconds())
	}
	return params
}

// NewEvaluator returns a ready evaluator. Missing hooks are replaced by no-ops
// so an evaluator is always safe to call.
func NewEvaluator() *Evaluator {
	return &Evaluator{
		Record:     func(events.Event, string) error { return nil },
		SaveEpi:    func(EpisodeRecord) error { return nil },
		DeleteEpi:  func(string) error { return nil },
		NewCorrID:  func() string { return fmt.Sprintf("corr-%d", time.Now().UnixNano()) },
		episodes:   map[string]*EpisodeRecord{},
		downStates: map[string]outage{},
	}
}

// Restore seeds in-memory state from persisted episodes. Without this, an
// already-reported incident re-fires as new on every restart.
func (e *Evaluator) Restore(records []EpisodeRecord) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range records {
		r := records[i]
		e.episodes[r.DedupKey] = &r
	}
	e.restored = true
}

// Standing is an alert that is open: a reading past its limit for as long as it takes,
// or a device that does not answer.
type Standing struct {
	SessionID string `json:"sessionId"`
	Target    string `json:"target"`
	// OID is the reading's, as its session has it, and "" for a device that does not
	// answer.
	OID string `json:"oid,omitempty"`
	// Kind is "below", "above", "is" or "silent".
	Kind string `json:"kind"`
	// Since is when it began, which is before it was an alert.
	Since string `json:"since"`
}

// KindSilent is the Kind of a device that does not answer.
const KindSilent = "silent"

// Standing are the alerts that are open.
func (e *Evaluator) Standing() []Standing {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Standing{}
	for _, epi := range e.episodes {
		if epi.FiredAt != "" {
			out = append(out, Standing{SessionID: epi.SessionID, Target: epi.Target, OID: epi.OID, Kind: epi.Kind, Since: epi.FirstSeen})
		}
	}
	for _, o := range e.downStates {
		out = append(out, Standing{SessionID: o.sessionID, Target: o.target, Kind: KindSilent, Since: o.since})
	}
	slices.SortFunc(out, func(a, b Standing) int {
		return cmp.Or(cmp.Compare(a.Since, b.Since), cmp.Compare(a.SessionID, b.SessionID), cmp.Compare(a.Target, b.Target), cmp.Compare(a.OID, b.OID))
	})
	return out
}

func thresholdKey(sessionID, target, oid string) string {
	return "threshold|" + sessionID + "|" + target + "|" + oid
}

func reachKey(sessionID, target string) string {
	return "reach|" + sessionID + "|" + target
}

// classify reports which bound the value is outside of, if any.
func classify(value *float64, th *Threshold) (kind string, bound float64, ok bool) {
	if th == nil || !th.AlertEnabled || value == nil {
		return "", 0, false
	}
	if th.Min != nil && *value < *th.Min {
		return "below", *th.Min, true
	}
	if th.Max != nil && *value > *th.Max {
		return "above", *th.Max, true
	}
	if _, wrong := th.Is[stateOf(*value)]; wrong {
		return "is", *value, true
	}
	return "", 0, false
}

// stateOf is a state as the bands name it: a whole number.
func stateOf(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }

// Ingest evaluates one poll's worth of samples for a session and emits any
// resulting events. thresholds is keyed by OID.
func (e *Evaluator) Ingest(sessionID, sessionName string, samples []Sample, thresholds map[string]*Threshold) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	var firstErr error
	note := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// --- Reachability, per target ---
	// A target that stops answering entirely is invisible to threshold
	// alerting: with no value there is nothing to compare, so the operator
	// would see silence rather than an incident.
	perTarget := map[string]struct{ total, failed int }{}
	for _, s := range samples {
		if s.Derived {
			continue
		}
		st := perTarget[s.Target]
		st.total++
		if !s.Answered && (s.Value == nil || s.Error != "") {
			st.failed++
		}
		perTarget[s.Target] = st
	}
	for target, st := range perTarget {
		if st.total == 0 {
			continue
		}
		key := reachKey(sessionID, target)
		down := st.failed == st.total
		was, isDown := e.downStates[key]
		if down && !isDown {
			was = outage{since: roundTime(target, samples), corrID: e.NewCorrID(), sessionID: sessionID, target: target}
			e.downStates[key] = was
			note(e.emitReachability(sessionID, sessionName, target, false, was, samples))
		} else if !down && isDown {
			delete(e.downStates, key)
			note(e.emitReachability(sessionID, sessionName, target, true, was, samples))
		}
	}

	// --- Threshold episodes, per (target, OID) ---
	for _, s := range samples {
		th := thresholds[s.OID]
		key := thresholdKey(sessionID, s.Target, s.OID)
		kind, bound, breached := classify(s.Value, th)

		if !breached {
			// Back inside the band (or unreadable): close any open episode and
			// say so, once.
			if epi, ok := e.episodes[key]; ok {
				if epi.FiredAt != "" && s.Value != nil {
					note(e.emitThresholdResolved(sessionID, sessionName, s, epi))
				}
				delete(e.episodes, key)
				note(e.DeleteEpi(key))
			}
			continue
		}

		at, err := time.Parse(time.RFC3339, s.Timestamp)
		if err != nil {
			at = time.Now().UTC()
		}

		epi, ok := e.episodes[key]
		// A flip from below to above starts a new episode, not a continuation.
		if !ok || epi.Kind != kind {
			epi = &EpisodeRecord{
				DedupKey:  key,
				Kind:      kind,
				SessionID: sessionID,
				Target:    s.Target,
				OID:       s.OID,
				FirstSeen: at.UTC().Format(time.RFC3339),
				CorrID:    e.NewCorrID(),
			}
			e.episodes[key] = epi
			note(e.SaveEpi(*epi))
		}

		if epi.FiredAt != "" {
			continue // already raised; wait for it to clear
		}

		first, err := time.Parse(time.RFC3339, epi.FirstSeen)
		if err != nil {
			first = at
		}
		held := at.Sub(first)
		if held < time.Duration(th.ForSeconds)*time.Second {
			continue // not sustained long enough yet
		}

		epi.FiredAt = at.UTC().Format(time.RFC3339)
		note(e.SaveEpi(*epi))
		note(e.emitThresholdOpened(sessionID, sessionName, s, epi, bound, th, int(held.Seconds())))
	}

	return firstErr
}

// Unwatch closes what is open about the readings a session no longer takes:
// nothing would ever say they are back in range, and whoever was told of the
// incident would wait for its end for good. called is what a reading is called.
func (e *Evaluator) Unwatch(sessionID, sessionName string, watched func(oid string) bool, called func(oid string) string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var errs []error
	for key, epi := range e.episodes {
		if epi.SessionID != sessionID || watched(epi.OID) {
			continue
		}
		if epi.FiredAt != "" {
			name := called(epi.OID)
			errs = append(errs, e.Record(events.Event{
				Ts:          time.Now().UTC().Format(time.RFC3339),
				Category:    events.CategoryThreshold,
				Kind:        events.KindThresholdUnwatched,
				Severity:    events.SevInfo.String(),
				State:       events.StateResolved,
				Source:      epi.Target,
				OID:         epi.OID,
				SessionID:   sessionID,
				SessionName: sessionName,
				DedupKey:    epi.DedupKey,
				CorrID:      epi.CorrID,
				TitleKey:    "events.kind." + events.KindThresholdUnwatched,
				Params:      map[string]any{"target": epi.Target, "oid": name},
				Summary:     fmt.Sprintf("%s on %s is no longer watched", name, epi.Target),
			}, ""))
		}
		delete(e.episodes, key)
		errs = append(errs, e.DeleteEpi(key))
	}
	return errors.Join(errs...)
}

func (e *Evaluator) emitThresholdOpened(sessionID, sessionName string, s Sample, epi *EpisodeRecord, bound float64, th *Threshold, heldSeconds int) error {
	value := *s.Value
	ev := events.Event{
		Ts:          s.Timestamp,
		Category:    events.CategoryThreshold,
		Kind:        events.KindThresholdOpened,
		Severity:    events.SevIncident.String(),
		State:       events.StateOpen,
		Source:      s.Target,
		OID:         s.OID,
		SessionID:   sessionID,
		SessionName: sessionName,
		DedupKey:    epi.DedupKey,
		CorrID:      epi.CorrID,
		TitleKey:    "events.kind." + events.KindThresholdOpened,
		Params: lasted(map[string]any{
			"target":      s.Target,
			"oid":         s.called(),
			"kind":        epi.Kind,
			"bound":       bound,
			"value":       value,
			"heldSeconds": heldSeconds,
			"forSeconds":  th.ForSeconds,
		}, epi.FirstSeen, ""),
		Summary: fmt.Sprintf("%s on %s is %s %g (value %g, held %ds)",
			s.called(), s.Target, epi.Kind, bound, value, heldSeconds),
		Value: &value,
	}
	if epi.Kind == "is" {
		word := cmp.Or(th.Is[stateOf(value)], stateOf(value))
		ev.TitleKey, ev.Params["state"] = "events.kind.threshold.state", word
		ev.Summary = fmt.Sprintf("%s on %s is %s (held %ds)", s.called(), s.Target, word, heldSeconds)
	}
	return e.Record(ev, "")
}

func (e *Evaluator) emitThresholdResolved(sessionID, sessionName string, s Sample, epi *EpisodeRecord) error {
	value := *s.Value
	ev := events.Event{
		Ts:          s.Timestamp,
		Category:    events.CategoryThreshold,
		Kind:        events.KindThresholdResolved,
		Severity:    events.SevInfo.String(),
		State:       events.StateResolved,
		Source:      s.Target,
		OID:         s.OID,
		SessionID:   sessionID,
		SessionName: sessionName,
		DedupKey:    epi.DedupKey,
		CorrID:      epi.CorrID, // ties this back to the opening event
		TitleKey:    "events.kind." + events.KindThresholdResolved,
		Params: lasted(map[string]any{
			"target": s.Target,
			"oid":    s.called(),
			"value":  value,
		}, epi.FirstSeen, s.Timestamp),
		Summary: fmt.Sprintf("%s on %s is back within range (value %g)", s.called(), s.Target, value),
		Value:   &value,
	}
	return e.Record(ev, "")
}

func (e *Evaluator) emitReachability(sessionID, sessionName, target string, up bool, was outage, samples []Sample) error {
	kind := events.KindReachabilityDown
	severity := events.SevIncident.String()
	state := events.StateOpen
	summary := target + " stopped responding"
	if up {
		kind = events.KindReachabilityUp
		severity = events.SevInfo.String()
		state = events.StateResolved
		summary = target + " is responding again"
	}

	reason := ""
	for _, s := range samples {
		if s.Target == target && s.Error != "" {
			reason = s.Error
			break
		}
	}

	ts := roundTime(target, samples)
	ended := ""
	if up {
		ended = ts
	}

	ev := events.Event{
		Ts:          ts,
		Category:    events.CategoryReachability,
		Kind:        kind,
		Severity:    severity,
		State:       state,
		Source:      target,
		SessionID:   sessionID,
		SessionName: sessionName,
		DedupKey:    reachKey(sessionID, target),
		CorrID:      was.corrID,
		TitleKey:    "events.kind." + kind,
		Params:      lasted(map[string]any{"target": target, "error": reason}, was.since, ended),
		Summary:     summary,
	}
	return e.Record(ev, "")
}
