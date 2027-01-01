package engine

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"SnmpLens/pkg/again"
	"SnmpLens/pkg/events"
	"SnmpLens/pkg/incidents"
	"SnmpLens/pkg/logs"
	"SnmpLens/pkg/maintenance"
	"SnmpLens/pkg/notify"
	"SnmpLens/pkg/snmp"
	"SnmpLens/pkg/storage"
)

// maintenanceChanged is what a window is told when a maintenance was planned, changed, began
// or ended, or kept more alerts from being sent: that it did, and not what.
const maintenanceChanged = "maintenance:changed"

// trapHeard is what the trap listener tells of a notification that came.
const trapHeard = "newTrap"

// eventsMarked is what it is told when events it may be showing were changed.
const eventsMarked = "event:changed"

// maintenances are the windows and the times they are, known without asking the database: an
// event is asked about as it comes, on the goroutine of whoever tells of it.
type maintenances struct {
	eng  *Engine
	loop *again.Loop
	// work has one thing at a time change them.
	work sync.Mutex
	// marked says that events were, and told is when a window last was.
	marked atomic.Bool
	told   time.Time

	mu      sync.RWMutex
	windows []storage.KeptWindow
	// runs are the times that are not over, and those that lately were.
	runs []maintenance.Run
	// of are the windows and the runs a device is in, by the address it is a target by, and
	// from by those its notifications come from.
	of, from map[string][]cover
}

// cover is a window or a run a device is in, by its place in the list, and what is expected
// of it there.
type cover struct {
	window, run int
	takes       func(events.Event) bool
}

const (
	// lately is how long a run that is over is remembered: what is routed was journalled
	// a moment ago, and one that begins as another ends goes on with it.
	lately = 48 * time.Hour
	// maintenanceRetry is the pause after the database refused.
	maintenanceRetry = 5 * time.Second
	// missed is how many times are written of a window while nothing ran.
	missed = 100
	// keptLeft is how many alerts are kept with a run whose end left them.
	keptLeft = 50
)

func newMaintenances(eng *Engine) *maintenances {
	m := &maintenances{eng: eng}
	m.loop = again.New(func(context.Context) time.Duration { return m.pass(time.Now()) }, nil)
	return m
}

// load reads them again.
func (m *maintenances) load() error {
	windows, err := m.eng.storage.Maintenances()
	if err != nil {
		return err
	}
	runs, err := m.eng.storage.RunsSince(time.Now().Add(-lately))
	if err != nil {
		return err
	}
	of, from := map[string][]cover{}, map[string][]cover{}
	add := func(c cover, address string, senders []string) {
		of[address] = append(of[address], c)
		for _, a := range senders {
			from[a] = append(from[a], c)
		}
	}
	all := func(devices []maintenance.Device, near []maintenance.Near, c cover) {
		for _, d := range devices {
			c.takes = d.Takes
			add(c, d.Address, d.Senders)
		}
		for _, n := range near {
			c.takes = n.Takes
			add(c, n.Address, n.Senders)
		}
	}
	for i, r := range runs {
		all(r.Devices, r.Near, cover{window: -1, run: i})
	}
	for i, w := range windows {
		if !w.Off {
			all(w.Devices, w.Near, cover{window: i, run: -1})
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.windows, m.runs, m.of, m.from = windows, runs, of, from
	return nil
}

// time a device is, or was, in maintenance.
type covered struct {
	maintenance.Span
	key  maintenance.Key
	over bool
}

// around are the times of the maintenances near a moment during which an event is to be
// expected of its device: what the runs say, and for one that has not been written yet, what
// its window does.
func (m *maintenances) around(e events.Event, at time.Time) (out []covered) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	covers := m.of[e.Source]
	if e.Category == events.CategoryTrap {
		covers = append(slices.Clip(covers), m.from[e.Source]...)
	}
	for _, c := range covers {
		if c.takes(e) {
			out = m.timed(out, c, at)
		}
	}
	return out
}

// timed adds the time of a window or of a run near a moment. mu is held.
func (m *maintenances) timed(to []covered, c cover, at time.Time) []covered {
	if c.run >= 0 {
		r := m.runs[c.run]
		return append(to, covered{maintenance.Span{From: r.Start, To: r.End}, r.Key(), r.Over})
	}
	w := m.windows[c.window]
	s, ok := w.At(at)
	if !ok || !s.From.After(w.Seen) {
		return to // written, if it was to be
	}
	return append(to, covered{s, maintenance.Key{Window: w.Number, Start: s.From}, false})
}

// anyOf are the times a device is in a maintenance near a moment, whatever for.
func (m *maintenances) anyOf(address string, at time.Time) (out []covered) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.of[address] {
		out = m.timed(out, c, at)
	}
	return out
}

// heard says of a notification a window is told of that its device is in maintenance: it is
// not said on the desktop.
func (eng *Engine) heard(name string, data ...any) {
	if name == trapHeard && len(data) > 0 {
		if t, ok := data[0].(map[string]any); ok {
			vars, _ := t["variables"].([]snmp.Result)
			e := snmp.TrapEvent(textOf(t["source"]), textOf(t["timestamp"]), vars)
			if eng.maint.during(e) > 0 {
				t["maintenance"] = true
			}
		}
	}
	eng.emit(name, data...)
}

// momentOf is when something happened.
func momentOf(e events.Event) time.Time {
	if at, err := time.Parse(time.RFC3339, e.Ts); err == nil {
		return at
	}
	return time.Now()
}

// during is the maintenance an event comes during, 0 for none: the first begun of those.
func (m *maintenances) during(e events.Event) int64 {
	if m == nil || e.Source == "" {
		return 0
	}
	at := momentOf(e)
	var first covered
	for _, c := range m.around(e, at) {
		if !c.over && c.Has(at) && (first.key.Window == 0 || c.From.Before(first.From)) {
			first = c
		}
	}
	return first.key.Window
}

// timeOf is the time of its maintenance an event came during, and since when its device had
// been in one, whichever they were: two that touch are one, for whoever is not told.
func (m *maintenances) timeOf(e events.Event) (key maintenance.Key, since time.Time) {
	at := momentOf(e)
	key.Window, since = e.Maintenance, at
	near := m.around(e, at)
	for _, c := range near {
		// Its end may have been moved to this very second meanwhile.
		if c.key.Window == e.Maintenance && !at.Before(c.From) && at.Before(c.To.Add(5*time.Second)) && c.From.After(key.Start) {
			key, since = c.key, c.From
		}
	}
	return key, goingBack(near, since)
}

// goingBack is since when a device is in maintenance without a pause, from a moment.
func goingBack(near []covered, since time.Time) time.Time {
	for moved := true; moved; {
		moved = false
		for _, c := range near {
			if c.From.Before(since) && !c.To.Before(since) {
				since, moved = c.From, true
			}
		}
	}
	return since
}

// known says that the run of an event is written, or has it written: what it keeps from being
// sent is counted there.
func (m *maintenances) known(key maintenance.Key) {
	m.mu.RLock()
	there := slices.ContainsFunc(m.runs, func(r maintenance.Run) bool { return r.Key() == key })
	m.mu.RUnlock()
	if there {
		return
	}
	m.work.Lock()
	defer m.work.Unlock()
	if err := m.begin(time.Now()); err != nil {
		logs.Warnf("maintenance: one that begins could not be written: %v", err)
	}
}

// tell says that events were kept from being sent, once a second at most: a storm marks
// thousands. The router asks it to, at each of its rounds.
func (m *maintenances) tell(now time.Time) {
	if m == nil || now.Sub(m.told) < time.Second || !m.marked.Swap(false) {
		return
	}
	m.told = now
	m.eng.emit(eventsMarked)
	m.eng.emit(maintenanceChanged)
}

// begin writes the times that have begun. work is held.
func (m *maintenances) begin(now time.Time) error {
	begun := false
	for _, w := range m.windows {
		if w.Off {
			continue
		}
		var runs []maintenance.Run
		for _, s := range w.Begun(w.Seen, now, missed) {
			runs = append(runs, maintenance.Run{Window: w.Number, Start: s.From, End: s.To, Planned: s.To, Reason: w.Reason, Devices: w.Devices, Near: w.Near, By: w.By})
		}
		if len(runs) == 0 {
			continue
		}
		if err := m.eng.storage.BeginRuns(w.Number, runs, now); err != nil {
			return err
		}
		begun = true
	}
	if !begun {
		return nil
	}
	defer m.eng.emit(maintenanceChanged)
	return m.load()
}

// pass begins and ends what is due, and says how long there is nothing to do.
func (m *maintenances) pass(now time.Time) time.Duration {
	if err := m.settle(now); err != nil {
		logs.Warnf("maintenance: what begins and ends could not be written, and will be: %v", err)
		return maintenanceRetry
	}
	next := m.nextAfter(now)
	if next.IsZero() {
		return 0
	}
	return max(time.Until(next), 0) + 50*time.Millisecond
}

// nextAfter is when something begins or ends next.
func (m *maintenances) nextAfter(now time.Time) (next time.Time) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	sooner := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, r := range m.runs {
		if !r.Over {
			sooner(r.End)
		}
	}
	for _, w := range m.windows {
		if s, ok := w.Next(now); ok && !w.Off {
			sooner(s.From)
		}
	}
	return next
}

// settle has what is written be as it is at a moment.
func (m *maintenances) settle(now time.Time) error {
	m.work.Lock()
	defer m.work.Unlock()
	if err := m.begin(now); err != nil {
		return err
	}
	return m.end(func(r maintenance.Run) bool { return !r.End.After(now) })
}

// end closes the runs that are to be. work is held, and let go of while what came during them
// is routed: the router may have to write that one begins.
func (m *maintenances) end(which func(maintenance.Run) bool) error {
	due := func() (list []maintenance.Run) {
		for _, r := range m.runs {
			if !r.Over && which(r) {
				list = append(list, r)
			}
		}
		return list
	}
	if len(due()) == 0 {
		return nil
	}
	if m.eng.router != nil {
		m.work.Unlock()
		m.eng.router.caughtUp(routedWithin)
		m.work.Lock()
	}
	var failed error
	list := due()
	for _, r := range list {
		if err := m.finish(r); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	if len(list) > 0 {
		defer m.eng.emit(maintenanceChanged)
	}
	if m.eng.dispatcher != nil {
		m.eng.dispatcher.Wake()
	}
	return errors.Join(failed, m.load())
}

// routedWithin is how long the end of a maintenance waits for the last alerts of it to have
// been read by the rules.
const routedWithin = 2 * time.Second

// finish closes a run: what began during it and is not over is said to those who would have
// been sent it, and nothing is when all is well.
func (m *maintenances) finish(r maintenance.Run) error {
	eng := m.eng
	left, err := m.left(r)
	if err != nil {
		return err
	}
	// Counted since it was read.
	if runs, err := eng.storage.RunsSince(time.Now()); err == nil {
		for _, now := range runs {
			if now.Key() == r.Key() {
				r.Held = now.Held
			}
		}
	}
	r.Left, r.More = left[:min(len(left), keptLeft)], max(len(left)-keptLeft, 0)
	say, err := eng.sayLeft(r, left)
	if err != nil {
		return err
	}
	return eng.storage.EndRun(r, say)
}

// left are the alerts of a run's devices that began during it, or during one it goes on
// with, and that are not over at its end: whether a rule would have sent them or not,
// oldest first.
func (m *maintenances) left(r maintenance.Run) ([]events.Event, error) {
	first := r.Start
	var sources []string
	of := func(address string, senders []string) {
		if at := goingBack(m.anyOf(address, r.End), r.Start); at.Before(first) {
			first = at
		}
		sources = append(append(sources, address), senders...)
	}
	for _, d := range r.Devices {
		of(d.Address, d.Senders)
	}
	for _, n := range r.Near {
		of(n.Address, n.Senders)
	}
	slices.Sort(sources)
	list, err := m.eng.storage.EventsSince(slices.Compact(sources), first.Add(-time.Second)) // one with its fraction of a second is written before it
	if err != nil || len(list) == 0 {
		return nil, err
	}
	open := map[string]events.Event{}
	for _, s := range m.eng.subjectsOf(list, m.eng.routing()) {
		if _, its := r.Takes(s.Event); !its || momentOf(s.Event).Before(goingBack(m.around(s.Event, r.End), r.Start)) {
			continue
		}
		switch s.Subject.Phase {
		case incidents.Begins:
			if _, there := open[s.Subject.Key]; !there {
				open[s.Subject.Key] = s.Event
			}
		case incidents.Ends:
			delete(open, s.Subject.Key)
		}
	}
	sessions, err := m.eng.storage.ListSessions()
	if err != nil {
		return nil, err
	}
	var out []events.Event
	for _, e := range open {
		// Of a session that is stopped, nobody knows any more.
		if e.SessionID == "" || slices.ContainsFunc(sessions, func(s storage.Session) bool { return s.ID == e.SessionID && s.Active }) {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b events.Event) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, nil
}

// keptByAnother says that an event is to be expected of another maintenance at the end of one.
func (m *maintenances) keptByAnother(r maintenance.Run, e events.Event) bool {
	return slices.ContainsFunc(m.around(e, r.End), func(c covered) bool { return c.key != r.Key() && !c.over && c.Has(r.End) })
}

// sayLeft writes what is said of the alerts a run leaves, to each destination of its own.
func (eng *Engine) sayLeft(r maintenance.Run, left []events.Event) ([]storage.RoutedGroup, error) {
	if len(left) == 0 {
		return nil, nil
	}
	routes, err := eng.storage.ListRoutes()
	if err != nil {
		return nil, err
	}
	sinks, err := eng.storage.ListSinks()
	if err != nil {
		return nil, err
	}
	theirs := map[string]map[string][]events.Event{} // by destination, then by device
	for _, e := range left {
		if !e.Withheld {
			continue // no rule would have sent it
		}
		now := e
		now.Ts = r.End.UTC().Format(time.RFC3339) // a rule for the day has it said in the day
		for _, c := range notify.ChooseAt(routes, now, time.Local) {
			address, its := r.Takes(e)
			if c.Rule.Always || !its || eng.maint.keptByAnother(r, e) {
				continue // it was sent, or it is the other's to tell of
			}
			if theirs[c.SinkID] == nil {
				theirs[c.SinkID] = map[string][]events.Event{}
			}
			theirs[c.SinkID][address] = append(theirs[c.SinkID][address], e)
		}
	}
	var out []storage.RoutedGroup
	for _, cfg := range sinks {
		list := theirs[cfg.ID]
		if len(list) == 0 {
			continue
		}
		e := notify.MaintenanceOver(r, list, cfg.Redact, cfg.Kind == notify.SinkSyslog)
		if whyNot(cfg, true, e) != "" {
			continue
		}
		g := storage.RoutedGroup{Event: e, SinkIDs: []string{cfg.ID}}
		if g.Subject, g.Body = eng.renderForSink(e, cfg); cfg.Kind == notify.SinkProgram {
			g.Body = notify.NewProgramInput(e).String()
		}
		out = append(out, g)
	}
	return out, nil
}

// withholds says that the maintenance an event came during keeps a rule from sending it. The
// end of an alert that was sent before leaves: whoever was told that it began is told that it
// is over.
func (eng *Engine) withholds(e events.Event, r notify.Route, varbinds func() []string, since time.Time) bool {
	if e.Maintenance == 0 || r.Always {
		return false
	}
	inc := notify.IncidentOf(e, r.Pace.Pairs, varbinds)
	if !inc.End {
		return true
	}
	began, known := eng.beganAt(e, inc, r.Pace.Pairs, since)
	return !known || !began.Before(since)
}

// beganAt is when what an event ends was told of, as far as is known. since is when its
// device's maintenance began: past that, it does not matter when.
func (eng *Engine) beganAt(e events.Event, inc notify.Incident, pairs []notify.TrapPair, since time.Time) (time.Time, bool) {
	if e.Category != events.CategoryTrap {
		// A reading is out of its band for a while before it is an alert.
		if from, err := time.Parse(time.RFC3339, textOf(e.Params["startedAt"])); err == nil && !from.Before(since) {
			return from, true
		}
		opened, there, err := eng.storage.Opened(e)
		if err != nil || !there {
			return time.Time{}, false
		}
		return momentOf(opened), true
	}
	if at, known := eng.incidents.beganAt(inc.Key); known {
		return at, true
	}
	before, err := eng.storage.TrapsBefore(e, 200)
	if err != nil {
		return time.Time{}, false
	}
	for _, t := range before {
		carried := eng.carried(t)
		if was := notify.IncidentOf(t, pairs, func() []string {
			payload, err := carried()
			if err != nil {
				return nil
			}
			return notify.VarbindOIDs(payload)
		}); was.Key == inc.Key && was.Start {
			return momentOf(t), true
		}
	}
	return time.Time{}, false
}

func textOf(v any) string {
	s, _ := v.(string)
	return s
}

// --- what is asked of them ---

// MaintenanceQuery gives what is in progress, planned and over.
func (eng *Engine) MaintenanceQuery(f maintenance.Filter) (maintenance.Page, error) {
	page := maintenance.Page{Now: []maintenance.Run{}, Windows: []maintenance.Listed{}, Past: []maintenance.Run{}}
	if eng.storage == nil {
		return page, nil
	}
	theirs := func(devices []maintenance.Device) bool {
		return f.Devices == nil || slices.ContainsFunc(devices, func(d maintenance.Device) bool { return slices.Contains(f.Devices, d.Address) })
	}
	now := time.Now()
	runs, err := eng.storage.RunsSince(now)
	if err != nil {
		return page, err
	}
	for _, r := range runs {
		if r.Over || !theirs(r.Devices) {
			continue
		}
		if r.Window == f.Left {
			so := r
			so.End = now
			left, err := eng.maint.left(so)
			if err != nil {
				return page, err
			}
			r.Left, r.More = left[:min(len(left), keptLeft)], max(len(left)-keptLeft, 0)
		}
		page.Now = append(page.Now, r)
	}
	slices.SortStableFunc(page.Now, func(a, b maintenance.Run) int { return a.End.Compare(b.End) })
	windows, err := eng.storage.Maintenances()
	if err != nil {
		return page, err
	}
	for _, w := range windows {
		if !theirs(w.Devices) {
			continue
		}
		l := maintenance.Listed{Window: w.Window}
		if s, ok := w.Next(now); ok && !w.Off {
			l.Next = s
		}
		page.Windows = append(page.Windows, l)
	}
	past, more, total, err := eng.storage.PastRuns(f)
	if past != nil {
		page.Past = past
	}
	page.More, page.Total = more, total
	return page, err
}

// change runs one thing that changes them, then has what is written be as it is now.
func (m *maintenances) change(do func(now time.Time) error) error {
	if m == nil {
		return errNoStorage
	}
	m.work.Lock()
	defer m.work.Unlock()
	if err := do(time.Now()); err != nil {
		return err
	}
	defer m.eng.emit(maintenanceChanged)
	defer m.loop.Now()
	if err := m.load(); err != nil {
		return err
	}
	return m.begin(time.Now())
}

// MaintenanceSave plans one, or changes one that is planned. by is who does, "" where one
// person has the application to themselves.
func (eng *Engine) MaintenanceSave(w maintenance.Window, by string) (maintenance.Window, error) {
	w, err := w.Check()
	if err != nil {
		return w, err
	}
	err = eng.maint.change(func(now time.Time) error {
		// What begins from now on is to come, and what began a moment ago begins now.
		recent, seen := !w.Start.Before(now.Add(-maintenance.Grace)), now
		if recent && !w.Start.After(now) {
			seen = w.Start.Add(-time.Second)
		}
		past := w.Again == maintenance.Once && !w.Off && !recent
		if w.Number == 0 {
			w.By = by
		} else {
			i := slices.IndexFunc(eng.maint.windows, func(k storage.KeptWindow) bool { return k.Number == w.Number })
			if i < 0 {
				return maintenance.ErrGone
			}
			was := eng.maint.windows[i]
			if w.Rev != was.Rev {
				return maintenance.ErrOvertaken
			}
			w.By, w.MadeAt = was.By, was.MadeAt
			run, running := eng.maint.running(w.Number)
			switch {
			case running && was.Again == maintenance.Once:
				// It has no other time than this one: what is changed is, now.
				if !w.Same(was.Window) {
					return maintenance.ErrRunning
				}
				run.Reason, run.Devices, run.Near = w.Reason, w.Devices, w.Near
				if err := eng.storage.ChangeRun(run); err != nil {
					return err
				}
				past, seen = false, was.Seen
			case w.Same(was.Window) && w.Off == was.Off:
				past, seen = false, was.Seen
			}
		}
		if past {
			return maintenance.ErrPast
		}
		var err error
		w, err = eng.storage.SaveMaintenance(w, seen)
		return err
	})
	return w, err
}

// running is the time of a window that is in progress: the last begun.
func (m *maintenances) running(number int64) (maintenance.Run, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range slices.Backward(m.runs) {
		if r.Window == number && !r.Over {
			return r, true
		}
	}
	return maintenance.Run{}, false
}

// MaintenanceEnd ends one that is in progress, now.
func (eng *Engine) MaintenanceEnd(number int64, by string) error {
	m := eng.maint
	if m == nil {
		return errNoStorage
	}
	m.work.Lock()
	defer m.work.Unlock()
	now := time.Now().UTC().Truncate(time.Second)
	n := 0
	for _, r := range m.runs {
		if r.Window != number || r.Over {
			continue
		}
		r.End, r.MovedBy = now, by
		if now.Before(r.Start) {
			r.End = r.Start
		}
		if err := eng.storage.ChangeRun(r); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		return maintenance.ErrNotNow
	}
	if err := m.load(); err != nil {
		return err
	}
	defer m.loop.Now()
	return m.end(func(r maintenance.Run) bool { return r.Window == number && !r.End.After(now.Add(time.Second)) })
}

// MaintenanceExtend has one that is in progress end at another time.
func (eng *Engine) MaintenanceExtend(number int64, until time.Time, by string) error {
	return eng.maint.change(func(now time.Time) error {
		r, there := eng.maint.running(number)
		switch {
		case !there:
			return maintenance.ErrNotNow
		case !until.After(now):
			return maintenance.ErrEnds
		case until.Sub(r.Start) > maintenance.Longest:
			return maintenance.ErrTooLong
		}
		r.End, r.MovedBy = until.UTC().Truncate(time.Second), by
		return eng.storage.ChangeRun(r)
	})
}

// MaintenanceDelete takes away one that has not begun, or that is over until its next time.
func (eng *Engine) MaintenanceDelete(number int64) error {
	return eng.maint.change(func(time.Time) error {
		if _, now := eng.maint.running(number); now {
			return maintenance.ErrBegun
		}
		return eng.storage.DeleteMaintenance(number)
	})
}
