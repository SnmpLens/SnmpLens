package notify

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
)

// Queued is one delivery waiting to be sent. It is deliberately self-contained:
// the dispatcher never reads the journal, so event retention can never strand a
// pending or dead delivery.
type Queued struct {
	ID       int64
	SinkID   string
	Subject  string
	Body     string
	Attempts int
	Event    events.Event
}

// Queue is the persistence the dispatcher needs. Implemented by pkg/storage.
type Queue interface {
	// DueSinks names the destinations something is due for.
	DueSinks() ([]string, error)
	// DueDeliveries is what is due for one of them, the longest waiting first.
	DueDeliveries(sinkID string, limit int) ([]Queued, error)
	// MarkSent closes the deliveries that arrived, in one write.
	MarkSent(ids ...int64) error
	MarkFailed(id int64, errMsg string, nextTry time.Time, dead bool) error
	// FailDue counts one failed attempt against everything due for a
	// destination, as MarkFailed would one by one, and says how many that was
	// the last attempt of.
	FailDue(sinkID, errMsg string) (dead int, err error)
	// Discard removes deliveries there is nothing to say about (ErrNothingToSend).
	Discard(ids ...int64) error
	// KeepOutput keeps what a destination answered to a delivery, whatever became
	// of it, in place of what it answered to the attempt before.
	KeepOutput(id int64, output string) error
}

// talker is a sink whose destination has something to say back: a program that
// was run. Its output is kept with the delivery.
type talker interface {
	SendSaying(e events.Event, subject, body string) (output string, err error)
}

// ErrNothingToSend is a sink's answer to a delivery that has no business there,
// and is neither one sent nor one lost: a notification that would go back to
// where it came from. The delivery leaves the outbox.
var ErrNothingToSend = errors.New("nothing to send")

// SinkResolver returns a live sink for an id, none when the sink no longer exists
// or is disabled. An error is one of looking it up: what was to be sent is tried
// again, as when the destination does not answer.
type SinkResolver func(sinkID string) (Sink, error)

// StopGrace is how long Stop waits for a delivery already on the wire.
//
// Long enough for a syslog write or a webhook POST to a receiver that is
// answering, short enough that closing the window never feels stuck.
const StopGrace = 5 * time.Second

// GivenUp is deliveries to one destination that were abandoned together.
type GivenUp struct {
	SinkID string
	Count  int
	// Attempts is how many the last of them was given.
	Attempts int
	Err      error
}

// Dispatcher drains the outbox on a ticker and on demand.
type Dispatcher struct {
	Queue   Queue
	Resolve SinkResolver
	// OnGivenUp hears of the deliveries that will not be tried again, a batch
	// at a time: a destination that stops answering takes everything queued for
	// it down with it, and one event each buried the journal in the same words.
	OnGivenUp func(GivenUp)
	// Name is what a destination is called, for the log.
	Name func(sinkID string) string

	interval time.Duration
	wake     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	// loop is held by the drain goroutine and by every worker for their whole
	// life, so Stop can wait for them rather than merely asking them to finish.
	loop sync.WaitGroup

	mu sync.Mutex
	// working holds the destinations a worker is on, true for one that was
	// asked for again meanwhile.
	working map[string]bool
	// made is what each destination's worker sent and could not write down.
	made map[string]*outcomes
}

// NewDispatcher returns a dispatcher that polls every interval.
func NewDispatcher(q Queue, resolve SinkResolver, interval time.Duration) *Dispatcher {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	return &Dispatcher{
		Queue:    q,
		Resolve:  resolve,
		interval: interval,
		// Buffered: a wake-up must never block the event insert path.
		wake:    make(chan struct{}, 1),
		done:    make(chan struct{}),
		working: map[string]bool{},
		made:    map[string]*outcomes{},
	}
}

// Start runs the drain loop until Stop.
func (d *Dispatcher) Start() {
	d.loop.Add(1)
	go func() {
		defer d.loop.Done()
		ticker := time.NewTicker(d.interval)
		defer ticker.Stop()
		for {
			select {
			case <-d.done:
				return
			case <-ticker.C:
				d.start()
			case <-d.wake:
				d.start()
			}
		}
	}()
}

// Stop ends the drain loop and WAITS for a delivery already in flight.
//
// It used to close a channel and return, so the loop finished the pass it was
// in on its own goroutine with nobody waiting. On shutdown that means a send
// still running when the process exits: OnBeforeClose returns, Wails tears the
// app down, and an SMTP conversation or an HTTP POST is cut mid-way. The
// delivery is left `pending` with an attempt spent — neither sent nor reported
// as failed.
//
// The wait is BOUNDED. No worker starts a new delivery once `done` is closed, so
// what is left to wait for is one send per destination — but that send is at the
// mercy of a relay that may be timing out, and an app that will not close is
// worse than an interrupted POST. After the grace period the delivery is
// abandoned in place: the row stays `pending` and the next launch picks it up.
//
// Safe to call more than once, and safe on a dispatcher that was never started.
func (d *Dispatcher) Stop() {
	d.stopOnce.Do(func() { close(d.done) })

	finished := make(chan struct{})
	go func() {
		d.loop.Wait()
		close(finished)
	}()

	select {
	case <-finished:
	case <-time.After(StopGrace):
		logs.Warnf("notify: a delivery was still in flight after %s; leaving it pending", StopGrace)
	}
}

// Wake asks for an immediate drain without blocking the caller.
func (d *Dispatcher) Wake() {
	select {
	case d.wake <- struct{}{}:
	default: // a drain is already pending; nothing to add
	}
}

// Drain sends every delivery that is due and returns once it has. Failures are
// rescheduled with exponential backoff; a permanent failure or too many attempts
// becomes a dead letter, which is kept for the operator to see rather than
// dropped.
func (d *Dispatcher) Drain() { d.start().Wait() }

// batch is how many deliveries a worker reads at a time, and writes down at a
// time when they leave fast enough.
const batch = 50

// markWithin is how long a delivery that arrived may wait to be written down
// with the ones after it.
//
// One write each was the slowest thing a burst did and slowed the trap listener
// down with it: SQLite has one writer, and a thousand forwarded traps were a
// thousand transactions for it to queue behind. A mail or a webhook takes
// longer than this and is still written down as it arrives, so what an
// application killed in between sends twice is a few datagrams.
const markWithin = 100 * time.Millisecond

// start puts a worker on every destination something is due for, unless one is
// on it already, and returns the ones it started.
//
// One worker per DESTINATION, deliveries within a destination serial, and no
// worker waiting for another. The outbox used to be read twenty rows at a time
// for everybody, each pass waiting for its slowest destination and nothing
// asking for the next one: a burst left at twenty every fifteen seconds, and
// the rows of a relay that had stopped answering, being the oldest due, were
// the twenty.
//
// Serial WITHIN a destination on purpose: twenty parallel SMTP conversations
// with one relay is how a sender gets rate-limited or blocked, and a linkUp
// must not overtake its linkDown.
func (d *Dispatcher) start() *sync.WaitGroup {
	var started sync.WaitGroup
	if d.Queue == nil || d.Resolve == nil {
		return &started
	}
	sinks, err := d.Queue.DueSinks()
	if err != nil {
		logs.Warnf("notify: reading the outbox failed: %v", err)
		return &started
	}
	for _, id := range sinks {
		d.mu.Lock()
		_, busy := d.working[id]
		d.working[id] = busy // asked again when there is one, new when not
		d.mu.Unlock()
		if busy {
			continue
		}
		started.Add(1)
		d.loop.Add(1)
		go func() {
			defer d.loop.Done()
			defer started.Done()
			d.work(id)
		}()
	}
	return &started
}

// work empties one destination's queue. What arrives while it does is its to
// send as well, which is why it only leaves once nobody asked again since it
// last looked.
func (d *Dispatcher) work(sinkID string) {
	for {
		again := d.sendDue(sinkID)
		d.mu.Lock()
		if again || d.working[sinkID] {
			d.working[sinkID] = false
			d.mu.Unlock()
			continue
		}
		delete(d.working, sinkID)
		d.mu.Unlock()
		return
	}
}

// sendDue sends one batch and reports whether to look for another.
func (d *Dispatcher) sendDue(sinkID string) (again bool) {
	if d.stopping() {
		return false
	}
	// What an earlier pass sent and could not write down is still due in the
	// table: until it is written down, reading the table would send it again.
	done := d.outcomes(sinkID)
	if !done.write() {
		return false
	}
	queue, err := d.Queue.DueDeliveries(sinkID, batch)
	if err != nil {
		logs.Warnf("notify: reading the outbox failed: %v", err)
		return false
	}
	if len(queue) == 0 {
		return false
	}

	lost := GivenUp{SinkID: sinkID}
	defer func() {
		if lost.Count > 0 && d.OnGivenUp != nil {
			d.OnGivenUp(lost)
		}
	}()
	unreached := 0
	for _, q := range queue {
		// Shutdown has begun: start nothing new. The rows stay `pending` and
		// the next launch picks them up, which is what a durable outbox is for.
		if d.stopping() {
			done.write()
			return false
		}
		began := time.Now()
		sendErr := d.send(q)
		if sendErr == nil || errors.Is(sendErr, ErrNothingToSend) {
			unreached = 0
			if !done.add(q.ID, sendErr == nil, began) {
				return false
			}
			continue
		}

		// Before the failure is: FailDue counts one against everything still due.
		if !done.write() {
			return false
		}
		dead := Permanent(sendErr) || q.Attempts+1 >= MaxAttempts
		logs.Warnf("notify: not sent to %s, attempt %d of %d: %v", d.named(sinkID), q.Attempts+1, MaxAttempts, sendErr)
		next := time.Now().Add(Backoff(q.Attempts + 1))
		if err := d.Queue.MarkFailed(q.ID, sendErr.Error(), next, dead); err != nil {
			logs.Warnf("notify: could not record the failure of delivery %d: %v", q.ID, err)
			return false
		}
		if dead {
			lost.Count, lost.Attempts, lost.Err = lost.Count+1, q.Attempts+1, sendErr
		}
		if !unreachable(sendErr) {
			unreached = 0
			continue
		}
		// One delivery that did not get through may be about that delivery. Two
		// in a row are about the destination, and everything else due for it
		// would wait out the same timeout, one after the other: they share this
		// attempt instead.
		if unreached++; unreached < 2 {
			continue
		}
		n, err := d.Queue.FailDue(sinkID, sendErr.Error())
		if err != nil {
			logs.Warnf("notify: could not postpone what is due for %s: %v", sinkID, err)
			return false
		}
		if n > 0 {
			lost.Count, lost.Attempts, lost.Err = lost.Count+n, MaxAttempts, sendErr
		}
		return true
	}
	return done.write()
}

// outcomes is the deliveries a worker has made and not written down yet.
type outcomes struct {
	queue      Queue
	to         func() string
	sent, moot []int64
	oldest     time.Time
}

// add takes one more, whose sending began at began, and writes them all down
// once the first has waited long enough.
func (o *outcomes) add(id int64, sent bool, began time.Time) bool {
	if len(o.sent)+len(o.moot) == 0 {
		o.oldest = began
	}
	if sent {
		o.sent = append(o.sent, id)
	} else {
		o.moot = append(o.moot, id)
	}
	return time.Since(o.oldest) < markWithin || o.write()
}

// write reports whether they are written down. When they are not, the worker
// leaves: they are kept, and tried first the next time it is asked for.
func (o *outcomes) write() bool {
	if len(o.sent) > 0 {
		if err := o.queue.MarkSent(o.sent...); err != nil {
			logs.Warnf("notify: could not record %d deliveries as sent: %v", len(o.sent), err)
			return false
		}
		logs.Infof("notify: %d sent to %s", len(o.sent), o.to())
		o.sent = nil
	}
	if len(o.moot) > 0 {
		if err := o.queue.Discard(o.moot...); err != nil {
			logs.Warnf("notify: could not discard %d deliveries: %v", len(o.moot), err)
			return false
		}
		o.moot = nil
	}
	return true
}

func (d *Dispatcher) outcomes(sinkID string) *outcomes {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.made[sinkID] == nil {
		d.made[sinkID] = &outcomes{queue: d.Queue, to: func() string { return d.named(sinkID) }}
	}
	return d.made[sinkID]
}

// named is what a destination is called in the log.
func (d *Dispatcher) named(sinkID string) string {
	if d.Name != nil {
		if name := d.Name(sinkID); name != "" {
			return name
		}
	}
	return sinkID
}

func (d *Dispatcher) stopping() bool {
	select {
	case <-d.done:
		return true
	default:
		return false
	}
}

// send makes one queued delivery.
//
// The recover is not decoration. This runs on a background goroutine, where an
// unrecovered panic ends the PROCESS — taking the poll clock, the trap listener
// and the window with it, because one destination's formatting or TLS handling
// hit a nil. A bug in a sink must cost that delivery and nothing more.
func (d *Dispatcher) send(q Queued) (err error) {
	sink, err := d.Resolve(q.SinkID)
	if err != nil {
		return errSinkUnread{err}
	}
	if sink == nil {
		// The sink was deleted or disabled after the event was queued.
		// Dead-letter it rather than retrying forever against nothing.
		return errSinkMissing{q.SinkID}
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the destination panicked: %v", r)
		}
	}()
	if t, ok := sink.(talker); ok {
		output, err := t.SendSaying(q.Event, q.Subject, q.Body)
		if kerr := d.Queue.KeepOutput(q.ID, output); kerr != nil {
			logs.Warnf("notify: could not keep what delivery %d was answered: %v", q.ID, kerr)
		}
		return err
	}
	return sink.Send(q.Event, q.Subject, q.Body)
}

type errSinkMissing struct{ id string }

func (e errSinkMissing) Error() string {
	return "sink " + e.id + " no longer exists or is disabled"
}

// errSinkUnread is a destination, or its credential, that could not be read.
type errSinkUnread struct{ error }

func (e errSinkUnread) Unwrap() error { return e.error }

// Permanent: whatever its words are, it is about this computer and not about the
// message.
func (errSinkUnread) Permanent() bool { return false }

// Permanent: it is not coming back, and the delivery is kept as lost.
func (errSinkMissing) Permanent() bool { return true }
