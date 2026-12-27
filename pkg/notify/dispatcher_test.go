package notify

import (
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"SnmpLens/pkg/events"
)

// fakeQueue is an outbox in memory. A row that is sent, given up or put off is
// not due again, as in the real one.
type fakeQueue struct {
	mu        sync.Mutex
	pending   []Queued
	sent      []int64
	discarded []int64
	failed    []recordedFailure
	outputs   map[int64]string
	markErr   error // the database refusing every write
	writes    int   // how many there were
}

type recordedFailure struct {
	id   int64
	msg  string
	dead bool
}

func (q *fakeQueue) DueSinks() ([]string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var ids []string
	for _, r := range q.pending {
		if !slices.Contains(ids, r.SinkID) {
			ids = append(ids, r.SinkID)
		}
	}
	return ids, nil
}

func (q *fakeQueue) DueDeliveries(sinkID string, limit int) ([]Queued, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	var out []Queued
	for _, r := range q.pending {
		if r.SinkID == sinkID && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, nil
}

// settle takes rows out of what is due.
func (q *fakeQueue) settle(record func(), ids ...int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	if q.markErr != nil {
		return q.markErr
	}
	q.pending = slices.DeleteFunc(q.pending, func(r Queued) bool { return slices.Contains(ids, r.ID) })
	q.writes++
	record()
	return nil
}

func (q *fakeQueue) MarkSent(ids ...int64) error {
	return q.settle(func() { q.sent = append(q.sent, ids...) }, ids...)
}

func (q *fakeQueue) Discard(ids ...int64) error {
	return q.settle(func() { q.discarded = append(q.discarded, ids...) }, ids...)
}

func (q *fakeQueue) KeepOutput(id int64, output string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.outputs == nil {
		q.outputs = map[int64]string{}
	}
	q.outputs[id] = output
	return nil
}

func (q *fakeQueue) MarkFailed(id int64, msg string, _ time.Time, dead bool) error {
	return q.settle(func() { q.failed = append(q.failed, recordedFailure{id, msg, dead}) }, id)
}

func (q *fakeQueue) FailDue(sinkID, msg string) (dead int, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = slices.DeleteFunc(q.pending, func(r Queued) bool {
		if r.SinkID != sinkID {
			return false
		}
		last := r.Attempts+1 >= MaxAttempts
		if last {
			dead++
		}
		q.failed = append(q.failed, recordedFailure{r.ID, msg, last})
		return true
	})
	return dead, nil
}

type fakeSink struct {
	err  error
	sent int
	mu   sync.Mutex
}

func (f *fakeSink) Send(events.Event, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent++
	return f.err
}

func (f *fakeSink) Describe() string { return "fake" }

func queued(id int64, attempts int) Queued {
	return Queued{ID: id, SinkID: "s1", Attempts: attempts, Subject: "s", Body: "b",
		Event: events.Event{ID: "e1", Kind: events.KindTrapReceived}}
}

func TestDrainMarksSuccessfulDeliverySent(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(1, 0)}}
	sink := &fakeSink{}
	d := NewDispatcher(q, func(string) (Sink, error) { return sink, nil }, time.Hour)

	d.Drain()

	if len(q.sent) != 1 || q.sent[0] != 1 {
		t.Fatalf("delivery not marked sent: %v", q.sent)
	}
	if sink.sent != 1 {
		t.Errorf("sink called %d times, want 1", sink.sent)
	}
}

// A transient failure must be retried, not discarded.
func TestDrainRetriesTransientFailure(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(2, 0)}}
	sink := &fakeSink{err: errors.New("connection refused")}
	d := NewDispatcher(q, func(string) (Sink, error) { return sink, nil }, time.Hour)

	d.Drain()

	if len(q.failed) != 1 {
		t.Fatalf("failure not recorded: %+v", q.failed)
	}
	if q.failed[0].dead {
		t.Error("a transient failure must stay pending, not become a dead letter")
	}
}

// Retrying a bad password six times can lock an account, so a permanent failure
// gives up immediately.
func TestDrainDeadLettersPermanentFailure(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(3, 0)}}
	// A real SMTP failure carries the reply code: net/smtp returns a
	// *textproto.Error from every command, and that is what the classification
	// reads. A synthetic string would only test the text heuristic that the
	// receiver used to control.
	sink := &fakeSink{err: fmt.Errorf("smtp auth: %w",
		&textproto.Error{Code: 535, Msg: "5.7.8 authentication failed"})}
	d := NewDispatcher(q, func(string) (Sink, error) { return sink, nil }, time.Hour)

	d.Drain()

	if len(q.failed) != 1 || !q.failed[0].dead {
		t.Fatalf("permanent failure was not dead-lettered: %+v", q.failed)
	}
}

func TestDrainDeadLettersAfterMaxAttempts(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(4, MaxAttempts-1)}}
	sink := &fakeSink{err: errors.New("connection refused")}
	d := NewDispatcher(q, func(string) (Sink, error) { return sink, nil }, time.Hour)

	d.Drain()

	if len(q.failed) != 1 || !q.failed[0].dead {
		t.Fatalf("attempt %d should exhaust the budget: %+v", MaxAttempts, q.failed)
	}
}

// A sink deleted after the event was queued must not be retried forever
// against nothing.
func TestDrainDeadLettersMissingSink(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(5, 0)}}
	d := NewDispatcher(q, func(string) (Sink, error) { return nil, nil }, time.Hour)

	d.Drain()

	if len(q.failed) != 1 || !q.failed[0].dead {
		t.Fatalf("missing sink not dead-lettered: %+v", q.failed)
	}
	if !contains(q.failed[0].msg, "no longer exists") {
		t.Errorf("unhelpful error message: %q", q.failed[0].msg)
	}
}

// A credential that cannot be read now may be in a moment: what was to be sent with it
// neither leaves without it nor is given up, whatever the words of the reason.
func TestDrainKeepsWhatACredentialCouldNotBeReadFor(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(5, 0)}}
	d := NewDispatcher(q, func(string) (Sink, error) {
		return nil, errors.New("the keychain is not a valid one, and its answer is empty")
	}, time.Hour)

	d.Drain()

	if len(q.failed) != 1 || q.failed[0].dead || !contains(q.failed[0].msg, "keychain") {
		t.Fatalf("%+v", q.failed)
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (haystack == needle ||
		len(needle) == 0 || indexOf(haystack, needle) >= 0)
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}

// Backoff must grow but stay bounded: a next attempt a day away is
// indistinguishable from a lost notification.
func TestBackoffGrowsAndIsCapped(t *testing.T) {
	prev := time.Duration(0)
	for attempt := 1; attempt <= 12; attempt++ {
		d := Backoff(attempt)
		if d < prev {
			t.Errorf("attempt %d: backoff shrank from %v to %v", attempt, prev, d)
		}
		if d > 15*time.Minute {
			t.Errorf("attempt %d: backoff %v exceeds the cap", attempt, d)
		}
		prev = d
	}
	if Backoff(0) <= 0 {
		t.Error("backoff must be positive even for a nonsensical attempt number")
	}
}

func TestPermanentClassification(t *testing.T) {
	if Permanent(nil) {
		t.Error("nil is not a permanent failure")
	}
	if !Permanent(&HTTPStatusError{Code: 401, Msg: "webhook returned 401 Unauthorized"}) {
		t.Error("401 should not be retried")
	}
	if Permanent(&HTTPStatusError{Code: 503, Msg: "webhook returned 503 Service Unavailable"}) {
		t.Error("503 is transient and must be retried")
	}
	if !Permanent(errors.New("webhook URL is empty")) {
		t.Error("a misconfiguration cannot fix itself by retrying")
	}

	// An error carrying no code at all is RETRIED. That is the safe direction:
	// six attempts against a doomed delivery cost half an hour of backoff,
	// while discarding one loses the incident. Anything we can be sure about
	// arrives with a reply code.
	if Permanent(errors.New("something went wrong on the way out")) {
		t.Error("an unrecognised error was thrown away rather than retried")
	}
}

// The ticker must not stack overlapping passes retrying the same rows when a
// relay is slow.
func TestDrainIsNotReentrant(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	slow := &blockingSink{started: started, release: release}

	q := &fakeQueue{pending: []Queued{queued(6, 0)}}
	d := NewDispatcher(q, func(string) (Sink, error) { return slow, nil }, time.Hour)

	go d.Drain()
	<-started

	// A second drain while the first is in flight must return immediately.
	done := make(chan struct{})
	go func() { d.Drain(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("a concurrent Drain blocked instead of returning")
	}

	close(release)
}

// A burst leaves in one go, in the order it was queued, and not twenty rows at
// a time on a clock.
func TestABurstLeavesAtOnce(t *testing.T) {
	q := &fakeQueue{}
	for i := range 3*batch + 5 {
		r := queued(int64(i+1), 0)
		q.pending = append(q.pending, r)
	}
	d := NewDispatcher(q, func(string) (Sink, error) { return &fakeSink{}, nil }, time.Hour)

	d.Drain()

	if len(q.sent) != 3*batch+5 || !slices.IsSorted(q.sent) {
		t.Errorf("sent %v", q.sent)
	}
}

// What is queued for a destination while a worker is on it is not left for the
// next tick, and gets no second worker either.
func TestWhatArrivesMeanwhileIsSentToo(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(1, 0)}}
	slow := &blockingSink{started: make(chan struct{}), release: make(chan struct{})}
	d := NewDispatcher(q, func(string) (Sink, error) { return slow, nil }, time.Hour)
	d.Start()
	d.Wake()
	<-slow.started

	q.mu.Lock()
	q.pending = append(q.pending, queued(2, 0))
	q.mu.Unlock()
	d.Drain() // finds the destination busy
	close(slow.release)

	for end := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		q.mu.Lock()
		n := len(q.sent)
		q.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("%d of 2 were sent", n)
		}
	}
	d.Stop()
}

// A destination nothing reaches costs two attempts, whatever is waiting for it,
// and says once how many were lost. One failure alone is that delivery's.
func TestADeadDestinationIsNotTriedForEveryDelivery(t *testing.T) {
	noRoute := &net.OpError{Op: "dial", Err: errors.New("no route to host")}
	var tried atomic.Int32
	dead := sinkFunc(func(events.Event, string, string) error { tried.Add(1); return noRoute })

	q := &fakeQueue{}
	for i := range 200 {
		q.pending = append(q.pending, queued(int64(i+1), MaxAttempts-1-i%2))
	}
	d := NewDispatcher(q, func(string) (Sink, error) { return dead, nil }, time.Hour)
	var lost []GivenUp
	d.OnGivenUp = func(g GivenUp) { lost = append(lost, g) }
	d.Drain()

	if tried.Load() != 2 || len(q.failed) != 200 || len(q.pending) != 0 {
		t.Errorf("%d attempts for 200 deliveries, %d of them recorded", tried.Load(), len(q.failed))
	}
	if len(lost) != 1 || lost[0].Count != 100 || lost[0].SinkID != "s1" || !errors.Is(lost[0].Err, noRoute) {
		t.Errorf("said %+v, want 100 lost, once", lost)
	}

	// Every other one gets through.
	var n atomic.Int32
	moody := sinkFunc(func(events.Event, string, string) error {
		if n.Add(1)%2 == 0 {
			return noRoute
		}
		return nil
	})
	q = &fakeQueue{}
	for i := range 10 {
		q.pending = append(q.pending, queued(int64(i+1), 0))
	}
	NewDispatcher(q, func(string) (Sink, error) { return moody, nil }, time.Hour).Drain()
	if len(q.sent) != 5 || len(q.failed) != 5 {
		t.Errorf("%d sent and %d failed, want 5 and 5", len(q.sent), len(q.failed))
	}
}

// A database that takes no write leaves the rows due, and what was sent is
// remembered instead: it is written down once it can be, and never sent again.
func TestADeliveryThatCannotBeRecordedIsNotRepeated(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(1, 0), queued(2, 0)}, markErr: errors.New("database is locked")}
	sink := &fakeSink{}
	d := NewDispatcher(q, func(string) (Sink, error) { return sink, nil }, time.Hour)
	for range 3 {
		d.Drain()
	}
	if sink.sent != 2 || len(q.sent) != 0 {
		t.Errorf("sent %d times, recorded %v", sink.sent, q.sent)
	}
	q.markErr = nil
	q.pending = append(q.pending, queued(3, 0))
	d.Drain()
	if sink.sent != 3 || !slices.Equal(q.sent, []int64{1, 2, 3}) {
		t.Errorf("sent %d times, recorded %v", sink.sent, q.sent)
	}
}

// A burst is written down a batch at a time, or its writes hold the trap
// listener's up; what takes long to send is written down as it arrives.
func TestABurstIsRecordedInBatches(t *testing.T) {
	q := &fakeQueue{}
	for i := range 4 * batch {
		q.pending = append(q.pending, queued(int64(i+1), 0))
	}
	NewDispatcher(q, func(string) (Sink, error) { return &fakeSink{}, nil }, time.Hour).Drain()
	if len(q.sent) != 4*batch || q.writes > batch {
		t.Errorf("%d sent in %d writes", len(q.sent), q.writes)
	}

	q = &fakeQueue{pending: []Queued{queued(1, 0), queued(2, 0), queued(3, 0)}}
	slow := sinkFunc(func(events.Event, string, string) error {
		time.Sleep(markWithin + 10*time.Millisecond)
		return nil
	})
	NewDispatcher(q, func(string) (Sink, error) { return slow, nil }, time.Hour).Drain()
	if len(q.sent) != 3 || q.writes != 3 {
		t.Errorf("%d slow ones sent in %d writes", len(q.sent), q.writes)
	}
}

// What was sent before a destination stopped answering is not counted as
// failed with the rest.
func TestWhatArrivedIsNotFailedWithTheRest(t *testing.T) {
	q := &fakeQueue{}
	for i := range 10 {
		q.pending = append(q.pending, queued(int64(i+1), 0))
	}
	n := 0
	dying := sinkFunc(func(events.Event, string, string) error {
		if n++; n > 4 {
			return &net.OpError{Op: "dial", Err: errors.New("no route to host")}
		}
		return nil
	})
	NewDispatcher(q, func(string) (Sink, error) { return dying, nil }, time.Hour).Drain()
	if !slices.Equal(q.sent, []int64{1, 2, 3, 4}) || len(q.failed) != 6 || n != 6 {
		t.Errorf("%v sent, %d failed, %d tried", q.sent, len(q.failed), n)
	}
}

// A sink with nothing to send is neither a success nor a loss.
func TestADeliveryWithNothingToSendIsDropped(t *testing.T) {
	q := &fakeQueue{pending: []Queued{queued(1, 0)}}
	sink := &fakeSink{err: fmt.Errorf("not there: %w", ErrNothingToSend)}
	d := NewDispatcher(q, func(string) (Sink, error) { return sink, nil }, time.Hour)
	d.OnGivenUp = func(g GivenUp) { t.Errorf("said to be lost: %+v", g) }
	d.Drain()
	if len(q.discarded) != 1 || len(q.sent)+len(q.failed) != 0 {
		t.Errorf("%+v", q)
	}
}

type blockingSink struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingSink) Send(events.Event, string, string) error {
	b.once.Do(func() { close(b.started) })
	<-b.release
	return nil
}

func (b *blockingSink) Describe() string { return "blocking" }
