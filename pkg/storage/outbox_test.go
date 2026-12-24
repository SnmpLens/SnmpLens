package storage

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/notify"
)

// The outbox is what makes a notification survive a closed window, a crash and
// a relay that is down for an hour. Every function below was at 0% coverage:
// the whole durable half of the alerting path was verified only by the app
// happening to work.

func alertEvent(id string) events.Event {
	return events.Event{
		ID:       id,
		Ts:       "2026-01-01T00:00:00Z",
		Category: events.CategoryThreshold,
		Kind:     events.KindThresholdOpened,
		Severity: events.SevMajor.String(),
		Source:   "10.0.0.1",
		Summary:  "over the line",
	}
}

func queueOne(t *testing.T, st *Storage, eventID, sinkID string) notify.Queued {
	t.Helper()
	if err := st.EnqueueDeliveries(alertEvent(eventID), []string{sinkID}, "subject", "body"); err != nil {
		t.Fatalf("EnqueueDeliveries: %v", err)
	}
	due, err := allDue(st, 50)
	if err != nil {
		t.Fatalf("DueDeliveries: %v", err)
	}
	for _, q := range due {
		if q.SinkID == sinkID && q.Event.ID == eventID {
			return q
		}
	}
	t.Fatalf("the delivery just queued for %q is not due", sinkID)
	return notify.Queued{}
}

// What is queued must come back out intact: the dispatcher never reads the
// journal, so this snapshot IS the alert. A field lost here is a field missing
// from the mail at 03:00.
func TestAQueuedDeliveryComesBackWhole(t *testing.T) {
	st := newTestStorage(t)

	e := alertEvent("evt-1")
	if err := st.EnqueueDeliveries(e, []string{"sink-a"}, "SUBJECT", "BODY"); err != nil {
		t.Fatal(err)
	}

	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("%d deliveries due, want 1", len(due))
	}
	q := due[0]
	if q.SinkID != "sink-a" || q.Subject != "SUBJECT" || q.Body != "BODY" {
		t.Errorf("delivery came back as %+v", q)
	}
	if q.Attempts != 0 {
		t.Errorf("a new delivery already has %d attempts", q.Attempts)
	}
	if q.Event.Summary != e.Summary || q.Event.Source != e.Source ||
		q.Event.Severity != e.Severity || q.Event.Kind != e.Kind {
		t.Errorf("the event snapshot lost fields: %+v", q.Event)
	}
}

// One event, several destinations: one row each, and each is due.
func TestEnqueueQueuesOneRowPerSink(t *testing.T) {
	st := newTestStorage(t)

	if err := st.EnqueueDeliveries(alertEvent("evt-2"),
		[]string{"mail", "syslog", "hook"}, "s", "b"); err != nil {
		t.Fatal(err)
	}
	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 3 {
		t.Fatalf("%d deliveries due, want one per sink", len(due))
	}
}

// Routing the same event twice must not send it twice. The UNIQUE(event_id,
// sink_id) plus INSERT OR IGNORE is the guard, and it is the only one.
func TestEnqueueingTheSameEventTwiceQueuesItOnce(t *testing.T) {
	st := newTestStorage(t)

	for i := 0; i < 3; i++ {
		if err := st.EnqueueDeliveries(alertEvent("evt-3"), []string{"mail"}, "s", "b"); err != nil {
			t.Fatal(err)
		}
	}
	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Errorf("%d deliveries queued for one event and one sink", len(due))
	}
}

// A delivery scheduled for the future must not come back. Without this the
// backoff means nothing and a relay that is down is hammered every 15 seconds.
func TestADeliveryScheduledForLaterIsNotDue(t *testing.T) {
	st := newTestStorage(t)
	q := queueOne(t, st, "evt-4", "mail")

	if err := st.MarkFailed(q.ID, "connection refused", time.Now().Add(10*time.Minute), false); err != nil {
		t.Fatal(err)
	}

	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Errorf("a delivery backed off for 10 minutes came back immediately: %+v", due)
	}

	// And it IS still pending — backing off must not lose it.
	pending, err := st.ListDeliveries("pending", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("%d pending rows, want the one backing off", len(pending))
	}
	if pending[0].Attempts != 1 {
		t.Errorf("attempts = %d after one failure, want 1", pending[0].Attempts)
	}
	if pending[0].LastError == "" {
		t.Error("the failure was not recorded, so the operator cannot see why")
	}
}

// The backoff having elapsed, it comes back.
func TestADeliveryWhoseBackoffHasElapsedIsDueAgain(t *testing.T) {
	st := newTestStorage(t)
	q := queueOne(t, st, "evt-5", "mail")

	if err := st.MarkFailed(q.ID, "connection refused", time.Now().Add(-time.Minute), false); err != nil {
		t.Fatal(err)
	}
	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("%d due, want the retry", len(due))
	}
	if due[0].Attempts != 1 {
		t.Errorf("the retry came back with %d attempts; the dispatcher counts on this "+
			"to know when to give up", due[0].Attempts)
	}
}

// A dead letter is never delivered again — but it is kept, because it is the
// only record that an alert never arrived.
func TestADeadLetterIsNeverDueAndIsKept(t *testing.T) {
	st := newTestStorage(t)
	q := queueOne(t, st, "evt-6", "mail")

	if err := st.MarkFailed(q.ID, "535 authentication failed", time.Now().Add(-time.Hour), true); err != nil {
		t.Fatal(err)
	}
	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Errorf("a dead letter was handed back for delivery: %+v", due)
	}
	dead, err := st.ListDeliveries("dead", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(dead) != 1 {
		t.Fatalf("%d dead letters, want the one — it is the only trace of a lost alert", len(dead))
	}
	if dead[0].LastError == "" {
		t.Error("a dead letter with no reason tells the operator nothing")
	}
}

// A sent delivery is not sent twice.
func TestMarkSentTakesItOutOfTheQueue(t *testing.T) {
	st := newTestStorage(t)
	q := queueOne(t, st, "evt-7", "mail")

	if err := st.MarkSent(q.ID); err != nil {
		t.Fatal(err)
	}
	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Errorf("a sent delivery is still queued: %+v", due)
	}
	sent, err := st.ListDeliveries("sent", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("%d sent rows, want 1", len(sent))
	}
	if sent[0].LastError != "" {
		t.Errorf("a stale error survived a successful send: %q", sent[0].LastError)
	}
}

// Retrying a dead letter must give it the FULL retry policy back, not one
// attempt. attempts was left at MaxAttempts, and Drain gives up when
// attempts+1 >= MaxAttempts — so a retried delivery died again on its first
// failure, with no backoff and no second try, which is not what asking to retry
// something means.
func TestRetryingADeadLetterRestoresItsAttempts(t *testing.T) {
	st := newTestStorage(t)
	q := queueOne(t, st, "evt-8", "mail")

	for i := 0; i < notify.MaxAttempts; i++ {
		dead := i == notify.MaxAttempts-1
		if err := st.MarkFailed(q.ID, "relay down", time.Now().Add(-time.Hour), dead); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RetryDelivery(q.ID); err != nil {
		t.Fatal(err)
	}

	due, err := allDue(st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("the retried delivery is not due: %d rows", len(due))
	}
	if due[0].Attempts != 0 {
		t.Errorf("attempts = %d after a retry; Drain gives up at %d, so this delivery "+
			"dies again on its first failure", due[0].Attempts, notify.MaxAttempts)
	}
	rows, err := st.ListDeliveries("pending", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 1 && rows[0].LastError != "" {
		t.Errorf("the old failure is still shown against a delivery being retried: %q",
			rows[0].LastError)
	}
}

// Trimming keeps what an operator still needs. Deleting a pending row loses the
// alert outright; deleting a dead letter destroys the only evidence one was
// lost.
func TestTrimOutboxRemovesOnlyOldSentRows(t *testing.T) {
	st := newTestStorage(t)

	sent := queueOne(t, st, "evt-old-sent", "mail")
	if err := st.MarkSent(sent.ID); err != nil {
		t.Fatal(err)
	}
	deadRow := queueOne(t, st, "evt-old-dead", "mail")
	if err := st.MarkFailed(deadRow.ID, "gone", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	queueOne(t, st, "evt-old-pending", "mail")

	// Everything was created now, so a window of an hour keeps it all.
	if err := st.TrimOutbox(time.Hour); err != nil {
		t.Fatal(err)
	}
	all, err := st.ListDeliveries("", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("trimming inside the retention window removed rows: %d left of 3", len(all))
	}

	// Age every row by a week, the way real retention works — the cutoff is
	// compared against created_at, which is written at second precision, so a
	// zero window would not put a row created this same second past it.
	if _, err := st.db.Exec(`UPDATE notify_outbox SET created_at = ?`,
		time.Now().Add(-7*24*time.Hour).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := st.TrimOutbox(time.Hour); err != nil {
		t.Fatal(err)
	}
	all, err = st.ListDeliveries("", 50)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]int{}
	for _, d := range all {
		states[d.State]++
	}
	if states["sent"] != 0 {
		t.Errorf("%d sent rows survived the trim", states["sent"])
	}
	if states["dead"] != 1 {
		t.Error("a dead letter was trimmed: the only record that an alert was lost")
	}
	if states["pending"] != 1 {
		t.Error("a pending delivery was trimmed: the alert is simply gone")
	}
}

// allDue is what is due for every destination, up to limit each.
func allDue(st *Storage, limit int) ([]notify.Queued, error) {
	sinks, err := st.DueSinks()
	if err != nil {
		return nil, err
	}
	var out []notify.Queued
	for _, id := range sinks {
		due, err := st.DueDeliveries(id, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, due...)
	}
	return out, nil
}

// The limit is honoured, and the oldest go first — otherwise a backlog starves
// the deliveries that have been waiting longest. Another destination's backlog
// is no part of it, and what was queued within one second leaves in order: the
// time is kept to the second, and a linkUp must not overtake its linkDown.
func TestDueDeliveriesRespectsTheLimitOldestFirst(t *testing.T) {
	st := newTestStorage(t)

	for i := 0; i < 5; i++ {
		q := queueOne(t, st, fmt.Sprintf("evt-late-%d", i), "sink-late")
		// Stagger the retry times so the ordering is defined, the last queued
		// having waited longest.
		if err := st.MarkFailed(q.ID, "later",
			time.Now().Add(-time.Duration(10+i)*time.Minute), false); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		e := events.Event{ID: fmt.Sprintf("evt-now-%d", i), Kind: events.KindTrapReceived}
		if err := st.EnqueueDeliveries(e, []string{"sink-now"}, "s", "b"); err != nil {
			t.Fatal(err)
		}
	}

	for sink, want := range map[string]string{
		"sink-late": "evt-late-4 evt-late-3 evt-late-2",
		"sink-now":  "evt-now-0 evt-now-1 evt-now-2",
	} {
		due, err := st.DueDeliveries(sink, 3)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, q := range due {
			got = append(got, q.Event.ID)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", sink, got, want)
		}
	}
	if sinks, err := st.DueSinks(); err != nil || len(sinks) != 2 {
		t.Errorf("destinations due: %v, %v", sinks, err)
	}
}

// What is due for a destination nothing reaches is counted one attempt, each
// row by its own count, and what is not due or is another's is left alone.
func TestABacklogFailsTogether(t *testing.T) {
	st := newTestStorage(t)
	add := func(event, sink string, tried int, next time.Time) {
		t.Helper()
		if err := st.EnqueueDeliveries(events.Event{ID: event}, []string{sink}, "s", "b"); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE notify_outbox SET attempts = ?, next_try_at = ? WHERE event_id = ?`,
			tried, next.UTC().Format(time.RFC3339), event); err != nil {
			t.Fatal(err)
		}
	}
	past, later := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	add("new", "dead", 0, past)
	add("tried", "dead", 3, past)
	add("last", "dead", notify.MaxAttempts-1, past)
	add("waiting", "dead", 1, later)
	add("other", "alive", 0, past)

	dead, err := st.FailDue("dead", "no route to host")
	if err != nil || dead != 1 {
		t.Fatalf("%d given up, %v", dead, err)
	}
	rows, err := st.ListDeliveries("", 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range rows {
		got[d.EventID] = fmt.Sprintf("%s %d %q", d.State, d.Attempts, d.LastError)
		next, _ := time.Parse(time.RFC3339, d.NextTryAt)
		if d.EventID == "tried" && time.Until(next).Round(10*time.Second) != notify.Backoff(4) {
			t.Errorf("a fourth failure waits %v, want %v", time.Until(next), notify.Backoff(4))
		}
	}
	for event, want := range map[string]string{
		"new":     `pending 1 "no route to host"`,
		"tried":   `pending 4 "no route to host"`,
		"last":    `dead 6 "no route to host"`,
		"waiting": `pending 1 ""`,
		"other":   `pending 0 ""`,
	} {
		if got[event] != want {
			t.Errorf("%s: %s, want %s", event, got[event], want)
		}
	}
}

// The delivered rows have a ceiling as the dead ones do, and a delivery with
// nothing to say leaves no row at all.
func TestDeliveredRowsHaveACeiling(t *testing.T) {
	st := newTestStorage(t)
	for i := range 6 {
		q := queueOne(t, st, fmt.Sprintf("evt-%d", i), "sink")
		done := st.MarkSent
		if i == 5 {
			done = st.Discard
		}
		if err := done(q.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.TrimDelivered(2); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListDeliveries("", 10)
	if err != nil || len(rows) != 2 || rows[0].EventID != "evt-4" || rows[1].EventID != "evt-3" {
		t.Errorf("kept %+v, %v", rows, err)
	}
}

func TestDeleteSinkAndDeleteRouteRemoveTheirRows(t *testing.T) {
	st := newTestStorage(t)

	sink, err := st.SaveSink(notify.SinkConfig{Name: "NOC", Kind: notify.SinkWebhook, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.SaveRoute(notify.Route{Name: "all", Enabled: true, SinkIDs: []string{sink.ID}})
	if err != nil {
		t.Fatal(err)
	}

	if err := st.DeleteSink(sink.ID); err != nil {
		t.Fatal(err)
	}
	sinks, err := st.ListSinks()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sinks {
		if s.ID == sink.ID {
			t.Error("the destination is still listed after being deleted")
		}
	}

	if err := st.DeleteRoute(route.ID); err != nil {
		t.Fatal(err)
	}
	routes, err := st.ListRoutes()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		if r.ID == route.ID {
			t.Error("the rule is still listed after being deleted")
		}
	}

	// Deleting something that is not there is not an error: two windows, or a
	// double click, must not produce a failure the operator has to interpret.
	if err := st.DeleteSink(sink.ID); err != nil {
		t.Errorf("deleting an absent destination failed: %v", err)
	}
	if err := st.DeleteRoute(route.ID); err != nil {
		t.Errorf("deleting an absent rule failed: %v", err)
	}
}

// TrimOutbox existed, was documented as the retention policy, and had NO CALLER
// anywhere in the app: the event journal has a trimmer, the outbox had none.
// Measured before this — 30 breaches through the real chain left 30 'sent' rows,
// each holding the full event JSON plus the rendered subject and body, still
// there after every delivery succeeded.
func TestDeliveredRowsAreTrimmedWithoutBeingAskedTo(t *testing.T) {
	st := newTestStorage(t)

	// Older than the retention window, so a trim that runs will take them.
	old := time.Now().Add(-OutboxRetention - 24*time.Hour).UTC().Format(time.RFC3339)

	for i := 0; i < 200; i++ {
		q := queueOne(t, st, fmt.Sprintf("evt-bulk-%d", i), "mail")
		if err := st.MarkSent(q.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := st.db.Exec(`UPDATE notify_outbox SET created_at = ? WHERE id = ?`, old, q.ID); err != nil {
			t.Fatal(err)
		}
	}

	rows, err := st.ListDeliveries("sent", 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) >= 200 {
		t.Errorf("%d delivered rows are still there after 200 sends; nothing is "+
			"trimming the outbox and monitoring.db grows without bound", len(rows))
	}
}

// And the trimming must never reach a delivery that is still owed, or one whose
// failure is the only record that an alert was lost.
func TestAutomaticTrimmingSparesPendingAndDeadRows(t *testing.T) {
	st := newTestStorage(t)
	old := time.Now().Add(-OutboxRetention - 24*time.Hour).UTC().Format(time.RFC3339)

	pending := queueOne(t, st, "evt-still-owed", "mail")
	deadRow := queueOne(t, st, "evt-lost", "mail")
	if err := st.MarkFailed(deadRow.ID, "relay gone", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`UPDATE notify_outbox SET created_at = ?`, old); err != nil {
		t.Fatal(err)
	}

	// Enough sends to trigger the periodic trim several times over.
	for i := 0; i < 200; i++ {
		q := queueOne(t, st, fmt.Sprintf("evt-noise-%d", i), "hook")
		if err := st.MarkSent(q.ID); err != nil {
			t.Fatal(err)
		}
	}

	all, err := st.ListDeliveries("", 500)
	if err != nil {
		t.Fatal(err)
	}
	var sawPending, sawDead bool
	for _, d := range all {
		if d.ID == pending.ID {
			sawPending = true
		}
		if d.ID == deadRow.ID {
			sawDead = true
		}
	}
	if !sawPending {
		t.Error("a pending delivery was trimmed: the alert is simply gone")
	}
	if !sawDead {
		t.Error("a dead letter was trimmed: the only record that an alert was lost")
	}
}

// What a program printed stays with its delivery, the last attempt's in place
// of the one before; a database whose column could not be added loses that and
// nothing else.
func TestWhatWasAnsweredIsKeptWithTheDelivery(t *testing.T) {
	st := newTestStorage(t)
	q := queueOne(t, st, "evt-1", "sink-a")
	output := func() string {
		t.Helper()
		all, err := st.ListDeliveries("", 10)
		if err != nil || len(all) != 1 {
			t.Fatalf("%d deliveries, %v", len(all), err)
		}
		return all[0].Output
	}
	if got := output(); got != "" {
		t.Errorf("before it was sent: %q", got)
	}
	for _, said := range []string{"no such queue", "ticket 42\nopened"} {
		if err := st.KeepOutput(q.ID, said); err != nil {
			t.Fatal(err)
		}
		if got := output(); got != said {
			t.Errorf("%q, not %q", got, said)
		}
	}
	if err := st.MarkSent(q.ID); err != nil {
		t.Fatal(err)
	}
	if got := output(); got != "ticket 42\nopened" {
		t.Errorf("once sent: %q", got)
	}

	st.haveOutput = false
	if err := st.KeepOutput(q.ID, "x"); err != nil || output() != "" {
		t.Errorf("without the column: %v", err)
	}
}
