package engine

import (
	"maps"
	"slices"
	"sync"
	"time"

	"SnmpLens/pkg/events"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/storage"
)

// pacer lets go of what the rules hold back (notify.Pace), when its time comes:
// an alert that did not end during its wait, a message whose alerts have been
// gathered long enough.
type pacer struct {
	eng      *Engine
	wake     chan struct{}
	done     chan struct{}
	loop     sync.WaitGroup
	stopOnce sync.Once
}

const (
	// paceCheck bounds the sleep while something is held: a timer does not run
	// while the computer sleeps, and what was due then is due when it wakes.
	paceCheck = 30 * time.Second
	// paceRetry is the pause after the database refused.
	paceRetry = 5 * time.Second
)

func newPacer(eng *Engine) *pacer {
	return &pacer{eng: eng, wake: make(chan struct{}, 1), done: make(chan struct{})}
}

func (p *pacer) start() {
	p.loop.Add(1)
	go func() {
		defer p.loop.Done()
		for {
			var timer <-chan time.Time
			if wait, some := p.pass(time.Now()); some {
				timer = time.After(wait)
			}
			select {
			case <-p.done:
				return
			case <-p.wake:
			case <-timer:
			}
		}
	}()
}

// stop waits for the pass being made: what it holds is in the database, and
// goes on at the next start.
func (p *pacer) stop() {
	p.stopOnce.Do(func() { close(p.done) })
	p.loop.Wait()
}

// look asks for a pass: something was just held, or a group is full.
func (p *pacer) look() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// pass lets go of everything due and says how long to sleep, if anything is
// still held.
func (p *pacer) pass(now time.Time) (wait time.Duration, some bool) {
	if err := p.eng.releaseHeld(now, p.done); err != nil {
		logs.Warnf("notify: could not let go of the alerts held back: %v", err)
		return paceRetry, true
	}
	at, some, err := p.eng.storage.NextHold()
	if err != nil {
		logs.Warnf("notify: could not read the alerts held back: %v", err)
		return paceRetry, true
	}
	return min(max(time.Until(at), 0)+50*time.Millisecond, paceCheck), some
}

// releaseHeld moves on what has waited long enough and sends the groups that
// are due.
func (eng *Engine) releaseHeld(now time.Time, done <-chan struct{}) error {
	// Asked at every batch routed: nothing due must cost the trap listener
	// nothing, and what follows takes the write lock.
	if at, some, err := eng.storage.NextHold(); err != nil || !some || at.After(now) {
		return err
	}
	stopping := func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	for more := true; more && !stopping(); {
		var err error
		if more, err = eng.storage.Waited(now); err != nil {
			return err
		}
	}
	for !stopping() {
		w, err := eng.storage.DueWindow(now)
		if err != nil {
			return err
		}
		if w == nil {
			break
		}
		if err := eng.sendWindow(w, now); err != nil {
			return err
		}
	}
	if eng.dispatcher != nil {
		eng.dispatcher.Wake()
	}
	return nil
}

// sendWindow sends what a group holds: the alert, when there is one, or the
// message that lists them.
func (eng *Engine) sendWindow(w *storage.Window, now time.Time) error {
	sinks, err := eng.storage.ListSinks()
	if err != nil {
		return err
	}
	var cfg notify.SinkConfig
	for _, s := range sinks {
		if s.ID == w.SinkID {
			cfg = s
		}
	}
	// Switched off since: a delivery to it would only become a dead letter,
	// which is a major event about something the person did on purpose.
	if !cfg.Enabled {
		return eng.storage.DropWindow(w, storage.DroppedNoSink, now)
	}
	if len(w.Events) == 1 && w.Over == 0 {
		return eng.storage.SendWindow(w, nil, now)
	}
	var d notify.Digest
	for _, e := range w.Events {
		d.Add(e)
	}
	message := d.Event("digest-"+generateEventCorrID(), w.Over, cfg.Kind == notify.SinkSyslog)
	if message.CorrID == "" {
		message.CorrID = w.Thread
	}
	subject, body := eng.renderForSink(message, cfg)
	if cfg.Kind == notify.SinkProgram {
		body = gatheredInput(message, w)
	}
	return eng.storage.SendWindow(w, &storage.RoutedGroup{Event: message, Subject: subject, Body: body}, now)
}

// --- when a link went down ---

// openIncidents remembers how the incidents stand, and when those that only
// traps tell of began. A
// threshold or a device that stopped answering carries it already; a linkUp
// says nothing of its linkDown.
type openIncidents struct {
	mu    sync.Mutex
	began map[string]began
	// ends has the place in the journal of each incident's last end.
	ends map[string]int64
}

// ended remembers that e ends these.
func (o *openIncidents) ended(keys []string, e events.Event) {
	if len(keys) == 0 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.ends == nil || len(o.ends) >= maxOpenIncidents {
		o.ends = map[string]int64{}
	}
	for _, k := range keys {
		o.ends[k] = max(o.ends[k], e.Seq)
	}
}

// over reports whether what e begins has ended already: the order events are
// routed in is not always the one they were journalled in. After a restart they
// are replayed in order, so nothing has to be kept.
func (o *openIncidents) over(inc notify.Incident, e events.Event) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return inc.Start && o.ends[inc.Key] > e.Seq
}

// beganAt is when an incident only traps tell of began, as far as it is remembered.
func (o *openIncidents) beganAt(key string) (time.Time, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	was, known := o.began[key]
	at, err := time.Parse(time.RFC3339, was.at)
	return at, known && err == nil
}

type began struct {
	at, corrID string
	// endedBy is the event that ended it: asked again about the same one, when a
	// batch is routed again, the answer is the same.
	endedBy string
}

// maxOpenIncidents bounds what a device sending linkDown for ever costs.
const maxOpenIncidents = 10000

// timed gives a trap that begins or ends an incident what ties the two: one
// correlation ID, and on the end when it began and how long it lasted.
func (o *openIncidents) timed(e events.Event, inc notify.Incident) events.Event {
	if inc.Key == "" || e.Category != events.CategoryTrap {
		return e
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	was, known := o.began[inc.Key]
	if inc.Start {
		// Said again while it lasts, it is still the same incident.
		if !known || was.endedBy != "" {
			if o.began == nil || len(o.began) >= maxOpenIncidents {
				o.began = map[string]began{}
			}
			was = began{at: e.Ts, corrID: "trap-" + e.ID}
			o.began[inc.Key] = was
		}
		e.CorrID = was.corrID
		return e
	}
	if !known || was.endedBy != "" && was.endedBy != e.ID {
		return e
	}
	was.endedBy = e.ID
	o.began[inc.Key] = was
	e.CorrID = was.corrID
	params := maps.Clone(e.Params)
	if params == nil {
		params = map[string]any{}
	}
	params["startedAt"], params["endedAt"] = was.at, e.Ts
	e.Params = params
	return e
}

// incidentsEnded are the incidents an event ends for any rule that waits,
// whatever that rule sends it to.
func incidentsEnded(routes []notify.Route, e events.Event, varbinds func() []string) []string {
	var ended []string
	for _, r := range routes {
		if !r.Enabled || r.Pace.WaitSec <= 0 {
			continue
		}
		if inc := notify.IncidentOf(e, r.Pace.Pairs, varbinds); inc.End && !slices.Contains(ended, inc.Key) {
			ended = append(ended, inc.Key)
		}
	}
	return ended
}
